//go:build darwin || linux

// The files of dropped.go: the file objects that are open for writing, and
// the calls that look first whether the program dropped one. A call that finds
// no file descriptor left closes the dropped files and tries again
// (collectDescriptors).

package vm

import (
	"slices"
	"time"
	"weak"

	"golang.org/x/sys/unix"
)

// fileKeyOf returns the key of the file that st describes, and whether it is
// one that the writers are kept of: a regular file, a pipe or a socket.
func fileKeyOf(st *unix.Stat_t) (fileKey, bool) {
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		return fileKey{uint64(st.Dev), st.Ino}, true
	case unix.S_IFIFO, unix.S_IFSOCK:
		return pipeKey, true
	}
	return fileKey{}, false
}

// processCPUTime returns the CPU time that the process has used, or 0 when the
// system does not say.
func processCPUTime() time.Duration {
	var t unix.Timespec
	if unix.ClockGettime(unix.CLOCK_PROCESS_CPUTIME_ID, &t) != nil {
		return 0
	}
	return time.Duration(t.Nano())
}

// fileWriterOpened records self, a FileIO that __init__ has opened, when it
// is open for writing.
func fileWriterOpened(ts *ThreadState, self *fileio) {
	if !self.writable || self.statAtopen == nil {
		return
	}
	key, ok := fileKeyOf(self.statAtopen)
	if !ok {
		return
	}
	fs := &ts.interp.fin
	if fs.writers == nil {
		fs.writers = map[fileKey]*fileWriters{}
	}
	set := fs.writers[key]
	if set == nil {
		set = &fileWriters{}
		fs.writers[key] = set
	}
	w := &fileWriter{set: set, key: key, seq: fs.nextSeq, raw: weak.Make(&self.Object), inVariable: true}
	w.holders.near = max(w.seq, nearOld) - nearOld
	w.rawHolders.seq, w.rawHolders.near = w.seq, w.seq
	set.list = append(set.list, w)
	self.writer = w
	idle_watch(ts.interp)
	if !self.closefd {
		fs.sharedFds = true
	}
}

// fileWriterClosed takes self, a FileIO that is closed, off the record.
func fileWriterClosed(ts *ThreadState, self *fileio) {
	if w := self.writer; w != nil {
		self.writer = nil
		w.remove(&ts.interp.fin)
	}
}

// remove takes w off the record of its file.
func (w *fileWriter) remove(fs *finalizerState) {
	fs.written++
	list := w.set.list
	for i, x := range list {
		if x == w {
			copy(list[i:], list[i+1:])
			list[len(list)-1] = nil
			w.set.list = list[:len(list)-1]
			break
		}
	}
	if len(w.set.list) == 0 && fs.writers[w.key] == w.set {
		delete(fs.writers, w.key)
	}
}

// fileWritersForget forgets the files that are open: the standard streams,
// which the start-up has made and which the exit flushes.
func fileWritersForget(ts *ThreadState) {
	for _, set := range ts.interp.fin.writers {
		clear(set.list)
		set.list = nil
	}
	ts.interp.fin.writers = nil
	ts.interp.fin.sharedFds = false
}

// writerOf returns the record of raw, a FileIO that is open for writing, or
// nil.
func writerOf(raw Value) *fileWriter {
	if raw.O == nil || !PyObject_TypeCheck(raw, &PyFileIO_Type) {
		return nil
	}
	return PyFileIO_CAST(raw).writer
}

// fileWriterBuffered records that self, a BufferedWriter or a
// BufferedRandom, writes to its raw file.
func fileWriterBuffered(self *buffered) {
	if w := writerOf(self.raw); w != nil {
		w.buf, w.hasBuf = weak.Make(&self.Object), true
	}
}

// fileWriterText records that self, a TextIOWrapper, writes to its buffer.
func fileWriterText(self *textio) {
	b := self.buffer
	if b.IsNULL() { // the buffer's seekable() has called self.__init__, which failed
		return
	}
	if !PyObject_TypeCheck(b, &PyBufferedWriter_Type) && !PyObject_TypeCheck(b, &PyBufferedRandom_Type) {
		return
	}
	if w := writerOf(buffered_CAST(b).raw); w != nil {
		w.text, w.hasText = weak.Make(&self.Object), true
	}
}

