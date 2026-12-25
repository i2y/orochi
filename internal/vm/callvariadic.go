package vm

import "unsafe"

// Calls of Python functions with *args and **kwargs: CPython makes them with
// CALL_PY_GENERAL and CALL_KW_PY, whose _PY_FRAME_GENERAL and _PY_FRAME_KW bind
// the arguments with initialize_locals. pushPositional does what
// initialize_locals does for a call without keywords that is not an error, in
// one pass over the parameters.
//
// A decorator has one code for the wrappers of all functions, and each of its
// calls sees another callee. So the guard of a positional call is not a function
// but a property of its code (variadicCallee), as for the exact functions of
// OpCallPySimple, and its cache holds nothing. For a CALL_KW, what each keyword
// binds is worked out once for the code that the site calls
// (kwVariadicCache).

// variadicCallee reports whether callable is a function with *args or **kwargs
// whose frame pushPositional can push: it makes no generator, its locals are
// not a mapping, and it has no compiled code to enter.
func variadicCallee(callable Value) bool {
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return false
	}
	code := asFunction(callable).funcCode
	return code.coFlags&(CO_VARARGS|CO_VARKEYWORDS) != 0 && ordinaryCode(code)
}

// variadicMethod reports whether callable is a method object of a variadicCallee.
func variadicMethod(callable Value) bool {
	return Py_IS_TYPE(callable, &PyMethod_Type) && variadicCallee(asMethod(callable).imFunc)
}

