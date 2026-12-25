// orochi: the entry of the evaluation loop from Go code: a key of sorted(),
// the function of map(), a generator that sum() reads, __hash__ of a key of a
// dict. CPython's loop runs every instruction, so its entry is
// _PyEval_EvalFrameDefault itself. Here that is the driver around evalFast,
// with a large Go frame, and most functions that Go code calls are short and
// need nothing of it but the end: so small functions enter evalFast, and end
// the frame.

package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// _PyEval_EvalFrame runs frame, which the caller pushed, until it returns,
// yields or raises. It does what _PyEval_EvalFrameDefault does at the start of a
// frame when nothing is pending.
func _PyEval_EvalFrame(ts *ThreadState, frame *_PyInterpreterFrame, throwflag bool) Value {
	if throwflag || pairStatsEnabled || ts.pyRecursionRemaining <= 0 {
		return _PyEval_EvalFrameDefault(ts, frame, throwflag, 0)
	}
	ts.cRecursionRemaining-- // _Py_EnterRecursiveCallTstate
	if ts.cRecursionRemaining&31 == 0 && _Py_CheckRecursiveCall(ts, "") != 0 {
		_PyEval_FrameClearAndPop(ts, frame)
		return NULL
	}
	if ts.entryBreaker() && !entryStep(ts, frame) {
		ts.cRecursionRemaining++
		return _PyEval_EvalFrameDefault(ts, frame, throwflag, 0)
	}
	ts.pyRecursionRemaining--
	frame.special |= frameEntry
	frame.previous = ts.currentFrame
	ts.currentFrame = frame
	pc := frame.instrPtr
	pc = skipInitialNop(instrAt(cast[PyCodeObject](frame.fExecutable).code, pc), pc)
	// Only ts is live across the call.
	frame, pc, _ = evalFast(ts, frame, pc, frame.localsplus)
	return endEntry(ts, frame, pc)
}

// endEntry ends an evaluation that began with evalFast, which has returned
// frame and pc. It does what _PyEval_EvalFrameDefault does at a RETURN_VALUE and
// a YIELD_VALUE that leave the evaluation, and runs the instructions of
// entryInstr. For anything else it gives the driver what evalFast returned, so
// nothing runs twice.
func endEntry(ts *ThreadState, frame *_PyInterpreterFrame, pc int) Value {
	for pc > 0 {
		// An instruction with events is opMonitoring here.
		code := cast[PyCodeObject](frame.fExecutable)
		in := instrAt(code.code, pc-1)
		if framestressCheckReads(ts, code, code.code, frame.localsplus, pc-1) {
			break
		}
		// A frame with frameEntry that comes back is the one of this
		// evaluation: those of the evaluations in it are gone.
		if in.Op == bytecode.OpReturn && frame.special&frameEntry != 0 {
			retval := regLoad(frame.localsplus, in.A)
			if frame.special == frameEntry {
				popEntry(ts, frame)
				return retval
			}
			if frame.gen != nil {
				frame.instrPtr = pc - 1
				ts.currentFrame = frame.previous
				clear_gen_frame(ts, frame)
				ts.pyRecursionRemaining++
				ts.cRecursionRemaining++
				return retval
			}
			break
		}
		if in.Op == bytecode.OpYield && frame.special&frameEntry != 0 {
			return yieldFromEntry(ts, frame, pc-1, in)
		}
		done, ok := entryInstr(ts, frame, pc-1, in)
		if !done {
			break
		}
		if !ok {
			pc = evalFastFailed
			break
		}
		frame, pc, _ = evalFast(ts, frame, pc, frame.localsplus)
	}
	return _PyEval_EvalFrameDefault(ts, frame, false, pc)
}

