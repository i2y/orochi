// orochi's replacement for the reference count that releases a memoryview's
// export of its exporter. CPython: a temporary memoryview's reference count
// drops to zero, memory_dealloc releases the export, and the next resize of
// the bytearray, or close of the mmap, succeeds. orochi has no reference
// counts. For the in-memory exporters (bytearray, array.array and
// io.BytesIO), an exporter that finds exports at that point scans the
// frames of the interpreter's threads:
//
//   - a view or other export holder found in a fast local (whether or not
//     the local is read again), in a cell or free variable, in a temporary
//     register live at the frame's instruction, in the namespace of
//     module-level code, or returned by the method __buffer__ of an object whose
//     buffer a function of Go code holds now (heldBuffers), is the reference
//     whose absence CPython cannot prove either: the export stays, and the
//     operation raises BufferError;
//   - so does one that an object in such a place holds, up to three
//     references away and within a fixed number of objects
//     (memoryview_scan.near): an attribute of self, an item of a local list, a
//     variable of a suspended generator or of a closure;
//   - otherwise the exports of the exporter's memoryviews are all released
//     at once. A memoryview whose export this releases becomes a released
//     memoryview, exactly as if memoryview.release() had run, so its later
//     use raises ValueError.
//
// This deliberately differs from CPython when the only references to the
// view are objects farther from the running code: a deep structure, a long
// list, a global of a module whose frame is not running, an object of a kind
// that near does not look into (a class, an iterator, a bound method,
// an exception), or any of them in a program where a thousand conflicts in a
// row have found none. CPython keeps the
// export and raises BufferError at the resize; orochi cannot distinguish that
// object graph from garbage without a heap collection, so it releases the
// export, proceeds, and the view fails when it is next used. Correct programs are
// unaffected in CPython's terms because CPython raises in exactly those
// cases. mmap and shared memory do not use this rule: releasing a mapping
// under a live view would crash, so they keep the exact collection below.
// -X dev selects the exact collection for every exporter.
//
// The scan costs nothing per memoryview. The exporter counts the master
// exports of its managed buffers (mvExports beside its total exports) and
// stamps each managed buffer with its scan generation; the scan release
// subtracts the count and bumps the generation, which is what makes the
// released views invalid (CHECK_RELEASED in memoryobject.go): there is no
// per-view state, weak pointer or cleanup on this path, so nothing in it
// grows with the heap. mmap and development mode instead use the exact
// collection: python_sweep_all_frames drops the temporaries that the
// active frames no longer read and those of the functions that have
// returned, runtime.GC finds every unreachable tracked
// object, and the export of each dead one is given back as memory_dealloc
// or the holder's deallocator would have, through the per-object export
// states below; the Go cleanup of a tracked object releases the same
// export when the collector finds the object between two conflicts.
//
// Holders of a buffer past the call that acquired it (struct iter_unpack's
// iterator, _sre's scanner, a PickleBuffer) are objects, unlike the
// temporaries: they are tracked with a per-object state in every mode, take
// part in the scan like a memoryview, and give their export back when it is
// released, once, across the explicit release, the scan release and the Go
// cleanup. A memoryview is itself an exporter to them: release() of one that
// a holder still exports uses the exact collection to find out whether the
// holder is alive. The Go cleanup of a holder whose exporter is of another
// type (a class with a __release_buffer__ method, for one) runs no release
// itself, as it has no thread state and no interpreter lock: it queues it
// for a thread of the interpreter, as a finalizer (finalize.go).

package vm

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"
)

// memoryview_counters is the scan-mode bookkeeping of one in-memory
// exporter, in a field of it. Everything in it is written only under the
// interpreter lock: the scan mode has no Go cleanups.
//
//   - mvExports counts the outstanding master exports of the exporter's
//     managed buffers. It is incremented when the first view of a managed
//     buffer is made, and decremented when the managed buffer is released
//     by its views — unless the scan release has already accounted for it,
//     which the generation comparison decides.
//   - gen is the scan generation. The scan release bumps it after giving
//     the exports back; a managed buffer made before then carries the
//     older one, which is what CHECK_RELEASED reads as "released".
//   - resizeType is the exporter type that the diagnostic of a view the
//     scan release invalidated names (memoryobject.go's CHECK_RELEASED), a
//     pointer, which keeps the exporters small.
type memoryview_counters struct {
	mvExports  int64
	gen        int64
	resizeType *string
	// total is the exporter's own export count (bytearray's ob_exports,
	// for one): the scan release subtracts the exports it gives back from
	// it, where CPython's per-view releases each decremented it. Go code
	// exporting the buffer directly keeps counting in it, so those
	// exports still block.
	total *int64
}

// memoryview_exports is the list of the tracked export states of one
// exporter, in a field of it: the views of the exact collection (mmap, and
// every exporter in development mode) and the buffer holders of every
// mode. mu guards the list and the links. A state leaves the list when its
// export is released, by whichever of the explicit release, the Go
// cleanup, the scan release and the exact collection comes first.
type memoryview_exports struct {
	mu   sync.Mutex
	head *memoryview_export_state
}

// memoryview_exporter describes an exporter type whose release slot only
// adjusts counts, so that memoryview_exports.go may call it outside Python
// code: from a Go cleanup, or at an exporter's conflict, where the exporter
// is part way through an operation.
type memoryview_exporter struct {
	release releasebufferproc
	// exports returns the list in the exporter object obj.
	exports func(obj *Object) *memoryview_exports
	// counters returns the scan-mode counts in obj, or nil when the type
	// is exact in every mode (mmap: releasing a mapping under a live view
	// would crash).
	counters func(obj *Object) *memoryview_counters
}

// memoryview_exporters are the types of exporter that the export tracker
// accepts; the exporters register themselves when their type is made
// (bytearrayobject.go, arraymodule.go, bytesio.go, memoryobject.go,
// mmapmodule.go). orochi:
// exporters whose release can run Python keep CPython's finalization
// behavior waiting for finalization support (DESIGN.md, "Finalization").
var memoryview_exporters []memoryview_exporter