// idleDropped reports whether there is an object that somebody may wait for
// and that the program may have dropped: a socket or a file object of a pipe
// that is open, a file object with data for a file, or a lock of sqlite3. A
// file object that a collection of idleCollector found alive, whose number is
// not above seen, does not count again: a program may keep it for its log.
func idleDropped(ts *ThreadState, seen uint64) bool {
	fs := &ts.interp.fin
	if set := fs.writers[pipeKey]; set != nil && len(set.list) > 0 {
		return true
	}
	fs.compactSockets()
	if len(fs.sockets) > 0 || fs.locksHeld != nil && fs.locksHeld() {
		return true
	}
	for _, set := range fs.writers {
		for _, w := range set.list {
			if w.seq > seen && w.state(ts) != dropNone {
				return true
			}
		}
	}
	return false
}

// compactSockets drops the entries of the sockets that are closed.
func (d *droppedState) compactSockets() {
	d.sockets = slices.DeleteFunc(d.sockets, func(p weak.Pointer[Object]) bool {
		o := p.Value()
		return o == nil || get_sock_fd(cast[PySocketSockObject](o)) == INVALID_SOCKET
	})
}

// noteSocket records the socket s for idleDropped.
func (d *droppedState) noteSocket(ts *ThreadState, s *Object) {
	if len(d.sockets) == cap(d.sockets) {
		d.compactSockets()
	}
	d.sockets = append(d.sockets, weak.Make(s))
	idle_watch(ts.interp)
}

// nativeFinalizer reports whether the finalizer of o runs no Python code: o is
// a socket, or a file object of C all the way down that no thread is using.
func nativeFinalizer(o *Object) bool {
	for range 3 {
		var under Value
		switch o.ObType {
		case &PyFileIO_Type:
			return true
		case &PyTextIOWrapper_Type:
			under = cast[textio](o).buffer
		case &PyBufferedReader_Type, &PyBufferedWriter_Type, &PyBufferedRandom_Type:
			b := cast[buffered](o)
			if b.owner != 0 {
				return false
			}
			under = b.raw
		default:
			return isFunc(o.ObType.TpFinalize, sock_finalize)
		}
		if under.O == nil {
			return true
		}
		o = under.O
	}
	return false
}

// nativeOnceUnused reports whether o is a file object of C over a buffered file
// that a thread is using, so that nativeFinalizer may accept o when the thread is
// done.
func nativeOnceUnused(o *Object) bool {
	for range 3 {
		var under Value
		switch o.ObType {
		case &PyTextIOWrapper_Type:
			under = cast[textio](o).buffer
		case &PyBufferedReader_Type, &PyBufferedWriter_Type, &PyBufferedRandom_Type:
			b := cast[buffered](o)
			if b.owner != 0 {
				return true
			}
			under = b.raw
		}
		if under.O == nil {
			return false
		}
		o = under.O
	}
	return false
}

// usesBusyFile reports whether the finalizer of o may ask for the lock of a
// buffered file that a thread has: o is a file object over it, or an object
// with one as an attribute.
func usesBusyFile(o *Object) bool {
	busy := func(o *Object) bool {
		if o != nil && PyObject_TypeCheck(Value{O: o}, &PyTextIOWrapper_Type) {
			o = cast[textio](o).buffer.O
		}
		if o == nil {
			return false
		}
		v := Value{O: o}
		return (PyObject_TypeCheck(v, &PyBufferedReader_Type) || PyObject_TypeCheck(v, &PyBufferedWriter_Type) ||
			PyObject_TypeCheck(v, &PyBufferedRandom_Type)) && buffered_CAST(v).owner != 0
	}
	if o == nil { // sys.stderr when the program has deleted it
		return false
	}
	if busy(o) {
		return true
	}
	if dictptr := _PyObject_ComputedDictPointer(Value{O: o}); dictptr != nil && *dictptr != nil {
		pos := 0
		var key, value Value
		for n := 0; n < 4096 && PyDict_Next((*dictptr).value(), &pos, &key, &value); n++ {
			if busy(value.O) {
				return true
			}
		}
		return false
	}
	if ext, ok := instanceShapeStorage(Value{O: o}); ok {
		return slices.ContainsFunc(ext.shapeValues, func(x Value) bool { return busy(x.O) })
	}
	return false
}

