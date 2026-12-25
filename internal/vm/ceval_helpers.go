// Translates the helper functions of Python/ceval.c of CPython 3.15.3 that
// the interpreter loop calls: the binding of arguments to parameters
// (initialize_locals) with its error messages, raise, except and except*,
// unpacking, imports, the name lookups of non-optimized code, the pattern
// matching of match statements, the special methods of with and async
// with, and awaiting.
//
// orochi: left out of ceval.c are the interpreter loop and the frames'
// push and pop (ceval_loop.go and ceval.go), the recursion checks
// (ceval.go), tracing, monitoring, profiling, lltrace and the machine stack
// protection; the tables _PyEval_BinaryOps, _PyEval_ConversionFuncs, the
// NAME_ERROR_MSG messages and _PyEval_LoadGlobalStackRef, which
// ceval_loop.go has; get_exception_handler (orochi's code objects hold
// their exception table as bytecode.Handler values); _Py_LoadAttr_StackRefSteal,
// _PyObjectArray_FromStackRefArray, _PyObjectArray_Free and
// _Py_FunctionAttributeOffsets (stack references and offsetof of the
// specializing interpreter); PyEval_GetLocals and _PyEval_GetFrameLocals
// (frameobject.go); the setters and getters of the coroutine origin tracking
// depth and of the async generator hooks (sysmodule.go); PyEval_EvalCode, PyEval_EvalCodeEx, PyEval_EvalFrame(Ex), PyEval_GetFrame
// and the globals and builtins helpers (ceval.go); PyEval_MergeCompilerFlags
// and PyUnstable_Eval_RequestCodeExtraIndex (C API without users here).

package vm

// Py_GetRecursionLimit returns the recursion limit (sys.getrecursionlimit()).
func Py_GetRecursionLimit(ts *ThreadState) int {
	interp := ts.interp
	return interp.recursionLimit
}

// Py_SetRecursionLimit sets the recursion limit (sys.setrecursionlimit()).
// orochi: a thread state has no py_recursion_limit of its own: the
// interpreter's recursionLimit is the limit of each of its thread states
// (init_threadstate, pystate_threads.go), so the depth of each is taken
// from the old limit; stopping the world (_PyEval_StopTheWorld) is the
// free-threaded build's.
func Py_SetRecursionLimit(ts *ThreadState, newLimit int) {
	interp := ts.interp
	oldLimit := interp.recursionLimit
	interp.recursionLimit = newLimit
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for p := interp.threads.head; p != nil; p = p.next {
		depth := oldLimit - p.pyRecursionRemaining
		p.pyRecursionRemaining = newLimit - depth
		for r := range p.waitingGreenlets {
			r.pyRecursionRemaining += newLimit - oldLimit
		}
	}
}

// The special methods of LOAD_SPECIAL, as Include/internal/pycore_ceval.h
// numbers them.
const (
	SPECIAL___ENTER__  = 0
	SPECIAL___EXIT__   = 1
	SPECIAL___AENTER__ = 2
	SPECIAL___AEXIT__  = 3
	SPECIAL_MAX        = 3
)

// _Py_SpecialMethod is a special method that LOAD_SPECIAL looks up, with
// the messages of the TypeError raised when the type does not have it.
// orochi: C's name is the interned str of the runtime, _Py_ID(NAME); the
// table holds the name as a Go string (nameStr), for the tools that list
// the special methods before the strings exist, and _Py_SpecialMethodName
// returns the str.
type _Py_SpecialMethod struct {
	nameStr         string
	error           string
	errorSuggestion string // improved optional suggestion
}

// _Py_SpecialMethodName returns the name of special method i, a SPECIAL_*
// number: the static string that interning nameStr gives in every
// interpreter (_Py_ID(__enter__) and so on), which is what C's table holds.
// It does not look the string up in the table of interned strings, which
// each with would pay for twice.
func _Py_SpecialMethodName(i int) *StrObject {
	switch i {
	case SPECIAL___ENTER__:
		return _Py_ID.__enter__
	case SPECIAL___EXIT__:
		return _Py_ID.__exit__
	case SPECIAL___AENTER__:
		return _Py_ID.__aenter__
	case SPECIAL___AEXIT__:
		return _Py_ID.__aexit__
	}
	panic("orochi: no such special method")
}

// _Py_SpecialMethods are the special methods of LOAD_SPECIAL, by
// SPECIAL_* number.
var _Py_SpecialMethods = [SPECIAL_MAX + 1]_Py_SpecialMethod{
	SPECIAL___ENTER__: {
		nameStr: "__enter__",
		error: "'%T' object does not support the context manager protocol " +
			"(missed __enter__ method)",
		errorSuggestion: "'%T' object does not support the context manager protocol " +
			"(missed __enter__ method) but it supports the asynchronous " +
			"context manager protocol. Did you mean to use 'async with'?",
	},
	SPECIAL___EXIT__: {
		nameStr: "__exit__",
		error: "'%T' object does not support the context manager protocol " +
			"(missed __exit__ method)",
		errorSuggestion: "'%T' object does not support the context manager protocol " +
			"(missed __exit__ method) but it supports the asynchronous " +
			"context manager protocol. Did you mean to use 'async with'?",
	},
	SPECIAL___AENTER__: {
		nameStr: "__aenter__",
		error: "'%T' object does not support the asynchronous " +
			"context manager protocol (missed __aenter__ method)",
		errorSuggestion: "'%T' object does not support the asynchronous context manager " +
			"protocol (missed __aenter__ method) but it supports the context " +
			"manager protocol. Did you mean to use 'with'?",
	},
	SPECIAL___AEXIT__: {
		nameStr: "__aexit__",
		error: "'%T' object does not support the asynchronous " +
			"context manager protocol (missed __aexit__ method)",
		errorSuggestion: "'%T' object does not support the asynchronous context manager " +
			"protocol (missed __aexit__ method) but it supports the context " +
			"manager protocol. Did you mean to use 'with'?",
	},
}

// PEP 634: Structural Pattern Matching

// _PyEval_MatchKeys returns a tuple of values corresponding to keys, with
// error checks for duplicate/missing keys: None when a key is missing, NULL
// on error.
func _PyEval_MatchKeys(ts *ThreadState, mapping, keys Value) Value {
	nkeys := PyTuple_GET_SIZE(asTuple(keys))
	if nkeys == 0 {
		// No keys means no items.
		return PyTuple_New(0).value()
	}
	// We use the two argument form of map.get(key, default) for two reasons:
	// - Atomically check for a key and get its value without error handling.
	// - Don't cause key creation or resizing in dict subclasses like
	//   collections.defaultdict that define __missing__ (or similar).
	//
	// orochi: _PyObject_GetMethod stands in for _PyObject_GetMethodStackRef.
	// It returns 0 with get NULL on error, where the stack reference version
	// returns -1, and 0 for an attribute that is not an unbound method, where
	// the other one clears self.
	var get Value
	self := mapping
	if _PyObject_GetMethod(ts, mapping, _Py_ID.get, &get) == 0 {
		if get.IsNULL() {
			return NULL
		}
		self = NULL
	}
	seen := PySet_New(ts, NULL)
	if seen.IsNULL() {
		return NULL
	}
	// dummy = object()
	dummy := _PyObject_CallNoArgs(ts, typeValue(&PyBaseObject_Type))
	if dummy.IsNULL() {
		return NULL
	}
	values := PyTuple_New(nkeys)
	for i := 0; i < nkeys; i++ {
		key := asTuple(keys).ObItem[i]
		if PySet_Contains(ts, seen, key) != 0 || PySet_Add(ts, seen, key) != 0 {
			if PyErr_Occurred(ts) == nil {
				// Seen it before!
				PyErr_Format(ts, PyExc_ValueError,
					"mapping pattern checks duplicate key (%R)", key)
			}
			return NULL
		}
		var value Value
		if !self.IsNULL() {
			value = vectorcallStack(ts, get, []Value{self, key, dummy}, nil)
		} else {
			value = vectorcallStack(ts, get, []Value{key, dummy}, nil)
		}
		if value.IsNULL() {
			return NULL
		}
		if Is(value, dummy) {
			// key not in map!
			// Return None:
			return Py_None
		}
		values.ObItem[i] = value
	}
	// Success:
	return values.value()
}

