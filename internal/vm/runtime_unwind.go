// What a panic of the host's Go code leaves behind in a run that goes on: orochi's
// own. The host may recover such a panic behind its Run, as net/http does for each
// handler, and use the interpreter again.
//
// The panic unwinds the goroutine to the boundary of the Run (guardRun), through the
// interpreter loop and the Go code of the built-in functions. The Python functions that
// it leaves have not ended: their frames are on the thread state, and what they have
// changed for a while stays changed. So the boundary ends them (PyThreadState_HostPanicked),
// as a greenlet that nobody switches to any more is unwound: each frame ends where it is,
// with an exception that no handler of the program gets, and only those of importlib run,
// which take back an import. Then the thread state gets back what it had when the Run
// began (RunMark). What only the Go code between the frames knew is found again: the locks
// of the buffered files, of the imports and of the warnings, and the sessions of the thread
// in subinterpreters. What a function has done to an object of the program stays.
//
// A function of the host may recover the panic too, one of its own or of another function
// that Python code called. So each method of the host's Thread that can run Python code
// does the same, down to where the function began (PyThreadState_PanicPasses).
//
// The stack of the goroutine is as the panic left it all the while, so that Go's report
// shows where the panic came from, and so does debug.Stack in a deferred function of the
// host that recovers it.
//
// One kind of code the panic does not go through: SQLite's, which would stay in the middle
// of its work, with the mutexes and the file locks that it has. There the panic waits until
// SQLite has returned (panic_waits).

package vm

