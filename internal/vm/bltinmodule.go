// Translates Python/bltinmodule.c and Python/clinic/bltinmodule.c.h of
// CPython 3.15.3: the builtins module (its functions, the filter, map and
// zip types, and _PyBuiltin_Init), with _Py_SourceAsString of
// Python/pythonrun.c, which compile(), eval() and exec() use, and
// _PyObject_SupportedAsScript, which comes before it there.
//
// orochi: left out are
//   - the readline path of input() (PyOS_Readline): input() always takes
//     CPython's fallback, which writes the prompt to sys.stdout and reads
//     sys.stdin.readline(), as CPython does when stdin is not a terminal;
//   - the result tuple that zip reuses while nothing else refers to it
//     (_PyObject_IsUniquelyReferenced): without reference counts a tuple is
//     never known to be unreferenced, so each item is a new tuple, as
//     CPython makes when the previous one is still referenced;
//   - the free-threaded build's code (Py_GIL_DISABLED), Py_TRACE_REFS, the
//     deallocators and GC traversal.

package vm

import (
	"math"
	"math/big"
	"os"
	"strings"
	"unsafe"
)

// builtinNargs returns the number of positional arguments of a
// METH_FASTCALL|METH_KEYWORDS call (C's nargs). orochi: args also holds
// the values of the keyword arguments that kwnames names, after them.
func builtinNargs(args []Value, kwnames *TupleObject) int {
	if kwnames == nil {
		return len(args)
	}
	return len(args) - len(kwnames.ObItem)
}

// update_bases replaces each base of args (the bases of a class statement,
// whose tuple is bases) that is not a type and has __mro_entries__ by the
// items of the tuple that __mro_entries__(bases) returns.
func update_bases(ts *ThreadState, bases Value, args []Value) Value {
	var i, j int
	var base, meth, new_base Value
	var new_bases *ListObject
	nargs := len(args)

	for i = 0; i < nargs; i++ {
		base = args[i]
		if PyType_Check(base) {
			if new_bases != nil {
				/* If we already have made a replacement, then we append every normal base,
				   otherwise just skip it. */
				if PyList_Append(ts, new_bases.value(), base) < 0 {
					return NULL
				}
			}
			continue
		}
		if PyObject_GetOptionalAttr(ts, base, _Py_ID.__mro_entries__.value(), &meth) < 0 {
			return NULL
		}
		if meth.IsNULL() {
			if new_bases != nil {
				if PyList_Append(ts, new_bases.value(), base) < 0 {
					return NULL
				}
			}
			continue
		}
		new_base = PyObject_CallOneArg(ts, meth, bases)
		if new_base.IsNULL() {
			return NULL
		}
		if !PyTuple_Check(new_base) {
			PyErr_SetString(ts, PyExc_TypeError, "__mro_entries__ must return a tuple")
			return NULL
		}
		if new_bases == nil {
			/* If this is a first successful replacement, create new_bases list and
			   copy previously encountered bases. */
			new_bases = PyList_New(i)
			for j = 0; j < i; j++ {
				base = args[j]
				new_bases.ObItem[j] = base
			}
		}
		j = PyList_GET_SIZE(new_bases)
		// orochi: PyList_SetSlice is list_ass_slice behind a check that
		// its argument is a list.
		if list_ass_slice(ts, new_bases, j, j, new_base) < 0 {
			return NULL
		}
	}
	if new_bases == nil {
		return bases
	}
	return PyList_AsTuple(ts, new_bases.value())
}

/* AC: cannot convert yet, waiting for *args support */
func builtin___build_class__(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var fn, name, winner, prep Value
	var cls, cell, ns, meta, orig_bases Value
	var mkw *DictObject
	var bases Value
	isclass := false /* initialize to prevent gcc warning */

	if nargs < 2 {
		PyErr_SetString(ts, PyExc_TypeError, "__build_class__: not enough arguments")
		return NULL
	}
	fn = args[0] /* Better be callable */
	if !PyFunction_Check(fn) {
		PyErr_SetString(ts, PyExc_TypeError, "__build_class__: func must be a function")
		return NULL
	}
	name = args[1]
	if !PyUnicode_Check(name) {
		PyErr_SetString(ts, PyExc_TypeError, "__build_class__: name is not a string")
		return NULL
	}
	orig_bases = _PyTuple_FromArray(args[2:nargs]).value()

	bases = update_bases(ts, orig_bases, args[2:nargs])
	if bases.IsNULL() {
		return NULL
	}

	if kwnames == nil {
		meta = NULL
		mkw = nil
	} else {
		mkw = _PyStack_AsDict(ts, args[nargs:], kwnames)
		if mkw == nil {
			return NULL
		}

		if PyDict_Pop(ts, mkw.value(), _Py_ID.metaclass.value(), &meta) < 0 {
			return NULL
		}
		if !meta.IsNULL() {
			/* metaclass is explicitly given, check if it's indeed a class */
			isclass = PyType_Check(meta)
		}
	}
	if meta.IsNULL() {
		/* if there are no bases, use type: */
		if PyTuple_GET_SIZE(asTuple(bases)) == 0 {
			meta = typeValue(&PyType_Type)
		} else {
			/* else get the type of the first base */
			base0 := PyTuple_GET_ITEM(asTuple(bases), 0)
			meta = typeValue(Py_TYPE(base0))
		}
		isclass = true /* meta is really a class */
	}

	if isclass {
		/* meta is really a class, so check for a more derived
		   metaclass, or possible metaclass conflicts: */
		w := _PyType_CalculateMetaclass(ts, asType(meta), asTuple(bases))
		if w == nil {
			return NULL
		}
		winner = typeValue(w)
		if !Is(winner, meta) {
			meta = winner
		}
	}
	/* else: meta is not a class, so we cannot do the metaclass
	   calculation, so we will use the explicitly given object as it is */
	if PyObject_GetOptionalAttr(ts, meta, _Py_ID.__prepare__.value(), &prep) < 0 {
		ns = NULL
	} else if prep.IsNULL() {
		ns = PyDict_New()
	} else {
		pargs := []Value{name, bases}
		ns = PyObject_VectorcallDict(ts, prep, pargs, mkw)
	}
	if ns.IsNULL() {
		return NULL
	}
	if !PyMapping_Check(ns) {
		metaname := "<metaclass>"
		if isclass {
			metaname = asType(meta).TpName
		}
		PyErr_Format(ts, PyExc_TypeError, "%.200s.__prepare__() must return a mapping, not %.200s",
			metaname, Py_TYPE(ns).TpName)
		return NULL
	}
	body := asFunction(fn).funcCode
	cell = _PyEval_Vector(ts, asFunction(fn), ns, nil, 0, nil)
	bodyEnded(ts, body)
	if !cell.IsNULL() {
		if !Is(bases, orig_bases) {
			if PyMapping_SetItemString(ts, ns, "__orig_bases__", orig_bases) < 0 {
				return NULL
			}
		}
		margs := []Value{name, bases, ns}
		cls = PyObject_VectorcallDict(ts, meta, margs, mkw)
		if !cls.IsNULL() && PyType_Check(cls) && PyCell_Check(cell) {
			cell_cls := PyCell_GetRef(asCell(cell))
			if !Is(cell_cls, cls) {
				if cell_cls.IsNULL() {
					msg := "__class__ not set defining %.200R as %.200R. " +
						"Was __classcell__ propagated to type.__new__?"
					PyErr_Format(ts, PyExc_RuntimeError, msg, name, cls)
				} else {
					msg := "__class__ set to %.200R defining %.200R as %.200R"
					PyErr_Format(ts, PyExc_TypeError, msg, cell_cls, name, cls)
				}
				return NULL
			}
		}
	}
	return cls
}

const build_class_doc = "__build_class__(func, name, /, *bases, [metaclass], **kwds) -> class\n" +
	"\n" +
	"Internal helper function used by the class statement."

/*[clinic input]
__import__ as builtin___import__

    name: object
    globals: object(c_default="NULL") = None
    locals: object(c_default="NULL") = None
    fromlist: object(c_default="NULL") = ()
    level: int = 0

Import a module.

Because this function is meant for use by the Python
interpreter and not for general use, it is better to use
importlib.import_module() to programmatically import a module.

The globals argument is only used to determine the context;
they are not modified.  The locals argument is unused.  The fromlist
should be a list of names to emulate ``from name import ...``, or an
empty list to emulate ``import name``.
When importing a module from a package, note that __import__('A.B', ...)
returns package A when fromlist is empty, but its submodule B when
fromlist is not empty.  The level argument is used to determine whether
to perform absolute or relative imports: 0 is absolute, while a positive
number is the number of parent directories to search relative to the
current module.
[clinic start generated code]*/

func builtin___import___impl(ts *ThreadState, module, name, globals, locals, fromlist Value, level int) Value {
	return PyImport_ImportModuleLevelObject(ts, name, globals, locals, fromlist, level)
}

const builtin___import____doc__ = "__import__($module, /, name, globals=None, locals=None, fromlist=(),\n" +
	"           level=0)\n" +
	"--\n" +
	"\n" +
	"Import a module.\n" +
	"\n" +
	"Because this function is meant for use by the Python\n" +
	"interpreter and not for general use, it is better to use\n" +
	"importlib.import_module() to programmatically import a module.\n" +
	"\n" +
	"The globals argument is only used to determine the context;\n" +
	"they are not modified.  The locals argument is unused.  The fromlist\n" +
	"should be a list of names to emulate ``from name import ...``, or an\n" +
	"empty list to emulate ``import name``.\n" +
	"When importing a module from a package, note that __import__('A.B', ...)\n" +
	"returns package A when fromlist is empty, but its submodule B when\n" +
	"fromlist is not empty.  The level argument is used to determine whether\n" +
	"to perform absolute or relative imports: 0 is absolute, while a positive\n" +
	"number is the number of parent directories to search relative to the\n" +
	"current module."

var builtin___import___parser = _PyArg_Parser{
	keywords: []string{"name", "globals", "locals", "fromlist", "level"},
	fname:    "__import__",
}

// builtin___import__ is the parsing of __import__'s arguments that
// Argument Clinic generates.
func builtin___import__(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var name Value
	globals := NULL
	locals := NULL
	fromlist := NULL
	level := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin___import___parser,
		/*minpos*/ 1 /*maxpos*/, 5 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	name = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		globals = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[2].IsNULL() {
		locals = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		fromlist = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	level = PyLong_AsInt(ts, args[4])
	if level == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_pos:
	return builtin___import___impl(ts, module, name, globals, locals, fromlist, level)
}

/*[clinic input]
__lazy_import__ as builtin___lazy_import__

    name: object
    globals: object(c_default="NULL") = None
    locals: object(c_default="NULL") = None
    fromlist: object(c_default="NULL") = ()
    level: int = 0

Lazily imports a module.
[clinic start generated code]*/

func builtin___lazy_import___impl(ts *ThreadState, module, name, globals, locals, fromlist Value, level int) Value {
	if globals.IsNULL() || Is(globals, Py_None) {
		globalsDict := PyEval_GetGlobals(ts)
		if globalsDict == nil {
			PyErr_SetString(ts, PyExc_TypeError,
				"__lazy_import__() missing globals when called without a frame")
			return NULL
		}
		globals = globalsDict.value()
	}
	if locals.IsNULL() || Is(locals, Py_None) {
		locals = globals
	}

	if !PyDict_Check(globals) {
		PyErr_Format(ts, PyExc_TypeError,
			"expect dict for globals, got %T", globals)
		return NULL
	}

	var builtins Value
	if PyDict_GetItemRef(ts, globals, _Py_ID.__builtins__.value(), &builtins) < 0 {
		return NULL
	}
	if builtins.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"unable to get builtins for lazy import")
		return NULL
	}
	if PyModule_Check(builtins) {
		builtins = PyModule_GetDict(ts, builtins)
		if builtins.IsNULL() {
			PyErr_SetString(ts, PyExc_AttributeError,
				"builtins module has no dict")
			return NULL
		}
	}

	return _PyImport_LazyImportModuleLevelObject(
		ts, name, builtins, globals, locals, fromlist, level)
}

const builtin___lazy_import____doc__ = "__lazy_import__($module, /, name, globals=None, locals=None,\n" +
	"                fromlist=(), level=0)\n" +
	"--\n" +
	"\n" +
	"Lazily imports a module.\n" +
	"\n" +
	"Returns either the module to be imported or a imp.lazy_module object\n" +
	"which indicates the module to be lazily imported."

var builtin___lazy_import___parser = _PyArg_Parser{
	keywords: []string{"name", "globals", "locals", "fromlist", "level"},
	fname:    "__lazy_import__",
}

// builtin___lazy_import__ is the parsing of __lazy_import__'s arguments
// that Argument Clinic generates.
func builtin___lazy_import__(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 1
	var name Value
	globals := NULL
	locals := NULL
	fromlist := NULL
	level := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin___lazy_import___parser,
		/*minpos*/ 1 /*maxpos*/, 5 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	name = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		globals = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[2].IsNULL() {
		locals = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		fromlist = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	level = PyLong_AsInt(ts, args[4])
	if level == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_pos:
	return builtin___lazy_import___impl(ts, module, name, globals, locals, fromlist, level)
}

/*[clinic input]
abs as builtin_abs

    x: object
    /

Return the absolute value of the argument.
[clinic start generated code]*/

func builtin_abs(ts *ThreadState, module, x Value) Value {
	return PyNumber_Absolute(ts, x)
}

const builtin_abs__doc__ = "abs($module, number, /)\n" +
	"--\n" +
	"\n" +
	"Return the absolute value of the argument."

/*[clinic input]
all as builtin_all

    iterable: object
    /

Return True if bool(x) is True for all values x in the iterable.

If the iterable is empty, return True.
[clinic start generated code]*/

func builtin_all(ts *ThreadState, module, iterable Value) Value {
	it := PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}
	iternext := Py_TYPE(it).TpIternext

	for {
		item := iternext(ts, it)
		if item.IsNULL() {
			break
		}
		cmp := PyObject_IsTrue(ts, item)
		if cmp < 0 {
			return NULL
		}
		if cmp == 0 {
			return Py_False
		}
	}
	if PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			PyErr_Clear(ts)
		} else {
			return NULL
		}
	}
	return Py_True
}

const builtin_all__doc__ = "all($module, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return True if bool(x) is True for all values x in the iterable.\n" +
	"\n" +
	"If the iterable is empty, return True."

/*[clinic input]
any as builtin_any

    iterable: object
    /

Return True if bool(x) is True for any x in the iterable.

If the iterable is empty, return False.
[clinic start generated code]*/

func builtin_any(ts *ThreadState, module, iterable Value) Value {
	it := PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}
	iternext := Py_TYPE(it).TpIternext

	for {
		item := iternext(ts, it)
		if item.IsNULL() {
			break
		}
		cmp := PyObject_IsTrue(ts, item)
		if cmp < 0 {
			return NULL
		}
		if cmp > 0 {
			return Py_True
		}
	}
	if PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			PyErr_Clear(ts)
		} else {
			return NULL
		}
	}
	return Py_False
}