// match_class_attr extracts a named attribute from the subject, with
// additional bookkeeping to raise TypeErrors for repeated lookups. On
// failure, return NULL (with no error set). Use PyErr_Occurred(ts) to
// disambiguate.
func match_class_attr(ts *ThreadState, subject, typ, name, seen Value) Value {
	// Only check for duplicates if seen is not NULL.
	if !seen.IsNULL() {
		if PySet_Contains(ts, seen, name) != 0 || PySet_Add(ts, seen, name) != 0 {
			if PyErr_Occurred(ts) == nil {
				// Seen it before!
				PyErr_Format(ts, PyExc_TypeError,
					"%s() got multiple sub-patterns for attribute %R",
					asType(typ).TpName, name)
			}
			return NULL
		}
	}
	var attr Value
	PyObject_GetOptionalAttr(ts, subject, name, &attr)
	return attr
}

// _PyEval_MatchClass returns, on success (match), a tuple of extracted
// attributes. On failure (no match), return NULL. Use PyErr_Occurred(ts) to
// disambiguate.
//
// orochi: the gotos to fail, which only released references, return NULL.
// There, as C says: we really don't care whether an error was raised or
// not... that's our caller's problem. All we know is that the match failed.
func _PyEval_MatchClass(ts *ThreadState, subject, typ Value, nargs int, kwargs Value) Value {
	if !PyType_Check(typ) {
		e := "class pattern must refer to a class"
		PyErr_Format(ts, PyExc_TypeError, e)
		return NULL
	}
	// First, an isinstance check:
	if PyObject_IsInstance(ts, subject, typ) <= 0 {
		return NULL
	}
	// Short circuit if there aren't any arguments:
	nkwargs := PyTuple_GET_SIZE(asTuple(kwargs))
	nattrs := nargs + nkwargs
	if nattrs == 0 {
		return PyTuple_New(0).value()
	}
	// So far so good:
	var seen Value
	// Only check for duplicates if there is at least one positional attribute
	// and two or more attributes in total. Duplicate keyword attributes are
	// detected during the compile stage and raise a SyntaxError.
	if nargs > 0 && nattrs > 1 {
		seen = PySet_New(ts, NULL)
		if seen.IsNULL() {
			return NULL
		}
	}
	attrs := PyTuple_New(nattrs)
	// NOTE: From this point on, goto fail on failure:
	var matchArgs Value
	// First, the positional subpatterns:
	if nargs != 0 {
		matchSelf := false
		if PyObject_GetOptionalAttr(ts, typ, _Py_ID.__match_args__.value(), &matchArgs) < 0 {
			return NULL
		}
		if !matchArgs.IsNULL() {
			if !PyTuple_CheckExact(matchArgs) {
				e := "%s.__match_args__ must be a tuple (got %s)"
				PyErr_Format(ts, PyExc_TypeError, e,
					asType(typ).TpName,
					Py_TYPE(matchArgs).TpName)
				return NULL
			}
		} else {
			// _Py_TPFLAGS_MATCH_SELF is only acknowledged if the type does not
			// define __match_args__. This is natural behavior for subclasses:
			// it's as if __match_args__ is some "magic" value that is lost as
			// soon as they redefine it.
			matchArgs = PyTuple_New(0).value()
			matchSelf = PyType_HasFeature(asType(typ), _Py_TPFLAGS_MATCH_SELF)
		}
		allowed := PyTuple_GET_SIZE(asTuple(matchArgs))
		if matchSelf {
			allowed = 1
		}
		if allowed < nargs {
			plural := "s"
			if allowed == 1 {
				plural = ""
			}
			PyErr_Format(ts, PyExc_TypeError,
				"%s() accepts %zd positional sub-pattern%s (%zd given)",
				asType(typ).TpName,
				allowed, plural, nargs)
			return NULL
		}
		if matchSelf {
			// Easy. Copy the subject itself, and move on to kwargs.
			PyTuple_SET_ITEM(attrs, 0, subject)
		} else {
			for i := 0; i < nargs; i++ {
				name := asTuple(matchArgs).ObItem[i]
				if !PyUnicode_CheckExact(name) {
					PyErr_Format(ts, PyExc_TypeError,
						"__match_args__ elements must be strings "+
							"(got %s)", Py_TYPE(name).TpName)
					return NULL
				}
				attr := match_class_attr(ts, subject, typ, name, seen)
				if attr.IsNULL() {
					return NULL
				}
				PyTuple_SET_ITEM(attrs, i, attr)
			}
		}
		matchArgs = NULL
	}
	// Finally, the keyword subpatterns:
	for i := 0; i < nkwargs; i++ {
		name := asTuple(kwargs).ObItem[i]
		attr := match_class_attr(ts, subject, typ, name, seen)
		if attr.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(attrs, nargs+i, attr)
	}
	return attrs.value()
}

// format_missing raises the TypeError of missing arguments, whose names
// (their reprs) are in the list names.
func format_missing(ts *ThreadState, kind string, co *PyCodeObject, names *ListObject, qualname Value) {
	var err int
	length := PyList_GET_SIZE(names)
	var nameStr, comma, tail, tmp Value

	/* Deal with the joys of natural language. */
	switch length {
	case 1:
		nameStr = names.ObItem[0]
	case 2:
		nameStr = PyUnicode_FromFormat(ts, "%U and %U",
			names.ObItem[length-2],
			names.ObItem[length-1])
	default:
		tail = PyUnicode_FromFormat(ts, ", %U, and %U",
			names.ObItem[length-2],
			names.ObItem[length-1])
		if tail.IsNULL() {
			return
		}
		/* Chop off the last two objects in the list. This shouldn't actually
		   fail, but we can't be too careful. */
		// orochi: list_ass_slice is PyList_SetSlice of a list.
		err = list_ass_slice(ts, names, length-2, length, NULL)
		if err == -1 {
			return
		}
		/* Stitch everything up into a nice comma-separated list. */
		comma = PyUnicode_FromString(", ")
		tmp = PyUnicode_Join(ts, comma, names.value())
		if tmp.IsNULL() {
			return
		}
		nameStr = PyUnicode_Concat(ts, tmp, tail)
	}
	if nameStr.IsNULL() {
		return
	}
	s := "s"
	if length == 1 {
		s = ""
	}
	PyErr_Format(ts, PyExc_TypeError,
		"%U() missing %zd required %s argument%s: %U",
		qualname,
		length,
		kind,
		s,
		nameStr)
}

// missing_arguments raises the TypeError of the missing positional
// arguments (defcount is the count of defaults) or, when defcount is -1,
// keyword-only arguments.
func missing_arguments(ts *ThreadState, co *PyCodeObject, missing, defcount int, localsplus []Value, qualname Value) {
	var i, j int
	var start, end int
	positional := defcount != -1
	kind := "keyword-only"
	if positional {
		kind = "positional"
	}

	/* Compute the names of the arguments that are missing. */
	missingNames := PyList_New(missing)
	if positional {
		start = 0
		end = co.coArgcount - defcount
	} else {
		start = co.coArgcount
		end = start + int(co.coKwonlyargcount)
	}
	for i = start; i < end; i++ {
		if localsplus[i].IsNULL() {
			raw := co.coLocalsplusnames.ObItem[i]
			name := PyObject_Repr(ts, raw)
			if name.IsNULL() {
				return
			}
			missingNames.ObItem[j] = name
			j++
		}
	}
	format_missing(ts, kind, co, missingNames, qualname)
}

