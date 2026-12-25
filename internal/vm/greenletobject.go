package vm

import (
	"runtime"
	"runtime/debug"
	"time"
	"unsafe"
	"weak"
)

// This file translates TGreenlet.cpp, TUserGreenlet.cpp, TMainGreenlet.cpp,
// TPythonState.cpp, TExceptionState.cpp, TThreadState.hpp, PyGreenlet.cpp and
// PyGreenletUnswitchable.cpp of greenlet 3.5.6: the class greenlet.greenlet.
//
// greenlet
// Copyright (c) Armin Rigo, Christian Tismer and contributors
// (MIT license; see THIRD_PARTY_NOTICES.md)
//
// orochi: how this differs from the original:
//   - A greenlet is a goroutine (greenlet_switch.go), not a copy of a piece of
//     the C stack. What C keeps in the PyThreadState and saves at a switch is in
//     greenletRegs, with what orochi has there besides.
//   - The state that a greenlet's goroutine uses (greenletState) is apart from
//     the object and does not refer to it, so that Go's collector finds an object
//     that the program has dropped although its goroutine waits. Its Go finalizer
//     then does what the deallocation does in C: GreenletExit is raised in it, at
//     the next safe point of its thread. A greenlet that has caught that and
//     waits again leaks in C. Here it ends when it is found the next time,
//     without running its code.
//   - A thread that ends while greenlets of it wait raises GreenletExit in each,
//     as nobody can switch to them any more; in C they leak, or are freed without
//     running their code. In a thread whose Run is cancelled each gets the
//     interrupt, as the code of the main greenlet did, with what is left of its
//     grace. Those that are left, and all in the finalization of the interpreter,
//     are unwound: their frames end, but no Python code of them runs any more, and
//     the Go code that they are in releases what it holds.
//   - A greenlet that has ended looks for the run of a parent that has not
//     started. When that code switches away, C forgets it, with what its stack
//     holds. Here it is unwound.
//   - A greenlet that ends and finds no parent of its thread, as one of them was
//     started in another thread, ends the process in C. Here the main greenlet of
//     its thread gets the error.
//   - Reference counting, tp_traverse and tp_clear are left out.

// PyGreenlet is a greenlet: C's struct _greenlet.
type PyGreenlet struct {
	Object
	weakreflist *weakrefList
	dict        *DictObject
	s           *greenletState
	// parent is the greenlet that gets the result, nil for a main greenlet.
	parent *PyGreenlet
	// run is the attribute run, until the greenlet starts.
	run Value
	// broken makes the switches to the greenlet fail (UnswitchableGreenlet).
	broken greenletBroken
}

// greenletBroken are the attributes of UnswitchableGreenlet.
type greenletBroken struct{ switchError, slpSwitchError bool }

// greenletState is what the goroutine of a greenlet has of it. It must not
// refer to the greenlet itself.
type greenletState struct {
	strand greenletStrand
	// thread is what its thread keeps, from the start on.
	thread *greenletThread
	// main is set for the main greenlet of a thread, started once the greenlet
	// has begun, and active until it has ended.
	main, started, active bool
	// args and kwargs are what a switch passes (C's SwitchingArgs): NULL both
	// when it raises the current exception instead.
	args   Value
	kwargs *DictObject
	// regs is the part of the thread state that is the greenlet's, while it
	// waits; when it has ended, its context only.
	regs greenletRegs

	// self is the greenlet, for the end of the thread.
	self weak.Pointer[PyGreenlet]
	// prev and next link the active greenlets of the thread that are not main
	// ones, in the order in which they started (greenletThread.first).
	prev, next *greenletState
	// linked is set while the state is on the list.
	linked bool
	// ends is set when the goroutine is told to end, and ended then gets its panic,
	// or nil. The goroutine can tell another one to end meanwhile.
	ends  bool
	ended chan any
	// refused is set when GreenletExit did not end the dropped greenlet.
	refused bool
	// finalized is set when its __del__ has been called.
	finalized bool
	// host is what the embedder keeps for the goroutine (PyThreadState_GreenletHost).
	host GreenletHost
}

// greenletThread is what a thread keeps for its greenlets: C's ThreadState.
type greenletThread struct {
	// ts is the thread state, nil when the thread has ended.
	ts            *ThreadState
	main, current *PyGreenlet
	// origin is the greenlet that the last switch came from. It is only set
	// while there is a trace function.
	origin    *PyGreenlet
	tracefunc Value
	// dropped are the greenlets that another thread has found dropped (C's
	// deleteme).
	dropped []*PyGreenlet
	// first and last are the ends of the list of the greenlets whose goroutines
	// live: the active ones, and those of left.
	first, last *greenletState
	// left are the greenlets that have ended, but whose goroutine switched away
	// before it did. The next one ends them.
	left []*greenletState
	// called is the length of the sqliteCallbacks of all greenlets that wait.
	called int
	// unwound is the greenlet whose goroutine runs in the place of the current one's,
	// while it is told to end (end), or nil.
	unwound *greenletState
	// cleared is set when another thread clears ts, at the finalization
	// (greenletsLocked).
	cleared bool
	// spareTLSs are the TLSs of SQLite of greenlets that have ended.
	spareTLSs []unsafe.Pointer
}

// GreenletHost is what the embedder keeps for the goroutine of a greenlet.
type GreenletHost struct {
	// Ended is called on the goroutine when it ends, unless it is nil.
	Ended func()
}

// PyThreadState_GreenletHost returns the GreenletHost of the current greenlet of
// ts, or nil if that is a main greenlet, which runs on the goroutine of its
// thread.
func PyThreadState_GreenletHost(ts *ThreadState) *GreenletHost {
	if th := ts.greenlets; th != nil && th.running() != th.main.s {
		return &th.running().host
	}
	return nil
}

// running returns the greenlet that has the thread state: the current one, or the
// one that it ends.
func (th *greenletThread) running() *greenletState {
	if th.unwound != nil {
		return th.unwound
	}
	return th.current.s
}

// greenlet_running is running for a thread that may use no greenlets: nil then.
func greenlet_running(ts *ThreadState) *greenletState {
	if ts.greenlets == nil {
		return nil
	}
	return ts.greenlets.running()
}

// greenletRegs is the part of the thread state that each greenlet has for
// itself: C's PythonState and ExceptionState.
type greenletRegs struct {
	currentFrame *_PyInterpreterFrame
	datastack    *datastackChunk
	spareChunk   *datastackChunk
	frameChunks  *frameChunk
	framestack   *frameChunk

	// excInfo is nil for the excState of the thread state itself, whose address
	// generators can hold: excState goes there with its greenlet.
	excInfo  *errStackItem
	excState errStackItem

	pyRecursionRemaining int
	cRecursionRemaining  int
	recursionHeadroom    int

	context Value

	aotRec     *AOTRec
	aotRefused bool
	heldDepth  int

	// The finalizers that the greenlet runs (finalize.go). finalizerPass is the
	// pass over their queue that it makes.
	finalizers     int
	finalizing     *finalizerCall
	lateFrame      *_PyInterpreterFrame
	stepsCollector int
	finalizerPass  uint64

	// sqliteTLS is the greenlet's TLS of SQLite, a stack: the Go code that uses
	// it holds it while Python code runs, in a function that SQLite calls or
	// between two calls.
	sqliteTLS unsafe.Pointer

	// sandboxPins are the descriptors of the socket calls that the greenlet
	// is in: each call closes those that are after its first.
	sandboxPins []int

	// heldResults are the results of instructions that wait for a signal handler
	// or a callback, which has switched away (holdResult).
	heldResults []Value

	// blocked are the calls that the cancellation of the Run ends in their own
	// way (cancel_block), and sqliteCalls those of SQLite: each is ended by the
	// greenlet that began it. sqliteCallbacks are the connections that called the
	// greenlet's code, and sqliteCompiles those that do it in the middle of the
	// compilation of a statement.
	blocked                         *cancelBlocked
	sqliteCalls                     []cancelUnblocker
	sqliteCallbacks, sqliteCompiles []uintptr
	hostMarks                       []HostMark
	hostDepth                       int32

	// whatFrame and whatEvent are the event of a callback that the greenlet is
	// in (reportedEvent). orochi: C leaves what_event to the thread, and takes
	// the event of another greenlet for that of the frame.
	whatFrame *_PyInterpreterFrame
	whatEvent int

	// stackUsed is the size of the goroutine's stack in use.
	stackUsed uintptr
}

