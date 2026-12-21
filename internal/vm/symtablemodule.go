// Translates Modules/symtablemodule.c and Modules/clinic/symtablemodule.c.h
// of CPython 3.15.3, with the PySTEntry_Type of Python/symtable.c: the
// built-in module _symtable, whose symtable() parses and analyzes source
// with the compiler's symbol table (internal/symtable) and returns its top
// entry.
//
// orochi: how this differs from CPython:
//   - The entry of an internal/symtable PySTEntryObject (the compiler's
//     own, in Go) is a stEntry object whose members are converted once,
//     recursively: symbols is a real dict of the entry's flags, children a
//     list of the child entries' objects. CPython's entries ARE the
//     objects (the compiler builds them as Python objects); the conversion
//     is the same graph.
//   - ste_id is the entry's synthetic key (internal/symtable keys the
//     blocks by a synthetic integer, not the AST node's address): an
//     arbitrary integer, as CPython's pointer-derived one is.
//   - The module has no state.
//   - symtable_init_constants is an exec in CPython; the constants go in
//     here at module creation, as the other modules' do.

package vm

import (
	"strings"

	"github.com/i2y/orochi/internal/symtable"
)

// stEntry is a symtable entry: the Python view of an internal/symtable
// PySTEntryObject.
type stEntry struct {
	Object

	id       Value // int
	name     Value // str
	symbols  Value // dict of str to int
	varnames Value // list of str
	children Value // list of stEntry
	nested   int
	typ      int
	lineno   int
}

// PySTEntry_Type is the type of symtable entries ("symtable entry").
var PySTEntry_Type TypeObject

// asSTEntry returns the entry op refers to.
func asSTEntry(op Value) *stEntry { return cast[stEntry](op.O) }

// newSTEntry returns the symtable entry of the internal/symtable entry e,
// with its children converted recursively.
func newSTEntry(ts *ThreadState, e *symtable.PySTEntryObject) Value {
	op := PyType_GenericAlloc(ts, &PySTEntry_Type, 0)
	if op.IsNULL() {
		return NULL
	}
	self := asSTEntry(op)
	self.id = PyLong_FromUnsignedLong(e.SteId)
	self.name = PyUnicode_FromString(e.SteName)
	self.symbols = PyDict_New()
	e.SteSymbols.Items(func(key string, flags int64) bool {
		if PyDict_SetItemString(ts, self.symbols, key, MakeInt(flags)) < 0 {
			return false
		}
		return true
	})
	varnames := PyList_New(len(e.SteVarnames))
	for i, name := range e.SteVarnames {
		PyList_SetItem(ts, varnames.value(), i, PyUnicode_FromString(name))
	}
	self.varnames = varnames.value()
	children := PyList_New(len(e.SteChildren))
	for i, child := range e.SteChildren {
		PyList_SetItem(ts, children.value(), i, newSTEntry(ts, child))
	}
	self.children = children.value()
	self.nested = e.SteNested
	self.typ = int(e.SteType)
	self.lineno = e.SteLoc.Lineno
	return op
}

// ste_repr is the repr of a symtable entry.
func ste_repr(ts *ThreadState, op Value) Value {
	self := asSTEntry(op)
	return PyUnicode_FromFormat(ts, "<symtable entry %U(%R), line %d>", self.name, self.id, self.lineno)
}

// ste_memberlist is the member list of PySTEntry_Type.
func ste_memberlist() []PyMemberDef {
	intMember := func(name string, get func(*stEntry) int) PyMemberDef {
		return PyMemberDef{
			Name:     name,
			Get:      func(ts *ThreadState, obj Value) Value { return MakeInt(int64(get(cast[stEntry](obj.O)))) },
			Flags:    Py_READONLY,
			ReadOnly: true,
		}
	}
	objMember := func(name string, get func(*stEntry) Value) PyMemberDef {
		return PyMemberDef{
			Name:     name,
			Get:      func(ts *ThreadState, obj Value) Value { return get(cast[stEntry](obj.O)) },
			Flags:    Py_READONLY,
			ReadOnly: true,
		}
	}
	return []PyMemberDef{
		objMember("id", func(s *stEntry) Value { return s.id }),
		objMember("name", func(s *stEntry) Value { return s.name }),
		objMember("symbols", func(s *stEntry) Value { return s.symbols }),
		objMember("varnames", func(s *stEntry) Value { return s.varnames }),
		objMember("children", func(s *stEntry) Value { return s.children }),
		intMember("nested", func(s *stEntry) int { return s.nested }),
		intMember("type", func(s *stEntry) int { return s.typ }),
		intMember("lineno", func(s *stEntry) int { return s.lineno }),
	}
}

/*[clinic input]
_symtable.symtable

    source:    object
    filename:  unicode_fs_decoded
    startstr:  str
    /

Return symbol and scope dictionaries used internally by compiler.
[clinic start generated code]*/