const builtin_any__doc__ = "any($module, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return True if bool(x) is True for any x in the iterable.\n" +
	"\n" +
	"If the iterable is empty, return False."

/*[clinic input]
ascii as builtin_ascii

    obj: object
    /

Return an ASCII-only representation of an object.

As repr(), return a string containing a printable representation of an
object, but escape the non-ASCII characters in the string returned by
repr() using \\x, \\u or \\U escapes. This generates a string similar
to that returned by repr() in Python 2.
[clinic start generated code]*/

func builtin_ascii(ts *ThreadState, module, obj Value) Value {
	return PyObject_ASCII(ts, obj)
}

const builtin_ascii__doc__ = "ascii($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Return an ASCII-only representation of an object.\n" +
	"\n" +
	"As repr(), return a string containing a printable representation of an\n" +
	"object, but escape the non-ASCII characters in the string returned by\n" +
	"repr() using \\\\x, \\\\u or \\\\U escapes. This generates a string similar\n" +
	"to that returned by repr() in Python 2."

/*[clinic input]
bin as builtin_bin

    number: object
    /

Return the binary representation of an integer.

   >>> bin(2796202)
   '0b1010101010101010101010'
[clinic start generated code]*/

func builtin_bin(ts *ThreadState, module, number Value) Value {
	return PyNumber_ToBase(ts, number, 2)
}

const builtin_bin__doc__ = "bin($module, integer, /)\n" +
	"--\n" +
	"\n" +
	"Return the binary representation of an integer.\n" +
	"\n" +
	"   >>> bin(2796202)\n" +
	"   '0b1010101010101010101010'"

/*[clinic input]
callable as builtin_callable

    obj: object
    /

Return whether the object is callable (i.e., some kind of function).

Note that classes are callable, as are instances of classes with a
__call__() method.
[clinic start generated code]*/

func builtin_callable(ts *ThreadState, module, obj Value) Value {
	return PyBool_FromLong(PyCallable_Check(obj))
}

const builtin_callable__doc__ = "callable($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Return whether the object is callable (i.e., some kind of function).\n" +
	"\n" +
	"Note that classes are callable, as are instances of classes with a\n" +
	"__call__() method."

func builtin_breakpoint(ts *ThreadState, self Value, args []Value, keywords *TupleObject) Value {
	hook := _PySys_GetRequiredAttrString(ts, "breakpointhook")
	if hook.IsNULL() {
		return NULL
	}

	if PySys_Audit(ts, "builtins.breakpoint", hook) < 0 {
		return NULL
	}

	retval := PyObject_Vectorcall(ts, hook, args, keywords)
	return retval
}

const breakpoint_doc = "breakpoint($module, /, *args, **kws)\n" +
	"--\n" +
	"\n" +
	"Call sys.breakpointhook(*args, **kws).  sys.breakpointhook() must accept\n" +
	"whatever arguments are passed.\n" +
	"\n" +
	"By default, this drops you into the pdb debugger."

// filterobject is a filter.
type filterobject struct {
	Object
	fn     Value // C's func
	it     Value
	depth  int32 // see iternest.go
	checks bool  // see iternest.go
}

// PyFilter_Type is filter.
var PyFilter_Type TypeObject

// _filterobject_CAST returns the filterobject op refers to.
func _filterobject_CAST(op Value) *filterobject { return cast[filterobject](op.O) }

// filter_new is filter.__new__.
func filter_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var fn, seq Value

	if (typ == &PyFilter_Type || isFunc(typ.TpInit, PyFilter_Type.TpInit)) &&
		!_PyArg_NoKeywords(ts, "filter", kwds) {
		return NULL
	}

	if !PyArg_UnpackTuple(ts, args, "filter", 2, 2, &fn, &seq) {
		return NULL
	}

	/* Get iterator. */
	it := PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		return NULL
	}
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}

	/* create filterobject structure */
	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	lz := _filterobject_CAST(op)

	lz.fn = fn
	lz.checks = call_iterates(fn)
	lz.depth = depth
	lz.it = it

	return op
}

// filter_vectorcall is filter(function, iterable).
func filter_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	tp := asType(typ)
	if tp == &PyFilter_Type && !_PyArg_NoKwnames(ts, "filter", kwnames) {
		return NULL
	}

	nargs := builtinNargs(args, kwnames)
	if !_PyArg_CheckPositional(ts, "filter", nargs, 2, 2) {
		return NULL
	}

	it := PyObject_GetIter(ts, args[1])
	if it.IsNULL() {
		return NULL
	}
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}

	op := PyType_GenericAlloc(ts, tp, 0)

	if op.IsNULL() {
		return NULL
	}
	lz := _filterobject_CAST(op)

	lz.fn = args[0]
	lz.checks = call_iterates(args[0])
	lz.depth = depth
	lz.it = it

	return op
}

// filter_next returns the next item of the iterable for which the function
// (or bool) is true.
func filter_next(ts *ThreadState, self Value) Value {
	lz := _filterobject_CAST(self)
	it := lz.it
	var ok int
	checktrue := Is(lz.fn, Py_None) || Is(lz.fn, typeValue(&PyBool_Type))

	iternext := Py_TYPE(it).TpIternext
	for {
		if !checktrue && _Py_CheckVisit(ts) {
			return NULL
		}
		item := iternext(ts, it)
		if item.IsNULL() {
			return NULL
		}

		if checktrue {
			ok = PyObject_IsTrue(ts, item)
		} else {
			if lz.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
				return NULL
			}
			good := PyObject_CallOneArg(ts, lz.fn, item)
			if good.IsNULL() {
				return NULL
			}
			ok = PyObject_IsTrue(ts, good)
		}
		if ok > 0 {
			return item
		}
		if ok < 0 {
			return NULL
		}
	}
}

// filter_reduce is filter.__reduce__().
func filter_reduce(ts *ThreadState, self Value) Value {
	lz := _filterobject_CAST(self)
	return PyTuple_Pack(typeValue(Py_TYPE(self)), PyTuple_Pack(lz.fn, iterator_unguarded(lz.it)))
}

// orochi: reduce_doc, "Return state information for pickling.", is
// setobject.go's: Go's package shares the static PyDoc_STRVARs of the same
// name and text that the C files each have.

const filter_doc = "filter(function, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return an iterator yielding those items of iterable for which\n" +
	"function(item) is true.  If function is None, return the items that\n" +
	"are true."

/*[clinic input]
format as builtin_format

    value: object
    format_spec: unicode(c_default="NULL") = ''
    /

Return type(value).__format__(value, format_spec)

Many built-in types implement format_spec according to the
Format Specification Mini-language. See help('FORMATTING').

If type(value) does not supply a method named __format__
and format_spec is empty, then str(value) is returned.
See also help('SPECIALMETHODS').
[clinic start generated code]*/

func builtin_format_impl(ts *ThreadState, module, value, format_spec Value) Value {
	return PyObject_Format(ts, value, format_spec)
}

const builtin_format__doc__ = "format($module, value, format_spec='', /)\n" +
	"--\n" +
	"\n" +
	"Return type(value).__format__(value, format_spec)\n" +
	"\n" +
	"Many built-in types implement format_spec according to the\n" +
	"Format Specification Mini-language. See help('FORMATTING').\n" +
	"\n" +
	"If type(value) does not supply a method named __format__\n" +
	"and format_spec is empty, then str(value) is returned.\n" +
	"See also help('SPECIALMETHODS')."

// builtin_format is the parsing of format's arguments that Argument Clinic
// generates.
func builtin_format(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var value Value
	format_spec := NULL

	if !_PyArg_CheckPositional(ts, "format", nargs, 1, 2) {
		return NULL
	}
	value = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "format", "argument 2", "str", args[1])
		return NULL
	}
	format_spec = args[1]
skip_optional:
	return builtin_format_impl(ts, module, value, format_spec)
}

/*[clinic input]
chr as builtin_chr

    i: object
    /

Return a Unicode string of one character with ordinal i; 0 <= i <= 0x10ffff.
[clinic start generated code]*/

func builtin_chr(ts *ThreadState, module, i Value) Value {
	// orochi: PyLong_AsLongAndOverflow takes ints only (see its comment);
	// CPython's converts other objects with _PyNumber_Index first, as here.
	if !PyLong_Check(i) {
		i = _PyNumber_Index(ts, i)
		if i.IsNULL() {
			return NULL
		}
	}
	v, overflow := PyLong_AsLongAndOverflow(i)
	if v == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if overflow != 0 {
		if overflow < 0 {
			v = math.MinInt32
		} else {
			v = math.MaxInt32
		}
		/* Allow PyUnicode_FromOrdinal() to raise an exception */
	} else if v < math.MinInt32 { // SIZEOF_INT < SIZEOF_LONG
		v = math.MinInt32
	} else if v > math.MaxInt32 {
		v = math.MaxInt32
	}
	return PyUnicode_FromOrdinal(ts, rune(v))
}

const builtin_chr__doc__ = "chr($module, i, /)\n" +
	"--\n" +
	"\n" +
	"Return a Unicode string of one character with ordinal i; 0 <= i <= 0x10ffff."

/*[clinic input]
compile as builtin_compile

    source: object
    filename: unicode_fs_decoded
    mode: str
    flags: int = 0
    dont_inherit: bool = False
    optimize: int = -1
    *
    _feature_version as feature_version: int = -1

Compile source into a code object that can be executed by exec() or eval().

The source code may represent a Python module, statement or
expression.
The filename will be used for run-time error messages.
The mode must be 'exec' to compile a module, 'single' to compile a
single (interactive) statement, or 'eval' to compile an expression.
The flags argument, if present, controls which future statements
influence the compilation of the code.
The dont_inherit argument, if true, stops the compilation inheriting
the effects of any future statements in effect in the code calling
compile; if absent or false these statements do influence the
compilation, in addition to any features explicitly specified.
[clinic start generated code]*/

func builtin_compile_impl(ts *ThreadState, module, source, filename Value, mode string, flags, dont_inherit, optimize int, modname Value, feature_version int) Value {
	var source_copy Value
	var str []byte
	var ok bool
	compile_mode := -1
	var is_ast int
	start := [...]int{Py_file_input, Py_eval_input, Py_single_input, Py_func_type_input}
	var result Value

	cf := _PyCompilerFlags_INIT()
	cf.CfFlags = flags | PyCF_SOURCE_IS_UTF8
	if feature_version >= 0 && flags&PyCF_ONLY_AST != 0 {
		cf.CfFeatureVersion = feature_version
	}

	if flags&^(PyCF_MASK|PyCF_MASK_OBSOLETE|PyCF_COMPILE_MASK) != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "compile(): unrecognised flags")
		goto error
	}
	/* XXX Warn if (supplied_flags & PyCF_MASK_OBSOLETE) != 0? */

	if optimize < -1 || optimize > 2 {
		PyErr_SetString(ts, PyExc_ValueError, "compile(): invalid optimize value")
		goto error
	}
	if Is(modname, Py_None) {
		modname = NULL
	} else if !PyUnicode_Check(modname) {
		PyErr_Format(ts, PyExc_TypeError,
			"compile() argument 'module' must be str or None, not %T",
			modname)
		goto error
	}

	if dont_inherit == 0 {
		PyEval_MergeCompilerFlags(ts, &cf)
	}

	if mode == "exec" {
		compile_mode = 0
	} else if mode == "eval" {
		compile_mode = 1
	} else if mode == "single" {
		compile_mode = 2
	} else if mode == "func_type" {
		if flags&PyCF_ONLY_AST == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "compile() mode 'func_type' requires flag PyCF_ONLY_AST")
			goto error
		}
		compile_mode = 3
	} else {
		var msg string
		if flags&PyCF_ONLY_AST != 0 {
			msg = "compile() mode must be 'exec', 'eval', 'single' or 'func_type'"
		} else {
			msg = "compile() mode must be 'exec', 'eval' or 'single'"
		}
		PyErr_SetString(ts, PyExc_ValueError, msg)
		goto error
	}

	is_ast = PyAST_Check(ts, source)
	if is_ast == -1 {
		goto error
	}
	if is_ast != 0 {
		// orochi: no arena (internal/ast's trees are Go values).
		if flags&PyCF_ONLY_AST != 0 {
			mod := PyAST_obj2mod(ts, source, compile_mode)
			if mod == nil || _PyAST_Validate(ts, mod) == 0 {
				goto error
			}
			syntax_check_only := flags&PyCF_OPTIMIZED_AST == PyCF_ONLY_AST /* unoptiomized AST */
			if _PyCompile_AstPreprocess(ts, mod, filename, &cf, optimize,
				syntax_check_only, modname) < 0 {
				goto error
			}
			result = PyAST_mod2obj(ts, mod)
		} else {
			mod := PyAST_obj2mod(ts, source, compile_mode)
			if mod == nil || _PyAST_Validate(ts, mod) == 0 {
				goto error
			}
			// orochi: internal/compiler compiles constants only (see
			// astCompilableConstants).
			if astCompilableConstants(ts, mod) == 0 {
				goto error
			}
			result = NULL
			if co := _PyAST_Compile(ts, mod, filename,
				&cf, optimize, modname); co != nil {
				result = co.value()
			}
		}
		goto finally
	}

	str, ok = _Py_SourceAsString(ts, source, "compile", "string, bytes or AST", &cf, &source_copy)
	if !ok {
		goto error
	}

	result = Py_CompileStringObjectWithModule(ts, str, filename, start[compile_mode], &cf, optimize, modname)

	goto finally

error:
	result = NULL
finally:
	return result
}

const builtin_compile__doc__ = "compile($module, /, source, filename, mode, flags=0,\n" +
	"        dont_inherit=False, optimize=-1, *, module=None,\n" +
	"        _feature_version=-1)\n" +
	"--\n" +
	"\n" +
	"Compile source into a code object that can be executed by exec() or eval().\n" +
	"\n" +
	"The source code may represent a Python module, statement or\n" +
	"expression.\n" +
	"The filename will be used for run-time error messages.\n" +
	"The mode must be 'exec' to compile a module, 'single' to compile a\n" +
	"single (interactive) statement, or 'eval' to compile an expression.\n" +
	"The flags argument, if present, controls which future statements\n" +
	"influence the compilation of the code.\n" +
	"The dont_inherit argument, if true, stops the compilation inheriting\n" +
	"the effects of any future statements in effect in the code calling\n" +
	"compile; if absent or false these statements do influence the\n" +
	"compilation, in addition to any features explicitly specified."

var builtin_compile_parser = _PyArg_Parser{
	keywords: []string{"source", "filename", "mode", "flags", "dont_inherit", "optimize", "module", "_feature_version"},
	fname:    "compile",
}

