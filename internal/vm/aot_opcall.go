package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// The generic calls of framed compiled code (see aot_ops.go): the calls of the
// interpreter, whose callable, self and arguments are in the registers of the
// frame, with the inline cache of the instruction. The result is returned,
// and is in register A.

// AOTCall is the CALL at pc.
func AOTCall(ts *ThreadState, frame *AOTFrame, pc int) Value {
	code := asCode(frame.fExecutable)
	in := &code.code[pc]
	if in.Op == bytecode.OpCallNative {
		out := in.A
		ts.cRecursionRemaining--
		r, _ := callNativeRun(ts, frame, pc, in, &code.coCaches[pc])
		ts.cRecursionRemaining++
		switch r {
		case nativeCallHit, nativeCallAwaited:
			return regLoad(frame.localsplus, out)
		case nativeCallFail:
			return NULL
		case nativeCallRefused:
			// The interpreter makes a call that compiled code does not take.
			ts.aotRefused = false
			args0, total := nativeCallArgs(frame.localsplus, in)
			fn := asFunction(frame.localsplus[in.B])
			aotNoteRefused(ts, fn.funcCode)
			return aotCallResult(frame, out, aotInterpret(ts, frame, fn, frame.localsplus[args0:args0+total], int(total), nil))
		}
	}
	return aotCallAdaptive(ts, frame, code, pc)
}

// aotCallResult writes the result of a call to register out, unless the call
// raised: a handler can read what the register held before.
func aotCallResult(frame *AOTFrame, out int32, res Value) Value {
	if !res.IsNULL() {
		frame.localsplus[out] = res
	}
	return res
}

// AOTCallKw is the CALL_KW at pc.
func AOTCallKw(ts *ThreadState, frame *AOTFrame, pc int) Value {
	return aotCallAdaptive(ts, frame, asCode(frame.fExecutable), pc)
}

// aotCallAdaptive is the CALL or CALL_KW at pc, but for the hits of AOTCall.
func aotCallAdaptive(ts *ThreadState, frame *AOTFrame, code *PyCodeObject, pc int) Value {
	regs := frame.localsplus
	c := &code.coCaches[pc]
	for {
		in := &code.code[pc]
		out, base, nargs := in.A, int(in.B), int(in.C)
		callable := regs[base]
		// _MAYBE_EXPAND_METHOD
		if regs[base+1].IsNULL() && Py_IS_TYPE(callable, &PyMethod_Type) {
			m := asMethod(callable)
			regs[base+1] = m.imSelf
			callable = m.imFunc
			regs[base] = callable
		}
		args := regs[base+2 : base+2+nargs]
		if !regs[base+1].IsNULL() {
			args = regs[base+1 : base+2+nargs]
		}
		// The names of the keyword arguments of a CALL_KW.
		var kwnames *TupleObject
		// Whether the call ends with a _CHECK_PERIODIC: CALL_KW and a hit of
		// CALL_LEN do not.
		periodic := true
		switch in.Op {
		case bytecode.OpCallNative:
			ts.cRecursionRemaining--
			r := driveNativeCall(ts, frame, code, in, pc, regs)
			ts.cRecursionRemaining++
			switch r {
			case callSiteDone:
				return regs[out]
			case callSiteRetry:
				continue
			case callSiteFail:
				return NULL
			}

		case bytecode.OpCallPySimple, bytecode.OpCallPyGeneral:
			hit := false
			if Py_IS_TYPE(callable, &PyFunction_Type) {
				fn := asFunction(callable)
				switch c.kind {
				case cacheCallPySimple:
					if hit = c.entry.is(unsafe.Pointer(fn.funcCode)) && len(args) == fn.funcCode.coArgcount; hit {
						framestressBeforeCall(ts)
						return aotCallResult(frame, out, aotInterpret(ts, frame, fn, args, len(args), nil))
					}
				case cacheCallPyGeneral, cacheCallPyGeneralCells:
					if hit = generalCallGuard(c, callable, len(args), nil); hit {
						// A push that is refused (pending work, the recursion
						// limit) is no miss.
						if newFrame := pushGeneralCall(ts, frame, c, pc, regs, callable, base+2+nargs-len(args), len(args), nil); newFrame != nil {
							return aotCallResult(frame, out, aotEval(ts, newFrame))
						}
					}
				}
			}
			if !hit && callPySimpleMiss(ts, frame, code, pc, regs, callable, base+2+nargs-len(args), len(args)) {
				continue
			}

		case bytecode.OpCallLen:
			if c.kind == cacheCallLen && c.value.is(callable) && len(args) == 1 {
				if n, ok := AOTQuickLen(args[0]); ok {
					framestressBeforeCall(ts)
					regs[out] = MakeInt(n)
					return regs[out]
				}
				periodic = false
			} else {
				isLen := builtinLenCallable(callable) && len(args) == 1
				if c.kind != cacheEmpty || !isLen {
					noteSimpleCallMiss(code, pc)
				}
				if c.kind != cacheCallPySimpleMegamorphic && isLen {
					fillLenCallCache(ts, code, pc, callable, len(args))
					continue
				}
			}

		case bytecode.OpCallKw:
			kwnames = asTuple(regs[base+2+nargs])
			periodic = false
			if c.kind != cacheCallPySimpleMegamorphic {
				if newFrame := callKwSite(ts, frame, code, pc, in, regs); newFrame != nil {
					return aotCallResult(frame, out, aotEval(ts, newFrame))
				}
			}

		default: // OpCall
			if c.kind == cacheEmpty {
				ts.cRecursionRemaining-- // the count that the guard of a C function reads
				fillEmptyCallSite(ts, frame, code, pc, regs, callable, args, len(args))
				ts.cRecursionRemaining++
				if c.kind == cacheCallPyAOT {
					continue
				}
			}
		}
		framestressBeforeCall(ts)
		res, inline := aotCallObject(ts, frame, code, pc, callable, args, kwnames)
		if res.IsNULL() {
			return NULL
		}
		regs[out] = res
		if periodic && !inline && ts.evalBreaker() && check_periodics_at_end(ts, pc) != 0 {
			return NULL
		}
		return res
	}
}