func memoryview_register_exporter(release releasebufferproc, exports func(obj *Object) *memoryview_exports, counters func(obj *Object) *memoryview_counters) {
	memoryview_exporters = append(memoryview_exporters, memoryview_exporter{release, exports, counters})
}

// memoryview_exporter_for returns the registration of the exporter obj,
// or nil when its release slot may run Python code (or it is not tracked).
func memoryview_exporter_for(obj Value) *memoryview_exporter {
	if obj.IsNULL() {
		return nil
	}
	release := Py_TYPE(obj).BfReleasebuffer
	if release == nil {
		return nil
	}
	for i := range memoryview_exporters {
		if isFunc(release, memoryview_exporters[i].release) {
			return &memoryview_exporters[i]
		}
	}
	return nil
}

type memoryview_export_kind uint8

const (
	memoryviewExportView memoryview_export_kind = iota
	memoryviewExportUnpackIter
	memoryviewExportSREScanner
	memoryviewExportPickleBuffer
)

// memoryview_export_state is one tracked export of the exact collection or
// of a buffer holder. It is separate from the object whose collection
// releases the export so that the Go cleanup can test and release it
// without keeping that object alive. buffer is a copy of the Py_buffer
// whose export it releases; its Obj keeps the exporter alive while the
// state is alive, but nothing in the state keeps the tracked object itself
// alive. exports is nil for a holder of an exporter whose release slot is
// not one of the count-only ones: no scan looks for it, and its cleanup
// queues the release for a thread of interp (queued).
type memoryview_export_state struct {
	released atomic.Bool
	kind     memoryview_export_kind

	mbuf       *_PyManagedBufferObject
	view       weak.Pointer[PyMemoryViewObject]
	unpackiter weak.Pointer[unpackiterobject]
	scanner    weak.Pointer[ScannerObject]
	pickleBuf  weak.Pointer[PyPickleBufferObject]

	queued bool
	interp weak.Pointer[Interpreter]

	buffer  Py_buffer
	exports *memoryview_exports
	cleanup runtime.Cleanup

	// exporter, exporterN and exportsOf are the holders' (the scanner's,
	// the unpack iterator's and the PickleBuffer's) replacement for
	// buffer.Obj and exports: the Go cleanup of a holder keeps its state
	// reachable, so a state that referred to the exporter, or to the list
	// in it, would keep the exporter alive for as long as the holder lives,
	// and a holder and its exporter that refer to each other (a bytearray
	// with the iterator of a re.finditer() over it as an attribute) would
	// never be collected.
	// They hold the exporter through a weak pointer; once the exporter is
	// gone there is no export to give back. exportsOf is nil for a state
	// that holds them directly.
	exporter  weak.Pointer[Object]
	exporterN uint64
	exportsOf func(obj *Object) *memoryview_exports

	prev   *memoryview_export_state
	next   *memoryview_export_state
	linked bool
}

// alive reports whether the tracked object is still reachable. It is read
// only after a complete collection in the exact path.
func (st *memoryview_export_state) alive() bool {
	switch st.kind {
	case memoryviewExportView:
		return st.view.Value() != nil
	case memoryviewExportUnpackIter:
		return st.unpackiter.Value() != nil
	case memoryviewExportSREScanner:
		return st.scanner.Value() != nil
	case memoryviewExportPickleBuffer:
		return st.pickleBuf.Value() != nil
	}
	return false
}

// exportsList returns the exporter's list of tracked states that st is in,
// or nil when it is in none or its exporter is gone.
func (st *memoryview_export_state) exportsList() *memoryview_exports {
	if st.exportsOf == nil {
		return st.exports
	}
	if obj := st.exporter.Value(); obj != nil {
		return st.exportsOf(obj)
	}
	return nil
}

// exporterValue returns the exporter of st's buffer, or NULL when it is gone.
func (st *memoryview_export_state) exporterValue() Value {
	if st.exportsOf == nil {
		return st.buffer.Obj
	}
	if obj := st.exporter.Value(); obj != nil {
		return Value{O: obj, N: st.exporterN}
	}
	return NULL
}

// releaseBuffer returns the buffer whose export st gives back, or nil when
// the exporter is gone and with it the export. Only the first releaser
// calls it.
func (st *memoryview_export_state) releaseBuffer() *Py_buffer {
	if st.exportsOf != nil {
		obj := st.exporter.Value()
		if obj == nil {
			return nil
		}
		st.buffer.Obj = Value{O: obj, N: st.exporterN}
	}
	return &st.buffer
}

// holdExporterWeakly makes st, the state of a holder of the buffer of an
// exporter that the tracker accepts, refer to the exporter and to its list
// only through a weak pointer (see exportsOf), and returns its list.
func (st *memoryview_export_state) holdExporterWeakly(e *memoryview_exporter) *memoryview_exports {
	obj := st.buffer.Obj
	l := e.exports(obj.O)
	st.exporter = weak.Make(obj.O)
	st.exporterN = obj.N
	st.exportsOf = e.exports
	st.exports = nil
	st.buffer.Obj = NULL
	return l
}

// insert, remove, has, first and firstDead unlock in deferred calls: the goroutine of
// Go's clean-up functions takes the lock too, and would stop for the whole process.

func (l *memoryview_exports) insert(st *memoryview_export_state) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st.prev = nil
	st.next = l.head
	if l.head != nil {
		l.head.prev = st
	}
	l.head = st
	st.linked = true
}

func (l *memoryview_exports) remove(st *memoryview_export_state) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !st.linked {
		return
	}
	if st.prev != nil {
		st.prev.next = st.next
	} else {
		l.head = st.next
	}
	if st.next != nil {
		st.next.prev = st.prev
	}
	st.prev, st.next, st.linked = nil, nil, false
}

// has reports whether st, which was in l, still is.
func (l *memoryview_exports) has(st *memoryview_export_state) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return st.linked
}

