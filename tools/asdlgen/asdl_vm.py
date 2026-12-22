#!/usr/bin/env python3
"""Generate internal/vm/zpython_ast.go from CPython's Parser/Python.asdl.

    python3 -I tools/asdlgen/asdl_vm.py third_party/cpython-src/Parser internal/vm/zpython_ast.go

(internal/vm/python_ast.go runs it with go generate.)

A translation of the parts of CPython 3.15.3's Parser/asdl_c.py that write
Python/Python-ast.c: the state of the _ast module with its identifiers
(generate_module_def), the arrays of fields and attributes
(PyTypesDeclareVisitor), _field_types (AnnotationsVisitor), the types and
the singletons of the simple sums (PyTypesVisitor), the checks of the node
constructors (FunctionVisitor), ast2obj_* (ObjVisitor), obj2ast_*
(Obj2ModVisitor) and astmodule_exec (ASTModuleVisitor). The classes and
their methods have asdl_c.py's names, so that the two read side by side.

orochi: how the output differs from Python-ast.c:
  - The fixed C text that asdl_c.py prints as it is (the AST type and its
    slots, make_type, add_attributes, add_ast_fields, the conversions of
    ASDL's built-in types, get_ast_state, PartingShots' functions and the
    definition of the module) is hand-translated in
    internal/vm/python_ast.go.
  - The tree is internal/ast's, written by tools/asdlgen/asdl_go.py (the
    counterpart of the visitors that write pycore_ast.h): structs and
    slices in Go's memory. So there are no arenas, no sequence
    constructors (SequenceConstructorVisitor) and no forward declarations
    (Obj2ModPrototypeVisitor), and the paths of allocation failures
    disappear.
  - FunctionVisitor's _PyAST_<Name> make the checks of C's constructors
    and call internal/ast's PyAST_<Name>. obj2ast_* keeps identifiers and
    strings as str objects (C's PyObject*), so that None (NULL) and the
    empty string stay apart until those checks; _PyAST_<Name> turns them
    into Go strings.
  - Every function takes the thread state first. ast2obj_list takes a
    typed slice and function (a generic function) where C casts to void*.
  - C names that are Go keywords (the fields type and func) take an
    underscore at the end.
  - The recursion checks of obj2ast_* and ast2obj_*
    (_Py_EnterRecursiveVisit, _Py_EnterRecursiveCall) are orochi's, which
    count the nested calls (ceval.go), where CPython 3.14 compares the
    stack pointer with the C stack's limit: how deep a tree may be differs,
    and the message of the RecursionError is "maximum recursion depth
    exceeded while traversing 'expr' node" where CPython's is "Stack
    overflow (used N kB) while traversing 'expr' node".
"""
import os
import subprocess
import sys
import types
from contextlib import contextmanager

sys.path.insert(0, sys.argv[1])
import asdl  # noqa: E402 (CPython's Parser/asdl.py)

builtin_type_to_c_type = {
    "identifier": "PyUnicode_Type",
    "string": "PyUnicode_Type",
    "int": "PyLong_Type",
    "constant": "PyBaseObject_Type",
}

GO_KEYWORDS = {"break", "case", "chan", "const", "continue", "default", "defer", "else",
               "fallthrough", "for", "func", "go", "goto", "if", "import", "interface", "map",
               "package", "range", "return", "select", "struct", "switch", "type", "var"}


def camel(name):
    """Return the Go field of internal/ast for the ASDL field name (as asdl_go.py)."""
    return "".join(p[:1].upper() + p[1:] for p in name.split("_"))


def go_name(name):
    """Return the Go identifier for the C identifier name."""
    return name + "_" if name in GO_KEYWORDS else name


def get_c_type(name):
    """Return the Go type that stands for the C type of name.

    orochi: identifier and string are str objects (C's PyObject*, see the
    top of the file), constant is internal/ast's ConstantValue, and the
    node types are internal/ast's."""
    if name in ("identifier", "string"):
        return "Value"
    if name == "constant":
        return "ast.ConstantValue"
    if name == "int":
        return "int"
    return "ast.%sTy" % camel(name)


def null_of(name):
    """Return C's NULL for a value of the Go type of name."""
    if name in ("identifier", "string"):
        return "NULL"
    return "nil"


def reflow_c_string(s, depth):
    """Return the Go string literal of s, a line of source per line of s."""
    s = s.replace("\\", "\\\\").replace('"', '\\"')
    lines = s.split("\n")
    parts = ['"%s\\n"' % line for line in lines[:-1]] + ['"%s"' % lines[-1]]
    return (" +\n" + "\t" * depth).join(parts)


def is_simple(sum_type):
    """Return True if a sum is a simple.

    A sum is simple if its types have no fields and itself
    doesn't have any attributes. Instances of these types are
    cached at C level, and they act like singletons when propagating
    parser generated nodes into Python level, e.g.
    unaryop = Invert | Not | UAdd | USub
    """

    return not (
        sum_type.attributes or
        any(constructor.fields for constructor in sum_type.types)
    )


def asdl_of(name, obj):
    if isinstance(obj, asdl.Product) or isinstance(obj, asdl.Constructor):
        fields = ", ".join(map(str, obj.fields))
        if fields:
            fields = "({})".format(fields)
        return "{}{}".format(name, fields)
    else:
        if is_simple(obj):
            types = " | ".join(type.name for type in obj.types)
        else:
            sep = "\n{}| ".format(" " * (len(name) + 1))
            types = sep.join(
                asdl_of(type.name, type) for type in obj.types
            )
        return "{} = {}".format(name, types)


