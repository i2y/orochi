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
// What notices the death of a generator, of a coroutine that has started or
// of an awaitable of an async generator is a Go finalizer
// (registerFinalizer). Go never frees a cycle that contains an object with a
// finalizer. A coroutine that nobody awaits is often part of one (`self.c =
// self.run()`), so one that has not started has no finalizer but a weak
// pointer and a record (coroRecord) of what the warning shows. Its state says
// so (FRAME_CREATED_RECORDED), and whatever starts or closes it drops the
// record.
//
// A task that waits is always part of a cycle: the future it waits for calls
// it back. So a task has no finalizer, and the coroutines that it runs have
// one only while they wait where closing them runs code of the program
// (settleCoroutines). When a task is demoted, a record (taskReport) takes what
// the message shows, without the references that lead back to the task: names,
// the code and the position of the coroutine, but no locals. A weak pointer
// tells that Go freed the task, which shows it is dead even if it was part of
// a cycle, and the message is then made with a stand-in, a task built from the
// record.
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
//   - A task that waits inside a `try` or `with` of the program is reported at
//     exit and not before, and its memory stays until then: closing its
//     coroutine runs the handler, so the coroutine has a Go finalizer, and Go
//     never frees the cycle that it forms with the task (finalize.go). The
//     handlers of asyncio's own waits (asyncioWaits) are no such code.
//   - The message comes at the next collection, or at exit, and not when the
//     last reference goes. A coroutine that a statement makes and drops
//     (`f()` for `await f()`) is the exception: it is reported there, as
//     CPython does (coroutineDiscarded).
//   - The source of the warning about a coroutine that a collection found
//     (warnings.catch_warnings(record=True)) is a closed coroutine that stands
//     in for it.
//   - context['task'], context['future'] and context['exception'], which a
//     handler of the event loop gets, are the stand-ins when a collection
//     found the object: another identity, frames without locals, no
//     callbacks (`cb=[...]`) and no context (get_context() is None). An
//     exception that something else kept alive is itself.

package vm

import (
	"reflect"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strings"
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

// futureReportsMax is the number of the futures with exceptions nobody
// retrieved that keep a report although a collection found them alive. The
// report's copy of an exception shares its arguments and attributes, and one
// that leads back to the future keeps it alive: the limit bounds what such
// futures can hold. The oldest reports go first; their futures are still
// reported at exit.
const futureReportsMax = 256

// youngSpareMax is the capacity up to which the memory of a list of young
// objects is kept for the next ones.
const youngSpareMax = 4096

// asyncReports is the state of an interpreter's tracked objects (interp.fin
// embeds it). The GIL guards it.
type asyncReports struct {
	// young holds the generators, coroutines and async generators, and
	// awaitables the awaitables of async generators; youngSpare is the memory
	// of young while it is empty.
	young      []youngGen
	youngSpare []youngGen
	awaitables []youngAwaitable
	// youngFutures are the futures and tasks with an exception that nobody
	// had retrieved when it was set.
	youngFutures []*FutureObj
	// futures are the ones that went through a collection, oldest first.
	futures []*futureRecord
	// coros are the coroutines that have not started and went through a
	// collection. Their state is FRAME_CREATED_RECORDED.
	coros map[weak.Pointer[Object]]*coroRecord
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
	// demoted is the last demotion, by which afterCollection decides about the next.
	demoted struct {
		// tasks is the number of the tasks that it saw, and alive that of the
		// tasks, coroutines and futures which the demotion before it had seen, too,
		// and which were alive. The others are what nextSeq, allocatedBytes, liveHeap
		// and goCollections.begun were.
		tasks, alive                int
		seq, allocated, live, begun uint64
	}
}

// coroRecord is what the warning about a coroutine that was never awaited
// shows. It does not refer to the arguments of the coroutine.
type coroRecord struct {
	seq    uint64
	coro   coroReport
	origin Value
	// addr is the address of the coroutine, which its repr() shows.
	addr uintptr
}

// futureRecord is a future with an unretrieved exception that went through a
// collection. report is nil when the future is reported at exit only: its
// exception cannot be copied, or too many futures have one
// (futureReportsMax).
type futureRecord struct {
	wp     weak.Pointer[Object]
	report *futureReport
	// seq is its number in the order of creation, counted when a
	// collection first found it.
	seq uint64
	// retrieved is set when the future needs no report any more.
	retrieved bool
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
		run_guard_of(wi, func() {
			if interp := wi.Value(); interp != nil {
				interp.fin.enqueue(interp, finQueued{collected: true})
			}
		})
	})
}