// first returns a state of l, or nil.
func (l *memoryview_exports) first() *memoryview_export_state {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.head
}

// firstDead returns a state of l whose object is gone, or whose export somebody gives
// back now, or nil.
func (l *memoryview_exports) firstDead() *memoryview_export_state {
	l.mu.Lock()
	defer l.mu.Unlock()
	for st := l.head; st != nil; st = st.next {
		if st.released.Load() || !st.alive() {
			return st
		}
	}
	return nil
}

// memoryview_dev_mode reports whether the interpreter runs in development
// mode, where every exporter keeps the exact collection.
func memoryview_dev_mode(ts *ThreadState) bool {
	return ts != nil && ts.interp != nil && ts.interp.config.DevMode != 0
}

// memoryview_track is the view constructor's hook. In the scan mode the
// tracking is two writes, once per managed buffer before its first view
// is shared: the export count of the exporter and the scan generation the
// buffer was made at. mmap's mode and development mode track every view
// in the exact collection instead. A view of an object whose class has a method
// __release_buffer__ gets a finalizer, as that of an object with a __del__: the method
// is called when the last view is dropped.
func memoryview_track(ts *ThreadState, mv *PyMemoryViewObject, mbuf *_PyManagedBufferObject) {
	e := memoryview_exporter_for(mbuf.master.Obj)
	if e == nil {
		if memoryview_release_is_method(mbuf.master.Obj) {
			mv.exportState = memoryview_finalized
			registerFinalizer(ts, Value{O: &mv.Object}, finOther, true)
		}
		return
	}
	counters := e.counters(mbuf.master.Obj.O)
	if counters != nil && !memoryview_dev_mode(ts) {
		// The scan mode stamps the managed buffer once, before its first
		// view is shared: slices and casts share it, it keeps the
		// exporter's one master export.
		if mbuf.genSource == nil {
			counters.mvExports++
			mbuf.genSet = counters.gen
			mbuf.genSource = counters
		}
		return
	}
	// The exact collection tracks every view, because a dead view must
	// count against the exports of its managed buffer even while a live
	// view keeps the buffer itself reachable: that is what memory_dealloc
	// does in CPython, and an mbuf-grained weak pointer cannot see it.
	l := e.exports(mbuf.master.Obj.O)
	st := &memoryview_export_state{
		kind:    memoryviewExportView,
		mbuf:    mbuf,
		view:    weak.Make(mv),
		exports: l,
		interp:  interpreterWeakPointer(ts.interp),
	}
	mv.exportState = st
	l.insert(st)
	st.cleanup = runtime.AddCleanup(mv, memoryview_view_cleanup, st)
}

// memoryview_finalized is the exportState of the views that have a finalizer.
var memoryview_finalized = &memoryview_export_state{}

// memoryview_finalize is the finalizer of such a view.
func memoryview_finalize(ts *ThreadState, self Value) { _memory_release(ts, _PyMemoryView_CAST(self)) }

// memoryview_release_is_method reports whether the release of a buffer of obj, which may
// be NULL, calls a method __release_buffer__ in Python code.
func memoryview_release_is_method(obj Value) bool {
	if !obj.IsNULL() && Py_IS_TYPE(obj, &_PyBufferWrapper_Type) {
		obj = PyBufferWrapper_CAST(obj).obj
	}
	return !obj.IsNULL() && isFunc(Py_TYPE(obj).BfReleasebuffer, slot_bf_releasebuffer)
}

// memoryview_hold_buffer notes that a function which ts runs holds the buffer of bw,
// what the method __buffer__ of an object returned: a memoryview that no variable
// refers to. The scan finds it then, until the function releases the buffer or gives it
// to an object that keeps it (memoryview_keep_buffer), which the scan finds as others.
func memoryview_hold_buffer(ts *ThreadState, bw *PyBufferWrapper) {
	bw.holder = ts
	ts.heldBuffers = append(ts.heldBuffers, bw)
}

// memoryview_keep_buffer notes that an object keeps buf after the call that got it.
func memoryview_keep_buffer(buf *Py_buffer) {
	if Py_IS_TYPE(buf.Obj, &_PyBufferWrapper_Type) {
		PyBufferWrapper_CAST(buf.Obj).unhold()
	}
}

// unhold takes bw out of the buffers that functions hold.
func (bw *PyBufferWrapper) unhold() {
	ts := bw.holder
	if ts == nil {
		return
	}
	bw.holder = nil
	if i := slices.Index(ts.heldBuffers, bw); i >= 0 {
		ts.heldBuffers = slices.Delete(ts.heldBuffers, i, i+1)
	}
}

// dropBuffers forgets the buffers after the first n, of functions that have not ended.
func (ts *ThreadState) dropBuffers(n int) {
	for _, bw := range ts.heldBuffers[n:] {
		bw.holder = nil
	}
	clear(ts.heldBuffers[n:])
	ts.heldBuffers = ts.heldBuffers[:n]
}

// memoryview_track_unpackiter starts tracking the buffer of it, a struct
// iter_unpack iterator that keeps it past the call that acquired it.
func memoryview_track_unpackiter(ts *ThreadState, it *unpackiterobject) {
	memoryview_keep_buffer(&it.buf)
	if !memoryview_buffer_has_release(&it.buf) || it.exportState != nil {
		return
	}
	st := &memoryview_export_state{
		kind:       memoryviewExportUnpackIter,
		unpackiter: weak.Make(it),
		buffer:     memoryview_copy_export(&it.buf),
	}
	it.exportState = st
	st.track(ts, it.buf.Obj)
	st.cleanup = runtime.AddCleanup(it, memoryview_holder_cleanup, st)
}