// state says whether w may be a file object that the program dropped before
// what it was given reached the file, or one that a dropped object still has
// to write to.
func (w *fileWriter) state(ts *ThreadState) dropState {
	files := fileObjects{w.raw.Value(), w.buf.Value(), w.text.Value()}
	if files[0] == nil || w.hasBuf && files[1] == nil || w.hasText && files[2] == nil {
		return w.gone(ts)
	}
	top, dirty := files[0], false
	if w.hasBuf {
		top = files[1]
		b := cast[buffered](top)
		dirty = b.ok != 0 && b.writeEnd != -1 && b.writePos < b.writeEnd
	}
	if w.hasText {
		if t := cast[textio](files[2]); t.detached == 0 {
			top = files[2]
			dirty = dirty || t.pending_bytes_count > 0
		}
	}
	if found, state := w.holder(ts, files, top); found {
		return state
	}
	if dirty && !framesHold(ts, top) {
		return ts.interp.fin.maybe(w.seq)
	}
	return dropNone
}

// holder is holderMark.look for files, the file objects of w, of which the program uses
// top. The first look is at all objects, as far as lookFrom allows it: the owner can be
// much older than the file.
// Those that are a little older than it are looked at each time, as one of them may have
// opened it for itself in another thread just now.
func (w *fileWriter) holder(ts *ThreadState, files fileObjects, top *Object) (found bool, state dropState) {
	fs := &ts.interp.fin
	if fs.lastHolder == 0 {
		return false, dropNone
	}
	m := &w.holders
	if w.inVariable && !framesHold(ts, top) {
		w.inVariable = false
		*m = holderMark{near: m.near}
	}
	if fs.lastHolder > m.near && (m.owners == nil || m.near < fs.nearHolders(nearOld)) { // else look does it
		m.scan(fs, &files, m.near, w.seq)
	}
	return m.look(ts, files)
}

// gone is the state of w when Go has found one of its objects dead: dropGone,
// unless it is the finalizer of that object that asks.
func (w *fileWriter) gone(ts *ThreadState) dropState {
	if w.finalizes(ts) {
		return dropNone
	}
	return dropGone
}

// writerUnder returns the record of the file that o, a file object, writes, or nil.
func writerUnder(o *Object) *fileWriter {
	if PyObject_TypeCheck(Value{O: o}, &PyTextIOWrapper_Type) {
		o = cast[textio](o).buffer.O
	}
	if o != nil && (PyObject_TypeCheck(Value{O: o}, &PyBufferedWriter_Type) || PyObject_TypeCheck(Value{O: o}, &PyBufferedRandom_Type)) {
		o = cast[buffered](o).raw.O
	}
	return writerOf(Value{O: o})
}

// need returns the function that reports whether o has to be finalized before set
// has nothing more to write: o is a file object of one of the writers other than
// that of self, or an object with one as an attribute.
func (set *fileWriters) need(self *fileio) func(o *Object) bool {
	return func(o *Object) bool {
		if w := writerUnder(o); w != nil {
			return w.set == set && w.before(self)
		}
		return slices.ContainsFunc(set.list, func(w *fileWriter) bool {
			files := fileObjects{w.raw.Value(), w.buf.Value(), w.text.Value()}
			return files.heldBy(o)
		})
	}
}

// flushable reports whether flush can write what w holds: its objects are
// exact file objects of C that no thread is using, and no other object has
// something to write to them.
func (w *fileWriter) flushable(ts *ThreadState) bool {
	raw, buf, text := w.raw.Value(), w.buf.Value(), w.text.Value()
	if raw == nil || raw.ObType != &PyFileIO_Type || buf == nil ||
		buf.ObType != &PyBufferedWriter_Type && buf.ObType != &PyBufferedRandom_Type {
		return false
	}
	if b := cast[buffered](buf); b.ok <= 0 || b.owner != 0 || b.raw.O != raw || cast[fileio](raw).fd < 0 {
		return false
	}
	if w.hasText && (text == nil || text.ObType != &PyTextIOWrapper_Type || cast[textio](text).buffer.O != buf) {
		return false
	}
	top := buf
	if w.hasText {
		top = text
	}
	found, _ := w.holder(ts, fileObjects{raw, buf, text}, top)
	return !found
}