// entryInstr runs the instruction in at pc of frame when it is one of those that
// most often stand in a short function or a generator expression and are not
// evalFast's: a call of Go code for the result, as in _PyEval_EvalFrameDefault.
// done is false when it is another one, and nothing has happened; ok is false
// when it raised.
func entryInstr(ts *ThreadState, frame *_PyInterpreterFrame, pc int, in *bytecode.Instr) (done, ok bool) {
	regs := frame.localsplus
	switch in.Op {
	case bytecode.OpIn, bytecode.OpNotIn: // CONTAINS_OP
		frame.instrPtr = pc
		// in is another instruction when __contains__ has set a trace function.
		negated, a := in.Op == bytecode.OpNotIn, in.A
		res, handled := quietContains(ts, regs[in.B], regs[in.C])
		if !handled {
			res = PySequence_Contains(ts, regs[in.C], regs[in.B])
		}
		if res < 0 {
			return true, false
		}
		regs[a] = PyBool_FromLong((res != 0) != negated)
		return true, true

	case bytecode.OpGetItem: // BINARY_OP NB_SUBSCR
		container, key := regs[in.B], regs[in.C]
		if Py_TYPE(container).TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
			return false, false // a __getitem__ can have a frame here
		}
		frame.instrPtr = pc
		res, handled := quietGetItem(ts, container, key)
		if !handled {
			res = PyObject_GetItem(ts, container, key)
		}
		if res.IsNULL() {
			return true, false
		}
		regs[in.A] = res
		return true, true

	case bytecode.OpEq, bytecode.OpEqIntJump, bytecode.OpNe, bytecode.OpNeIntJump: // COMPARE_OP
		lhs, rhs := regs[in.B], regs[in.C]
		op := Py_EQ
		if in.Op == bytecode.OpNe || in.Op == bytecode.OpNeIntJump {
			op = Py_NE
		}
		frame.instrPtr = pc
		var res Value
		if lhs.O.ObType == &PyUnicode_Type && rhs.O.ObType == &PyUnicode_Type {
			// COMPARE_OP_STR
			res = PyBool_FromLong(unicode_eq(asStr(lhs), asStr(rhs)) == (op == Py_EQ))
		} else if res = richCompareSlow(ts, lhs, rhs, op); res.IsNULL() {
			return true, false
		}
		regs[in.A] = res
		return true, true

	case bytecode.OpBuildTuple: // BUILD_TUPLE
		frame.instrPtr = pc
		regs[in.A] = tupleFromRegs(regs[in.B : in.B+in.C]).value()
		return true, true

	case bytecode.OpBuildList: // BUILD_LIST
		frame.instrPtr = pc
		regs[in.A] = listFromRegs(regs[in.B : in.B+in.C]).value()
		return true, true
	}
	return false, false
}

// entryStep reports whether the RESUME of frame, which _PyEval_EvalFrame enters
// while the breaker word is set, has nothing to do (resumeWork) but to count a step
// of the budget of the Run, and counts it: at the start of a function and after a
// yield, not after a yield from.
func entryStep(ts *ThreadState, frame *_PyInterpreterFrame) bool {
	if ts.evalBreakerBits.Load() != _PY_STEPS_BIT {
		return false
	}
	_, periodic := resumeChecksPeriodic(cast[PyCodeObject](frame.fExecutable), frame.instrPtr)
	return !periodic || ts.countEntry()
}

// popEntry ends frame, with which the evaluation was entered and which has no
// other bit in special: the last frame in the chunks of the thread and not the
// first one there, with no rare field (see OpReturn in evalFast).
func popEntry(ts *ThreadState, frame *_PyInterpreterFrame) {
	ts.currentFrame = frame.previous
	ts.datastack.top -= len(frame.localsplus)
	ts.framestack.top--
	frame.special = 0
	ts.pyRecursionRemaining++
	ts.cRecursionRemaining++
}

// yieldFromEntry is the YIELD_VALUE in at pc of frame, with which the
// evaluation was entered: see OpYield in _PyEval_EvalFrameDefault.
func yieldFromEntry(ts *ThreadState, frame *_PyInterpreterFrame, pc int, in *bytecode.Instr) Value {
	yl := cast[PyCodeObject](frame.fExecutable).coYieldLiveness.Load()
	if yl == nil {
		return _PyEval_EvalFrameDefault(ts, frame, false, pc+1)
	}
	gen := frame.gen
	regs := frame.localsplus
	retval := regLoad(regs, in.B)
	gen.giFrameState = FRAME_SUSPENDED + int8(in.Flags&1)
	frame.instrPtr = pc
	dead := framestressDeadValue()
	for _, r := range yl.dead[pc] {
		registerOf(regs, r).O = dead.O
	}
	// Next to each other, for one test of the write barrier.
	excState := &asGenFrame(frame).excState
	exc, previous := excState.previous, frame.previous
	excState.previous = nil
	frame.previous = nil
	frame.gen = nil // PyGenObject.stopped
	ts.excInfo = exc
	ts.currentFrame = previous
	if frame.special&(frameShown|frameSelf) != 0 {
		gen.stoppedSlow()
	}
	frame.special &^= frameEntry
	ts.pyRecursionRemaining++
	ts.cRecursionRemaining++
	return retval
}