// memoryview_track_scanner starts tracking the buffer of scanner, an
// _sre.SRE_Scanner that keeps it past the call that acquired it.
func memoryview_track_scanner(ts *ThreadState, scanner *ScannerObject) {
	buffer := scanner.state.buffer
	if buffer != nil {
		memoryview_keep_buffer(buffer)
	}
	if buffer == nil || !memoryview_buffer_has_release(buffer) || scanner.exportState != nil {
		return
	}
	st := &memoryview_export_state{
		kind:    memoryviewExportSREScanner,
		scanner: weak.Make(scanner),
		buffer:  memoryview_copy_export(buffer),
	}
	scanner.exportState = st
	st.track(ts, buffer.Obj)
	st.cleanup = runtime.AddCleanup(scanner, memoryview_holder_cleanup, st)
}

// memoryview_track_picklebuffer starts tracking the buffer of pb, a
// PickleBuffer, which keeps it until its release().
func memoryview_track_picklebuffer(ts *ThreadState, pb *PyPickleBufferObject) {
	memoryview_keep_buffer(&pb.view)
	if !memoryview_buffer_has_release(&pb.view) || pb.exportState != nil {
		return
	}
	st := &memoryview_export_state{
		kind:      memoryviewExportPickleBuffer,
		pickleBuf: weak.Make(pb),
		buffer:    memoryview_copy_export(&pb.view),
	}
	pb.exportState = st
	st.track(ts, pb.view.Obj)
	st.cleanup = runtime.AddCleanup(pb, memoryview_holder_cleanup, st)
}

// memoryview_buffer_has_release reports whether PyBuffer_Release of buf
// does anything but drop a reference: whether there is an export to give
// back. A bytes has none.
func memoryview_buffer_has_release(buf *Py_buffer) bool {
	return !buf.Obj.IsNULL() && Py_TYPE(buf.Obj).BfReleasebuffer != nil
}

// track links the state of a holder into the list of its exporter, when
// the exporter is one the tracker accepts, and then refers to the exporter
// only weakly. Another exporter keeps its reference, which its holder's
// cleanup then keeps alive (see exportsOf), and gets its buffer back on a
// thread of ts's interpreter (memoryview_holder_cleanup).
//
// The exporter may get a release that runs Python code later, when the program
// sets __release_buffer__ of its class or assigns its __class__
// (memoryview_release_buffer).
func (st *memoryview_export_state) track(ts *ThreadState, exporter Value) {
	if Py_IS_TYPE(exporter, &_PyBufferWrapper_Type) {
		// The object whose method __buffer__ made the buffer. Without a
		// method __release_buffer__ the release only gives back the export
		// of the memoryview that __buffer__ returned.
		if !memoryview_release_is_method(exporter) {
			exporter = PyBufferWrapper_CAST(exporter).mv
			st.buffer.Obj = exporter
		}
	}
	e := memoryview_exporter_for(exporter)
	st.interp = interpreterWeakPointer(ts.interp)
	if e == nil {
		st.queued = true
		finalizerReleaseRegistered(ts)
		return
	}
	// A release that only adjusts counts reads none of these, which can point
	// into the exporter (the shape of an array or of a memoryview) and would
	// keep it alive.
	st.buffer.Shape, st.buffer.Strides, st.buffer.Suboffsets = nil, nil, nil
	var l *memoryview_exports
	if v := st.buffer.Obj; Py_IS_TYPE(v, &PyByteArray_Type) || Py_IS_TYPE(v, &Arraytype) {
		// An exact bytearray or array holds no reference to an object,
		// so no cycle can run through it, and a weak pointer to it (which
		// costs an allocation in the runtime) would buy nothing.
		l = e.exports(v.O)
		st.exports = l
	} else {
		l = st.holdExporterWeakly(e)
	}
	l.insert(st)
}

// memoryview_copy_export copies a buffer for an export state. The shape
// and strides slices must not be the exporter's own when they point inside
// the buffer struct they fill: PyBuffer_FillInfo answers a request for
// shape or strides with slices over the struct's own fields (Shape at Len,
// Strides at Itemsize), so a shallow copy would keep the managed buffer
// the master belongs to reachable from the export state forever, and the
// Go cleanup would never run. The copy points them at its own fields
// instead, as PyBuffer_FillInfo does; slices the exporter allocated
// elsewhere do not pin the managed buffer and are shared.
func memoryview_copy_export(buf *Py_buffer) Py_buffer {
	c := *buf
	if len(buf.Shape) > 0 && unsafe.Pointer(&buf.Shape[0]) == unsafe.Pointer(&buf.Len) {
		c.Shape = unsafe.Slice(&c.Len, len(buf.Shape))
	}
	if len(buf.Strides) > 0 && unsafe.Pointer(&buf.Strides[0]) == unsafe.Pointer(&buf.Itemsize) {
		c.Strides = unsafe.Slice(&c.Itemsize, len(buf.Strides))
	}
	return c
}

// memoryview_export_withdraw takes st out of the exporter's list and stops
// its cleanup when possible. It reports whether the caller is the first
// releaser and must therefore give the export back, before it gives up the
// interpreter lock. It is for the explicit releases, whose object is alive,
// so that no cleanup runs for it. remove can be called again.
func memoryview_export_withdraw(st *memoryview_export_state) bool {
	winner := !st.released.Swap(true)
	if l := st.exportsList(); l != nil {
		l.remove(st)
	}
	st.cleanup.Stop()
	if winner && st.queued {
		// The cleanup will not run, and so queues no release.
		if interp := st.interp.Value(); interp != nil {
			interp.fin.releases.Add(-1)
		}
	}
	return winner
}

// memoryview_release_export_state gives back st's export when its caller
// is the first releaser. The state stays in the exporter's list until the
// export is given back, so that an exporter that collects the exports of
// its dead views can wait for a Go cleanup that is part way through
// (memoryview_wait_released): the cleanups run without the interpreter lock.
func memoryview_release_export_state(ts *ThreadState, st *memoryview_export_state) {
	l := st.exportsList()
	if st.released.Swap(true) {
		return
	}
	if l != nil {
		defer l.remove(st) // also after a panic: a thread can wait for it
	}
	st.cleanup.Stop()
	memoryview_give_back_export(ts, st)
}

