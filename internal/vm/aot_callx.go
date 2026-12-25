package vm

// The calls of compiled code whose arguments are not one for each parameter
// by position: those with keywords or with fewer arguments, and those of
// functions with keyword-only parameters, *args or **kwargs.
//
// orochi: none of this is CPython's. aotBindArgs does what initialize_locals
// does for a call that raises nothing, without any effect that could be seen
// if the interpreter then makes the call after all: a call that raises, and
// one whose binding could run Python code (a name that is no exact str), are
// left to the interpreter, which binds the arguments again.

// aotCanEnter reports whether a call can enter compiled code that takes
// nargs arguments (AOTFunc.Args), one for each parameter of co: *args as a
// tuple and **kwargs as a dict. A generator or coroutine starts otherwise.
// The compiled code itself makes the cells of its frame (AOTMakeCells).
func aotCanEnter(co *PyCodeObject, nargs int) bool {
	return co.coFlags&(CO_OPTIMIZED|CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == CO_OPTIMIZED &&
		nargs == aotNumParams(co)
}

// aotPlainCall reports whether a call of a function of co with positional
// arguments and no others is one of compiled code with an argument for each
// parameter: that of a coSimpleCall, or of a closure.
func aotPlainCall(co *PyCodeObject, positional int) bool {
	return aotHasEntry(co) && positional == co.coArgcount && co.coKwonlyargcount == 0 &&
		co.coFlags&(CO_VARARGS|CO_VARKEYWORDS) == 0
}

// aotNumParams is the number of the parameters of co, *args and **kwargs
// included.
func aotNumParams(co *PyCodeObject) int {
	n := co.coArgcount + int(co.coKwonlyargcount)
	if co.coFlags&CO_VARARGS != 0 {
		n++
	}
	if co.coFlags&CO_VARKEYWORDS != 0 {
		n++
	}
	return n
}

// aotEnterBound is aotEnterGeneric for a call with the arguments args, the
// last of which have the names kwnames, that is not a simple positional one.
// fn's code is compiled (aotHasEntry).
func aotEnterBound(ts *ThreadState, frame *_PyInterpreterFrame, pc int, fn *PyFunctionObject, args []Value, kwnames *TupleObject) (res Value, entered bool) {
	if AOTNoEntry(ts) {
		return NULL, false
	}
	if kwnames == nil && aotPlainCall(fn.funcCode, len(args)) {
		return aotEnterGeneric(ts, frame, pc, fn, args)
	}
	n := aotNumParams(fn.funcCode)
	bound := aotArgs(ts, n)
	if aotBindArgs(ts, fn, args, kwnames, bound) {
		res, entered = aotEnterGeneric(ts, frame, pc, fn, bound)
	}
	clear(bound)
	return res, entered
}

// aotVectorcallBound is aotVectorcall for such a call.
func aotVectorcallBound(ts *ThreadState, fn *PyFunctionObject, args []Value, kwnames *TupleObject) (res Value, ok bool) {
	if AOTNoEntry(ts) {
		return NULL, false
	}
	bound := aotArgs(ts, aotNumParams(fn.funcCode))
	if aotBindArgs(ts, fn, args, kwnames, bound) {
		if aotEntryGuards(ts, fn.funcCode.coAOT, bound) {
			res = aotEnter(ts, fn, bound)
			ok = !aotIsRefused(res)
		}
		if !ok {
			aotNoteRefused(ts, fn.funcCode)
		}
	}
	clear(bound)
	return res, ok
}

// aotArgs returns the thread's buffer for the arguments of an entry, n NULLs.
// An entry (AOTFunc.Entry) reads its arguments before anything else runs, so
// that the calls that the compiled code makes can use the buffer again. While
// they run it still holds the arguments of the outer one.
func aotArgs(ts *ThreadState, n int) []Value {
	if n > len(ts.aotArgs) {
		ts.aotArgs = make([]Value, max(n, 16))
	}
	args := ts.aotArgs[:n:n]
	clear(args)
	return args
}

// aotBindArgs writes the parameters of a call of fn with the arguments args,
// the last of which have the names kwnames, to params, NULLs, in the order of
// their registers. It returns false for a call that raises or whose binding
// could run Python code, with no exception set.
func aotBindArgs(ts *ThreadState, fn *PyFunctionObject, args []Value, kwnames *TupleObject, params []Value) bool {
	co := fn.funcCode
	total := co.coArgcount + int(co.coKwonlyargcount)
	npos := len(args)
	if kwnames != nil {
		npos -= len(kwnames.ObItem)
	}
	n := min(npos, co.coArgcount)
	copy(params, args[:n])
	last := total
	if co.coFlags&CO_VARARGS != 0 {
		if npos == n {
			params[last] = emptyTuple.value()
		} else {
			params[last] = _PyTuple_FromArray(args[n:npos]).value()
		}
		last++
	} else if npos > n {
		return false // too many
	}
	var kwdict Value
	if co.coFlags&CO_VARKEYWORDS != 0 {
		kwdict = PyDict_New()
		params[last] = kwdict
	}
	names := co.coLocalsplusnames.ObItem
	if kwnames != nil {
	keywords:
		for i, keyword := range kwnames.ObItem {
			if !PyUnicode_CheckExact(keyword) {
				return false
			}
			for j := int(co.coPosonlyargcount); j < total; j++ {
				if Is(names[j], keyword) {
					if !params[j].IsNULL() {
						return false // two values
					}
					params[j] = args[npos+i]
					continue keywords
				}
			}
			for j := int(co.coPosonlyargcount); j < total; j++ {
				if _PyUnicode_Equal(asStr(names[j]), asStr(keyword)) {
					if !params[j].IsNULL() {
						return false
					}
					params[j] = args[npos+i]
					continue keywords
				}
			}
			if kwdict.IsNULL() {
				return false // no such parameter
			}
			if PyDict_SetItem(ts, kwdict, keyword, args[npos+i]) < 0 {
				PyErr_Clear(ts)
				return false
			}
		}
	}
	if npos < co.coArgcount {
		var defaults []Value
		if fn.funcDefaults != nil {
			defaults = fn.funcDefaults.ObItem
		}
		first := co.coArgcount - len(defaults)
		for i := npos; i < co.coArgcount; i++ {
			if params[i].IsNULL() {
				if i < first {
					return false // missing
				}
				params[i] = defaults[i-first]
			}
		}
	}
	for i := co.coArgcount; i < total; i++ {
		if params[i].IsNULL() {
			if params[i] = aotKwDefault(ts, fn, names[i]); params[i].IsNULL() {
				return false
			}
		}
	}
	return true
}

// aotKwDefault returns the default of the keyword-only parameter name of fn,
// or NULL: a lookup in func.__kwdefaults__, which can be any dict, that runs
// no Python code.
func aotKwDefault(ts *ThreadState, fn *PyFunctionObject, name Value) Value {
	d := fn.funcKwdefaults
	if d == nil || !PyDict_CheckExact(d.value()) || !DK_IS_UNICODE(d.maKeys) {
		return NULL
	}
	var value Value
	if PyDict_GetItemRef(ts, d.value(), name, &value) < 0 {
		PyErr_Clear(ts)
		return NULL
	}
	return value
}

// The defaults for the calls from compiled code (package aotrt).

// AOTDefault returns the default of the parameter i of fn, one that can be
// given by position, or NULL when it has none now: code can replace
// func.__defaults__.
func AOTDefault(fn *PyFunctionObject, i int) Value {
	if fn.funcDefaults == nil {
		return NULL
	}
	defaults := fn.funcDefaults.ObItem
	if i -= fn.funcCode.coArgcount - len(defaults); uint(i) >= uint(len(defaults)) {
		return NULL
	}
	return defaults[i]
}

// AOTKwDefault returns the default of the keyword-only parameter i of fn, or
// NULL when it has none now.
func AOTKwDefault(ts *ThreadState, fn *PyFunctionObject, i int) Value {
	return aotKwDefault(ts, fn, fn.funcCode.coLocalsplusnames.ObItem[i])
}

// AOTKwDict returns the new dict of a **kwargs parameter: items are a name,
// its value, the next name and so on. The names are exact strs.
func AOTKwDict(ts *ThreadState, items ...Value) Value {
	dict := PyDict_New()
	for i := 0; i < len(items); i += 2 {
		if PyDict_SetItem(ts, dict, items[i], items[i+1]) < 0 {
			return NULL
		}
	}
	return dict
}