// flush writes what w, which is flushable, holds to the file. For a file
// object that the program dropped the file is then as if it had been closed. A
// live one writes earlier than in CPython. An error leaves the data where it
// was, for the next flush to report. It reports whether it wrote everything.
func (w *fileWriter) flush(ts *ThreadState) bool {
	buf := w.buf.Value()
	if buf == nil {
		return false
	}
	ending := w.ending
	w.ending = true
	defer func() { w.ending = ending }()
	errno := ts.errno
	exc := PyErr_GetRaisedException(ts)
	b := cast[buffered](buf)
	ok := !_io__Buffered_flush_impl(ts, b).IsNULL()
	size, mask := b.bufferSize, b.bufferMask
	if text := w.text.Value(); ok && w.hasText && text != nil {
		if t := cast[textio](text); t.pending_bytes_count > 0 {
			// The text goes to the empty buffer. When that has no room for
			// it, an error would lose it, so the buffer is larger until the
			// text is written.
			if t.pending_bytes_count >= size {
				b.bufferSize, b.bufferMask = t.pending_bytes_count+1, 0
			}
			ok = _textiowrapper_writeflush(ts, t) == 0 && !_io__Buffered_flush_impl(ts, b).IsNULL()
		}
	}
	if !ok {
		PyErr_Clear(ts)
	} else if b.owner == 0 {
		// Many dropped files can wait for their finalizers.
		b.bufferMem, b.bufferSize, b.bufferMask = nil, size, mask
	}
	ts.interp.fin.written++
	PyErr_SetRaisedException(ts, exc)
	ts.errno = errno
	return ok
}

// lookAgain clears what a collection has shown: the pointers to objects that
// were finalized without closing the file, as a TextIOWrapper that is
// detached.
func (w *fileWriter) lookAgain(fs *finalizerState) {
	if w.raw.Value() == nil {
		w.remove(fs)
		return
	}
	if w.hasBuf && w.buf.Value() == nil {
		w.hasBuf = false
	}
	if w.hasText && w.text.Value() == nil {
		w.hasText = false
	}
}

// settleFile finalizes the file objects that write the file that st describes
// and that the program dropped, so that the file has what they held. self, if
// it is not nil, is the FileIO that asks. It reports whether the file may have
// changed, after which st is out of date. When the caller asked for st without
// the GIL, it is out of date too if droppedState.written has changed.
func settleFile(ts *ThreadState, st *unix.Stat_t, self *fileio) bool {
	fs := &ts.interp.fin
	if len(fs.writers) == 0 || st == nil {
		return false
	}
	key, ok := fileKeyOf(st)
	if !ok || key == pipeKey {
		return false
	}
	set := fs.writers[key]
	if set == nil || len(set.list) == 1 && self != nil && set.list[0] == self.writer {
		return false
	}
	return set.settle(ts, self, nil)
}

// before reports whether a call of self, a FileIO or nil, waits for what w holds.
// It is another writer, and an older one when that of self is ending: many that
// the program has dropped write one after the other, the oldest first, and not
// each in the write of the one before it.
func (w *fileWriter) before(self *fileio) bool {
	if self == nil {
		return true
	}
	own := self.writer
	return w != own && (own == nil || !own.ending || w.seq < own.seq)
}

// finalizes reports whether ts runs the finalizer of a file object of w.
func (w *fileWriter) finalizes(ts *ThreadState) bool {
	for c := ts.finalizing; c != nil; c = c.outer {
		if c.o != nil && writerUnder(c.o) == w {
			return true
		}
	}
	return false
}

// state is the state of the writers of set that self waits for (before).
func (set *fileWriters) state(ts *ThreadState, self *fileio) dropState {
	state := dropNone
	for _, w := range set.list {
		if w.before(self) {
			state = max(state, w.state(ts))
		}
	}
	return state
}

