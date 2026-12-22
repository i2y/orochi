// Objects that the program dropped, but that still hold what it now looks
// for.
//
// CPython frees an object with its last reference: after
//
//	open(path, 'w').write(text)
//
// the text is in the file. In orochi the file object lives until Go's
// collector finds it, and until then its text is in its buffer. A program
// that reads the file next, or starts another that does, would find it empty
// without any error. So the calls that can see the difference look first for
// an object that may be dropped and still holds what they are about to see,
// and only when there is one do they collect garbage (collectDropped) and go
// on:
//
//   - opening, reading, truncating, mapping or asking the size of a file that
//     a file object of this interpreter writes (settleFile);
//   - starting a process, sending a signal and ending the process with
//     os._exit or exec (settleAllFiles);
//   - reading a BytesIO, and closing a file, that a GzipFile or another
//     object of a class with a finalizer still refers to (settleBytesIO,
//     settleBeforeClose);
//   - opening a file or a database while a shelf with writeback or a dbm.dumb
//     database holds changes (settleDatabases).
//
// An object that may be dropped is one that Go has found dead, or one that is
// alive, holds data and is not a variable of the running functions or of the
// module that they were called from (framesHold). A collection that finds
// nothing is paid for nothing: collectDropped bounds the time that they take.

package vm

import (
	"time"
	"weak"
)

// fileKey names a file: its device and its inode.
type fileKey struct{ dev, ino uint64 }

// pipeKey stands for all pipes and sockets, whose two ends have numbers of
// their own.
var pipeKey = fileKey{^uint64(0), ^uint64(0)}

// fileWriter is a FileIO that is open for writing, with the objects over it
// that hold data for it.
type fileWriter struct {
	set *fileWriters
	key fileKey
	// seq is the number of the last object registered when the file was
	// opened (finEntry.seq).
	seq uint64
	// holderSeq is the number up to which holderOf has found no object that
	// has the file.
	holderSeq uint64
	// raw is the FileIO, buf the BufferedWriter or BufferedRandom over it and
	// text the TextIOWrapper over that. Go clears a weak pointer when it
	// queues the finalizer of the object.
	raw, buf, text weak.Pointer[Object]
	// hasBuf and hasText say that buf and text are set.
	hasBuf, hasText bool
	// survived is set when a collection found the file object alive.
	survived bool
}

// fileWriters are the writers of one file.
type fileWriters struct{ list []*fileWriter }

// droppedState is the part of finalizerState that this file uses. The GIL
// guards it.
type droppedState struct {
	// writers are the files that file objects have open for writing.
	writers map[fileKey]*fileWriters
	// lastHolder is the sequence number of the newest object of a Python
	// class with a finalizer, which may hold data for a file.
	lastHolder uint64
	// databases are the shelves and the databases of dbm.dumb, which write
	// their changes in their finalizer.
	databases []weak.Pointer[Object]
	// sharedFds is set when a file object was opened for writing with
	// closefd=False: the program goes on with the descriptor.
	sharedFds bool

	// settleLocks releases the locks that dropped cursors of sqlite3 have, if
	// there was a cursor (sqlite3dropped.go).
	settleLocks func(ts *ThreadState)

	// wasted is the time that the collections took that found nothing, since
	// the first one, which was at since.
	wasted time.Duration
	since  time.Time
}

// noteHolder records that obj, just registered with the number seq, may hold
// data for a file or for a database.
func (d *droppedState) noteHolder(obj Value, kind finKind, seq uint64) {
	t := obj.O.ObType
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 || kind != finDel && kind != finIO {
		return
	}
	d.lastHolder = seq
	for b := t; b != nil && b.TpFlags&Py_TPFLAGS_HEAPTYPE != 0; b = b.TpBase {
		if b.TpName == "Shelf" || b.TpName == "_Database" {
			d.databases = append(d.databases, weak.Make(obj.O))
			return
		}
	}
}

// collectDropped collects garbage and runs the finalizers of what the program
// dropped, as gc.collect() does but without its callbacks and without its
// generations, until done, if it is not nil, reports true. It returns whether
// it did, or whether a finalizer ran when done is nil.
//
// It does nothing inside a finalizer, whose queue is being run, and at the
// end of the interpreter, which finalizes every object. And it does nothing
// when the collections that did not help took more than 20 ms and a fiftieth
// of the time since the first: a program that keeps asking for what a live
// object holds, as one that asks for the size of a file while it writes it,
// goes on at its speed.
func collectDropped(ts *ThreadState, done func() bool) bool {
	fs := &ts.interp.fin
	fs.mu.Lock()
	running := fs.running
	fs.mu.Unlock()
	if running || _PyInterpreterState_GetFinalizing(ts.interp) != nil {
		return false
	}
	errno := ts.errno
	exc := PyErr_GetRaisedException(ts)
	defer func() {
		PyErr_SetRaisedException(ts, exc)
		ts.errno = errno
	}()

	n := runPendingFinalizers(ts)
	if n > 0 && done != nil && done() {
		return true
	}
	d := &fs.droppedState
	start := time.Now()
	if d.since.IsZero() {
		d.since = start
	}
	if d.wasted > 20*time.Millisecond && d.wasted > start.Sub(d.since)/50 {
		return done == nil && n > 0
	}
	for range 10 {
		python_sweep_all_frames(ts)
		collectGoGarbage()
		k := runPendingFinalizers(ts)
		n += k
		if done != nil && done() {
			return true
		}
		if k == 0 {
			break
		}
	}
	if done == nil && n > 0 {
		return true
	}
	d.wasted += time.Since(start)
	return false
}