// aotCallObject calls callable with args, the last of which have the names
// kwnames, for the call instruction at pc: a class may have its cache there,
// and args are the registers of the call, the one before which is free for
// the self of a class. inline says that the call has no _CHECK_PERIODIC of
// its own: C runs the function in its loop.
func aotCallObject(ts *ThreadState, frame *AOTFrame, code *PyCodeObject, pc int, callable Value, args []Value, kwnames *TupleObject) (res Value, inline bool) {
	switch tp := Py_TYPE(callable); {
	case tp == &PyFunction_Type:
		fn := asFunction(callable)
		if fn.funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 {
			return aotCallFunction(ts, frame, pc, fn, args, kwnames), true
		}
		inline = isFunc(fn.vectorcall, _PyFunction_Vectorcall)
	case PyType_Check(callable) && isFunc(tp.TpCall, type_tp_call):
		if res, ok := aotCallClass(ts, frame, code, pc, asType(callable), args, kwnames); ok {
			return res, true
		}
		ts.cRecursionRemaining--
		switch {
		case kwnames == nil && len(args) == 1 && Is(callable, typeValue(&PyLong_Type)):
			// int of one positional argument is PyNumber_Long of it.
			res = PyNumber_Long(ts, args[0])
		case asType(callable).TpVectorcall != nil && isFunc(asType(callable).TpVectorcall, BaseException_vectorcall):
			res = _Py_CheckFunctionResult(ts, callable, BaseException_vectorcall(ts, callable, args, kwnames), "")
		default:
			res = PyObject_Vectorcall(ts, callable, args, kwnames)
		}
		ts.cRecursionRemaining++
		return res, false
	}
	ts.cRecursionRemaining--
	if Py_IS_TYPE(callable, &PyMethodDescr_Type) {
		var ok bool
		if res, ok = callMethodDescrFast(ts, callable, args, kwnames); !ok {
			res = cast[PyMethodDescrObject](callable.O).vectorcall(ts, callable, args, kwnames)
		}
		res = _Py_CheckFunctionResult(ts, callable, res, "")
	} else {
		res = PyObject_Vectorcall(ts, callable, args, kwnames)
	}
	ts.cRecursionRemaining++
	return res, inline
}

// aotCallFunction calls fn, which makes no generator: its compiled code, or
// the interpreter, in the frame that it would push in its loop.
func aotCallFunction(ts *ThreadState, frame *AOTFrame, pc int, fn *PyFunctionObject, args []Value, kwnames *TupleObject) Value {
	code := fn.funcCode
	positional := len(args)
	if kwnames != nil {
		positional -= len(kwnames.ObItem)
	}
	if aotHasEntry(code) {
		var res Value
		var entered bool
		ts.cRecursionRemaining-- // the entries count from the interpreter's
		if kwnames != nil || positional != code.coArgcount || !code.coSimpleCall {
			res, entered = aotEnterBound(ts, frame, pc, fn, args, kwnames)
		} else {
			res, entered = aotEnterGeneric(ts, frame, pc, fn, args)
		}
		ts.cRecursionRemaining++
		if entered {
			return res
		}
	}
	return aotInterpret(ts, frame, fn, args, positional, kwnames)
}