// save moves the greenlet's part of ts to r, which is zero. cleared is that of
// greenletsLocked. The fields are set one by one to keep the frame small: a new
// goroutine that needs a larger stack for it takes twice as long to start.
func (r *greenletRegs) save(ts *ThreadState, cleared bool) {
	r.currentFrame = ts.currentFrame
	r.datastack, r.spareChunk = ts.datastack, ts.spareChunk
	r.frameChunks, r.framestack = ts.frameChunks, ts.framestack
	if ts.excInfo != &ts.excState {
		r.excInfo = ts.excInfo
	}
	if !cleared {
		r.excState = ts.excState
		r.context = ts.contextState.context
	}
	r.pyRecursionRemaining, r.cRecursionRemaining = ts.pyRecursionRemaining, ts.cRecursionRemaining
	r.recursionHeadroom = ts.recursionHeadroom
	r.aotRec, r.aotRefused = ts.aotRec, ts.aotRefused
	r.heldDepth = ts.heldDepth
	r.hostMarks, r.hostDepth = ts.hostMarks, ts.hostDepth
	r.whatFrame, r.whatEvent = ts.whatFrame, ts.whatEvent
	r.stackUsed = goroutine_stack_used()
	if ts.sqliteTLS != nil {
		r.sqliteTLS, r.sqliteCalls, r.sqliteCompiles = ts.sqliteTLS, ts.sqliteCalls, ts.sqliteCompiles
		ts.sqliteTLS, ts.sqliteCalls, ts.sqliteCompiles = nil, nil, nil
		r.sqliteCallbacks, ts.sqliteCallbacks = ts.sqliteCallbacks, nil
		ts.greenlets.called += len(r.sqliteCallbacks)
	}
	if ts.sandboxPins != nil {
		r.sandboxPins = ts.sandboxPins
		ts.sandboxPins = nil
	}
	if len(ts.heldResults) != 0 {
		r.heldResults = ts.heldResults
		ts.heldResults = nil
	}
	if c := cancel_waiting(ts); c != nil && c.blocked != nil { // only the thread changes it
		r.blocked = cancel_takeBlocked(ts)
	}
	if ts.finalizers != 0 || ts.stepsCollector != 0 || ts.finalizerPass != 0 {
		r.finalizers, r.finalizing, r.finalizerPass = ts.finalizers, ts.finalizing, ts.finalizerPass
		r.lateFrame = ts.lateFrame
		r.stepsCollector = ts.stepsCollector
		if r.stepsCollector != 0 {
			steps_swap(ts) // the steps of the other greenlet are the Run's
		}
		ts.interp.fin.endPass(ts)
		ts.interp.gc.endWeakrefPass(ts)
		if _PyThreadState_IsAttached(ts) {
			ts.interp.fin.active -= ts.finalizers // nobody is to wait for them
		}
		ts.interp.gc.collecting = 0 // the next greenlet may need a collection too
	}
}

// load moves r, the part of the greenlet that goes on, to ts.
func (r *greenletRegs) load(ts *ThreadState, cleared bool) {
	ts.currentFrame = r.currentFrame
	ts.datastack, ts.spareChunk = r.datastack, r.spareChunk
	ts.frameChunks, ts.framestack = r.frameChunks, r.framestack
	ts.excInfo = r.excInfo
	if !cleared {
		ts.excState, ts.contextState.context = r.excState, r.context
	}
	if r.excInfo == nil {
		ts.excInfo = &ts.excState
	}
	ts.pyRecursionRemaining, ts.cRecursionRemaining = r.pyRecursionRemaining, r.cRecursionRemaining
	ts.recursionHeadroom = r.recursionHeadroom
	ts.contextState.contextVer++ // the cached values of context variables
	ts.aotRec, ts.aotRefused = r.aotRec, r.aotRefused
	ts.heldDepth = r.heldDepth
	ts.hostMarks, ts.hostDepth = r.hostMarks, r.hostDepth
	ts.finalizers, ts.finalizing, ts.finalizerPass = r.finalizers, r.finalizing, r.finalizerPass
	ts.lateFrame = r.lateFrame
	if r.finalizers != 0 && _PyThreadState_IsAttached(ts) {
		ts.interp.fin.active += r.finalizers
	}
	ts.stepsCollector = r.stepsCollector
	if r.stepsCollector != 0 {
		steps_swap(ts)
	}
	if r.sqliteTLS != nil {
		ts.sqliteTLS, ts.sqliteCalls, ts.sqliteCompiles = r.sqliteTLS, r.sqliteCalls, r.sqliteCompiles
		ts.sqliteCallbacks = r.sqliteCallbacks
		ts.greenlets.called -= len(r.sqliteCallbacks)
	}
	if r.sandboxPins != nil {
		ts.sandboxPins = r.sandboxPins
	}
	if r.heldResults != nil {
		ts.heldResults = r.heldResults
	}
	ts.whatFrame, ts.whatEvent = r.whatFrame, r.whatEvent
	if r.blocked != nil {
		cancel_giveBlocked(ts, r.blocked)
	}
	*r = greenletRegs{}
}

// waitingGreenlets yields the parts of the thread state of the greenlets of ts
// that wait. The walks over the frames of the threads see them too. While the
// current greenlet ends another one, it is one of those that wait.
func (ts *ThreadState) waitingGreenlets(yield func(*greenletRegs) bool) {
	th := ts.greenlets
	if th == nil {
		return
	}
	running := th.running()
	if running != th.main.s && !yield(&th.main.s.regs) {
		return
	}
	for s := th.first; s != nil; s = s.next {
		if s != running && !yield(&s.regs) {
			return
		}
	}
	if s := th.current.s; s != running && s != th.main.s && !s.linked {
		yield(&s.regs) // it has ended, and is about to switch to its parent
	}
}

// reportedEvent returns the event of the monitoring that is reported now for
// frame, by the current greenlet or by one that waits in the callback, and
// whether there is one.
func reportedEvent(ts *ThreadState, frame *_PyInterpreterFrame) (event int, ok bool) {
	if frame == ts.whatFrame {
		return ts.whatEvent, true
	}
	if ts.greenlets != nil {
		for r := range ts.waitingGreenlets {
			if frame == r.whatFrame {
				return r.whatEvent, true
			}
		}
	}
	return -1, false
}

// greenletsWait reports whether a greenlet of a thread of interp waits. Its end
// can free what its frames hold, as a finalizer can.
func greenletsWait(interp *Interpreter) bool {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		if t.greenlets != nil && t.greenlets.first != nil {
			return true
		}
	}
	return false
}