func _symtable_symtable_impl(ts *ThreadState, module, source, filename Value, startstr string, modname Value) Value {
	cf := PyCompilerFlags{CfFlags: PyCF_SOURCE_IS_UTF8}
	var source_copy Value

	str, ok := _Py_SourceAsString(ts, source, "symtable", "string or bytes", &cf, &source_copy)
	if !ok {
		return NULL
	}

	var start int
	switch startstr {
	case "exec":
		start = Py_file_input
	case "eval":
		start = Py_eval_input
	case "single":
		start = Py_single_input
	default:
		PyErr_SetString(ts, PyExc_ValueError,
			"symtable() arg 3 must be 'exec' or 'eval' or 'single'")
		return NULL
	}

	if Is(modname, Py_None) {
		modname = NULL
	} else if !PyUnicode_Check(modname) {
		PyErr_Format(ts, PyExc_TypeError,
			"symtable() argument 'module' must be str or None, not %T",
			modname)
		return NULL
	}

	// _Py_SymtableStringObjectFlags (Python/symtable.c).
	mod := _PyParser_ASTFromString(ts, str, filename, start, &cf, modname)
	if mod == nil {
		return NULL
	}
	fe := newFrontEnd(ts)
	fname := asStr(filename).goString()
	future, exc := symtable.PyFutureFromAST(mod, fname)
	if exc != nil {
		fe.raise(exc, filename)
		return NULL
	}
	future.FfFeatures |= cf.CfFlags
	st, exc := symtable.PySymtableBuild(mod, fname, future)
	if exc != nil {
		fe.raise(exc, filename)
		return NULL
	}
	return newSTEntry(ts, st.StTop)
}

const _symtable_symtable__doc__ = "symtable($module, source, filename, startstr, /, *, module=None)\n" +
	"--\n" +
	"\n" +
	"Return symbol and scope dictionaries used internally by compiler."

// _symtable_symtable_parser is the keyword parser that Argument Clinic
// generates for symtable.
var _symtable_symtable_parser = _PyArg_Parser{
	keywords: []string{"", "", "", "module"},
	fname:    "symtable",
}

// _symtable_symtable parses the arguments of symtable (Argument Clinic).
func _symtable_symtable(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 3 // nargs + len(kwnames) - 3
	var source, filename Value
	var startstr string
	modname := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_symtable_symtable_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	source = args[0]
	if PyUnicode_FSDecoder(ts, args[1], &filename) == 0 {
		return NULL
	}
	if !PyUnicode_Check(args[2]) {
		_PyArg_BadArgument(ts, "symtable", "argument 3", "str", args[2])
		return NULL
	}
	{
		var ok bool
		startstr, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[2]))
		if !ok {
			return NULL
		}
		if strings.IndexByte(startstr, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return NULL
		}
	}
	if noptargs != 0 {
		modname = args[3]
	}
	return _symtable_symtable_impl(ts, module, source, filename, startstr, modname)
}

// symtable_init_constants adds the scope and type constants of the
// module (Include/internal/pycore_symtable.h).
func symtable_init_constants(ts *ThreadState, m Value) int {
	add := func(name string, value int) bool {
		return PyModule_AddIntConstant(ts, m, name, int64(value)) >= 0
	}
	if !add("USE", symtable.USE) ||
		!add("DEF_GLOBAL", symtable.DEF_GLOBAL) ||
		!add("DEF_NONLOCAL", symtable.DEF_NONLOCAL) ||
		!add("DEF_LOCAL", symtable.DEF_LOCAL) ||
		!add("DEF_PARAM", symtable.DEF_PARAM) ||
		!add("DEF_TYPE_PARAM", symtable.DEF_TYPE_PARAM) ||
		!add("DEF_FREE_CLASS", symtable.DEF_FREE_CLASS) ||
		!add("DEF_IMPORT", symtable.DEF_IMPORT) ||
		!add("DEF_BOUND", symtable.DEF_BOUND) ||
		!add("DEF_ANNOT", symtable.DEF_ANNOT) ||
		!add("DEF_COMP_ITER", symtable.DEF_COMP_ITER) ||
		!add("DEF_COMP_CELL", symtable.DEF_COMP_CELL) ||
		!add("TYPE_FUNCTION", int(symtable.FunctionBlock)) ||
		!add("TYPE_CLASS", int(symtable.ClassBlock)) ||
		!add("TYPE_MODULE", int(symtable.ModuleBlock)) ||
		!add("TYPE_ANNOTATION", int(symtable.AnnotationBlock)) ||
		!add("TYPE_TYPE_ALIAS", int(symtable.TypeAliasBlock)) ||
		!add("TYPE_TYPE_PARAMETERS", int(symtable.TypeParametersBlock)) ||
		!add("TYPE_TYPE_VARIABLE", int(symtable.TypeVariableBlock)) ||
		!add("LOCAL", symtable.LOCAL) ||
		!add("GLOBAL_EXPLICIT", symtable.GLOBAL_EXPLICIT) ||
		!add("GLOBAL_IMPLICIT", symtable.GLOBAL_IMPLICIT) ||
		!add("FREE", symtable.FREE) ||
		!add("CELL", symtable.CELL) ||
		!add("SCOPE_OFF", symtable.SCOPE_OFFSET) ||
		!add("SCOPE_MASK", symtable.SCOPE_MASK) {
		return -1
	}
	return 0
}

// symtable_exec is the exec slot of the module.
func symtable_exec(ts *ThreadState, m Value) int {
	return symtable_init_constants(ts, m)
}

// symtablemodule is the module definition of _symtable.
var symtablemodule = PyModuleDef{
	MName: "_symtable",
	MMethods: []PyMethodDef{
		{MlName: "symtable", MlMeth: methFastcallKw(_symtable_symtable), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _symtable_symtable__doc__},
	},
	MExec:  symtable_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__symtable makes the _symtable module.
func PyInit__symtable(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &symtablemodule)
}

func init() {
	PySTEntry_Type = TypeObject{
		TpName:      "symtable entry",
		TpBasicsize: 152, // sizeof(PySTEntryObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpRepr:      ste_repr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpMembers:   ste_memberlist(),
		layout:      layoutOf[stEntry](0),
	}
	registerStaticType(&PySTEntry_Type)
	PyImport_AppendInittab("_symtable", PyInit__symtable)
}