// too_many_positional raises the TypeError of a call that gives more
// positional arguments than the function takes.
func too_many_positional(ts *ThreadState, co *PyCodeObject, given int, defaults *TupleObject, localsplus []Value, qualname Value) {
	var plural bool
	kwonlyGiven := 0
	var sig, kwonlySig Value
	coArgcount := co.coArgcount

	/* Count missing keyword-only args. */
	for i := coArgcount; i < coArgcount+int(co.coKwonlyargcount); i++ {
		if !localsplus[i].IsNULL() {
			kwonlyGiven++
		}
	}
	defcount := 0
	if defaults != nil {
		defcount = PyTuple_GET_SIZE(defaults)
	}
	if defcount != 0 {
		atleast := coArgcount - defcount
		plural = true
		sig = PyUnicode_FromFormat(ts, "from %zd to %zd", atleast, coArgcount)
	} else {
		plural = coArgcount != 1
		sig = PyUnicode_FromFormat(ts, "%zd", coArgcount)
	}
	if sig.IsNULL() {
		return
	}
	if kwonlyGiven != 0 {
		format := " positional argument%s (and %zd keyword-only argument%s)"
		givenS, kwonlyS := "", ""
		if given != 1 {
			givenS = "s"
		}
		if kwonlyGiven != 1 {
			kwonlyS = "s"
		}
		kwonlySig = PyUnicode_FromFormat(ts, format,
			givenS,
			kwonlyGiven,
			kwonlyS)
		if kwonlySig.IsNULL() {
			return
		}
	} else {
		/* This will not fail. */
		// orochi: Py_GetConstant(Py_CONSTANT_EMPTY_STR).
		kwonlySig = unicode_empty.value()
	}
	pluralS := ""
	if plural {
		pluralS = "s"
	}
	wasWere := "were"
	if given == 1 && kwonlyGiven == 0 {
		wasWere = "was"
	}
	PyErr_Format(ts, PyExc_TypeError,
		"%U() takes %U positional argument%s but %zd%U %s given",
		qualname,
		sig,
		pluralS,
		given,
		kwonlySig,
		wasWere)
}

// positional_only_passed_as_keyword raises the TypeError of a call that
// passes positional-only parameters as keywords and returns 1; it returns 0
// when the keywords name none. orochi: the gotos to fail, which only
// released posonly_names, return 1.
func positional_only_passed_as_keyword(ts *ThreadState, co *PyCodeObject, kwcount int, kwnames *TupleObject, fn *PyFunctionObject) int {
	posonlyConflicts := 0
	posonlyNames := PyList_New(0)
	for k := 0; k < int(co.coPosonlyargcount); k++ {
		posonlyName := co.coLocalsplusnames.ObItem[k]

		for k2 := 0; k2 < kwcount; k2++ {
			/* Compare the pointers first and fallback to PyObject_RichCompareBool*/
			kwname := kwnames.ObItem[k2]
			if Is(kwname, posonlyName) {
				if PyList_Append(ts, posonlyNames.value(), kwname) != 0 {
					return 1
				}
				posonlyConflicts++
				continue
			}

			cmp := PyObject_RichCompareBool(ts, posonlyName, kwname, Py_EQ)

			if cmp > 0 {
				if PyList_Append(ts, posonlyNames.value(), kwname) != 0 {
					return 1
				}
				posonlyConflicts++
			} else if cmp < 0 {
				return 1
			}

		}
	}
	if posonlyConflicts != 0 {
		comma := PyUnicode_FromString(", ")
		errorNames := PyUnicode_Join(ts, comma, posonlyNames.value())
		if errorNames.IsNULL() {
			return 1
		}
		PyErr_Format(ts, PyExc_TypeError,
			"%U() got some positional-only arguments passed"+
				" as keyword arguments: '%U'",
			fn.funcQualname, errorNames)
		return 1
	}

	return 0
}

// initializeLocalsSimple binds the overwhelmingly common call: exactly the
// positional parameters, no keywords, *args or **kwargs. It is deliberately
// separate from initialize_locals: the full binder's slow paths make its
// stack frame large enough to dominate a one-argument call when the two
// share a function.
func initializeLocalsSimple(fn *PyFunctionObject, localsplus []Value, args []Value, argcount int, kwnames *TupleObject) bool {
	co := fn.funcCode
	if kwnames != nil || argcount != co.coArgcount || co.coKwonlyargcount != 0 ||
		co.coFlags&(CO_VARARGS|CO_VARKEYWORDS) != 0 {
		return false
	}
	switch argcount {
	case 1:
		localsplus[0] = args[0]
	case 2:
		localsplus[0], localsplus[1] = args[0], args[1]
	default:
		if argcount > 2 {
			copy(localsplus[:argcount], args[:argcount])
		}
	}

	for i := argcount; i < co.coNlocalsplus; i++ {
		localsplus[i].O = nil
	}
	return true
}

// namesNoParameter reports whether the keywords are exact strs of which none
// names a parameter of co that can be given by keyword: they all go to the
// **kwargs.
func namesNoParameter(co *PyCodeObject, keywords []Value) bool {
	params := co.coLocalsplusnames.ObItem[co.coPosonlyargcount : co.coArgcount+int(co.coKwonlyargcount)]
	for _, keyword := range keywords {
		if keyword.O == nil || keyword.O.ObType != &PyUnicode_Type {
			return false
		}
		for _, name := range params {
			if name.O == keyword.O {
				return false
			}
		}
	}
	for _, keyword := range keywords {
		for _, name := range params {
			if shapeKeyEq(asStr(name), asStr(keyword)) {
				return false
			}
		}
	}
	return true
}

// kwargsNameNoParameter reports whether kwdict, the dict that a call with **
// made for its keyword arguments, can be the **kwargs of fn itself: its keys
// are exact strs, none names a parameter, and its table is as large as that of
// a new dict of the same items. Nothing else has the dict.
func kwargsNameNoParameter(fn *PyFunctionObject, kwdict *DictObject) bool {
	co, dk := fn.funcCode, kwdict.maKeys
	if co.coFlags&CO_VARKEYWORDS == 0 || dk.dkKind == DICT_KEYS_GENERAL || int(dk.dkNentries) != kwdict.maUsed ||
		dk.dkLog2Size != estimate_log2_keysize(kwdict.maUsed) {
		return false
	}
	params := co.coLocalsplusnames.ObItem[co.coPosonlyargcount : co.coArgcount+int(co.coKwonlyargcount)]
	for _, name := range params {
		if name.O.ObType != &PyUnicode_Type || unicodekeys_lookup_unicode(dk, name, unicodeHash(asStr(name))) != DKIX_EMPTY {
			return false
		}
	}
	return true
}

