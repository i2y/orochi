// orochi's replacement for the reference count that releases a
// memoryview's export of its exporter: the list, on each exporter whose
// release slot only adjusts counts (bytearray, mmap.mmap), of the views that
// hold an export of it, and the synchronous release of those that are no
// longer reachable.
//
// CPython: a temporary memoryview's reference count drops to zero,
// memory_dealloc releases the export, and the next resize of the bytearray,
// or close of the mmap, succeeds. orochi has no reference counts, so the
// exporter that finds exports at that point asks which of them still have a
// holder. The answer is exact, not a wait for the collector:
//
//  1. python_clear_dead_registers drops the temporaries that the active
//     frames no longer read;
//  2. runtime.GC returns after a whole collection, which has found every
//     unreachable view and cleared the weak pointers to them (Value sweeps
//     the span of the object first, so the answer is never stale);
//  3. memoryview_release_dead_exports gives back, there and then, the export
//     of each view of the exporter whose weak pointer is nil, as
//     memory_dealloc would have.
//
// A weak pointer is read only after the collection has returned, with the
// interpreter lock held: a Value call that overlapped the collection (from
// another thread) would mark the view reachable for that cycle.
//
// The Go cleanup that memoryview_track registers for each view releases the
// same export when the collector finds the view unreachable between two
// conflicts, so that a dead view does not keep its managed buffer (and its
// exporter) for ever. The cleanup and the synchronous release race to
// release a dead view's export: both run under the lock of the exporter's
// list and decide by the view's release state, so the export is given back
// once, and a synchronous release that finds the cleanup already done sees
// the exporter's count lowered (a cleanup that decided first has finished
// before the lock is free). A view that is still reachable keeps its export,
// so CPython's BufferError for a live view is unchanged. A view in a
// reference cycle of garbage is released as soon as Go's collector finds it,
// where CPython waits for its cycle collector.

package vm

import (
	"runtime"
	"sync"
	"weak"
)

// memoryview_exports is the list of the views that hold an export of one
// exporter, in a field of the exporter. The links are the views' release
// states', which a view leaves when its export is released, by whichever of
// the view's explicit release, the Go cleanup and the synchronous release
// comes first. mu guards the list, the links and the releases done under it.
type memoryview_exports struct {
	mu   sync.Mutex
	head *memoryview_release_state
}

// memoryview_exporter describes an exporter type whose release slot only
// adjusts counts, so that memoryview_exports.go may call it outside Python
// code: from a Go cleanup, or at an exporter's conflict, where the exporter
// is part way through an operation.
type memoryview_exporter struct {
	release releasebufferproc
	// exports returns the list in the exporter object obj.
	exports func(obj *Object) *memoryview_exports
}

// memoryview_exporters are the types of exporter that memoryview_track
// accepts; the exporters register themselves when their type is made
// (bytearrayobject.go, mmapmodule.go). orochi: exporters whose release can
// run Python keep CPython's finalization behavior waiting for finalization
// support (DESIGN.md, "Finalization").
var memoryview_exporters []memoryview_exporter

func memoryview_register_exporter(release releasebufferproc, exports func(obj *Object) *memoryview_exports) {
	memoryview_exporters = append(memoryview_exporters, memoryview_exporter{release, exports})
}

// memoryview_exports_of returns the list of the exporter of mbuf, or nil
// when its release slot may run Python code (or there is no exporter).
func memoryview_exports_of(mbuf *_PyManagedBufferObject) *memoryview_exports {
	obj := mbuf.master.Obj
	if obj.IsNULL() {
		return nil
	}
	release := Py_TYPE(obj).BfReleasebuffer
	if release == nil {
		return nil
	}
	for _, e := range memoryview_exporters {
		if isFunc(release, e.release) {
			return e.exports(obj.O)
		}
	}
	return nil
}

// memoryview_track adds the new view mv, which holds an export of the
// exporter of mbuf, to the exporter's list, if the exporter is one whose
// release slot only adjusts counts. It runs once, before mv is shared.
func memoryview_track(mv *PyMemoryViewObject, mbuf *_PyManagedBufferObject) {
	l := memoryview_exports_of(mbuf)
	if l == nil {
		return
	}
	st := mv.releaseState
	st.mbuf = mbuf
	st.exports = l
	st.view = weak.Make(mv)
	l.mu.Lock()
	l.insertLocked(st)
	l.mu.Unlock()
	st.cleanup = runtime.AddCleanup(mv, memoryview_cleanup, st)
}

// memoryview_untrack removes a view whose export its holder released
// explicitly (memoryview.release, or C's memory_dealloc) from the list of
// its exporter, and cancels the view's Go cleanup.
func memoryview_untrack(st *memoryview_release_state) {
	l := st.exports
	l.mu.Lock()
	l.removeLocked(st)
	l.mu.Unlock()
	st.cleanup.Stop()
}

func (l *memoryview_exports) insertLocked(st *memoryview_release_state) {
	st.prev = nil
	st.next = l.head
	if l.head != nil {
		l.head.prev = st
	}
	l.head = st
	st.linked = true
}

func (l *memoryview_exports) removeLocked(st *memoryview_release_state) {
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

// releaseDeadLocked gives back the export of the tracked view st, which is
// unreachable, unless that was done already. l.mu is held.
func (l *memoryview_exports) releaseDeadLocked(ts *ThreadState, st *memoryview_release_state) {
	l.removeLocked(st)
	if st.released.Swap(true) {
		return
	}
	memoryview_release_mbuf(ts, st.mbuf)
}

// memoryview_cleanup stands for memory_dealloc when a memoryview is
// collected without being released: it gives back the view's export of its
// managed buffer, if memoryview_release_dead_exports has not. orochi: it
// runs outside Python, on the goroutine of Go's cleanups, and is registered
// only for the exporters of memoryview_exporters.
func memoryview_cleanup(st *memoryview_release_state) {
	var ts ThreadState
	l := st.exports
	l.mu.Lock()
	l.releaseDeadLocked(&ts, st)
	l.mu.Unlock()
}

// memoryview_release_dead_exports gives back the export of every view in l
// whose weak pointer is nil: a view the collector has found unreachable.
// When it returns, each such view's export is released, whether by this call
// or by the cleanup that got there first.
func memoryview_release_dead_exports(ts *ThreadState, l *memoryview_exports) {
	l.mu.Lock()
	for st := l.head; st != nil; {
		next := st.next // releaseDeadLocked unlinks st
		if st.view.Value() == nil {
			l.releaseDeadLocked(ts, st)
		}
		st = next
	}
	l.mu.Unlock()
}

// memoryview_settle_exports is what an exporter calls when it finds exports
// of its buffer where CPython's reference counts would have released the
// temporary memoryviews that held them already: it releases the exports of
// the views that no longer have a holder, so that the exports that remain
// are those of reachable views, and only those. l is the list in the
// exporting object (bytearray's resize and mmap's close and resize call it).
func memoryview_settle_exports(ts *ThreadState, l *memoryview_exports) {
	l.mu.Lock()
	any := l.head != nil
	l.mu.Unlock()
	if !any {
		return
	}
	python_clear_dead_registers(ts)
	runtime.GC()
	memoryview_release_dead_exports(ts, l)
}