// memoryview_wait_released waits until the releaser of st, a state in l whose
// export is released or being released, has taken it out of the list. That
// is this goroutine, before the call, or a Go cleanup, which needs no lock
// that the caller holds.
func memoryview_wait_released(l *memoryview_exports, st *memoryview_export_state) {
	for i := 0; ; i++ {
		if !l.has(st) {
			return
		}
		if i < 100 {
			runtime.Gosched()
		} else {
			time.Sleep(20 * time.Microsecond)
		}
	}
}

// memoryview_give_back_export gives back st's export, for its first releaser.
func memoryview_give_back_export(ts *ThreadState, st *memoryview_export_state) {
	switch st.kind {
	case memoryviewExportView:
		// Releasing the export of one view of the managed buffer, as
		// memory_dealloc would: the count of the buffer's views decides
		// when the one master export goes back.
		if memoryview_drop_view(st.mbuf) {
			var master Py_buffer
			if mbuf_take_master(st.mbuf, &master) {
				memoryview_release_buffer(ts, st, &master)
			}
		}
		return
	case memoryviewExportUnpackIter:
		if it := st.unpackiter.Value(); it != nil {
			// A live iterator whose export the scan released is exhausted:
			// the memory it would read no longer belongs to the export.
			it.so = nil
			it.buf.Obj = NULL
		}
	case memoryviewExportSREScanner:
		if scanner := st.scanner.Value(); scanner != nil {
			scanner.state.start = -1
			if scanner.state.buffer != nil {
				scanner.state.buffer.Obj = NULL
			}
		}
	case memoryviewExportPickleBuffer:
		if pb := st.pickleBuf.Value(); pb != nil {
			pb.view.Obj = NULL
		}
	}
	if buf := st.releaseBuffer(); buf != nil {
		memoryview_release_buffer(ts, st, buf)
	}
}

// memoryview_release_buffer is PyBuffer_Release of buf, the buffer of st,
// where no Python code may run: on a goroutine of Go's runtime, or while the
// exporter is resized or closed. A release that runs Python code, which the
// exporter has got since st was made, is queued for a thread of the
// interpreter. st.queued says that this is such a thread.
func memoryview_release_buffer(ts *ThreadState, st *memoryview_export_state, buf *Py_buffer) {
	if st.queued {
		PyBuffer_Release(ts, buf)
		return
	}
	obj := buf.Obj
	if obj.IsNULL() {
		return
	}
	if e := memoryview_exporter_for(obj); e != nil {
		// e's function, as another thread may change the type's meanwhile.
		e.release(ts, obj, buf)
		buf.Obj = NULL
		return
	}
	finalizerEnqueueAction(st.interp, 0, actionPython, func(ts *ThreadState) { // __release_buffer__
		PyBuffer_Release(ts, buf)
	})
}

func memoryview_view_cleanup(st *memoryview_export_state) {
	run_guard_of(st.interp, func() {
		var ts ThreadState
		memoryview_release_export_state(&ts, st)
	})
}

// memoryview_holder_cleanup is the Go cleanup of a holder. It runs on a
// goroutine of Go's runtime, without the interpreter lock, where only a
// release that adjusts counts may run: any other is queued.
func memoryview_holder_cleanup(st *memoryview_export_state) {
	if !st.queued {
		memoryview_view_cleanup(st)
		return
	}
	run_guard_of(st.interp, func() {
		finalizerEnqueueRelease(st.interp, 0, actionPython, func(ts *ThreadState) { // __release_buffer__
			memoryview_release_export_state(ts, st)
		})
	})
}

// memoryview_release_dead_exports gives back the export of every tracked
// object in l whose weak pointer is nil after a complete collection. It is
// the exact path: the weak pointer of an unreachable object is nil, and a
// live object keeps its export, as in CPython.
func memoryview_release_dead_exports(ts *ThreadState, l *memoryview_exports) {
	// Find the first dead state under the lock, release it outside it,
	// and scan again. weak.Pointer.Value is safe to call under the lock;
	// the scan restarts because a Go cleanup can unlink any node of the
	// list while the release runs. Each turn ends with one dead state out
	// of the list, released here or by its cleanup, so the scans end.
	for {
		dead := l.firstDead()
		if dead == nil {
			return
		}
		memoryview_release_export_state(ts, dead)
		memoryview_wait_released(l, dead)
	}
}

// memoryview_scan is one scan of the running code. It looks for the exports
// of an exporter, given by its counters and its list l, or, when view is not
// nil, for a reference to that memoryview.
type memoryview_scan struct {
	counters *memoryview_counters
	l        *memoryview_exports
	view     *PyMemoryViewObject

	// budget is how many more values the scan of the objects near the
	// running code may look at, and seen[:nseen] are the containers and
	// instances that it has looked into.
	budget int
	seen   [16]*Object
	nseen  int
}

const (
	// memoryviewScanBudget bounds the values that memoryview_scan.near
	// looks at, and memoryviewScanItems those of one container: a conflict
	// costs less than a microsecond more, however large the program's data.
	memoryviewScanBudget = 128
	memoryviewScanItems  = 16
	// memoryviewScanDepth is how many references from a variable it follows.
	memoryviewScanDepth = 3
	// memoryviewScanNear is how many conflicts in a row may look at the
	// objects near the running code of an interpreter and find nothing: a
	// program that has had so many is one that reads its buffers through
	// temporary views, and does not pay for the search at each of them.
	memoryviewScanNear = 1000
)

// mayHoldExport reports whether v is of one of the types that value looks at
// (TypeObject.holdsExport).
// Most of what a frame holds is not, and a scan sees every value of every
// frame.
func mayHoldExport(v Value) bool { return v.O != nil && v.O.ObType.holdsExport }

