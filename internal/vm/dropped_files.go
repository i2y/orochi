//go:build darwin || linux

// The files of dropped.go: the file objects that are open for writing, and
// the calls that look first whether the program dropped one. A call that finds
// no file descriptor left closes the dropped files and tries again
// (collectDescriptors).

package vm

import (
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
	w := &fileWriter{set: set, key: key, seq: fs.nextSeq, raw: weak.Make(&self.Object)}
	// The object that opens the file for itself is a little older.
	w.holderSeq = max(w.seq, 64) - 64
	set.list = append(set.list, w)
	self.writer = w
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
	if !PyObject_TypeCheck(b, &PyBufferedWriter_Type) && !PyObject_TypeCheck(b, &PyBufferedRandom_Type) {
		return
	}
	if w := writerOf(buffered_CAST(b).raw); w != nil {
		w.text, w.hasText = weak.Make(&self.Object), true
	}
}

// dropped reports whether w may be a file object that the program dropped
// before what it was given reached the file, or one that a dropped object
// still has to write to.
func (w *fileWriter) dropped(ts *ThreadState) bool {
	raw := w.raw.Value()
	if raw == nil {
		return true
	}
	var buf, text *Object
	dirty := false
	if w.hasBuf {
		if buf = w.buf.Value(); buf == nil {
			return true
		}
		b := cast[buffered](buf)
		dirty = b.ok != 0 && b.writeEnd != -1 && b.writePos < b.writeEnd
	}
	if w.hasText {
		if text = w.text.Value(); text == nil {
			return true
		}
		if t := cast[textio](text); t.detached == 0 {
			if t.pending_bytes_count > 0 {
				dirty = true
			}
			return dirty && !framesHold(ts, text)
		}
	}
	top := raw
	if buf != nil {
		top = buf
	}
	if fs := &ts.interp.fin; fs.lastHolder > w.holderSeq {
		found, dropped := holderOf(ts, raw, buf, w.holderSeq, 1024)
		if found {
			return dropped
		}
		w.holderSeq = fs.lastHolder
	}
	return dirty && !framesHold(ts, top)
}

// lookAgain clears what a collection has shown: the pointers to objects that
// were finalized without closing the file, as a TextIOWrapper that is
// detached.
func (w *fileWriter) lookAgain(fs *finalizerState) {
	if w.raw.Value() == nil {
		w.remove(fs)
		return
	}
	w.survived = true
	if w.hasBuf && w.buf.Value() == nil {
		w.hasBuf = false
	}
	if w.hasText && w.text.Value() == nil {
		w.hasText = false
	}
}

// settleFile finalizes the file objects that write the file that st describes
// and that the program dropped, so that the file has what they held. self, if
// it is not nil, is the FileIO that asks. It reports whether a finalizer ran,
// after which st may be out of date.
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
	return set.settle(ts, self)
}

