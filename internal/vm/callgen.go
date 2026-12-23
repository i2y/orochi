package vm

import "github.com/i2y/orochi/internal/bytecode"

// The calls of generator, coroutine and async generator functions
// (OpCallNative, cacheCallPyGen). CPython runs them as any call of a Python
// function (CALL_PY_EXACT_ARGS, CALL_PY_GENERAL) whose first instruction,
// RETURN_GENERATOR, makes the generator; here the call makes it
// (makeGenerator), which runs no Python code, so it is one that evalFast can
// make as it calls a C function. The guard is that the callable is such a
// function: which one it is does not matter.

// generatorCallee reports whether a call of callable is callGenerator's. A
// generator expression is not: its call makes an iterator of the outermost
// iterable first, which can run Python code (genexpr_get_iter). Nor is a
// function of the code of a module with an await in it (without CO_OPTIMIZED),
// whose locals are its globals.
func generatorCallee(callable Value) bool {
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return false
	}
	fn := asFunction(callable)
	flags := fn.funcCode.coFlags
	return flags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 && flags&CO_OPTIMIZED != 0 && fn.funcCode.coFirsttraceable <= 1 &&
		isFunc(fn.vectorcall, _PyFunction_Vectorcall)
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
	a := in.A
	frame.instrPtr = pc
	framestressBeforeCall(ts)
	res := makeGenerator(ts, fn, NULL, regs[args0:args0+total:args0+total], int(total), nil)
	if res.IsNULL() {
		return nativeCallFail
	}
	regStore(regs, a, res)
	if fn.funcCode.coFlags&CO_COROUTINE == 0 {
		return nativeCallHit
	}
	if instrs := asCode(frame.fExecutable).code; pc+1 < len(instrs) {
		if next := &instrs[pc+1]; next.Op == bytecode.OpGetAwaitable && next.B == a {
			_PyGen_CAST(res).giIframe.owner = FRAME_OWNED_BY_AWAIT
			if next.A != a {
				regStore(regs, next.A, res)
			}
			return nativeCallAwaited
		}
	}
	return nativeCallHit
}