import (
	"runtime/debug"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// HostMark is what a thread state has when a function of the host begins, or a Run:
// what a panic that the host recovers there leaves goes back to it.
type HostMark struct {
	frame   *_PyInterpreterFrame
	excInfo *errStackItem
	// The handled exception, the context, the event loop and its task, or nil.
	exc, context, loop, task *Object
	// The depth of the Python calls and what is left for those of Go code.
	depth, cRemaining int32
	// call is ThreadState.hostCall in the function.
	call uint32
	// rest is nil for a thread state that has nothing of it, as nearly always.
	rest *markRest
}

type markRest struct {
	session                       *_PyXI_session
	tracing, reprs, pins, checked int
	imports, warnings             int // how often the thread has the locks
}

// RunMark is the HostMark of a Run, with what only a Run gives back.
type RunMark struct {
	HostMark
	// panicOnFault is the setting of debug.SetPanicOnFault that the host gave the
	// goroutine.
	panicOnFault   bool
	trace, profile Value
	sigint         Value // its handler
	// outer is what the thread state had in hostMarks.
	outer []HostMark
}

// PyThreadState_MarkHost marks what ts has in a function of the host, or of a Run, which
// calls the first method of its Thread that can run Python code. The result is for
// PyThreadState_UnmarkHost.
func PyThreadState_MarkHost(ts *ThreadState) int32 {
	n := len(ts.hostMarks)
	if n == cap(ts.hostMarks) {
		ts.hostMarks = append(ts.hostMarks, HostMark{})
	} else {
		ts.hostMarks = ts.hostMarks[:n+1]
	}
	host_mark(ts, &ts.hostMarks[n])
	return int32(n + 1)
}

// PyThreadState_UnmarkHost forgets the mark at the end of the function, also when it
// panics.
func PyThreadState_UnmarkHost(ts *ThreadState, mark int32) {
	if n := int(mark) - 1; n < len(ts.hostMarks) {
		clear(ts.hostMarks[n+1:])
		m := &ts.hostMarks[n]
		m.frame, m.excInfo, m.exc, m.context, m.loop, m.task, m.rest = nil, nil, nil, nil, nil, nil, nil
		ts.hostMarks = ts.hostMarks[:n]
	}
}

// host_mark writes what ts has into mark, which is empty.
func host_mark(ts *ThreadState, mark *HostMark) {
	interp := ts.interp
	call := ts.hostCall + 1
	ts.hostCall = call
	mark.call = call
	mark.depth, mark.cRemaining = int32(interp.recursionLimit-ts.pyRecursionRemaining), int32(ts.cRecursionRemaining)
	frame, excInfo, context, loop, task := ts.currentFrame, ts.excInfo, ts.contextState.context.O, ts.asyncioRunningLoop.O, ts.asyncioRunningTask.O
	exc := excInfo.excValue.O
	mark.frame, mark.excInfo, mark.exc, mark.context, mark.loop, mark.task = frame, excInfo, exc, context, loop, task
	if ts.thread.session != nil || ts.tracing|len(ts.reprStack)|len(ts.sandboxPins)|len(ts.checkedFrames) != 0 ||
		interp.importLock.thread.Load() == ts || interp.warnings.lock.thread.Load() == ts {
		mark.rest = host_mark_rest(ts)
	}
}

func host_mark_rest(ts *ThreadState) *markRest {
	return &markRest{
		session: ts.thread.session,
		tracing: ts.tracing, reprs: len(ts.reprStack), pins: len(ts.sandboxPins), checked: len(ts.checkedFrames),
		imports: lock_count(ts, &ts.interp.importLock), warnings: lock_count(ts, &ts.interp.warnings.lock),
	}
}

// PyObject_IsPlain reports whether the length, the truth and the number of v come without
// Python code: its type is one of the built-in ones that have most values.
func PyObject_IsPlain(v Value) bool {
	switch Py_TYPE(v) {
	case &PyLong_Type, &PyBool_Type, &PyFloat_Type, &PyUnicode_Type, &PyList_Type, &PyTuple_Type, &PyDict_Type:
		return true
	}
	return false
}

// had returns the rest of mark.
func (mark *HostMark) had() markRest {
	if mark.rest == nil {
		return markRest{}
	}
	return *mark.rest
}

// lock_count returns how often ts has m.
func lock_count(ts *ThreadState, m *_PyRecursiveMutex) int {
	if m.thread.Load() != ts {
		return 0
	}
	return int(m.level) + 1
}

// PyThreadState_PanicPasses is called by the deferred function of what the host calls,
// with r, a panic that it has recovered, and the mark of the
// function of the host, and raises r again: a function of the host may
// recover it next. A mistake of orochi's own code ends the run at once, as nobody would
// know of it afterwards. After a panic of the host's Go code the thread state gets back
// what it had when the function of the host began.
func PyThreadState_PanicPasses(ts *ThreadState, mark int32, r any) {
	rt := ts.interp.runtime
	if _, exit := r.(runExit); !exit && rt.end.ch != nil && !rt.end.ended.Load() && ts.thread.panicked == nil {
		if f, origin := run_fault_of(ts, r); f != nil {
			run_end_by(rt, f)
		} else if origin == panicOfHost {
			host_panicked(ts, &ts.hostMarks[mark-1])
		}
	}
	panic(r)
}

// PyThreadState_EnterRun begins the use of ts by a Run on the calling
// goroutine, the host's. The result is for PyThreadState_LeaveRun and
// PyThreadState_HostPanicked.
func PyThreadState_EnterRun(ts *ThreadState) *RunMark {
	ts.thread.host = true
	ts.thread.gone.Store(false)
	ts.thread.panicOnFault = debug.SetPanicOnFault(ts.interp.runtime.end.ch != nil)
	mark := &RunMark{
		sigint:       sigint_handler(ts),
		panicOnFault: ts.thread.panicOnFault,
		trace:        ts.traceObj, profile: ts.profileObj,
	}
	mark.outer, ts.hostMarks = ts.hostMarks, nil
	host_mark(ts, &mark.HostMark)
	return mark
}

// PyThreadState_LeaveRun ends the use of ts by a Run, and gives the
// goroutine its setting back.
func PyThreadState_LeaveRun(ts *ThreadState, mark *RunMark) {
	ts.hostMarks = mark.outer
	ts.thread.gone.Store(true)
	debug.SetPanicOnFault(mark.panicOnFault)
}

// PyThreadState_HostPanicked is called after a panic of the host's Go code that leaves the
// Run of ts, before the end of the Run uses ts: it ends what the panic has left and gives ts
// the GIL, which the panic can have come without. It returns false when it cannot, as the
// panic came in the middle of the start or the end of a subinterpreter: the interpreter
// has ended then, without a fault.
func PyThreadState_HostPanicked(ts *ThreadState, mark *RunMark) bool {
	if !host_panicked(ts, &mark.HostMark) {
		return false
	}
	ts.lazyImports = NULL
	ts.recursionHeadroom, ts.heldDepth, ts.rawFile = 0, 0, 0
	if c := cancel_waiting(ts); c != nil {
		cancel_takeBlocked(ts)
	}
	if !Is(ts.traceObj, mark.trace) {
		trace_set(ts, mark.trace)
	}
	if !Is(ts.profileObj, mark.profile) {
		profile_set(ts, mark.profile)
	}
	sigint_unwind(ts, mark.sigint)
	return true
}

// host_panicked ends what a panic has left since mark on the thread of ts.
func host_panicked(ts *ThreadState, mark *HostMark) bool {
	thread := ts.thread
	outer := mark.had().session
	for s := thread.session; s != outer; s = thread.session {
		if t := s.init_tstate; s.switched {
			if !thread_attach(t) {
				return thread_give_up(ts)
			}
			thread_unwind(t, &HostMark{excInfo: &t.excState, cRemaining: int32(t.cRecursionRemaining)})
			PyThreadState_EndGreenlets(t)
		}
		_exit_session(s)
	}
	if thread.attached != nil && thread.attached != ts || !thread_attach(ts) {
		return thread_give_up(ts)
	}
	thread_unwind(ts, mark)
	return true
}

// thread_attach attaches t, a thread state of the calling thread, unless it is attached. It
// returns false if another one is.
func thread_attach(t *ThreadState) bool {
	if t.thread.attached == nil {
		_PyThreadState_Attach(t)
	}
	return t.thread.attached == t
}

// thread_give_up ends the run of ts, whose thread cannot go on.
func thread_give_up(ts *ThreadState) bool {
	run_end(ts.interp.runtime)
	run_thread_gone(ts)
	return false
}

// thread_unwind ends the frames of ts down to that of mark, and gives ts back what mark has.
// ts has the GIL.
func thread_unwind(ts *ThreadState, mark *HostMark) {
	interp, had := ts.interp, mark.had()
	frames_unwind(ts, mark.frame)

	// What the Go code of the functions that have not ended would have put back.
	ts.forgetHeldTraceback()
	ts.currentException, ts.excFresh = NULL, false
	ts.excInfo = mark.excInfo
	ts.excInfo.excValue = Value{O: mark.exc}
	ts.pyRecursionRemaining, ts.cRecursionRemaining = interp.recursionLimit-int(mark.depth), int(mark.cRemaining)
	if n := had.reprs; len(ts.reprStack) > n {
		clear(ts.reprStack[n:])
		ts.reprStack = ts.reprStack[:n]
	}
	ts.aotThrow, ts.aotRefused = false, false
	if ts.aotRec != nil {
		ts.aotRec.operatorDone = NULL
	}
	contexts_unwind(ts, Value{O: mark.context})
	ts.tracing = had.tracing
	ts.checkedFrames = ts.checkedFrames[:min(had.checked, len(ts.checkedFrames))]
	ts.memoryWaits = 0
	if mark.loop == nil {
		PyThreadState_EndEventLoop(ts)
	} else {
		ts.asyncioRunningLoop, ts.asyncioRunningTask = Value{O: mark.loop}, Value{O: mark.task}
	}

	// The locks.
	for lock_count(ts, &interp.importLock) > had.imports {
		_PyRecursiveMutex_TryUnlock(ts, &interp.importLock)
	}
	for lock_count(ts, &interp.warnings.lock) > had.warnings {
		_PyRecursiveMutex_TryUnlock(ts, &interp.warnings.lock)
	}
	files_unwind(ts, mark)
}

// frames_unwind ends the frames of ts down to base.
func frames_unwind(ts *ThreadState, base *_PyInterpreterFrame) {
	unwinds := ts.unwinds
	ts.unwinds = true
	_Py_set_eval_breaker_bit(ts, _PY_UNWIND_BIT)
	defer func() {
		if ts.unwinds = unwinds; !unwinds {
			_Py_unset_eval_breaker_bit(ts, _PY_UNWIND_BIT)
		}
	}()
	for ts.currentFrame != base {
		frame := ts.currentFrame
		// The loop runs the frames up to one with which it was entered. Compiled code
		// has none.
		last := frame
		for last.previous != base && !last.isEntry() {
			last = last.previous
		}
		for f := frame; ; f = f.previous {
			f.monPending = 0 // the events of an instruction that has not ended
			locks_unwind(ts, f)
			if f == last {
				break
			}
		}
		last.special |= frameEntry
		stacks_settle(ts, frame)
		import_release(ts)
		greenlet_unwind(ts)
		_PyEval_EvalFrameDefault(ts, frame, false, evalFastFailed)
	}
	stacks_settle(ts, base)
	PyErr_Clear(ts)
}

// locks_unwind releases the locks of the module _thread that with statements have taken in
// frame, which does not go on: another thread would wait for them for good, as for the lock
// of a handler of logging. It looks for the handlers of frame that would call __exit__, the
// innermost first, and runs none.
func locks_unwind(ts *ThreadState, frame *_PyInterpreterFrame) {
	if frame.owner == FRAME_OWNED_BY_INTERPRETER || _PyFrame_IsIncomplete(frame) {
		return
	}
	code := asCode(frame.fExecutable)
	if code.coAOT != nil {
		return // the locks can be in variables of the compiled code
	}
	instrs := monitoringBaseInstructions(code)
	pc := frame.instrPtr
	for range code.coExceptiontable {
		h := get_exception_handler(code, pc)
		if h == nil || int(h.Target) == pc {
			return
		}
		pc = int(h.Target)
		if pc+1 >= len(instrs) || instrs[pc].Op != bytecode.OpPushExcInfo || instrs[pc+1].Op != bytecode.OpWithExceptStart {
			continue
		}
		switch self := frame.localsplus[instrs[pc+1].B+1]; {
		case self.IsNULL():
		case Py_IS_TYPE(self, &lock_type):
			_PyMutex_TryUnlock(&lockobject_CAST(self).lock)
		case Py_IS_TYPE(self, &rlock_type):
			_PyRecursiveMutex_TryUnlock(ts, &rlockobject_CAST(self).lock)
		}
	}
}

// stacks_settle takes the frames above frame off the stacks of ts, those that were pushed for
// a call that has not begun.
func stacks_settle(ts *ThreadState, frame *_PyInterpreterFrame) {
	for frame != nil && frame.owner != FRAME_OWNED_BY_THREAD {
		frame = frame.previous
	}
	for chunk := ts.framestack; chunk != nil; chunk = chunk.previous {
		ts.framestack = chunk
		for chunk.top > 0 && &chunk.frames[chunk.top-1] != frame {
			chunk.top--
			chunk.frames[chunk.top].clearSpecial()
		}
		if chunk.top > 0 {
			break
		}
	}
	for ts.datastack != nil {
		chunk := ts.datastack
		if frame != nil && len(frame.localsplus) != 0 {
			at := uintptr(unsafe.Pointer(&frame.localsplus[0])) - uintptr(unsafe.Pointer(&chunk.data[0]))
			if i := int(at / unsafe.Sizeof(Value{})); at < uintptr(len(chunk.data))*unsafe.Sizeof(Value{}) {
				chunk.top = i + len(frame.localsplus)
				break
			}
		}
		chunk.top = 0
		if chunk.previous == nil {
			break
		}
		ts.datastack, chunk.previous = chunk.previous, nil
	}
}

// contexts_unwind exits the contexts that ts has entered since it had context.
func contexts_unwind(ts *ThreadState, context Value) {
	cts := contextThreadState(ts)
	for !cts.context.IsNULL() && !Is(cts.context, context) {
		ctx := cast[PyContext](cts.context.O)
		if ctx.ctxEntered == 0 {
			break // the context that the thread has from its first use on
		}
		cts.context = valueOf(ctx.ctxPrev)
		ctx.ctxPrev, ctx.ctxEntered = nil, 0
	}
	context_switched(ts)
}

// waitingPanic is a panic of the host's that waits (panic_waits).
type waitingPanic struct {
	value any
	// ts is the thread state that SQLite had called, and unwinds its unwinds before.
	ts      *ThreadState
	unwinds bool
}

// panic_waits is called with r, a panic of the code that a call of SQLite has called
// with ts, by the deferred function that recovered it. A fault of the run ends the run:
// the thread ends when it wants the GIL again. A panic of the host's waits, and goes on
// where the interpreter loop gets the result of the built-in function that has called
// SQLite, or before it runs other code: until then the thread runs no Python code, as in
// a greenlet that is unwound. What goes on for every run, as in the orochi command, goes
// on at once.
func panic_waits(ts *ThreadState, r any) {
	if _, exit := r.(runExit); exit {
		return // the thread ends when it wants the GIL again
	}
	f, origin := run_fault_of(ts, r)
	switch {
	case f != nil:
		run_end_by(ts.interp.runtime, f)
	case origin == panicOfHost:
		ts.thread.panicked = &waitingPanic{value: r, ts: ts, unwinds: ts.unwinds}
		ts.unwinds = true
		_Py_set_eval_breaker_bit(ts, _PY_UNWIND_BIT)
	default:
		panic(r)
	}
}

// panic_take ends the wait of the panic that waits in the thread of ts, and returns it,
// or nil.
func panic_take(ts *ThreadState) *waitingPanic {
	p := ts.thread.panicked
	if p == nil {
		return nil
	}
	ts.thread.panicked = nil
	if p.ts.unwinds = p.unwinds; !p.unwinds {
		_Py_unset_eval_breaker_bit(p.ts, _PY_UNWIND_BIT)
	}
	return p
}

// PyThreadState_PanicGoesOn is panic_goes_on for the package of the host, which it calls
// with the exception of a call: that can be SQLite's error.
func PyThreadState_PanicGoesOn(ts *ThreadState) { panic_goes_on(ts) }

// panic_goes_on raises the panic that waits in the thread of ts again, if there is one.
// Its name tells panic_origin whose panic it is.
func panic_goes_on(ts *ThreadState) {
	if p := panic_take(ts); p != nil {
		PyErr_Clear(ts) // the error of the call
		panic(p.value)
	}
}