// builtin_compile is the parsing of compile's arguments that Argument
// Clinic generates.
func builtin_compile(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [8]Value
	noptargs := len(args) - 3 // nargs + len(kwnames) - 3
	var source Value
	filename := NULL
	var mode string
	var ok bool
	flags := 0
	dont_inherit := 0
	optimize := -1
	modname := Py_None
	feature_version := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin_compile_parser,
		/*minpos*/ 3 /*maxpos*/, 6 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	source = args[0]
	if PyUnicode_FSDecoder(ts, args[1], &filename) == 0 {
		return NULL
	}
	if !PyUnicode_Check(args[2]) {
		_PyArg_BadArgument(ts, "compile", "argument 'mode'", "str", args[2])
		return NULL
	}
	mode, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[2])) // PyUnicode_AsUTF8AndSize
	if !ok {
		return NULL
	}
	if strings.IndexByte(mode, 0) >= 0 { // strlen(mode) != (size_t)mode_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[3].IsNULL() {
		flags = PyLong_AsInt(ts, args[3])
		if flags == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[4].IsNULL() {
		dont_inherit = PyObject_IsTrue(ts, args[4])
		if dont_inherit < 0 {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[5].IsNULL() {
		optimize = PyLong_AsInt(ts, args[5])
		if optimize == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[6].IsNULL() {
		modname = args[6]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	feature_version = PyLong_AsInt(ts, args[7])
	if feature_version == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_kwonly:
	return builtin_compile_impl(ts, module, source, filename, mode, flags, dont_inherit, optimize, modname, feature_version)
}

/* AC: cannot convert yet, as needs PEP 457 group support in inspect */
func builtin_dir(ts *ThreadState, self Value, args *TupleObject) Value {
	var arg Value

	if !PyArg_UnpackTuple(ts, args, "dir", 0, 1, &arg) {
		return NULL
	}
	return PyObject_Dir(ts, arg)
}

const dir_doc = "dir([object]) -> list of strings\n" +
	"\n" +
	"If called without an argument, return the names in the current scope.\n" +
	"Else, return an alphabetized list of names comprising (some of) the\n" +
	"attributes of the given object, and of attributes reachable from it.\n" +
	"If the object supplies a method named __dir__, it will be used;\n" +
	"otherwise the default dir() logic is used and returns:\n" +
	"  for a module object: the module's attributes.\n" +
	"  for a class object:  its attributes, and recursively the attributes\n" +
	"    of its bases.\n" +
	"  for any other object: its attributes, its class's attributes, and\n" +
	"    recursively the attributes of its class's base classes."

/*[clinic input]
divmod as builtin_divmod

    x: object
    y: object
    /

Return the tuple (x//y, x%y).  Invariant: div*y + mod == x.
[clinic start generated code]*/

func builtin_divmod_impl(ts *ThreadState, module, x, y Value) Value {
	return PyNumber_Divmod(ts, x, y)
}

const builtin_divmod__doc__ = "divmod($module, x, y, /)\n" +
	"--\n" +
	"\n" +
	"Return the tuple (x//y, x%y).  Invariant: div*y + mod == x."

// builtin_divmod is the parsing of divmod's arguments that Argument Clinic
// generates.
func builtin_divmod(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "divmod", nargs, 2, 2) {
		return NULL
	}
	x := args[0]
	y := args[1]
	return builtin_divmod_impl(ts, module, x, y)
}

/*[clinic input]
eval as builtin_eval

    source: object
    /
    globals: object = None
    locals: object = None

Evaluate the given source in the context of globals and locals.

The source may be a string representing a Python expression
or a code object as returned by compile().
The globals must be a dictionary and locals can be any mapping,
defaulting to the current globals and locals.
If only globals is given, locals defaults to it.
[clinic start generated code]*/

func builtin_eval_impl(ts *ThreadState, module, source, globals, locals Value) Value {
	var result, source_copy Value
	var str []byte
	var ok bool

	if !Is(locals, Py_None) && !PyMapping_Check(locals) {
		PyErr_SetString(ts, PyExc_TypeError, "locals must be a mapping")
		return NULL
	}
	if !Is(globals, Py_None) && !PyAnyDict_Check(globals) {
		if PyMapping_Check(globals) {
			PyErr_SetString(ts, PyExc_TypeError, "globals must be a real dict or a frozendict; "+
				"try eval(expr, {}, mapping)")
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "globals must be a dict or a frozendict")
		}
		return NULL
	}

	fromframe := false
	if !Is(globals, Py_None) {
		// Py_INCREF(globals)
	} else if _PyThreadState_GetFrame(ts) != nil { // _PyEval_GetFrame()
		fromframe = true
		globals = PyEval_GetGlobals(ts).value()
	} else {
		g := _PyEval_GetGlobalsFromRunningMain(ts)
		if g == nil {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_TypeError, "eval must be given globals and locals "+
					"when called without a frame")
			}
			return NULL
		}
		globals = g.value()
	}

	if !Is(locals, Py_None) {
		// Py_INCREF(locals)
	} else if fromframe {
		locals = _PyEval_GetFrameLocals(ts)
		if locals.IsNULL() {
			return NULL
		}
	} else {
		locals = globals
	}

	if _PyEval_EnsureBuiltins(ts, globals, nil) < 0 {
		goto error
	}

	if PyCode_Check(source) {
		if PySys_Audit(ts, "exec", source) < 0 {
			goto error
		}

		// PyCode_GetNumFree (Include/cpython/code.h) is co_nfreevars.
		if asCode(source).coNfreevars > 0 {
			PyErr_SetString(ts, PyExc_TypeError, "code object passed to eval() may not contain free variables")
			goto error
		}
		result = PyEval_EvalCode(ts, source, asDict(globals), locals)
	} else {
		cf := _PyCompilerFlags_INIT()
		cf.CfFlags = PyCF_SOURCE_IS_UTF8
		str, ok = _Py_SourceAsString(ts, source, "eval", "string, bytes or code", &cf, &source_copy)
		if !ok {
			goto error
		}

		for len(str) > 0 && (str[0] == ' ' || str[0] == '\t') {
			str = str[1:]
		}

		PyEval_MergeCompilerFlags(ts, &cf)
		result = PyRun_StringFlags(ts, str, Py_eval_input, globals, locals, &cf)
	}

error:
	return result
}

const builtin_eval__doc__ = "eval($module, source, /, globals=None, locals=None)\n" +
	"--\n" +
	"\n" +
	"Evaluate the given source in the context of globals and locals.\n" +
	"\n" +
	"The source may be a string representing a Python expression\n" +
	"or a code object as returned by compile().\n" +
	"The globals must be a dictionary and locals can be any mapping,\n" +
	"defaulting to the current globals and locals.\n" +
	"If only globals is given, locals defaults to it."

var builtin_eval_parser = _PyArg_Parser{keywords: []string{"", "globals", "locals"}, fname: "eval"}

// builtin_eval is the parsing of eval's arguments that Argument Clinic
// generates.
func builtin_eval(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var source Value
	globals := Py_None
	locals := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin_eval_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	source = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		globals = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	locals = args[2]
skip_optional_pos:
	return builtin_eval_impl(ts, module, source, globals, locals)
}

/*[clinic input]
exec as builtin_exec

    source: object
    /
    globals: object = None
    locals: object = None
    *
    closure: object(c_default="NULL") = None

Execute the given source in the context of globals and locals.

The source may be a string representing one or more Python statements
or a code object as returned by compile().
The globals must be a dictionary and locals can be any mapping,
defaulting to the current globals and locals.
If only globals is given, locals defaults to it.
The closure must be a tuple of cellvars, and can only be used
when source is a code object requiring exactly that many cellvars.
[clinic start generated code]*/

func builtin_exec_impl(ts *ThreadState, module, source, globals, locals, closure Value) Value {
	var v Value
	var source_copy Value
	var str []byte
	var ok bool
	var num_free int

	fromframe := false
	if !Is(globals, Py_None) {
		// Py_INCREF(globals)
	} else if _PyThreadState_GetFrame(ts) != nil { // _PyEval_GetFrame()
		fromframe = true
		globals = PyEval_GetGlobals(ts).value()
	} else {
		g := _PyEval_GetGlobalsFromRunningMain(ts)
		if g == nil {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_SystemError, "globals and locals cannot be NULL")
			}
			goto error
		}
		globals = g.value()
	}

	if !Is(locals, Py_None) {
		// Py_INCREF(locals)
	} else if fromframe {
		locals = _PyEval_GetFrameLocals(ts)
		if locals.IsNULL() {
			return NULL
		}
	} else {
		locals = globals
	}

	if !PyAnyDict_Check(globals) {
		PyErr_Format(ts, PyExc_TypeError,
			"exec() globals must be a dict or a frozendict, not %T",
			globals)
		goto error
	}
	if !PyMapping_Check(locals) {
		PyErr_Format(ts, PyExc_TypeError, "locals must be a mapping or None, not %.100s", Py_TYPE(locals).TpName)
		goto error
	}

	if _PyEval_EnsureBuiltins(ts, globals, nil) < 0 {
		goto error
	}

	if Is(closure, Py_None) {
		closure = NULL
	}

	if PyCode_Check(source) {
		// PyCode_GetNumFree (Include/cpython/code.h) is co_nfreevars.
		num_free = int(asCode(source).coNfreevars)
		if num_free == 0 {
			if !closure.IsNULL() {
				PyErr_SetString(ts, PyExc_TypeError, "cannot use a closure with this code object")
				goto error
			}
		} else {
			closure_is_ok := !closure.IsNULL() && PyTuple_CheckExact(closure) &&
				PyTuple_GET_SIZE(asTuple(closure)) == num_free
			if closure_is_ok {
				for i := 0; i < num_free; i++ {
					cell := PyTuple_GET_ITEM(asTuple(closure), i)
					if !PyCell_Check(cell) {
						closure_is_ok = false
						break
					}
				}
			}
			if !closure_is_ok {
				PyErr_Format(ts, PyExc_TypeError, "code object requires a closure of exactly length %zd", num_free)
				goto error
			}
		}

		if PySys_Audit(ts, "exec", source) < 0 {
			goto error
		}

		if closure.IsNULL() {
			v = PyEval_EvalCode(ts, source, asDict(globals), locals)
		} else {
			v = PyEval_EvalCodeEx(ts, source, asDict(globals), locals,
				nil,
				nil,
				nil,
				NULL,
				closure)
		}
	} else {
		if !closure.IsNULL() {
			PyErr_SetString(ts, PyExc_TypeError, "closure can only be used when source is a code object")
			goto error
		}
		cf := _PyCompilerFlags_INIT()
		cf.CfFlags = PyCF_SOURCE_IS_UTF8
		str, ok = _Py_SourceAsString(ts, source, "exec", "string, bytes or code", &cf, &source_copy)
		if !ok {
			goto error
		}
		if PyEval_MergeCompilerFlags(ts, &cf) {
			v = PyRun_StringFlags(ts, str, Py_file_input, globals, locals, &cf)
		} else {
			v = PyRun_StringFlags(ts, str, Py_file_input, globals, locals, nil) // PyRun_String
		}
	}
	if v.IsNULL() {
		goto error
	}
	return Py_None

error:
	return NULL
}

const builtin_exec__doc__ = "exec($module, source, /, globals=None, locals=None, *, closure=None)\n" +
	"--\n" +
	"\n" +
	"Execute the given source in the context of globals and locals.\n" +
	"\n" +
	"The source may be a string representing one or more Python statements\n" +
	"or a code object as returned by compile().\n" +
	"The globals must be a dictionary and locals can be any mapping,\n" +
	"defaulting to the current globals and locals.\n" +
	"If only globals is given, locals defaults to it.\n" +
	"The closure must be a tuple of cellvars, and can only be used\n" +
	"when source is a code object requiring exactly that many cellvars."

var builtin_exec_parser = _PyArg_Parser{keywords: []string{"", "globals", "locals", "closure"}, fname: "exec"}

// builtin_exec is the parsing of exec's arguments that Argument Clinic
// generates.
func builtin_exec(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var source Value
	globals := Py_None
	locals := Py_None
	closure := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin_exec_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	source = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		globals = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[2].IsNULL() {
		locals = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	closure = args[3]
skip_optional_kwonly:
	return builtin_exec_impl(ts, module, source, globals, locals, closure)
}

/* AC: cannot convert yet, as needs PEP 457 group support in inspect */
func builtin_getattr(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var v, name, result Value

	if !_PyArg_CheckPositional(ts, "getattr", nargs, 2, 3) {
		return NULL
	}

	v = args[0]
	name = args[1]
	if nargs > 2 {
		if PyObject_GetOptionalAttr(ts, v, name, &result) == 0 {
			dflt := args[2]
			return dflt
		}
	} else {
		result = PyObject_GetAttr(ts, v, name)
	}
	return result
}

const getattr_doc = "getattr(object, name[, default]) -> value\n" +
	"\n" +
	"Get a named attribute from an object.\n" +
	"\n" +
	"getattr(x, 'y') is equivalent to x.y.\n" +
	"When a default argument is given, it is returned when the attribute\n" +
	"doesn't exist; without it, an exception is raised in that case."

/*[clinic input]
globals as builtin_globals

Return the dictionary containing the current scope's global variables.

NOTE: Updates to this dictionary *will* affect name lookups in the
current global scope and vice-versa.
[clinic start generated code]*/

func builtin_globals_impl(ts *ThreadState, module Value) Value {
	if _PyThreadState_GetFrame(ts) != nil { // _PyEval_GetFrame()
		globals := PyEval_GetGlobals(ts)
		return globals.value()
	}
	globals := _PyEval_GetGlobalsFromRunningMain(ts)
	if globals == nil {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return Py_None
	}
	return globals.value()
}

const builtin_globals__doc__ = "globals($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the dictionary containing the current scope's global variables.\n" +
	"\n" +
	"NOTE: Updates to this dictionary *will* affect name lookups in the\n" +
	"current global scope and vice-versa."

// builtin_globals is the wrapper of builtin_globals_impl that Argument
// Clinic generates.
func builtin_globals(ts *ThreadState, module Value) Value {
	return builtin_globals_impl(ts, module)
}

/*[clinic input]
hasattr as builtin_hasattr

    obj: object
    name: object
    /

Return whether the object has an attribute with the given name.

This is done by calling getattr(obj, name) and catching AttributeError.
[clinic start generated code]*/

func builtin_hasattr_impl(ts *ThreadState, module, obj, name Value) Value {
	var v Value

	if PyObject_GetOptionalAttr(ts, obj, name, &v) < 0 {
		return NULL
	}
	if v.IsNULL() {
		return Py_False
	}
	return Py_True
}

const builtin_hasattr__doc__ = "hasattr($module, obj, name, /)\n" +
	"--\n" +
	"\n" +
	"Return whether the object has an attribute with the given name.\n" +
	"\n" +
	"This is done by calling getattr(obj, name) and catching AttributeError."

// builtin_hasattr is the parsing of hasattr's arguments that Argument
// Clinic generates.
func builtin_hasattr(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "hasattr", nargs, 2, 2) {
		return NULL
	}
	obj := args[0]
	name := args[1]
	return builtin_hasattr_impl(ts, module, obj, name)
}

