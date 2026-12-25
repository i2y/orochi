package vm

import "github.com/i2y/orochi/internal/bytecode"

// The calls of generator, coroutine and async generator functions
// (OpCallNative, cacheCallPyGen). CPython runs them as any call of a Python
// function (CALL_PY_EXACT_ARGS, CALL_PY_GENERAL) whose first instruction,
// RETURN_GENERATOR, makes the generator; here the call makes it
// (makeGenerator), so it is one that evalFast can make as it calls a C
// function. The guard is that the callable is such a function: which one it is
// does not matter.

// generatorCallee reports whether a call of callable is callGenerator's. One of
// a function of the code of a module with an await in it (without
// CO_OPTIMIZED), whose locals are its globals, is not.
func generatorCallee(callable Value) bool {
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return false
	}
	fn := asFunction(callable)
	flags := int(fn.funcCode.coFlags)
	return flags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 && flags&CO_OPTIMIZED != 0 && fn.plainVectorcall()
}

// callGenerator makes the call of the OpCallNative in at pc, whose
// callable passes generatorCallee and gets args.
//
// When the next instruction awaits the coroutine (GET_AWAITABLE), or makes an
// iterator of the generator (GET_ITER, GET_YIELD_FROM_ITER), it has nothing
// left to do for one that is new, and callGenerator does it too:
// nativeCallAwaited says so.
//
// Like C's call of a Python function, it does not end in a _CHECK_PERIODIC.
func callGenerator(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, pc int, regs []Value, args0, total int32) int {
	fn := asFunction(regLoad(regs, in.B))
	code := fn.funcCode
	flags := int(code.coFlags)
	a := in.A
	kind := flags & (CO_GENERATOR | CO_COROUTINE | CO_ASYNC_GENERATOR)
	// The register that gets the generator from the next instruction.
	awaits := int32(-1)
	if instrs := cast[PyCodeObject](frame.fExecutable).code; pc+1 < len(instrs) {
		if next := &instrs[pc+1]; next.B == a {
			switch next.Op {
			case bytecode.OpGetAwaitable:
				if flags&CO_COROUTINE != 0 {
					awaits = next.A
				}
			case bytecode.OpGetIter, bytecode.OpGetYieldFromIter:
				if kind == CO_GENERATOR {
					awaits = next.A
				}
			}
		}
	}
	frame.instrPtr = pc
	framestressBeforeCall(ts)

	missing := code.coArgcount - int(total) // which their defaults have to give
	if missing != 0 && (missing < 0 || fn.funcDefaults == nil || missing > len(fn.funcDefaults.ObItem)) || code.coKwonlyargcount != 0 || flags&(CO_VARARGS|CO_VARKEYWORDS) != 0 ||
		ts.coroutineOriginTrackingDepth != 0 || framestressBuild {
		res := makeGenerator(ts, fn, NULL, regs[args0:args0+total:args0+total], int(total), nil)
		if res.IsNULL() {
			return nativeCallFail
		}
		regStore(regs, a, res)
		if awaits < 0 {
			return nativeCallHit
		}
		regStore(regs, awaits, res)
		return nativeCallAwaited
	}

	// makeGenerator, with no more to bind than the positional arguments. A
	// generator expression makes the iterator of its outermost iterable first,
	// which can run Python code, so all that is needed of in is read by now.
	codeReady(ts, code)
	t, special := &PyGen_Type, uint8(frameRare)
	if kind == CO_ASYNC_GENERATOR {
		t, special = &PyAsyncGen_Type, frameRare|frameAsyncGen
	} else if kind != CO_GENERATOR {
		t = &PyCoro_Type
	}
	genFrame := newGenFrame(ts, code.coFramesize)
	// All of the frame is zero but for the slice of its registers. The pointers
	// are stored one after the other, for one test of the write barrier.
	locals := genFrame.localsplus
	genFrame.fExecutable = code.value().O
	genFrame.fFuncobj = valueOf(fn).O
	genFrame.fGlobals = fn.funcGlobals
	genFrame.fBuiltins = fn.funcBuiltins
	for i := int32(0); i < total; i++ {
		regStore(locals, i, regLoad(regs, args0+i))
	}
	if missing != 0 {
		defaults := fn.funcDefaults.ObItem
		copy(locals[total:code.coArgcount], defaults[len(defaults)-missing:])
	}
	if code.coNcellvars|code.coNfreevars != 0 {
		_PyFrame_MakeCellsAndFreeVars(&genFrame._PyInterpreterFrame, code, fn)
	}
	if code.coFirsttraceable > 1 && !genexpr_get_iter(ts, &genFrame._PyInterpreterFrame, code) {
		return nativeCallFail
	}
	genFrame.instrPtr = int(code.coFirsttraceable) - 1
	genFrame.special = special
	genFrame.owner = FRAME_OWNED_BY_GENERATOR
	gen := &PyGenObject{
		Object:       Object{ObType: t},
		giFrame:      genFrame,
		giCode:       code,
		giName:       fn.funcName,
		giQualname:   fn.funcQualname,
		giFrameState: FRAME_CREATED,
	}
	// Tracked for finalization, as makeGenerator has it.
	if finalizable := codeGenFinalizable(code); flags&CO_COROUTINE != 0 {
		if finalizable || awaits < 0 {
			coroutineCreated(ts, gen, fn, finalizable)
		}
	} else if finalizable && flags&CO_ASYNC_GENERATOR == 0 {
		ts.interp.fin.trackYoung(ts, gen)
	}
	regStore(regs, a, valueOf(gen))
	if awaits < 0 {
		return nativeCallHit
	}
	regStore(regs, awaits, valueOf(gen))
	return nativeCallAwaited
}

// iterGenerator is PyObject_GetIter of self[0] for a GET_ITER or a
// GET_YIELD_FROM_ITER when the class has an __iter__ in Python that is a
// generator function: slot_tp_iter without the calls in between. It returns
// NULL, with no exception and nothing done, for all other objects.
func iterGenerator(ts *ThreadState, self []Value) Value {
	tp := Py_TYPE(self[0])
	if !isFunc(tp.TpIter, slot_tp_iter) {
		return NULL
	}
	fn := _PyType_Lookup(ts, tp, _Py_ID.__iter__)
	if fn.IsNULL() || !generatorCallee(fn) {
		return NULL
	}
	code := asFunction(fn).funcCode
	if code.coArgcount != 1 || code.coKwonlyargcount != 0 || code.coFirsttraceable > 1 ||
		code.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR|CO_VARARGS|CO_VARKEYWORDS) != CO_GENERATOR {
		return NULL
	}
	return makeGenerator(ts, asFunction(fn), NULL, self, 1, nil)
}