// aotInterpret runs a call of fn, which makes no generator, in the
// interpreter. positional of args are positional.
func aotInterpret(ts *ThreadState, frame *AOTFrame, fn *PyFunctionObject, args []Value, positional int, kwnames *TupleObject) Value {
	if kwnames == nil {
		if newFrame, ok := _PyEvalFramePushAndInitSimple(ts, fn, args, positional, frame); ok {
			return _PyEval_EvalFrameDefault(ts, newFrame, false)
		}
	}
	var locals Value
	if fn.funcCode.coFlags&CO_OPTIMIZED == 0 {
		locals = fn.funcGlobals.value()
	}
	ts.cRecursionRemaining--
	newFrame := _PyEvalFramePushAndInit(ts, fn, locals, args, positional, kwnames, frame)
	ts.cRecursionRemaining++
	if newFrame == nil {
		return NULL
	}
	return _PyEval_EvalFrameDefault(ts, newFrame, false)
}

// aotCallClass is CALL_ALLOC_AND_ENTER_INIT: the call of a class whose objects
// are ordinary ones and whose __init__ is a Python function. ok is false for
// another class.
func aotCallClass(ts *ThreadState, frame *AOTFrame, code *PyCodeObject, pc int, t *TypeObject, args []Value, kwnames *TupleObject) (res Value, ok bool) {
	base := int(code.code[pc].B)
	regs := frame.localsplus
	if !isFunc(t.TpNew, object_new) || !isFunc(t.TpInit, slot_tp_init) || t.TpFlags&Py_TPFLAGS_IS_ABSTRACT != 0 || !regs[base+1].IsNULL() {
		return NULL, false
	}
	c := &code.coCaches[pc]
	hit := c.kind == cacheCallInit && c.owner.is(unsafe.Pointer(t)) && t.TpVersionTag != 0 &&
		uint64(t.TpVersionTag) == c.version && Py_IS_TYPE(c.value.get(), &PyFunction_Type)
	var init Value
	if hit {
		init = c.value.get()
	} else {
		init = _PyType_Lookup(ts, t, _Py_ID.__init__)
	}
	if init.IsNULL() || !Py_IS_TYPE(init, &PyFunction_Type) {
		return NULL, false
	}
	fn := asFunction(init)
	if fn.funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 {
		return NULL, false
	}
	if !hit && (c.kind == cacheEmpty || attrCacheMayFill(c)) && t.TpVersionTag != 0 {
		c.publishBorrowed(unsafe.Pointer(t), nil, init)
		c.shapeOrBuiltins = nil
		c.version = uint64(t.TpVersionTag)
		c.auxVersion = 0
		c.index = 0
		c.kind = cacheCallInit
		noteAttrCacheFill(c)
	}
	obj := PyType_GenericAlloc(ts, t, 0)
	if obj.IsNULL() {
		return NULL, true
	}
	// The NULL self of the call becomes the self of __init__.
	regs[base+1] = obj
	args = regs[base+1 : base+2+len(args)]
	return aotInitResult(ts, obj, aotCallFunction(ts, frame, pc, fn, args, kwnames)), true
}

// AOTCallEx is the CALL_FUNCTION_EX at pc.
func AOTCallEx(ts *ThreadState, frame *AOTFrame, pc int) Value {
	framestressBeforeCall(ts)
	in := &asCode(frame.fExecutable).code[pc]
	regs := frame.localsplus
	out, base := in.A, int(in.B)
	callable, callargs, kwargs := regs[base], regs[base+2], regs[base+3]
	ts.cRecursionRemaining--
	// _MAKE_CALLARGS_A_TUPLE
	if !PyTuple_CheckExact(callargs) {
		if _Py_Check_ArgsIterable(ts, callable, callargs) < 0 {
			callargs = NULL
		} else {
			callargs = PySequence_Tuple(ts, callargs)
		}
	}
	ts.cRecursionRemaining++
	if callargs.IsNULL() {
		return NULL
	}
	var kwdict *DictObject
	if !kwargs.IsNULL() {
		kwdict = asDict(kwargs)
	}
	if Py_IS_TYPE(callable, &PyFunction_Type) && asFunction(callable).funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 {
		args := asTuple(callargs).ObItem
		var kwnames *TupleObject
		if kwdict != nil && kwdict.maUsed != 0 {
			args, kwnames = _PyStack_UnpackDict(ts, args, kwdict)
			if args == nil {
				return NULL
			}
		}
		return aotCallResult(frame, out, aotCallFunction(ts, frame, pc, asFunction(callable), args, kwnames))
	}
	ts.cRecursionRemaining--
	res := PyObject_Call(ts, callable, asTuple(callargs), kwdict)
	ts.cRecursionRemaining++
	if res.IsNULL() {
		return NULL
	}
	regs[out] = res
	// _CHECK_PERIODIC
	if ts.evalBreaker() && _Py_HandlePending(ts) != 0 {
		return NULL
	}
	return res
}