// initialize_locals binds the arguments of a call of fn to its parameters
// in localsplus: args holds argcount positional arguments and then the
// values of the keyword arguments kwnames names (nil: none). It returns 0,
// or -1 with an exception set.
//
// orochi: the values are written as they are: the cells of the parameters
// that are cell variables are made after the binding
// (_PyFrame_MakeCellsAndFreeVars). The fail_* labels only released the
// references of args, so their gotos return -1, as kw_fail does.
//
// When kwargs is not nil, it is the dict for the **kwargs of fn with the
// keyword arguments of the call, and kwnames is nil (kwargsNameNoParameter).
func initialize_locals(ts *ThreadState, fn *PyFunctionObject, localsplus []Value, args []Value, argcount int, kwnames *TupleObject, kwargs *DictObject) int {
	co := fn.funcCode
	if initializeLocalsSimple(fn, localsplus, args, argcount, kwnames) {
		return 0
	}
	// The datastack reuses memory without clearing it. A local that binding
	// does not write must be NULL for LoadFast's unbound check and MakeCell.
	for i := 0; i < co.coNlocalsplus; i++ {
		localsplus[i].O = nil
	}
	totalArgs := co.coArgcount + int(co.coKwonlyargcount)
	/* Create a dictionary for keyword parameters (**kwags) */
	var kwdict Value
	var i int
	if co.coFlags&CO_VARKEYWORDS != 0 {
		if kwnames != nil && namesNoParameter(co, kwnames.ObItem) {
			// orochi: no keyword is looked at twice when all go to the dict.
			kwargs = dictFromStrs(kwnames.ObItem, args[argcount:], 1, len(kwnames.ObItem))
			if kwargs != nil {
				kwnames = nil
			}
		}
		if kwargs != nil {
			kwdict = kwargs.value()
		} else {
			kwdict = PyDict_New()
		}
		i = totalArgs
		if co.coFlags&CO_VARARGS != 0 {
			i++
		}
		localsplus[i] = kwdict
	} else {
		kwdict = NULL
	}

	/* Copy all positional arguments into local variables */
	var j, n int
	if argcount > co.coArgcount {
		n = co.coArgcount
	} else {
		n = argcount
	}
	for j = 0; j < n; j++ {
		localsplus[j] = args[j]
	}

	/* Pack other positional arguments into the *args argument */
	if co.coFlags&CO_VARARGS != 0 {
		var u Value
		if argcount == n {
			u = emptyTuple.value()
		} else {
			u = _PyTuple_FromArray(args[n:argcount]).value()
		}
		localsplus[totalArgs] = u
	}
	/* else: too many positional args. Error is reported later */

	/* Handle keyword arguments */
	if kwnames != nil {
		kwcount := PyTuple_GET_SIZE(kwnames)
		for i = 0; i < kwcount; i++ {
			var coVarnames []Value
			keyword := kwnames.ObItem[i]
			valueStackref := args[i+argcount]
			var j int

			if keyword.IsNULL() || !PyUnicode_Check(keyword) {
				PyErr_Format(ts, PyExc_TypeError,
					"%U() keywords must be strings",
					fn.funcQualname)
				goto kw_fail
			}

			/* Speed hack: do raw pointer compares. As names are
			normally interned this should almost always hit. */
			coVarnames = co.coLocalsplusnames.ObItem
			for j = int(co.coPosonlyargcount); j < totalArgs; j++ {
				varname := coVarnames[j]
				if Is(varname, keyword) {
					goto kw_found
				}
			}

			/* Slow fallback, just in case */
			for j = int(co.coPosonlyargcount); j < totalArgs; j++ {
				varname := coVarnames[j]
				cmp := PyObject_RichCompareBool(ts, keyword, varname, Py_EQ)
				if cmp > 0 {
					goto kw_found
				} else if cmp < 0 {
					goto kw_fail
				}
			}

			if kwdict.IsNULL() {

				if co.coPosonlyargcount != 0 &&
					positional_only_passed_as_keyword(ts, co,
						kwcount, kwnames, fn) != 0 {
					goto kw_fail
				}

				var suggestionKeyword Value
				if totalArgs > int(co.coPosonlyargcount) {
					possibleKeywords := PyList_New(totalArgs - int(co.coPosonlyargcount))

					for k := int(co.coPosonlyargcount); k < totalArgs; k++ {
						possibleKeywords.ObItem[k-int(co.coPosonlyargcount)] = coVarnames[k]
					}

					suggestionKeyword = _Py_CalculateSuggestions(ts, possibleKeywords.value(), keyword)
				}

				if !suggestionKeyword.IsNULL() {
					PyErr_Format(ts, PyExc_TypeError,
						"%U() got an unexpected keyword argument '%S'. Did you mean '%S'?",
						fn.funcQualname, keyword, suggestionKeyword)
				} else {
					PyErr_Format(ts, PyExc_TypeError,
						"%U() got an unexpected keyword argument '%S'",
						fn.funcQualname, keyword)
				}

				goto kw_fail
			}

			if PyDict_SetItem(ts, kwdict, keyword, valueStackref) == -1 {
				goto kw_fail
			}
			continue

		kw_fail:
			return -1

		kw_found:
			if !localsplus[j].IsNULL() {
				PyErr_Format(ts, PyExc_TypeError,
					"%U() got multiple values for argument '%S'",
					fn.funcQualname, keyword)
				goto kw_fail
			}
			localsplus[j] = valueStackref
		}
	}

	/* Check the number of positional arguments */
	if argcount > co.coArgcount && co.coFlags&CO_VARARGS == 0 {
		too_many_positional(ts, co, argcount, fn.funcDefaults, localsplus,
			fn.funcQualname.value())
		return -1
	}

	/* Add missing positional arguments (copy default values from defs) */
	if argcount < co.coArgcount {
		defcount := 0
		if fn.funcDefaults != nil {
			defcount = PyTuple_GET_SIZE(fn.funcDefaults)
		}
		m := co.coArgcount - defcount
		missing := 0
		for i = argcount; i < m; i++ {
			if localsplus[i].IsNULL() {
				missing++
			}
		}
		if missing != 0 {
			missing_arguments(ts, co, missing, defcount, localsplus,
				fn.funcQualname.value())
			return -1
		}
		if n > m {
			i = n - m
		} else {
			i = 0
		}
		if defcount != 0 {
			defs := fn.funcDefaults.ObItem
			for ; i < defcount; i++ {
				if localsplus[m+i].IsNULL() {
					def := defs[i]
					localsplus[m+i] = def
				}
			}
		}
	}

	/* Add missing keyword arguments (copy default values from kwdefs) */
	if co.coKwonlyargcount > 0 {
		missing := 0
		for i = co.coArgcount; i < totalArgs; i++ {
			if !localsplus[i].IsNULL() {
				continue
			}
			varname := co.coLocalsplusnames.ObItem[i]
			if fn.funcKwdefaults != nil {
				var def Value
				if PyDict_GetItemRef(ts, fn.funcKwdefaults.value(), varname, &def) < 0 {
					return -1
				}
				if !def.IsNULL() {
					localsplus[i] = def
					continue
				}
			}
			missing++
		}
		if missing != 0 {
			missing_arguments(ts, co, missing, -1, localsplus,
				fn.funcQualname.value())
			return -1
		}
	}
	return 0
}

// do_raise is the logic for the raise statement (too complicated for
// inlining). exc NULL re-raises the exception being handled. It returns 1
// when it re-raised it, else 0, always with an exception set.
//
// orochi: the gotos to raise_error, which only released references,
// return 0.
func do_raise(ts *ThreadState, exc, cause Value) int {
	var typ, value Value

	if exc.IsNULL() {
		/* Reraise */
		// orochi: _PyErr_GetTopmostException returns the exc_value of
		// the item of the exc_info stack.
		exc = _PyErr_GetTopmostException(ts)
		if Is(exc, Py_None) || exc.IsNULL() {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"No active exception to reraise")
			return 0
		}
		PyErr_SetRaisedException(ts, exc)
		return 1
	}

	/* We support the following forms of raise:
	   raise
	   raise <instance>
	   raise <type> */

	if PyExceptionClass_Check(exc) {
		typ = exc
		value = _PyObject_CallNoArgs(ts, exc)
		if value.IsNULL() {
			return 0
		}
		if !PyExceptionInstance_Check(value) {
			PyErr_Format(ts, PyExc_TypeError,
				"calling %R should have returned an instance of "+
					"BaseException, not %R",
				typ, typeValue(Py_TYPE(value)))
			return 0
		}
	} else if PyExceptionInstance_Check(exc) {
		value = exc
		typ = typeValue(Py_TYPE(exc)) // PyExceptionInstance_Class(exc)
	} else {
		/* Not something you can raise.  You get an exception
		   anyway, just not what you specified :-) */
		PyErr_SetString(ts, PyExc_TypeError,
			"exceptions must derive from BaseException")
		return 0
	}

	if !cause.IsNULL() {
		var fixedCause Value
		if PyExceptionClass_Check(cause) {
			fixedCause = _PyObject_CallNoArgs(ts, cause)
			if fixedCause.IsNULL() {
				return 0
			}
			if !PyExceptionInstance_Check(fixedCause) {
				PyErr_Format(ts, PyExc_TypeError,
					"calling %R should have returned an instance of "+
						"BaseException, not %R",
					cause, typeValue(Py_TYPE(fixedCause)))
				return 0
			}
		} else if PyExceptionInstance_Check(cause) {
			fixedCause = cause
		} else if Is(cause, Py_None) {
			fixedCause = NULL
		} else {
			PyErr_SetString(ts, PyExc_TypeError,
				"exception causes must derive from "+
					"BaseException")
			return 0
		}
		PyException_SetCause(value, fixedCause)
	}

	_PyErr_SetObject(ts, asType(typ), value)
	return 0
}