/* AC: gdb's integration with CPython relies on builtin_id having
 * the *exact* parameter names of "self" and "v", so we ensure we
 * preserve those name rather than using the AC defaults.
 */
/*[clinic input]
id as builtin_id

    self: self(type="PyModuleDef *")
    obj as v: object
    /

Return the identity of an object.

This is guaranteed to be unique among simultaneously existing objects.
(CPython uses the object's memory address.)
[clinic start generated code]*/

func builtin_id_impl(ts *ThreadState, self, v Value) Value {
	id := builtin_id_of(v) // PyLong_FromVoidPtr(v)

	if !id.IsNULL() && audits(ts) && PySys_Audit(ts, "builtins.id", id) < 0 {
		return NULL
	}

	return id
}

// The tags of the ids of the ints and floats held in values (PyPy's
// IDTAG_INT, IDTAG_FLOAT and IDTAG_SHIFT).
const (
	idTagInt   = 1
	idTagFloat = 5
	idTagShift = 4
)

// builtin_id_of is PyLong_FromVoidPtr(v), the address of the object v, for
// id(). orochi: an int or a float held in a value (an int that fits in an
// int64, an exact float) has no object of its own, and `is` compares those
// by value (see Is). So their id is made of the value, as PyPy makes it:
// the int x has the id (x << 4) | 1, and the float whose IEEE bits, as a
// signed integer, are b has the id (b << 4) | 5. These ids are odd, and the
// addresses of objects are multiples of 8, so id(x) == id(y) exactly when
// x is y.
func builtin_id_of(v Value) Value {
	switch {
	case v.isSmallInt():
		b := new(big.Int).Lsh(big.NewInt(v.smallInt()), idTagShift)
		return PyLong_FromBig(b.Or(b, big.NewInt(idTagInt)))
	case v.isInlineFloat():
		b := new(big.Int).Lsh(big.NewInt(int64(v.N)), idTagShift)
		return PyLong_FromBig(b.Or(b, big.NewInt(idTagFloat)))
	}
	return PyLong_FromUnsignedLong(uint64(uintptr(unsafe.Pointer(v.O))))
}

const builtin_id__doc__ = "id($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Return the identity of an object.\n" +
	"\n" +
	"This is guaranteed to be unique among simultaneously existing objects.\n" +
	"(CPython uses the object's memory address.)"

// builtin_id is the wrapper of builtin_id_impl that Argument Clinic
// generates.
func builtin_id(ts *ThreadState, self, v Value) Value {
	return builtin_id_impl(ts, self, v)
}

/* map object ************************************************************/

// mapobject is a map.
type mapobject struct {
	Object
	iters  Value // a tuple of iterators
	fn     Value // C's func
	strict int16
	checks bool  // see iternest.go
	depth  int32 // see iternest.go
}

// PyMap_Type is map.
var PyMap_Type TypeObject

// _mapobject_CAST returns the mapobject op refers to.
func _mapobject_CAST(op Value) *mapobject { return cast[mapobject](op.O) }

// map_new is map.__new__.
func map_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var it, fn Value
	var numargs, i int
	strict := 0

	if kwds != nil {
		empty := PyTuple_New(0)
		kwlist := []string{"strict"}
		parsed := PyArg_ParseTupleAndKeywords(ts, empty, kwds, "|$p:map", kwlist, &strict)
		if !parsed {
			return NULL
		}
	}

	numargs = PyTuple_GET_SIZE(args)
	if numargs < 2 {
		PyErr_SetString(ts, PyExc_TypeError, "map() must have at least two arguments.")
		return NULL
	}

	iters := PyTuple_New(numargs - 1)

	for i = 1; i < numargs; i++ {
		/* Get iterator. */
		it = PyObject_GetIter(ts, PyTuple_GET_ITEM(args, i))
		if it.IsNULL() {
			return NULL
		}
		iters.ObItem[i-1] = it
	}
	depth := iterator_depth_over_all(ts, iters.ObItem)
	if depth < 0 {
		return NULL
	}

	/* create mapobject structure */
	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	lz := _mapobject_CAST(op)
	lz.iters = iters.value()
	lz.depth = depth
	fn = PyTuple_GET_ITEM(args, 0)
	lz.fn = fn
	lz.strict = int16(strict)
	lz.checks = call_iterates(fn)

	return op
}

// map_vectorcall is map(function, iterable, ...).
func map_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	tp := asType(typ)

	nargs := builtinNargs(args, kwnames)
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 {
		// Fallback to map_new()
		// orochi: _PyObject_MakeTpCall calls the tp_call of map's type,
		// type_call, with a tuple and a dict; callTupleDict is that
		// conversion. (type's TpCall would call this vectorcall again.)
		return callTupleDict(ts, type_call, typ, args, kwnames)
	}

	if nargs < 2 {
		PyErr_SetString(ts, PyExc_TypeError, "map() must have at least two arguments.")
		return NULL
	}

	iters := PyTuple_New(nargs - 1)

	for i := 1; i < nargs; i++ {
		it := PyObject_GetIter(ts, args[i])
		if it.IsNULL() {
			return NULL
		}
		iters.ObItem[i-1] = it
	}
	depth := iterator_depth_over_all(ts, iters.ObItem)
	if depth < 0 {
		return NULL
	}

	op := PyType_GenericAlloc(ts, tp, 0)
	if op.IsNULL() {
		return NULL
	}
	lz := _mapobject_CAST(op)
	lz.iters = iters.value()
	lz.depth = depth
	lz.fn = args[0]
	lz.checks = call_iterates(args[0])
	lz.strict = 0

	return op
}

// map_next calls the function with the next item of each iterable.
func map_next(ts *ThreadState, self Value) Value {
	lz := _mapobject_CAST(self)
	var i int
	var result Value
	var plural string

	niters := PyTuple_GET_SIZE(asTuple(lz.iters))
	var small_stack [_PY_FASTCALL_SMALL_STACK]Value
	var stack []Value
	if niters <= len(small_stack) {
		stack = small_stack[:niters]
	} else {
		stack = make([]Value, niters)
	}

	nargs := 0
	if _Py_CheckVisit(ts) {
		return NULL
	}
	for i = 0; i < niters; i++ {
		it := PyTuple_GET_ITEM(asTuple(lz.iters), i)
		val := Py_TYPE(it).TpIternext(ts, it)
		if val.IsNULL() {
			if lz.strict != 0 {
				goto check
			}
			goto exit_no_result
		}
		stack[i] = val
		nargs++
	}

	if lz.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
		return NULL
	}
	result = vectorcallStack(ts, lz.fn, stack[:nargs], nil) // _PyObject_VectorcallTstate
	goto exit

check:
	if PyErr_Occurred(ts) != nil {
		if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			// next() on argument i raised an exception (not StopIteration)
			goto exit_no_result
		}
		PyErr_Clear(ts)
	}
	if i != 0 {
		// ValueError: map() argument 2 is shorter than argument 1
		// ValueError: map() argument 3 is shorter than arguments 1-2
		if i == 1 {
			plural = " "
		} else {
			plural = "s 1-"
		}
		PyErr_Format(ts, PyExc_ValueError, "map() argument %zd is shorter than argument%s%zd", i+1, plural, i)
		goto exit_no_result
	}
	for i = 1; i < niters; i++ {
		it := PyTuple_GET_ITEM(asTuple(lz.iters), i)
		val := Py_TYPE(it).TpIternext(ts, it)
		if !val.IsNULL() {
			if i == 1 {
				plural = " "
			} else {
				plural = "s 1-"
			}
			PyErr_Format(ts, PyExc_ValueError, "map() argument %zd is longer than argument%s%zd", i+1, plural, i)
			goto exit_no_result
		}
		if PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
				// next() on argument i raised an exception (not StopIteration)
				goto exit_no_result
			}
			PyErr_Clear(ts)
		}
		// Argument i is exhausted. So far so good...
	}
	// All arguments are exhausted. Success!

exit_no_result:
	result = NULL

exit:
	return result
}

// map_reduce is map.__reduce__().
func map_reduce(ts *ThreadState, self Value) Value {
	lz := _mapobject_CAST(self)
	numargs := PyTuple_GET_SIZE(asTuple(lz.iters))
	args := PyTuple_New(numargs + 1)
	args.ObItem[0] = lz.fn
	for i := 0; i < numargs; i++ {
		it := PyTuple_GET_ITEM(asTuple(lz.iters), i)
		args.ObItem[i+1] = iterator_unguarded(it)
	}

	if lz.strict != 0 {
		return PyTuple_Pack(typeValue(Py_TYPE(self)), args.value(), Py_True)
	}
	return PyTuple_Pack(typeValue(Py_TYPE(self)), args.value())
}

// orochi: setstate_doc, "Set state information for unpickling.", is
// rangeobject.go's (see reduce_doc above).

// map_setstate is map.__setstate__().
func map_setstate(ts *ThreadState, self, state Value) Value {
	strict := PyObject_IsTrue(ts, state)
	if strict < 0 {
		return NULL
	}
	lz := _mapobject_CAST(self)
	lz.strict = int16(strict)
	return Py_None
}

const map_doc = "map(function, iterable, /, *iterables, strict=False)\n" +
	"--\n" +
	"\n" +
	"Make an iterator that computes the function using arguments from\n" +
	"each of the iterables.  Stops when the shortest iterable is exhausted.\n" +
	"\n" +
	"If strict is true and one of the arguments is exhausted before the\n" +
	"others, raise a ValueError."

/* AC: cannot convert yet, as needs PEP 457 group support in inspect */
func builtin_next(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "next", nargs, 1, 2) {
		return NULL
	}

	it := args[0]
	if !PyIter_Check(it) {
		PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not an iterator", Py_TYPE(it).TpName)
		return NULL
	}

	res := Py_TYPE(it).TpIternext(ts, it)
	if !res.IsNULL() {
		return res
	} else if nargs > 1 {
		def := args[1]
		if PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
				return NULL
			}
			PyErr_Clear(ts)
		}
		return def
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	} else {
		PyErr_SetNone(ts, PyExc_StopIteration)
		return NULL
	}
}

const next_doc = "next(iterator[, default])\n" +
	"\n" +
	"Return the next item from the iterator.  If default is given and the\n" +
	"iterator is exhausted, it is returned instead of raising StopIteration."

/*[clinic input]
setattr as builtin_setattr

    obj: object
    name: object
    value: object
    /

Sets the named attribute on the given object to the specified value.

setattr(x, 'y', v) is equivalent to ``x.y = v``
[clinic start generated code]*/

func builtin_setattr_impl(ts *ThreadState, module, obj, name, value Value) Value {
	if PyObject_SetAttr(ts, obj, name, value) != 0 {
		return NULL
	}
	return Py_None
}

const builtin_setattr__doc__ = "setattr($module, obj, name, value, /)\n" +
	"--\n" +
	"\n" +
	"Sets the named attribute on the given object to the specified value.\n" +
	"\n" +
	"setattr(x, 'y', v) is equivalent to ``x.y = v``"

// builtin_setattr is the parsing of setattr's arguments that Argument
// Clinic generates.
func builtin_setattr(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "setattr", nargs, 3, 3) {
		return NULL
	}
	obj := args[0]
	name := args[1]
	value := args[2]
	return builtin_setattr_impl(ts, module, obj, name, value)
}

/*[clinic input]
delattr as builtin_delattr

    obj: object
    name: object
    /

Deletes the named attribute from the given object.

delattr(x, 'y') is equivalent to ``del x.y``
[clinic start generated code]*/

func builtin_delattr_impl(ts *ThreadState, module, obj, name Value) Value {
	if PyObject_DelAttr(ts, obj, name) < 0 {
		return NULL
	}
	return Py_None
}

const builtin_delattr__doc__ = "delattr($module, obj, name, /)\n" +
	"--\n" +
	"\n" +
	"Deletes the named attribute from the given object.\n" +
	"\n" +
	"delattr(x, 'y') is equivalent to ``del x.y``"

// builtin_delattr is the parsing of delattr's arguments that Argument
// Clinic generates.
func builtin_delattr(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "delattr", nargs, 2, 2) {
		return NULL
	}
	obj := args[0]
	name := args[1]
	return builtin_delattr_impl(ts, module, obj, name)
}

/*[clinic input]
hash as builtin_hash

    obj: object
    /

Return the integer hash value for the given object.

Two objects that compare equal must also have the same hash value, but
the reverse is not necessarily true.  Hash values may differ between
Python processes.  Not all objects are hashable; calling hash() on an
unhashable object raises TypeError.
[clinic start generated code]*/

func builtin_hash(ts *ThreadState, module, obj Value) Value {
	x := PyObject_Hash(ts, obj)
	if x == -1 {
		return NULL
	}
	return PyLong_FromSsize_t(int(x))
}

const builtin_hash__doc__ = "hash($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Return the integer hash value for the given object.\n" +
	"\n" +
	"Two objects that compare equal must also have the same hash value, but\n" +
	"the reverse is not necessarily true.  Hash values may differ between\n" +
	"Python processes.  Not all objects are hashable; calling hash() on an\n" +
	"unhashable object raises TypeError."

/*[clinic input]
hex as builtin_hex

    number: object
    /

Return the hexadecimal representation of an integer.

   >>> hex(12648430)
   '0xc0ffee'
[clinic start generated code]*/

func builtin_hex(ts *ThreadState, module, number Value) Value {
	return PyNumber_ToBase(ts, number, 16)
}

const builtin_hex__doc__ = "hex($module, integer, /)\n" +
	"--\n" +
	"\n" +
	"Return the hexadecimal representation of an integer.\n" +
	"\n" +
	"   >>> hex(12648430)\n" +
	"   '0xc0ffee'"

/* AC: cannot convert yet, as needs PEP 457 group support in inspect */
func builtin_iter(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "iter", nargs, 1, 2) {
		return NULL
	}
	v := args[0]
	if nargs == 1 {
		return PyObject_GetIter(ts, v)
	}
	if !PyCallable_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "iter(v, w): v must be callable")
		return NULL
	}
	sentinel := args[1]
	return PyCallIter_New(v, sentinel)
}

const iter_doc = "iter(iterable) -> iterator\n" +
	"iter(callable, sentinel) -> iterator\n" +
	"\n" +
	"Get an iterator from an object.  In the first form, the argument must\n" +
	"supply its own iterator, or be a sequence.\n" +
	"In the second form, the callable is called until it returns the\n" +
	"sentinel."

/*[clinic input]
aiter as builtin_aiter

    async_iterable: object
    /

Return an AsyncIterator for an AsyncIterable object.
[clinic start generated code]*/

func builtin_aiter(ts *ThreadState, module, async_iterable Value) Value {
	return PyObject_GetAIter(ts, async_iterable)
}

const builtin_aiter__doc__ = "aiter($module, async_iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return an AsyncIterator for an AsyncIterable object."