// afterCollection runs, at a safe point, after a collection of Go's.
func (fs *finalizerState) afterCollection(ts *ThreadState) {
	fs.sentinel = false
	if !fs.passDue() {
		fs.armSentinel(ts)
		return
	}
	fs.queueDeadReports(ts)
	fs.demote(ts)
	if fs.reportsWait(ts) {
		fs.armSentinel(ts)
		fs.unwindIfGrown(ts)
	}
}

const (
	// passFew is the number of objects up to which each collection ends in a pass
	// over them.
	passFew = 1000
	// passYoung is how many times as many young objects as older ones there are
	// at most between two passes over more objects than that.
	passYoung = 4
	// passBytes is how many bytes a program allocates for each object of a pass
	// before the pass.
	passBytes = 4096
)

// passDue reports whether the collection that has ended is to be followed by a
// demotion and a look for the dead. Both go over all coroutines and tasks that
// wait, and take longer than the collection when these are most of the heap. In a
// program whose collector orochi paces (gcpace.go), which can have a collection
// each time that its heap has grown by a half, there is such a pass when the
// objects that are new since the last one are passYoung times as many as those that
// two passes have found alive (one pass does not tell: what is dead leaves the lists
// in the next), when the program has allocated passBytes for each of them all, or
// when something asked for the collection, as gc.collect() does: a pass costs little
// then beside what made the objects. What dies waits for its message until then, and what is
// young stays in the heap with all that it refers to, dead or not, so the size of the
// heap says nothing about when a pass is due, and a collection that Go starts to keep
// the memory limit (GOMEMLIMIT) would free nothing of it: with a limit there is a pass
// at the latest when the program has allocated half of what the limit leaves.
func (fs *finalizerState) passDue() bool {
	young := len(fs.young) + len(fs.awaitables) + len(fs.youngFutures)
	all := young + len(fs.coros) + len(fs.futures) + fs.demoted.tasks
	if all <= passFew || young >= passYoung*fs.demoted.alive || !gcPaced() {
		return true
	}
	return goCollections.begun.Load() != fs.demoted.begun ||
		allocatedBytes()-fs.demoted.allocated >= bytesToPass(all, fs.demoted.live, debug.SetMemoryLimit(-1))
}

// bytesToPass returns how many bytes a program allocates between two passes when the
// second goes over n objects and the live heap was live at the first, under Go's memory
// limit.
func bytesToPass(n int, live uint64, limit int64) uint64 {
	if limit < 0 || uint64(limit) <= live {
		return 0
	}
	return min(passBytes*uint64(n), (uint64(limit)-live)/2)
}

// reportsWait reports whether there is an object whose end can need a message: a
// coroutine that nobody has awaited, a task that is pending, a future with an
// exception that nobody retrieved. It looks at the ones that demote has recorded.
func (fs *finalizerState) reportsWait(ts *ThreadState) bool {
	waiting := len(fs.futures) > 0 || len(fs.coros) > 0
	fs.forTaskLists(ts, func(head *asyncioTaskNode) {
		waiting = waiting || !asyncioLListEmpty(head)
	})
	return waiting
}

// liveHeap returns the size of the objects that Go's last collection found
// alive.
func liveHeap() uint64 {
	sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return sample[0].Value.Uint64()
}

/* ----- generators, coroutines and the awaitables of async generators */