// _PyEval_ExceptionGroupMatch is the logic for matching an exception in an
// except* clause (too complicated for inlining): it stores in *match the
// part of exc_value that match_type matches (None: none) and in *rest the
// rest (None: none), and returns 0, or -1 on error.
func _PyEval_ExceptionGroupMatch(ts *ThreadState, frame *_PyInterpreterFrame, excValue, matchType Value, match, rest *Value) int {
	if Is(excValue, Py_None) {
		*match = Py_None
		*rest = Py_None
		return 0
	}

	if PyErr_GivenExceptionMatches(ts, excValue, matchType) {
		/* Full match of exc itself */
		isEg := _PyBaseExceptionGroup_Check(excValue)
		if isEg {
			*match = excValue
		} else {
			/* naked exception - wrap it */
			excs := PyTuple_Pack(excValue)
			wrapped := _PyExc_CreateExceptionGroup(ts, "", excs)
			if wrapped.IsNULL() {
				return -1
			}
			f := _PyFrame_GetFrameObject(frame)

			tb := _PyTraceBack_FromFrame(ts, NULL, f)
			if tb.IsNULL() {
				return -1
			}
			PyException_SetTraceback(ts, wrapped, tb)
			*match = wrapped
		}
		*rest = Py_None
		return 0
	}

	/* exc_value does not match match_type.
	 * Check for partial match if it's an exception group.
	 */
	if _PyBaseExceptionGroup_Check(excValue) {
		pair := callMethodOneArg(ts, excValue, "split", matchType)
		if pair.IsNULL() {
			return -1
		}

		if !PyTuple_CheckExact(pair) {
			PyErr_Format(ts, PyExc_TypeError,
				"%.200s.split must return a tuple, not %.200s",
				Py_TYPE(excValue).TpName, Py_TYPE(pair).TpName)
			return -1
		}

		// allow tuples of length > 2 for backwards compatibility
		if PyTuple_GET_SIZE(asTuple(pair)) < 2 {
			PyErr_Format(ts, PyExc_TypeError,
				"%.200s.split must return a 2-tuple, "+
					"got tuple of size %zd",
				Py_TYPE(excValue).TpName, PyTuple_GET_SIZE(asTuple(pair)))
			return -1
		}

		// orochi: C does not check that an overridden split() returned
		// exceptions. Anything else is a TypeError here.
		for _, item := range asTuple(pair).ObItem[:2] {
			if !Is(item, Py_None) && !PyExceptionInstance_Check(item) {
				PyErr_Format(ts, PyExc_TypeError,
					"%.200s.split must return a tuple of exceptions or None, not %.200s",
					Py_TYPE(excValue).TpName, Py_TYPE(item).TpName)
				return -1
			}
		}

		*match = asTuple(pair).ObItem[0]
		*rest = asTuple(pair).ObItem[1]
		return 0
	}
	/* no match */
	*match = Py_None
	*rest = excValue
	return 0
}

// _PyEval_UnpackIterable iterates v argcnt times and stores the results in
// out. Return 1 for success, 0 if error.
//
// If argcntafter == -1, do a simple unpack. If it is >= 0, do an unpack
// with a variable target.
//
// orochi: CPython's _PyEval_UnpackIterableStackRef, which pushes the items
// on the stack from its top down; here out takes them in order (out[0] is
// the first item, then the list of a starred target, then the items after
// it), as registers do. On error, those stored so far stay in out, where the
// verifier of marshal data expects an object in every register
// (raisesKeeping), and the other registers are as they were.
func _PyEval_UnpackIterable(ts *ThreadState, v Value, argcnt, argcntafter int, out []Value) int {
	i, j := 0, 0
	ll := 0
	var it Value /* iter(v) */
	var w Value
	var l Value /* variable list */

	it = PyObject_GetIter(ts, v)
	if it.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) &&
			Py_TYPE(v).TpIter == nil && !PySequence_Check(v) {
			PyErr_Format(ts, PyExc_TypeError,
				"cannot unpack non-iterable %.200s object",
				Py_TYPE(v).TpName)
		}
		return 0
	}

	for ; i < argcnt; i++ {
		w = PyIter_Next(ts, it)
		if w.IsNULL() {
			/* Iterator done, via error or exhaustion. */
			if PyErr_Occurred(ts) == nil {
				if argcntafter == -1 {
					PyErr_Format(ts, PyExc_ValueError,
						"not enough values to unpack "+
							"(expected %d, got %d)",
						argcnt, i)
				} else {
					PyErr_Format(ts, PyExc_ValueError,
						"not enough values to unpack "+
							"(expected at least %d, got %d)",
						argcnt+argcntafter, i)
				}
			}
			goto Error
		}
		out[i] = w
	}

	if argcntafter == -1 {
		/* We better have exhausted the iterator now. */
		w = PyIter_Next(ts, it)
		if w.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto Error
			}
			return 1
		}

		if PyList_CheckExact(v) || PyTuple_CheckExact(v) ||
			PyDict_CheckExact(v) {
			// orochi: PyDict_Size(v) or Py_SIZE(v).
			if PyDict_CheckExact(v) {
				ll = PyDict_GET_SIZE(asDict(v))
			} else if PyList_CheckExact(v) {
				ll = PyList_GET_SIZE(asList(v))
			} else {
				ll = PyTuple_GET_SIZE(asTuple(v))
			}
			if ll > argcnt {
				PyErr_Format(ts, PyExc_ValueError,
					"too many values to unpack (expected %d, got %zd)",
					argcnt, ll)
				goto Error
			}
		}
		PyErr_Format(ts, PyExc_ValueError,
			"too many values to unpack (expected %d)",
			argcnt)
		goto Error
	}

	l = PySequence_List(ts, it)
	if l.IsNULL() {
		goto Error
	}
	out[i] = l
	i++

	ll = PyList_GET_SIZE(asList(l))
	if ll < argcntafter {
		PyErr_Format(ts, PyExc_ValueError,
			"not enough values to unpack (expected at least %d, got %zd)",
			argcnt+argcntafter, argcnt+ll)
		goto Error
	}

	/* Pop the "after-variable" args off the list. */
	for j = argcntafter; j > 0; j, i = j-1, i+1 {
		out[i] = asList(l).ObItem[ll-j]
	}
	/* Resize the list. */
	// orochi: Py_SET_SIZE(l, ll - argcntafter); the items moved out are
	// cleared from the list's array first.
	clear(asList(l).ObItem[ll-argcntafter:])
	asList(l).ObItem = asList(l).ObItem[:ll-argcntafter]
	return 1

Error:
	return 0
}

// PyEval_GetFuncName returns the name of the function fn, for messages.
func PyEval_GetFuncName(fn Value) string {
	if PyMethod_Check(fn) {
		return PyEval_GetFuncName(PyMethod_GET_FUNCTION(fn))
	} else if PyFunction_Check(fn) {
		return PyUnicode_AsUTF8(asFunction(fn).funcName)
	} else if PyCFunction_Check(fn) {
		return cast[PyCFunctionObject](fn.O).mMl.MlName
	} else {
		return Py_TYPE(fn).TpName
	}
}