/*[clinic input]
anext as builtin_anext

    aiterator: object
    default: object = NULL
    /

Return the next item from the async iterator.

If default is given and the async iterator is exhausted,
it is returned instead of raising StopAsyncIteration.
[clinic start generated code]*/

func builtin_anext_impl(ts *ThreadState, module, aiterator, default_value Value) Value {
	t := Py_TYPE(aiterator)
	// orochi: a type's tp_as_async is embedded (PyAsyncMethods); a type
	// without it has a nil am_anext.
	if t.AmAnext == nil {
		PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not an async iterator", t.TpName)
		return NULL
	}

	awaitable := t.AmAnext(ts, aiterator)
	if awaitable.IsNULL() {
		return NULL
	}
	if default_value.IsNULL() {
		return awaitable
	}

	new_awaitable := PyAnextAwaitable_New(ts, awaitable, default_value)
	return new_awaitable
}

const builtin_anext__doc__ = "anext($module, async_iterator, default=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Return the next item from the async iterator.\n" +
	"\n" +
	"If default is given and the async iterator is exhausted,\n" +
	"it is returned instead of raising StopAsyncIteration."

// builtin_anext is the parsing of anext's arguments that Argument Clinic
// generates.
func builtin_anext(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var aiterator Value
	default_value := NULL

	if !_PyArg_CheckPositional(ts, "anext", nargs, 1, 2) {
		return NULL
	}
	aiterator = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return builtin_anext_impl(ts, module, aiterator, default_value)
}

/*[clinic input]
len as builtin_len

    obj: object
    /

Return the number of items in a container.
[clinic start generated code]*/

func builtin_len(ts *ThreadState, module, obj Value) Value {
	res := PyObject_Size(ts, obj)
	if res < 0 {
		return NULL
	}
	return PyLong_FromSsize_t(res)
}

const builtin_len__doc__ = "len($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Return the number of items in a container."

/*[clinic input]
locals as builtin_locals

Return a dictionary containing the current scope's local variables.

NOTE: Whether or not updates to this dictionary will affect name
lookups in the local scope and vice-versa is *implementation
dependent* and not covered by any backwards compatibility
guarantees.
[clinic start generated code]*/

func builtin_locals_impl(ts *ThreadState, module Value) Value {
	if _PyThreadState_GetFrame(ts) != nil { // _PyEval_GetFrame()
		locals := _PyEval_GetFrameLocals(ts)
		return locals
	}
	locals := _PyEval_GetGlobalsFromRunningMain(ts)
	if locals == nil {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return Py_None
	}
	return locals.value()
}

const builtin_locals__doc__ = "locals($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a dictionary containing the current scope's local variables.\n" +
	"\n" +
	"NOTE: Whether or not updates to this dictionary will affect name\n" +
	"lookups in the local scope and vice-versa is *implementation\n" +
	"dependent* and not covered by any backwards compatibility\n" +
	"guarantees."

// builtin_locals is the wrapper of builtin_locals_impl that Argument
// Clinic generates.
func builtin_locals(ts *ThreadState, module Value) Value {
	return builtin_locals_impl(ts, module)
}

// The parsers of min's and max's keyword arguments: CPython's parsers of
// the format "|$OO:min" and "|$OO:max". orochi: _PyArg_UnpackKeywordsTo
// parses them in place of _PyArg_ParseStackAndKeywords, with the same
// messages.
var (
	_parser_min = _PyArg_Parser{keywords: []string{"key", "default"}, fname: "min"}
	_parser_max = _PyArg_Parser{keywords: []string{"key", "default"}, fname: "max"}
)

// min_max is min() (op is Py_LT) and max() (op is Py_GT).
func min_max(ts *ThreadState, args []Value, nargs int, kwnames *TupleObject, op int) Value {
	var it, item, val, maxitem, maxval, keyfunc Value
	defaultval := NULL
	name := "max"
	_parser := &_parser_max
	if op == Py_LT {
		name = "min"
		_parser = &_parser_min
	}

	if nargs == 0 {
		PyErr_Format(ts, PyExc_TypeError, "%s expected at least 1 argument, got 0", name)
		return NULL
	}

	if kwnames != nil && !_PyArg_UnpackKeywordsTo(ts, _parser, args[nargs:], 0, nil, kwnames,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0, &keyfunc, &defaultval) {
		return NULL
	}

	positional := nargs > 1 // False iff nargs == 1
	if positional && !defaultval.IsNULL() {
		PyErr_Format(ts, PyExc_TypeError, "Cannot specify a default for %s() with multiple "+
			"positional arguments", name)
		return NULL
	}

	if !positional {
		if keyfunc.IsNULL() || Is(keyfunc, Py_None) {
			if res := minMaxInts(args[0], op == Py_GT); !res.IsNULL() {
				return res
			}
		}
		it = PyObject_GetIter(ts, args[0])
		if it.IsNULL() {
			return NULL
		}
	}

	if Is(keyfunc, Py_None) {
		keyfunc = NULL
	}

	maxitem = NULL /* the result */
	maxval = NULL  /* the value associated with the result */
	for {
		if it.IsNULL() {
			if nargs <= 0 {
				break
			}
			nargs--
			item = args[0]
			args = args[1:]
		} else {
			item = PyIter_Next(ts, it)
			if item.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
				break
			}
		}

		/* get the value from the key function */
		if !keyfunc.IsNULL() {
			if _Py_CheckVisit(ts) {
				return NULL
			}
			val = PyObject_CallOneArg(ts, keyfunc, item)
			if val.IsNULL() {
				return NULL
			}
		} else {
			/* no key function; the value is the item */
			val = item
		}

		/* maximum value and item are unset; set them */
		if maxval.IsNULL() {
			maxitem = item
			maxval = val
		} else {
			/* maximum value and item are set; update them as necessary */
			cmp := PyObject_RichCompareBool(ts, val, maxval, op)
			if cmp < 0 {
				return NULL
			} else if cmp > 0 {
				maxval = val
				maxitem = item
			}
		}
	}
	if maxval.IsNULL() {
		if !defaultval.IsNULL() {
			maxitem = defaultval
		} else {
			PyErr_Format(ts, PyExc_ValueError, "%s() iterable argument is empty", name)
		}
	}
	return maxitem
}

/* AC: cannot convert yet, waiting for *args support */
func builtin_min(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return min_max(ts, args, builtinNargs(args, kwnames), kwnames, Py_LT)
}

const min_doc = "min(iterable, *[, default=obj, key=func]) -> value\n" +
	"min(arg1, arg2, *args, *[, key=func]) -> value\n" +
	"\n" +
	"With a single iterable argument, return its smallest item. The\n" +
	"default keyword-only argument specifies an object to return if\n" +
	"the provided iterable is empty.\n" +
	"With two or more positional arguments, return the smallest argument."

/* AC: cannot convert yet, waiting for *args support */
func builtin_max(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return min_max(ts, args, builtinNargs(args, kwnames), kwnames, Py_GT)
}

const max_doc = "max(iterable, *[, default=obj, key=func]) -> value\n" +
	"max(arg1, arg2, *args, *[, key=func]) -> value\n" +
	"\n" +
	"With a single iterable argument, return its biggest item. The\n" +
	"default keyword-only argument specifies an object to return if\n" +
	"the provided iterable is empty.\n" +
	"With two or more positional arguments, return the largest argument."

/*[clinic input]
oct as builtin_oct

    number: object
    /

Return the octal representation of an integer.

   >>> oct(342391)
   '0o1234567'
[clinic start generated code]*/

func builtin_oct(ts *ThreadState, module, number Value) Value {
	return PyNumber_ToBase(ts, number, 8)
}

const builtin_oct__doc__ = "oct($module, integer, /)\n" +
	"--\n" +
	"\n" +
	"Return the octal representation of an integer.\n" +
	"\n" +
	"   >>> oct(342391)\n" +
	"   '0o1234567'"

/*[clinic input]
ord as builtin_ord

    character as c: object
    /

Return the ordinal value of a character.

If the argument is a one-character string, return the Unicode code
point of that character.

If the argument is a bytes or bytearray object of length 1, return its
single byte value.
[clinic start generated code]*/

func builtin_ord(ts *ThreadState, module, c Value) Value {
	var ord int64
	var size int

	if PyBytes_Check(c) {
		size = PyBytes_GET_SIZE(c)
		if size == 1 {
			ord = int64(PyBytes_AS_STRING(c)[0])
			return PyLong_FromLong(ord)
		}
	} else if PyUnicode_Check(c) {
		size = PyUnicode_GET_LENGTH(asStr(c))
		if size == 1 {
			ord = int64(PyUnicode_READ_CHAR(asStr(c), 0))
			return PyLong_FromLong(ord)
		}
	} else if PyByteArray_Check(c) {
		/* XXX Hopefully this is temporary */
		size = PyByteArray_GET_SIZE(c)
		if size == 1 {
			ord = int64(PyByteArray_AS_STRING(c)[0])
			return PyLong_FromLong(ord)
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError, "ord() expected string of length 1, but "+
			"%.200s found", Py_TYPE(c).TpName)
		return NULL
	}

	PyErr_Format(ts, PyExc_TypeError, "ord() expected a character, "+
		"but string of length %zd found", size)
	return NULL
}

const builtin_ord__doc__ = "ord($module, character, /)\n" +
	"--\n" +
	"\n" +
	"Return the ordinal value of a character.\n" +
	"\n" +
	"If the argument is a one-character string, return the Unicode code\n" +
	"point of that character.\n" +
	"\n" +
	"If the argument is a bytes or bytearray object of length 1, return its\n" +
	"single byte value."

/*[clinic input]
pow as builtin_pow

    base: object
    exp: object
    mod: object = None

Equivalent to base**exp with 2 arguments or base**exp % mod with 3 arguments

Some types, such as ints, are able to use a more efficient algorithm
when invoked using the three argument form.
[clinic start generated code]*/

func builtin_pow_impl(ts *ThreadState, module, base, exp, mod Value) Value {
	return PyNumber_Power(ts, base, exp, mod)
}

const builtin_pow__doc__ = "pow($module, /, base, exp, mod=None)\n" +
	"--\n" +
	"\n" +
	"Equivalent to base**exp with 2 arguments or base**exp % mod with 3 arguments\n" +
	"\n" +
	"Some types, such as ints, are able to use a more efficient algorithm\n" +
	"when invoked using the three argument form."

var builtin_pow_parser = _PyArg_Parser{keywords: []string{"base", "exp", "mod"}, fname: "pow"}

// builtin_pow is the parsing of pow's arguments that Argument Clinic
// generates.
func builtin_pow(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var base, exp Value
	mod := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin_pow_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	base = args[0]
	exp = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	mod = args[2]
skip_optional_pos:
	return builtin_pow_impl(ts, module, base, exp, mod)
}

/*[clinic input]
print as builtin_print

    *args: array
    sep: object(c_default="Py_None") = ' '
        string inserted between values, default a space.
    end: object(c_default="Py_None") = '\n'
        string appended after the last value, default a newline.
    file: object = None
        a file-like object (stream); defaults to the current sys.stdout.
    flush: bool = False
        whether to forcibly flush the stream.

Prints the values to a stream, or to sys.stdout by default.

[clinic start generated code]*/

func builtin_print_impl(ts *ThreadState, module Value, args []Value, sep, end, file Value, flush int) Value {
	var err int

	if Is(file, Py_None) {
		file = _PySys_GetRequiredAttr(ts, _Py_ID.stdout.value())
		if file.IsNULL() {
			return NULL
		}

		/* sys.stdout may be None when FILE* stdout isn't connected */
		if Is(file, Py_None) {
			return Py_None
		}
	}

	if Is(sep, Py_None) {
		sep = NULL
	} else if !sep.IsNULL() && !PyUnicode_Check(sep) {
		PyErr_Format(ts, PyExc_TypeError, "sep must be None or a string, not %.200s", Py_TYPE(sep).TpName)
		return NULL
	}
	if Is(end, Py_None) {
		end = NULL
	} else if !end.IsNULL() && !PyUnicode_Check(end) {
		PyErr_Format(ts, PyExc_TypeError, "end must be None or a string, not %.200s", Py_TYPE(end).TpName)
		return NULL
	}

	for i := 0; i < len(args); i++ {
		if i > 0 {
			if sep.IsNULL() {
				err = PyFile_WriteString(ts, " ", file)
			} else {
				err = PyFile_WriteObject(ts, sep, file, Py_PRINT_RAW)
			}
			if err != 0 {
				return NULL
			}
		}
		err = PyFile_WriteObject(ts, args[i], file, Py_PRINT_RAW)
		if err != 0 {
			return NULL
		}
	}

	if end.IsNULL() {
		err = PyFile_WriteString(ts, "\n", file)
	} else {
		err = PyFile_WriteObject(ts, end, file, Py_PRINT_RAW)
	}
	if err != 0 {
		return NULL
	}

	if flush != 0 {
		if _PyFile_Flush(ts, file) < 0 {
			return NULL
		}
	}

	return Py_None
}

const builtin_print__doc__ = "print($module, /, *objects, sep=' ', end='\\n', file=None, flush=False)\n" +
	"--\n" +
	"\n" +
	"Prints the values to a stream, or to sys.stdout by default.\n" +
	"\n" +
	"  sep\n" +
	"    string inserted between values, default a space.\n" +
	"  end\n" +
	"    string appended after the last value, default a newline.\n" +
	"  file\n" +
	"    a file-like object (stream); defaults to the current sys.stdout.\n" +
	"  flush\n" +
	"    whether to forcibly flush the stream."

var builtin_print_parser = _PyArg_Parser{keywords: []string{"sep", "end", "file", "flush"}, fname: "print"}

