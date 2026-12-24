//go:build darwin || linux

// Two file objects over one raw stream or one descriptor, when the program
// drops both at the same time.
//
// The first finalizer closes the stream, and what the other object still holds
// is lost. In CPython the reference counts give the order: a frame that ends
// drops its variables from the last one to the first, so a BufferedWriter that
// was made after the BufferedReader over the same stream is flushed first, and
// a BufferedRWPair drops its writer before its reader (since 3.15). orochi
// finds both in one collection, or at the exit. It finalizes the one with data
// first, whichever was made first: where CPython loses the data, it is written.
//
// It cannot do that when a collection of Go's own, not one of gc.collect() or of
// a call that looks for dropped objects, has queued the one without data and has
// not found the other yet.

package vm

import "slices"

// sharedStream is what the finalizer of a file object or of a socket closes: a
// raw stream, a descriptor or both.
type sharedStream struct {
	raw *Object
	fd  int
}

// pyioUnder returns the attribute that has the stream under an instance of the
// class of _pyio with this name, or "".
func pyioUnder(class string) string {
	switch class {
	case "BufferedReader", "BufferedWriter":
		return "_raw"
	case "TextIOWrapper":
		return "_buffer"
	case "BufferedRWPair":
		return "writer"
	}
	return ""
}

// streamsOf calls visit for the streams that the finalizer of v closes, and
// reports whether v holds data that it writes first. BufferedRandom of _pyio is
// a subclass of its BufferedWriter.
func streamsOf(ts *ThreadState, v Value, visit func(sharedStream)) (unwritten bool) {
	left := maxStreamObjects
	return streamsUnder(ts, v, visit, &left)
}

// maxStreamObjects is the number of objects that streamsOf looks at: a program
// can make a BufferedRWPair that runs over itself.
const maxStreamObjects = 32

// streamsUnder is streamsOf, which looks at no more than *left objects.
func streamsUnder(ts *ThreadState, v Value, visit func(sharedStream), left *int) (unwritten bool) {
	for depth := 0; *left > 0; depth++ {
		*left--
		if v.O == nil {
			break
		}
		t, under := v.O.ObType, ""
		for ; t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 && t.TpBase != nil; t = t.TpBase {
			if under == "" {
				under = pyioUnder(t.TpName)
			}
		}
		var reader Value
		switch t {
		case &PyTextIOWrapper_Type:
			text := cast[textio](v.O)
			if text.ok == 0 || text.detached != 0 {
				return unwritten
			}
			unwritten = unwritten || text.pending_bytes_count > 0
			v = text.buffer
		case &PyBufferedReader_Type, &PyBufferedWriter_Type, &PyBufferedRandom_Type:
			b := cast[buffered](v.O)
			if b.ok == 0 || b.detached != 0 {
				return unwritten
			}
			unwritten = unwritten || VALID_WRITE_BUFFER(b) && b.writePos < b.writeEnd
			v = b.raw
		case &PyBufferedRWPair_Type:
			reader, v = cast[rwpair](v.O).reader, cast[rwpair](v.O).writer
		case &PyFileIO_Type:
			f, fd := cast[fileio](v.O), -1
			if f.closefd || unwritten {
				fd = f.fd
			}
			visit(sharedStream{v.O, fd})
			return unwritten
		case &sock_type:
			visit(sharedStream{v.O, int(cast[PySocketSockObject](v.O).sock_fd.Load())})
			return unwritten
		default:
			switch under {
			case "":
				if depth > 0 {
					visit(sharedStream{v.O, -1})
				}
				return unwritten
			case "_raw":
				buf := instanceAttr(ts, v, "_write_buf")
				unwritten = unwritten || !buf.IsNULL() && PyByteArray_CheckExact(buf) && PyByteArray_GET_SIZE(buf) > 0
			case "writer":
				reader = instanceAttr(ts, v, "reader")
			}
			v = instanceAttr(ts, v, under)
		}
		if reader.O != nil {
			unwritten = streamsUnder(ts, reader, visit, left) || unwritten
		}
	}
	return unwritten
}