// ordinaryCode reports whether a call of a function of code pushes a frame of the
// interpreter with fast locals and runs it.
func ordinaryCode(code *PyCodeObject) bool {
	return code.coFlags&(CO_OPTIMIZED|CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == CO_OPTIMIZED && !aotHasEntry(code)
}

// pushPositional pushes the frame of a call of fn, whose code is ordinaryCode,
// from the frame previous with the positional arguments args. kwargs is the dict
// for the **kwargs, nil for a new one. It returns nil, with nothing changed, when initialize_locals has to bind them: when there are
// too many or too few, or a keyword-only parameter has no default that a lookup
// of strs finds.
func pushPositional(ts *ThreadState, fn *PyFunctionObject, args []Value, kwargs *DictObject, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code := fn.funcCode
	argcount, flags := code.coArgcount, int(code.coFlags)
	given := len(args)
	if given > argcount {
		if flags&CO_VARARGS == 0 {
			return nil
		}
		given = argcount
	}
	var defaults []Value
	if missing := argcount - given; missing != 0 {
		if fn.funcDefaults == nil || missing > len(fn.funcDefaults.ObItem) {
			return nil
		}
		defaults = fn.funcDefaults.ObItem[len(fn.funcDefaults.ObItem)-missing:]
	}
	if !closureFits(fn, code) {
		return nil
	}
	frame := pushCallFrame(ts, fn, previous)
	locals := frame.localsplus
	next := argcount
	if n := int(code.coKwonlyargcount); n != 0 {
		next += n
		if !keywordOnlyDefaults(fn, code, locals[argcount:next], false) {
			clear_thread_frame(ts, frame)
			return nil
		}
	}
	for i, arg := range args[:given] {
		locals[i] = arg
	}
	copy(locals[given:argcount], defaults)
	if flags&CO_VARARGS != 0 {
		rest := emptyTuple
		if given < len(args) {
			rest = _PyTuple_FromArray(args[given:])
		}
		locals[next] = rest.value()
		next++
	}
	if flags&CO_VARKEYWORDS != 0 {
		if kwargs == nil {
			kwargs = newDict()
		}
		locals[next] = kwargs.value()
		next++
	}
	finishBinding(frame, fn, code, next)
	return frame
}

// closureFits reports whether the closure of fn has a cell for each free
// variable of code.
func closureFits(fn *PyFunctionObject, code *PyCodeObject) bool {
	return code.coNfreevars == 0 || fn.funcClosure != nil && len(fn.funcClosure.ObItem) == int(code.coNfreevars)
}

// keywordOnlyDefaults writes the defaults of the keyword-only parameters to
// params, the registers of them; when some are bound already, only to those that
// are NULL. It reports whether each has a value now. No comparison runs Python
// code: another table than one of strs is not looked at.
func keywordOnlyDefaults(fn *PyFunctionObject, code *PyCodeObject, params []Value, some bool) bool {
	names := code.coLocalsplusnames.ObItem[code.coArgcount:]
	for i := range params {
		if some && !params[i].IsNULL() {
			continue
		}
		kd := fn.funcKwdefaults
		if kd == nil || kd.maKeys.dkKind == DICT_KEYS_GENERAL {
			return false
		}
		ix := _PyDictKeys_StringLookup(kd.maKeys, names[i])
		if ix < 0 {
			return false
		}
		params[i] = DK_UNICODE_ENTRIES(kd.maKeys)[ix].meValue
	}
	return true
}

// finishBinding ends the set-up of frame, whose first bound registers have the
// parameters: it makes the other variables unbound, and the cells and the free
// variables.
func finishBinding(frame *_PyInterpreterFrame, fn *PyFunctionObject, code *PyCodeObject, bound int) {
	locals := frame.localsplus
	for i := bound; i < code.coNlocalsplus; i++ {
		locals[i].O = nil
	}
	if code.coNcellvars|code.coNfreevars != 0 {
		_PyFrame_MakeCellsAndFreeVars(frame, code, fn)
	}
	framestressPoisonFrame(frame)
}

// enterPushed makes next, a new frame that the instruction at pc of frame calls,
// the current one.
func enterPushed(ts *ThreadState, frame, next *_PyInterpreterFrame, pc int) {
	frame.instrPtr = pc
	next.monNext, next.monPending = 0, 0
	ts.currentFrame = next
	ts.pyRecursionRemaining--
}

// callVariadic makes the call of the OpCallNative at pc, whose kind is
// cacheCallPyVariadic and whose callable is in register base: it pushes the
// callee's frame, which evalFast goes on with. When the guard fails, or the call
// needs what OpCallPySimple leaves to the driver too, or raises, nothing has
// happened.
func callVariadic(ts *ThreadState, frame *_PyInterpreterFrame, base int32, pc int, regs []Value, args0, total int32) int {
	callable := regLoad(regs, base)
	if Py_IS_TYPE(callable, &PyMethod_Type) && args0 == base+2 {
		// _MAYBE_EXPAND_METHOD, as in evalFast's calls of Python functions.
		m := asMethod(callable)
		callable = m.imFunc
		regStore(regs, base+1, m.imSelf)
		regStore(regs, base, callable)
		args0--
		total++
	}
	if !variadicCallee(callable) {
		return nativeCallMiss
	}
	if ts.pyRecursionRemaining <= 0 {
		return nativeCallRefused
	}
	if framestressBuild {
		frame.instrPtr = pc
	}
	framestressBeforeCall(ts)
	counted := ts.entryBreaker()
	if counted && !ts.mayEnter(asFunction(callable).funcCode) {
		return nativeCallRefused
	}
	next := pushPositional(ts, asFunction(callable), regs[args0:args0+total], nil, frame)
	if next == nil {
		ts.uncountEntry(counted)
		return nativeCallRefused
	}
	enterPushed(ts, frame, next, pc)
	return nativeCallEntered
}

// kwVariadicCache is the cache of a CALL_KW site that calls functions of one code
// with *args or **kwargs (cacheCallPyKwVariadic). What the function itself has,
// its defaults and its closure, is read at each call.
type kwVariadicCache struct {
	// kwnames is the tuple of keyword names of the site.
	kwnames *TupleObject
	// slots has the parameter that each keyword binds, or -1 for one that goes
	// to the **kwargs; it is nil when all do.
	slots []int32
	// rest has the names of those that go to the **kwargs.
	rest []Value
}

// maxKwRest is how many keywords of a kwVariadicCache go to the **kwargs, when
// others do not.
const maxKwRest = 8

// makeKwVariadicCache works out what the keywords of a CALL_KW with the names
// kwnames bind in a function of code, as initialize_locals does. It returns nil
// for a call that raises, and for names that are not exact strs.
func makeKwVariadicCache(code *PyCodeObject, nargs int, kwnames *TupleObject) *kwVariadicCache {
	keywords := kwnames.ObItem
	positional := nargs - len(keywords)
	if code.coFlags&(CO_VARARGS|CO_VARKEYWORDS) == 0 || !ordinaryCode(code) || positional < 0 ||
		positional > code.coArgcount && code.coFlags&CO_VARARGS == 0 {
		return nil
	}
	names := code.coLocalsplusnames.ObItem[:code.coArgcount+int(code.coKwonlyargcount)]
	bound := make([]bool, len(names))
	for i := range min(positional, code.coArgcount) {
		bound[i] = true
	}
	aux := &kwVariadicCache{kwnames: kwnames, slots: make([]int32, len(keywords))}
	for k, keyword := range keywords {
		slot := parameterNamed(code, keyword)
		switch {
		case slot == -2 || slot >= 0 && bound[slot] || slot < 0 && code.coFlags&CO_VARKEYWORDS == 0:
			return nil
		case slot >= 0:
			bound[slot] = true
		default:
			aux.rest = append(aux.rest, keyword)
		}
		aux.slots[k] = int32(slot)
	}
	if len(aux.rest) == len(keywords) {
		aux.slots = nil
		if estimate_log2_keysize(len(keywords)) >= 8 {
			return nil // too many for dictFromStrs
		}
	} else if len(aux.rest) > maxKwRest {
		return nil
	}
	return aux
}

// parameterNamed returns the parameter of code that keyword binds, -1 when there
// is none, and -2 when that cannot be told without a rich comparison.
func parameterNamed(code *PyCodeObject, keyword Value) int {
	names := code.coLocalsplusnames.ObItem[:code.coArgcount+int(code.coKwonlyargcount)]
	for i := int(code.coPosonlyargcount); i < len(names); i++ {
		if names[i].O == keyword.O {
			return i
		}
	}
	if keyword.O == nil || keyword.O.ObType != &PyUnicode_Type {
		return -2
	}
	for i := int(code.coPosonlyargcount); i < len(names); i++ {
		if names[i].O.ObType != &PyUnicode_Type {
			return -2
		}
		if shapeKeyEq(asStr(names[i]), asStr(keyword)) {
			return i
		}
	}
	return -1
}

// kwVariadicGuard is the guard of a cacheCallPyKwVariadic for a call of callable
// with nargs arguments, self and keyword values included.
func kwVariadicGuard(c *inlineCache, callable Value, nargs int, kwnames *TupleObject) bool {
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return false
	}
	code := asFunction(callable).funcCode
	return c.entry.is(unsafe.Pointer(code)) && nargs == int(c.index) && (*kwVariadicCache)(c.owner.pointer()).kwnames == kwnames && !aotHasEntry(code)
}