// PyEval_GetFuncDesc returns what follows the name of the function fn in
// messages: "()" for functions, " object" for other callables.
func PyEval_GetFuncDesc(fn Value) string {
	if PyMethod_Check(fn) {
		return "()"
	} else if PyFunction_Check(fn) {
		return "()"
	} else if PyCFunction_Check(fn) {
		return "()"
	} else {
		return " object"
	}
}

// _PyEval_ImportName is IMPORT_NAME: __import__(name, globals, locals,
// fromlist, level) with the __import__ of the builtins of frame.
func _PyEval_ImportName(ts *ThreadState, frame *_PyInterpreterFrame, name, fromlist, level Value) Value {
	var importFunc Value
	if PyMapping_GetOptionalItem(ts, builtinsValue(frame.fBuiltins), _Py_ID.__import__.value(), &importFunc) < 0 {
		return NULL
	}
	if importFunc.IsNULL() {
		PyErr_SetString(ts, PyExc_ImportError, "__import__ not found")
		return NULL
	}
	// orochi: the fast path of _PyEval_ImportNameWithImport, for the
	// default __import__, here, where it saves a call that passes seven
	// values.
	if _PyImport_IsDefaultImportFunc(ts.interp, importFunc) {
		locals := objectValue(frame.fLocals)
		if locals.IsNULL() {
			locals = Py_None
		}
		ilevel := PyLong_AsInt(ts, level)
		if ilevel == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return PyImport_ImportModuleLevelObject(ts, name, frame.fGlobals.value(), locals, fromlist, ilevel)
	}
	return _PyEval_ImportNameWithImport(ts, importFunc,
		frame.fGlobals.value(), objectValue(frame.fLocals), name, fromlist, level)
}

// _PyEval_ImportNameWithImport calls importFunc as __import__, with the
// direct C implementation when it is the default one.
func _PyEval_ImportNameWithImport(ts *ThreadState, importFunc, globals, locals,
	name, fromlist, level Value) Value {
	if locals.IsNULL() {
		locals = Py_None
	}

	/* Fast path for not overloaded __import__. */
	if _PyImport_IsDefaultImportFunc(ts.interp, importFunc) {
		ilevel := PyLong_AsInt(ts, level)
		if ilevel == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return PyImport_ImportModuleLevelObject(ts,
			name,
			globals,
			locals,
			fromlist,
			ilevel)
	}

	args := []Value{name, globals, locals, fromlist, level}
	return vectorcallStack(ts, importFunc, args, nil)
}

// check_lazy_import_compatibility reports whether the module __lazy_modules__
// of globals forces the import of name to be lazy.
func check_lazy_import_compatibility(ts *ThreadState, globals *DictObject,
	name, level Value) int {
	// Check if this module should be imported lazily due to
	// the compatibility mode support via __lazy_modules__.
	var lazyModules, absName Value
	res := -1

	if globals != nil &&
		PyMapping_GetOptionalItem(ts, globals.value(), _Py_ID.__lazy_modules__.value(), &lazyModules) < 0 {
		return -1
	}
	if lazyModules.IsNULL() {
		return 0
	}

	ilevel := PyLong_AsInt(ts, level)
	if ilevel == -1 && PyErr_Occurred(ts) != nil {
		goto error
	}

	absName = _PyImport_GetAbsName(ts, name, globals.value(), ilevel)
	if absName.IsNULL() {
		goto error
	}

	res = PySequence_Contains(ts, lazyModules, absName)
error:
	return res
}

// is_lazy_import_module_level reports whether the current frame executes at
// module level.
func is_lazy_import_module_level(ts *ThreadState) bool {
	frame := _PyEval_GetFrame(ts)
	return frame != nil && frame.fGlobals != nil && Is(objectValue(frame.fLocals), frame.fGlobals.value())
}

// _PyEval_LazyImportName is IMPORT_NAME when the import may be lazy: the
// global policy, __lazy_modules__ and the lazy bit of the oparg decide, and
// the import goes through builtins' __lazy_import__.
func _PyEval_LazyImportName(ts *ThreadState, frame *_PyInterpreterFrame,
	name, fromlist, level Value, lazy int) Value {
	builtins := builtinsValue(frame.fBuiltins)
	globals := frame.fGlobals.value()
	locals := objectValue(frame.fLocals)

	res := NULL
	var lazyImportFunc Value

	// Check if global policy overrides the local syntax
	switch PyImport_GetLazyImportsMode(ts) {
	case PyImport_LAZY_ALL:
		if lazy == 0 {
			if is_lazy_import_module_level(ts) {
				lazy = 1
			}
		}
	case PyImport_LAZY_NORMAL:
	}

	if lazy == 0 {
		// See if __lazy_modules__ forces this to be lazy.
		// __lazy_modules__ only applies at module level; exec() inside
		// functions or classes should remain eager.
		if is_lazy_import_module_level(ts) {
			lazy = check_lazy_import_compatibility(ts, frame.fGlobals, name, level)
			if lazy < 0 {
				return NULL
			}
		}
	}

	if lazy == 0 {
		// Not a lazy import or lazy imports are disabled, fallback to the
		// regular import.
		return _PyEval_ImportName(ts, frame, name, fromlist, level)
	}

	if PyMapping_GetOptionalItem(ts, builtins, _Py_ID.__lazy_import__.value(), &lazyImportFunc) < 0 {
		goto error
	}
	if lazyImportFunc.IsNULL() {
		PyErr_SetString(ts, PyExc_ImportError, "__lazy_import__ not found")
		goto error
	}

	if locals.IsNULL() {
		locals = Py_None
	}

	if _PyImport_IsDefaultLazyImportFunc(ts.interp, lazyImportFunc) {
		ilevel := PyLong_AsInt(ts, level)
		if ilevel == -1 && PyErr_Occurred(ts) != nil {
			goto error
		}

		res = _PyImport_LazyImportModuleLevelObject(
			ts, name, builtins, globals, locals, fromlist, ilevel)
		goto error
	}

	res = vectorcallStack(ts, lazyImportFunc, []Value{name, globals, locals, fromlist, level}, nil)
error:
	return res
}