// value reports whether v is a memoryview or another
// object-held export of the exporter the scan is for. A cell counts as its
// contents, because a cell or free variable is the variable the frame
// holds, and so do the iterator of a memoryview and the callable iterator that
// finditer() returns, through its bound search method to its scanner. It does
// not look into containers and instances, which near does.
//
// For the scan mode a memoryview counts when its managed buffer was
// stamped with the exporter's counters and the stamp is current: an older
// stamp means the scan release has already given the export back, and a
// released managed buffer's export is gone, so neither blocks.
func (s *memoryview_scan) value(v Value) bool {
	for depth := 0; depth < 16; depth++ {
		if !mayHoldExport(v) {
			return false
		}
		if PyMemoryView_Check(v) {
			mv := _PyMemoryView_CAST(v)
			if s.view != nil {
				return mv == s.view
			}
			if mv.flags&_Py_MEMORYVIEW_RELEASED != 0 || mv.mbuf == nil {
				return false
			}
			mbuf := mv.mbuf
			// mbuf's flags are written under its mutex, and the exact
			// collection's Go cleanups can write them from another
			// goroutine while the scan runs.
			mbuf.mu.Lock()
			released := mbuf.flags&_Py_MANAGED_BUFFER_RELEASED != 0
			held := s.counters != nil && mbuf.genSource == s.counters && mbuf.genSet == s.counters.gen
			exporter := mbuf.master.Obj
			mbuf.mu.Unlock()
			if held || released {
				return !released
			}
			v = memoryview_behind(exporter)
			continue
		}
		if PyCell_Check(v) {
			v = PyCell_GET(asCell(v))
			continue
		}
		if Py_IS_TYPE(v, &_PyMemoryIter_Type) {
			seq := cast[memoryiterobject](v.O).itSeq
			if seq == nil {
				return false
			}
			v = valueOf(seq)
			continue
		}
		if st := memoryview_holder_state(v); st != nil {
			if st.released.Load() || memoryview_scan_state(st, s.l) {
				return !st.released.Load()
			}
			v = memoryview_behind(st.exporterValue())
			continue
		}
		// finditer() returns iter(scanner.search, None): the callable
		// iterator holds the bound method, which holds the scanner. These
		// two links are the whole chain from the local that holds the
		// iterator to the export, which CPython keeps until the iterator
		// is exhausted or freed (test_re's test_keep_buffer).
		if Py_IS_TYPE(v, &PyCallIter_Type) {
			v = cast[calliterobject](v.O).itCallable
			continue
		}
		if Py_IS_TYPE(v, &PyCFunction_Type) || Py_IS_TYPE(v, &PyCMethod_Type) {
			v = cast[PyCFunctionObject](v.O).mSelf
			continue
		}
		return false
	}
	return false
}

// memoryview_holder_state returns the state of v if it is a holder with a
// buffer, else nil.
func memoryview_holder_state(v Value) *memoryview_export_state {
	switch {
	case Py_IS_TYPE(v, &unpackiter_type):
		return unpackiterobject_CAST(v).exportState
	case Py_IS_TYPE(v, &Scanner_Type):
		return _ScannerObject_CAST(v).exportState
	case Py_IS_TYPE(v, &PyPickleBuffer_Type):
		return PyPickleBufferObject_CAST(v).exportState
	}
	return nil
}

// memoryview_behind returns the memoryview whose memory the exporter of a
// buffer hands on: the exporter itself, or the memoryview that its Python
// method __buffer__ returned. It returns NULL for any other exporter.
func memoryview_behind(exporter Value) Value {
	if exporter.IsNULL() {
		return NULL
	}
	if Py_IS_TYPE(exporter, &_PyBufferWrapper_Type) {
		return PyBufferWrapper_CAST(exporter).mv
	}
	if PyMemoryView_Check(exporter) {
		return exporter
	}
	return NULL
}

// memoryview_scan_state reports whether st is an unreleased export of the
// exporter whose list is l.
func memoryview_scan_state(st *memoryview_export_state, l *memoryview_exports) bool {
	return st != nil && l != nil && st.exportsList() == l && !st.released.Load()
}

// near reports whether an object that holds others refers to an export: an
// item of a tuple, list or dict, an attribute of an instance of a class, a
// variable of a suspended generator or of a function's closure, or with a
// depth above 1 one that is a reference of one of those. It looks at the
// first items of a container only, and at no object twice.
func (s *memoryview_scan) near(v Value, depth int) bool {
	if !v.IsNULL() && PyCell_Check(v) {
		v = PyCell_GET(asCell(v))
	}
	if v.IsNULL() || v.isSmallInt() || v.isInlineFloat() {
		return false
	}
	tp := Py_TYPE(v)
	// An instance of a class that adds nothing to its base may still have the
	// dict of the base, as one of an exception has.
	isInstance := tp.layout != nil && (tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 && (tp.layout.extOffset != 0 || tp.layout.bare) ||
		PyExceptionInstance_Check(v))
	isGenerator := tp == &PyGen_Type || tp == &PyCoro_Type || tp == &PyAsyncGen_Type
	if !isInstance && !isGenerator && !PyTuple_Check(v) && !PyList_Check(v) &&
		!PyDict_Check(v) && !PyFunction_Check(v) && !PyObject_TypeCheck(v, &deque_type) || PyType_Check(v) {
		return false
	}
	for _, o := range s.seen[:s.nseen] {
		if o == v.O {
			return false
		}
	}
	if s.nseen == len(s.seen) || s.budget <= 0 {
		return false
	}
	s.seen[s.nseen] = v.O
	s.nseen++

	if PyTuple_Check(v) {
		if s.items(asTuple(v).ObItem, depth) {
			return true
		}
	} else if PyList_Check(v) {
		if s.items(asList(v).ObItem, depth) {
			return true
		}
	} else if PyDict_Check(v) {
		if s.dict(asDict(v), depth) {
			return true
		}
	} else if PyObject_TypeCheck(v, &deque_type) {
		if s.deque(dequeobject_CAST(v), depth) {
			return true
		}
	}
	if PyFunction_Check(v) {
		closure := asFunction(v).funcClosure
		return closure != nil && s.items(closure.ObItem, depth)
	}
	if isGenerator {
		gen := _PyGen_CAST(v)
		if gen.giFrameState == FRAME_CLEARED {
			return false
		}
		// Its variables: the temporaries of a suspended generator are not
		// looked at.
		vars := gen.iframe().localsplus
		return s.items(vars[:min(len(vars), gen.giCode.coNlocalsplus)], depth)
	}
	if isInstance {
		if PyExceptionInstance_Check(v) {
			if args := asBaseException(v).args; args != nil && s.items(args.ObItem, depth) {
				return true
			}
		}
		if tp.layout.extOffset != 0 {
			ext := instExtOf(v, tp.layout)
			if s.items(ext.slots, depth) || s.items(ext.shapeValues, depth) {
				return true
			}
		}
		if dictptr := _PyObject_ComputedDictPointer(v); dictptr != nil && *dictptr != nil {
			return s.dict(*dictptr, depth)
		}
	}
	return false
}