// framesHold reports whether o is the value of a variable of a function that
// runs in ts, or of the module whose code called it. It looks at the hundred
// innermost frames.
func framesHold(ts *ThreadState, o *Object) bool {
	frame := ts.currentFrame
	for n := 0; frame != nil && n < 100; n, frame = n+1, frame.previous {
		if !PyCode_Check(frame.fExecutable) {
			continue
		}
		// The registers after the variables may still hold what an
		// expression has used and dropped.
		vars := frame.localsplus
		vars = vars[:min(len(vars), _PyFrame_GetCode(frame).coNlocalsplus)]
		for _, v := range vars {
			if v.O == o {
				return true
			}
			if v.O != nil && v.O.ObType == &PyCell_Type && cast[PyCellObject](v.O).obRef.O == o {
				return true
			}
		}
		if !frame.fLocals.IsNULL() && PyDict_Check(frame.fLocals) && dictHasValue(frame.fLocals, o) {
			return true
		}
	}
	return false
}

// dictHasValue reports whether o is one of the first 4096 values of dict.
func dictHasValue(dict Value, o *Object) bool {
	pos := 0
	var key, value Value
	for n := 0; n < 4096 && PyDict_Next(dict, &pos, &key, &value); n++ {
		if value.O == o {
			return true
		}
	}
	return false
}

// instanceHas reports whether o is the value of an attribute in the __dict__
// of v.
func instanceHas(v Value, o *Object) bool {
	if dictptr := _PyObject_ComputedDictPointer(v); dictptr != nil && *dictptr != nil {
		return dictHasValue((*dictptr).value(), o)
	}
	if ext, ok := instanceShapeStorage(v); ok {
		for _, x := range ext.shapeValues {
			if x.O == o {
				return true
			}
		}
	}
	return false
}

// holderOf looks for the objects of a Python class with a finalizer that have
// a or b (which may be nil) as an attribute, among the limit newest objects
// registered after the number after: a GzipFile, a ZipFile or a Wave_write
// writes what it still holds when it is finalized. A closed one no longer
// refers to its file. It reports whether there is one, and whether there is
// one that the program may have dropped.
func holderOf(ts *ThreadState, a, b *Object, after uint64, limit int) (found, dropped bool) {
	fs := &ts.interp.fin
	if fs.lastHolder <= after {
		return false, false
	}
	for i := len(fs.registry) - 1; i >= 0 && limit > 0; i, limit = i-1, limit-1 {
		e := &fs.registry[i]
		if e.seq <= after {
			break
		}
		if e.kind != finDel && e.kind != finIO {
			continue
		}
		o := e.wp.Value()
		if o == nil || o == a || o == b || o.ObType.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
			continue
		}
		if o.ObType.TpName == "_TemporaryFileCloser" {
			// The closer of a NamedTemporaryFile holds no data.
			continue
		}
		if v := (Value{O: o}); (a != nil && instanceHas(v, a) || b != nil && instanceHas(v, b)) && !isFinalizedObject(v) {
			// The newest may be the one that reads what an older one left.
			found = true
			if !framesHold(ts, o) {
				return true, true
			}
		}
	}
	return found, false
}

// settleDatabases finalizes the shelves and the databases of dbm.dumb that
// the program dropped and that hold changes: the caller opens a file, which
// may be theirs.
func settleDatabases(ts *ThreadState) {
	fs := &ts.interp.fin
	if len(fs.databases) == 0 {
		return
	}
	pending := func() bool {
		found := false
		live := fs.databases[:0]
		for _, wp := range fs.databases {
			o := wp.Value()
			if o == nil {
				continue
			}
			live = append(live, wp)
			found = found || databaseChanged(ts, Value{O: o}) && !framesHold(ts, o)
		}
		clear(fs.databases[len(live):])
		fs.databases = live
		return found
	}
	if fs.finalizerQueueLen() > 0 {
		runPendingFinalizers(ts)
	}
	if pending() {
		collectDropped(ts, func() bool { return !pending() })
	}
}

// databaseChanged reports whether v, a shelve.Shelf or a dbm.dumb database,
// has something to write when it is finalized: the cache of a shelf with
// writeback, or an index that changed.
func databaseChanged(ts *ThreadState, v Value) bool {
	attr := func(name string) Value {
		var x Value
		if dictptr := _PyObject_ComputedDictPointer(v); dictptr != nil && *dictptr != nil {
			if PyDict_GetItemStringRef(ts, (*dictptr).value(), name, &x) < 0 {
				PyErr_Clear(ts)
			}
		} else if ext, ok := instanceShapeStorage(v); ok {
			x, _, _ = shapeLookupSlot(ext, PyUnicode_InternFromString(ts, name))
		}
		return x
	}
	if cache := attr("cache"); !cache.IsNULL() && PyDict_Check(cache) && PyDict_Size(ts, cache) > 0 {
		return true
	}
	return Is(attr("_modified"), Py_True)
}
