//go:build darwin || linux

// The order in which the objects that are alive at the end of an interpreter
// are finalized, and those among them that are left alone
// (finalizeLiveObjects in finalize.go).
//
// CPython has no such order: its destruction of the modules drops the
// objects that the program still holds, and the reference counts, or the
// collector in the order in which the objects were made, run the finalizers.
// A BZ2File so flushes its compressor into the file under it while that is
// open, and a TextIOWrapper is flushed into the GzipFile under it before the
// GzipFile writes its trailer. orochi finds which file objects hold others
// from what they refer to (gcTraverse, the traversal of gc.get_referents).
//
// CPython's daemon threads never end: they stop when they next take the GIL,
// and their frames keep what they refer to for good. So an object that only
// a daemon thread holds is not finalized, nor is a file that one is using.

package vm

import "runtime"

// exitScanLimit bounds the objects that the search for the order visits, so
// that a program that leaves many objects does not exit slowly for it: past
// it, the rest of the objects have no known holders.
const exitScanLimit = 200000

// exitOrder finds the order of the finalization of objs.
type exitOrder struct {
	ts *ThreadState
	// index is the position of each object in objs.
	index map[*Object]int
	// holders lists, for each object, the file objects that refer to it,
	// directly or through objects that are not in objs.
	holders [][]int
	scanned int
}

// referents calls visit for the objects that v keeps alive as far as the
// order is concerned: not through a module, a type or a function, whose
// globals lead to every other object of the program.
func (o *exitOrder) referents(v Value, visit func(Value)) {
	tp := Py_TYPE(v)
	switch tp {
	case &PyUnicode_Type, &PyLong_Type, &PyFloat_Type, &PyBytes_Type, &PyBool_Type, &_PyNone_Type,
		&PyFunction_Type, &PyModule_Type, &PyCode_Type, &PyFrame_Type:
		return
	case &PyTextIOWrapper_Type:
		visit(textio_CAST(v).buffer)
		return
	case &PyBufferedReader_Type, &PyBufferedWriter_Type, &PyBufferedRandom_Type:
		visit(buffered_CAST(v).raw)
		return
	case &PyFileIO_Type:
		return
	case &PyGen_Type, &PyCoro_Type, &PyAsyncGen_Type:
		if gen := _PyGen_CAST(v); !FRAME_STATE_FINISHED(gen.giFrameState) {
			gen.showSelf()
			o.frameReferents(gen.iframe(), visit)
		}
		return
	}
	if PyType_Check(v) || PyModule_Check(v) {
		return
	}
	list := PyList_New(0).value()
	if gcTraverse(o.ts, v, list) < 0 {
		PyErr_Clear(o.ts)
	}
	for _, r := range asList(list).ObItem {
		visit(r)
	}
}

// frameReferents calls visit for the objects in the locals and the registers
// of frame.
func (o *exitOrder) frameReferents(frame *_PyInterpreterFrame, visit func(Value)) {
	for _, v := range frame.localsplus {
		visit(v)
	}
}

// reach calls found for each object of index that root refers to, directly
// or through objects that are not in index. start calls its argument for
// what root refers to.
func (o *exitOrder) reach(start func(visit func(Value)), found func(i int)) {
	seen := map[*Object]struct{}{}
	var todo []Value
	visit := func(v Value) {
		if v.IsNULL() || v.O == nil || o.scanned >= exitScanLimit {
			return
		}
		if _, ok := seen[v.O]; ok {
			return
		}
		seen[v.O] = struct{}{}
		o.scanned++
		if i, ok := o.index[v.O]; ok {
			found(i)
			return
		}
		todo = append(todo, v)
	}
	start(visit)
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		o.referents(v, visit)
	}
}

// needReach finds the objects of the queue that refer to one that need accepts, as
// far as referents goes. It looks at needReachOne objects for each, and at
// needReachAll in all. An object that is not done then counts as one that does.
type needReach struct {
	ts    *ThreadState
	need  func(o *Object) bool
	known map[*Object]bool
	seen  int
}

const (
	needReachOne = 1000
	needReachAll = 100000
)

// refers reports whether o refers to such an object, or is one.
func (r *needReach) refers(o *Object) bool {
	if known, ok := r.known[o]; ok {
		return known
	}
	order := exitOrder{ts: r.ts}
	seen := map[*Object]struct{}{o: {}}
	todo := []Value{{O: o}}
	found := false
	for len(todo) > 0 && !found {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		r.seen++
		if found = r.need(v.O) || len(seen) > needReachOne || r.seen > needReachAll; found {
			break
		}
		order.referents(v, func(x Value) {
			if x.O == nil {
				return
			}
			if _, ok := seen[x.O]; !ok {
				seen[x.O] = struct{}{}
				todo = append(todo, x)
			}
		})
	}
	if r.known == nil {
		r.known = map[*Object]bool{}
	}
	r.known[o] = found
	return found
}