// frameChains yields the innermost frame of the code that ts runs, and that of
// each of its greenlets that waits.
func (ts *ThreadState) frameChains(yield func(*_PyInterpreterFrame) bool) {
	if !yield(ts.currentFrame) || ts.greenlets == nil {
		return
	}
	for r := range ts.waitingGreenlets {
		if !yield(r.currentFrame) {
			return
		}
	}
}

func castGreenlet(v Value) *PyGreenlet { return cast[PyGreenlet](v.O) }

// greenletsOf returns what the thread of ts keeps for its greenlets, and makes
// it, with the main greenlet, at the first call.
func greenletsOf(ts *ThreadState) *greenletThread {
	th := ts.greenlets
	if th == nil {
		th = &greenletThread{ts: ts}
		st := greenletModuleStateOf(ts)
		g := castGreenlet(PyType_GenericAlloc(ts, st.greenletType, 0))
		g.s = &greenletState{strand: newGreenletStrand(), thread: th, main: true, started: true, active: true}
		th.main, th.current = g, g
		ts.greenlets = th
		st.mainGreenlets++
	}
	return th
}

// greenletCurrent is greenletsOf for a caller that uses the current greenlet:
// it ends the dropped greenlets that other threads have found (C's
// clear_deleteme_list), which runs Python code.
func greenletCurrent(ts *ThreadState) *greenletThread {
	th := greenletsOf(ts)
	if len(th.dropped) != 0 {
		th.endDropped(ts)
	}
	return th
}

// endDropped ends the greenlets of dropped. One that has ended itself cannot do
// it, as nothing can switch back to it, nor one that is unwound (end).
func (th *greenletThread) endDropped(ts *ThreadState) {
	if !th.current.s.active || ts.unwinds {
		return
	}
	dropped := th.dropped
	th.dropped = nil
	steps_enter_collector(ts) // as finQueued.run
	defer steps_leave_collector(ts)
	for i, g := range dropped {
		greenletDropped(ts, g)
		if ts.unwinds { // the current one waited in it: the next one ends the rest
			th.dropped = append(dropped[i+1:], th.dropped...)
			_Py_ScheduleGC(ts)
			return
		}
	}
}

/////////////////////////// The arguments of a switch

func (s *greenletState) hasArgs() bool { return !s.args.IsNULL() || s.kwargs != nil }

// takeArgs returns the result of the switch with the args of s, and clears them:
// C's operator<<=(OwnedObject&, SwitchingArgs&).
func (s *greenletState) takeArgs() Value {
	args, kwargs := s.args, s.kwargs
	s.args, s.kwargs = NULL, nil
	switch {
	case kwargs == nil || PyDict_GET_SIZE(kwargs) == 0:
		return args
	case PyTuple_Check(args) && len(asTuple(args).ObItem) == 0:
		return valueOf(kwargs)
	}
	return PyTuple_Pack(args, valueOf(kwargs))
}

// single_result returns the one item of a tuple with one item, and any other
// result as it is.
func single_result(results Value) Value {
	if !results.IsNULL() && PyTuple_Check(results) && len(asTuple(results).ObItem) == 1 {
		return asTuple(results).ObItem[0]
	}
	return results
}

// g_handle_exit returns what a greenlet that ends with greenlet_result passes to
// its parent: a tuple of it, or the instance of GreenletExit that ended it.
func g_handle_exit(ts *ThreadState, greenlet_result Value) Value {
	if greenlet_result.IsNULL() && PyErr_ExceptionMatches(ts, greenletModuleStateOf(ts).greenletExit) {
		/* catch and ignore GreenletExit */
		return PyErr_GetRaisedException(ts)
	}
	if !greenlet_result.IsNULL() {
		// package the result into a 1-tuple
		return PyTuple_Pack(greenlet_result)
	}
	return NULL
}

/////////////////////////// Switching

// lineageThread returns the thread of g, or for one that has not started that
// of the nearest parent that has: C's find_main_greenlet_in_lineage.
func (g *PyGreenlet) lineageThread() *greenletThread {
	for ; g != nil; g = g.parent {
		if g.s.started {
			return g.s.thread
		}
	}
	return nil
}

// inDeadThread reports whether the thread that g ran in has ended (C's
// was_running_in_dead_thread).
func (g *PyGreenlet) inDeadThread() bool { return g.s.thread != nil && g.s.thread.ts == nil }

// isCurrent reports whether g is the greenlet that runs in ts.
func (g *PyGreenlet) isCurrent(ts *ThreadState) bool {
	return ts.greenlets != nil && ts.greenlets.current == g
}

// runsSomewhere reports whether g is the greenlet that its thread runs (C's
// is_currently_running_in_some_thread).
func (g *PyGreenlet) runsSomewhere() bool {
	return g.s.active && g.s.thread != nil && g.s.thread.current == g
}

func (g *PyGreenlet) check_switch_allowed(ts *ThreadState) bool {
	st := greenletModuleStateOf(ts)
	my := g.lineageThread()
	if my == nil {
		PyErr_SetString(ts, st.greenletError, "cannot switch to a garbage collected greenlet")
		return false
	}
	return my.check_thread(ts)
}

// check_thread checks that th, the thread of a greenlet to switch to, is that of
// ts.
func (th *greenletThread) check_thread(ts *ThreadState) bool {
	st := greenletModuleStateOf(ts)
	if th.ts == nil {
		PyErr_SetString(ts, st.greenletError, "cannot switch to a different thread (which happens to have exited)")
		return false
	}
	if current := greenletsOf(ts); current != th {
		PyErr_Format(ts, st.greenletError, "Cannot switch to a different thread\n\tCurrent:  %R\n\tExpected: %R",
			valueOf(current.main), valueOf(th.main))
		return false
	}
	return true
}

// g_switch switches to g, or if it has ended to the nearest of its parents that
// has not, with args and kwargs or, if both are NULL, with the current exception.
// It returns what the switch back to the calling greenlet passes, or NULL with an
// exception set. last is set for the switch of a greenlet that has ended to its
// parent: when it succeeds gone is true, and the thread is another one's: the
// goroutine must end too, and not use ts.
func (g *PyGreenlet) g_switch(ts *ThreadState, args Value, kwargs *DictObject, last bool) (result Value, gone bool) {
	if ts.unwinds {
		greenlet_unwind(ts)
		return NULL, false
	}
	if args.IsNULL() && kwargs == nil && PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, greenletModuleStateOf(ts).greenletError, "cannot switch with no pending arguments or exception")
		return NULL, false
	}
	greenletCurrent(ts) // it runs Python code, so args is not in g yet
	if ts.unwinds {     // the greenlet waited in that code
		greenlet_unwind(ts)
		return NULL, false
	}
	if !g.check_switch_allowed(ts) {
		return NULL, false
	}

	/* find the real target by ignoring dead greenlets,
	   and if necessary starting a greenlet. */
	// orochi: a parent that has not started can be moved to another thread, and
	// start there. C switches to it all the same, and crashes.
	target := g
	var run Value
	for !target.s.active {
		if !target.s.started {
			var ok bool
			if run, ok = target.g_initialstub(ts); !ok {
				return NULL, false
			}
			if !run.IsNULL() {
				break
			}
			// The greenlet was started sometime before this greenlet
			// actually switched to it, i.e., "concurrent" calls to
			// switch() or throw(). We need to retry the switch.
			continue
		}
		if target.parent == nil {
			break // the main greenlet of a thread that has exited
		}
		target = target.parent
	}
	if !target.s.thread.check_thread(ts) {
		return NULL, false
	}
	starts := !run.IsNULL()
	if target.broken != (greenletBroken{}) {
		if PyErr_Occurred(ts) == nil {
			what := "Failed to switch stacks into a running greenlet."
			if starts {
				what = "Failed to switch stacks into a greenlet for the first time."
			}
			PyErr_SetString(ts, PyExc_SystemError, what)
		}
		if starts {
			target.s.started, target.s.thread = false, nil
		}
		return NULL, false
	}

	th := ts.greenlets
	target.s.args, target.s.kwargs = args, kwargs
	if target != th.current {
		from := th.current.s
		th.g_switchstack(ts, target, run, last)
		if last {
			return NULL, true
		}
		if from.strand.wait() {
			greenlet_unwind(ts)
			return NULL, false
		}
		th.endLeft(ts)
	}
	return th.g_switch_finish(ts), false
}