// closesTooEarly looks at n objects, which object returns, or nil for one that is
// left out. It calls found(i, j) when the object i holds no data and closes a
// stream for which the object j does.
func closesTooEarly(ts *ThreadState, n int, object func(i int) *Object, found func(i, j int)) {
	var raws map[*Object][]int
	var fds map[int][]int
	var streams []sharedStream
	collect := func(s sharedStream) { streams = append(streams, s) }
	look := func(i int) (unwritten bool) {
		streams = streams[:0]
		o := object(i)
		return o != nil && streamsOf(ts, Value{O: o}, collect)
	}
	for i := range n {
		if !look(i) {
			continue
		}
		if raws == nil {
			raws, fds = map[*Object][]int{}, map[int][]int{}
		}
		for _, s := range streams {
			raws[s.raw] = append(raws[s.raw], i)
			if s.fd >= 0 {
				fds[s.fd] = append(fds[s.fd], i)
			}
		}
	}
	if raws == nil {
		return
	}
	for i := range n {
		if look(i) {
			continue
		}
		for _, s := range streams {
			for _, j := range raws[s.raw] {
				found(i, j)
			}
			if s.fd >= 0 {
				for _, j := range fds[s.fd] {
					found(i, j)
				}
			}
		}
	}
}

// sortQueued puts list, finalizers that a collection has queued, in the order in
// which they run: the oldest object first, but one that closes a stream after
// those that hold data for it.
func sortQueued(ts *ThreadState, list []finQueued) {
	sortBySeq(list)
	for i := range list {
		list[i].late = false
	}
	if len(list) < 2 {
		return
	}
	last := -1
	early := map[int]bool{}
	closesTooEarly(ts, len(list), func(i int) *Object { return list[i].o }, func(i, j int) {
		if j > i {
			early[i], last = true, max(last, j)
		}
	})
	var late []finQueued
	n := 0
	for i := range last + 1 {
		if early[i] {
			list[i].late = true
			late = append(late, list[i])
		} else {
			list[n] = list[i]
			n++
		}
	}
	copy(list[n:], late)
}

// waitsForWriter returns the objects of the queue that close a stream for which
// another one holds data that the caller does not finalize now, as may does not
// allow it.
func (fs *finalizerState) waitsForWriter(ts *ThreadState, may func(q *finQueued) bool) map[*Object]bool {
	if fs.finalizerQueueLen() < 2 {
		return nil
	}
	fs.mu.Lock()
	all := slices.Concat(fs.batch, fs.queue)
	fs.mu.Unlock()
	if len(all) < 2 || !slices.ContainsFunc(all, func(q finQueued) bool { return q.o != nil && !may(&q) }) {
		return nil
	}
	waits := map[*Object]bool{}
	closesTooEarly(ts, len(all), func(i int) *Object { return all[i].o }, func(i, j int) {
		if !may(&all[j]) {
			waits[all[i].o] = true
		}
	})
	return waits
}

// streamInUse reports whether o, whose finalizer is next, closes a stream that a
// finalizer uses now, in another thread or around the caller: that one may still
// write to it.
func (fs *finalizerState) streamInUse(ts *ThreadState, o *Object) bool {
	if o == nil || fs.active == 0 {
		return false
	}
	var streams []sharedStream
	streamsOf(ts, Value{O: o}, func(s sharedStream) { streams = append(streams, s) })
	return len(streams) != 0 && finalizing(ts, func(x *Object) bool {
		found := false
		streamsOf(ts, Value{O: x}, func(s sharedStream) {
			found = found || slices.ContainsFunc(streams, func(own sharedStream) bool {
				return own.raw == s.raw || own.fd >= 0 && own.fd == s.fd
			})
		})
		return found
	})
}