// items is near for the values of a tuple, a list or an instance.
func (s *memoryview_scan) items(items []Value, depth int) bool {
	items = items[:min(len(items), memoryviewScanItems)]
	for _, item := range items {
		s.budget--
		if s.value(item) {
			return true
		}
	}
	if depth > 1 {
		for _, item := range items {
			if s.near(item, depth-1) {
				return true
			}
		}
	}
	return false
}

// deque is near for the first items of a deque, which are where a queue of
// buffers has those that are still to be written.
func (s *memoryview_scan) deque(d *dequeobject, depth int) bool {
	n := min(d.obSize, memoryviewScanItems)
	index := d.leftindex
	for b := d.leftblock; n > 0; b, index = b.rightlink, 0 {
		k := min(n, BLOCKLEN-index)
		if s.items(b.data[index:index+k], depth) {
			return true
		}
		n -= k
	}
	return false
}

// dict is near for the values of a dict.
func (s *memoryview_scan) dict(d *DictObject, depth int) bool {
	if d.maKeys == nil {
		return false
	}
	n := min(int(d.maKeys.dkNentries), memoryviewScanItems)
	for i := range n {
		s.budget--
		if s.value(d.maKeys.slot(i).meValue) {
			return true
		}
	}
	if depth > 1 {
		for i := range n {
			if s.near(d.maKeys.slot(i).meValue, depth-1) {
				return true
			}
		}
	}
	return false
}

// variable is value for a variable or temporary of a frame, or near for it
// with a depth of memoryviewScanDepth.
func (s *memoryview_scan) variable(v Value, near bool) bool {
	if near {
		return s.near(v, memoryviewScanDepth)
	}
	return s.value(v)
}

// frame reports whether frame holds an export of the exporter in one of the
// places whose reference CPython would still hold: every fast local (whether
// or not it is read again), the cells and free variables in the same part of
// localsplus, the temporaries live at the current instruction, and, for
// module-level code, the values of the module namespace. With near it looks
// into the containers and instances in those places instead. The temporary
// test uses the code object's cached dataflow result; it does not clear or
// mutate the frame.
func (s *memoryview_scan) frame(frame *_PyInterpreterFrame, near bool) bool {
	if frame.fExecutable == nil {
		return false
	}
	code := _PyFrame_GetCode(frame)
	nlocals := code.coNlocalsplus
	if nlocals > len(frame.localsplus) {
		nlocals = len(frame.localsplus)
	}
	for i := 0; i < nlocals; i++ {
		if (near || mayHoldExport(frame.localsplus[i])) && s.variable(frame.localsplus[i], near) {
			return true
		}
	}

	liveness := code.liveness()
	for r := code.coNlocalsplus; r < len(frame.localsplus); r++ {
		if (near || mayHoldExport(frame.localsplus[r])) && liveness.frameRegisterHeld(frame.instrPtr, r) && s.variable(frame.localsplus[r], near) {
			return true
		}
	}

	// Module-level code runs with locals == globals. Scanning globals for
	// every function would make every global view block every resize, which
	// is precisely the object-graph case the scan excludes; class and eval
	// frames with a separate locals mapping are not module namespaces.
	if frame.fLocals != nil && frame.fGlobals != nil && Is(objectValue(frame.fLocals), frame.fGlobals.value()) {
		d := frame.fGlobals
		if d.maKeys != nil {
			for i := range int(d.maKeys.dkNentries) {
				if v := d.maKeys.slot(i).meValue; (near || mayHoldExport(v)) && s.variable(v, near) {
					return true
				}
			}
		}
	}
	return false
}

// held scans results that wait for their store (holdResult).
func (s *memoryview_scan) held(results []Value, near bool) bool {
	for _, res := range results {
		if s.variable(res, near) {
			return true
		}
	}
	return false
}

// thread scans the results that ts holds for instructions, the memoryviews whose
// buffers the functions that it runs hold, and the chains of its
// frames, innermost to outermost.
func (s *memoryview_scan) thread(ts *ThreadState, near bool) bool {
	if s.held(ts.heldResults, near) {
		return true
	}
	for _, bw := range ts.heldBuffers {
		if s.variable(bw.mv, near) {
			return true
		}
	}
	for r := range ts.waitingGreenlets {
		if s.held(r.heldResults, near) {
			return true
		}
	}
	for top := range ts.frameChains {
		for frame := top; frame != nil; frame = frame.previous {
			if s.frame(frame, near) {
				return true
			}
			if near && (s.budget <= 0 || s.nseen == len(s.seen)) {
				return false
			}
		}
	}
	return false
}

