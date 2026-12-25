// Finalization (PEP 442) of orochi's objects: the parts of CPython 3.15.3's
// Objects/object.c (PyObject_CallFinalizer, PyObject_CallFinalizerFromDealloc),
// Python/gc.c (finalize_garbage, PyObject_GC_IsFinalized, _PyGC_FINALIZED) and
// Python/pylifecycle.c (the module teardown of finalize_modules, which drops
// the objects that the program still holds) that run tp_finalize.
//
// orochi has no reference counts: Go's collector frees objects, and nothing
// tells Python code when an object dies. So tp_finalize (`__del__`, the
// finalizers of files, sockets and generators) is run in three places:
//
//   - When Go finds a registered object unreachable. The object has a Go
//     finalizer (runtime.SetFinalizer), which runs on a goroutine of the Go
//     runtime that must not run Python code: it only puts the object (which
//     the finalizer resurrects) on the interpreter's queue and sets the
//     scheduled-collection bit of the eval breaker of its thread states. The
//     thread that next reaches a safe point (_Py_HandlePending, as for
//     pending calls and the weak reference callbacks) holds the GIL and
//     calls tp_finalize of what the queue holds (runPendingFinalizers).
//     gc.collect() runs a Go collection, waits until Go has queued the
//     finalizers of what it found and runs the queue before it returns, as
//     many times as it takes for the finalizers of what the first round
//     freed (an object that holds another with a finalizer) and for the
//     callbacks of the weak references of the objects finalized.
//   - At the finalization of the interpreter (Py_FinalizeEx): every object
//     that has a finalizer and is still alive is finalized, in the order
//     of finalizeLiveObjects. A registry of weak pointers holds them.
//     Objects of reference cycles that contain an object with a Go
//     finalizer are never freed by Go (SetFinalizer's rule: a cycle that
//     includes a block with a finalizer is not collected), so this is
//     where their finalizers run, at the point where CPython's module
//     teardown would drop them. The collections of the finalization
//     (_PyGC_CollectNoFail) run Go's collector only while it can find
//     something that then runs code (shutdownCollectionFinds): an armed
//     object of the registry (finEntry.armed), a list of weak references
//     with callbacks whose referent Go has not collected, or a release
//     whose object Go has not collected. Otherwise the memory is left to
//     Go's next collection, if the process has one.
//   - Nowhere else: an object whose finalizer is queued is finalized at
//     most once (the finalized set), as CPython's _PyGC_FINALIZED flag
//     says.
//
// The queue also carries releases (finalizerEnqueueAction) for objects
// without a finalizer whose tp_dealloc frees a resource, as the statements,
// cursors and Blobs of _sqlite3 hold SQLite handles. Such an object gets a
// Go cleanup (runtime.AddCleanup) over a cell that holds the handle and not
// the object, so the object is freed as usual, even in a cycle. The cleanup
// runs no Python code: it queues the release, which the thread that drains
// the queue runs with the GIL, after the finalizers of the same batch.
//
// How this differs from CPython (DESIGN.md, "Finalization"):
//   - An object with a finalizer that is part of a reference cycle is
//     never freed, and its finalizer does not run before the interpreter
//     is finalized. CPython 3.4 and later finalize such cycles.
//   - A finalizer runs at a safe point of some thread, after Go's collector
//     found the object, not at the moment the last reference goes. The
//     objects that one collection found run oldest first (their order of
//     creation), where CPython runs them in the order in which the
//     program drops them.
//   - The weak references to an object: Go clears a weak pointer to an
//     object with a finalizer when it queues the finalizer, where CPython
//     clears the weak references of a non-cyclic object after its
//     tp_finalize. finalizeObject points the weak references of the object
//     back at it before the finalizer runs and leaves them pointing at it
//     (Go clears them when the object is next found unreachable, whatever
//     the finalizer did), so the finalizer sees them alive and an object it
//     resurrects keeps them. Their callbacks run after the finalizer, at
//     the collection that follows it (runtime.AddCleanup, which waits for
//     the finalizer), as CPython's do. Between the finalizer's run and that
//     collection, a weak reference to an object that did not resurrect
//     itself still returns it; CPython's returns None.
//   - An object whose type gets a finalizer after the object was made
//     (`C.__del__ = f`) is not registered, so its finalizer never runs.
//
// The reports about coroutines that were never awaited, pending tasks and
// exceptions that nobody retrieved are in finalize_asyncio.go. Futures and
// tasks (FutureObj_finalize, TaskObj_finalize) have no Go finalizer, and
// generators of all kinds get theirs at the first collection they are
// alive at. What bounds the memory that dead objects hold until their
// finalizers have run is in finalize_unwind.go.

package vm