// callExact is the call of f with args from Go code: _PyEval_Vector for a
// function that has a parameter of its own for each argument and nothing else to
// bind (coExactArgs), with the frame that OpCallPySimple of evalFast pushes. ok
// is false, and nothing has happened, when the call needs more than that, as one
// of a function whose compiled code is in use does (setExactArgs).
func callExact(ts *ThreadState, f *PyFunctionObject, args []Value) (res Value, ok bool) {
	code := f.funcCode
	chunk, fchunk := ts.datastack, ts.framestack
	if int(code.coExactArgs) != len(args) || pairStatsEnabled || code.coInline == nil ||
		ts.pyRecursionRemaining <= 0 ||
		chunk == nil || chunk.top+code.coFramesize >= len(chunk.data) || fchunk == nil || uint(fchunk.top) >= frameChunkLen {
		return NULL, false
	}
	ts.cRecursionRemaining-- // _Py_EnterRecursiveCallTstate
	if ts.cRecursionRemaining&31 == 0 && _Py_CheckRecursiveCall(ts, "") != 0 {
		return NULL, true
	}
	if ts.entryBreaker() && !ts.mayEnter(code) {
		ts.cRecursionRemaining++
		return NULL, false
	}
	ts.pyRecursionRemaining--
	frame := &fchunk.frames[fchunk.top]
	fchunk.top++
	framestressCheckFree(frame)
	size, top := code.coFramesize, chunk.top
	regs := unsafe.Slice((*Value)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(chunk.data)), uintptr(top)*unsafe.Sizeof(Value{}))), size)
	top += size
	chunk.top = top
	if top > chunk.dirty {
		chunk.dirty = top
	}
	globals, builtins, previous := f.funcGlobals, f.funcBuiltins, ts.currentFrame
	frame.instrPtr = 0
	frame.special |= frameEntry
	frame.monNext, frame.monPending = 0, 0
	// N is 0 in the Value of every object.
	frame.fExecutable = &code.Object
	frame.previous = previous
	frame.fFuncobj = &f.Object
	frame.fGlobals = globals
	frame.fBuiltins = builtins
	frame.localsplus = regs
	ts.currentFrame = frame
	switch len(args) {
	case 0:
	case 1:
		*registerOf(regs, 0) = args[0]
	case 2:
		a, b := args[0], args[1]
		*registerOf(regs, 0), *registerOf(regs, 1) = a, b
	default:
		copy(regs, args)
	}
	for i := len(args); i < code.coNlocalsplus; i++ {
		registerOf(regs, int32(i)).O = nil
	}
	framestressPoisonFrame(frame)

	frame, pc, regs := evalFast(ts, frame, int(code.coEntry), regs)
	if pc > 0 && frame.special == frameEntry && !framestressBuild {
		if in := instrAt(cast[PyCodeObject](frame.fExecutable).code, pc-1); in.Op == bytecode.OpReturn {
			retval := regLoad(regs, in.A)
			popEntry(ts, frame)
			return retval, true
		}
	}
	return endEntry(ts, frame, pc), true
}

// gen_iternext is the generator's __next__(): gen_send_ex without a value, with
// the checks that a generator which waits or has not begun needs when nothing
// is pending.
func gen_iternext(ts *ThreadState, self Value) Value {
	gen := _PyGen_CAST(self)
	state := gen.giFrameState
	if state > FRAME_SUSPENDED_YIELD_FROM || pairStatsEnabled || ts.pyRecursionRemaining <= 0 || ts.entryBreaker() {
		return gen_iternext_general(ts, gen)
	}
	f := gen.giFrame
	frame := &f._PyInterpreterFrame
	regs := frame.localsplus
	pc := frame.instrPtr
	instrs := cast[PyCodeObject](frame.fExecutable).code
	if state != FRAME_CREATED {
		// The value of the yield.
		regStore(regs, instrAt(instrs, pc).A, Py_None)
		pc++
	} else {
		// Without a RETURN_GENERATOR in the code pc is -1 here.
		pc++
		pc = skipInitialNop(instrAt(instrs, pc), pc)
	}
	frame.instrPtr = pc
	gen.giFrameState = FRAME_EXECUTING
	// PyGenObject.running, and the start of _PyEval_EvalFrame.
	exc, previous := ts.excInfo, ts.currentFrame
	f.gen = gen
	f.excState.previous = exc
	frame.previous = previous
	ts.excInfo = &f.excState
	ts.currentFrame = frame
	frame.special |= frameEntry
	ts.pyRecursionRemaining--
	ts.cRecursionRemaining--
	if ts.cRecursionRemaining&31 == 0 && _Py_CheckRecursiveCall(ts, "") != 0 {
		ts.pyRecursionRemaining++
		ts.currentFrame = frame.previous
		_PyEval_FrameClearAndPop(ts, frame)
		return NULL
	}

	frame, pc, _ = evalFast(ts, frame, pc, regs)
	if pc > 0 && frame.special&frameEntry != 0 && !framestressBuild {
		if in := instrAt(cast[PyCodeObject](frame.fExecutable).code, pc-1); in.Op == bytecode.OpYield {
			return yieldFromEntry(ts, frame, pc-1, in)
		}
	}
	res := endEntry(ts, frame, pc)
	if !res.IsNULL() && !FRAME_STATE_SUSPENDED(gen.giFrameState) {
		// The generator returned.
		if !Is(res, Py_None) {
			_PyGen_SetStopIterationValue(ts, res)
		}
		return NULL
	}
	return res
}