// isFileObject reports whether v is a file object, of whatever class.
func isFileObject(v Value) bool { return PyObject_TypeCheck(v, &PyIOBase_Type) }

// ioInUse reports whether v is an io object over a buffered object that
// another thread is reading or writing: closing it would wait for the
// thread, which does not run any more, and end the process with
// _enter_buffered_busy's fatal error. So is a file whose lock a daemon thread
// waits for: the close of darwin waits until flock returns.
func ioInUse(ts *ThreadState, v Value) bool {
	for range 10 {
		switch {
		case PyObject_TypeCheck(v, &PyTextIOWrapper_Type):
			v = textio_CAST(v).buffer
		case PyObject_TypeCheck(v, &PyBufferedReader_Type), PyObject_TypeCheck(v, &PyBufferedWriter_Type),
			PyObject_TypeCheck(v, &PyBufferedRandom_Type):
			b := buffered_CAST(v)
			if b.owner != 0 && b.owner != PyThread_get_thread_ident(ts) {
				return true
			}
			v = b.raw
		case runtime.GOOS == "darwin" && PyObject_TypeCheck(v, &PyFileIO_Type):
			for t := ts.interp.fin.daemons; t != nil; t = t.next {
				if t.lockFd != 0 && t.lockFd == PyFileIO_CAST(v).fd+1 {
					return true
				}
			}
			return false
		default:
			return false
		}
		if v.IsNULL() {
			return false
		}
	}
	return false
}

// framesOfDaemons returns the frames of the daemon threads, and those of their
// greenlets that wait. The lock keeps out a thread that ends now, as it finds
// the interpreter finalized: its greenlets change its frames without the GIL.
func framesOfDaemons(interp *Interpreter) []*_PyInterpreterFrame {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	var frames []*_PyInterpreterFrame
	add := func(frame *_PyInterpreterFrame) {
		for ; frame != nil; frame = frame.previous {
			frames = append(frames, frame)
		}
	}
	for t := interp.fin.daemons; t != nil; t = t.next {
		add(t.currentFrame)
		for r := range t.waitingGreenlets {
			add(r.currentFrame)
		}
	}
	return frames
}

// finalizationOrder returns the objects of objs that the exit finalizes, in
// the order of objs, which is that of finalizeLiveObjects, but a file object
// before what it holds, and one with data before another one that closes the same
// stream (finalize_writers.go). An object is left out when a frame of a daemon
// thread holds it, or when it is a file that such a thread is using, or one
// over it. A file that a daemon thread holds and does not use is not left
// out: it is flushed, as nothing that the program does can then see that it
// was closed.
func finalizationOrder(ts *ThreadState, objs []Value) []Value {
	daemons := ts.interp.fin.daemons
	if len(objs) == 0 || len(objs) == 1 && daemons == nil {
		return objs
	}
	o := &exitOrder{ts: ts, index: make(map[*Object]int, len(objs)), holders: make([][]int, len(objs))}
	for i, v := range objs {
		o.index[v.O] = i
	}
	for i, v := range objs {
		if !isFileObject(v) {
			continue
		}
		o.reach(func(visit func(Value)) { o.referents(v, visit) }, func(j int) {
			if j != i {
				o.holders[j] = append(o.holders[j], i)
			}
		})
	}

	// out are the objects that are left out or in the order already.
	out := make([]bool, len(objs))
	if daemons != nil {
		var leave func(i int)
		leave = func(i int) {
			if !out[i] {
				out[i] = true
				for _, h := range o.holders[i] {
					leave(h)
				}
			}
		}
		// keep leaves out an object that a daemon thread holds, and what
		// that holds.
		var keep func(i int)
		keep = func(i int) {
			if !out[i] && !isFileObject(objs[i]) {
				out[i] = true
				o.reach(func(visit func(Value)) { o.referents(objs[i], visit) }, keep)
			}
		}
		for i, v := range objs {
			if ioInUse(ts, v) {
				leave(i)
			}
		}
		for _, frame := range framesOfDaemons(ts.interp) {
			o.reach(func(visit func(Value)) { o.frameReferents(frame, visit) }, keep)
		}
	}
	closesTooEarly(ts, len(objs), func(i int) *Object { return objs[i].O }, func(i, j int) {
		o.holders[i] = append(o.holders[i], j)
	})
	order := make([]Value, 0, len(objs))
	var add func(i int)
	add = func(i int) {
		if out[i] {
			return
		}
		out[i] = true
		for _, h := range o.holders[i] {
			add(h)
		}
		order = append(order, objs[i])
	}
	for i := range objs {
		add(i)
	}
	return order
}