// settle is settleFile for the writers of set. It goes on as soon as ready, if
// there is one, reports true.
func (set *fileWriters) settle(ts *ThreadState, self *fileio, ready func() bool) bool {
	state := func() dropState {
		if ready != nil && ready() {
			return dropNone
		}
		return set.state(ts, self)
	}
	fs := &ts.interp.fin
	n := len(set.list)
	ran := settleQueue(ts) > 0
	switch state() {
	case dropNone:
		return ran || len(set.list) != n
	case dropMaybe:
		if goHeapIsBig() && set.flush(ts, self) {
			return true
		}
	}
	for range 3 {
		how := collectLookup
		if set.flushable(ts, self) {
			how = collectFlushable
		}
		before, gone := fs.collections, state() == dropGone
		if collectDropped(ts, how, set.need(self), state) {
			return true
		}
		collected := fs.collections != before
		set.lookAgain(ts, collected)
		if !collected && set.flush(ts, self) {
			return true
		}
		if now := state(); now == dropNone || now == dropMaybe && (collected || !gone) {
			break
		}
		// A collection of the program has found one in the meantime, which
		// flush no longer can write, or lookAgain has shown what lay behind one
		// that was gone.
	}
	return ran || len(set.list) != n
}

// lookAgain is fileWriter.lookAgain for the writers of set for which no finalizer
// is left that closes one.
func (set *fileWriters) lookAgain(ts *ThreadState, collected bool) {
	fs := &ts.interp.fin
	for _, w := range append([]*fileWriter(nil), set.list...) {
		closes := func(o *Object) bool { return writerUnder(o) == w }
		if fs.finalizerQueueLen() > 0 && fs.queuedNeeds(ts, closes) || fs.active > 0 && finalizing(ts, closes) {
			continue
		}
		w.lookAgain(fs)
		w.survived = w.survived || collected
	}
}

// flushable reports whether flush can write what the writers of set hold that
// the program may have dropped.
func (set *fileWriters) flushable(ts *ThreadState, self *fileio) bool {
	for _, w := range set.list {
		if w.before(self) && w.state(ts) != dropNone && !w.flushable(ts) {
			return false
		}
	}
	return true
}

// flush writes what the writers of set hold that the program may have
// dropped, and reports whether it was all.
func (set *fileWriters) flush(ts *ThreadState, self *fileio) bool {
	if set.key() == pipeKey {
		// The reader waits for the end of the data, too.
		return false
	}
	all := true
	for _, w := range append([]*fileWriter(nil), set.list...) {
		if !w.before(self) || w.state(ts) == dropNone {
			continue
		}
		all = w.flushable(ts) && w.flush(ts) && all
	}
	return all
}

// key returns the file of set.
func (set *fileWriters) key() fileKey {
	if len(set.list) == 0 {
		return fileKey{}
	}
	return set.list[0].key
}

// writerDropped reports whether the program may have dropped the file object
// of one of the writers, so that it is worth asking the system which file the
// caller has. It looks at a few of them only.
func writerDropped(ts *ThreadState) bool {
	fs := &ts.interp.fin
	if len(fs.writers) == 0 {
		return false
	}
	if len(fs.writers) > 8 || fs.finalizerQueueLen() > 0 {
		return true
	}
	for _, set := range fs.writers {
		if len(set.list) > 8 {
			return true
		}
		for _, w := range set.list {
			if w.state(ts) != dropNone || w.key == pipeKey {
				return true
			}
		}
	}
	return false
}

// settlePath is settleFile for the file named path, which the caller is about
// to truncate or to replace.
func settlePath(ts *ThreadState, path string) {
	if !writerDropped(ts) {
		return
	}
	var st unix.Stat_t
	var err error
	if sb := ts.interp.sandbox; sb != nil {
		err = sb.Stat(path, true, &st)
	} else {
		err = unix.Stat(path, &st)
	}
	if err == nil {
		settleFile(ts, &st, nil)
	}
}

// settleFd is settleFile for the file of the descriptor fd, which the caller
// has checked.
func settleFd(ts *ThreadState, fd int) {
	if !writerDropped(ts) {
		return
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) == nil {
		settleFile(ts, &st, nil)
	}
}