// builtin_print is the parsing of print's arguments that Argument Clinic
// generates.
func builtin_print(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	var fastargs []Value
	noptargs := len(args) - nargs // 0 + len(kwnames) - 0
	var __clinic_args []Value
	var args_length int
	sep := Py_None
	end := Py_None
	file := Py_None
	flush := 0

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin_print_parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, true, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[0].IsNULL() {
		sep = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[1].IsNULL() {
		end = fastargs[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[2].IsNULL() {
		file = fastargs[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	flush = PyObject_IsTrue(ts, fastargs[3])
	if flush < 0 {
		return NULL
	}
skip_optional_kwonly:
	__clinic_args = args
	args_length = nargs
	return builtin_print_impl(ts, module, __clinic_args[:args_length], sep, end, file, flush)
}

/*[clinic input]
input as builtin_input

    prompt: object(c_default="NULL") = ""
    /

Read a string from standard input.  The trailing newline is stripped.

The prompt string, if given, is printed to standard output without a
trailing newline before reading input.

If the user hits EOF (*nix: Ctrl-D, Windows: Ctrl-Z+Return), raise
EOFError.
On *nix systems, readline is used if available.
[clinic start generated code]*/

func builtin_input_impl(ts *ThreadState, module, prompt Value) Value {
	var fin, fout, ferr, tmp Value
	var fd int64
	var tty bool
	var auditArg Value
	rt := ts.interp.config.runtime

	/* Check that stdin/out/err are intact */
	fin = _PySys_GetRequiredAttr(ts, _Py_ID.stdin.value())
	if fin.IsNULL() {
		goto error
	}
	if Is(fin, Py_None) {
		PyErr_SetString(ts, PyExc_RuntimeError, "lost sys.stdin")
		goto error
	}
	fout = _PySys_GetRequiredAttr(ts, _Py_ID.stdout.value())
	if fout.IsNULL() {
		goto error
	}
	if Is(fout, Py_None) {
		PyErr_SetString(ts, PyExc_RuntimeError, "lost sys.stdout")
		goto error
	}
	ferr = _PySys_GetRequiredAttr(ts, _Py_ID.stderr.value())
	if ferr.IsNULL() {
		goto error
	}
	if Is(ferr, Py_None) {
		PyErr_SetString(ts, PyExc_RuntimeError, "lost sys.stderr")
		goto error
	}

	auditArg = prompt
	if auditArg.IsNULL() {
		auditArg = Py_None
	}
	if PySys_Audit(ts, "builtins.input", auditArg) < 0 {
		goto error
	}

	/* First of all, flush stderr */
	if _PyFile_Flush(ts, ferr) < 0 {
		PyErr_Clear(ts)
	}

	/* We should only use (GNU) readline if Python's sys.stdin and
	   sys.stdout are the same as C's stdin and stdout, because we
	   need to pass it those. */
	tmp = PyObject_CallMethodNoArgs(ts, fin, _Py_ID.fileno.value())
	if tmp.IsNULL() {
		PyErr_Clear(ts)
		tty = false
	} else {
		fd = PyLong_AsLong(ts, tmp)
		if fd < 0 && PyErr_Occurred(ts) != nil {
			goto error
		}
		// orochi: and, in a sandbox, a descriptor of the code
		// (sandbox_fds.go).
		tty = rt != nil && fd == cStdioFileno(rt.stdin) && sandboxFdKnown(ts, int(fd)) && stdioIsatty(rt.stdin)
	}
	if tty {
		tmp = PyObject_CallMethodNoArgs(ts, fout, _Py_ID.fileno.value())
		if tmp.IsNULL() {
			PyErr_Clear(ts)
			tty = false
		} else {
			fd = PyLong_AsLong(ts, tmp)
			if fd < 0 && PyErr_Occurred(ts) != nil {
				goto error
			}
			tty = fd == cStdioFileno(rt.stdout) && sandboxFdKnown(ts, int(fd)) && stdioIsatty(rt.stdout)
		}
	}

	/* If we're interactive, use (GNU) readline */
	if tty {
		var result Value
		if result, tty = builtin_input_readline(ts, rt, fin, fout, prompt); !result.IsNULL() {
			return result
		}
		// _readline_errors:
		if tty {
			goto error
		}
		PyErr_Clear(ts)
	}

	/* Fallback if we're not interactive */
	if !prompt.IsNULL() {
		if PyFile_WriteObject(ts, prompt, fout, Py_PRINT_RAW) != 0 {
			goto error
		}
	}
	if _PyFile_Flush(ts, fout) < 0 {
		PyErr_Clear(ts)
	}
	tmp = PyFile_GetLine(ts, fin, -1)
	return tmp

error:
	return NULL
}

// builtin_input_readline is the terminal case of input(), the block of
// builtin_input_impl under "If we're interactive": it reads the line from
// C's stdin with PyOS_Readline, the prompt encoded as sys.stdout encodes
// it, and decodes it as sys.stdin does. It returns the line, or NULL with
// an exception set and true, or NULL and false (tty set to 0 before
// _readline_errors) when sys.stdin or sys.stdout has no str encoding or
// errors: input() then clears the error and takes the fallback.
func builtin_input_readline(ts *ThreadState, rt *_PyRuntimeState, fin, fout, prompt Value) (Value, bool) {
	var promptstr string
	var ok bool

	/* stdin is a text stream, so it must have an encoding. */
	stdin_encoding := PyObject_GetAttr(ts, fin, _Py_ID.encoding.value())
	if stdin_encoding.IsNULL() {
		return NULL, false
	}
	stdin_errors := PyObject_GetAttr(ts, fin, _Py_ID.errors.value())
	if stdin_errors.IsNULL() {
		return NULL, false
	}
	if !PyUnicode_Check(stdin_encoding) ||
		!PyUnicode_Check(stdin_errors) {
		return NULL, false
	}
	stdin_encoding_str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(stdin_encoding))
	if !ok {
		return NULL, true
	}
	stdin_errors_str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(stdin_errors))
	if !ok {
		return NULL, true
	}
	if _PyFile_Flush(ts, fout) < 0 {
		PyErr_Clear(ts)
	}
	if !prompt.IsNULL() {
		/* We have a prompt, encode it as stdout would */
		stdout_encoding := PyObject_GetAttr(ts, fout, _Py_ID.encoding.value())
		if stdout_encoding.IsNULL() {
			return NULL, false
		}
		stdout_errors := PyObject_GetAttr(ts, fout, _Py_ID.errors.value())
		if stdout_errors.IsNULL() {
			return NULL, false
		}
		if !PyUnicode_Check(stdout_encoding) ||
			!PyUnicode_Check(stdout_errors) {
			return NULL, false
		}
		stdout_encoding_str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(stdout_encoding))
		if !ok {
			return NULL, true
		}
		stdout_errors_str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(stdout_errors))
		if !ok {
			return NULL, true
		}
		stringpo := PyObject_Str(ts, prompt)
		if stringpo.IsNULL() {
			return NULL, true
		}
		po := PyUnicode_AsEncodedString(ts, stringpo,
			cstr(stdout_encoding_str), cstr(stdout_errors_str))
		if po.IsNULL() {
			return NULL, true
		}
		promptstr = PyBytes_AS_STRING(po)
		if strings.IndexByte(promptstr, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"input: prompt string cannot contain null characters")
			return NULL, true
		}
	}
	s, ok := PyOS_Readline(ts, cStdin(rt), sysConfigStdout(ts.interp), cstr(promptstr))
	if !ok {
		PyErr_CheckSignals(ts)
		if PyErr_Occurred(ts) == nil {
			PyErr_SetNone(ts, PyExc_KeyboardInterrupt)
		}
		return NULL, true
	}

	var result Value
	n := len(s)
	if n == 0 {
		PyErr_SetNone(ts, PyExc_EOFError)
		result = NULL
	} else {
		n-- /* strip trailing '\n' */
		if n != 0 && s[n-1] == '\r' {
			n-- /* strip trailing '\r' */
		}
		result = PyUnicode_Decode(ts, string(s[:n]),
			cstr(stdin_encoding_str), cstr(stdin_errors_str))
	}

	if !result.IsNULL() {
		if PySys_Audit(ts, "builtins.input/result", result) < 0 {
			return NULL, true
		}
	}
	return result, true
}

// cStdioFileno returns fileno() of the C stream over f, the run's standard
// input or output: the descriptor of f when it is an *os.File, else -1.
func cStdioFileno(f any) int64 {
	if file, ok := f.(*os.File); ok && file != nil {
		return int64(file.Fd())
	}
	return -1
}

const builtin_input__doc__ = "input($module, prompt='', /)\n" +
	"--\n" +
	"\n" +
	"Read a string from standard input.  The trailing newline is stripped.\n" +
	"\n" +
	"The prompt string, if given, is printed to standard output without a\n" +
	"trailing newline before reading input.\n" +
	"\n" +
	"If the user hits EOF (*nix: Ctrl-D, Windows: Ctrl-Z+Return), raise\n" +
	"EOFError.\n" +
	"On *nix systems, readline is used if available."

// builtin_input is the parsing of input's arguments that Argument Clinic
// generates.
func builtin_input(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	prompt := NULL

	if !_PyArg_CheckPositional(ts, "input", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	prompt = args[0]
skip_optional:
	return builtin_input_impl(ts, module, prompt)
}

/*[clinic input]
repr as builtin_repr

    obj: object
    /

Return the canonical string representation of the object.

For many object types, including most builtins, eval(repr(obj)) == obj.
[clinic start generated code]*/

func builtin_repr(ts *ThreadState, module, obj Value) Value {
	return PyObject_Repr(ts, obj)
}

const builtin_repr__doc__ = "repr($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Return the canonical string representation of the object.\n" +
	"\n" +
	"For many object types, including most builtins, eval(repr(obj)) == obj."

/*[clinic input]
round as builtin_round

    number: object
    ndigits: object = None

Round a number to a given precision in decimal digits.

The return value is an integer if ndigits is omitted or None.
Otherwise the return value has the same type as the number.  ndigits
may be negative.
[clinic start generated code]*/

func builtin_round_impl(ts *ThreadState, module, number, ndigits Value) Value {
	var result Value
	if Is(ndigits, Py_None) {
		result = _PyObject_MaybeCallSpecialNoArgs(ts, number, _Py_ID.__round__)
	} else {
		result = _PyObject_MaybeCallSpecialOneArg(ts, number, _Py_ID.__round__, ndigits)
	}
	if result.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_Format(ts, PyExc_TypeError, "type %.100s doesn't define __round__ method", Py_TYPE(number).TpName)
	}
	return result
}

const builtin_round__doc__ = "round($module, /, number, ndigits=None)\n" +
	"--\n" +
	"\n" +
	"Round a number to a given precision in decimal digits.\n" +
	"\n" +
	"The return value is an integer if ndigits is omitted or None.\n" +
	"Otherwise the return value has the same type as the number.  ndigits\n" +
	"may be negative."

var builtin_round_parser = _PyArg_Parser{keywords: []string{"number", "ndigits"}, fname: "round"}

// builtin_round is the parsing of round's arguments that Argument Clinic
// generates.
func builtin_round(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var number Value
	ndigits := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin_round_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	number = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	ndigits = args[1]
skip_optional_pos:
	return builtin_round_impl(ts, module, number, ndigits)
}

/*AC: we need to keep the kwds dict intact to easily call into the
 * list.sort method, which isn't currently supported in AC. So we just use
 * the initially generated signature with a custom implementation.
 */
/* [disabled clinic input]
sorted as builtin_sorted

    iterable as seq: object
    key as keyfunc: object = None
    reverse: object = False

Return a new list containing all items from the iterable in ascending order.

A custom key function can be supplied to customize the sort order, and
the reverse flag can be set to request the result in descending order.
[end disabled clinic input]*/

const builtin_sorted__doc__ = "sorted($module, iterable, /, *, key=None, reverse=False)\n" +
	"--\n" +
	"\n" +
	"Return a new list containing all items from the iterable in ascending order.\n" +
	"\n" +
	"A custom key function can be supplied to customize the sort order, and the\n" +
	"reverse flag can be set to request the result in descending order."

func builtin_sorted(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var seq Value

	/* Keyword arguments are passed through list.sort() which will check
	   them. */
	if !_PyArg_UnpackStack(ts, args[:nargs], "sorted", 1, 1, &seq) {
		return NULL
	}

	newlist := PySequence_List(ts, seq)
	if newlist.IsNULL() {
		return NULL
	}

	// orochi: newlist is an exact list, and list is immutable, so
	// newlist.sort is always list.sort; calling it directly makes no bound
	// method.
	v := list_sort(ts, newlist, args[1:], kwnames)
	if v.IsNULL() {
		return NULL
	}
	return newlist
}

/* AC: cannot convert yet, as needs PEP 457 group support in inspect */
func builtin_vars(ts *ThreadState, self Value, args *TupleObject) Value {
	var v, d Value

	if !PyArg_UnpackTuple(ts, args, "vars", 0, 1, &v) {
		return NULL
	}
	if v.IsNULL() {
		if _PyThreadState_GetFrame(ts) != nil { // _PyEval_GetFrame()
			d = _PyEval_GetFrameLocals(ts)
		} else {
			g := _PyEval_GetGlobalsFromRunningMain(ts)
			if g == nil {
				if PyErr_Occurred(ts) == nil {
					d = _PyEval_GetFrameLocals(ts)
				}
			} else {
				d = g.value()
			}
		}
	} else {
		if PyObject_GetOptionalAttr(ts, v, _Py_ID.__dict__.value(), &d) == 0 {
			PyErr_SetString(ts, PyExc_TypeError, "vars() argument must have __dict__ attribute")
		}
	}
	return d
}

const vars_doc = "vars([object]) -> dictionary\n" +
	"\n" +
	"Without arguments, equivalent to locals().\n" +
	"With an argument, equivalent to object.__dict__."

/* Improved Kahan–Babuška algorithm by Arnold Neumaier
   Neumaier, A. (1974), Rundungsfehleranalyse einiger Verfahren
   zur Summation endlicher Summen.  Z. angew. Math. Mech.,
   54: 39-51. https://doi.org/10.1002/zamm.19740540106
   https://en.wikipedia.org/wiki/Kahan_summation_algorithm#Further_enhancements
*/

// CompensatedSum is a running sum of floats.
type CompensatedSum struct {
	hi float64 /* high-order bits for a running sum */
	lo float64 /* a running compensation for lost low-order bits */
}

func cs_from_double(x float64) CompensatedSum {
	return CompensatedSum{hi: x}
}

func cs_add(total CompensatedSum, x float64) CompensatedSum {
	t := total.hi + x
	if math.Abs(total.hi) >= math.Abs(x) {
		total.lo += (total.hi - t) + x
	} else {
		total.lo += (x - t) + total.hi
	}
	return CompensatedSum{t, total.lo}
}

func cs_to_double(total CompensatedSum) float64 {
	/* Avoid losing the sign on a negative result,
	   and don't let adding the compensation convert
	   an infinite or overflowed sum to a NaN. */
	if total.lo != 0 && !math.IsInf(total.lo, 0) && !math.IsNaN(total.lo) {
		return total.hi + total.lo
	}
	return total.hi
}

/*[clinic input]
sum as builtin_sum

    iterable: object
    /
    start: object(c_default="NULL") = 0

Return the sum of a 'start' value (default: 0) plus an iterable of numbers

When the iterable is empty, return the start value.
This function is intended specifically for use with numeric values and
may reject non-numeric types.
[clinic start generated code]*/