// run scans the frames of the interpreter's threads, and then the objects
// near the frames of the calling thread, and reports whether the running code
// holds an export of the exporter.
//
// Safety: the caller holds the interpreter's GIL. A Python thread cannot
// mutate its frames while it is waiting in take_gil or while it is
// detached, and the thread that holds the GIL is the caller. The mutexes
// of the GIL handoff also give the required happens-before edge from the
// last frame write a waiting thread made before releasing the GIL.
// HEAD_LOCK, which sys._current_frames uses for the same reason, keeps the
// thread-state list itself from changing during the scan; thread creation
// and removal do not execute Python frame code while holding it. The scan
// only reads registers, cells, containers, attributes and the entries of
// module dictionaries and calls no Python code, so it cannot re-enter either
// lock.
func (s *memoryview_scan) run(ts *ThreadState) bool {
	interp := ts.interp
	if interp == nil {
		return s.thread(ts, false)
	}
	found := false
	seen := false
	with_head_lock(interp, func() {
		for thread := interp.threads.head; thread != nil; thread = thread.next {
			if thread == ts {
				seen = true
			}
			if s.thread(thread, false) {
				found = true
				break
			}
		}
		if !found && !seen {
			found = s.thread(ts, false)
		}
	})
	if found {
		return true
	}
	if s.view != nil {
		return s.thread(ts, true)
	}
	if interp.memoryviewNearMisses >= memoryviewScanNear {
		return false
	}
	s.budget = memoryviewScanBudget
	if s.thread(ts, true) {
		interp.memoryviewNearMisses = 0
		return true
	}
	interp.memoryviewNearMisses++
	return false
}

// memoryview_release_dropped gives the export of view back when nothing
// refers to view any more, the memoryview that the method __buffer__ of
// exporter returned and whose last buffer is released: C's memory_dealloc,
// which calls the method __release_buffer__ of exporter. The method
// __buffer__ may have kept view anywhere, and a view that is still used must
// stay valid, so the scan only answers quickly that it is held near the
// running code; else a collection finds out.
func memoryview_release_dropped(ts *ThreadState, view *PyMemoryViewObject, exporter Value) {
	if get_exports(view) != 0 || view.flags&_Py_MEMORYVIEW_RELEASED != 0 || memoryview_held_near(ts, view, exporter) {
		return
	}
	mbuf := view.mbuf
	w := weak.Make(view)
	if memoryview_collected(ts, w) {
		memoryview_release_mbuf(ts, mbuf)
	}
}

// memoryview_held_near reports whether the scan finds view near exporter or
// the running code.
func memoryview_held_near(ts *ThreadState, view *PyMemoryViewObject, exporter Value) bool {
	s := memoryview_scan{view: view, budget: memoryviewScanBudget}
	return s.near(exporter, memoryviewScanDepth) || s.run(ts)
}

// memoryview_collected runs a collection, as memoryview_settle_exports does
// for mmap, and reports whether it found the memoryview of w unreachable.
func memoryview_collected(ts *ThreadState, w weak.Pointer[PyMemoryViewObject]) bool {
	// The frame of __buffer__ is popped, but its registers are not cleared.
	python_sweep_all_frames(ts)
	runtime.GC()
	runtime.GC()
	return w.Value() == nil
}

// memoryview_settle_holders is memoryview_settle_exports for the memoryview
// mv, whose release() has found exports of it: a finditer() or an
// iter_unpack() over it that a loop left with break, for one, which C has
// freed by then. The scan only answers quickly that a holder is in use;
// else a collection finds out.
func memoryview_settle_holders(ts *ThreadState, mv *PyMemoryViewObject) {
	l := &mv.holders
	if l.first() == nil {
		return
	}
	scan := memoryview_scan{l: l}
	if !scan.run(ts) {
		memoryview_settle_exports(ts, nil, l, "memoryview")
	}
}

// memoryview_settle_exports is what an exporter calls when it finds
// exports of its buffer where CPython's reference counts would have
// released the temporary memoryviews that held them already. counters is
// the exporter's scan-mode counts, or nil for mmap and memoryview, whose
// exact collection never trades exactness for the scan; l is its list of
// tracked states (the exact collection's managed buffers, and the buffer
// holders of every mode). In development mode every exporter keeps the exact collection.
func memoryview_settle_exports(ts *ThreadState, counters *memoryview_counters, l *memoryview_exports, typeName string) {
	exact := counters == nil || memoryview_dev_mode(ts)
	if exact {
		if l == nil {
			return
		}
		if l.first() == nil {
			return
		}
		// The registers of a function that has returned are not cleared.
		python_sweep_all_frames(ts)
		// The weak pointer of an object that carries a cleanup reads nil
		// once the collection that finds the object unreachable has swept
		// its span, and the sweeping of one collection overlaps the
		// mutator. The second collection returns after the first one's
		// sweeping, so every tracked object the register drop made
		// unreachable reads nil below.
		runtime.GC()
		runtime.GC()
		memoryview_release_dead_exports(ts, l)
		return
	}

	// The scan mode. Nothing is released while the running code holds an
	// export; otherwise every master export the managed buffers keep is
	// given back at once: the scan release subtracts their count from the
	// exporter's total, and the generation bump invalidates the managed
	// buffers they belong to, which CHECK_RELEASED reads.
	if counters.mvExports == 0 && l.first() == nil {
		return
	}
	scan := memoryview_scan{counters: counters, l: l}
	if scan.run(ts) {
		return
	}
	if n := counters.mvExports; n != 0 {
		counters.mvExports = 0
		atomic.AddInt64(counters.total, -n)
		counters.gen++
		if counters.resizeType == nil {
			name := typeName // allocated here alone
			counters.resizeType = &name
		}
	}
	// The holders of this exporter (struct iter_unpack's iterator, _sre's
	// scanner, a PickleBuffer) keep per-object states in every mode; the
	// scan not finding them means they are not in the running code, so
	// their exports go back too. The iteration restarts at the head each time, because a
	// Go cleanup can unlink the node a captured next pointer would have
	// continued at; each turn ends with the head out of the list, so the
	// loop ends.
	for {
		st := l.first()
		if st == nil {
			return
		}
		memoryview_release_export_state(ts, st)
		memoryview_wait_released(l, st)
	}
}