// g_initialstub prepares the start of g, and returns what it is to call. It
// returns ok false with an exception set if g cannot start, and NULL if the
// lookup of its run has started it.
func (g *PyGreenlet) g_initialstub(ts *ThreadState) (run Value, ok bool) {
	/* save exception in case getattr clears it */
	saved := PyErr_GetRaisedException(ts)
	/*
	   self.run is the object to call in the new greenlet.
	   This could run arbitrary python code and switch greenlets!
	*/
	run = PyObject_GetAttrString(ts, valueOf(g), "run")
	if ts.unwinds { // the greenlet waited in that code, which can drop the exception
		greenlet_unwind(ts)
		return NULL, false
	}
	if run.IsNULL() {
		return NULL, false
	}
	/* restore saved exception */
	PyErr_SetRaisedException(ts, saved)

	/* recheck that it's safe to switch in case greenlet reparented anywhere above */
	if !g.check_switch_allowed(ts) {
		return NULL, false
	}

	/* by the time we got here another start could happen elsewhere,
	 * that means it should now be a regular switch.
	 * This can happen if the Python code is a subclass that implements
	 * __getattribute__ or __getattr__, or makes ``run`` a descriptor;
	 * all of those can run arbitrary code that switches back into
	 * this greenlet.
	 */
	if g.s.started {
		return NULL, true
	}

	// Nothing from here on runs Python code.
	s := g.s
	s.started = true
	s.thread = ts.greenlets
	// Its frames and exceptions are its own, and so is the count of its recursion
	// from here on. Its context is the one it was given.
	s.regs = greenletRegs{
		datastack:            threadChunks.greenletChunk(),
		pyRecursionRemaining: ts.pyRecursionRemaining, cRecursionRemaining: ts.cRecursionRemaining,
		context:   s.regs.context,
		whatEvent: -1,
	}
	return run, true
}

// g_switchstack gives the thread to target, another greenlet than the current
// one, which starts with a call of run unless that is NULL. The caller is to wait
// for the switch back, or to end if last is set. In both cases ts and th are no
// longer the caller's.
func (th *greenletThread) g_switchstack(ts *ThreadState, target *PyGreenlet, run Value, last bool) {
	from := th.current.s
	if ts.heldFrame != nil {
		settleHeldTraceback(ts) // while ts has the exceptions of from
	}
	from.regs.save(ts, false)
	if last {
		th.dropRegs(from)
	} else if !from.active {
		// It has ended, so nobody can switch back to it.
		th.link(from)
		th.left = append(th.left, from)
	}
	th.give(ts, target, false)
	if s := target.s; run.IsNULL() {
		s.strand.resume(greenletSignal{})
	} else {
		s.active = true
		th.link(s)
		target.watch(ts)
		s.strand = newGreenletStrand()
		s.strand.start(func() { greenlet_goroutine(ts, th, s, run) })
	}
}

// endLeft ends the goroutines of the greenlets of left. The current greenlet
// calls it when it gets the thread.
func (th *greenletThread) endLeft(ts *ThreadState) {
	for n := len(th.left); n != 0; n = len(th.left) {
		s := th.left[n-1]
		th.left = th.left[:n-1]
		if s.linked { // PyThreadState_EndGreenlets can have ended it, after a panic
			th.end(ts, s)
		}
	}
}

// give makes target the current greenlet, before its goroutine goes on.
func (th *greenletThread) give(ts *ThreadState, target *PyGreenlet, cleared bool) {
	if !th.tracefunc.IsNULL() {
		th.origin = th.current
	}
	th.current = target
	target.s.regs.load(ts, cleared)
}

// dropRegs ends the use of the regs of s, which has ended: its context stays.
func (th *greenletThread) dropRegs(s *greenletState) {
	if tls := s.regs.sqliteTLS; tls != nil {
		th.spareTLSs = append(th.spareTLSs, tls)
	}
	th.called -= len(s.regs.sqliteCallbacks)
	s.regs = greenletRegs{context: s.regs.context}
}

// link puts s on the list of the greenlets whose goroutines live.
func (th *greenletThread) link(s *greenletState) {
	s.linked = true
	s.prev = th.last
	if th.last != nil {
		th.last.next = s
	} else {
		th.first = s
	}
	th.last = s
}

// unlink takes s off the list, unless it is not on it.
func (th *greenletThread) unlink(s *greenletState) {
	if !s.linked {
		return
	}
	s.linked = false
	if s.prev != nil {
		s.prev.next = s.next
	} else {
		th.first = s.next
	}
	if s.next != nil {
		s.next.prev = s.prev
	} else {
		th.last = s.prev
	}
	s.prev, s.next = nil, nil
}