func builtin_sum_impl(ts *ThreadState, module, iterable, start Value) Value {
	result := start
	var temp, item Value

	iter := PyObject_GetIter(ts, iterable)
	if iter.IsNULL() {
		return NULL
	}

	if result.IsNULL() {
		result = PyLong_FromLong(0)
	} else {
		/* reject string values for 'start' parameter */
		if PyUnicode_Check(result) {
			PyErr_SetString(ts, PyExc_TypeError, "sum() can't sum strings [use ''.join(seq) instead]")
			return NULL
		}
		if PyBytes_Check(result) {
			PyErr_SetString(ts, PyExc_TypeError, "sum() can't sum bytes [use b''.join(seq) instead]")
			return NULL
		}
		if PyByteArray_Check(result) {
			PyErr_SetString(ts, PyExc_TypeError, "sum() can't sum bytearray [use b''.join(seq) instead]")
			return NULL
		}
	}

	/* Fast addition by keeping temporary sums in C instead of new Python objects.
	   Assumes all inputs are the same type.  If the assumption fails, default
	   to the more general routine.
	*/
	if PyLong_CheckExact(result) {
		l, overflow := PyLong_AsLongAndOverflow(result)
		i_result := int(l)
		/* If this already overflowed, don't even enter the loop. */
		if overflow == 0 {
			result = NULL
			// orochi: the small ints at the start of a list or tuple.
			rest, index := iterRest(iter)
			for _, v := range rest {
				if !v.isSmallInt() {
					break
				}
				b := int(v.smallInt())
				sum := i_result + b
				if (i_result^sum)&(b^sum) < 0 {
					break
				}
				i_result = sum
				*index++
			}
		}
		for result.IsNULL() {
			item = PyIter_Next(ts, iter)
			if item.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
				return PyLong_FromSsize_t(i_result)
			}
			if PyLong_CheckExact(item) || PyBool_Check(item) {
				var b int
				overflow = 0
				/* Single digits are common, fast, and cannot overflow on unpacking. */
				if _PyLong_IsCompact(item) {
					// _PyLong_CompactValue: a compact int fits in int64.
					small, _ := longValue(item)
					b = int(small)
				} else {
					var lb int64
					lb, overflow = PyLong_AsLongAndOverflow(item)
					b = int(lb)
				}
				if overflow == 0 &&
					(i_result >= 0 && b <= math.MaxInt-i_result ||
						i_result < 0 && b >= math.MinInt-i_result) {
					i_result += b
					continue
				}
			}
			/* Either overflowed or is not an int. Restore real objects and process normally */
			result = PyLong_FromSsize_t(i_result)
			temp = PyNumber_Add(ts, result, item)
			result = temp
			if result.IsNULL() {
				return NULL
			}
		}
	}

	if PyFloat_CheckExact(result) {
		re_sum := cs_from_double(PyFloat_AS_DOUBLE(result))
		result = NULL
		for result.IsNULL() {
			item = PyIter_Next(ts, iter)
			if item.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
				return PyFloat_FromDouble(cs_to_double(re_sum))
			}
			if PyFloat_CheckExact(item) {
				re_sum = cs_add(re_sum, PyFloat_AS_DOUBLE(item))
				continue
			}
			if PyLong_CheckExact(item) {
				value := PyLong_AsDouble(ts, item)
				if value != -1.0 || PyErr_Occurred(ts) == nil {
					re_sum = cs_add(re_sum, value)
					continue
				} else {
					return NULL
				}
			}
			result = PyFloat_FromDouble(cs_to_double(re_sum))
			temp = PyNumber_Add(ts, result, item)
			result = temp
			if result.IsNULL() {
				return NULL
			}
		}
	}

	if PyComplex_CheckExact(result) {
		z := PyComplex_AsCComplex(ts, result)
		re_sum := cs_from_double(z.real)
		im_sum := cs_from_double(z.imag)
		result = NULL
		for result.IsNULL() {
			item = PyIter_Next(ts, iter)
			if item.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
				return PyComplex_FromDoubles(cs_to_double(re_sum), cs_to_double(im_sum))
			}
			if PyComplex_CheckExact(item) {
				z = PyComplex_AsCComplex(ts, item)
				re_sum = cs_add(re_sum, z.real)
				im_sum = cs_add(im_sum, z.imag)
				continue
			}
			if PyLong_CheckExact(item) {
				value := PyLong_AsDouble(ts, item)
				if value != -1.0 || PyErr_Occurred(ts) == nil {
					re_sum = cs_add(re_sum, value)
					continue
				} else {
					return NULL
				}
			}
			if PyFloat_CheckExact(item) {
				value := PyFloat_AS_DOUBLE(item)
				re_sum = cs_add(re_sum, value)
				continue
			}
			result = PyComplex_FromDoubles(cs_to_double(re_sum), cs_to_double(im_sum))
			temp = PyNumber_Add(ts, result, item)
			result = temp
			if result.IsNULL() {
				return NULL
			}
		}
	}

	for {
		item = PyIter_Next(ts, iter)
		if item.IsNULL() {
			/* error, or end-of-sequence */
			if PyErr_Occurred(ts) != nil {
				result = NULL
			}
			break
		}
		/* It's tempting to use PyNumber_InPlaceAdd instead of
		   PyNumber_Add here, to avoid quadratic running time
		   when doing 'sum(list_of_lists, [])'.  However, this
		   would produce a change in behaviour: a snippet like

		     empty = []
		     sum([[x] for x in range(10)], empty)

		   would change the value of empty. In fact, using
		   in-place addition rather that binary addition for
		   any of the steps introduces subtle behavior changes:

		   https://bugs.python.org/issue18305 */
		if _Py_CheckVisit(ts) {
			return NULL
		}
		temp = PyNumber_Add(ts, result, item)
		result = temp
		if result.IsNULL() {
			break
		}
	}
	return result
}

const builtin_sum__doc__ = "sum($module, iterable, /, start=0)\n" +
	"--\n" +
	"\n" +
	"Return the sum of a 'start' value (default: 0) plus an iterable of numbers\n" +
	"\n" +
	"When the iterable is empty, return the start value.\n" +
	"This function is intended specifically for use with numeric values and\n" +
	"may reject non-numeric types."

var builtin_sum_parser = _PyArg_Parser{keywords: []string{"", "start"}, fname: "sum"}

// builtin_sum is the parsing of sum's arguments that Argument Clinic
// generates.
func builtin_sum(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var iterable Value
	start := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &builtin_sum_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	iterable = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	start = args[1]
skip_optional_pos:
	return builtin_sum_impl(ts, module, iterable, start)
}

/*[clinic input]
isinstance as builtin_isinstance

    obj: object
    class_or_tuple: object
    /

Return whether an object is an instance of a class or of a subclass thereof.

A tuple, as in ``isinstance(x, (A, B, ...))``, may be given as the
target to check against.  This is equivalent to ``isinstance(x, A) or
isinstance(x, B) or ...`` etc.
[clinic start generated code]*/

func builtin_isinstance_impl(ts *ThreadState, module, obj, class_or_tuple Value) Value {
	retval := PyObject_IsInstance(ts, obj, class_or_tuple)
	if retval < 0 {
		return NULL
	}
	return PyBool_FromLong(retval != 0)
}

const builtin_isinstance__doc__ = "isinstance($module, obj, class_or_tuple, /)\n" +
	"--\n" +
	"\n" +
	"Return whether an object is an instance of a class or of a subclass thereof.\n" +
	"\n" +
	"A tuple, as in ``isinstance(x, (A, B, ...))``, may be given as the\n" +
	"target to check against.  This is equivalent to ``isinstance(x, A) or\n" +
	"isinstance(x, B) or ...`` etc."

// builtin_isinstance is the parsing of isinstance's arguments that
// Argument Clinic generates.
func builtin_isinstance(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "isinstance", nargs, 2, 2) {
		return NULL
	}
	obj := args[0]
	class_or_tuple := args[1]
	return builtin_isinstance_impl(ts, module, obj, class_or_tuple)
}

/*[clinic input]
issubclass as builtin_issubclass

    cls: object
    class_or_tuple: object
    /

Return whether 'cls' is derived from another class or is the same class.

A tuple, as in ``issubclass(x, (A, B, ...))``, may be given as the
target to check against.  This is equivalent to ``issubclass(x, A) or
issubclass(x, B) or ...``.
[clinic start generated code]*/

func builtin_issubclass_impl(ts *ThreadState, module, cls, class_or_tuple Value) Value {
	retval := PyObject_IsSubclass(ts, cls, class_or_tuple)
	if retval < 0 {
		return NULL
	}
	return PyBool_FromLong(retval != 0)
}

const builtin_issubclass__doc__ = "issubclass($module, cls, class_or_tuple, /)\n" +
	"--\n" +
	"\n" +
	"Return whether 'cls' is derived from another class or is the same class.\n" +
	"\n" +
	"A tuple, as in ``issubclass(x, (A, B, ...))``, may be given as the\n" +
	"target to check against.  This is equivalent to ``issubclass(x, A) or\n" +
	"issubclass(x, B) or ...``."

// builtin_issubclass is the parsing of issubclass's arguments that
// Argument Clinic generates.
func builtin_issubclass(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "issubclass", nargs, 2, 2) {
		return NULL
	}
	cls := args[0]
	class_or_tuple := args[1]
	return builtin_issubclass_impl(ts, module, cls, class_or_tuple)
}

// zipobject is a zip.
type zipobject struct {
	Object
	tuplesize int
	ittuple   Value /* tuple of iterators */
	strict    int32
	// orochi: result, the tuple CPython reuses, is gone (see the file's
	// comment).
	depth int32 // see iternest.go
}

// PyZip_Type is zip.
var PyZip_Type TypeObject

// _zipobject_CAST returns the zipobject op refers to.
func _zipobject_CAST(op Value) *zipobject { return cast[zipobject](op.O) }

// zip_new is zip.__new__.
func zip_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	strict := 0

	if kwds != nil {
		empty := PyTuple_New(0)
		kwlist := []string{"strict"}
		parsed := PyArg_ParseTupleAndKeywords(ts, empty, kwds, "|$p:zip", kwlist, &strict)
		if !parsed {
			return NULL
		}
	}

	/* args must be a tuple */
	return zip_of(ts, typ, args.ObItem, strict)
}

// zip_vectorcall is zip(*iterables) without a tuple of the arguments. orochi:
// CPython has none.
func zip_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if kwnames != nil && len(kwnames.ObItem) != 0 {
		return callTupleDict(ts, type_call, typ, args, kwnames)
	}
	return zip_of(ts, asType(typ), args, 0)
}

// zip_of makes the zip object of the iterables args.
func zip_of(ts *ThreadState, typ *TypeObject, args []Value, strict int) Value {
	var i int
	tuplesize := len(args)

	/* obtain iterators */
	ittuple := PyTuple_New(tuplesize)
	for i = 0; i < tuplesize; i++ {
		item := args[i]
		it := PyObject_GetIter(ts, item)
		if it.IsNULL() {
			return NULL
		}
		ittuple.ObItem[i] = it
	}
	depth := iterator_depth_over_all(ts, ittuple.ObItem)
	if depth < 0 {
		return NULL
	}

	// orochi: the result holder, a tuple of tuplesize Nones that zip_next
	// refills, is gone (see the file's comment).

	/* create zipobject structure */
	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	lz := _zipobject_CAST(op)
	lz.ittuple = ittuple.value()
	lz.depth = depth
	lz.tuplesize = tuplesize
	lz.strict = int32(strict)

	return op
}

// zip_next returns the tuple of the next item of each iterable.
func zip_next(ts *ThreadState, self Value) Value {
	lz := _zipobject_CAST(self)

	var i int
	tuplesize := lz.tuplesize
	var it, item Value
	var result *TupleObject
	var plural string

	if tuplesize == 0 {
		return NULL
	}

	// orochi: the branch that refills lz->result while nothing else
	// refers to it is gone (see the file's comment).
	result = PyTuple_New(tuplesize)
	for i = 0; i < tuplesize; i++ {
		it = PyTuple_GET_ITEM(asTuple(lz.ittuple), i)
		item = Py_TYPE(it).TpIternext(ts, it)
		if item.IsNULL() {
			if lz.strict != 0 {
				goto check
			}
			return NULL
		}
		result.ObItem[i] = item
	}
	return result.value()
check:
	if PyErr_Occurred(ts) != nil {
		if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			// next() on argument i raised an exception (not StopIteration)
			return NULL
		}
		PyErr_Clear(ts)
	}
	if i != 0 {
		// ValueError: zip() argument 2 is shorter than argument 1
		// ValueError: zip() argument 3 is shorter than arguments 1-2
		if i == 1 {
			plural = " "
		} else {
			plural = "s 1-"
		}
		return PyErr_Format(ts, PyExc_ValueError, "zip() argument %zd is shorter than argument%s%zd", i+1, plural, i)
	}
	for i = 1; i < tuplesize; i++ {
		it = PyTuple_GET_ITEM(asTuple(lz.ittuple), i)
		item = Py_TYPE(it).TpIternext(ts, it)
		if !item.IsNULL() {
			if i == 1 {
				plural = " "
			} else {
				plural = "s 1-"
			}
			return PyErr_Format(ts, PyExc_ValueError, "zip() argument %zd is longer than argument%s%zd", i+1, plural, i)
		}
		if PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
				// next() on argument i raised an exception (not StopIteration)
				return NULL
			}
			PyErr_Clear(ts)
		}
		// Argument i is exhausted. So far so good...
	}
	// All arguments are exhausted. Success!
	return NULL
}

// zip_reduce is zip.__reduce__().
func zip_reduce(ts *ThreadState, self Value) Value {
	lz := _zipobject_CAST(self)
	/* Just recreate the zip with the internal iterator tuple */
	ittuple := iterators_unguarded(lz.ittuple)
	if lz.strict != 0 {
		return PyTuple_Pack(typeValue(Py_TYPE(self)), ittuple, Py_True)
	}
	return PyTuple_Pack(typeValue(Py_TYPE(self)), ittuple)
}

// zip_setstate is zip.__setstate__().
func zip_setstate(ts *ThreadState, self, state Value) Value {
	strict := PyObject_IsTrue(ts, state)
	if strict < 0 {
		return NULL
	}
	lz := _zipobject_CAST(self)
	lz.strict = int32(strict)
	return Py_None
}

const zip_doc = "zip(*iterables, strict=False)\n" +
	"--\n" +
	"\n" +
	"The zip object yields n-length tuples, where n is the number of\n" +
	"iterables passed as positional arguments to zip().  The i-th element\n" +
	"in every tuple comes from the i-th iterable argument to zip().  This\n" +
	"continues until the shortest argument is exhausted.\n" +
	"\n" +
	"If strict is true and one of the arguments is exhausted before the\n" +
	"others, raise a ValueError.\n" +
	"\n" +
	"   >>> list(zip('abcdefg', range(3), range(4)))\n" +
	"   [('a', 0, 0), ('b', 1, 1), ('c', 2, 2)]"