// settle is settleFile for the writers of set.
func (set *fileWriters) settle(ts *ThreadState, self *fileio) bool {
	fs := &ts.interp.fin
	ran := false
	if fs.finalizerQueueLen() > 0 {
		errno := ts.errno
		ran = runPendingFinalizers(ts) > 0
		ts.errno = errno
	}
	pending := func() bool {
		for _, w := range set.list {
			if (self == nil || w != self.writer) && w.dropped(ts) {
				return true
			}
		}
		return false
	}
	if !pending() {
		return ran
	}
	n := len(set.list)
	if collectDropped(ts, func() bool { return !pending() }) {
		return true
	}
	ran = ran || len(set.list) != n
	if fs.finalizerQueueLen() == 0 {
		for _, w := range append([]*fileWriter(nil), set.list...) {
			w.lookAgain(fs)
		}
	}
	return ran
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
			if w.dropped(ts) || w.key == pipeKey {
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
	return collectDropped(ts, func() bool {
		// Two are free, which is what a caller needs at most.
		var fds [2]int
		if unix.Pipe(fds[:]) != nil {
			return false
		}
		unix.Close(fds[0])
		unix.Close(fds[1])
		return true
	})
}

// flockDropped takes the flock lock code for fd when that needs no waiting,
// and reports whether it did. A file object that the program dropped may have
// the lock: a function that locks a file and returns without closing it would
// otherwise wait for itself the next time.
func flockDropped(ts *ThreadState, fd, code int) bool {
	if code&(LOCK_SH|LOCK_EX) == 0 {
		return false
	}
	try := func() bool { return flock(ts, fd, code|LOCK_NB) == 0 }
	if try() {
		return true
	}
	return ts.errno == int(unix.EWOULDBLOCK) && collectDropped(ts, try)
}

// settleSharedFd is settleFd before a call that moves the position of fd or
// that writes to it, which matters to a file object with closefd=False only:
// any other one closes its descriptor.
func settleSharedFd(ts *ThreadState, fd int) {
	if ts.interp.fin.sharedFds {
		settleFd(ts, fd)
	}
}

// settleRead is settleFile before a read of self.
func settleRead(ts *ThreadState, self *fileio) {
	fs := &ts.interp.fin
	if len(fs.writers) == 0 {
		return
	}
	if self.regular() {
		settleFile(ts, self.statAtopen, self)
	} else {
		settlePipe(ts, self.fd)
	}
}

// settleWrite is settleFile before a write of self: another file object of
// the same file may have been dropped first.
func settleWrite(ts *ThreadState, self *fileio) {
	if w := self.writer; w != nil && len(w.set.list) > 1 && w.key != pipeKey {
		w.set.settle(ts, self)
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
	if n, err := unix.Poll(fds, 0); err != nil || n > 0 {
		return
	}
	set.settle(ts, nil)
	for _, w := range set.list {
		if raw := w.raw.Value(); raw != nil && !w.survived && !w.held(ts) {
			collectDropped(ts, func() bool {
				n, err := unix.Poll(fds, 0)
				return err != nil || n > 0
			})
			for _, w := range append([]*fileWriter(nil), set.list...) {
				w.lookAgain(fs)
			}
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
		set.settle(ts, nil)
	}
}

// settleBeforeClose finalizes what the program dropped and that still has to
// write to self, a buffered file that is about to be closed: a GzipFile or a
// TextIOWrapper over it.
func settleBeforeClose(ts *ThreadState, self *buffered) {
	w := writerOf(self.raw)
	if w == nil || !w.hasText && ts.interp.fin.lastHolder <= w.seq {
		return
	}
	pending := func() bool {
		if _, dropped := holderOf(ts, &self.Object, nil, w.seq, 1024); dropped {
			return true
		}
		if !w.hasText {
			return false
		}
		text := w.text.Value()
		if text == nil {
			return true
		}
		t := cast[textio](text)
		return t.detached == 0 && t.pending_bytes_count > 0 && !framesHold(ts, text)
	}
	if ts.interp.fin.finalizerQueueLen() > 0 {
		runPendingFinalizers(ts)
	}
	if pending() && !collectDropped(ts, func() bool { return !pending() }) {
		w.lookAgain(&ts.interp.fin)
	}
}

// settleBytesIO finalizes what the program dropped and that still has to
// write to self, which the caller reads: a GzipFile or a ZipFile over it.
func settleBytesIO(ts *ThreadState, self *bytesio) {
	fs := &ts.interp.fin
	if fs.lastHolder <= self.holderSeq {
		return
	}
	settleBytesIOSlow(ts, self)
}

func settleBytesIOSlow(ts *ThreadState, self *bytesio) {
	fs := &ts.interp.fin
	if fs.finalizerQueueLen() > 0 {
		runPendingFinalizers(ts)
	}
	pending := func() bool {
		found, dropped := holderOf(ts, &self.Object, nil, self.holderSeq, 64)
		if !found {
			// None of those that exist now refers to self.
			self.holderSeq = fs.lastHolder
		}
		return dropped
	}
	if pending() {
		collectDropped(ts, func() bool { return !pending() })
	}
}