// _PyEval_ImportFrom is IMPORT_FROM: the attribute name of the module v,
// falling back on the submodule in sys.modules (a circular import), with
// CPython's messages for the ImportError when there is neither.
func _PyEval_ImportFrom(ts *ThreadState, v, name Value) Value {
	var x Value
	var fullmodname, modName, origin, modNameOrUnknown, errmsg, spec Value
	var isPossiblyShadowing, isPossiblyShadowingStdlib, rc int

	if PyObject_GetOptionalAttr(ts, v, name, &x) != 0 {
		return x
	}
	/* Issue #17636: in case this failed because of a circular relative
	   import, try to fallback on reading the module directly from
	   sys.modules. */
	if PyObject_GetOptionalAttr(ts, v, _Py_ID.__name__.value(), &modName) < 0 {
		return NULL
	}
	if modName.IsNULL() || !PyUnicode_Check(modName) {
		modName = NULL
		goto error
	}
	fullmodname = PyUnicode_FromFormat(ts, "%U.%U", modName, name)
	if fullmodname.IsNULL() {
		return NULL
	}
	x = PyImport_GetModule(ts, fullmodname)
	if x.IsNULL() && PyErr_Occurred(ts) == nil {
		goto error
	}
	return x

error:
	if modName.IsNULL() {
		modNameOrUnknown = PyUnicode_FromString("<unknown module name>")
	} else {
		modNameOrUnknown = modName
	}
	// mod_name is no longer an owned reference

	origin = NULL
	if PyObject_GetOptionalAttr(ts, v, _Py_ID.__spec__.value(), &spec) < 0 {
		return NULL
	}
	if spec.IsNULL() {
		errmsg = PyUnicode_FromFormat(ts,
			"cannot import name %R from %R (unknown location)",
			name, modNameOrUnknown)
		goto done_with_errmsg
	}
	if _PyModuleSpec_GetFileOrigin(ts, spec, &origin) < 0 {
		goto done
	}

	isPossiblyShadowing = _PyModule_IsPossiblyShadowing(ts, origin)
	if isPossiblyShadowing < 0 {
		goto done
	}
	isPossiblyShadowingStdlib = 0
	if isPossiblyShadowing != 0 {
		var stdlibModules Value
		if _PySys_GetOptionalAttrString(ts, "stdlib_module_names", &stdlibModules) < 0 {
			goto done
		}
		if !stdlibModules.IsNULL() && PyAnySet_Check(stdlibModules) {
			isPossiblyShadowingStdlib = PySet_Contains(ts, stdlibModules, modNameOrUnknown)
			if isPossiblyShadowingStdlib < 0 {
				goto done
			}
		}
	}

	if origin.IsNULL() && PyModule_Check(v) {
		// Fall back to __file__ for diagnostics if we don't have
		// an origin that is a location
		origin = PyModule_GetFilenameObject(ts, v)
		if origin.IsNULL() {
			if !PyErr_ExceptionMatches(ts, PyExc_SystemError) {
				goto done
			}
			// PyModule_GetFilenameObject raised "module filename missing"
			PyErr_Clear(ts)
		}
	}

	if isPossiblyShadowingStdlib != 0 {
		errmsg = PyUnicode_FromFormat(ts,
			"cannot import name %R from %R "+
				"(consider renaming %R since it has the same "+
				"name as the standard library module named %R "+
				"and prevents importing that standard library module)",
			name, modNameOrUnknown, origin, modNameOrUnknown)
	} else {
		rc = _PyModuleSpec_IsInitializing(ts, spec)
		if rc < 0 {
			goto done
		} else if rc > 0 {
			if isPossiblyShadowing != 0 {
				// For non-stdlib modules, only mention the possibility of
				// shadowing if the module is being initialized.
				errmsg = PyUnicode_FromFormat(ts,
					"cannot import name %R from %R "+
						"(consider renaming %R if it has the same name "+
						"as a library you intended to import)",
					name, modNameOrUnknown, origin)
			} else if !origin.IsNULL() {
				errmsg = PyUnicode_FromFormat(ts,
					"cannot import name %R from partially initialized module %R "+
						"(most likely due to a circular import) (%S)",
					name, modNameOrUnknown, origin)
			} else {
				errmsg = PyUnicode_FromFormat(ts,
					"cannot import name %R from partially initialized module %R "+
						"(most likely due to a circular import)",
					name, modNameOrUnknown)
			}
		} else {
			if !origin.IsNULL() {
				errmsg = PyUnicode_FromFormat(ts,
					"cannot import name %R from %R (%S)",
					name, modNameOrUnknown, origin)
			} else {
				errmsg = PyUnicode_FromFormat(ts,
					"cannot import name %R from %R (unknown location)",
					name, modNameOrUnknown)
			}
		}
	}

done_with_errmsg:
	if !errmsg.IsNULL() {
		/* NULL checks for mod_name and origin done by _PyErr_SetImportErrorWithNameFrom */
		_PyErr_SetImportErrorWithNameFrom(ts, errmsg, modName, origin, name)
	}

done:
	return NULL
}

const CANNOT_CATCH_MSG = "catching classes that do not inherit from " +
	"BaseException is not allowed"

const CANNOT_EXCEPT_STAR_EG = "catching ExceptionGroup with except* " +
	"is not allowed. Use except instead."

// _PyEval_CheckExceptTypeValid raises the TypeError of an except clause
// whose type (or a type of whose tuple) is not an exception class, and
// returns -1; it returns 0 otherwise.
func _PyEval_CheckExceptTypeValid(ts *ThreadState, right Value) int {
	if PyTuple_Check(right) {
		length := PyTuple_GET_SIZE(asTuple(right))
		for i := 0; i < length; i++ {
			exc := asTuple(right).ObItem[i]
			if !PyExceptionClass_Check(exc) {
				PyErr_SetString(ts, PyExc_TypeError,
					CANNOT_CATCH_MSG)
				return -1
			}
		}
	} else {
		if !PyExceptionClass_Check(right) {
			PyErr_SetString(ts, PyExc_TypeError,
				CANNOT_CATCH_MSG)
			return -1
		}
	}
	return 0
}

// _PyEval_CheckExceptStarTypeValid is _PyEval_CheckExceptTypeValid for
// except*, which also rejects exception groups.
func _PyEval_CheckExceptStarTypeValid(ts *ThreadState, right Value) int {
	if _PyEval_CheckExceptTypeValid(ts, right) < 0 {
		return -1
	}

	/* reject except *ExceptionGroup */

	isSubclass := 0
	if PyTuple_Check(right) {
		length := PyTuple_GET_SIZE(asTuple(right))
		for i := 0; i < length; i++ {
			exc := asTuple(right).ObItem[i]
			isSubclass = PyObject_IsSubclass(ts, exc, typeValue(PyExc_BaseExceptionGroup))
			if isSubclass < 0 {
				return -1
			}
			if isSubclass != 0 {
				break
			}
		}
	} else {
		isSubclass = PyObject_IsSubclass(ts, right, typeValue(PyExc_BaseExceptionGroup))
		if isSubclass < 0 {
			return -1
		}
	}
	if isSubclass != 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			CANNOT_EXCEPT_STAR_EG)
		return -1
	}
	return 0
}

// _Py_Check_ArgsIterable raises the TypeError of f(*args) whose args is
// not iterable, and returns -1; it returns 0 otherwise.
func _Py_Check_ArgsIterable(ts *ThreadState, fn, args Value) int {
	if Py_TYPE(args).TpIter == nil && !PySequence_Check(args) {
		PyErr_Format(ts, PyExc_TypeError,
			"Value after * must be an iterable, not %.200s",
			Py_TYPE(args).TpName)
		return -1
	}
	return 0
}

// _PyEval_FormatKwargsError turns the exception of merging the mapping
// kwargs of f(**kwargs) into the TypeError of the call; dupkey is the key
// of a duplicated keyword argument, when _PyDict_MergeUniq found one.
func _PyEval_FormatKwargsError(ts *ThreadState, fn, kwargs, dupkey Value) {
	if !dupkey.IsNULL() {
		funcstr := _PyObject_FunctionStr(ts, fn)
		PyErr_Format(ts, PyExc_TypeError,
			"%V got multiple values for keyword argument '%S'",
			funcstr, "function", dupkey)
		return
	}
	/* _PyDict_MergeUniq raises attribute
	 * error (percolated from an attempt
	 * to get 'keys' attribute) instead of
	 * a type error if its second argument
	 * is not a mapping.
	 */
	if PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
		exc := PyErr_GetRaisedException(ts)
		hasKeys := PyObject_HasAttrWithError(ts, kwargs, _Py_ID.keys.value())
		if hasKeys == 0 {
			PyErr_Format(ts, PyExc_TypeError,
				"Value after ** must be a mapping, not %T",
				kwargs)
		} else {
			_PyErr_ChainExceptions1(ts, exc)
		}
	}
}

// _PyEval_FormatExcCheckArg raises exc with the message format_str of the
// name obj (a str); a NameError gets obj as its name, for the suggestions
// of the traceback.
func _PyEval_FormatExcCheckArg(ts *ThreadState, exc *TypeObject, formatStr string, obj Value) {
	if obj.IsNULL() {
		return
	}

	objStr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(obj))
	if !ok {
		return
	}

	PyErr_Format(ts, exc, formatStr, objStr)

	if exc == PyExc_NameError {
		// Include the name in the NameError exceptions to offer suggestions later.
		exc := PyErr_GetRaisedException(ts)
		if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_NameError)) {
			if cast[PyNameErrorObject](exc.O).name.IsNULL() {
				// We do not care if this fails because we are going to restore the
				// NameError anyway.
				PyObject_SetAttr(ts, exc, _Py_ID.name.value(), obj)
			}
		}
		PyErr_SetRaisedException(ts, exc)
	}
}