class EmitVisitor(asdl.VisitorBase):
    """Visit that emits lines"""

    def __init__(self, file, metadata=None):
        self.file = file
        self._metadata = metadata
        super(EmitVisitor, self).__init__()

    def emit(self, s, depth, reflow=True):
        # orochi: no reflowing: gofmt formats the file.
        if s:
            s = "\t" * depth + s
        self.file.write(s + "\n")

    @property
    def metadata(self):
        if self._metadata is None:
            raise ValueError(
                "%s was expecting to be annotated with metadata"
                % type(self).__name__
            )
        return self._metadata

    @metadata.setter
    def metadata(self, value):
        self._metadata = value


class MetadataVisitor(asdl.VisitorBase):
    ROOT_TYPE = "AST"

    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)

        # Metadata:
        #    - simple_sums: Tracks the list of compound type
        #                   names where all the constructors
        #                   belonging to that type lack of any
        #                   fields.
        #    - identifiers: All identifiers used in the AST declarations
        #    - singletons:  List of all constructors that originates from
        #                   simple sums.
        #    - types:       List of all top level type names
        #
        self.metadata = types.SimpleNamespace(
            simple_sums=set(),
            identifiers=set(),
            singletons=set(),
            types={self.ROOT_TYPE},
        )

    def visitModule(self, mod):
        for dfn in mod.dfns:
            self.visit(dfn)

    def visitType(self, type):
        self.visit(type.value, type.name)

    def visitSum(self, sum, name):
        self.metadata.types.add(name)

        simple_sum = is_simple(sum)
        if simple_sum:
            self.metadata.simple_sums.add(name)

        for constructor in sum.types:
            if simple_sum:
                self.metadata.singletons.add(constructor.name)
            self.visitConstructor(constructor)
        self.visitFields(sum.attributes)

    def visitConstructor(self, constructor):
        self.metadata.types.add(constructor.name)
        self.visitFields(constructor.fields)

    def visitProduct(self, product, name):
        self.metadata.types.add(name)
        self.visitFields(product.attributes)
        self.visitFields(product.fields)

    def visitFields(self, fields):
        for field in fields:
            self.visitField(field)

    def visitField(self, field):
        self.metadata.identifiers.add(field.name)


def ast_func_name(name):
    return f"_PyAST_{name}"


class PrototypeVisitor(EmitVisitor):
    """Generate function prototypes for the .h file

    orochi: Go needs no prototypes; FunctionVisitor uses the rest."""

    def visitModule(self, mod):
        for dfn in mod.dfns:
            self.visit(dfn)

    def visitType(self, type):
        self.visit(type.value, type.name)

    def visitSum(self, sum, name):
        if is_simple(sum):
            pass # XXX
        else:
            for t in sum.types:
                self.visit(t, name, sum.attributes)

    def get_args(self, fields):
        """Return list of C argument info, one for each field.

        Argument info is 3-tuple of a C type, variable name, and flag
        that is true if type can be NULL.

        orochi: the Go type, and a fourth item, the field, for the
        conversions of identifiers and strings to Go strings."""
        args = []
        unnamed = {}
        for f in fields:
            if f.name is None:
                name = f.type
                c = unnamed[name] = unnamed.get(name, 0) + 1
                if c > 1:
                    name = "name%d" % (c - 1)
            else:
                name = f.name
            if f.seq:
                ctype = "[]" + get_c_type(f.type)
            else:
                ctype = get_c_type(f.type)
            args.append((ctype, name, f.opt or f.seq, f))
        return args

    def visitConstructor(self, cons, type, attrs):
        args = self.get_args(cons.fields)
        attrs = self.get_args(attrs)
        ctype = get_c_type(type)
        self.emit_function(cons.name, ctype, args, attrs)

    def emit_function(self, name, ctype, args, attrs, union=True):
        raise NotImplementedError("orochi: no prototypes in Go")

    def visitProduct(self, prod, name):
        self.emit_function(name, get_c_type(name),
                           self.get_args(prod.fields),
                           self.get_args(prod.attributes),
                           union=False)


class FunctionVisitor(PrototypeVisitor):
    """Visitor to generate constructor functions for AST."""

    def emit_function(self, name, ctype, args, attrs, union=True):
        def emit(s, depth=0, reflow=True):
            self.emit(s, depth, reflow)
        argstr = ", ".join(["%s %s" % (go_name(aname), atype)
                            for atype, aname, opt, f in args + attrs])
        if argstr:
            argstr = ", " + argstr
        emit("// %s returns a new %s node, or nil with ValueError when a" % (ast_func_name(name), name))
        emit("// required field is missing.")
        emit("func %s(ts *ThreadState%s) %s {" % (ast_func_name(name), argstr, ctype))
        for argtype, argname, opt, f in args:
            if not opt and argtype != "int":
                if argtype == "Value":
                    cond = "%s.IsNULL()" % go_name(argname)
                elif f.type in self.metadata.simple_sums:
                    cond = "%s == 0" % go_name(argname)
                else:
                    cond = "%s == nil" % go_name(argname)
                emit("if %s {" % cond, 1)
                msg = "field '%s' is required for %s" % (argname, name)
                emit('PyErr_SetString(ts, PyExc_ValueError, "%s")' % msg,
                     2, reflow=False)
                emit("return nil", 2)
                emit("}", 1)
        if union:
            self.emit_body_union(name, args, attrs)
        else:
            self.emit_body_struct(name, args, attrs)
        emit("}")
        emit("")

    def go_args(self, args, attrs):
        """Return the arguments of internal/ast's PyAST_<Name>."""
        out = []
        for argtype, argname, opt, f in args:
            n = go_name(argname)
            if f.type == "identifier":
                n = ("astIdentifiers(%s)" if f.seq else "astIdentifier(%s)") % n
            elif f.type == "string":
                n = ("astOptionalString(%s)" if f.opt else "astString(%s)") % n
            out.append(n)
        for argtype, argname, opt, f in attrs:
            out.append(go_name(argname))
        return ", ".join(out)

    def emit_body_union(self, name, args, attrs):
        def emit(s, depth=0, reflow=True):
            self.emit(s, depth, reflow)
        emit("return ast.PyAST_%s(%s)" % (name, self.go_args(args, attrs)), 1)

    def emit_body_struct(self, name, args, attrs):
        def emit(s, depth=0, reflow=True):
            self.emit(s, depth, reflow)
        emit("return ast.PyAST_%s(%s)" % (name, self.go_args(args, attrs)), 1)


