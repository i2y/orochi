// The reports that CPython's deallocators make about asynchronous objects
// that die unfinished: the parts of CPython 3.15.3's Objects/genobject.c
// (_PyGen_Finalize, async_gen_asend_finalize, async_gen_athrow_finalize) and
// Modules/_asynciomodule.c (TaskObj_finalize, FutureObj_finalize) that say
//
//	coroutine 'f' was never awaited
//	Task was destroyed but it is pending!
//	Future exception was never retrieved
//
// orochi: these objects are made and dropped by the million, and nearly all
// of them finish. A Go finalizer or cleanup for each costs more than a
// coroutine itself (finalize.go), so an object is tracked in two steps:
//
//   - A new object is young: a list holds it with an ordinary pointer. That
//     costs a store. A coroutine that its caller awaits at once is not even
//     listed (coroutineCreated), and a task leaves its list when it finishes
//     (unregister_task), as CPython's does. The list of the generators and
//     coroutines drops the finished ones each time it is full.
//   - A collection of Go's (gcSentinel tells of it) or gc.collect() ends the
//     youth of what is unfinished (demote). Only these few objects pay for
//     what notices their death.
//
// What notices the death of a generator, a coroutine or an awaitable of an
// async generator is a Go finalizer (registerFinalizer). Go never frees a
// cycle that contains an object with a finalizer, and a task that waits is
// always part of one: the future it waits for calls it back. So a task has no
// finalizer. When it is demoted, a record (taskReport) takes what the message
// shows, without the references that lead back to the task: names, the code
// and the position of the coroutine, but no locals. A weak pointer tells that
// Go freed the task, which shows it is dead even if it was part of a cycle,
// and the message is then made with a stand-in, a task built from the record.
// A step of the task, or another change that the message would show, makes it
// young again (task_touch), so that a record is never out of date.
//
// A future with an exception that nobody has retrieved is part of a cycle
// when a frame of the exception's traceback refers to it (`self.task =
// create_task(self.run())`), so it has a record too (futureReport), with a
// copy of the exception whose frames have no locals.
//
// At the finalization of the interpreter the objects that are still alive
// are finalized themselves (finalizeAsyncObjects).
//
// How this differs from CPython:
//   - A task whose coroutine waits inside a `try` or `with` (as asyncio.sleep()
//     and Queue.get() do) is reported at exit and not before: closing that
//     coroutine runs code, so it has a Go finalizer, and Go never frees the
//     cycle that it forms with the task (finalize.go).
//   - The message comes at the next collection, or at exit, and not when the
//     last reference goes. A coroutine that a statement makes and drops
//     (`f()` for `await f()`) is the exception: it is reported there, as
//     CPython does (coroutineDiscarded).
//   - context['task'], context['future'] and context['exception'], which a
//     handler of the event loop gets, are the stand-ins when a collection
//     found the object: another identity, frames without locals, no
//     callbacks (`cb=[...]`) and no context (get_context() is None). An
//     exception that something else kept alive is itself.

package vm