// settleReadFd is settleFile before a read of the descriptor fd.
func settleReadFd(ts *ThreadState, fd int) {
	if !writerDropped(ts) {
		return
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return
	}
	if key, ok := fileKeyOf(&st); ok && key == pipeKey {
		settlePipe(ts, fd)
	} else {
		settleFile(ts, &st, nil)
	}
}

// collectDescriptors is called with the error of a call that makes a file
// descriptor, in ts.errno. When there is none left it closes the files,
// sockets, pipes and directories that the program dropped, and reports whether
// the caller should try again.
func collectDescriptors(ts *ThreadState) bool {
	if ts.errno != int(unix.EMFILE) && ts.errno != int(unix.ENFILE) {
		return false
	}
	return collectDropped(ts, collectFailure, nil, func() dropState {
		// Two are free, which is what a caller needs at most.
		var fds [2]int
		if unix.Pipe(fds[:]) != nil {
			return dropMaybe
		}
		unix.Close(fds[0])
		unix.Close(fds[1])
		return dropNone
	})
}

// settleAccept is collectDescriptors before an accept of the socket fd. It
// cannot come after it: macOS drops the connection for which there is no
// descriptor.
func settleAccept(ts *ThreadState, fd int) {
	dup, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
	if err == nil {
		unix.Close(dup)
		return
	}
	errno := ts.errno
	if e, ok := err.(unix.Errno); ok {
		ts.errno = int(e)
		collectDescriptors(ts)
	}
	ts.errno = errno
}

// flockDropped takes the flock lock code for fd when that needs no waiting,
// and reports whether it did. A file object that the program dropped may have
// the lock: a function that locks a file and returns without closing it would
// otherwise wait for itself the next time.
func flockDropped(ts *ThreadState, fd, code int) bool {
	if code&(LOCK_SH|LOCK_EX) == 0 {
		return false
	}
	try := func() dropState {
		if flock(ts, fd, code|LOCK_NB) == 0 {
			return dropNone
		}
		return dropMaybe
	}
	if try() == dropNone {
		return true
	}
	return ts.errno == int(unix.EWOULDBLOCK) && collectDropped(ts, collectFailure, nil, try)
}

// settleSharedFd is settleFd before a call that moves the position of fd or
// that writes to it, which matters to a file object with closefd=False only:
// any other one closes its descriptor.
func settleSharedFd(ts *ThreadState, fd int) {
	if ts.interp.fin.sharedFds {
		settleFd(ts, fd)
	}
}

// settleRead is settleFile before a read of self. Its finalizers may close
// self.
func settleRead(ts *ThreadState, self *fileio) {
	fs := &ts.interp.fin
	if len(fs.writers) == 0 || self.fd < 0 {
		return
	}
	if self.regular() {
		settleFile(ts, self.statAtopen, self)
	} else if sandboxFdKnown(ts, self.fd) {
		settlePipe(ts, self.fd)
	}
}

// settleBufferedRead is settleRead before self reads its raw file with its
// lock, where a finalizer of Python code cannot run. Here one may run, and use
// close or detach self: then it returns false with the exception of C's checks
// at the start of the method, where closed is the message for a closed file.
func settleBufferedRead(ts *ThreadState, self *buffered, closed string) bool {
	raw := self.raw.O
	if len(ts.interp.fin.writers) == 0 || raw == nil || raw.ObType != &PyFileIO_Type {
		return true
	}
	settleRead(ts, cast[fileio](raw))
	return buffered_CHECK_INITIALIZED(ts, self) && buffered_CHECK_CLOSED(ts, self, closed)
}

// settleWrite is settleFile before a write of self: another file object of
// the same file, or a GzipFile over self, may have been dropped first.
func settleWrite(ts *ThreadState, self *fileio) {
	w := self.writer
	if w == nil {
		return
	}
	settleRawHolders(ts, self)
	if len(w.set.list) > 1 && w.key != pipeKey {
		if !w.ending && w.finalizes(ts) {
			w.ending = true
			defer func() { w.ending = false }()
		}
		if w.ending && w.set.state(ts, self) == dropNone {
			return
		}
		w.set.settle(ts, self, nil)
	}
}