// g_switch_finish returns what the switch to the current greenlet passes.
func (th *greenletThread) g_switch_finish(ts *ThreadState) Value {
	// Because calling the trace function could do arbitrary things,
	// including switching away from this greenlet and then maybe
	// switching back, we need to capture the arguments now so that
	// they don't change.
	var result Value
	if s := th.current.s; s.hasArgs() {
		result = s.takeArgs()
	}
	if !th.tracefunc.IsNULL() && !th.calltrace(ts, !result.IsNULL()) {
		return NULL
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return result
}

// calltrace calls the trace function for the switch that led to the current
// greenlet: the event is "switch", or "throw" for one with an exception. If the
// function fails, it is taken off, and its exception takes the place of the
// current one (C's g_calltrace).
func (th *greenletThread) calltrace(ts *ThreadState, switches bool) bool {
	tracefunc, origin := th.tracefunc, th.origin
	th.origin = nil
	if origin == nil {
		origin = th.current // a switch to itself
	}
	event := "throw"
	if switches {
		event = "switch"
	}
	saved := PyErr_GetRaisedException(ts)
	PyThreadState_EnterTracing(ts)
	res := PyObject_CallFunctionObjArgs(ts, tracefunc, PyUnicode_FromString(event),
		PyTuple_Pack(valueOf(origin), valueOf(th.current)))
	PyThreadState_LeaveTracing(ts)
	if res.IsNULL() {
		if !ts.unwinds {
			th.tracefunc = NULL
		}
		return false
	}
	PyErr_SetRaisedException(ts, saved)
	return true
}

// greenlet_goroutine is the goroutine of a greenlet: C's inner_bootstrap. th
// and ts are its own until it gives the thread away.
func greenlet_goroutine(ts *ThreadState, th *greenletThread, s *greenletState, run Value) {
	gone, rt := false, ts.interp.runtime
	defer func() {
		if !gone {
			th.interrupted(ts, s, recover())
		}
	}()
	defer func() {
		if ended := s.host.Ended; ended == nil {
		} else if gone { // the thread goes on in another goroutine
			run_guard(rt, ended)
		} else {
			ended()
		}
	}()
	if ts.interp.runtime.end.ch != nil {
		debug.SetPanicOnFault(true) // as thread_run does
	}

	args, kwargs := s.args, s.kwargs
	switches := s.hasArgs()
	s.args, s.kwargs = NULL, nil
	th.current.run = NULL
	th.endLeft(ts)

	// The first switch we need to manually call the trace
	// function here instead of in g_switch_finish, because we
	// never return there.
	if !th.tracefunc.IsNULL() && !th.calltrace(ts, switches) {
		/* Turn trace errors into switch throws */
		switches = false
	}
	var result Value
	if switches && !s.ends {
		if !PyTuple_Check(args) {
			// The GreenletExit that ended the greenlet of which this is the parent.
			// C passes it as if it were a tuple, which it finds empty.
			args = emptyTuple.value()
		}
		/* call g.run(*args, **kwargs) */
		result = PyObject_Call(ts, run, asTuple(args), kwargs)
	}
	if s.ends {
		return
	}
	result = g_handle_exit(ts, result)

	/* jump back to parent */
	s.args, s.kwargs = NULL, nil
	s.active = false
	th.unlink(s)
	th.current.unwatch()
	clear_datastack(ts)
	for parent := th.current.parent; parent != nil; parent = parent.parent {
		// The exception, if there is one, is the current one.
		if _, gone = parent.g_switch(ts, result, nil, true); gone || s.ends {
			return
		}
		/* Return here means switch to parent failed,
		 * in which case we throw *current* exception
		 * to the next parent in chain.
		 */
		result = NULL
	}
	/* We ran out of parents, cannot continue */
	th.main.s.args = result
	th.g_switchstack(ts, th.main, NULL, true)
	gone = true // not before: a mistake in the switch is this goroutine's
}

// interrupted ends the goroutine of s when it does not return: with r, the value
// of its panic, or with runtime.Goexit. If it was not told to end, the panic or
// the Goexit goes on in the main greenlet of the thread.
func (th *greenletThread) interrupted(ts *ThreadState, s *greenletState, r any) {
	sig := greenletSignal{why: greenletExits}
	if r != nil {
		sig = greenletSignal{why: greenletPanics, panicked: greenlet_panicked(ts, r)}
		if p, ok := sig.panicked.(*GreenletPanic); ok && p.origin == panicOfHost && !s.ends && _PyThreadState_IsAttached(ts) {
			host_unwinds(ts, func() { // the frames of the main greenlet: PyThreadState_HostPanicked
				frames_unwind(ts, &HostMark{})
				files_unwind(ts, &HostMark{})
			})
		}
	}
	if s.ends {
		s.ended <- sig.panicked
		return
	}
	defer func() {
		if r := recover(); r != nil { // a mistake in what follows
			sig = greenletSignal{why: greenletPanics, panicked: greenlet_panicked(ts, r)}
		}
		th.main.s.strand.resume(sig)
	}()
	greenletsLocked(ts, func(cleared bool) {
		if s.active {
			s.active = false
			th.current.unwatch()
		}
		th.unlink(s)
		if !cleared {
			ts.forgetHeldTraceback() // its frames are gone
		}
		s.regs.save(ts, cleared)
		th.dropRegs(s)
		th.give(ts, th.main, cleared)
	})
}

// greenletsLocked calls f, which changes the greenlets of ts, so that no walk
// over the frames of the threads sees it. The GIL does that, but a thread that
// ends because it cannot have the GIL any more is without it. The finalization can
// clear the thread state of such a thread meanwhile: then cleared is set, and what
// PyThreadState_Clear writes is not f's.
func greenletsLocked(ts *ThreadState, f func(cleared bool)) {
	if _PyThreadState_IsAttached(ts) {
		f(false)
		return
	}
	HEAD_LOCK(ts.interp)
	defer HEAD_UNLOCK(ts.interp)
	f(ts.greenlets.cleared)
}

// end ends s, a greenlet of the thread that waits, without running its code. Its
// goroutine is unwound: the switch in which it waits fails, and each Python
// function ends there, whatever handlers it has, so that the Go code between them
// releases what it holds, as it does after an error. The finalizers, the callbacks
// of weak references and the handlers of signals that are due meanwhile wait until
// the current greenlet goes on. A thread that does not have
// the GIL can only end the goroutine, whose deferred calls find ts as it was when
// the greenlet switched away.
func (th *greenletThread) end(ts *ThreadState, s *greenletState) {
	var exc Value
	attached := _PyThreadState_IsAttached(ts)
	from, outer := th.running(), th.unwound
	tracing, rawFile, repr, unwinds := ts.tracing, ts.rawFile, len(ts.reprStack), ts.unwinds
	if attached && ts.heldFrame != nil {
		settleHeldTraceback(ts) // the handler of the current greenlet goes on
	}
	greenletsLocked(ts, func(cleared bool) {
		if !cleared {
			ts.forgetHeldTraceback()
			exc = PyErr_GetRaisedException(ts)
		}
		from.regs.save(ts, cleared)
		s.regs.load(ts, cleared)
		th.unwound = s
	})
	s.ends, s.ended = true, make(chan any)
	sig := greenletSignal{why: greenletMustEnd}
	if attached && !run_has_ended(ts) {
		sig.why = greenletUnwinds
		ts.unwinds = true
		_Py_set_eval_breaker_bit(ts, _PY_UNWIND_BIT)
		cancel_unwind(ts)
	}
	s.strand.resume(sig)
	r := <-s.ended
	if ts.unwinds = unwinds; !unwinds {
		_Py_unset_eval_breaker_bit(ts, _PY_UNWIND_BIT)
	}
	greenletsLocked(ts, func(cleared bool) {
		if !cleared {
			ts.forgetHeldTraceback() // the frames of s are gone
		}
		s.regs.save(ts, cleared)
		th.dropRegs(s)
		s.active = false
		th.unlink(s)
		th.unwound = outer
		from.regs.load(ts, cleared)
		if !cleared {
			PyErr_SetRaisedException(ts, exc)
		}
	})
	if attached && !_PyThreadState_IsAttached(ts) {
		// SQLite had called it. As in sqliteAttach, ts gets the GIL also when its
		// run has ended: it gives it back as it ends.
		closes := ts.closesEnded
		ts.closesEnded = true
		_PyThreadState_Attach(ts)
		ts.closesEnded = closes
	}
	if !unwinds && attached && idle_queued(ts.interp) {
		scheduleGCAll(ts.interp) // what was not run meanwhile: ts can be ending
	}
	if sig.why == greenletMustEnd {
		ts.tracing, ts.rawFile = tracing, rawFile
		if len(ts.reprStack) > repr {
			ts.reprStack = ts.reprStack[:repr]
		}
	}
	if r != nil {
		panic(r)
	}
}

// _PY_UNWIND_BIT is set while a greenlet is unwound (greenletThread.end), so that
// a Python function that its Go code calls meanwhile ends where it begins
// (orochi's bit).
const _PY_UNWIND_BIT = 1 << 13

// greenlet_unwind raises the exception with which a greenlet is unwound. The
// program can have given GreenletExit methods of its own, so it is not called.
func greenlet_unwind(ts *ThreadState) {
	exit := PyExc_GeneratorExit // the program does not use the module (frames_unwind)
	if st := greenletModuleStateOf(ts); st != nil {
		exit = st.greenletExit
	}
	PyErr_SetRaisedException(ts, BaseException_new(ts, exit, nil, nil))
}

/////////////////////////// The end of a dropped greenlet

// watch makes Go's collector tell when the program has dropped g.
func (g *PyGreenlet) watch(ts *ThreadState) {
	g.s.self = weak.Make(g) // Go clears it when it finds g dropped
	wi := interpreterWeakPointer(ts.interp)
	fs := &ts.interp.fin
	fs.nextSeq++
	seq := fs.nextSeq
	// An object can have one Go finalizer only. That of its __del__
	// (finalizerAllocated) is there also when its class has none any more.
	// greenletDropped calls __del__.
	runtime.SetFinalizer(g, nil)
	runtime.SetFinalizer(g, func(g *PyGreenlet) {
		run_guard_of(wi, func() {
			if interp := wi.Value(); interp != nil {
				interp.fin.enqueue(interp, finQueued{seq: seq, action: func(ts *ThreadState) { greenletDropped(ts, g) }})
			}
		})
	})
}

// unwatch ends watch, when g has ended.
func (g *PyGreenlet) unwatch() {
	if Py_TYPE(valueOf(g)).TpFinalize == nil {
		runtime.SetFinalizer(g, nil)
	}
}

// greenletDropped does what the deallocation of a greenlet does in C
// (green_dealloc and _green_dealloc_kill_started_non_main_greenlet), when Go's
// collector has found that the program has dropped g.
func greenletDropped(ts *ThreadState, g *PyGreenlet) {
	if g.s.finalized {
		markFinalized(valueOf(g)) // the mark went with the weak references
	} else if Py_TYPE(valueOf(g)).TpFinalize != nil {
		g.s.finalized = true
		finalizeObject(ts, valueOf(g))
		if g.s.active {
			g.watch(ts)
		}
		return
	}
	s := g.s
	if !s.active {
		return
	}
	th := s.thread
	if th.ts != ts || !th.current.s.active {
		/* Cannot raise an exception to kill the greenlet if
		   it is not running in the same thread! */
		th.dropped = append(th.dropped, g)
		_Py_ScheduleGC(th.ts)
		return
	}
	for p := th.current; p != nil; p = p.parent {
		if p == g {
			g.watch(ts) // the program found it in a weak reference, and uses it again
			return
		}
	}
	switch {
	case s.refused:
		greenletDidNotEnd(ts, g)
		if s.linked && g != th.current { // it was not used again meanwhile
			th.end(ts, s)
		}
	case greenletMayRun(ts):
		greenletKill(ts, g, "Killing the greenlet because all references have vanished.")
	case greenletMayHandle(ts):
		greenletInterrupt(ts, g)
	default:
		th.end(ts, s)
	}
	if s.active {
		s.refused = true
		g.watch(ts)
	}
}

// greenletKill raises GreenletExit in g, a greenlet of ts that waits, and
// reports what comes out of it.
func greenletKill(ts *ThreadState, g *PyGreenlet, message string) {
	saved := PyErr_GetRaisedException(ts)
	PyErr_SetString(ts, greenletModuleStateOf(ts).greenletExit, message)
	// Its steps are those of the finalizer that ends it, if one does.
	g.s.regs.stepsCollector = min(ts.stepsCollector, 1)
	res := greenletThrow(ts, g)
	g.s.regs.stepsCollector = 0
	if res.IsNULL() {
		PyErr_WriteUnraisable(ts, valueOf(g))
	}
	PyErr_SetRaisedException(ts, saved)
}

// greenletThrow raises the current exception in g, a greenlet of ts that waits and
// is not a parent of the current one, and gets what comes out of it.
func greenletThrow(ts *ThreadState, g *PyGreenlet) Value {
	parent, current := g.parent, greenletsOf(ts).current
	g.parent = current
	res, _ := g.g_switch(ts, NULL, nil, false)
	if g.parent == current {
		// Its code can have made it a parent of the old one.
		for p := parent; p != g; p = p.parent {
			if p == nil {
				g.parent = parent
				break
			}
		}
	}
	return res
}

// greenletInterrupt raises the interrupt of the cancelled Run of ts in g, a
// greenlet that waits: its handlers run as those of the main greenlet do, within
// the grace of the Run (cancel.go). g has an interrupt of its own, as the host can
// show the traceback of the other one.
func greenletInterrupt(ts *ThreadState, g *PyGreenlet) {
	saved, exc := PyErr_GetRaisedException(ts), ts.cancelExc
	ts.cancelExc = NULL
	cancel_raise(ts, ts.cancel)
	greenletThrow(ts, g)
	ts.cancelExc = exc
	PyErr_SetRaisedException(ts, saved)
}

// greenletDidNotEnd complains of g, which has caught GreenletExit.
func greenletDidNotEnd(ts *ThreadState, g *PyGreenlet) {
	saved := PyErr_GetRaisedException(ts)
	if f := PySys_GetObject(ts, "stderr"); !f.IsNULL() && greenletMayRun(ts) {
		PyFile_WriteString(ts, "GreenletExit did not kill ", f)
		PyFile_WriteObject(ts, valueOf(g), f, 0)
		PyFile_WriteString(ts, "\n", f)
	}
	PyErr_SetRaisedException(ts, saved)
}

// greenletMayRun reports whether ts may run the code of a greenlet that has to
// end: not when the interpreter is being finalized, or when the Run of the
// thread is cancelled.
func greenletMayRun(ts *ThreadState) bool {
	if _Py_IsInterpreterFinalizing(ts.interp) || run_has_ended(ts) || !_PyThreadState_IsAttached(ts) {
		return false
	}
	c := PyThreadState_Cancellation(ts)
	return c == nil || c.Interrupted() == nil && !PyThreadState_CancelPending(ts)
}

// greenletMayHandle reports whether the handlers of a greenlet may run, although
// ts may not run its code: the Run of the thread is cancelled.
func greenletMayHandle(ts *ThreadState) bool {
	c := PyThreadState_Cancellation(ts)
	return c != nil && c.stage.Load() != cancelNone && _PyThreadState_IsAttached(ts) &&
		!_Py_IsInterpreterFinalizing(ts.interp) && !run_has_ended(ts)
}

// PyThreadState_FinishGreenlets ends the greenlets of ts that wait, at the end
// of its thread: GreenletExit is raised in each, or the interrupt when its Run is
// cancelled. PyThreadState_Clear ends those that are left.
func PyThreadState_FinishGreenlets(ts *ThreadState) {
	th := ts.greenlets
	if th == nil || th.first == nil || th.current != th.main || !greenletMayRun(ts) && !greenletMayHandle(ts) {
		return
	}
	if greenletMayRun(ts) {
		runPendingFinalizers(ts)
		// Go clears the weak pointer to a greenlet that it finds dropped shortly
		// before the finalizer queues the end of it.
		for range 20 {
			greenletCurrent(ts)
			if !th.isLosing() {
				break
			}
			time.Sleep(50 * time.Microsecond)
			runPendingFinalizers(ts)
		}
	}
	var waiting []*greenletState
	for s := th.first; s != nil; s = s.next {
		waiting = append(waiting, s)
	}
	for _, s := range waiting {
		g := s.self.Value()
		if g == nil || !s.active || s == th.current.s {
			continue
		}
		if greenletMayRun(ts) {
			greenletKill(ts, g, "Killing the greenlet because its thread ends.")
		} else if greenletMayHandle(ts) {
			greenletInterrupt(ts, g)
		}
	}
}

// isLosing reports whether a greenlet of th that waits is found dropped, and not
// queued yet.
func (th *greenletThread) isLosing() bool {
	for s := th.first; s != nil; s = s.next {
		if s.active && s.self.Value() == nil {
			return true
		}
	}
	return false
}

// PyThreadState_EndGreenlets ends the greenlets of ts that wait, without
// running their code. The calling goroutine is that of ts, in its main greenlet,
// also when its run has ended or it cannot have the GIL any more.
func PyThreadState_EndGreenlets(ts *ThreadState) {
	th := ts.greenlets
	if th == nil || th.current != th.main || th.last == nil {
		return
	}
	done := false
	defer func() {
		if !done { // the deferred calls of one panicked, or ended the goroutine
			PyThreadState_EndGreenlets(ts)
		}
	}()
	for th.last != nil {
		s := th.last
		if g := s.self.Value(); g != nil {
			g.unwatch()
		}
		th.end(ts, s)
	}
	done = true
}

// greenlets_clear ends what ts, the thread state of the calling thread, keeps for
// its greenlets (PyThreadState_Clear).
func greenlets_clear(ts *ThreadState) {
	th := ts.greenlets
	if th == nil {
		return
	}
	PyThreadState_EndGreenlets(ts)
	th.main.s.active = false
	th.main.s.regs = greenletRegs{context: ts.contextState.context}
	th.ts, th.tracefunc, th.origin, th.dropped, th.left = nil, NULL, nil, nil, nil
	ts.greenlets = nil
	if st := greenletModuleStateOf(ts); st != nil {
		st.mainGreenlets--
	}
}

/////////////////////////// The class

func green_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	o := PyBaseObject_Type.TpNew(ts, t, emptyTuple, nil) // it refuses an abstract class
	if o.IsNULL() {
		return NULL
	}
	g := castGreenlet(o)
	g.s = &greenletState{}
	g.parent = greenletCurrent(ts).current
	return o
}