import (
	"reflect"
	"runtime"
	"slices"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// youngGen is a generator or coroutine that has not been through a
// collection, with its number in the order of creation
// (finalizerState.nextSeq).
type youngGen struct {
	gen *PyGenObject
	seq uint64
}

// youngAwaitable is an awaitable of an async generator (asend(), athrow(),
// aclose()) that has not been through a collection.
type youngAwaitable struct {
	o   *Object
	seq uint64
}

// futureRecordsMax is the number of the futures with exceptions nobody
// retrieved that keep a record. The record's copy of an exception shares its
// arguments and attributes, and one that leads back to the future keeps it
// alive: the limit bounds what such futures can hold. The oldest records go
// first, and with them the messages of their futures.
const futureRecordsMax = 256

// asyncReports is the state of an interpreter's tracked objects (interp.fin
// embeds it). The GIL guards it.
type asyncReports struct {
	// young holds the generators and coroutines, and awaitables the
	// awaitables of async generators; youngSpare is the memory of young
	// while it is empty.
	young      []youngGen
	youngSpare []youngGen
	awaitables []youngAwaitable
	// youngFutures are the futures and tasks with an exception that nobody
	// had retrieved when it was set.
	youngFutures []*FutureObj
	// futures are the ones that went through a collection.
	futures []futureRecord
	// unscheduled is the list of the tasks whose first step could not be
	// scheduled: they are pending, but asyncio.all_tasks() must not list
	// them.
	unscheduled asyncioTaskNode
	// coroSites is a cache of the call instructions that made coroutines, by
	// their index in the code. A collection empties it, so that it does not
	// keep a code object alive.
	coroSites [coroSitesLen]coroSite
	// sentinel is set while a gcSentinel waits for the next collection.
	sentinel bool
}

// futureRecord is a future with an unretrieved exception that went through a
// collection.
type futureRecord struct {
	wp     weak.Pointer[Object]
	report *futureReport
}

// gcSentinel is an object that nothing refers to: its Go finalizer runs
// after each collection of Go's.
type gcSentinel struct{ self *gcSentinel }

// armSentinel makes the next collection of Go's queue afterCollection.
func (fs *finalizerState) armSentinel(ts *ThreadState) {
	if fs.sentinel {
		return
	}
	fs.sentinel = true
	wi := interpreterWeakPointer(ts.interp)
	runtime.SetFinalizer(&gcSentinel{}, func(*gcSentinel) {
		if interp := wi.Value(); interp != nil {
			interp.fin.enqueue(interp, finQueued{collected: true})
		}
	})
}

// afterCollection runs, at a safe point, after a collection of Go's.
func (fs *finalizerState) afterCollection(ts *ThreadState) {
	fs.sentinel = false
	fs.queueDeadReports(ts)
	fs.demote(ts)
	waiting := len(fs.futures) > 0
	fs.forTaskLists(ts, func(head *asyncioTaskNode) {
		waiting = waiting || !asyncioLListEmpty(head)
	})
	if waiting {
		fs.armSentinel(ts)
	}
}

/* ----- generators, coroutines and the awaitables of async generators */

// trackYoung lists gen, a new generator or coroutine.
func (fs *finalizerState) trackYoung(ts *ThreadState, gen *PyGenObject) {
	fs.nextSeq++
	n := len(fs.young)
	if n > 0 && fs.young[n-1].gen.giFrameState == FRAME_CLEARED {
		// The one before it has finished, as in a loop that runs one after
		// the other.
		fs.young[n-1] = youngGen{gen: gen, seq: fs.nextSeq}
		return
	}
	if n == cap(fs.young) {
		fs.growYoung(ts)
	}
	fs.young = append(fs.young, youngGen{gen: gen, seq: fs.nextSeq})
}

// growYoung makes room in the full list fs.young: it drops what needs no
// finalizer any more, and doubles the list when that leaves it more than
// half full, so a generator is looked at a constant number of times.
func (fs *finalizerState) growYoung(ts *ThreadState) {
	fs.armSentinel(ts)
	if fs.young == nil {
		if fs.youngSpare == nil {
			fs.youngSpare = make([]youngGen, 0, 64)
		}
		fs.young, fs.youngSpare = fs.youngSpare, nil
		return
	}
	live := fs.young[:0]
	for _, y := range fs.young {
		if genNeedsFinalizer(y.gen) {
			live = append(live, y)
		}
	}
	clear(fs.young[len(live):])
	fs.young = live
	if len(live) > cap(live)/2 {
		fs.young = append(make([]youngGen, 0, 2*cap(live)), live...)
	}
}

// genNeedsFinalizer reports whether finalizing gen, a generator or a
// coroutine, as it is now can have an effect that a program sees.
func genNeedsFinalizer(gen *PyGenObject) bool {
	switch gen.giFrameState {
	case FRAME_CLEARED:
		return false
	case FRAME_CREATED:
		if gen.ObType == &PyCoro_Type {
			return true
		}
	}
	return codeGenFinalizable(_PyGen_GetCode(gen))
}

// trackAwaitable tracks o, an awaitable of an async generator that a method
// returns, for the warning that it was never awaited, unless the caller
// awaits it at once.
func trackAwaitable(ts *ThreadState, o Value) Value {
	if o.IsNULL() || awaitedAtOnce(ts) {
		return o
	}
	fs := &ts.interp.fin
	fs.armSentinel(ts)
	if n := len(fs.awaitables); n > 0 && n == cap(fs.awaitables) {
		live := slices.DeleteFunc(fs.awaitables, func(y youngAwaitable) bool { return !awaitableNeedsFinalizer(y.o) })
		if len(live) > cap(live)/2 {
			live = slices.Grow(live, cap(live))
		}
		fs.awaitables = live
	}
	fs.nextSeq++
	fs.awaitables = append(fs.awaitables, youngAwaitable{o: o.O, seq: fs.nextSeq})
	return o
}

// awaitableNeedsFinalizer reports whether o, an awaitable of an async
// generator, has not been awaited.
func awaitableNeedsFinalizer(o *Object) bool {
	if o.ObType == &_PyAsyncGenASend_Type {
		return cast[PyAsyncGenASend](o).agsState == AWAITABLE_STATE_INIT
	}
	return cast[PyAsyncGenAThrow](o).agtState == AWAITABLE_STATE_INIT
}

// coroutineCreated tracks gen, a new coroutine of a call of fn that has
// something to finalize or that its caller does not await at once
// (awaitedAtOnce).
func coroutineCreated(ts *ThreadState, gen *PyGenObject, fn *PyFunctionObject) {
	fs := &ts.interp.fin
	if frame := ts.currentFrame; frame != nil {
		code := _PyFrame_GetCode(frame)
		if pc := uint(frame.instrPtr); pc < uint(len(code.code)) {
			in := &code.code[pc]
			// A call that stores into a variable is no expression statement.
			if int(in.A) >= code.coNlocalsplus {
				site := &fs.coroSites[pc%coroSitesLen]
				if (site.in != in || site.unused) && coroutineDiscarded(frame, code, int(pc), site, fn) {
					// CPython's POP_TOP drops the only reference.
					finalizeObject(ts, valueOf(gen))
					return
				}
			}
		}
	}
	if n := len(fs.young); n > 0 && fs.young[n-1].gen.giFrameState == FRAME_CLEARED {
		// As in trackYoung.
		fs.nextSeq++
		fs.young[n-1] = youngGen{gen: gen, seq: fs.nextSeq}
		return
	}
	fs.trackYoung(ts, gen)
}

// awaitedAtOnce reports whether the instruction after the call that the
// current frame runs awaits its result.
func awaitedAtOnce(ts *ThreadState) bool {
	frame := ts.currentFrame
	if frame == nil {
		return false
	}
	instrs := _PyFrame_GetCode(frame).code
	next := frame.instrPtr + 1
	return uint(next) < uint(len(instrs)) && instrs[next].Op == bytecode.OpGetAwaitable
}

// coroSite is a call instruction that made a coroutine, with whether its
// result is unused (callResultUnused).
type coroSite struct {
	in     *bytecode.Instr
	unused bool
}

// coroSitesLen is the number of entries of asyncReports.coroSites, a power
// of two.
const coroSitesLen = 64

// coroutineDiscarded reports whether the instruction at pc of code, which
// frame runs, is a call of fn whose result nothing uses, an expression
// statement. site is its entry of coroSites.
func coroutineDiscarded(frame *_PyInterpreterFrame, code *PyCodeObject, pc int, site *coroSite, fn *PyFunctionObject) bool {
	in := &code.code[pc]
	if site.in != in {
		*site = coroSite{in: in, unused: callResultUnused(code, pc)}
	}
	if !site.unused {
		return false
	}
	// The call may be one of C code that called fn and kept the coroutine.
	callable := frame.localsplus[in.B]
	if callable.IsNULL() {
		return false
	}
	if Py_IS_TYPE(callable, &PyMethod_Type) {
		callable = asMethod(callable).imFunc
	}
	return Is(callable, valueOf(fn))
}

// callResultUnused reports whether the instruction of code at pc is a call
// whose result is never read.
func callResultUnused(code *PyCodeObject, pc int) bool {
	if code.coAOT != nil {
		// The registers of a compiled function are not in its frame.
		return false
	}
	in := &code.code[pc]
	switch in.Op {
	case bytecode.OpCall, bytecode.OpCallPySimple, bytecode.OpCallKw, bytecode.OpCallEx:
		return registerUnused(code, pc+1, in.A)
	}
	return false
}

// registerUnused reports whether the value that reg, a temporary register
// of code, holds before the instruction at pc is never read. It follows the
// code until every path writes the register or ends, and gives up (false)
// after a number of instructions.
func registerUnused(code *PyCodeObject, pc int, reg int32) bool {
	if int(reg) < code.coNlocalsplus {
		return false
	}
	var pathBuf [16]int
	var readBuf, writeBuf [8]int32
	paths := append(pathBuf[:0], pc)
	for steps := 0; len(paths) > 0; steps++ {
		pc = paths[len(paths)-1]
		paths = paths[:len(paths)-1]
		if steps == 256 || uint(pc) >= uint(len(code.code)) {
			return false
		}
		in := &code.code[pc]
		if int(in.Op) >= bytecode.OpCount {
			return false // an instrumented instruction (monitoring.go)
		}
		read, write := bytecode.AppendRegEffects(readBuf[:0], writeBuf[:0], *in)
		if slices.Contains(read, reg) {
			return false
		}
		if slices.Contains(write, reg) {
			continue
		}
		target, fall := bytecode.ControlFlow(in)
		if target >= 0 {
			paths = append(paths, target)
		}
		if fall {
			paths = append(paths, pc+1)
		}
	}
	return true
}

/* ----- tasks */

// forTaskLists calls f with the list heads of the pending tasks of ts's
// interpreter.
func (fs *finalizerState) forTaskLists(ts *ThreadState, f func(head *asyncioTaskNode)) {
	if fs.unscheduled.next != nil {
		f(&fs.unscheduled)
	}
	if ts.interp.asyncioTasksHead.next != nil {
		f(&ts.interp.asyncioTasksHead)
	}
	for t := ts.interp.threads.head; t != nil; t = t.next {
		if t.asyncioTasksHead.next != nil {
			f(&t.asyncioTasksHead)
		}
	}
}

// taskReport is what the message about a pending task that died shows.
type taskReport struct {
	typ              *TypeObject
	name             Value
	cancelsRequested int
	sourceTb         Value
	loop             weak.Pointer[Object]
	coro             coroReport

	// The future or task that the task waits for: its type, or nil, where
	// it was made in debug mode, and its own report when it is a task.
	waiterType     *TypeObject
	waiterSourceTb Value
	waiterTask     *taskReport
}

// coroReport is what a message shows of a task's coroutine. typ is nil when
// it is neither a coroutine nor a generator.
type coroReport struct {
	typ            *TypeObject
	name, qualname Value
	code           *PyCodeObject
	instrPtr       int
	finished       bool
}

func (r *coroReport) take(coro Value) {
	*r = coroReport{}
	if coro.IsNULL() || !PyCoro_CheckExact(coro) && !PyGen_CheckExact(coro) {
		return
	}
	gen := _PyGen_CAST(coro)
	*r = coroReport{typ: Py_TYPE(coro), name: gen.giName, qualname: gen.giQualname, code: _PyGen_GetCode(gen),
		instrPtr: gen.giIframe.instrPtr, finished: FRAME_STATE_FINISHED(gen.giFrameState)}
}

// standIn returns a coroutine that shows what r has. Its state is that of a
// running one, so that it can be neither resumed nor closed.
func (r *coroReport) standIn(ts *ThreadState) Value {
	if r.typ == nil {
		return NULL
	}
	gen := &PyGenObject{Object: Object{ObType: r.typ}, giName: r.name, giQualname: r.qualname}
	frame := &gen.giIframe
	frame.fExecutable = r.code.value()
	if r.finished {
		gen.giFrameState = FRAME_CLEARED
		return valueOf(gen)
	}
	frame.localsplus = make([]Value, _PyFrame_NumSlotsForCodeObject(r.code))
	frame.fGlobals = asDict(PyDict_New())
	frame.fBuiltins = ts.interp.builtins
	frame.instrPtr = r.instrPtr
	frame.owner = FRAME_OWNED_BY_GENERATOR
	frame.gen = gen
	gen.giFrameState = FRAME_EXECUTING
	return valueOf(gen)
}

// reportType returns the type of the stand-in of an object of type t, a
// subclass of base: t, unless it has a repr of its own, which may need
// attributes that a stand-in does not have, or a `__del__`.
func reportType(t, base *TypeObject) *TypeObject {
	if isFunc(t.TpRepr, base.TpRepr) && isFunc(t.TpFinalize, base.TpFinalize) {
		return t
	}
	return base
}

// task_touch makes task, which is about to change in a way that its report
// shows, young again.
func task_touch(task *TaskObj) {
	if node := task.TaskNode; node != nil && node.young == nil {
		node.young = valueOf(task).O
	}
}

// taskRunning reports whether a thread of ts's interpreter runs a step of
// task: its report would be out of date when the step ends.
func taskRunning(ts *ThreadState, task *TaskObj) bool {
	self := valueOf(task)
	for t := ts.interp.threads.head; t != nil; t = t.next {
		if Is(t.asyncioRunningTask, self) {
			return true
		}
	}
	coro := task.TaskCoro
	return !coro.IsNULL() && (PyCoro_CheckExact(coro) || PyGen_CheckExact(coro)) &&
		_PyGen_CAST(coro).giFrameState == FRAME_EXECUTING
}

// demoteTask ends the youth of the task of node.
func (fs *finalizerState) demoteTask(ts *ThreadState, state *asyncio_state, node *asyncioTaskNode) {
	task := castTask(objectValue(node.young))
	if taskRunning(ts, task) {
		return
	}
	dropStartedFinalizer(task.TaskCoro)
	node.takeReport(state, task)
	node.task = weak.Make(node.young)
	node.young = nil
}

// dropStartedFinalizer takes the Go finalizer off coro, the coroutine of a
// task, when registerYoung gave it one only because it had not started, and it
// has now. The task waits, so coro is part of a cycle, which Go would never
// free.
func dropStartedFinalizer(coro Value) {
	if coro.IsNULL() || !PyCoro_CheckExact(coro) {
		return
	}
	gen := _PyGen_CAST(coro)
	if gen.giHooksInited && !genNeedsFinalizer(gen) {
		gen.giHooksInited = false
		runtime.SetFinalizer(coro.O, nil)
	}
}

// takeReport fills the report of node's task, or drops it when the task's
// death is not to be reported.
func (node *asyncioTaskNode) takeReport(state *asyncio_state, task *TaskObj) {
	t := Py_TYPE(valueOf(task))
	if !task.TaskLogDestroyPending || !isFunc(t.TpFinalize, TaskObj_finalize) {
		// A class with a `__del__` has a finalizer of its own, which does
		// not call TaskObj_finalize.
		node.report = nil
		return
	}
	if node.report == nil {
		node.report = &taskReport{}
	}
	r := node.report
	*r = taskReport{typ: reportType(t, state.TaskType), name: task.TaskName,
		cancelsRequested: task.TaskNumCancelsRequested, sourceTb: task.FutSourceTb, loop: weak.Make(task.FutLoop.O)}
	r.coro.take(task.TaskCoro)
	waiter := task.TaskFutWaiter
	if waiter.IsNULL() {
		return
	}
	if !TaskOrFuture_Check(state, waiter) {
		r.waiterType = state.FutureType
		return
	}
	fut := castFuture(waiter)
	if fut.FutState != STATE_PENDING {
		return
	}
	r.waiterSourceTb = fut.FutSourceTb
	if !Task_Check(state, waiter) {
		r.waiterType = reportType(Py_TYPE(waiter), state.FutureType)
		return
	}
	r.waiterType = reportType(Py_TYPE(waiter), state.TaskType)
	other := castTask(waiter)
	if other.TaskNode != nil && other != task {
		if other.TaskNode.report == nil {
			// It is filled when that task is demoted; until then this shows
			// what it is now.
			other.TaskNode.takeReport(state, other)
		}
		r.waiterTask = other.TaskNode.report
	}
}

// standIn returns a pending task that shows what r has. depth bounds the
// chain of tasks that wait for each other.
func (r *taskReport) standIn(ts *ThreadState, state *asyncio_state, depth int) *TaskObj {
	obj := PyType_GenericAlloc(ts, r.typ, 0)
	if obj.IsNULL() {
		return nil
	}
	task := castTask(obj)
	task.FutLoop = loopOrStandIn(ts, r.loop)
	if task.FutLoop.IsNULL() {
		return nil
	}
	task.FutIsTask = true
	task.FutSourceTb = r.sourceTb
	task.TaskName = r.name
	task.TaskNumCancelsRequested = r.cancelsRequested
	task.TaskCoro = r.coro.standIn(ts)
	if r.waiterType == nil {
		return task
	}
	var waiter *FutureObj
	if r.waiterTask != nil && depth > 0 {
		other := r.waiterTask.standIn(ts, state, depth-1)
		if other == nil {
			return nil
		}
		waiter = taskAsFuture(other)
	} else {
		w := PyType_GenericAlloc(ts, r.waiterType, 0)
		if w.IsNULL() {
			return nil
		}
		waiter = castFuture(w)
		waiter.FutLoop = task.FutLoop
		waiter.FutSourceTb = r.waiterSourceTb
	}
	waiter.FutCallback0 = PyCFunction_NewEx(&TaskWakeupDef, obj, NULL)
	waiter.FutContext0 = Py_None
	task.TaskFutWaiter = valueOf(waiter)
	return task
}

// loopOrStandIn returns the event loop that wp points to. When it died with
// its tasks, it returns a closed loop that only reports, as
// BaseEventLoop.default_exception_handler does.
func loopOrStandIn(ts *ThreadState, wp weak.Pointer[Object]) Value {
	if o := wp.Value(); o != nil {
		return objectValue(o)
	}
	module := PyImport_ImportModule(ts, "asyncio.base_events")
	if module.IsNULL() {
		return NULL
	}
	cls := PyObject_GetAttrString(ts, module, "BaseEventLoop")
	if cls.IsNULL() || !PyType_Check(cls) {
		return NULL
	}
	loop := PyType_GenericAlloc(ts, asType(cls), 0)
	if loop.IsNULL() {
		return NULL
	}
	for _, attr := range []struct {
		name  string
		value Value
	}{
		{"_closed", Py_True}, {"_debug", Py_False}, {"_thread_id", Py_None},
		{"_exception_handler", Py_None}, {"_current_handle", Py_None},
	} {
		if PyObject_SetAttrString(ts, loop, attr.name, attr.value) < 0 {
			return NULL
		}
	}
	return loop
}

/* ----- futures with an exception that nobody retrieved */

// futureExceptionSet tracks fut, whose exception has just been set.
func futureExceptionSet(ts *ThreadState, fut *FutureObj) {
	fut.FutLogTb = true
	fs := &ts.interp.fin
	fs.armSentinel(ts)
	if n := len(fs.youngFutures); n == cap(fs.youngFutures) && n > 0 {
		live := fs.youngFutures[:0]
		for _, f := range fs.youngFutures {
			if f.FutLogTb {
				live = append(live, f)
			}
		}
		clear(fs.youngFutures[len(live):])
		fs.youngFutures = live
		if len(live) > cap(live)/2 {
			fs.youngFutures = append(make([]*FutureObj, 0, 2*cap(live)), live...)
		}
	}
	fs.youngFutures = append(fs.youngFutures, fut)
}

// futureExceptionRetrieved is called when the exception of fut, if it has
// one, needs no report any more.
func futureExceptionRetrieved(ts *ThreadState, fut *FutureObj) {
	fut.FutLogTb = false
	if fut.FutRecorded {
		fut.FutRecorded = false
		fs := &ts.interp.fin
		for i := range fs.futures {
			if fs.futures[i].wp.Value() == valueOf(fut).O {
				fs.futures = append(fs.futures[:i], fs.futures[i+1:]...)
				clear(fs.futures[len(fs.futures) : len(fs.futures)+1])
				break
			}
		}
	}
}

// futureReport is what the message about an unretrieved exception shows.
type futureReport struct {
	typ       *TypeObject
	typeName  string
	exception Value
	// original is the exception that exception is a copy of. The message has
	// it when something else kept it alive.
	original weak.Pointer[Object]
	sourceTb Value
	loop     weak.Pointer[Object]
	// name and coro are those of a task.
	name Value
	coro coroReport
}

func takeFutureReport(ts *ThreadState, state *asyncio_state, fut *FutureObj) *futureReport {
	t := Py_TYPE(valueOf(fut))
	r := &futureReport{typeName: _PyType_Name(t), sourceTb: fut.FutSourceTb,
		loop: weak.Make(fut.FutLoop.O), original: weak.Make(fut.FutException.O)}
	if Task_Check(state, valueOf(fut)) {
		task := castTask(valueOf(fut))
		r.typ = reportType(t, state.TaskType)
		r.name = task.TaskName
		r.coro.take(task.TaskCoro)
	} else {
		r.typ = reportType(t, state.FutureType)
	}
	c := excCopier{done: map[*Object]Value{}, globals: map[*DictObject]*DictObject{}}
	r.exception = c.copy(ts, fut.FutException)
	if r.exception.IsNULL() {
		PyErr_Clear(ts)
		return nil
	}
	return r
}

// report makes the message of r, as FutureObj_finalize does.
func (r *futureReport) report(ts *ThreadState) {
	obj := PyType_GenericAlloc(ts, r.typ, 0)
	if obj.IsNULL() {
		PyErr_Clear(ts)
		return
	}
	fut := castFuture(obj)
	fut.FutLoop = loopOrStandIn(ts, r.loop)
	if fut.FutLoop.IsNULL() {
		PyErr_Clear(ts)
		return
	}
	fut.FutState = STATE_FINISHED
	fut.FutException = r.exception
	if o := r.original.Value(); o != nil {
		fut.FutException = objectValue(o)
	}
	fut.FutSourceTb = r.sourceTb
	fut.FutLogTb = true
	if !r.name.IsNULL() {
		task := castTask(obj)
		task.FutIsTask = true
		task.TaskName = r.name
		task.TaskCoro = r.coro.standIn(ts)
	}
	future_report_exception(ts, fut, r.typeName)
}

/* ----- a copy of an exception that does not lead back to its frames */

// excCopier copies an exception with the exceptions it refers to. The
// tracebacks of the copies have frames with the code and the line of the
// original ones, but no locals.
type excCopier struct {
	done    map[*Object]Value
	globals map[*DictObject]*DictObject
	depth   int
}

// excCopyDepth bounds the chain of causes, contexts and groups copied.
const excCopyDepth = 100

func (c *excCopier) copy(ts *ThreadState, exc Value) Value {
	if exc.IsNULL() || !PyExceptionInstance_Check(exc) {
		return exc
	}
	if v, ok := c.done[exc.O]; ok {
		return v
	}
	if c.depth >= excCopyDepth {
		return NULL
	}
	if Py_TYPE(exc).TpFinalize != nil {
		// A copy would run the `__del__` of its class.
		return NULL
	}
	c.depth++
	defer func() { c.depth-- }()
	v := PyType_GenericAlloc(ts, Py_TYPE(exc), 0)
	if v.IsNULL() {
		return NULL
	}
	c.done[exc.O] = v
	src, dst := asBaseException(exc), asBaseException(v)
	if copyExceptionFields(ts, v, exc) < 0 {
		return NULL
	}
	dst.args = c.copyArgs(ts, src.args)
	dst.cause = c.copy(ts, src.cause)
	dst.context = c.copy(ts, src.context)
	dst.traceback = NULL
	if !src.traceback.IsNULL() && PyTraceBack_Check(src.traceback) {
		dst.traceback = c.copyTraceback(ts, asTraceback(src.traceback))
	}
	if PyObject_TypeCheck(exc, PyExc_BaseExceptionGroup) {
		g := cast[PyBaseExceptionGroupObject](v.O)
		if !g.excs.IsNULL() && PyTuple_Check(g.excs) {
			g.excs = c.copyArgs(ts, asTuple(g.excs)).value()
		}
	}
	return v
}

// copyExceptionFields copies the fields of the struct of the exception src,
// its attributes and its slots to dst, a new exception of the same class.
func copyExceptionFields(ts *ThreadState, dst, src Value) int {
	t := Py_TYPE(src)
	solid := t
	for solid.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 && solid.TpBase != nil {
		solid = solid.TpBase
	}
	goType := solid.layout.goType
	head := *dst.O
	reflect.NewAt(goType, unsafe.Pointer(dst.O)).Elem().Set(reflect.NewAt(goType, unsafe.Pointer(src.O)).Elem())
	*dst.O = head
	asBaseException(dst).dict = nil
	if PyObject_TypeCheck(src, PyExc_AttributeError) {
		// The object without the attribute is often the one that made the
		// task.
		cast[PyAttributeErrorObject](dst.O).obj = NULL
	}
	if l := t.layout; l.extOffset != 0 && l.nslots != 0 {
		copy(instExtOf(dst, l).slots, instExtOf(src, l).slots)
	}
	from := PyObject_GenericGetDict(ts, src, nil)
	to := PyObject_GenericGetDict(ts, dst, nil)
	if from.IsNULL() || to.IsNULL() {
		return -1
	}
	return PyDict_Update(ts, to, from)
}

// copyArgs returns args with copies of the exceptions in it and in its lists
// and tuples (the arguments of an ExceptionGroup).
func (c *excCopier) copyArgs(ts *ThreadState, args *TupleObject) *TupleObject {
	if args == nil {
		return nil
	}
	items := append([]Value(nil), args.ObItem...)
	for i, item := range items {
		switch {
		case item.IsNULL():
		case PyExceptionInstance_Check(item):
			items[i] = c.copyOr(ts, item)
		case PyList_CheckExact(item):
			list := append([]Value(nil), asList(item).ObItem...)
			for j := range list {
				list[j] = c.copyOr(ts, list[j])
			}
			items[i] = listFromSlice(list).value()
		case PyTuple_CheckExact(item):
			tuple := append([]Value(nil), asTuple(item).ObItem...)
			for j := range tuple {
				tuple[j] = c.copyOr(ts, tuple[j])
			}
			items[i] = tupleFromSlice(tuple).value()
		}
	}
	return tupleFromSlice(items)
}

// copyOr returns the copy of v, or v when it is no exception, or None for an
// exception that cannot be copied.
func (c *excCopier) copyOr(ts *ThreadState, v Value) Value {
	r := c.copy(ts, v)
	if r.IsNULL() {
		PyErr_Clear(ts)
		return Py_None
	}
	return r
}

func (c *excCopier) copyTraceback(ts *ThreadState, tb *PyTracebackObject) Value {
	var first, last *PyTracebackObject
	for ; tb != nil; tb = tb.tbNext {
		code := _PyFrame_GetCode(tb.tbFrame.fFrame)
		frame := PyFrame_New(ts, code, c.copyGlobals(ts, tb.tbFrame.fFrame.fGlobals), NULL)
		if frame == nil {
			PyErr_Clear(ts)
			break
		}
		frame.fFrame.instrPtr = tb.tbFrame.fFrame.instrPtr
		entry := &PyTracebackObject{Object: Object{ObType: &PyTraceBack_Type}, tbFrame: frame, tbLasti: tb.tbLasti, tbLineno: tb.tbLineno}
		if first == nil {
			first = entry
		} else {
			last.tbNext = entry
		}
		last = entry
	}
	if first == nil {
		return NULL
	}
	return valueOf(first)
}

// copyGlobals returns a dict with the globals that finding a line of source
// needs (linecache.lazycache).
func (c *excCopier) copyGlobals(ts *ThreadState, globals *DictObject) *DictObject {
	if d, ok := c.globals[globals]; ok {
		return d
	}
	d := PyDict_New()
	c.globals[globals] = asDict(d)
	if globals == nil {
		return asDict(d)
	}
	for _, name := range []string{"__name__", "__file__", "__loader__", "__spec__"} {
		if v := PyDict_GetItemString(ts, globals.value(), name); !v.IsNULL() {
			PyDict_SetItemString(ts, d, name, v)
		}
	}
	return asDict(d)
}

/* ----- the end of youth, and of the objects */

// demote ends the youth of the tracked objects of ts's interpreter, before or
// after a collection. The next collection finds the dead among them.
func (fs *finalizerState) demote(ts *ThreadState) {
	clear(fs.coroSites[:])
	fs.registerYoung(ts, true)

	for i, fut := range fs.youngFutures {
		fs.youngFutures[i] = nil
		self := valueOf(fut)
		if !fut.FutLogTb || fut.FutRecorded || !futureReportsItself(self) {
			continue
		}
		report := takeFutureReport(ts, get_asyncio_state_by_def(ts, self), fut)
		if report == nil {
			continue
		}
		fut.FutRecorded = true
		fs.futures = append(fs.futures, futureRecord{wp: weak.Make(self.O), report: report})
	}
	fs.youngFutures = fs.youngFutures[:0]
	if n := len(fs.futures) - futureRecordsMax; n > 0 {
		fs.futures = append([]futureRecord(nil), fs.futures[n:]...)
	}

	fs.forTaskLists(ts, func(head *asyncioTaskNode) {
		for node := head.next; node != head; node = node.next {
			if node.young != nil {
				fs.demoteTask(ts, get_asyncio_state_by_def(ts, objectValue(node.young)), node)
			}
		}
	})
}

// registerYoung registers the generators, coroutines and awaitables that are
// young and need a finalizer, and empties their lists.
func (fs *finalizerState) registerYoung(ts *ThreadState, goFinalizer bool) {
	for _, y := range fs.young {
		if genNeedsFinalizer(y.gen) {
			fs.register(ts, valueOf(y.gen), finOther, goFinalizer, y.seq)
			// For a generator or coroutine, which has no hooks: it has a
			// Go finalizer (dropStartedFinalizer).
			y.gen.giHooksInited = goFinalizer
		}
	}
	if fs.young != nil {
		clear(fs.young)
		fs.young, fs.youngSpare = nil, fs.young[:0]
	}
	for _, y := range fs.awaitables {
		if awaitableNeedsFinalizer(y.o) {
			fs.register(ts, objectValue(y.o), finOther, goFinalizer, y.seq)
		}
	}
	clear(fs.awaitables)
	fs.awaitables = fs.awaitables[:0]
}

// futureReportsItself reports whether the finalizer of fut's type is one of
// the two that report its exception.
func futureReportsItself(fut Value) bool {
	f := Py_TYPE(fut).TpFinalize
	return isFunc(f, FutureObj_finalize) || isFunc(f, TaskObj_finalize)
}

// queueDeadReports queues the messages about the tasks and futures that Go
// has freed.
func (fs *finalizerState) queueDeadReports(ts *ThreadState) {
	fs.forTaskLists(ts, func(head *asyncioTaskNode) {
		for node := head.next; node != head; {
			next := node.next
			if node.object() == nil {
				asyncioLListRemove(node)
				if r := node.report; r != nil {
					fs.enqueue(ts.interp, finQueued{action: r.report})
				}
			}
			node = next
		}
	})
	live := fs.futures[:0]
	for _, f := range fs.futures {
		if f.wp.Value() != nil {
			live = append(live, f)
		} else {
			fs.enqueue(ts.interp, finQueued{action: f.report.report})
		}
	}
	clear(fs.futures[len(live):])
	fs.futures = live
}

// report makes the message of r, as TaskObj_finalize does.
func (r *taskReport) report(ts *ThreadState) {
	state := get_asyncio_state(ts, asyncioModuleOfType(r.typ))
	task := r.standIn(ts, state, 8)
	if task == nil {
		PyErr_Clear(ts)
		return
	}
	task.TaskLogDestroyPending = true
	TaskObj_finalize(ts, valueOf(task))
}

// finalizeAsyncObjects finalizes the tracked objects of ts's interpreter
// that are alive at its finalization: the tasks and futures now, and the
// generators, coroutines and awaitables with the other registered objects
// (finalizeLiveObjects), which this adds them to.
func (fs *finalizerState) finalizeAsyncObjects(ts *ThreadState) {
	fs.queueDeadReports(ts)
	runPendingFinalizers(ts)

	var live []Value
	fs.forTaskLists(ts, func(head *asyncioTaskNode) {
		for node := head.next; node != head; {
			next := node.next
			if o := node.object(); o != nil {
				live = append(live, objectValue(o))
				castTask(objectValue(o)).TaskNode = nil
			}
			asyncioLListRemove(node)
			node = next
		}
	})
	for _, f := range fs.futures {
		if o := f.wp.Value(); o != nil {
			live = append(live, objectValue(o))
		}
	}
	fs.futures = nil
	for _, f := range fs.youngFutures {
		live = append(live, valueOf(f))
	}
	fs.youngFutures = nil
	for _, v := range live {
		// A class with a `__del__` is registered itself.
		if futureReportsItself(v) {
			finalizeObject(ts, v)
		}
	}

	fs.registerYoung(ts, false)
}
