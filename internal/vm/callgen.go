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
	flags := fn.funcCode.coFlags
	return flags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 && flags&CO_OPTIMIZED != 0 && isFunc(fn.vectorcall, _PyFunction_Vectorcall)
}

// callGenerator makes the call of the OpCallNative in at pc, whose
// callable passes generatorCallee and gets args.
//
// When the next instruction awaits the coroutine (GET_AWAITABLE), it has
// nothing left to do for one that is new, and callGenerator does it too:
// nativeCallAwaited says so. Nothing but that instruction refers to the
// coroutine then, as coroMarkAwaited notes.
//
// Like C's call of a Python function, it does not end in a _CHECK_PERIODIC.
func callGenerator(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, pc int, regs []Value, args0, total int32) int {
	fn := asFunction(regLoad(regs, in.B))
	code := fn.funcCode
	flags := code.coFlags
	a := in.A
	// The register that gets the coroutine when the next instruction awaits it.
	awaits := int32(-1)
	if instrs := asCode(frame.fExecutable).code; flags&CO_COROUTINE != 0 && pc+1 < len(instrs) {
		if next := &instrs[pc+1]; next.Op == bytecode.OpGetAwaitable && next.B == a {
			awaits = next.A
		}
	}
	frame.instrPtr = pc
	framestressBeforeCall(ts)

	missing := code.coArgcount - int(total) // which their defaults have to give
	if missing != 0 && (missing < 0 || fn.funcDefaults == nil || missing > len(fn.funcDefaults.ObItem)) || code.coKwonlyargcount != 0 || flags&(CO_VARARGS|CO_VARKEYWORDS) != 0 ||
		code.coFirsttraceable > 1 || ts.coroutineOriginTrackingDepth != 0 || framestressBuild {
		// A generator expression is here too: it makes the iterator of its
		// outermost iterable first, which can run Python code
		// (genexpr_get_iter), so all that is needed of in is read by now.
		res := makeGenerator(ts, fn, NULL, regs[args0:args0+total:args0+total], int(total), nil)
		if res.IsNULL() {
			return nativeCallFail
		}
		regStore(regs, a, res)
		if awaits < 0 {
			return nativeCallHit
		}
		_PyGen_CAST(res).giIframe.owner = FRAME_OWNED_BY_AWAIT
		regStore(regs, awaits, res)
		return nativeCallAwaited
	}

	// makeGenerator, with no more to bind than the positional arguments.
	codeReady(ts, code)
	t := &PyGen_Type
	var gen *PyGenObject
	if kind := flags & (CO_GENERATOR | CO_COROUTINE | CO_ASYNC_GENERATOR); kind == CO_ASYNC_GENERATOR {
		t = &PyAsyncGen_Type
	} else if kind != CO_GENERATOR {
		t = &PyCoro_Type
		gen = genTake(ts, code.coFramesize)
	}
	if gen == nil {
		gen = genAlloc(code.coFramesize)
	}
	// All of gen is zero but for its registers, of which there are enough. The
	// pointers are stored one after the other, for one test of the write
	// barrier.
	genFrame := &gen.giIframe
	locals := genFrame.localsplus
	gen.giName.N, gen.giQualname.N = fn.funcName.N, fn.funcQualname.N
	gen.ObType = t
	gen.giName.O = fn.funcName.O
	gen.giQualname.O = fn.funcQualname.O
	genFrame.fExecutable.O = code.value().O
	genFrame.fFuncobj.O = valueOf(fn).O
	genFrame.fGlobals = fn.funcGlobals
	genFrame.fBuiltins = fn.funcBuiltins
	genFrame.gen = gen
	genFrame.instrPtr = int(code.coFirsttraceable) - 1
	genFrame.special = frameRare
	genFrame.owner = FRAME_OWNED_BY_GENERATOR
	gen.giFrameState = FRAME_CREATED
	for i := int32(0); i < total; i++ {
		regStore(locals, i, regLoad(regs, args0+i))
	}
	if missing != 0 {
		defaults := fn.funcDefaults.ObItem
		copy(locals[total:code.coArgcount], defaults[len(defaults)-missing:])
	}
	if code.coNcellvars|code.coNfreevars != 0 {
		_PyFrame_MakeCellsAndFreeVars(genFrame, code, fn)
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
	genFrame.owner = FRAME_OWNED_BY_AWAIT
	regStore(regs, awaits, valueOf(gen))
	return nativeCallAwaited
}