func green_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	var run, nparent Value
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "|OO:green", []string{"run", "parent"}, &run, &nparent) {
		return -1
	}
	if !run.IsNULL() {
		if green_setrun(ts, self, run, nil) != 0 {
			return -1
		}
	}
	if !nparent.IsNULL() && !Is(nparent, Py_None) {
		return green_setparent(ts, self, nparent, nil)
	}
	return 0
}

const green_switch_doc = "switch(*args, **kwargs)\n" +
	"\n" +
	"Switch execution to this greenlet.\n" +
	"\n" +
	"If this greenlet has never been run, then this greenlet\n" +
	"will be switched to using the body of ``self.run(*args, **kwargs)``.\n" +
	"\n" +
	"If the greenlet is active (has been run, but was switch()'ed\n" +
	"out before leaving its run function), then this greenlet will\n" +
	"be resumed and the return value to its switch call will be\n" +
	"None if no arguments are given, the given argument if one\n" +
	"argument is given, or the args tuple and keyword args dict if\n" +
	"multiple arguments are given.\n" +
	"\n" +
	"If the greenlet is dead, or is the current greenlet then this\n" +
	"function will simply return the arguments using the same rules as\n" +
	"above.\n"

func green_switch(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	res, _ := castGreenlet(self).g_switch(ts, valueOf(args), kwargs, false)
	return single_result(res)
}