// trackYoung lists gen, a new generator or coroutine, or an async generator
// that is iterated for the first time.
func (fs *finalizerState) trackYoung(ts *ThreadState, gen *PyGenObject) {
	n := len(fs.young)
	for n > 0 && fs.young[n-1].gen.giFrameState == FRAME_CLEARED {
		// The ones before it have finished, as in a loop that runs one after
		// the other: gen takes their place.
		n--
		asyncgenNotYoung(fs.young[n].gen)
		fs.young[n] = youngGen{}
	}
	if n == cap(fs.young) {
		fs.growYoung(ts)
		n = len(fs.young)
	}
	gen.giTracked = true
	fs.nextSeq++
	fs.young = fs.young[:n+1]
	fs.young[n] = youngGen{gen: gen, seq: fs.nextSeq}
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
		} else {
			asyncgenNotYoung(y.gen)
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
	case FRAME_CLEARED, FRAME_CREATED_RECORDED:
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

// recordCoroutine makes the record of gen, a coroutine that has not started.
func (fs *finalizerState) recordCoroutine(gen *PyGenObject, seq uint64) {
	if fs.coros == nil {
		fs.coros = make(map[weak.Pointer[Object]]*coroRecord)
	}
	r := &coroRecord{seq: seq, origin: Value{O: gen.giOriginOrFinalizer}, addr: uintptr(unsafe.Pointer(gen))}
	r.coro.take(valueOf(gen))
	r.coro.finished = true
	fs.coros[weak.Make(valueOf(gen).O)] = r
	gen.giFrameState = FRAME_CREATED_RECORDED
}

// dropCoroRecord drops the record of gen, whose state is
// FRAME_CREATED_RECORDED, and puts it back in FRAME_CREATED. It returns the
// record's number.
func (fs *finalizerState) dropCoroRecord(gen *PyGenObject) uint64 {
	wp := weak.Make(valueOf(gen).O)
	var seq uint64
	if r := fs.coros[wp]; r != nil {
		seq = r.seq
		delete(fs.coros, wp)
	}
	gen.giFrameState = FRAME_CREATED
	return seq
}

// coroutineStarts drops the record of gen, which starts now: from here on it
// needs a finalizer if closing it can run code.
func (fs *finalizerState) coroutineStarts(ts *ThreadState, gen *PyGenObject) {
	seq := fs.dropCoroRecord(gen)
	if codeGenFinalizable(_PyGen_GetCode(gen)) {
		fs.registerGenerator(ts, gen, seq)
	}
}

// registerGenerator registers gen, a generator or coroutine, with a Go
// finalizer. giHooksInited says that it has one (settleCoroutines); its type
// has no hooks.
func (fs *finalizerState) registerGenerator(ts *ThreadState, gen *PyGenObject, seq uint64) {
	gen.hideSelf()
	fs.register(ts, valueOf(gen), finOther, true, seq)
	gen.giHooksInited = true
}

// report makes the warning of r, as _PyGen_Finalize does.
func (r *coroRecord) report(ts *ThreadState) {
	exc := PyErr_GetRaisedException(ts)
	coro := r.coro.standIn(ts)
	_PyGen_CAST(coro).giOriginOrFinalizer = r.origin.O
	_PyGen_CAST(coro).giFrame = &genFrame{_PyInterpreterFrame: _PyInterpreterFrame{instrPtr: ^int(r.addr)}}
	_PyErr_WarnUnawaitedCoroutine(ts, coro)
	PyErr_SetRaisedException(ts, exc)
}

// standInAddress returns the address of the coroutine that gen stands in for
// in a warning (coroRecord.report), or 0 when gen is no such stand-in. The
// complement of the address is the position of its frame, which is negative in
// no other: frame.clear() warns while the coroutine, already FRAME_CLEARED, has
// its own frame yet (_PyGen_ClearFrame).
func (gen *PyGenObject) standInAddress() uintptr {
	if gen.giFrameState == FRAME_CLEARED && gen.giFrame != nil && gen.giFrame.instrPtr < 0 {
		return uintptr(^gen.giFrame.instrPtr)
	}
	return 0
}

// coroutineAwaited reports whether the next instruction awaits the coroutine
// that the running instruction makes. It is the short answer for `await f()`,
// which coroutineCreated finds as well.
func coroutineAwaited(ts *ThreadState) bool {
	frame := ts.currentFrame
	if frame == nil {
		return false
	}
	instrs := _PyFrame_GetCode(frame).code
	next := frame.instrPtr + 1
	return uint(next) < uint(len(instrs)) && instrs[next].Op == bytecode.OpGetAwaitable &&
		next > 0 && instrs[next-1].Op != bytecode.OpCallEx
}

// coroutineCreated tracks gen, a new coroutine of a call of fn, unless its
// caller awaits it at once and finalizing it later has no effect
// (codeGenFinalizable of its code, finalizable).
func coroutineCreated(ts *ThreadState, gen *PyGenObject, fn *PyFunctionObject, finalizable bool) {
	fs := &ts.interp.fin
	if frame := ts.currentFrame; frame != nil {
		code := _PyFrame_GetCode(frame)
		if pc := frame.instrPtr; pc >= 0 && pc+1 < len(code.code) {
			in := &code.code[pc]
			site := &fs.coroSites[uint(pc)%coroSitesLen]
			if site.in != in {
				*site = coroSite{in: in, use: callResultUse(code, pc)}
			}
			if site.use != resultStored {
				if site.use == resultAwaited && !finalizable {
					return
				}
				if site.use == resultUnused && coroutineDiscarded(frame, in, fn) {
					// CPython's POP_TOP drops the only reference.
					finalizeObject(ts, valueOf(gen))
					return
				}
			}
		}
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
	code := _PyFrame_GetCode(frame)
	pc := frame.instrPtr
	return pc >= 0 && pc < len(code.code) && resultAwaitedAt(code, pc)
}

// resultAwaitedAt reports whether the instruction after the call at pc of
// code awaits its result, directly or after moves of it (`c = f()`,
// `await c`). It is false for a call with `*args`: they can come from an
// iterator that makes coroutines too (`await g(*map(f, items))`).
func resultAwaitedAt(code *PyCodeObject, pc int) bool {
	if code.code[pc].Op == bytecode.OpCallEx {
		return false
	}
	result := code.code[pc].A
	from := result
	for _, in := range code.code[pc+1:] {
		switch {
		case in.Op == bytecode.OpGetAwaitable:
			return in.B == result || in.B == from
		case in.Op != bytecode.OpMove || in.B != result && in.B != from:
			return false
		}
		// Every register that the moves write holds the result. The load of a
		// variable reads the variable again: `c = f(); await c` moves the
		// result to c and then c to the register that is awaited.
		from = in.A
	}
	return false
}

// resultUse is what the code after a call does with its result.
type resultUse uint8

const (
	// resultStored is every use but the other two.
	resultStored resultUse = iota
	// resultAwaited: the next instruction awaits it (resultAwaitedAt).
	resultAwaited
	// resultUnused: nothing reads it, as after an expression statement.
	resultUnused
)

// coroSite is a call instruction that made a coroutine, with the use of its
// result.
type coroSite struct {
	in  *bytecode.Instr
	use resultUse
}

// coroSitesLen is the number of entries of asyncReports.coroSites, a power
// of two.
const coroSitesLen = 64

// callResultUse finds the use of the result of the call at pc of code.
func callResultUse(code *PyCodeObject, pc int) resultUse {
	switch {
	case resultAwaitedAt(code, pc):
		return resultAwaited
	case callResultUnused(code, pc):
		return resultUnused
	}
	return resultStored
}

// coroutineDiscarded reports whether in, a call whose result is unused that
// frame runs, is the call of fn that made a coroutine.
func coroutineDiscarded(frame *_PyInterpreterFrame, in *bytecode.Instr, fn *PyFunctionObject) bool {
	// The call may be one of C code that called fn and kept the coroutine:
	// the call of another function, or an iterator or a mapping that gives
	// the arguments (`f(*map(f, items))`).
	if in.Op == bytecode.OpCallEx {
		args, kwargs := frame.localsplus[in.B+2], frame.localsplus[in.B+3]
		if args.IsNULL() || !PyTuple_CheckExact(args) && !PyList_CheckExact(args) ||
			!kwargs.IsNULL() && !PyDict_CheckExact(kwargs) {
			return false
		}
	}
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
	in := &code.code[pc]
	switch in.Op {
	case bytecode.OpCall, bytecode.OpCallPySimple, bytecode.OpCallPyGeneral, bytecode.OpCallNative, bytecode.OpCallKw, bytecode.OpCallEx:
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
		if in.Op == opJumpBackwardAOT {
			paths = append(paths, int(in.A))
			continue
		}
		if int(in.Op.Base()) >= bytecode.OpCount {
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
// interpreter. The GIL guards the lists of tasks, but not the list of the
// threads, whose lock f may take.
func (fs *finalizerState) forTaskLists(ts *ThreadState, f func(head *asyncioTaskNode)) {
	var buf [8]*asyncioTaskNode
	heads := append(buf[:0], &fs.unscheduled, &ts.interp.asyncioTasksHead)
	with_head_lock(ts.interp, func() {
		for t := ts.interp.threads.head; t != nil; t = t.next {
			heads = append(heads, &t.asyncioTasksHead)
		}
	})
	for _, head := range heads {
		if head.next != nil {
			f(head)
		}
	}
}

// taskReport is what the message about a pending task that died shows.
type taskReport struct {
	// seq is the task's number in the order of creation
	// (asyncioTaskNode.seq).
	seq              uint64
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
	name, qualname *StrObject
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
		finished: FRAME_STATE_FINISHED(gen.giFrameState)}
	if !r.finished {
		r.instrPtr = gen.iframe().instrPtr
	}
}

// standIn returns a coroutine that shows what r has. Its state is that of a
// running one, so that it can be neither resumed nor closed.
func (r *coroReport) standIn(ts *ThreadState) Value {
	if r.typ == nil {
		return NULL
	}
	gen := &PyGenObject{Object: Object{ObType: r.typ}, giName: r.name, giQualname: r.qualname, giCode: r.code}
	if r.finished {
		gen.giFrameState = FRAME_CLEARED
		return valueOf(gen)
	}
	gen.giFrame = allocGenFrame(_PyFrame_NumSlotsForCodeObject(r.code))
	frame := gen.iframe()
	frame.fExecutable = r.code.value().O
	frame.fGlobals = asDict(PyDict_New())
	frame.fBuiltins = ts.interp.builtins
	frame.instrPtr = r.instrPtr
	frame.special = frameRare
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

// runningTasks returns the tasks of which the threads of ts's interpreter run
// a step.
func runningTasks(ts *ThreadState) []Value {
	var running []Value
	with_head_lock(ts.interp, func() {
		for t := ts.interp.threads.head; t != nil; t = t.next {
			if !t.asyncioRunningTask.IsNULL() {
				running = append(running, t.asyncioRunningTask)
			}
		}
	})
	return running
}

// taskRunning reports whether a thread runs a step of task, where running
// are the runningTasks: its report would be out of date when the step ends.
func taskRunning(running []Value, task *TaskObj) bool {
	self := valueOf(task)
	for _, t := range running {
		if Is(t, self) {
			return true
		}
	}
	coro := task.TaskCoro.value()
	return !coro.IsNULL() && (PyCoro_CheckExact(coro) || PyGen_CheckExact(coro)) &&
		_PyGen_CAST(coro).giFrameState == FRAME_EXECUTING
}

// demoteTask ends the youth of the task of node.
func (fs *finalizerState) demoteTask(ts *ThreadState, state *asyncio_state, node *asyncioTaskNode, running []Value) {
	task := castTask(objectValue(node.young))
	if taskRunning(running, task) {
		return
	}
	fs.settleCoroutines(ts, task.TaskCoro.value())
	node.takeReport(state, task)
	node.task = weak.Make(node.young)
	node.young = nil
}

// settleCoroutines gives coro, the coroutine of a task that is demoted, and
// the coroutines and generators that it awaits the Go finalizers that they
// need where they are suspended now, and takes the other ones off. They are
// part of a cycle with the task, which Go never frees while one of them has a
// finalizer. When the task goes on, it is young again, and this is called
// again before Go can free it.
func (fs *finalizerState) settleCoroutines(ts *ThreadState, coro Value) {
	for !coro.IsNULL() && (PyCoro_CheckExact(coro) || PyGen_CheckExact(coro)) {
		gen := _PyGen_CAST(coro)
		switch needs := suspendedNeedsFinalizer(gen); {
		case needs && !gen.giHooksInited:
			// It was registered when it was made; this is its finalizer only.
			fs.nextSeq++
			gen.giHooksInited = true
			setGoFinalizer(ts, coro, fs.nextSeq)
		case !needs && gen.giHooksInited:
			gen.giHooksInited = false
			runtime.SetFinalizer(coro.O, nil)
		}
		coro = _PyGen_yf(gen)
	}
}

// suspendedNeedsFinalizer is genNeedsFinalizer for a generator or coroutine
// that a waiting task runs, where it is suspended now.
func suspendedNeedsFinalizer(gen *PyGenObject) bool {
	if !genNeedsFinalizer(gen) {
		return false
	}
	switch gen.giFrameState {
	case FRAME_CREATED:
		return false // a generator or coroutine that the lists have
	case FRAME_SUSPENDED, FRAME_SUSPENDED_YIELD_FROM, FRAME_SUSPENDED_SELF, FRAME_SUSPENDED_YIELD_FROM_SELF:
		code := _PyGen_GetCode(gen)
		return !isAsyncioWait(code) && yieldHandlerObservable(code, gen.iframe().instrPtr)
	}
	return true
}

// asyncioWaits are the coroutines of asyncio that wait inside a `try` or
// `with`, by their qualified name, with their file, and whose handler nobody
// sees run when their task is dead. Most make a future, and the handler
// withdraws it from the object that would set its result: a timer, a lock, an
// event, a queue, a stream. That object holds the future while the task waits,
// and the future holds the task, so a dead task shows that the object is dead
// too. The handlers of wait_for (its Timeout) and readline (which looks for two
// exceptions of asyncio) change nothing else either. (Condition.wait is not
// one: its handler acquires the lock, which others can hold.)
var asyncioWaits = map[string]string{
	"sleep":                          "tasks.py",
	"wait_for":                       "tasks.py",
	"_wait":                          "tasks.py",
	"Event.wait":                     "locks.py",
	"Lock.acquire":                   "locks.py",
	"Semaphore.acquire":              "locks.py",
	"Queue.get":                      "queues.py",
	"Queue.put":                      "queues.py",
	"StreamReader.readline":          "streams.py",
	"StreamReader._wait_for_data":    "streams.py",
	"FlowControlMixin._drain_helper": "streams.py",
}

// isAsyncioWait reports whether code is one of asyncioWaits.
func isAsyncioWait(code *PyCodeObject) bool {
	if code.coQualname == nil || code.coFilename == nil {
		return false
	}
	file, ok := asyncioWaits[code.coQualname.goString()]
	if !ok {
		return false
	}
	name := strings.ReplaceAll(code.coFilename.goString(), "\\", "/")
	return strings.HasSuffix(name, "/asyncio/"+file)
}

// deathReported reports whether the death of task is to be reported.
func deathReported(task *TaskObj) bool {
	// A class with a `__del__` has a finalizer of its own, which does
	// not call TaskObj_finalize.
	return task.TaskLogDestroyPending && isFunc(Py_TYPE(valueOf(task)).TpFinalize, TaskObj_finalize)
}

// takeReport fills the report of node's task, or drops it when the task's
// death is not to be reported. It does so too for the task that the task waits
// for, when that has no report: a loop, as a chain of such tasks can be long.
func (node *asyncioTaskNode) takeReport(state *asyncio_state, task *TaskObj) {
	for node != nil {
		node, task = node.takeOwnReport(state, task)
	}
}

// takeOwnReport is takeReport for one task. It returns the next one.
func (node *asyncioTaskNode) takeOwnReport(state *asyncio_state, task *TaskObj) (*asyncioTaskNode, *TaskObj) {
	if !deathReported(task) {
		node.report = nil
		return nil, nil
	}
	t := Py_TYPE(valueOf(task))
	if node.report == nil {
		node.report = &taskReport{}
	}
	r := node.report
	*r = taskReport{seq: node.seq, typ: reportType(t, state.TaskType), name: task.TaskName,
		cancelsRequested: int(task.TaskNumCancelsRequested), sourceTb: task.FutSourceTb.value(), loop: weak.Make(task.FutLoop.value().O)}
	r.coro.take(task.TaskCoro.value())
	waiter := task.TaskFutWaiter.value()
	if waiter.IsNULL() {
		return nil, nil
	}
	if !TaskOrFuture_Check(state, waiter) {
		r.waiterType = state.FutureType
		return nil, nil
	}
	fut := castFuture(waiter)
	if fut.FutState != STATE_PENDING {
		return nil, nil
	}
	r.waiterSourceTb = fut.FutSourceTb.value()
	if !Task_Check(state, waiter) {
		r.waiterType = reportType(Py_TYPE(waiter), state.FutureType)
		return nil, nil
	}
	r.waiterType = reportType(Py_TYPE(waiter), state.TaskType)
	other := castTask(waiter)
	if other.TaskNode == nil || other == task {
		return nil, nil
	}
	if other.TaskNode.report != nil {
		r.waiterTask = other.TaskNode.report
	} else if deathReported(other) {
		// It is filled when that task is demoted; until then this shows
		// what it is now.
		other.TaskNode.report = &taskReport{}
		r.waiterTask = other.TaskNode.report
		return other.TaskNode, other
	}
	return nil, nil
}

// standIn returns a pending task that shows what r has. depth bounds the
// chain of tasks that wait for each other. closed is set when CPython's
// collector has closed the task's coroutine before it makes the message.
func (r *taskReport) standIn(ts *ThreadState, state *asyncio_state, depth int, closed bool) *TaskObj {
	obj := PyType_GenericAlloc(ts, r.typ, 0)
	if obj.IsNULL() {
		return nil
	}
	task := castTask(obj)
	task.FutLoop = valueRefOf(loopOrStandIn(ts, r.loop))
	if task.FutLoop.isNULL() {
		return nil
	}
	task.FutIsTask = true
	task.FutSourceTb = valueRefOf(r.sourceTb)
	task.TaskName = r.name
	task.TaskNumCancelsRequested = int32(r.cancelsRequested)
	coro := r.coro
	coro.finished = coro.finished || closed
	task.TaskCoro = valueRefOf(coro.standIn(ts))
	if r.waiterType == nil {
		return task
	}
	var waiter *FutureObj
	if r.waiterTask != nil && depth > 0 {
		other := r.waiterTask.standIn(ts, state, depth-1, r.waiterTask.waiterType != nil && r.waiterTask.seq < r.seq)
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
		waiter.FutLoop = valueRefOf(task.FutLoop.value())
		waiter.FutSourceTb = valueRefOf(r.waiterSourceTb)
	}
	waiter.FutCallback0 = valueRefOf(PyCFunction_NewEx(&TaskWakeupDef, obj, NULL))
	waiter.FutContext0 = valueRefOf(Py_None)
	task.TaskFutWaiter = valueRefOf(valueOf(waiter))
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
	if !fut.FutLogTb {
		return
	}
	fut.FutLogTb = false
	if r := fut.FutRecord; r != nil {
		// queueDeadReports drops it from the list.
		r.report, r.retrieved = nil, true
		fut.FutRecord = nil
		return
	}
	// The one that failed last is often retrieved first: its exception and
	// the frames of the traceback need not wait for a collection.
	fs := &ts.interp.fin
	if n := len(fs.youngFutures); n > 0 && fs.youngFutures[n-1] == fut {
		fs.youngFutures[n-1] = nil
		fs.youngFutures = fs.youngFutures[:n-1]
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
	r := &futureReport{typeName: _PyType_Name(t), sourceTb: fut.FutSourceTb.value(),
		loop: weak.Make(fut.FutLoop.value().O), original: weak.Make(fut.FutException.value().O)}
	if Task_Check(state, valueOf(fut)) {
		task := castTask(valueOf(fut))
		r.typ = reportType(t, state.TaskType)
		r.name = task.TaskName
		r.coro.take(task.TaskCoro.value())
	} else {
		r.typ = reportType(t, state.FutureType)
	}
	c := excCopier{done: map[*Object]Value{}, globals: map[*DictObject]*DictObject{}}
	r.exception = c.copy(ts, fut.FutException.value())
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
	fut.FutLoop = valueRefOf(loopOrStandIn(ts, r.loop))
	if fut.FutLoop.isNULL() {
		PyErr_Clear(ts)
		return
	}
	fut.FutState = STATE_FINISHED
	fut.FutException = valueRefOf(r.exception)
	if o := r.original.Value(); o != nil {
		fut.FutException = valueRefOf(objectValue(o))
	}
	fut.FutSourceTb = valueRefOf(r.sourceTb)
	fut.FutLogTb = true
	if !r.name.IsNULL() {
		task := castTask(obj)
		task.FutIsTask = true
		task.TaskName = r.name
		task.TaskCoro = valueRefOf(r.coro.standIn(ts))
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
	fs.demoted.tasks, fs.demoted.seq = 0, fs.nextSeq
	fs.demoted.allocated, fs.demoted.live, fs.demoted.begun = allocatedBytes(), liveHeap(), goCollections.begun.Load()
	fs.registerYoung(ts, false)

	// The copy of an exception can run the program's code (the __eq__ of a key
	// of its dict), which can set and retrieve exceptions, or collect.
	young := fs.youngFutures
	fs.youngFutures = nil
	for i, fut := range young {
		young[i] = nil
		self := valueOf(fut)
		if !fut.FutLogTb || fut.FutRecord != nil || !futureReportsItself(self) {
			continue
		}
		fs.nextSeq++
		seq := fs.nextSeq
		report := takeFutureReport(ts, get_asyncio_state_by_def(ts, self), fut)
		if !fut.FutLogTb || fut.FutRecord != nil {
			continue
		}
		r := &futureRecord{wp: weak.Make(self.O), seq: seq, report: report}
		fut.FutRecord = r
		fs.futures = append(fs.futures, r)
	}
	if fs.youngFutures == nil && cap(young) <= youngSpareMax {
		fs.youngFutures = young[:0]
	}

	running := runningTasks(ts)
	fs.forTaskLists(ts, func(head *asyncioTaskNode) {
		for node := head.next; node != head; node = node.next {
			fs.demoted.tasks++
			if node.young != nil {
				fs.demoteTask(ts, get_asyncio_state_by_def(ts, objectValue(node.young)), node, running)
			}
		}
	})
}

// registerYoung registers the generators, coroutines and awaitables that are
// young and need a finalizer, or makes their records, and empties their lists.
// atExit is set at the finalization of the interpreter, which finalizes them
// itself.
func (fs *finalizerState) registerYoung(ts *ThreadState, atExit bool) {
	for _, y := range fs.young {
		asyncgenNotYoung(y.gen)
		switch {
		case !genNeedsFinalizer(y.gen):
		case atExit:
			fs.register(ts, valueOf(y.gen), finOther, false, y.seq)
		case y.gen.giFrameState == FRAME_CREATED && y.gen.ObType == &PyCoro_Type:
			fs.recordCoroutine(y.gen, y.seq)
		default:
			fs.registerGenerator(ts, y.gen, y.seq)
		}
	}
	if fs.young != nil {
		clear(fs.young)
		if cap(fs.young) <= youngSpareMax {
			fs.youngSpare = fs.young[:0]
		}
		fs.young = nil
	}
	for _, y := range fs.awaitables {
		if awaitableNeedsFinalizer(y.o) {
			fs.register(ts, objectValue(y.o), finOther, !atExit, y.seq)
		}
	}
	clear(fs.awaitables)
	fs.awaitables = fs.awaitables[:0]
	if cap(fs.awaitables) > youngSpareMax {
		fs.awaitables = nil
	}
}

// futureReportsItself reports whether the finalizer of fut's type is one of
// the two that report its exception.
func futureReportsItself(fut Value) bool {
	f := Py_TYPE(fut).TpFinalize
	return isFunc(f, FutureObj_finalize) || isFunc(f, TaskObj_finalize)
}

// queueDeadReports queues the messages about the coroutines, tasks and
// futures that Go has freed.
func (fs *finalizerState) queueDeadReports(ts *ThreadState) {
	for wp, r := range fs.coros {
		if wp.Value() == nil {
			delete(fs.coros, wp)
			fs.enqueue(ts.interp, finQueued{action: r.report, runs: actionReport, seq: r.seq})
		}
	}
	alive := len(fs.coros)
	fs.forTaskLists(ts, func(head *asyncioTaskNode) {
		for node := head.next; node != head; {
			next := node.next
			if node.object() != nil {
				if node.seq <= fs.demoted.seq {
					alive++
				}
			} else {
				asyncioLListRemove(node)
				if r := node.report; r != nil {
					q := finQueued{action: r.report, runs: actionReport, seq: r.seq}
					if r.waiterType == nil {
						// It is in no cycle: its deallocator comes before
						// that of its coroutine.
						q.seq = 0
					}
					fs.enqueue(ts.interp, q)
				}
			}
			node = next
		}
	})
	live := fs.futures[:0]
	for _, f := range fs.futures {
		switch {
		case f.retrieved:
		case f.wp.Value() != nil:
			live = append(live, f)
		case f.report != nil:
			fs.enqueue(ts.interp, finQueued{action: f.report.report, runs: actionReport, seq: f.seq})
		}
	}
	clear(fs.futures[len(live):])
	fs.futures = live
	fs.demoted.alive = alive + len(live)
	for i := range len(live) - futureReportsMax {
		live[i].report = nil
	}
}

// report makes the message of r, as TaskObj_finalize does.
func (r *taskReport) report(ts *ThreadState) {
	state := get_asyncio_state(ts, asyncioModuleOfType(r.typ))
	// A task that waits is freed with its cycle: CPython's collector then
	// finalizes the objects oldest first, and the coroutine is older than
	// its task.
	task := r.standIn(ts, state, 8, r.waiterType != nil)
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
		if o := f.wp.Value(); o != nil && !f.retrieved {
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

	for wp, r := range fs.coros {
		if o := wp.Value(); o != nil {
			cast[PyGenObject](o).giFrameState = FRAME_CREATED
			fs.register(ts, objectValue(o), finOther, false, r.seq)
		}
	}
	clear(fs.coros)
	fs.registerYoung(ts, true)
}