func init() {
	PyFilter_Type = TypeObject{
		TpName:      "filter",
		TpBasicsize: 32,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpDoc:       filter_doc,
		TpIter:      PyObject_SelfIter,
		TpIternext:  filter_next,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(filter_reduce), MlFlags: METH_NOARGS, MlDoc: reduce_doc},
		},
		TpNew:        filter_new,
		TpVectorcall: filter_vectorcall,
		layout:       layoutOf[filterobject](0),
	}
	PyMap_Type = TypeObject{
		TpName:      "map",
		TpBasicsize: 40,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpDoc:       map_doc,
		TpIter:      PyObject_SelfIter,
		TpIternext:  map_next,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(map_reduce), MlFlags: METH_NOARGS, MlDoc: reduce_doc},
			{MlName: "__setstate__", MlMeth: methO(map_setstate), MlFlags: METH_O, MlDoc: setstate_doc},
		},
		TpNew:        map_new,
		TpVectorcall: map_vectorcall,
		layout:       layoutOf[mapobject](0),
	}
	PyZip_Type = TypeObject{
		TpName:      "zip",
		TpBasicsize: 48,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpDoc:       zip_doc,
		TpIter:      PyObject_SelfIter,
		TpIternext:  zip_next,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(zip_reduce), MlFlags: METH_NOARGS, MlDoc: reduce_doc},
			{MlName: "__setstate__", MlMeth: methO(zip_setstate), MlFlags: METH_O, MlDoc: setstate_doc},
		},
		TpNew:        zip_new,
		TpVectorcall: zip_vectorcall,
		layout:       layoutOf[zipobject](0),
	}
	registerStaticType(&PyFilter_Type)
	registerStaticType(&PyMap_Type)
	registerStaticType(&PyZip_Type)

	builtin_methods = []PyMethodDef{
		{MlName: "__build_class__", MlMeth: methFastcallKw(builtin___build_class__),
			MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: build_class_doc},
		{MlName: "__import__", MlMeth: methFastcallKw(builtin___import__), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin___import____doc__},
		{MlName: "__lazy_import__", MlMeth: methFastcallKw(builtin___lazy_import__), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin___lazy_import____doc__},
		{MlName: "abs", MlMeth: methO(builtin_abs), MlFlags: METH_O, MlDoc: builtin_abs__doc__},
		{MlName: "all", MlMeth: methO(builtin_all), MlFlags: METH_O, MlDoc: builtin_all__doc__},
		{MlName: "any", MlMeth: methO(builtin_any), MlFlags: METH_O, MlDoc: builtin_any__doc__},
		{MlName: "ascii", MlMeth: methO(builtin_ascii), MlFlags: METH_O, MlDoc: builtin_ascii__doc__},
		{MlName: "bin", MlMeth: methO(builtin_bin), MlFlags: METH_O, MlDoc: builtin_bin__doc__},
		{MlName: "breakpoint", MlMeth: methFastcallKw(builtin_breakpoint), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: breakpoint_doc},
		{MlName: "callable", MlMeth: methO(builtin_callable), MlFlags: METH_O, MlDoc: builtin_callable__doc__},
		{MlName: "chr", MlMeth: methO(builtin_chr), MlFlags: METH_O, MlDoc: builtin_chr__doc__},
		{MlName: "compile", MlMeth: methFastcallKw(builtin_compile), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_compile__doc__},
		{MlName: "delattr", MlMeth: methFastcall(builtin_delattr), MlFlags: METH_FASTCALL, MlDoc: builtin_delattr__doc__},
		{MlName: "dir", MlMeth: methVarargs(builtin_dir), MlFlags: METH_VARARGS, MlDoc: dir_doc},
		{MlName: "divmod", MlMeth: methFastcall(builtin_divmod), MlFlags: METH_FASTCALL, MlDoc: builtin_divmod__doc__},
		{MlName: "eval", MlMeth: methFastcallKw(builtin_eval), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_eval__doc__},
		{MlName: "exec", MlMeth: methFastcallKw(builtin_exec), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_exec__doc__},
		{MlName: "format", MlMeth: methFastcall(builtin_format), MlFlags: METH_FASTCALL, MlDoc: builtin_format__doc__},
		{MlName: "getattr", MlMeth: methFastcall(builtin_getattr), MlFlags: METH_FASTCALL, MlDoc: getattr_doc},
		{MlName: "globals", MlMeth: methNoargs(builtin_globals), MlFlags: METH_NOARGS, MlDoc: builtin_globals__doc__},
		{MlName: "hasattr", MlMeth: methFastcall(builtin_hasattr), MlFlags: METH_FASTCALL, MlDoc: builtin_hasattr__doc__},
		{MlName: "hash", MlMeth: methO(builtin_hash), MlFlags: METH_O, MlDoc: builtin_hash__doc__},
		{MlName: "hex", MlMeth: methO(builtin_hex), MlFlags: METH_O, MlDoc: builtin_hex__doc__},
		{MlName: "id", MlMeth: methO(builtin_id), MlFlags: METH_O, MlDoc: builtin_id__doc__},
		{MlName: "input", MlMeth: methFastcall(builtin_input), MlFlags: METH_FASTCALL, MlDoc: builtin_input__doc__},
		{MlName: "isinstance", MlMeth: methFastcall(builtin_isinstance), MlFlags: METH_FASTCALL, MlDoc: builtin_isinstance__doc__},
		{MlName: "issubclass", MlMeth: methFastcall(builtin_issubclass), MlFlags: METH_FASTCALL, MlDoc: builtin_issubclass__doc__},
		{MlName: "iter", MlMeth: methFastcall(builtin_iter), MlFlags: METH_FASTCALL, MlDoc: iter_doc},
		{MlName: "aiter", MlMeth: methO(builtin_aiter), MlFlags: METH_O, MlDoc: builtin_aiter__doc__},
		{MlName: "len", MlMeth: methO(builtin_len), MlFlags: METH_O, MlDoc: builtin_len__doc__},
		{MlName: "locals", MlMeth: methNoargs(builtin_locals), MlFlags: METH_NOARGS, MlDoc: builtin_locals__doc__},
		{MlName: "max", MlMeth: methFastcallKw(builtin_max), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: max_doc},
		{MlName: "min", MlMeth: methFastcallKw(builtin_min), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: min_doc},
		{MlName: "next", MlMeth: methFastcall(builtin_next), MlFlags: METH_FASTCALL, MlDoc: next_doc},
		{MlName: "anext", MlMeth: methFastcall(builtin_anext), MlFlags: METH_FASTCALL, MlDoc: builtin_anext__doc__},
		{MlName: "oct", MlMeth: methO(builtin_oct), MlFlags: METH_O, MlDoc: builtin_oct__doc__},
		{MlName: "ord", MlMeth: methO(builtin_ord), MlFlags: METH_O, MlDoc: builtin_ord__doc__},
		{MlName: "pow", MlMeth: methFastcallKw(builtin_pow), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_pow__doc__},
		{MlName: "print", MlMeth: methFastcallKw(builtin_print), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_print__doc__},
		{MlName: "repr", MlMeth: methO(builtin_repr), MlFlags: METH_O, MlDoc: builtin_repr__doc__},
		{MlName: "round", MlMeth: methFastcallKw(builtin_round), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_round__doc__},
		{MlName: "setattr", MlMeth: methFastcall(builtin_setattr), MlFlags: METH_FASTCALL, MlDoc: builtin_setattr__doc__},
		{MlName: "sorted", MlMeth: methFastcallKw(builtin_sorted), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_sorted__doc__},
		{MlName: "sum", MlMeth: methFastcallKw(builtin_sum), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: builtin_sum__doc__},
		{MlName: "vars", MlMeth: methVarargs(builtin_vars), MlFlags: METH_VARARGS, MlDoc: vars_doc},
	}
	builtinsmodule = PyModuleDef{
		MName:    "builtins",
		MDoc:     builtin_doc,
		MMethods: builtin_methods,
	}
}

// builtin_methods are the functions of the builtins module. orochi: set
// in init, as some of the functions refer to the module's functions
// (through _PyEval_GetBuiltin) and Go rejects such an initialization cycle.
var builtin_methods []PyMethodDef

const builtin_doc = "Built-in functions, types, exceptions, and other objects.\n" +
	"\n" +
	"This module provides direct access to all 'built-in'\n" +
	"identifiers of Python; for example, builtins.len is\n" +
	"the full name for the built-in function len().\n" +
	"\n" +
	"This module is not normally accessed explicitly by most\n" +
	"applications, but can be useful in modules that provide\n" +
	"objects with the same name as a built-in value, but in\n" +
	"which the built-in of that name is also needed."

// builtinsmodule is the definition of the builtins module.
var builtinsmodule PyModuleDef

// _PyBuiltin_Init returns the builtins module of the interpreter of ts.
// orochi: it also does the parts of pycore_init_builtins
// (Python/pylifecycle.c) that concern the module itself: it adds the
// exceptions (_PyBuiltins_AddExceptions) and sets the interpreter's common
// constants all and any. Setting interp.builtins and sys.modules['builtins']
// stays with the caller, as in CPython.
func _PyBuiltin_Init(ts *ThreadState) Value {
	interp := ts.interp

	config := _PyInterpreterState_GetConfig(interp)

	mod := _PyModule_CreateInitialized(ts, &builtinsmodule)
	if mod.IsNULL() {
		return NULL
	}
	dict := PyModule_GetDict(ts, mod)

	SETBUILTIN := func(NAME string, OBJECT Value) bool {
		return PyDict_SetItemString(ts, dict, NAME, OBJECT) >= 0
	}

	if !SETBUILTIN("None", Py_None) ||
		!SETBUILTIN("Ellipsis", Py_Ellipsis) ||
		!SETBUILTIN("NotImplemented", Py_NotImplemented) ||
		!SETBUILTIN("False", Py_False) ||
		!SETBUILTIN("True", Py_True) ||
		!SETBUILTIN("bool", typeValue(&PyBool_Type)) ||
		!SETBUILTIN("memoryview", typeValue(&PyMemoryView_Type)) ||
		!SETBUILTIN("bytearray", typeValue(&PyByteArray_Type)) ||
		!SETBUILTIN("bytes", typeValue(&PyBytes_Type)) ||
		!SETBUILTIN("classmethod", typeValue(&PyClassMethod_Type)) ||
		!SETBUILTIN("complex", typeValue(&PyComplex_Type)) ||
		!SETBUILTIN("dict", typeValue(&PyDict_Type)) ||
		!SETBUILTIN("enumerate", typeValue(&PyEnum_Type)) ||
		!SETBUILTIN("filter", typeValue(&PyFilter_Type)) ||
		!SETBUILTIN("float", typeValue(&PyFloat_Type)) ||
		!SETBUILTIN("frozendict", typeValue(&PyFrozenDict_Type)) ||
		!SETBUILTIN("frozenset", typeValue(&PyFrozenSet_Type)) ||
		!SETBUILTIN("property", typeValue(&PyProperty_Type)) ||
		!SETBUILTIN("int", typeValue(&PyLong_Type)) ||
		!SETBUILTIN("list", typeValue(&PyList_Type)) ||
		!SETBUILTIN("map", typeValue(&PyMap_Type)) ||
		!SETBUILTIN("object", typeValue(&PyBaseObject_Type)) ||
		!SETBUILTIN("range", typeValue(&PyRange_Type)) ||
		!SETBUILTIN("reversed", typeValue(&PyReversed_Type)) ||
		!SETBUILTIN("sentinel", typeValue(&PySentinel_Type)) ||
		!SETBUILTIN("set", typeValue(&PySet_Type)) ||
		!SETBUILTIN("slice", typeValue(&PySlice_Type)) ||
		!SETBUILTIN("staticmethod", typeValue(&PyStaticMethod_Type)) ||
		!SETBUILTIN("str", typeValue(&PyUnicode_Type)) ||
		!SETBUILTIN("super", typeValue(&PySuper_Type)) ||
		!SETBUILTIN("tuple", typeValue(&PyTuple_Type)) ||
		!SETBUILTIN("type", typeValue(&PyType_Type)) ||
		!SETBUILTIN("zip", typeValue(&PyZip_Type)) {
		return NULL
	}
	debug := PyBool_FromLong(config.OptimizationLevel == 0)
	if PyDict_SetItemString(ts, dict, "__debug__", debug) < 0 {
		return NULL
	}

	// The common constants of pycore_init_builtins.
	all := PyDict_GetItemWithError(ts, dict, _Py_ID.all.value())
	if all.IsNULL() {
		return NULL
	}
	any := PyDict_GetItemWithError(ts, dict, _Py_ID.any.value())
	if any.IsNULL() {
		return NULL
	}
	interp.commonConsts[CONSTANT_BUILTIN_ALL] = all
	interp.commonConsts[CONSTANT_BUILTIN_ANY] = any

	if _PyBuiltins_AddExceptions(ts, mod) < 0 {
		return NULL
	}

	return mod
}

// _PyObject_SupportedAsScript reports whether cmd is an object whose
// source _Py_SourceAsString takes: a str, bytes, a bytearray or another
// object with the buffer protocol.
func _PyObject_SupportedAsScript(cmd Value) bool {
	if PyUnicode_Check(cmd) {
		return true
	} else if PyBytes_Check(cmd) {
		return true
	} else if PyByteArray_Check(cmd) {
		return true
	} else if PyObject_CheckBuffer(cmd) {
		return true
	} else {
		return false
	}
}

// _Py_SourceAsString returns the source code that cmd, the source argument
// of funcname (compile, eval or exec), holds: the UTF-8 of a str (which
// sets PyCF_IGNORE_COOKIE in cf), the bytes of a bytes or bytearray
// object, or those of another object with the buffer protocol, copied to
// *cmd_copy. It raises
// TypeError for other objects (what names the types it takes) and
// SyntaxError for a source with a null byte (Python/pythonrun.c).
// orochi: it returns the source and true, or false with an exception, for
// C's string or NULL. The bytes of a bytearray are a copy, where C points
// into them (nothing runs before the caller compiles them).
func _Py_SourceAsString(ts *ThreadState, cmd Value, funcname, what string, cf *PyCompilerFlags, cmd_copy *Value) ([]byte, bool) {
	var str string
	var view Py_buffer

	*cmd_copy = NULL
	if PyUnicode_Check(cmd) {
		cf.CfFlags |= PyCF_IGNORE_COOKIE
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(cmd)) // PyUnicode_AsUTF8AndSize
		if !ok {
			return nil, false
		}
		str = s
	} else if PyBytes_Check(cmd) {
		str = PyBytes_AS_STRING(cmd)
	} else if PyByteArray_Check(cmd) {
		str = string(PyByteArray_AS_STRING(cmd))
	} else if PyObject_GetBuffer(ts, cmd, &view, PyBUF_SIMPLE) == 0 {
		/* Copy to NUL-terminated buffer. */
		*cmd_copy = bytesCopy(view.Buf[:view.Len]) // PyBytes_FromStringAndSize(view.buf, view.len)
		PyBuffer_Release(ts, &view)
		if cmd_copy.IsNULL() {
			return nil, false
		}
		str = PyBytes_AS_STRING(*cmd_copy)
	} else {
		PyErr_Format(ts, PyExc_TypeError, "%s() arg 1 must be a %s object", funcname, what)
		return nil, false
	}

	if strings.IndexByte(str, 0) >= 0 { // strlen(str) != (size_t)size
		PyErr_SetString(ts, PyExc_SyntaxError, "source code string cannot contain null bytes")
		*cmd_copy = NULL
		return nil, false
	}
	return []byte(str), true
}