// settleRawHolders is settleHolders for a FileIO without a buffer.
func settleRawHolders(ts *ThreadState, self *fileio) {
	if w := self.writer; w != nil && !w.hasBuf && !w.rawHolders.idle(&ts.interp.fin) {
		w.rawHolders.settle(ts, &self.Object)
	}
}

// settlePipe finalizes the file objects that write to pipes and that the
// program dropped, when a read of fd, a pipe or a socket, would wait: for
// what they hold, or for the end of the data, which comes when the last
// writer is closed.
func settlePipe(ts *ThreadState, fd int) {
	fs := &ts.interp.fin
	set := fs.writers[pipeKey]
	if set == nil {
		return
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	// Also while it waits for the finalizer of a writer, of another pipe
	// maybe, that another thread runs.
	ready := func() bool {
		n, err := unix.Poll(fds, 0)
		return err != nil || n > 0
	}
	if ready() {
		return
	}
	set.settle(ts, nil, ready)
	for _, w := range set.list {
		if raw := w.raw.Value(); raw != nil && !w.survived && !w.held(ts) {
			before := fs.collections
			collectDropped(ts, collectFailure, set.need(nil), func() dropState {
				if ready() {
					return dropNone
				}
				return dropMaybe
			})
			set.lookAgain(ts, fs.collections != before)
			return
		}
	}
}

// held reports whether the file object of w, or one over it, is a variable of
// the running functions.
func (w *fileWriter) held(ts *ThreadState) bool {
	for _, p := range []weak.Pointer[Object]{w.text, w.buf, w.raw} {
		if o := p.Value(); o != nil && framesHold(ts, o) {
			return true
		}
	}
	return false
}

// settleAllFiles is settleFile for every file: the caller starts a process or
// ends this one, which another process may have waited for.
func settleAllFiles(ts *ThreadState) {
	fs := &ts.interp.fin
	settleDatabases(ts)
	if fs.settleLocks != nil {
		fs.settleLocks(ts)
	}
	if len(fs.writers) == 0 {
		return
	}
	sets := make([]*fileWriters, 0, len(fs.writers))
	for _, set := range fs.writers {
		sets = append(sets, set)
	}
	for _, set := range sets {
		set.settle(ts, nil, nil)
	}
}

// settleBeforeClose finalizes what the program dropped and that still has to
// write to self, a buffered file that is about to be closed: a GzipFile or a
// TextIOWrapper over it.
func settleBeforeClose(ts *ThreadState, self *buffered) {
	w := writerOf(self.raw)
	if w == nil || !w.hasText && self.holders.idle(&ts.interp.fin) {
		return
	}
	files := fileObjects{&self.Object}
	pending := func() dropState {
		if writerOf(self.raw) != w {
			// A finalizer has closed the file.
			return dropNone
		}
		_, state := self.holders.look(ts, files)
		if state == dropGone || state == dropMaybe && ts.interp.fin.enough() || !w.hasText {
			return state
		}
		text := w.text.Value()
		if text == nil {
			return w.gone(ts)
		}
		if t := cast[textio](text); t.detached == 0 && t.pending_bytes_count > 0 && !framesHold(ts, text) {
			return ts.interp.fin.maybe(w.seq)
		}
		return state
	}
	settleQueue(ts)
	if pending() == dropNone {
		return
	}
	need := func(o *Object) bool { return writerUnder(o) == w || files.heldBy(o) }
	if !collectDropped(ts, collectLookup, need, pending) {
		w.lookAgain(&ts.interp.fin)
	}
}

// settleHolders finalizes what the program dropped and that still has to
// write to self, a buffered file whose position, content or size the caller
// uses: a GzipFile or a ZipFile over it.
func settleHolders(ts *ThreadState, self *buffered) {
	if !self.holders.idle(&ts.interp.fin) {
		self.holders.settle(ts, &self.Object)
	}
}

// settleBytesIO is settleHolders for a BytesIO.
func settleBytesIO(ts *ThreadState, self *bytesio) {
	if !self.holders.idle(&ts.interp.fin) {
		self.holders.settle(ts, &self.Object)
	}
}