class PickleVisitor(EmitVisitor):

    def visitModule(self, mod):
        for dfn in mod.dfns:
            self.visit(dfn)

    def visitType(self, type):
        self.visit(type.value, type.name)

    def visitSum(self, sum, name):
        pass

    def visitProduct(self, sum, name):
        pass

    def visitConstructor(self, cons, name):
        pass

    def visitField(self, sum):
        pass


class Obj2ModPrototypeVisitor(PickleVisitor):
    """orochi: Go needs no prototypes of obj2ast_*."""


class Obj2ModVisitor(PickleVisitor):

    attribute_special_defaults = {
        "end_lineno": "lineno",
        "end_col_offset": "col_offset",
    }

    @contextmanager
    def recursive_call(self, node, level):
        self.emit('if _Py_EnterRecursiveVisit(ts, " while traversing \'%s\' node") != 0 {' % node, level, reflow=False)
        self.emit('goto failed', level + 1)
        self.emit('}', level)
        yield
        self.emit('_Py_LeaveRecursiveCall(ts)', level)

    def funcHeader(self, name):
        ctype = get_c_type(name)
        self.emit("func obj2ast_%s(ts *ThreadState, state *ast_state, obj Value, out *%s) int {" % (name, ctype), 0)
        self.emit("var isinstance int", 1)
        self.emit("", 0)

    def sumTrailer(self, name, add_label=False):
        self.emit("", 0)
        # there's really nothing more we can do if this fails ...
        error = "expected some sort of %s, but got %%R" % name
        format = "PyErr_Format(ts, PyExc_TypeError, \"%s\", obj)"
        self.emit(format % error, 1, reflow=False)
        if add_label:
            self.emit("failed:", 0)
        self.emit("return -1", 1)
        self.emit("}", 0)
        self.emit("", 0)

    def simpleSum(self, sum, name):
        self.funcHeader(name)
        for t in sum.types:
            line = ("isinstance = PyObject_IsInstance(ts, obj, "
                    "state.%s_type)")
            self.emit(line % (t.name,), 1)
            self.emit("if isinstance == -1 {", 1)
            self.emit("return -1", 2)
            self.emit("}", 1)
            self.emit("if isinstance != 0 {", 1)
            self.emit("*out = ast.%s" % t.name, 2)
            self.emit("return 0", 2)
            self.emit("}", 1)
        self.sumTrailer(name)

    def buildArgs(self, fields):
        return ", ".join(["ts"] + [go_name(f) for f in fields])

    def complexSum(self, sum, name):
        self.funcHeader(name)
        self.emit("var tmp Value", 1)
        self.emit("var tp Value", 1)
        for a in sum.attributes:
            self.visitAttributeDeclaration(a, name, sum=sum)
        self.emit("", 0)
        # XXX: should we only do this for 'expr'?
        self.emit("if Is(obj, Py_None) {", 1)
        self.emit("*out = nil", 2)
        self.emit("return 0", 2)
        self.emit("}", 1)
        for a in sum.attributes:
            self.visitField(a, name, sum=sum, depth=1)
        for t in sum.types:
            self.emit("tp = state.%s_type" % (t.name,), 1)
            self.emit("isinstance = PyObject_IsInstance(ts, obj, tp)", 1)
            self.emit("if isinstance == -1 {", 1)
            self.emit("return -1", 2)
            self.emit("}", 1)
            self.emit("if isinstance != 0 {", 1)
            for f in t.fields:
                self.visitFieldDeclaration(f, t.name, sum=sum, depth=2)
            self.emit("", 0)
            for f in t.fields:
                self.visitField(f, t.name, sum=sum, depth=2)
            args = [f.name for f in t.fields] + [a.name for a in sum.attributes]
            self.emit("*out = %s(%s)" % (ast_func_name(t.name), self.buildArgs(args)), 2)
            self.emit("if *out == nil {", 2)
            self.emit("goto failed", 3)
            self.emit("}", 2)
            self.emit("return 0", 2)
            self.emit("}", 1)
        self.sumTrailer(name, True)

    def visitAttributeDeclaration(self, a, name, sum=sum):
        ctype = get_c_type(a.type)
        self.emit("var %s %s" % (go_name(a.name), ctype), 1)

    def visitSum(self, sum, name):
        if is_simple(sum):
            self.simpleSum(sum, name)
        else:
            self.complexSum(sum, name)

    def visitProduct(self, prod, name):
        ctype = get_c_type(name)
        self.emit("func obj2ast_%s(ts *ThreadState, state *ast_state, obj Value, out *%s) int {" % (name, ctype), 0)
        self.emit("var tmp Value", 1)
        for f in prod.fields:
            self.visitFieldDeclaration(f, name, prod=prod, depth=1)
        for a in prod.attributes:
            self.visitFieldDeclaration(a, name, prod=prod, depth=1)
        self.emit("", 0)
        for f in prod.fields:
            self.visitField(f, name, prod=prod, depth=1)
        for a in prod.attributes:
            self.visitField(a, name, prod=prod, depth=1)
        args = [f.name for f in prod.fields]
        args.extend([a.name for a in prod.attributes])
        self.emit("*out = %s(%s)" % (ast_func_name(name), self.buildArgs(args)), 1)
        self.emit("if *out == nil {", 1)
        self.emit("goto failed", 2)
        self.emit("}", 1)
        self.emit("return 0", 1)
        self.emit("failed:", 0)
        self.emit("return -1", 1)
        self.emit("}", 0)
        self.emit("", 0)

    def visitFieldDeclaration(self, field, name, sum=None, prod=None, depth=0):
        ctype = get_c_type(field.type)
        if field.seq:
            # orochi: C's asdl_int_seq of a simple sum is a slice of its
            # Go type, as every other sequence.
            self.emit("var %s []%s" % (go_name(field.name), ctype), depth)
        else:
            self.emit("var %s %s" % (go_name(field.name), ctype), depth)

    def isNumeric(self, field):
        return get_c_type(field.type) in ("int", "bool")

    def isSimpleType(self, field):
        return field.type in self.metadata.simple_sums or self.isNumeric(field)

    def visitField(self, field, name, sum=None, prod=None, depth=0):
        ctype = get_c_type(field.type)
        line = "if PyObject_GetOptionalAttr(ts, obj, state.%s, &tmp) < 0 {"
        self.emit(line % go_name(field.name), depth)
        self.emit("return -1", depth+1)
        self.emit("}", depth)
        if field.seq:
            self.emit("if tmp.IsNULL() {", depth)
            self.emit("tmp = PyList_New(0).value()", depth+1)
            self.emit("}", depth)
            self.emit("{", depth)
        else:
            if not field.opt:
                self.emit("if tmp.IsNULL() {", depth)
                message = "required field \\\"%s\\\" missing from %s" % (field.name, name)
                format = "PyErr_SetString(ts, PyExc_TypeError, \"%s\")"
                self.emit(format % message, depth+1, reflow=False)
                self.emit("return -1", depth+1)
            else:
                self.emit("if tmp.IsNULL() || Is(tmp, Py_None) {", depth)
                self.emit("tmp = NULL", depth+1)
                if self.isNumeric(field):
                    if field.name in self.attribute_special_defaults:
                        self.emit(
                            "%s = %s" % (go_name(field.name), self.attribute_special_defaults[field.name]),
                            depth+1,
                        )
                    else:
                        self.emit("%s = 0" % go_name(field.name), depth+1)
                elif not self.isSimpleType(field):
                    self.emit("%s = %s" % (go_name(field.name), null_of(field.type)), depth+1)
                else:
                    raise TypeError("could not determine the default value for %s" % field.name)
            self.emit("} else {", depth)

        self.emit("var res int", depth+1)
        if field.seq:
            self.emit("var len int", depth+1)
            self.emit("var i int", depth+1)
            self.emit("if !PyList_Check(tmp) {", depth+1)
            self.emit("PyErr_Format(ts, PyExc_TypeError, \"%s field \\\"%s\\\" must "
                      "be a list, not a %%.200s\", _PyType_Name(Py_TYPE(tmp)))" %
                      (name, field.name),
                      depth+2, reflow=False)
            self.emit("goto failed", depth+2)
            self.emit("}", depth+1)
            self.emit("len = PyList_GET_SIZE(asList(tmp))", depth+1)
            self.emit("%s = make([]%s, len)" % (go_name(field.name), ctype), depth+1)
            self.emit("for i = 0; i < len; i++ {", depth+1)
            self.emit("var val %s" % ctype, depth+2)
            self.emit("tmp2 := PyList_GET_ITEM(asList(tmp), i)", depth+2)
            with self.recursive_call(name, depth+2):
                self.emit("res = obj2ast_%s(ts, state, tmp2, &val)" %
                          field.type, depth+2, reflow=False)
            self.emit("if res != 0 {", depth+2)
            self.emit("goto failed", depth+3)
            self.emit("}", depth+2)
            self.emit("if len != PyList_GET_SIZE(asList(tmp)) {", depth+2)
            self.emit("PyErr_SetString(ts, PyExc_RuntimeError, \"%s field \\\"%s\\\" "
                      "changed size during iteration\")" %
                      (name, field.name),
                      depth+3, reflow=False)
            self.emit("goto failed", depth+3)
            self.emit("}", depth+2)
            self.emit("%s[i] = val" % go_name(field.name), depth+2)
            self.emit("}", depth+1)
        else:
            with self.recursive_call(name, depth+1):
                self.emit("res = obj2ast_%s(ts, state, tmp, &%s)" %
                          (field.type, go_name(field.name)), depth+1)
            self.emit("if res != 0 {", depth+1)
            self.emit("goto failed", depth+2)
            self.emit("}", depth+1)

        self.emit("tmp = NULL", depth+1)
        self.emit("}", depth)