// pushKwVariadic is the hit of a cacheCallPyKwVariadic for the CALL_KW at pc,
// whose arguments are args, the last of them the values of the keywords. It
// makes the callee's frame the current one and returns it, or nil, with nothing
// changed, for a call that the generic instruction has to make.
func pushKwVariadic(ts *ThreadState, frame *_PyInterpreterFrame, c *inlineCache, pc int, callable Value, args []Value) *_PyInterpreterFrame {
	if ts.pyRecursionRemaining <= 0 {
		return nil
	}
	aux := (*kwVariadicCache)(c.owner.pointer())
	if framestressBuild {
		frame.instrPtr = pc
	}
	framestressBeforeCall(ts)
	counted := ts.entryBreaker()
	if counted && !ts.mayEnter(asFunction(callable).funcCode) {
		return nil
	}
	fn := asFunction(callable)
	positional := len(args) - len(aux.kwnames.ObItem)
	next := pushWithKeywords(ts, fn, args[:positional], args[positional:], aux.slots, frame)
	if next == nil {
		ts.uncountEntry(counted)
		return nil
	}
	code := fn.funcCode
	if code.coFlags&CO_VARKEYWORDS != 0 {
		var kwargs *DictObject
		switch values := args[positional:]; {
		case aux.slots == nil:
			kwargs = dictFromStrs(aux.rest, values, 1, len(values))
		case len(aux.rest) == 0:
			kwargs = newDict()
		default:
			var room [maxKwRest]Value
			n := 0
			for k, slot := range aux.slots {
				if slot < 0 {
					room[n] = values[k]
					n++
				}
			}
			kwargs = dictFromStrs(aux.rest, room[:n], 1, n)
		}
		setKwargs(next, code, kwargs)
	}
	finishKeywords(next, fn, code)
	enterPushed(ts, frame, next, pc)
	return next
}