import (
	"cmp"
	"math"
	"runtime"
	"runtime/metrics"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// finKind says what kind of object has a finalizer, which orders the
// finalization at the interpreter's exit.
type finKind uint8

const (
	// finNone is an object that is not registered (the asyncio futures and
	// tasks, which finalize_asyncio.go tracks).
	finNone finKind = iota
	// finDel is an object of a type with a `__del__` (slot_tp_finalize).
	finDel
	// finIO is an object of an io type, which is finalized after the
	// other objects, newest first: an io object made later holds one made
	// earlier (a TextIOWrapper holds a BufferedWriter that holds a
	// FileIO), and its close() flushes into it.
	finIO
	// finOther is a socket, a generator, a memoryview or another object.
	finOther
)

// finalizerKinds maps the tp_finalize functions of the static types that
// have registered one (registerFinalizerKind) to their kind.
var finalizerKinds = map[unsafe.Pointer]finKind{}

// registerFinalizerKind makes the objects of a type whose tp_finalize is f
// registered for finalization, with kind. It is called from init functions.
func registerFinalizerKind(f destructor, kind finKind) {
	finalizerKinds[funcPtr(f)] = kind
}

// finalizerIdles maps tp_finalize functions to what registerFinalizerIdle
// recorded for them.
var finalizerIdles = map[unsafe.Pointer]func(ts *ThreadState, o *Object) bool{}

// registerFinalizerIdle records idle for the objects whose tp_finalize is f:
// it reports whether f does nothing that a program can see when it runs on
// the object, as it is now, at the finalization of the interpreter. It runs
// no code of the program and leaves no exception. It is called from init
// functions.
func registerFinalizerIdle(f destructor, idle func(ts *ThreadState, o *Object) bool) {
	finalizerIdles[funcPtr(f)] = idle
}

// finalizerExempt are the types whose exact instances need no finalizer
// (io.BytesIO and io.StringIO: closing them frees memory only); their
// subclasses do.
var finalizerExempt = map[*TypeObject]struct{}{}

// finalizerKindOf returns the kind of the objects of t, which has a
// tp_finalize.
func finalizerKindOf(t *TypeObject) finKind {
	f := t.TpFinalize
	if isFunc(f, slot_tp_finalize) {
		return finDel
	}
	kind, ok := finalizerKinds[funcPtr(f)]
	if !ok {
		return finNone
	}
	if kind == finIO {
		if _, exempt := finalizerExempt[t]; exempt {
			return finNone
		}
	}
	return kind
}

// finEntry is an entry of the registry of the objects with finalizers.
type finEntry struct {
	wp   weak.Pointer[Object]
	seq  uint64
	kind finKind
	// goFinalizer is set when the object has a Go finalizer, which the
	// finalization at exit takes off.
	goFinalizer bool
}

// actionKind is what an action of the queue (finQueued.action) runs. The zero value
// is right for any action: it waits until Python code may run, and it does run.
type actionKind uint8

const (
	// actionPython gives something back and may run Python code: the
	// __release_buffer__ of a class, or the finalize of a window function when a
	// statement of sqlite3 ends.
	actionPython actionKind = iota
	// actionNative runs no Python code, so it may run in a call of a file.
	actionNative
	// actionReport only shows a message, about a coroutine, a task or a future
	// (finalize_asyncio.go), or about a file or a socket (finalize_messages.go).
	// That is Python code: the exception handler of the loop, showwarning, or the
	// write method of sys.stderr. A cancelled Run drops it (dropInterrupted).
	actionReport
)

// finQueued is an object whose Go finalizer has run, with the sequence
// number it was registered with, which orders the objects that Go found in
// one collection (Go's order is arbitrary; creation order is the nearest to
// the order in which CPython's reference counts drop what a program makes).
type finQueued struct {
	o   *Object
	seq uint64
	// maker is the number of the thread state that made o, or 0.
	maker uint64
	// late is set when o closes a stream for which an object before it in the
	// queue holds data (finalize_writers.go).
	late bool
	// holder is set by enqueue when o is of a Python class (queuedHolders).
	holder bool
	// bare is set when a cancelled Run has left out the Python code of the
	// finalizer of o: only finalizeBare runs.
	bare bool
	// action, when set, is a function that a cleanup of Go's runtime has
	// queued (finalizerEnqueueAction); o is then nil.
	action func(ts *ThreadState)
	// runs says what kind of code action runs.
	runs actionKind
	// collected is set, and the rest empty, for the note that a collection
	// of Go's has ended (gcSentinel).
	collected bool
	// unwound is set, with the highest seq, for the note that a collection of
	// an unwinding has queued what it found (unwindRun.collect).
	unwound *unwindRound
}

// finalizerState is the state of the finalizers of an interpreter
// (interp.fin).
type finalizerState struct {
	// mu guards queue, batch and running: the finalizers of Go's runtime
	// append to queue from their goroutine.
	mu sync.Mutex
	// queue holds the objects whose Go finalizers have run, which wait for
	// a thread of the interpreter to call their tp_finalize. batch is what
	// is left of the queue that a thread has begun to run, in its order. Its
	// first entry is never empty, and the others are when a thread has taken them
	// before their turn (take). Only a thread with the GIL changes batch, so such
	// a thread reads it without mu.
	queue, batch []finQueued
	// running is set while a thread calls the finalizers of the queue
	// (runPendingFinalizers). A nested runPendingFinalizers, reached when a
	// finalizer's own frame checks the eval breaker, returns instead of
	// running the next finalizers inside the first one, and so does one of
	// another thread, which runs what needs no Python code (runBehind). A thread
	// that needs a finalizer done (collectDropped) takes that one from the batch,
	// too.
	running bool
	// pass is the number of the last pass over the queue, the one of the thread
	// while running is set. A greenlet that switches away while a finalizer runs
	// ends its pass (endPass).
	pass uint64
	// nqueued is the length of queue and batch, which a thread that takes
	// the GIL reads.
	nqueued atomic.Int32
	// queuedHolders is the number of the objects of Python classes among them, to
	// which alone a look for the owner of a file has to go.
	queuedHolders atomic.Int32
	// added changes when something comes to queue or batch, or becomes bare there.
	added atomic.Uint64
	// idleEnded says that the collector of an idle run has stopped since something
	// came to queue (idleEnds). mu guards it.
	idleEnded bool

	// The rest is guarded by the GIL.

	// batchAt is the number of entries that have left the front of batch, batches
	// changes when entries come to it or move in it, and holes is the number of
	// the empty ones.
	batchAt, batches, holes int
	// deferred is set when an entry waits for a finalizer that runs (streamInUse).
	deferred bool

	// active is the number of finalizers that the threads run now, and started
	// that of all that have begun.
	active  int
	started uint64

	// walks counts the calls of runQueueWhere, for tests.
	walks uint64
	// waiting says that runQueueWhere left one that waits for a writer.
	waiting bool

	// droppedState is what the search for dropped objects keeps
	// (dropped.go).
	droppedState

	// daemons is the list of the thread states of the threads that still
	// ran when the interpreter's finalization started, whose frames keep
	// what they hold (finalizationOrder).
	daemons *ThreadState

	// registry holds a weak pointer to each object that has a finalizer,
	// oldest first unless unsorted is set. Dead entries are dropped when it
	// grows.
	registry []finEntry
	// registryPass says when to drop its entries of freed objects.
	registryPass tablePass
	unsorted     bool
	nextSeq      uint64
	// sysStreams are the standard streams that the sys module held at a
	// collection of the finalization (shutdownCollectionFinds).
	sysStreams []*Object

	// stdioSeq is the last sequence number made before the standard
	// streams were made: finalizeLiveObjects leaves what has a number up
	// to it for after the modules are gone.
	stdioSeq uint64

	// releases is the number of the releases of handles
	// (finalizerReleaseRegistered) that their objects' cleanups have not
	// queued yet. A cleanup may decrement it on a goroutine of Go's.
	releases atomic.Int64

	// unwind is the last unwinding during which a finalizer ran, and unwindSeq
	// the number of the newest object when that began (finalize_unwind.go).
	unwind    *unwindRun
	unwindSeq uint64
	// unwindRan counts the finalizers that ran during unwindings. Goroutines of
	// Go's read it.
	unwindRan atomic.Uint64
	// unwindDue is set when a finalizer has run since the queue was last
	// empty: runQueue can return before it is.
	unwindDue bool

	asyncReports
}

// objectSet is a set of objects that does not keep them alive (the keys are
// weak; entries of freed objects are dropped as the set grows).
type objectSet struct {
	sync.Mutex
	set map[weak.Pointer[Object]]struct{}
	// pass says when to drop the entries of freed objects.
	pass tablePass
}

// tablePass says when to look through a table of weak pointers for the freed
// objects. weak.Pointer.Value marks the object while a collection marks, so a
// pass at that time keeps all the garbage of the table alive, with what it refers
// to, until the next collection. So the table is looked through right after a
// collection (afterCycle), when it has twice the entries that the last pass left,
// and then not before the next one has ended. It holds at most those and the
// entries made between two collections. The table of a program that comes to no
// safe point after a collection is looked through when an entry is added (full).
type tablePass struct {
	at int
	// cycles is the number of collections that had ended at the last look.
	cycles uint64
	// check is the length from which full reads the number of collections.
	check int
}

// afterCycle reports whether to look through a table of n entries, of least
// or more, when cycles collections have ended.
func (p *tablePass) afterCycle(n, least int, cycles uint64) bool {
	if cycles == p.cycles {
		return false
	}
	p.cycles = cycles
	return n >= max(p.at, least)
}

// full is afterCycle for a table that gets one more entry.
func (p *tablePass) full(n, least int) bool {
	if n < max(p.at, p.check, least) {
		return false
	}
	p.check = 2 * n
	return p.afterCycle(n, least, gcCycles())
}

// done notes that a pass has left n entries.
func (p *tablePass) done(n int) { p.at, p.check = 2*n, 0 }

// gcCycles returns the number of Go's collections that have ended.
func gcCycles() uint64 {
	sample := []metrics.Sample{{Name: "/gc/cycles/total:gc-cycles"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return sample[0].Value.Uint64()
}

// prune drops the entries of freed objects. The caller holds f's mutex.
func (f *objectSet) prune() {
	for wp := range f.set {
		if wp.Value() == nil {
			delete(f.set, wp)
		}
	}
	f.pass.done(len(f.set))
}

// add puts obj in the set.
func (f *objectSet) add(obj Value) {
	f.Lock()
	defer f.Unlock() // with_lock.go
	if f.set == nil {
		f.set = make(map[weak.Pointer[Object]]struct{})
	}
	if f.pass.full(len(f.set), 1024) {
		f.prune()
	}
	f.set[weak.Make(obj.O)] = struct{}{}
}

// has reports whether obj is in the set.
func (f *objectSet) has(obj Value) bool {
	f.Lock()
	defer f.Unlock()
	if len(f.set) == 0 {
		return false
	}
	_, ok := f.set[weak.Make(obj.O)]
	return ok
}

// finalizedObjects is the set of the objects whose tp_finalize has run:
// CPython's _PyGC_FINALIZED flag, which orochi's objects have no room for.
var finalizedObjects objectSet

// releasedObjects is the set of the io objects and sockets whose Go
// finalizers a close took off (finalizerRelease).
var releasedObjects objectSet

// markFinalized records that obj has been finalized.
func markFinalized(obj Value) { finalizedObjects.add(obj) }

// isFinalizedObject reports whether obj has been finalized.
func isFinalizedObject(obj Value) bool { return finalizedObjects.has(obj) }

// _PyGC_FINALIZED reports whether tp_finalize of obj has run. (orochi:
// CPython's is a flag of the collector's header of the object.)
func _PyGC_FINALIZED(obj Value) bool { return isFinalizedObject(obj) }

// finalizerAllocated registers obj, a new instance of t, which has a
// tp_finalize (PyType_GenericAlloc calls it), when its finalizer is one to
// run.
func finalizerAllocated(ts *ThreadState, t *TypeObject, obj Value) {
	kind := finalizerKindOf(t)
	if kind == finNone {
		return
	}
	registerFinalizer(ts, obj, kind, true)
}

// codeGenFinalizable reports whether closing a generator, coroutine or async
// generator of code that is collected suspended can have an effect that a
// program sees: it is suspended at a yield that an exception handler (a
// try, a with) covers, so closing it runs the handler's code. An async
// generator is always one, as its finalizer hook (sys.set_asyncgen_hooks)
// is called; it is tracked when its hooks are initialized, at its first
// __anext__, asend, athrow or aclose (async_gen_init_hooks). (CPython
// finalizes every generator, but closing one that is not inside a handler
// only frees it. A coroutine that was never awaited is found apart from this:
// see coroutineCreated.)
func codeGenFinalizable(code *PyCodeObject) bool {
	known := code.coGenFinalize.Load()
	return known != 1 && (known == 2 || codeGenFinalizableSlow(code))
}

// codeGenFinalizableSlow finds the result of codeGenFinalizable and keeps it
// in code.
func codeGenFinalizableSlow(code *PyCodeObject) bool {
	yes := code.coFlags&CO_ASYNC_GENERATOR != 0
	for pc := range code.code {
		if yes {
			break
		}
		if code.code[pc].Op == bytecode.OpYield && yieldHandlerObservable(code, pc) {
			yes = true
		}
	}
	if yes {
		code.coGenFinalize.Store(2)
	} else {
		code.coGenFinalize.Store(1)
	}
	return yes
}

// finalizerRelease takes the Go finalizer off obj, an io object, a socket or
// a scandir iterator that has just been closed, if its type's tp_finalize is
// f (iobase_finalize, sock_finalize or ScandirIterator_finalize, which do
// nothing to a closed object): the object is then
// freed by the next collection, without a trip through the finalizer queue.
// A type that has its own `__del__` keeps its finalizer. The registry's
// entry stays until its object is freed; the finalization at exit finds
// the object closed.
func finalizerRelease(obj Value, f destructor) {
	if isFunc(Py_TYPE(obj).TpFinalize, f) {
		runtime.SetFinalizer(obj.O, nil)
		releasedObjects.add(obj)
	}
}

// codeHandlerAt returns the handler that covers pc, or nil.
func codeHandlerAt(code *PyCodeObject, pc int) *bytecode.Handler {
	for i := range code.coExceptiontable {
		h := &code.coExceptiontable[i]
		if int(h.Start) <= pc && pc < int(h.End) {
			return h
		}
	}
	return nil
}

// yieldHandlerObservable reports whether closing a generator that is
// suspended at the Yield at pc runs code that a program sees: a handler
// that is not one of the two that do nothing when a generator is closed in
// them. Those are the one that covers a whole generator and turns a
// StopIteration that escapes it into a RuntimeError (CPython's exception
// depth 1 of a generator's RESUME), and the one that an await or a yield
// from has at its yield (CLEANUP_THROW), which closes the iterator that the
// generator delegates to (that is, finalizing a generator that is that
// iterator does it by itself) and then goes on to the handler that covers
// the CLEANUP_THROW.
func yieldHandlerObservable(code *PyCodeObject, pc int) bool {
	for steps := 0; steps <= len(code.coExceptiontable); steps++ {
		h := codeHandlerAt(code, pc)
		if h == nil || int(h.Target) >= len(code.code) {
			return false
		}
		in := code.code[h.Target]
		switch {
		case in.Op == bytecode.OpCleanupThrow:
			pc = int(h.Target)
		case in.Op == bytecode.OpIntrinsic1 && in.C == INTRINSIC_STOPITERATION_ERROR:
			return false
		default:
			return true
		}
	}
	return false
}

// genFinishedForFinalizer reports whether o is a generator, coroutine or
// async generator that has finished, which needs no finalization. It is
// called by Go's finalizer on an object that nothing else refers to.
func genFinishedForFinalizer(o *Object) bool {
	switch o.ObType {
	case &PyGen_Type, &PyCoro_Type, &PyAsyncGen_Type:
		return FRAME_STATE_FINISHED(cast[PyGenObject](o).giFrameState)
	}
	return false
}

// registerFinalizer registers obj, an object whose type has a tp_finalize,
// of the given kind, with the interpreter of ts. goFinalizer says whether
// to give it a Go finalizer, which queues it for finalization when Go finds
// it unreachable; without one the object is finalized only at the
// interpreter's exit, if it is then alive.
func registerFinalizer(ts *ThreadState, obj Value, kind finKind, goFinalizer bool) {
	fs := &ts.interp.fin
	fs.nextSeq++
	fs.register(ts, obj, kind, goFinalizer, fs.nextSeq)
}

// register is registerFinalizer for an object with the number seq in the
// order of creation, which the generators and coroutines got when they were
// made (trackYoung).
func (fs *finalizerState) register(ts *ThreadState, obj Value, kind finKind, goFinalizer bool, seq uint64) {
	if len(fs.registry) == cap(fs.registry) && fs.registryPass.full(len(fs.registry), 64) {
		fs.compactRegistry()
	}
	if n := len(fs.registry); n > 0 && fs.registry[n-1].seq > seq {
		fs.unsorted = true
	}
	e := finEntry{wp: weak.Make(obj.O), seq: seq, kind: kind, goFinalizer: goFinalizer}
	fs.registry = append(fs.registry, e)
	fs.noteHolder(obj, &e)
	if goFinalizer {
		setGoFinalizer(ts, obj, seq)
	}
}

// finalizerSwap gives the Go finalizers of a and b, two objects that were
// just made and have one each, the place of the other in the order in which the
// finalizers of one collection run: C drops a, the newer one, before b.
func finalizerSwap(ts *ThreadState, a, b Value) {
	fs := &ts.interp.fin
	var ea, eb *finEntry
	for i := len(fs.registry) - 1; i >= 0 && (ea == nil || eb == nil); i-- {
		switch e := &fs.registry[i]; e.wp.Value() {
		case a.O:
			ea = e
		case b.O:
			eb = e
		}
	}
	if ea == nil || eb == nil || !ea.goFinalizer || !eb.goFinalizer {
		return
	}
	wi := interpreterWeakPointer(ts.interp)
	aSeq, bSeq := ea.seq, eb.seq
	runtime.SetFinalizer(a.O, nil)
	runtime.SetFinalizer(b.O, nil)
	runtime.SetFinalizer(a.O, func(o *Object) { finalizerEnqueue(wi, o, bSeq) })
	runtime.SetFinalizer(b.O, func(o *Object) { finalizerEnqueue(wi, o, aSeq) })
}

// setGoFinalizer gives obj, an object of the registry, its Go finalizer.
func setGoFinalizer(ts *ThreadState, obj Value, seq uint64) {
	wi, maker := interpreterWeakPointer(ts.interp), ts.id
	runtime.SetFinalizer(obj.O, func(o *Object) { finalizerEnqueueMade(wi, o, seq, maker) })
}

// armed reports whether e's object is alive and still has a Go finalizer
// that can run its tp_finalize: one that neither a close (finalizerRelease)
// nor the finalization at exit (finalizeLiveObjects) took off, of an object
// not finalized yet, which is not a generator that has finished, nor a FileIO
// without an open file (unopenedFileIO). Once an
// object's Go finalizer has run, the object is queued, and Go has cleared
// e's weak pointer.
func (e *finEntry) armed() bool {
	if !e.goFinalizer {
		return false
	}
	o := e.wp.Value()
	if o == nil || genFinishedForFinalizer(o) {
		return false
	}
	switch o.ObType {
	case &PyGen_Type, &PyCoro_Type:
		if gen := cast[PyGenObject](o); !gen.giHooksInited || !genNeedsFinalizer(gen) {
			return false // it has started since, or is a task's (settleCoroutines)
		}
	default:
		if unopenedFileIO(o) {
			return false
		}
	}
	v := Value{O: o}
	return !isFinalizedObject(v) && !releasedObjects.has(v)
}

// armedExcept reports whether an object of the registry other than those
// of held is armed (finEntry.armed).
func (fs *finalizerState) armedExcept(held []*Object) bool {
	for i := range fs.registry {
		e := &fs.registry[i]
		if e.armed() && !slices.Contains(held, e.wp.Value()) {
			return true
		}
	}
	return false
}

// armedVisible is armedExcept without the objects whose finalizers do nothing
// that a program can see at the finalization of the interpreter
// (registerFinalizerIdle).
func (fs *finalizerState) armedVisible(ts *ThreadState, held []*Object) bool {
	for i := 0; i < len(fs.registry); i++ {
		e := &fs.registry[i]
		o := e.wp.Value()
		if o == nil || !e.armed() || slices.Contains(held, o) {
			continue
		}
		if idle := finalizerIdles[funcPtr(o.ObType.TpFinalize)]; idle == nil || !idle(ts, o) {
			return true
		}
	}
	return false
}

// passTables looks through the tables of weak pointers that have grown, once
// after each collection of Go's: when a thread sweeps the frames or runs the
// finalizers that it queued, whichever comes first.
func (fs *finalizerState) passTables() {
	cycles := gcCycles()
	if fs.registryPass.afterCycle(len(fs.registry), 64, cycles) {
		fs.compactRegistry()
	}
	for _, f := range []*objectSet{&finalizedObjects, &releasedObjects} {
		with_lock(f, func() {
			if f.pass.afterCycle(len(f.set), 1024, cycles) {
				f.prune()
			}
		})
	}
}

// compactRegistry drops the entries of freed and queued objects.
func (fs *finalizerState) compactRegistry() {
	live := fs.registry[:0]
	for _, e := range fs.registry {
		if e.wp.Value() != nil {
			live = append(live, e)
		}
	}
	fs.unqueued = fs.unqueued || len(live) != len(fs.registry)
	fs.compactHolders()
	clear(fs.registry[len(live):])
	fs.registry = live
	fs.registryPass.done(len(live))
}

// finalizerEnqueue is what the Go finalizer of an object does: it runs on a
// goroutine of the Go runtime, so it only queues the object and schedules
// the queue's run on the interpreter's threads.
func finalizerEnqueue(wi weak.Pointer[Interpreter], o *Object, seq uint64) {
	finalizerEnqueueMade(wi, o, seq, 0)
}

// finalizerEnqueueMade is finalizerEnqueue for an object that the thread state
// with the number maker has made.
func finalizerEnqueueMade(wi weak.Pointer[Interpreter], o *Object, seq, maker uint64) {
	run_guard_of(wi, func() {
		interp := wi.Value()
		if interp == nil || genFinishedForFinalizer(o) {
			return
		}
		interp.fin.enqueue(interp, finQueued{o: o, seq: seq, maker: maker})
		unwindQueued(interp)
	})
}

// finalizerEnqueueAction queues action to run with the GIL on a thread of
// the interpreter that wi points to, at the safe point where the finalizers
// that Go queued run (runPendingFinalizers), after the finalizers of its
// batch. A cleanup of Go's runtime (runtime.AddCleanup), which runs on a
// goroutine that must not run Python code, calls it to release what C
// releases in a type's tp_dealloc when the release needs the GIL (the
// statements, cursors and blobs of _sqlite3). gc.collect() runs the actions
// of the objects it finds, as it runs their finalizers. Those with a lower
// rank run first. runs says what action runs.
func finalizerEnqueueAction(wi weak.Pointer[Interpreter], rank uint8, runs actionKind, action func(ts *ThreadState)) {
	run_guard_of(wi, func() {
		if interp := wi.Value(); interp != nil {
			interp.fin.enqueue(interp, finQueued{seq: math.MaxUint64 - math.MaxUint8 + uint64(rank), action: action, runs: runs})
		}
	})
}

// finalizerReleaseRegistered records that an object of ts's interpreter has
// a cleanup that will call finalizerEnqueueRelease once, so that the
// finalization of the interpreter collects while the object is there
// (shutdownCollectionFinds).
func finalizerReleaseRegistered(ts *ThreadState) { ts.interp.fin.releases.Add(1) }

// finalizerEnqueueRelease is finalizerEnqueueAction for a cleanup that
// finalizerReleaseRegistered has counted.
func finalizerEnqueueRelease(wi weak.Pointer[Interpreter], rank uint8, runs actionKind, action func(ts *ThreadState)) {
	finalizerEnqueueAction(wi, rank, runs, action)
	if interp := wi.Value(); interp != nil {
		interp.fin.releases.Add(-1)
	}
}

// enqueue appends q to the queue of interp's finalizers and, when the queue
// was empty, schedules its run on the threads of interp.
func (fs *finalizerState) enqueue(interp *Interpreter, q finQueued) {
	fs.mu.Lock()
	first := len(fs.queue) == 0
	idle := first || fs.idleEnded
	fs.idleEnded = false
	if q.o != nil && q.o.ObType.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		q.holder = true
		fs.queuedHolders.Add(1)
	}
	fs.queue = append(fs.queue, q)
	fs.nqueued.Add(1)
	fs.added.Add(1)
	fs.mu.Unlock()
	if first {
		scheduleGCAll(interp)
	}
	if idle {
		idle_queue(interp)
	}
}

// idleEnds is called when the collector of an idle run stops. seen is the value that
// added had when it looked at the queue. idleEnds reports whether nothing has come
// since. What comes next then starts the collector again (idle_queue), also when
// something stays queued that it cannot run.
func (fs *finalizerState) idleEnds(seen uint64) bool {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.idleEnded = fs.added.Load() == seen
	return fs.idleEnded
}

// runPendingFinalizers calls tp_finalize of the objects that the Go
// finalizers have queued, on ts, a thread of their interpreter that holds
// the GIL (_Py_RunGC and gc.collect() call it). It returns the number of
// objects finalized. A finalizer can itself reach the eval breaker and so
// _Py_RunGC again; that nested call returns while this one runs, and the
// objects queued meanwhile are run here, in order.
func runPendingFinalizers(ts *ThreadState) int {
	n := runFinalizerQueue(ts, false)
	if later := ts.interp.fin.releaseLater; later != nil {
		later(ts)
	}
	return n
}

// runFinalizerQueue is runPendingFinalizers. With yield it stops before the
// next object when a signal has arrived whose handler ts is to run
// (_Py_RunGC): the objects that are left stay queued.
func runFinalizerQueue(ts *ThreadState, yield bool) int {
	if ts.unwinds {
		return 0
	}
	fs := &ts.interp.fin
	if th := ts.greenlets; th != nil && len(th.dropped) != 0 {
		th.endDropped(ts)
	}
	rests := yield && fs.rests(ts)
	fs.mu.Lock()
	if rests || fs.running || len(fs.queue)+len(fs.batch) == 0 {
		fs.mu.Unlock()
		if yield && ts.finalizers == 0 {
			return fs.runOwn(ts) + fs.runBehind(ts)
		}
		return 0
	}
	fs.running = true
	fs.pass++
	ts.finalizerPass = fs.pass
	fs.mu.Unlock()
	fs.passTables()
	defer fs.endPass(ts)
	return fs.runQueue(ts, yield)
}

// runBehind runs what waits behind a finalizer that the pass of another thread runs,
// which can be slow: the finalizers that run no Python code, as what a dropped file
// object holds is large, and the notes about the collections, so that the unwinding
// goes on (finalize_unwind.go).
func (fs *finalizerState) runBehind(ts *ThreadState) int {
	n := fs.runQueueNative(ts)
	if fs.unwindDue {
		fs.unwindDue = false
		fs.unwindIfGrown(ts)
	}
	if fs.queued(func(q finQueued) bool { return q.note() }) {
		fs.runQueueWhere(ts, (*finQueued).note, func(time.Duration, bool) bool { return false })
	}
	return n
}

// note reports whether q is a note that a collection has ended.
func (q *finQueued) note() bool { return q.collected || q.unwound != nil }

// queued reports whether is accepts an entry of the queue.
func (fs *finalizerState) queued(is func(q finQueued) bool) bool {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return slices.ContainsFunc(fs.batch, is) || slices.ContainsFunc(fs.queue, is)
}

// endPass ends the pass of ts over the queue: at its end, or when a finalizer
// switches to another greenlet, whose code may need the queue. Such a pass does
// not go on when the finalizer has returned.
func (fs *finalizerState) endPass(ts *ThreadState) {
	if ts.finalizerPass == 0 {
		return
	}
	fs.mu.Lock()
	if fs.running && fs.pass == ts.finalizerPass {
		fs.running = false
	}
	fs.mu.Unlock()
	ts.finalizerPass = 0
}

// finalizeBehindDaemons is called when the finalization of the interpreter of ts has
// taken the other threads off it. One of them can be in a finalizer or in a callback of a
// weak reference that does not end. The pass that it was in is over, and ts runs what
// has waited behind it.
func finalizeBehindDaemons(ts *ThreadState) {
	fs := &ts.interp.fin
	if fs.daemons == nil {
		return
	}
	fs.mu.Lock()
	if fs.pass != ts.finalizerPass {
		fs.running = false
	}
	fs.mu.Unlock()
	gcstate := &ts.interp.gc
	gcstate.weakrefMu.Lock()
	if gcstate.weakrefPass != ts.weakrefPass {
		gcstate.weakrefRunning = false
	}
	gcstate.weakrefMu.Unlock()
	runPendingFinalizers(ts)
	runPendingWeakrefCallbacks(ts)
}

// left returns the objects whose finalizers wait, and those that threads finalize:
// their entries in the registry no longer refer to them.
func (fs *finalizerState) left(interp *Interpreter) []*Object {
	var objs []*Object
	fs.mu.Lock()
	for _, list := range [][]finQueued{fs.batch, fs.queue} {
		for _, q := range list {
			if q.o != nil {
				objs = append(objs, q.o)
			}
		}
	}
	fs.mu.Unlock()
	return append(objs, finalizedNow(interp, nil)...)
}

// finalizedNow returns the objects that the threads of interp finalize, but except,
// also those that the finalization has taken off it.
func finalizedNow(interp *Interpreter, except *ThreadState) (objs []*Object) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for _, head := range []*ThreadState{interp.threads.head, interp.fin.daemons} {
		for t := head; t != nil; t = t.next {
			for c := t.finalizing; c != nil && t != except; c = c.outer {
				if c.o != nil {
					objs = append(objs, c.o)
				}
			}
		}
	}
	return objs
}

// sortBySeq puts the oldest object first.
func sortBySeq(list []finQueued) {
	slices.SortStableFunc(list, func(a, b finQueued) int { return cmp.Compare(a.seq, b.seq) })
}

// runQueue calls the finalizers of the queue, one after the other, until
// none is left, or with yield until a handler is to run (runFinalizerQueue) or
// ts has waited for a collection. A thread that needs one done meanwhile takes
// from the same batch. While a greenlet is unwound (greenletThread.end) it does
// nothing: a finalizer in Python code would end where it begins.
func (fs *finalizerState) runQueue(ts *ThreadState, yield bool) int {
	n := 0
	share := yield && otherThreads(ts)
	for {
		if ts.unwinds || yield && signalHandlersPending(ts) {
			return n
		}
		q, ok := fs.next(ts)
		if !ok {
			if fs.mergeQueue(ts, true) {
				continue
			}
			if fs.unwindDue {
				fs.unwindDue = false
				fs.unwindIfGrown(ts)
			}
			return n
		}
		if PyThreadState_CancelPending(ts) && q.dropPython() { // see dropInterrupted
			ts.cancel.leftOut = true
			if q.empty() {
				n++
				continue
			}
		}
		var start time.Time
		if share && q.maker != 0 && q.maker != ts.id {
			start = time.Now()
		}
		waited := q.run(ts)
		if ts.finalizerPass == 0 { // endPass
			if fs.finalizerQueueLen() != 0 {
				_Py_ScheduleGC(ts)
			}
			return n + 1
		}
		if waited && yield {
			// Other threads, a signal and the end of a Run have their turn
			// before what the collection queued.
			if fs.finalizerQueueLen() != 0 {
				_Py_ScheduleGC(ts)
			}
			return n
		}
		if !q.collected && q.unwound == nil {
			n++
		}
		if !start.IsZero() && fs.handOver(ts, time.Since(start)) {
			return n
		}
	}
}

// otherThreads reports whether the interpreter of ts has another thread.
func otherThreads(ts *ThreadState) bool {
	HEAD_LOCK(ts.interp)
	defer HEAD_UNLOCK(ts.interp)
	head := ts.interp.threads.head
	return head != nil && head.next != nil
}

// handOver ends the pass of ts when the finalizer of an object that another
// thread made was slow. With a reference count that thread would have waited for
// it. The next one is for the other threads, and ts takes none for as long as this
// one took (rests). When none of them wants to run, ts goes on: they may all wait for
// what the next one does, and ts for them. A thread runs those of the objects that it
// made itself, also during the pass of another one (runOwn): so one that drops objects
// faster than their finalizers run waits for them, and the queue does not grow.
func (fs *finalizerState) handOver(ts *ThreadState, took time.Duration) bool {
	if took < slowFinalizer || !fs.othersRun(ts) {
		return false
	}
	took = min(took, time.Second)
	ts.finalizersRest = time.Now().Add(took)
	wi := interpreterWeakPointer(ts.interp)
	wake := func() {
		if interp := wi.Value(); interp != nil && interp.fin.finalizerQueueLen() != 0 {
			scheduleGCAll(interp)
			idle_queue(interp)
		}
	}
	wake()
	time.AfterFunc(took, func() { run_guard_of(wi, wake) })
	return true
}

// othersRun reports whether another thread waits for the GIL and will look at the
// queue once it has it.
func (fs *finalizerState) othersRun(ts *ThreadState) bool {
	HEAD_LOCK(ts.interp)
	defer HEAD_UNLOCK(ts.interp)
	for t := ts.interp.threads.head; t != nil; t = t.next {
		if t != ts && t.wantsGIL.Load() && t.finalizers == 0 && !t.idleCollector && !fs.rests(t) {
			return true
		}
	}
	return false
}

// rests reports whether ts leaves the queue to the other threads (handOver).
func (fs *finalizerState) rests(ts *ThreadState) bool {
	if ts.finalizersRest.IsZero() {
		return false
	}
	if time.Now().Before(ts.finalizersRest) {
		return true
	}
	ts.finalizersRest = time.Time{}
	return false
}

// runOwn runs the finalizers of the objects in the queue that ts made.
func (fs *finalizerState) runOwn(ts *ThreadState) int {
	if !fs.queued(func(q finQueued) bool { return q.maker == ts.id }) {
		return 0
	}
	return fs.runQueueWhere(ts, func(q *finQueued) bool { return q.maker == ts.id },
		func(time.Duration, bool) bool { return false })
}

// next takes the entry off batch that the pass of ts runs next: the first one but
// those that close a stream that a finalizer uses now. What is left of them in the end
// runs after that finalizer (finQueued.run).
func (fs *finalizerState) next(ts *ThreadState) (q finQueued, ok bool) {
	waiting := false
	for i := range fs.batch {
		q := &fs.batch[i]
		if q.empty() {
			continue
		}
		if q.late && waiting || fs.streamInUse(ts, q.o) {
			fs.deferred, waiting = true, true
			continue
		}
		return fs.takeNext(i), true
	}
	return finQueued{}, false
}

// addBatch puts list at the end of batch. The caller holds mu.
func (fs *finalizerState) addBatch(list []finQueued) {
	if len(list) == 0 {
		return
	}
	if len(fs.batch) == 0 {
		fs.batch = list
	} else {
		fs.batch = append(fs.batch, list...)
	}
	fs.batches++
}

// takeNext is take for a caller that does not hold mu.
func (fs *finalizerState) takeNext(i int) finQueued {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.take(i)
}

// take takes the entry i off batch. The caller holds mu.
func (fs *finalizerState) take(i int) finQueued {
	q := fs.batch[i]
	fs.batch[i] = finQueued{}
	fs.holes++
	fs.nqueued.Add(-1)
	if q.holder {
		fs.queuedHolders.Add(-1)
	}
	fs.trimBatch()
	return q
}

// trimBatch drops the empty entries at the front of batch, and all of them when most
// entries are empty: a slow finalizer can keep the ones behind it waiting for long.
func (fs *finalizerState) trimBatch() {
	if fs.holes > 64 && 2*fs.holes > len(fs.batch) && !fs.batch[0].empty() {
		fs.batchAt += len(fs.batch)
		// A new slice, as queuedNeeds reads the old one without mu.
		fs.batch = slices.DeleteFunc(slices.Clone(fs.batch), func(q finQueued) bool { return q.empty() })
		fs.holes = 0
		fs.batches++
		return
	}
	n := 0
	for n < len(fs.batch) && fs.batch[n].empty() {
		n++
	}
	fs.batch = fs.batch[n:]
	fs.batchAt += n
	fs.holes -= n
	if len(fs.batch) == 0 {
		fs.batch = nil
	}
}

// empty reports whether q is an entry of batch that a thread has taken.
func (q *finQueued) empty() bool {
	return q.o == nil && q.action == nil && !q.note()
}

// dropInterrupted takes the finalizers in Python code and the callbacks of
// weak references off the queues when ts is about to raise the interrupt of its
// cancelled Run. Each of them would raise it where it starts, and the except
// and finally blocks of the program would wait for them within their grace. The
// objects count as finalized. What such an object has to give back stays in the
// queue (finalizeBare). A weakref.finalize object whose callback does not
// run stays registered: weakref calls it at the exit of the interpreter.
//
// runQueue and weakrefCall.run do the same for what they come to while the
// interrupt is due.
func (fs *finalizerState) dropInterrupted(ts *ThreadState) {
	if fs.finalizerQueueLen() != 0 {
		with_lock(&fs.mu, func() {
			if fs.running {
				return
			}
			for i := range fs.batch {
				if q := &fs.batch[i]; q.dropPython() && q.empty() {
					fs.holes++
					fs.nqueued.Add(-1)
				}
			}
			fs.trimBatch()
			n := len(fs.queue)
			for i := range fs.queue {
				fs.queue[i].dropPython()
			}
			fs.queue = slices.DeleteFunc(fs.queue, func(q finQueued) bool { return q.empty() })
			fs.nqueued.Add(int32(len(fs.queue) - n))
			holders := 0
			for _, list := range [][]finQueued{fs.batch, fs.queue} {
				for i := range list {
					if list[i].holder {
						holders++
					}
				}
			}
			fs.queuedHolders.Store(int32(holders))
			fs.added.Add(1) // for runQueueNative: what is bare is native
		})
	}
	dropPendingWeakrefCallbacks(ts.interp)
}

// dropPython reports whether the finalizer of q is Python code or ends in Python
// code: a __del__ method, a generator, a memoryview, or a report. If so, that code
// does not run any more: q is then empty, or bare when its object has something to
// give back.
func (q *finQueued) dropPython() bool {
	switch {
	case q.o == nil:
		if q.runs != actionReport {
			return false
		}
	case q.bare || !pythonFinalizer(q.o):
		return false
	default:
		markFinalized(Value{O: q.o})
		if hasBareFinalizer(q.o) {
			q.bare = true
			return true
		}
	}
	*q = finQueued{}
	return true
}

// hasBareFinalizer reports whether the finalizer of o, which is Python code
// (pythonFinalizer), also gives something back that nothing else does: the buffer
// of a memoryview, or the open descriptor of a file object or a socket whose class
// has a __del__ method.
func hasBareFinalizer(o *Object) bool {
	return o.ObType == &PyMemoryView_Type || run_has_descriptor(Value{O: o})
}

// finalizeBare does the part of the finalizer of o that is not Python code, for a
// cancelled Run, which leaves out the rest: the object under a memoryview gets its
// buffer back without a call of its method __release_buffer__, and a descriptor is
// closed, as the __del__ method of the base class would do.
func finalizeBare(ts *ThreadState, o Value) {
	if !Py_IS_TYPE(o, &PyMemoryView_Type) {
		run_close_descriptor(ts, o)
		return
	}
	outer := ts.bareRelease
	ts.bareRelease = true
	defer func() { ts.bareRelease = outer }()
	_memory_release(ts, _PyMemoryView_CAST(o))
}

// pythonFinalizer reports whether the finalizer of o is a __del__ method or
// that of a generator, a task, a future or a memoryview. Those of file objects, sockets and
// other handles are not Python code, though they call some for some objects.
func pythonFinalizer(o *Object) bool {
	f := o.ObType.TpFinalize
	return isFunc(f, slot_tp_finalize) || isFunc(f, _PyGen_Finalize) ||
		isFunc(f, TaskObj_finalize) || isFunc(f, FutureObj_finalize) ||
		o.ObType == &PyMemoryView_Type
}

// runQueueNative is runQueue for the objects whose finalizers run no Python
// code (finQueued.native). The others stay queued.
func (fs *finalizerState) runQueueNative(ts *ThreadState) int {
	// Each finalizer that uses a file looks here, and the queue can be long. The
	// first one runs the rest, and those that it runs leave it to that one.
	if ts.finalizers > 1 {
		return 0
	}
	added := fs.added.Load()
	if ts.noNative == added {
		return 0
	}
	n := fs.runQueueWhere(ts, (*finQueued).native, nil)
	if n == 0 && !fs.waiting {
		ts.noNative = added
	}
	return n
}

// runQueueWhere is runQueue for the objects for which may reports true. It takes
// them off the queue one by one, so while a finalizer runs, another thread sees
// which ones wait and can take the next one. After each it calls after, if there is
// one, with the time that the finalizer took and whether it can be Python code, and
// it ends when after reports true.
func (fs *finalizerState) runQueueWhere(ts *ThreadState, may func(q *finQueued) bool, after func(took time.Duration, python bool) bool) int {
	fs.walks++
	fs.mergeQueue(ts, false)
	n := 0
	// at is the number of the next entry, counted as batchAt is.
	batches, at := fs.batches, fs.batchAt
	waits, waiting := fs.waitsForWriter(ts, may), false
	for {
		if fs.batches != batches {
			// Others may have come before the ones that wait.
			batches, at = fs.batches, fs.batchAt
			waits, waiting = fs.waitsForWriter(ts, may), false
		}
		at = max(at, fs.batchAt)
		i := at - fs.batchAt
		if i >= len(fs.batch) {
			break
		}
		at++
		q := &fs.batch[i]
		if q.empty() {
			continue
		}
		if !may(q) {
			// Such a file can become native with nothing added to the queue.
			waiting = waiting || q.o != nil && nativeOnceUnused(q.o)
			continue
		}
		if waits[q.o] || q.late && waiting {
			waiting = true
			continue
		}
		if fs.streamInUse(ts, q.o) {
			fs.deferred, waiting = true, true
			continue
		}
		python := !q.native()
		if python && (ts.unwinds || after != nil && signalHandlersPending(ts)) {
			continue // the finalizer before it had switched away, or a signal has arrived
		}
		taken := fs.takeNext(i)
		if python && PyThreadState_CancelPending(ts) && taken.dropPython() { // see dropInterrupted
			ts.cancel.leftOut = true
			if taken.empty() {
				n++
				continue
			}
		}
		var start time.Time
		if after != nil {
			start = time.Now()
		}
		waited := taken.run(ts)
		if !taken.collected && taken.unwound == nil {
			n++
		}
		if after != nil && (waited || after(time.Since(start), python)) {
			break
		}
	}
	fs.waiting = waiting
	return n
}

// mergeQueue moves what is in queue to batch, in the order in which it runs, and
// reports whether there was something. What is in batch already runs before it while a
// pass goes on, but for the thread of that pass, for which own is set.
func (fs *finalizerState) mergeQueue(ts *ThreadState, own bool) bool {
	fs.mu.Lock()
	queue := fs.queue
	fs.queue = nil
	if len(queue) != 0 && (own || !fs.running) && len(fs.batch) != 0 {
		// What a former collection found may close a stream for which one of these
		// holds data.
		for _, q := range fs.batch {
			if !q.empty() {
				queue = append(queue, q)
			}
		}
		fs.batchAt += len(fs.batch)
		fs.batch, fs.holes = nil, 0
	}
	fs.mu.Unlock()
	if len(queue) == 0 {
		return false
	}
	sortQueued(ts, queue)
	fs.mu.Lock()
	fs.addBatch(queue)
	fs.mu.Unlock()
	return true
}

// nativeQueued reports whether runQueueNative would run something.
func (fs *finalizerState) nativeQueued() bool {
	return fs.queued(func(q finQueued) bool { return q.native() })
}

// native reports whether the finalizer of q runs no Python code: a release
// of a handle that says so, a socket, or a file object of C all the way down.
func (q *finQueued) native() bool {
	return q.action != nil && q.runs == actionNative || q.bare || q.o != nil && nativeFinalizer(q.o)
}

// finalizerCall is a finalizer that a thread runs: its object (nil for a
// release), the finalizer that it runs in, its number in the order in which
// they began, and the frame that it has interrupted.
type finalizerCall struct {
	o     *Object
	outer *finalizerCall
	n     uint64
	frame *_PyInterpreterFrame
}

// run calls the finalizer of q. It returns whether ts has waited for a
// collection with the GIL (unwindNext).
func (q *finQueued) run(ts *ThreadState) (waited bool) {
	fs := &ts.interp.fin
	// orochi: their steps are counted apart (steps.go).
	steps_enter_collector(ts)
	fs.started++
	call := finalizerCall{o: q.o, outer: ts.finalizing, n: fs.started, frame: ts.currentFrame}
	ts.finalizing = &call
	interrupted := ts.lateFrame
	ts.lateFrame = ts.currentFrame
	fs.active++
	ts.finalizers++
	defer func() {
		if !_PyThreadState_IsAttached(ts) {
			return // the interpreter has ended, and with it the thread, without the GIL
		}
		ts.finalizing = call.outer
		ts.lateFrame = interrupted
		ts.finalizers--
		steps_leave_collector(ts)
		fs.active--
		if fs.deferred {
			fs.deferred = false
			scheduleGCAll(ts.interp)
		}
	}()
	switch {
	case q.collected:
		fs.afterCollection(ts)
	case q.unwound != nil:
		waited = fs.unwindNext(ts, q.unwound)
	case q.action != nil:
		q.action(ts)
	case q.bare:
		finalizeBare(ts, Value{O: q.o})
	default:
		fs.unwindFinalized(q.seq)
		finalizeObject(ts, Value{O: q.o})
	}
	return waited
}

// finalizeObject calls tp_finalize of obj unless it has been called
// already (PyObject_CallFinalizer: tp_finalize is called once).
func finalizeObject(ts *ThreadState, obj Value) {
	finalize := Py_TYPE(obj).TpFinalize
	if Py_IS_TYPE(obj, &PyMemoryView_Type) {
		finalize = memoryview_finalize // not in the type, where it would be a __del__
	}
	if finalize == nil || isFinalizedObject(obj) {
		return
	}
	finalizerRestoreWeakrefs(ts, obj)
	// The flag is set before tp_finalize runs, as CPython 3.15 does, so
	// that gc.is_finalized(obj) is true inside __del__.
	markFinalized(obj)
	finalize(ts, obj)
	if !isFunc(finalize, slot_tp_finalize) && PyThreadState_CancelPending(ts) && run_has_descriptor(obj) {
		// The interrupt has ended the method close() of a class in Python code.
		run_close_descriptor(ts, obj)
	}
}

// finalizerRestoreWeakrefs points the weak references to obj, which Go
// cleared when it queued obj's finalizer, back at obj (see the top of the
// file).
func finalizerRestoreWeakrefs(ts *ThreadState, obj Value) {
	if !_PyType_SUPPORTS_WEAKREFS(Py_TYPE(obj)) {
		return
	}
	list := *_PyObject_GET_WEAKREFS_LISTPTR(ts, obj)
	if list == nil {
		return
	}
	var wp weak.Pointer[Object]
	for i := range list.refs {
		wr := list.refs[i].Value()
		if wr == nil || wr.wrObject == (weak.Pointer[Object]{}) || wr.wrObject.Value() != nil {
			continue
		}
		if wp == (weak.Pointer[Object]{}) {
			wp = weak.Make(obj.O)
		}
		wr.wrObject = wp
	}
}

// finalizeLiveImports imports warnings when a file object of a class of
// Python code is alive, before the finalization of the interpreter of ts
// makes imports fail: GzipFile.__del__ imports it for its ResourceWarning
// before it closes the file, and would leave the file without its last data
// (as CPython 3.14's does). No other finalizer of the standard library
// imports a module.
func finalizeLiveImports(ts *ThreadState) {
	for i := range ts.interp.fin.registry {
		e := &ts.interp.fin.registry[i]
		if o := e.wp.Value(); o != nil && o.ObType.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 && isFileObject(Value{O: o}) && e.armed() {
			if PyImport_ImportModule(ts, "warnings").IsNULL() {
				PyErr_Clear(ts)
			}
			return
		}
	}
}

// finalizeLiveObjects finalizes the objects of ts's interpreter that are
// registered, still alive and have a sequence number above after (the
// finalization of the interpreter: Py_FinalizeEx, where CPython's module
// teardown drops what the program holds). It runs the queued finalizers
// first, and again for what the finalizers register while it runs.
//
// The order: the objects other than io objects, oldest first (CPython
// drops the globals of a module in the order of the module's dict, and
// collects cycles in the order the objects were made), then the io
// objects, newest first, those with a __del__ (GzipFile) among them; but a
// file object before what it holds, so that it is closed (and flushed into
// the file under it) before the file under it is. What a daemon thread holds
// or uses is left alone (finalizationOrder in finalize_order.go, which has
// both rules).
func finalizeLiveObjects(ts *ThreadState, after uint64) {
	fs := &ts.interp.fin
	done := after
	for round := 0; round < 100; round++ {
		runPendingFinalizers(ts)
		fs.finalizeAsyncObjects(ts)
		if fs.unsorted {
			slices.SortStableFunc(fs.registry, func(a, b finEntry) int { return cmp.Compare(a.seq, b.seq) })
			fs.unsorted = false
		}
		var others, ios []Value
		last := done
		for i := range fs.registry {
			e := &fs.registry[i]
			if e.seq <= done {
				continue
			}
			if e.seq > last {
				last = e.seq
			}
			o := e.wp.Value()
			if o == nil {
				continue
			}
			v := Value{O: o}
			if e.goFinalizer {
				runtime.SetFinalizer(o, nil)
				e.goFinalizer = false
			}
			if e.kind == finIO || isFileObject(v) {
				if !releasedObjects.has(v) {
					ios = append(ios, v)
				}
			} else {
				others = append(others, v)
			}
		}
		if last == done && len(others) == 0 && len(ios) == 0 {
			return
		}
		done = last
		objs, ran := others, false
		if len(ios) != 0 || fs.daemons != nil {
			slices.Reverse(ios)
			objs = finalizationOrder(ts, append(others, ios...))
		}
		for _, v := range objs {
			if ran && isFileObject(v) {
				// What the finalizers so far printed is written before a
				// file over the buffer of a standard stream, as programs
				// put one in sys.stdout, closes that buffer.
				flush_std_files(ts)
				ran = false
			}
			if pythonFinalizer(v.O) && cancel_leave_out(ts) { // see dropInterrupted
				if hasBareFinalizer(v.O) {
					finalizeBare(ts, v)
				}
				continue
			}
			finalizeObject(ts, v)
			ran = ran || !isFileObject(v)
		}
	}
}

// finalizerQueueLen is the number of objects waiting for their finalizers.
func (fs *finalizerState) finalizerQueueLen() int { return int(fs.nqueued.Load()) }

// finalizeCollected runs the finalizers that a collection queued, as
// gc.collect() does: while finalizers run, the objects they release are
// collected again, which queues the finalizers of the objects that those
// objects held and, for the weak references to the finalized objects, their
// callbacks (see the top of the file).
//
// At the finalization of the interpreter (shutdown), a round collects again
// only when the collection can find something (shutdownCollectionFinds).
func finalizeCollected(ts *ThreadState, shutdown bool) {
	fs := &ts.interp.fin
	for round := 0; round < 50; round++ {
		fs.queueDeadReports(ts)
		if runPendingFinalizers(ts) == 0 {
			return
		}
		if shutdown && PyThreadState_CancelPending(ts) {
			return // each round is a collection, however large the heap is
		}
		if shutdown {
			if !shutdownCollectionFinds(ts) {
				return
			}
			shutdownGoCollections.Add(1)
		}
		python_sweep_all_frames(ts)
		fs.demote(ts)
		collectGoGarbage()
	}
}