class SequenceConstructorVisitor(EmitVisitor):
    """orochi: Go's slices need no constructors (GENERATE_ASDL_SEQ_CONSTRUCTOR)."""

    def visitModule(self, mod):
        pass


class PyTypesDeclareVisitor(PickleVisitor):

    def visitProduct(self, prod, name):
        # orochi: Go needs no prototype of ast2obj_<name>.
        if prod.attributes:
            self.emit("var %s_attributes = []string{" % name, 0)
            for a in prod.attributes:
                self.emit('"%s",' % a.name, 1)
            self.emit("}", 0)
        if prod.fields:
            self.emit("var %s_fields = []string{" % name, 0)
            for f in prod.fields:
                self.emit('"%s",' % f.name, 1)
            self.emit("}", 0)

    def visitSum(self, sum, name):
        if sum.attributes:
            self.emit("var %s_attributes = []string{" % name, 0)
            for a in sum.attributes:
                self.emit('"%s",' % a.name, 1)
            self.emit("}", 0)
        for t in sum.types:
            self.visitConstructor(t, name)

    def visitConstructor(self, cons, name):
        if cons.fields:
            self.emit("var %s_fields = []string{" % cons.name, 0)
            for t in cons.fields:
                self.emit('"%s",' % t.name, 1)
            self.emit("}", 0)