const green_throw_doc = "Switches execution to this greenlet, but immediately raises the\n" +
	"given exception in this greenlet.  If no argument is provided, the exception\n" +
	"defaults to `greenlet.GreenletExit`.  The normal exception\n" +
	"propagation rules apply, as described for `switch`.  Note that calling this\n" +
	"method is almost equivalent to the following::\n" +
	"\n" +
	"    def raiser():\n" +
	"        raise typ, val, tb\n" +
	"    g_raiser = greenlet(raiser, parent=g)\n" +
	"    g_raiser.switch()\n" +
	"\n" +
	"except that this trick does not work for the\n" +
	"`greenlet.GreenletExit` exception, which would not propagate\n" +
	"from ``g_raiser`` to ``g``.\n"

func green_throw(ts *ThreadState, self Value, args *TupleObject) Value {
	typ := typeValue(greenletModuleStateOf(ts).greenletExit)
	var val, tb Value
	if !PyArg_ParseTuple(ts, args, "|OOO:throw", &typ, &val, &tb) {
		return NULL
	}
	if !greenlet_normalize(ts, &typ, &val, &tb) {
		return NULL
	}
	PyErr_Restore(ts, typ, val, tb)
	g := castGreenlet(self)
	var result Value
	if g.s.started && !g.s.active {
		/* dead greenlet: turn GreenletExit into a regular return */
		result = g_handle_exit(ts, NULL)
	}
	res, _ := g.g_switch(ts, result, nil, false)
	return single_result(res)
}

// greenlet_normalize makes the arguments of throw() the parts of an exception:
// C's PyErrPieces::normalize.
func greenlet_normalize(ts *ThreadState, typ, val, tb *Value) bool {
	// First, check the traceback argument, replacing None,
	// with NULL
	if !tb.IsNULL() && Is(*tb, Py_None) {
		*tb = NULL
	}
	if !tb.IsNULL() && !PyTraceBack_Check(*tb) {
		PyErr_SetString(ts, PyExc_TypeError, "throw() third argument must be a traceback object")
		return false
	}
	switch {
	case PyExceptionClass_Check(*typ):
		PyErr_NormalizeException(ts, typ, val, tb)
	case PyExceptionInstance_Check(*typ):
		/* Raising an instance. The value should be a dummy. */
		if !val.IsNULL() && !Is(*val, Py_None) {
			PyErr_SetString(ts, PyExc_TypeError, "instance exception may not have a separate value")
			return false
		}
		/* Normalize to raise <class>, <instance> */
		*val = *typ
		*typ = typeValue(Py_TYPE(*val))
	default:
		/* Not something you can raise. throw() fails. */
		PyErr_Format(ts, PyExc_TypeError, "exceptions must be classes, or instances, not %s", Py_TYPE(*typ).TpName)
		return false
	}
	return true
}

func green_bool(ts *ThreadState, self Value) int {
	if castGreenlet(self).s.active {
		return 1
	}
	return 0
}

func green_getdict(ts *ThreadState, self Value, closure any) Value {
	g := castGreenlet(self)
	if g.dict == nil {
		g.dict = asDict(PyDict_New())
	}
	return valueOf(g.dict)
}

func green_setdict(ts *ThreadState, self, val Value, closure any) int {
	if val.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "__dict__ may not be deleted")
		return -1
	}
	if !PyDict_Check(val) {
		PyErr_SetString(ts, PyExc_TypeError, "__dict__ must be a dictionary")
		return -1
	}
	castGreenlet(self).dict = asDict(val)
	return 0
}

func (g *PyGreenlet) notDead() bool { return g.s.active || !g.s.started }

func green_getdead(ts *ThreadState, self Value, closure any) Value {
	return PyBool_FromLong(!castGreenlet(self).notDead())
}

// green_get_stack_saved returns the size of the stack of a greenlet that waits.
func green_get_stack_saved(ts *ThreadState, self Value, closure any) Value {
	g := castGreenlet(self)
	if g.runsSomewhere() {
		return MakeInt(0)
	}
	return MakeInt(int64(g.s.regs.stackUsed))
}

func green_getrun(ts *ThreadState, self Value, closure any) Value {
	g := castGreenlet(self)
	if g.s.main {
		PyErr_SetString(ts, PyExc_AttributeError, "Main greenlets do not have a run attribute.")
		return NULL
	}
	if g.s.started || g.run.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "run")
		return NULL
	}
	return g.run
}

func green_setrun(ts *ThreadState, self, nrun Value, closure any) int {
	g := castGreenlet(self)
	if g.s.main {
		PyErr_SetString(ts, PyExc_AttributeError, "Main greenlets do not have a run attribute.")
		return -1
	}
	if g.s.started {
		PyErr_SetString(ts, PyExc_AttributeError, "run cannot be set after the start of the greenlet")
		return -1
	}
	g.run = nrun
	return 0
}

func green_getparent(ts *ThreadState, self Value, closure any) Value {
	if p := castGreenlet(self).parent; p != nil {
		return valueOf(p)
	}
	return Py_None
}