// pushWithKeywords pushes the frame of a call of fn, whose code is ordinaryCode,
// with the positional arguments args and keyword arguments, of which the value k
// goes to the parameter slots[k] unless that is negative. It writes the
// parameters and the *args, not the **kwargs (setKwargs, then finishKeywords).
// It returns nil, with nothing changed, when a parameter has no value or two, or
// there are too many arguments.
func pushWithKeywords(ts *ThreadState, fn *PyFunctionObject, args, values []Value, slots []int32, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code := fn.funcCode
	argcount := code.coArgcount
	given := min(len(args), argcount)
	if given < len(args) && code.coFlags&CO_VARARGS == 0 || !closureFits(fn, code) {
		return nil
	}
	frame := pushCallFrame(ts, fn, previous)
	locals := frame.localsplus
	params := argcount + int(code.coKwonlyargcount)
	copy(locals, args[:given])
	for i := given; i < params; i++ {
		locals[i].O = nil
	}
	for k, slot := range slots {
		if slot >= 0 {
			if locals[slot].O != nil {
				clear_thread_frame(ts, frame)
				return nil
			}
			locals[slot] = values[k]
		}
	}
	for i := given; i < argcount; i++ {
		if locals[i].O != nil {
			continue
		}
		d := -1
		if fn.funcDefaults != nil {
			d = i - argcount + len(fn.funcDefaults.ObItem)
		}
		if d < 0 {
			clear_thread_frame(ts, frame)
			return nil
		}
		locals[i] = fn.funcDefaults.ObItem[d]
	}
	if params != argcount && !keywordOnlyDefaults(fn, code, locals[argcount:params], true) {
		clear_thread_frame(ts, frame)
		return nil
	}
	if code.coFlags&CO_VARARGS != 0 {
		rest := emptyTuple
		if given < len(args) {
			rest = _PyTuple_FromArray(args[given:])
		}
		locals[params] = rest.value()
	}
	return frame
}

// setKwargs makes kwargs the **kwargs of frame, which runs code.
func setKwargs(frame *_PyInterpreterFrame, code *PyCodeObject, kwargs *DictObject) {
	i := code.coArgcount + int(code.coKwonlyargcount)
	if code.coFlags&CO_VARARGS != 0 {
		i++
	}
	frame.localsplus[i] = kwargs.value()
}

// finishKeywords is finishBinding after pushWithKeywords.
func finishKeywords(frame *_PyInterpreterFrame, fn *PyFunctionObject, code *PyCodeObject) {
	bound := code.coArgcount + int(code.coKwonlyargcount)
	if code.coFlags&CO_VARARGS != 0 {
		bound++
	}
	if code.coFlags&CO_VARKEYWORDS != 0 {
		bound++
	}
	finishBinding(frame, fn, code, bound)
}

// fillKwVariadicCache fills the cache of the CALL_KW at pc for functions of the
// code of callable. It reports whether it did.
func fillKwVariadicCache(ts *ThreadState, ownerCode *PyCodeObject, pc int, callable Value, nargs int, kwnames *TupleObject) bool {
	code := asFunction(callable).funcCode
	aux := makeKwVariadicCache(code, nargs, kwnames)
	if aux == nil {
		return false
	}
	c := cacheAt(ownerCode, pc)
	c.publishStrong(unsafe.Pointer(aux), unsafe.Pointer(code), NULL)
	c.shapeOrBuiltins = nil
	c.version = 0
	c.auxVersion = 0
	c.index = int32(nargs)
	c.kind = cacheCallPyKwVariadic
	c.backoffShift = 0
	registerPythonFunctionCache(ts, ownerCode, pc)
	return true
}