class AnnotationsVisitor(PickleVisitor):
    def visitModule(self, mod):
        self.emit("", 0)
        self.emit("// add_ast_annotations sets _field_types and __annotations__ of the", 0)
        self.emit("// node classes. It returns 1, or 0 with an exception set.", 0)
        self.emit("func add_ast_annotations(ts *ThreadState, state *ast_state) int {", 0)
        self.emit("var cond bool", 1)
        for dfn in mod.dfns:
            self.visit(dfn)
        self.emit("return 1", 1)
        self.emit("}", 0)

    def visitProduct(self, prod, name):
        self.emit_annotations(name, prod.fields)

    def visitSum(self, sum, name):
        for t in sum.types:
            self.visitConstructor(t, name)

    def visitConstructor(self, cons, name):
        self.emit_annotations(cons.name, cons.fields)

    def emit_annotations(self, name, fields):
        self.emit(f"{name}_annotations := PyDict_New()", 1)
        for field in fields:
            self.emit("{", 1)
            if field.type in builtin_type_to_c_type:
                self.emit(f"type_ := typeValue(&{builtin_type_to_c_type[field.type]})", 2)
            else:
                self.emit(f"type_ := state.{field.type}_type", 2)
            if field.opt:
                self.emit("type_ = _Py_union_type_or(ts, type_, Py_None)", 2)
                self.emit("cond = !type_.IsNULL()", 2)
                self.emit_annotations_error(name, 2)
            elif field.seq:
                self.emit("type_ = Py_GenericAlias(ts, typeValue(&PyList_Type), type_)", 2)
                self.emit("cond = !type_.IsNULL()", 2)
                self.emit_annotations_error(name, 2)
            self.emit(f"cond = PyDict_SetItemString(ts, {name}_annotations, \"{field.name}\", type_) == 0", 2)
            self.emit_annotations_error(name, 2)
            self.emit("}", 1)
        self.emit(f'cond = PyObject_SetAttrString(ts, state.{name}_type, "_field_types", {name}_annotations) == 0', 1)
        self.emit_annotations_error(name, 1)
        self.emit(f'cond = PyObject_SetAttrString(ts, state.{name}_type, "__annotations__", {name}_annotations) == 0', 1)
        self.emit_annotations_error(name, 1)

    def emit_annotations_error(self, name, depth):
        self.emit("if !cond {", depth)
        self.emit("return 0", depth + 1)
        self.emit("}", depth)