func green_setparent(ts *ThreadState, self, nparent Value, closure any) int {
	g := castGreenlet(self)
	if g.s.main {
		if nparent.IsNULL() {
			PyErr_SetString(ts, PyExc_AttributeError, "can't delete attribute")
		} else {
			PyErr_SetString(ts, PyExc_AttributeError, "cannot set the parent of a main greenlet")
		}
		return -1
	}
	if nparent.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "can't delete attribute")
		return -1
	}
	if !PyObject_TypeCheck(nparent, greenletModuleStateOf(ts).greenletType) {
		PyErr_Format(ts, PyExc_TypeError, "GreenletChecker: Expected any type of greenlet, not %s", Py_TYPE(nparent).TpName)
		return -1
	}
	parent := castGreenlet(nparent)
	for p := parent; p != nil; p = p.parent {
		if p == g {
			PyErr_SetString(ts, PyExc_ValueError, "cyclic parent chain")
			return -1
		}
	}
	thread := parent.lineageThread()
	if thread == nil {
		PyErr_SetString(ts, PyExc_ValueError, "parent must not be garbage collected")
		return -1
	}
	if g.s.started && g.s.thread != thread {
		PyErr_SetString(ts, PyExc_ValueError, "parent cannot be on a different thread")
		return -1
	}
	g.parent = parent
	return 0
}

func green_getcontext(ts *ThreadState, self Value, closure any) Value {
	g := castGreenlet(self)
	context := g.s.regs.context
	if g.runsSomewhere() {
		/* Currently running greenlet: context is stored in the thread state,
		   not the greenlet object. */
		if !g.isCurrent(ts) {
			PyErr_SetString(ts, PyExc_ValueError, "cannot get context of a greenlet that is running in a different thread")
			return NULL
		}
		context = ts.contextState.context
	}
	if context.IsNULL() {
		return Py_None
	}
	return context
}

func green_setcontext(ts *ThreadState, self, given Value, closure any) int {
	g := castGreenlet(self)
	if given.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "can't delete context attribute")
		return -1
	}
	if Is(given, Py_None) {
		/* "Empty context" is stored as NULL, not None. */
		given = NULL
	} else if !PyContext_CheckExact(given) {
		PyErr_SetString(ts, PyExc_TypeError, "greenlet context must be a contextvars.Context or None")
		return -1
	}
	if g.runsSomewhere() {
		if !g.isCurrent(ts) {
			PyErr_SetString(ts, PyExc_ValueError, "cannot set context of a greenlet that is running in a different thread")
			return -1
		}
		ts.contextState.context = given
		ts.contextState.contextVer++
		return 0
	}
	/* Greenlet is not running: just set context. Note that the
	   greenlet may be dead.*/
	g.s.regs.context = given
	return 0
}

func green_getframe(ts *ThreadState, self Value, closure any) Value {
	g := castGreenlet(self)
	if frame := _PyFrame_GetFirstComplete(g.s.regs.currentFrame); frame != nil {
		return valueOf(_PyFrame_GetFrameObject(frame))
	}
	return Py_None
}

func green_getstate(ts *ThreadState, self Value) Value {
	PyErr_Format(ts, PyExc_TypeError, "cannot serialize '%s' object", Py_TYPE(self).TpName)
	return NULL
}

func green_repr(ts *ThreadState, self Value) Value {
	g := castGreenlet(self)
	thread := unsafe.Pointer(g.s.thread)
	if g.inDeadThread() {
		thread = nil
	}
	if !g.notDead() {
		exited := ""
		if g.inDeadThread() {
			exited = "(thread exited) "
		}
		return PyUnicode_FromFormat(ts, "<%s object at %p (otid=%p) %sdead>", Py_TYPE(self).TpName, self, thread, exited)
	}
	state, active, started, main := "", "", " started", ""
	if g.isCurrent(ts) {
		state = " current"
	} else if g.s.started {
		state = " suspended"
	}
	if g.s.active {
		active = " active"
	}
	if !g.s.started {
		started = " pending"
	}
	if g.s.main {
		main = " main"
	}
	return PyUnicode_FromFormat(ts, "<%s object at %p (otid=%p)%s%s%s%s>", Py_TYPE(self).TpName, self, thread,
		state, active, started, main)
}

var greenletTypeSpec = PyType_Spec{
	name:           "greenlet.greenlet",
	basicsize:      40, // sizeof(PyGreenlet)
	flags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
	dictoffset:     24, // offsetof(PyGreenlet, dict)
	weaklistoffset: 16, // offsetof(PyGreenlet, weakreflist)
	slots: func(t *TypeObject) {
		t.TpRepr = green_repr
		t.OwnSlots().NbBool = green_bool
		t.TpDoc = "greenlet(run=None, parent=None) -> greenlet\n\n" +
			"Creates a new greenlet object (without running it).\n\n" +
			" - *run* -- The callable to invoke.\n" +
			" - *parent* -- The parent greenlet. The default is the current greenlet."
		t.TpMethods = []PyMethodDef{
			{MlName: "switch", MlMeth: methVarargsKw(green_switch), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: green_switch_doc},
			{MlName: "throw", MlMeth: methVarargs(green_throw), MlFlags: METH_VARARGS, MlDoc: green_throw_doc},
			{MlName: "__getstate__", MlMeth: methNoargs(green_getstate), MlFlags: METH_NOARGS},
		}
		t.TpGetset = []PyGetSetDef{
			{Name: "__dict__", Get: green_getdict, Set: green_setdict},
			{Name: "run", Get: green_getrun, Set: green_setrun},
			{Name: "parent", Get: green_getparent, Set: green_setparent},
			{Name: "gr_frame", Get: green_getframe},
			{Name: "gr_context", Get: green_getcontext, Set: green_setcontext},
			{Name: "dead", Get: green_getdead},
			{Name: "_stack_saved", Get: green_get_stack_saved},
		}
		t.TpInit = green_init
		t.TpNew = green_new
	},
	layout: layoutOfWeak(unsafe.Offsetof(PyGreenlet{}.dict),
		func(g *PyGreenlet) **weakrefList { return &g.weakreflist }),
}

// greenletUnswitchableSpec is UnswitchableGreenlet, for tests. orochi: its
// force_slp_switch_error ends the process in C. Here it is force_switch_error.
var greenletUnswitchableSpec = PyType_Spec{
	name:  "greenlet._greenlet.UnswitchableGreenlet",
	flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
	slots: func(t *TypeObject) {
		t.TpDoc = "Undocumented internal class for testing error conditions"
		t.TpGetset = []PyGetSetDef{
			greenletBrokenFlag("force_switch_error", func(b *greenletBroken) *bool { return &b.switchError }),
			greenletBrokenFlag("force_slp_switch_error", func(b *greenletBroken) *bool { return &b.slpSwitchError }),
		}
	},
}

func greenletBrokenFlag(name string, flag func(*greenletBroken) *bool) PyGetSetDef {
	return PyGetSetDef{
		Name: name,
		Get: func(ts *ThreadState, self Value, closure any) Value {
			return PyBool_FromLong(*flag(&castGreenlet(self).broken))
		},
		Set: func(ts *ThreadState, self, val Value, closure any) int {
			if val.IsNULL() {
				PyErr_SetString(ts, PyExc_AttributeError, "Cannot delete "+name)
				return -1
			}
			is_true := PyObject_IsTrue(ts, val)
			if is_true < 0 {
				return -1
			}
			*flag(&castGreenlet(self).broken) = is_true != 0
			return 0
		},
	}
}