// _PyEval_FormatExcUnbound raises the error of reading the unbound local,
// cell or free variable oparg of co (an index of its localsplus).
func _PyEval_FormatExcUnbound(ts *ThreadState, co *PyCodeObject, oparg int) {
	var name Value
	/* Don't stomp existing exception */
	if PyErr_Occurred(ts) != nil {
		return
	}
	name = co.coLocalsplusnames.ObItem[oparg]
	if oparg < PyUnstable_Code_GetFirstFree(co) {
		_PyEval_FormatExcCheckArg(ts, PyExc_UnboundLocalError,
			UNBOUNDLOCAL_ERROR_MSG, name)
	} else {
		_PyEval_FormatExcCheckArg(ts, PyExc_NameError,
			UNBOUNDFREE_ERROR_MSG, name)
	}
}

// _PyEval_FormatAwaitableError raises the TypeError of async with when the
// object that __aenter__ (oparg 1) or __aexit__ (oparg 2) returned, of type
// typ, cannot be awaited.
func _PyEval_FormatAwaitableError(ts *ThreadState, typ *TypeObject, oparg int) {
	// orochi: tp_as_async is part of the type object, so its am_await
	// alone says whether the type has one.
	if typ.AmAwait == nil {
		if oparg == 1 {
			PyErr_Format(ts, PyExc_TypeError,
				"'async with' received an object from __aenter__ "+
					"that does not implement __await__: %.100s",
				typ.TpName)
		} else if oparg == 2 {
			PyErr_Format(ts, PyExc_TypeError,
				"'async with' received an object from __aexit__ "+
					"that does not implement __await__: %.100s",
				typ.TpName)
		}
	}
}

// _PyEval_GetAIter is GET_AITER: the asynchronous iterator of obj, or NULL
// with an exception set. orochi: C has the code in the instruction; here the
// call that makes an asynchronous generator expression runs it too.
func _PyEval_GetAIter(ts *ThreadState, obj Value) Value {
	typ := Py_TYPE(obj)
	getter := typ.AmAiter
	if getter == nil {
		PyErr_Format(ts, PyExc_TypeError,
			"'async for' requires an object with "+
				"__aiter__ method, got %.100s",
			typ.TpName)
		return NULL
	}
	iter := getter(ts, obj)
	if iter.IsNULL() {
		return NULL
	}
	if Py_TYPE(iter).AmAnext == nil {
		PyErr_Format(ts, PyExc_TypeError,
			"'async for' received an object from __aiter__ "+
				"that does not implement __anext__: %.100s",
			Py_TYPE(iter).TpName)
		return NULL
	}
	return iter
}

// _PyEval_GetANext is GET_ANEXT: the awaitable of aiter.__anext__().
func _PyEval_GetANext(ts *ThreadState, aiter Value) Value {
	var getter unaryfunc
	var nextIter Value
	typ := Py_TYPE(aiter)
	if PyAsyncGen_CheckExact(aiter) {
		// orochi: async_gen_anext without its tracking: the SEND that
		// follows awaits the result.
		ag := _PyGen_CAST(aiter)
		if async_gen_init_hooks(ts, ag) != 0 {
			return NULL
		}
		return async_gen_asend_new(ag, NULL)
	}
	// orochi: tp_as_async is part of the type object.
	getter = typ.AmAnext

	if getter != nil {
		nextIter = getter(ts, aiter)
		if nextIter.IsNULL() {
			return NULL
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"'async for' requires an iterator with "+
				"__anext__ method, got %.100s",
			typ.TpName)
		return NULL
	}

	awaitable := _PyCoro_GetAwaitableIter(ts, nextIter)
	if awaitable.IsNULL() {
		_PyErr_FormatFromCause(ts,
			PyExc_TypeError,
			"'async for' received an invalid object "+
				"from __anext__: %.100s",
			Py_TYPE(nextIter).TpName)
	}
	return awaitable
}

// _PyEval_GetAwaitable is GET_AWAITABLE: the iterator of awaiting
// iterable; oparg says where the awaitable comes from, for the message.
func _PyEval_GetAwaitable(ts *ThreadState, iterable Value, oparg int) Value {
	iter := _PyCoro_GetAwaitableIter(ts, iterable)

	if iter.IsNULL() {
		_PyEval_FormatAwaitableError(ts, Py_TYPE(iterable), oparg)
	} else if PyCoro_CheckExact(iter) {
		yf := _PyGen_yf(cast[PyGenObject](iter.O))
		if !yf.IsNULL() {
			/* `iter` is a coroutine object that is being
			   awaited, `yf` is a pointer to the current awaitable
			   being awaited on. */
			iter = NULL
			PyErr_SetString(ts, PyExc_RuntimeError,
				"coroutine is being awaited already")
		}
	}
	return iter
}

// _PyEval_LoadName is LOAD_NAME: name in the locals, the globals or the
// builtins of frame.
func _PyEval_LoadName(ts *ThreadState, frame *_PyInterpreterFrame, name *StrObject) Value {
	var value Value
	var namespace Value
	if frame.fLocals == nil {
		PyErr_SetString(ts, PyExc_SystemError,
			"no locals found")
		return NULL
	}
	namespace = objectValue(frame.fLocals)
	if PyMapping_GetOptionalItem(ts, objectValue(frame.fLocals), name.value(), &value) < 0 {
		return NULL
	}
	if !value.IsNULL() {
		goto found
	}
	namespace = frame.fGlobals.value()
	if PyDict_GetItemRef(ts, frame.fGlobals.value(), name.value(), &value) < 0 {
		return NULL
	}
	if !value.IsNULL() {
		goto found
	}
	namespace = builtinsValue(frame.fBuiltins)
	if PyMapping_GetOptionalItem(ts, builtinsValue(frame.fBuiltins), name.value(), &value) < 0 {
		return NULL
	}
	if value.IsNULL() {
		_PyEval_FormatExcCheckArg(
			ts, PyExc_NameError,
			NAME_ERROR_MSG, name.value())
		return NULL
	}
found:
	if PyLazyImport_CheckExact(value) {
		value = _PyLazyImport_Reify(ts, value, name.value(), namespace)
	}
	return value
}

// type_has_special_method checks if a 'cls' provides the given special
// method.
func type_has_special_method(ts *ThreadState, cls *TypeObject, name *StrObject) bool {
	// _PyType_Lookup() does not set an exception and returns a borrowed ref
	r := _PyType_Lookup(ts, cls, name)
	return !r.IsNULL() && Py_TYPE(r).TpDescrGet != nil
}

// _PyEval_SpecialMethodCanSuggest reports whether the type of self has the
// special methods of the other kind of with statement than oparg's (a
// SPECIAL_* number), for the suggestion of LOAD_SPECIAL's TypeError.
// orochi: it returns a bool, as its callers test it.
func _PyEval_SpecialMethodCanSuggest(ts *ThreadState, self Value, oparg int) bool {
	typ := Py_TYPE(self)
	switch oparg {
	case SPECIAL___ENTER__, SPECIAL___EXIT__:
		return type_has_special_method(ts, typ, _Py_ID.__aenter__) &&
			type_has_special_method(ts, typ, _Py_ID.__aexit__)
	case SPECIAL___AENTER__, SPECIAL___AEXIT__:
		return type_has_special_method(ts, typ, _Py_ID.__enter__) &&
			type_has_special_method(ts, typ, _Py_ID.__exit__)
	default:
		Py_FatalError("unsupported special method")
	}
	return false
}