class PyTypesVisitor(PickleVisitor):

    def visitModule(self, mod):
        # orochi: the fixed text that asdl_c.py prints here, from AST_object
        # to add_ast_fields, is hand-translated in internal/vm/python_ast.go.
        self.emit("", 0)
        self.emit("// init_types makes the types of the _ast module and the singletons of", 0)
        self.emit("// its simple sums, and the rest of the state (get_ast_state runs it", 0)
        self.emit("// once per interpreter). It returns 0, or -1 with an exception set.", 0)
        self.emit("func init_types(ts *ThreadState, arg any) int {", 0)
        self.emit("state := arg.(*ast_state)", 1)
        self.emit("if init_identifiers(ts, state) < 0 {", 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit("AST_type := PyType_FromModuleAndSpec(ts, NULL, &AST_type_spec, nil)", 1)
        self.emit("if AST_type == nil {", 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit("state.AST_type = typeValue(AST_type)", 1)
        self.emit("state.abstract_types = PySet_New(ts, NULL)", 1)
        self.emit("if state.abstract_types.IsNULL() {", 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit("if PySet_Add(ts, state.abstract_types, state.AST_type) < 0 {", 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit("if add_ast_fields(ts, state) < 0 {", 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        for dfn in mod.dfns:
            self.visit(dfn)
        self.emit("if add_ast_annotations(ts, state) == 0 {", 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit("return 0", 1)
        self.emit("}", 0)

    def visitProduct(self, prod, name):
        if prod.fields:
            fields = name+"_fields"
        else:
            fields = "nil"
        self.emit('state.%s_type = make_type(ts, state, "%s", state.AST_type, %s, %d,' %
                        (name, name, fields, len(prod.fields)), 1)
        self.emit('%s)' % reflow_c_string(asdl_of(name, prod), 2), 2, reflow=False)
        self.emit("if state.%s_type.IsNULL() {" % name, 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        if prod.attributes:
            self.emit("if add_attributes(ts, state, state.%s_type, %s_attributes, %d) < 0 {" %
                            (name, name, len(prod.attributes)), 1)
        else:
            self.emit("if add_attributes(ts, state, state.%s_type, nil, 0) < 0 {" % name, 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit_defaults(name, prod.fields, 1)
        self.emit_defaults(name, prod.attributes, 1)

    def visitSum(self, sum, name):
        self.emit('state.%s_type = make_type(ts, state, "%s", state.AST_type, nil, 0,' %
                  (name, name), 1)
        self.emit('%s)' % reflow_c_string(asdl_of(name, sum), 2), 2, reflow=False)
        self.emit("if state.%s_type.IsNULL() {" % name, 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        if sum.attributes:
            self.emit("if add_attributes(ts, state, state.%s_type, %s_attributes, %d) < 0 {" %
                            (name, name, len(sum.attributes)), 1)
        else:
            self.emit("if add_attributes(ts, state, state.%s_type, nil, 0) < 0 {" % name, 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit("if PySet_Add(ts, state.abstract_types, state.%s_type) < 0 {" % name, 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit_defaults(name, sum.attributes, 1)
        simple = is_simple(sum)
        for t in sum.types:
            self.visitConstructor(t, name, simple)

    def visitConstructor(self, cons, name, simple):
        if cons.fields:
            fields = cons.name+"_fields"
        else:
            fields = "nil"
        self.emit('state.%s_type = make_type(ts, state, "%s", state.%s_type, %s, %d,' %
                            (cons.name, cons.name, name, fields, len(cons.fields)), 1)
        self.emit('%s)' % reflow_c_string(asdl_of(cons.name, cons), 2), 2, reflow=False)
        self.emit("if state.%s_type.IsNULL() {" % cons.name, 1)
        self.emit("return -1", 2)
        self.emit("}", 1)
        self.emit_defaults(cons.name, cons.fields, 1)
        if simple:
            self.emit("state.%s_singleton = PyType_GenericNew(ts, "
                      "asType(state.%s_type), nil, nil)" %
                             (cons.name, cons.name), 1)
            self.emit("if state.%s_singleton.IsNULL() {" % cons.name, 1)
            self.emit("return -1", 2)
            self.emit("}", 1)

    def emit_defaults(self, name, fields, depth):
        for field in fields:
            if field.opt:
                self.emit('if PyObject_SetAttr(ts, state.%s_type, state.%s, Py_None) == -1 {' %
                            (name, go_name(field.name)), depth)
                self.emit("return -1", depth+1)
                self.emit("}", depth)


class ASTModuleVisitor(PickleVisitor):

    def visitModule(self, mod):
        self.emit("// astmodule_exec fills in the _ast module m.", 0)
        self.emit("func astmodule_exec(ts *ThreadState, m Value) int {", 0)
        self.emit('state := get_ast_state(ts)', 1)
        self.emit('if state == nil {', 1)
        self.emit('return -1', 2)
        self.emit('}', 1)
        self.emit('if PyModule_AddObjectRef(ts, m, "AST", state.AST_type) < 0 {', 1)
        self.emit('return -1', 2)
        self.emit('}', 1)
        # orochi: PyModule_AddIntMacro(m, X) is
        # PyModule_AddIntConstant(m, "X", X).
        self.emit('if PyModule_AddIntConstant(ts, m, "PyCF_ALLOW_TOP_LEVEL_AWAIT", PyCF_ALLOW_TOP_LEVEL_AWAIT) < 0 {', 1)
        self.emit("return -1", 2)
        self.emit('}', 1)
        self.emit('if PyModule_AddIntConstant(ts, m, "PyCF_ONLY_AST", PyCF_ONLY_AST) < 0 {', 1)
        self.emit("return -1", 2)
        self.emit('}', 1)
        self.emit('if PyModule_AddIntConstant(ts, m, "PyCF_TYPE_COMMENTS", PyCF_TYPE_COMMENTS) < 0 {', 1)
        self.emit("return -1", 2)
        self.emit('}', 1)
        self.emit('if PyModule_AddIntConstant(ts, m, "PyCF_OPTIMIZED_AST", PyCF_OPTIMIZED_AST) < 0 {', 1)
        self.emit("return -1", 2)
        self.emit('}', 1)
        for dfn in mod.dfns:
            self.visit(dfn)
        self.emit("return 0", 1)
        self.emit("}", 0)
        self.emit("", 0)
        # orochi: astmodule_slots, _astmodule and PyInit__ast are in
        # internal/vm/python_ast.go.

    def visitProduct(self, prod, name):
        self.addObj(name)

    def visitSum(self, sum, name):
        self.addObj(name)
        for t in sum.types:
            self.visitConstructor(t, name)

    def visitConstructor(self, cons, name):
        self.addObj(cons.name)

    def addObj(self, name):
        self.emit("if PyModule_AddObjectRef(ts, m, \"%s\", "
                  "state.%s_type) < 0 {" % (name, name), 1)
        self.emit("return -1", 2)
        self.emit('}', 1)


class StaticVisitor(PickleVisitor):
    CODE = '''Very simple, always emit this static code.  Override CODE'''

    def visit(self, object):
        self.emit(self.CODE, 0, reflow=False)


class ObjVisitor(PickleVisitor):

    def func_begin(self, name):
        ctype = get_c_type(name)
        self.emit("func ast2obj_%s(ts *ThreadState, state *ast_state, o %s) Value {" % (name, ctype), 0)
        self.emit("var result, value Value", 1)
        self.emit("var tp *TypeObject", 1)
        self.emit('if o == nil {', 1)
        self.emit("return Py_None", 2)
        self.emit("}", 1)
        # orochi: Py_EnterRecursiveCall is _Py_EnterRecursiveCall.
        self.emit('if _Py_EnterRecursiveCall(ts, "during  ast construction") != 0 {', 1)
        self.emit("return NULL", 2)
        self.emit("}", 1)

    def func_end(self):
        self.emit("_Py_LeaveRecursiveCall(ts)", 1)
        self.emit("return result", 1)
        self.emit("failed:", 0)
        self.emit("_Py_LeaveRecursiveCall(ts)", 1)
        self.emit("return NULL", 1)
        self.emit("}", 0)
        self.emit("", 0)

    def visitSum(self, sum, name):
        if is_simple(sum):
            self.simpleSum(sum, name)
            return
        self.func_begin(name)
        self.emit("switch o.NodeKind() {", 1)
        for i in range(len(sum.types)):
            t = sum.types[i]
            self.visitConstructor(t, i + 1, name)
        self.emit("}", 1)
        for a in sum.attributes:
            self.emit("value = ast2obj_%s(ts, state, o.GetLoc().%s)" % (a.type, camel(a.name)), 1)
            self.emit("if value.IsNULL() {", 1)
            self.emit("goto failed", 2)
            self.emit("}", 1)
            self.emit('if PyObject_SetAttr(ts, result, state.%s, value) < 0 {' % go_name(a.name), 1)
            self.emit('goto failed', 2)
            self.emit("}", 1)
        self.func_end()

    def simpleSum(self, sum, name):
        self.emit("func ast2obj_%s(ts *ThreadState, state *ast_state, o %s) Value {" % (name, get_c_type(name)), 0)
        self.emit("switch o {", 1)
        for t in sum.types:
            self.emit("case ast.%s:" % t.name, 1)
            self.emit("return state.%s_singleton" % t.name, 2)
        self.emit("}", 1)
        self.emit('panic("unreachable") // Py_UNREACHABLE()', 1)
        self.emit("}", 0)

    def visitProduct(self, prod, name):
        self.func_begin(name)
        self.emit("tp = asType(state.%s_type)" % name, 1)
        self.emit("result = PyType_GenericNew(ts, tp, nil, nil)", 1)
        self.emit("if result.IsNULL() {", 1)
        self.emit("// orochi: C returns without Py_LeaveRecursiveCall, which does", 2)
        self.emit("// nothing in CPython; orochi counts the calls.", 2)
        self.emit("_Py_LeaveRecursiveCall(ts)", 2)
        self.emit("return NULL", 2)
        self.emit("}", 1)
        for field in prod.fields:
            self.visitField(field, name, 1, True)
        for a in prod.attributes:
            self.emit("value = ast2obj_%s(ts, state, o.%s)" % (a.type, camel(a.name)), 1)
            self.emit("if value.IsNULL() {", 1)
            self.emit("goto failed", 2)
            self.emit("}", 1)
            self.emit("if PyObject_SetAttr(ts, result, state.%s, value) < 0 {" % go_name(a.name), 1)
            self.emit('goto failed', 2)
            self.emit("}", 1)
        self.func_end()

    def visitConstructor(self, cons, enum, name):
        self.emit("case ast.%s_kind:" % cons.name, 1)
        if cons.fields:
            # orochi: C's o->v.<Name>.
            self.emit("v := o.(*ast.%s)" % cons.name, 2)
        self.emit("tp = asType(state.%s_type)" % cons.name, 2)
        self.emit("result = PyType_GenericNew(ts, tp, nil, nil)", 2)
        self.emit("if result.IsNULL() {", 2)
        self.emit("goto failed", 3)
        self.emit("}", 2)
        for f in cons.fields:
            self.visitField(f, cons.name, 2, False)

    def visitField(self, field, name, depth, product):
        def emit(s, d):
            self.emit(s, depth + d)
        if product:
            value = "o.%s" % camel(field.name)
        else:
            value = "v.%s" % camel(field.name)
        self.set(field, value, depth)
        emit("if value.IsNULL() {", 0)
        emit("goto failed", 1)
        emit("}", 0)
        emit("if PyObject_SetAttr(ts, result, state.%s, value) == -1 {" % go_name(field.name), 0)
        emit("goto failed", 1)
        emit("}", 0)

    def set(self, field, value, depth):
        if field.seq:
            if field.type in self.metadata.simple_sums:
                # While the sequence elements are stored as void*,
                # simple sums expects an enum
                self.emit("{", depth)
                self.emit("n := len(%s)" % value, depth+1)
                self.emit("value = PyList_New(n).value()", depth+1)
                self.emit("for i := 0; i < n; i++ {", depth+1)
                # This cannot fail, so no need for error handling
                self.emit(
                    "PyList_SET_ITEM(asList(value), i, ast2obj_{0}(ts, state, {1}[i]))".format(
                        field.type,
                        value
                    ),
                    depth + 2,
                    reflow=False,
                )
                self.emit("}", depth+1)
                self.emit("}", depth)
            else:
                self.emit("value = ast2obj_list(ts, state, %s, ast2obj_%s)" % (value, field.type), depth)
        else:
            func = "ast2obj_%s" % field.type
            # orochi: internal/ast holds an absent identifier as the empty
            # string and an absent string as nil (see python_ast.go).
            if field.opt and field.type in ("identifier", "string"):
                func = "ast2obj_optional_%s" % field.type
            self.emit("value = %s(ts, state, %s)" % (func, value), depth, reflow=False)


class PartingShots(StaticVisitor):
    """orochi: CODE (PyAST_mod2obj, PyAst_CheckMode, PyAST_obj2mod and
    PyAST_Check) is hand-translated in internal/vm/python_ast.go."""

    CODE = ""


class ChainOfVisitors:
    def __init__(self, *visitors, metadata = None):
        self.visitors = visitors
        self.metadata = metadata

    def visit(self, object):
        for v in self.visitors:
            v.metadata = self.metadata
            v.visit(object)
            v.emit("", 0)


def generate_ast_state(module_state, f):
    f.write('// ast_state is the state of the _ast module (struct ast_state of\n')
    f.write('// Include/internal/pycore_ast_state.h): the node classes, the singletons\n')
    f.write('// of the simple sums and the interned names. Each interpreter has one\n')
    f.write('// (Interpreter.ast).\n')
    f.write('type ast_state struct {\n')
    f.write('    once _PyOnceFlag\n')
    f.write('    finalized int\n')
    for s in module_state:
        f.write('    ' + go_name(s) + ' Value\n')
    f.write('}\n')


def generate_ast_fini(module_state, f):
    f.write("\n")
    f.write("// _PyAST_Fini clears the state of the _ast module of interp, which is\n")
    f.write("// being finalized.\n")
    f.write("func _PyAST_Fini(interp *Interpreter) {\n")
    f.write("    state := &interp.ast\n\n")
    for s in module_state:
        f.write("    state." + go_name(s) + ' = NULL\n')
    f.write("\n")
    f.write("    state.finalized = 1\n")
    f.write("    state.once.v.Store(0) // state->once = (_PyOnceFlag){0};\n")
    f.write("}\n\n")


def generate_module_def(mod, metadata, f):
    # Gather all the data needed for ModuleSpec
    state_strings = {
        "ast",
        "_fields",
        "__match_args__",
        "__doc__",
        "__dict__",
        "__module__",
        "_attributes",
        *metadata.identifiers
    }

    module_state = state_strings.copy()
    module_state.update(
        "%s_singleton" % singleton
        for singleton in metadata.singletons
    )
    module_state.update(
        "%s_type" % type
        for type in metadata.types
    )
    module_state.add("abstract_types")

    state_strings = sorted(state_strings)
    module_state = sorted(module_state)

    generate_ast_state(module_state, f)

    # orochi: get_ast_state is hand-translated in internal/vm/python_ast.go.

    generate_ast_fini(module_state, f)

    f.write('// init_identifiers interns the names that state holds.\n')
    f.write('// orochi: interning cannot fail (no memory errors), so C\'s checks\n')
    f.write('// for NULL disappear.\n')
    f.write('func init_identifiers(ts *ThreadState, state *ast_state) int {\n')
    for identifier in state_strings:
        f.write('    state.' + go_name(identifier))
        f.write(' = PyUnicode_InternFromString(ts, "')
        f.write(identifier + '").value()\n')
    f.write('    return 0\n')
    f.write('}\n\n')


def write_source(mod, metadata, f):
    generate_module_def(mod, metadata, f)

    v = ChainOfVisitors(
        SequenceConstructorVisitor(f),
        PyTypesDeclareVisitor(f),
        AnnotationsVisitor(f),
        PyTypesVisitor(f),
        Obj2ModPrototypeVisitor(f),
        FunctionVisitor(f),
        ObjVisitor(f),
        Obj2ModVisitor(f),
        ASTModuleVisitor(f),
        PartingShots(f),
        metadata=metadata
    )
    v.visit(mod)


HEADER = """\
// Code generated by tools/asdlgen/asdl_vm.py from Parser/Python.asdl of CPython 3.15.3. DO NOT EDIT.
// To regenerate: go generate ./internal/vm (the directive is in python_ast.go).

// The generated part of Python/Python-ast.c of CPython 3.15.3: the state of
// the _ast module, its types, the checks of the node constructors and the
// conversions between internal/ast's tree and AST objects. The fixed part is
// python_ast.go. See tools/asdlgen/asdl_vm.py for how this differs from
// Python-ast.c.

package vm

import "github.com/i2y/orochi/internal/ast"

"""


def main(input_filename, out):
    mod = asdl.parse(input_filename)
    if not asdl.check(mod):
        sys.exit(1)

    metadata_visitor = MetadataVisitor()
    metadata_visitor.visit(mod)
    metadata = metadata_visitor.metadata

    with open(out, "w") as f:
        f.write(HEADER)
        write_source(mod, metadata, f)
    subprocess.run(["gofmt", "-w", out], check=True)


if __name__ == "__main__":
    main(os.path.join(sys.argv[1], "Python.asdl"), sys.argv[2])
