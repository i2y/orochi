// orochi: the entry of the evaluation loop from Go code: a key of sorted(),
// the function of map(), a generator that sum() reads, __hash__ of a key of a
// dict. CPython's loop runs every instruction, so its entry is
// _PyEval_EvalFrameDefault itself. Here that is the driver around evalFast,
// with a large Go frame, and most functions that Go code calls are short and
// need nothing of it but the end: so a small function enters evalFast, and
// ends the frame.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// _PyEval_EvalFrame runs frame, which the caller pushed, until it returns,
// yields or raises. It does what _PyEval_EvalFrameDefault does at the start of a
// frame when nothing is pending, and at a RETURN_VALUE and a YIELD_VALUE that
// leave the evaluation. At anything else that is not evalFast's it gives the
// driver what evalFast returned, so nothing runs twice.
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
	pc = skipInitialNop(instrAt(asCode(frame.fExecutable).code, pc), pc)

	// Only ts is live across the call. A frame with frameEntry that comes back
	// is the one of this evaluation: those of the evaluations in it are gone.
	frame, pc, regs := evalFast(ts, frame, pc, frame.localsplus)
	if pc > 0 && frame.special&frameEntry != 0 {
		// An instruction with events is opMonitoring here.
		code := asCode(frame.fExecutable)
		in := instrAt(code.code, pc-1)
		if in.Op == bytecode.OpReturn && !framestressCheckReads(ts, code, code.code, regs, pc-1) {
			retval := regLoad(regs, in.A)
			if frame.special == frameEntry {
				// An ordinary frame (see OpReturn in evalFast).
				ts.currentFrame = frame.previous
				ts.datastack.top -= len(regs)
				ts.framestack.top--
				frame.special = 0
				ts.pyRecursionRemaining++
				ts.cRecursionRemaining++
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
		} else if in.Op == bytecode.OpYield {
			return yieldFromEntry(ts, frame, pc-1, in)
		}
	}
	return _PyEval_EvalFrameDefault(ts, frame, false, pc)
}

// entryStep reports whether the RESUME of frame, which _PyEval_EvalFrame enters
// while the breaker word is set, has nothing to do (resumeWork) but to count a step
// of the budget of the Run, and counts it: at the start of a function and after a
// yield, not after a yield from.
func entryStep(ts *ThreadState, frame *_PyInterpreterFrame) bool {
	if ts.evalBreakerBits.Load() != _PY_STEPS_BIT {
		return false
	}
	_, periodic := resumeChecksPeriodic(asCode(frame.fExecutable), frame.instrPtr)
	return !periodic || ts.countEntry()
}

// yieldFromEntry is the YIELD_VALUE in at pc of frame, with which the
// evaluation was entered: see OpYield in _PyEval_EvalFrameDefault.
func yieldFromEntry(ts *ThreadState, frame *_PyInterpreterFrame, pc int, in *bytecode.Instr) Value {
	code := asCode(frame.fExecutable)
	yl := code.coYieldLiveness.Load()
	if yl == nil || framestressBuild {
		return _PyEval_EvalFrameDefault(ts, frame, false, pc+1)
	}
	gen := frame.gen
	regs := frame.localsplus
	retval := regLoad(regs, in.B)
	gen.giFrameState = FRAME_SUSPENDED + int8(in.Flags&1)
	frame.instrPtr = pc
	for _, r := range yl.dead[pc] {
		registerOf(regs, r).O = nil
	}
	excState := &gen.giFrame.excState
	ts.excInfo = excState.previous
	excState.previous = nil
	ts.currentFrame = frame.previous
	frame.previous = nil
	gen.stopped()
	frame.special &^= frameEntry
	ts.pyRecursionRemaining++
	ts.cRecursionRemaining++
	return retval
}
