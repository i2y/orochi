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
// module that they were called from (framesHold). A collection stops the
// program for as long as Go needs to trace the heap, so budgets bound the time
// that they take (collectBudget), and what a file object of C holds is written
// without one when a collection is dear (fileWriter.flush).
//
// The finalizers that such a call runs are those that run no Python code, which are
// quick, and those of the objects that it needs, or that refer to one. The others
// wait for the next safe point: a __del__ may sleep, and the call has nothing to do
// with it. A finalizer that the call needs and that another thread runs is waited
// for. A call that needs a lock or a descriptor, which any object may have, runs all.
//
// Such a finalizer may be Python code. That code must not run while the thread
// has the lock of a buffered file, which another thread may wait for that has
// what the finalizer waits for, nor in another finalizer, whose depth has no
// bound, nor before the handler of a signal that has arrived, which it would
// run and whose exception it would swallow. There only the finalizers of
// sockets and of file objects of C run (nativeFinalizer), and the others at
// the next safe point.

package vm

import (
	"cmp"
	"slices"
	"sort"
	"sync/atomic"
	"time"
	"unsafe"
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
	// holders is what holder remembers, and rawHolders is for the calls of a FileIO
	// without a buffer. inVariable is set until holder has looked at all objects while
	// no function that runs had the file object in a variable: whoever opened the file
	// may give it to an object only later.
	holders, rawHolders holderMark
	inVariable          bool
	// raw is the FileIO, buf the BufferedWriter or BufferedRandom over it and
	// text the TextIOWrapper over that. Go clears a weak pointer when it
	// queues the finalizer of the object.
	raw, buf, text weak.Pointer[Object]
	// hasBuf and hasText say that buf and text are set.
	hasBuf, hasText bool
	// survived is set when a collection found the file object alive.
	survived bool
	// ending is set while the file object is finalized or flush writes for it.
	ending bool
}

// fileWriters are the writers of one file.
type fileWriters struct{ list []*fileWriter }

// holderEntry is an object of a Python class with a finalizer, with its number in the
// registry.
type holderEntry struct {
	obj weak.Pointer[Object]
	seq uint64
}

// droppedState is the part of finalizerState that this file uses. The GIL
// guards it.
type droppedState struct {
	// writers are the files that file objects have open for writing.
	writers map[fileKey]*fileWriters
	// holders are the objects of the Python classes with a finalizer, which may hold
	// data for a file, in the order of their numbers, and lastHolder is the number of
	// the newest that there was. The dead ones go with those of the registry.
	holders    []holderEntry
	lastHolder uint64
	// noted is how many there have ever been, and looked is how many entries of holders
	// the looks at more than a few of them have gone through (lookFrom). lookedAgain is
	// looked for the entries that a look goes through again (again).
	noted, looked, lookedAgain int
	// unqueuedHolder is unqueued for the objects of holders.
	unqueuedHolder bool
	// databases are the shelves and the databases of dbm.dumb, which write
	// their changes in their finalizer.
	databases []holderEntry
	// sharedFds is set when a file object was opened for writing with
	// closefd=False: the program goes on with the descriptor.
	sharedFds bool

	// settleLocks releases the locks that dropped cursors of sqlite3 have, if
	// there was a cursor (sqlite3dropped.go).
	settleLocks func(ts *ThreadState)
	// idleWake is set when the idle run wakes the main thread (idlegc.go).
	idleWake atomic.Bool
	// locksHeld reports whether a cursor or a Blob of sqlite3 has a lock.
	locksHeld func() bool
	// releaseLater releases what the finalizers have left to the connections of
	// sqlite3 that were in use, if there was something (sqlite3later.go).
	releaseLater func(ts *ThreadState)
	// sockets are the sockets, some of them closed.
	sockets []weak.Pointer[Object]

	// written counts the file objects that wrote what they held as they were
	// closed, or that fileWriter.flush wrote. Another thread may do that
	// while a call asks the system for the size of the file.
	written uint64
	// finalizersSlow says which of Go's cleanups and finalizers did not all run
	// in time, and finalizersRan how many had run then.
	finalizersSlow [2]bool
	finalizersRan  [2]uint64
	// unqueued is set when Go has found an object of the registry dead whose
	// finalizer may not be in the queue yet.
	unqueued bool
	// looking is set while collectDropped looks, and fresh are the numbers of
	// the objects that this look has found, that the program may have dropped,
	// and that are not in kept: those for which a collection has run, and which
	// it has not freed if they are still there. kept is searched for the dead
	// when it has keptMax.
	looking bool
	fresh   []uint64
	kept    map[uint64]struct{}
	keptMax int

	// collections counts the collections of collectDropped.
	collections uint64
	// othersMax is waitForOthersMax in tests, and goMax waitForGoMax, unless it
	// is 0.
	othersMax, goMax time.Duration

	// lookups bounds the collections of the calls that go on without what
	// they look for, flushes those of the calls for which fileWriter.flush can
	// do the same, and failures those of the calls that would fail or wait, for
	// a lock or for lack of descriptors.
	lookups, flushes, failures collectBudget
}

// collectBudget bounds the time that collections take: a burst, then a share
// of the time that passes. A collection may go over it, and the next one then
// waits until the time has made up for it.
type collectBudget struct {
	left time.Duration
	at   time.Time
}

const (
	lookupsBurst  = 20 * time.Millisecond
	lookupsShare  = 50 // a fiftieth
	flushesBurst  = 20 * time.Millisecond
	flushesShare  = 100
	failuresBurst = 200 * time.Millisecond
	failuresShare = 5
)

// allows reports whether a collection may start now.
func (b *collectBudget) allows(now time.Time, burst, share time.Duration) bool {
	if b.at.IsZero() {
		b.left = burst
	} else {
		b.left = min(burst, b.left+now.Sub(b.at)/share)
	}
	b.at = now
	return b.left > 0
}

// dropState says what is known of an object that holds what a call looks for.
type dropState uint8

const (
	// dropNone: there is none, or it holds nothing.
	dropNone dropState = iota
	// dropMaybe: it is alive, and the program may have dropped it.
	dropMaybe
	// dropGone: Go has found it dead. Its finalizer waits for its turn, or a
	// thread runs it.
	dropGone
)

// maybe is dropMaybe, for the object with the number seq.
func (d *droppedState) maybe(seq uint64) dropState {
	if d.looking {
		if _, ok := d.kept[seq]; !ok {
			d.fresh = append(d.fresh, seq)
		}
	}
	return dropMaybe
}

// enough reports whether a look can end with the object for which maybe was
// called. Behind one that the program keeps there may be one that it dropped.
func (d *droppedState) enough() bool { return !d.looking || len(d.fresh) > 0 }

// keepFresh moves the numbers in fresh to kept, before a collection.
func (fs *finalizerState) keepFresh() {
	if fs.kept == nil {
		fs.kept = map[uint64]struct{}{}
	}
	for _, seq := range fs.fresh {
		fs.kept[seq] = struct{}{}
	}
	if len(fs.kept) <= max(fs.keptMax, 64) {
		return
	}
	alive := make(map[uint64]struct{}, len(fs.kept))
	for i := range fs.registry {
		e := &fs.registry[i]
		if _, ok := fs.kept[e.seq]; ok && e.wp.Value() != nil {
			alive[e.seq] = struct{}{}
		}
	}
	fs.kept, fs.keptMax = alive, 2*len(alive)
}

// noteHolder records that obj, just registered as e, may hold data for a file or for
// a database.
func (d *droppedState) noteHolder(obj Value, e *finEntry) {
	t := obj.O.ObType
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 || e.kind != finDel && e.kind != finIO {
		return
	}
	if t.TpName == "_TemporaryFileCloser" {
		// The closer of a NamedTemporaryFile holds no data.
		return
	}
	d.lastHolder = e.seq
	d.noted++
	d.holders = append(d.holders, holderEntry{e.wp, e.seq})
	if isDatabase(t) {
		d.databases = append(d.databases, holderEntry{e.wp, e.seq})
	}
}

// nearHolders returns the number after which the n newest of holders begin.
func (d *droppedState) nearHolders(n int) uint64 {
	if i := len(d.holders) - n; i > 0 {
		return d.holders[i-1].seq
	}
	return 0
}

// A look at the objects of holders goes through all that may have got the file since the
// last one, which are all of them at first. With many objects that would cost more than
// the file itself. So the looks at more than nearOld + nearNew objects have an allowance
// for the life of the interpreter: lookAll entries of holders, and lookEach for each
// object that was ever in it. It counts objects and not time, so a program gets the same
// answer in every run. After that a look goes through those that were registered shortly
// before the file (nearOld counts all objects with a finalizer there) and, of those after
// it, the nearNew newest.
const (
	nearOld, nearNew  = 64, 1024
	lookAll, lookEach = 1_000_000, 16
)

// lookFrom returns the number after which a look begins that would begin after the number
// after. The objects that are a little older than the file begin after near.
func (d *droppedState) lookFrom(after, near uint64) uint64 {
	n := len(d.holders)
	if n <= nearOld+nearNew {
		return after
	}
	n -= sort.Search(n, func(i int) bool { return d.holders[i].seq > after })
	if n <= nearOld+nearNew || d.looked+n <= lookAll+lookEach*d.noted {
		return after
	}
	return max(near, d.nearHolders(nearNew))
}

// again returns how many of the newest objects a look goes through although an earlier one
// has seen them, while the file has an owner: one of them can have got the file from an
// owner that keeps it. They have an allowance of their own.
func (d *droppedState) again() int {
	n := min(len(d.holders), nearNew)
	if n <= nearOld || d.lookedAgain+n > lookAll+lookEach*d.noted {
		return nearOld
	}
	d.lookedAgain += n
	return nearNew
}

// compactHolders drops the entries of the dead ones of holders.
func (d *droppedState) compactHolders() {
	n := len(d.holders)
	d.holders = slices.DeleteFunc(d.holders, func(e holderEntry) bool { return e.obj.Value() == nil })
	d.unqueuedHolder = d.unqueuedHolder || len(d.holders) != n
}

// isDatabase reports whether t is a class of the shelves or of the databases
// of dbm.dumb.
func isDatabase(t *TypeObject) bool {
	for b := t; b != nil && b.TpFlags&Py_TPFLAGS_HEAPTYPE != 0; b = b.TpBase {
		if b.TpName == "Shelf" || b.TpName == "_Database" {
			return true
		}
	}
	return false
}

// collectHow says what a call of collectDropped is for.
type collectHow uint8

const (
	// collectLookup: the call goes on without what it looks for. The
	// collections that do not help count.
	collectLookup collectHow = iota
	// collectFlushable is collectLookup where fileWriter.flush can do the
	// same: every collection counts.
	collectFlushable
	// collectFailure: the call would fail or wait. The collections that do
	// not help count.
	collectFailure
)

// collectDropped finalizes what the program dropped, until state, which looks
// at the objects that the caller asks for, returns dropNone, and reports
// whether it did. need reports whether the look waits for the finalizer of o. It is
// nil when that can be any. collectDropped runs the finalizers in the queue that
// the look needs (runNeeded), waits for one that another thread runs, and then
// collects garbage, as gc.collect() does but without its callbacks and without its
// generations.
//
// It does nothing at the end of the interpreter, which finalizes every object,
// and it does not collect when the budget of how is used up. Only for an object
// for which no collection has run yet collectLookup always does: a program that
// writes a file, drops it and reads it sees what it has written.
func collectDropped(ts *ThreadState, how collectHow, need func(o *Object) bool, state func() dropState) bool {
	fs := &ts.interp.fin
	if _PyInterpreterState_GetFinalizing(ts.interp) != nil {
		return false
	}
	errno := ts.errno
	exc := PyErr_GetRaisedException(ts)
	defer func() {
		PyErr_SetRaisedException(ts, exc)
		ts.errno = errno
	}()

	ran := 0
	look := func() dropState {
		fs.looking, fs.fresh = true, fs.fresh[:0]
		defer func() { fs.looking = false }()
		return state()
	}
	// last is set when what is left can only be found by running everything.
	last := false
	settled := func() bool {
		ran = 0
		for {
			n, now := fs.runNeeded(ts, need, last, look)
			ran += n
			if now != dropGone {
				return now == dropNone
			}
			if !fs.waitNeeded(ts, need, look) {
				return false
			}
		}
	}
	if settled() {
		return true
	}
	if look() == dropGone {
		// Go is about to queue it.
		fs.finalizersWait()
		if settled() {
			return true
		}
		if look() == dropGone {
			// A collection does not help: its finalizer may not run here, or
			// takes too long.
			return false
		}
	}

	budget, burst, share := &fs.lookups, lookupsBurst, time.Duration(lookupsShare)
	switch how {
	case collectFlushable:
		budget, burst, share = &fs.flushes, flushesBurst, flushesShare
	case collectFailure:
		budget, burst, share = &fs.failures, failuresBurst, failuresShare
	}
	if !budget.allows(time.Now(), burst, share) && (how != collectLookup || len(fs.fresh) == 0) {
		last = true
		return need == nil && fs.finalizerQueueLen() != 0 && settled()
	}
	var spent time.Duration
	last = true
	for range 10 {
		fs.demote(ts) // before, the new generators are never found
		python_sweep_all_frames(ts)
		fs.keepFresh()
		start := startCollection()
		collectGoGarbage()
		fs.collections++
		took, cpu := start.took()
		if how == collectFlushable {
			// Such a call loses nothing without a collection.
			took = cpu
		}
		spent += took
		if settled() {
			if how == collectFlushable {
				budget.left -= spent
			}
			return true
		}
		if ran == 0 {
			break
		}
	}
	budget.left -= spent
	return false
}

// bigGoHeap is the size of the live heap from which a collection takes too
// long to look for a file object that fileWriter.flush can do without.
const bigGoHeap = 64 << 20

// goHeapIsBig reports whether the heap of the process, which the interpreters
// and the host share, has bigGoHeap bytes alive.
func goHeapIsBig() bool { return liveHeap() > bigGoHeap }

// slowFinalizer is how long a finalizer takes that a call should not run without
// need, nor a thread for another one again and again (handOver).
const slowFinalizer = 20 * time.Millisecond

// runNeeded runs the finalizers in the queue that run no Python code, and of the
// others those that may run where ts is (see the top of the file) and that need
// accepts. If the object that look finds is alive then, one of those that are left may
// keep it so, and those that refer to one that need accepts run too. Without need it
// runs all, as the program may have dropped them before the call, but it stops after a
// slow one, with last only when look finds nothing more. It returns the number of
// those after which another collection can find more, and what look returned last.
func (fs *finalizerState) runNeeded(ts *ThreadState, need func(o *Object) bool, last bool, look func() dropState) (ran int, state dropState) {
	if fs.finalizerQueueLen() == 0 {
		return 0, look()
	}
	if ts.finalizers > 0 || ts.rawFile > 0 || ts.unwinds || signalHandlersPending(ts) {
		ran = fs.runQueueNative(ts)
		if state = look(); state != dropGone || need == nil || ts.noNative == fs.added.Load() {
			// The last walk found nothing that may run here. Each of many finalizers
			// that write to a file comes here, and the queue holds the others.
			return ran, state
		}
		if fs.runQueueWhere(ts, func(q *finQueued) bool {
			return q.native() && q.o != nil && need(q.o)
		}, nil) != 0 {
			state = look()
		}
		return ran, state
	}
	if need == nil {
		ran = fs.runQueueWhere(ts, (*finQueued).native, nil)
		ran += fs.runQueueWhere(ts, func(*finQueued) bool { return true }, func(took time.Duration, _ bool) bool {
			return took >= slowFinalizer && (!last || look() == dropNone)
		})
		return ran, look()
	}
	after := func(took time.Duration, python bool) bool {
		if python {
			ran++
		}
		return took >= time.Millisecond && look() == dropNone
	}
	fs.runQueueWhere(ts, func(q *finQueued) bool { return q.native() || q.o != nil && need(q.o) }, after)
	if state = look(); state != dropMaybe || fs.finalizerQueueLen() == 0 {
		return ran, state
	}
	reach := needReach{ts: ts, need: need}
	if fs.runQueueWhere(ts, func(q *finQueued) bool {
		return q.native() || q.action != nil || q.o != nil && reach.refers(q.o)
	}, after) != 0 {
		state = look()
	}
	return ran, state
}

// neededElsewhere returns the newest finalizer that another thread runs and that
// need accepts, and that thread. It is that of an object that need accepts, or it has
// such an object in a variable: GzipFile.close() takes its file out of the attribute
// before it closes the file. Without need, what is gone is a handle of sqlite3, and the
// finalizer is a release.
func neededElsewhere(ts *ThreadState, need func(o *Object) bool) (call *finalizerCall, in *ThreadState) {
	interp := ts.interp
	if interp.fin.active <= ts.finalizers {
		return nil, nil
	}
	type running struct {
		call *finalizerCall
		in   *ThreadState
	}
	var all []running
	with_head_lock(interp, func() {
		for t := interp.threads.head; t != nil; t = t.next {
			for c := t.finalizing; c != nil && t != ts; c = c.outer {
				all = append(all, running{c, t})
			}
		}
	})
	for _, r := range all {
		if call != nil && r.call.n < call.n {
			continue
		}
		if need == nil && r.call.o == nil || need != nil && (r.call.o != nil && need(r.call.o) || r.call.has(r.in, need)) {
			call, in = r.call, r.in
		}
	}
	return call, in
}

// has reports whether need accepts the value of a variable of one of the functions
// that run in c, a finalizer that ts runs. It looks at the hundred innermost.
func (c *finalizerCall) has(ts *ThreadState, need func(o *Object) bool) bool {
	frame := ts.currentFrame
	for n := 0; frame != nil && frame != c.frame && n < 100; n, frame = n+1, frame.previous {
		if !PyCode_Check(objectValue(frame.fExecutable)) {
			continue
		}
		vars := frame.localsplus
		for _, v := range vars[:min(len(vars), _PyFrame_GetCode(frame).coNlocalsplus)] {
			o := v.O
			if o != nil && o.ObType == &PyCell_Type {
				o = cast[PyCellObject](o).obRef.O
			}
			if o != nil && need(o) {
				return true
			}
		}
	}
	return false
}

// waitNeeded waits for a finalizer that another thread runs and that need accepts.
// It returns false when there is none, when that thread waits for a finalizer that ts
// runs, or when the wait takes too long (waitForOthers), and true when the caller
// should look for what is left.
func (fs *finalizerState) waitNeeded(ts *ThreadState, need func(o *Object) bool, look func() dropState) bool {
	call, in := neededElsewhere(ts, need)
	if call == nil {
		return false
	}
	n := call.n
	atMost := fs.waitForOthers(ts, n)
	for wait := 20 * time.Microsecond; ; wait = min(2*wait, 2*time.Millisecond) {
		if waitsForEachOther(ts, in) {
			return false
		}
		if atMost.over() {
			ts.waitsInVain = min(ts.waitsInVain+1, 4)
			return false
		}
		ts.waitsFor = in
		save := PyEval_SaveThread(ts)
		time.Sleep(wait)
		PyEval_RestoreThread(save)
		ts.waitsFor = nil
		if call, in = neededElsewhere(ts, need); call == nil || call.n != n || look() != dropGone {
			return true
		}
	}
}

// waitsForEachOther reports whether in, which runs a finalizer that ts needs, waits
// for one that ts runs, or for a thread that does. None of them would go on. The
// first that sees it does.
func waitsForEachOther(ts, in *ThreadState) bool {
	if ts.finalizing == nil {
		return false
	}
	for range 1000 {
		if in == nil || in == ts {
			return in == ts
		}
		in = in.waitsFor
	}
	return true
}

// runInFileCall runs what is queued while ts has the lock of a buffered file
// and calls its FileIO, which may wait for the other end of a pipe: the
// finalizers that run no Python code, and when the whole run waits
// (idlegc.go), what the call may wait for, also those that do and the
// callbacks of the weak references. Those that would ask for the lock of a
// buffered file that a thread has stay queued: it would refuse them. An action in
// Python code may write to sys.stderr, as the reports about tasks do.
func (fs *finalizerState) runInFileCall(ts *ThreadState) {
	if !fs.idleWake.Swap(false) {
		fs.runQueueNative(ts)
		return
	}
	stderrBusy := usesBusyFile(PySys_GetObject(ts, "stderr").O)
	fs.runQueueWhere(ts, func(q *finQueued) bool {
		if q.action != nil {
			return q.runs == actionNative || !stderrBusy
		}
		return q.o == nil || !usesBusyFile(q.o)
	}, nil)
	runWeakrefQueue(ts, true, true)
}

// settleQueue runs the finalizers in the queue that run no Python code, before a call
// that looks for a dropped object, and keeps errno and the exception.
func settleQueue(ts *ThreadState) int {
	fs := &ts.interp.fin
	if fs.finalizerQueueLen() == 0 || _PyInterpreterState_GetFinalizing(ts.interp) != nil {
		return 0
	}
	errno := ts.errno
	exc := PyErr_GetRaisedException(ts)
	n := fs.runQueueNative(ts)
	PyErr_SetRaisedException(ts, exc)
	ts.errno = errno
	return n
}

const waitForOthersMax = 500 * time.Millisecond

// waitForOthers returns how long ts waits for the finalizer with the number n, which
// another thread runs: half a second, and half as long each time that it has waited
// for the same one in vain, 31 ms at least. That one may wait for a lock that ts has,
// and a program that opens and reads a file looks twenty times.
func (fs *finalizerState) waitForOthers(ts *ThreadState, n uint64) patience {
	if n != ts.waitedFor {
		ts.waitedFor, ts.waitsInVain = n, 0
	}
	p := waitAtMost(cmp.Or(fs.othersMax, waitForOthersMax) >> ts.waitsInVain)
	p.turns = patienceTurns - patienceTurns>>ts.waitsInVain
	return p
}

// finalizingElsewhere reports whether another thread runs the finalizer of an
// object that is accepts.
func finalizingElsewhere(ts *ThreadState, is func(o *Object) bool) bool {
	return ts.interp.fin.active > ts.finalizers && finalizingIn(ts, ts, is)
}

// finalizing reports whether a thread, ts included, runs such a finalizer.
func finalizing(ts *ThreadState, is func(o *Object) bool) bool { return finalizingIn(ts, nil, is) }

// finalizingIn is finalizing for all threads but except.
func finalizingIn(ts, except *ThreadState, is func(o *Object) bool) bool {
	return slices.ContainsFunc(finalizedNow(ts.interp, except), is)
}

// framesHold reports whether o is the value of a variable of a function that
// runs in ts, or of the module whose code called it. It looks at the hundred
// innermost frames.
func framesHold(ts *ThreadState, o *Object) bool {
	return framesFind(ts, uintptr(unsafe.Pointer(o))) != nil
}

// framesFind is framesHold for the address of an object that may be dead, in
// place of a weak pointer to it: it returns the object with this address,
// which can be another one then, or nil.
func framesFind(ts *ThreadState, addr uintptr) *Object {
	frame := ts.currentFrame
	for n := 0; frame != nil && n < 100; n, frame = n+1, frame.previous {
		if o := frameFind(frame, addr); o != nil {
			return o
		}
	}
	return nil
}

// frameFind looks among the variables of frame and of the module whose code it
// runs.
func frameFind(frame *_PyInterpreterFrame, addr uintptr) *Object {
	if !PyCode_Check(objectValue(frame.fExecutable)) {
		return nil
	}
	// The registers after the variables may still hold what an expression has
	// used and dropped.
	vars := frame.localsplus
	vars = vars[:min(len(vars), _PyFrame_GetCode(frame).coNlocalsplus)]
	for _, v := range vars {
		o := v.O
		if o != nil && o.ObType == &PyCell_Type && uintptr(unsafe.Pointer(o)) != addr {
			o = cast[PyCellObject](o).obRef.O
		}
		if uintptr(unsafe.Pointer(o)) == addr {
			return o
		}
	}
	if frame.fLocals == nil || !PyDict_Check(objectValue(frame.fLocals)) {
		return nil
	}
	pos := 0
	var key, value Value
	for n := 0; n < 4096 && PyDict_Next(objectValue(frame.fLocals), &pos, &key, &value); n++ {
		if uintptr(unsafe.Pointer(value.O)) == addr {
			return value.O
		}
	}
	return nil
}

// generatorHas reports whether o is a suspended generator that has the object with
// the address addr as a variable.
func generatorHas(o *Object, addr uintptr) bool {
	switch o.ObType {
	case &PyGen_Type, &PyCoro_Type, &PyAsyncGen_Type:
		gen := cast[PyGenObject](o)
		return FRAME_STATE_SUSPENDED(gen.giFrameState) && frameFind(gen.iframe(), addr) != nil
	}
	return false
}

// generatorHolds looks for a generator that has the object with the address
// addr as a variable, waits in a `with` or a `try`, and may be dropped, among
// the 1024 newest objects with a finalizer: dropMaybe when there is one, and
// dropGone when Go has found one dead that may be it.
func generatorHolds(ts *ThreadState, addr uintptr) dropState {
	fs := &ts.interp.fin
	found := dropNone
	look := func(g *Object, seq uint64) dropState {
		if generatorHas(g, addr) && !framesHold(ts, g) {
			return fs.maybe(seq)
		}
		return dropNone
	}
	for i := len(fs.young) - 1; i >= 0; i-- {
		if state := look(valueOf(fs.young[i].gen).O, fs.young[i].seq); state != dropNone {
			if found = state; fs.enough() {
				return found
			}
		}
	}
	for i := len(fs.registry) - 1; i >= max(0, len(fs.registry)-1024); i-- {
		e := &fs.registry[i]
		if e.kind != finOther {
			continue
		}
		if g := e.wp.Value(); g == nil {
			fs.unqueued = true
		} else if state := look(g, e.seq); state != dropNone {
			if found = state; fs.enough() {
				return found
			}
		}
	}
	if fs.waits(ts, func(o *Object) bool { return generatorHas(o, addr) }) {
		return dropGone
	}
	return found
}

// dictHasValue reports whether one of files is one of the first 4096 values of
// dict.
func dictHasValue(dict Value, files *fileObjects) bool {
	pos := 0
	var key, value Value
	for n := 0; n < 4096 && PyDict_Next(dict, &pos, &key, &value); n++ {
		if value.O != nil && files.has(value.O) {
			return true
		}
	}
	return false
}

// instanceHas reports whether one of files is the value of an attribute in the
// __dict__ of v.
func instanceHas(v Value, files *fileObjects) bool {
	if dictptr := _PyObject_ComputedDictPointer(v); dictptr != nil && *dictptr != nil {
		return dictHasValue((*dictptr).value(), files)
	}
	if ext, ok := instanceShapeStorage(v); ok {
		for _, x := range ext.shapeValues {
			if x.O != nil && files.has(x.O) {
				return true
			}
		}
	}
	return false
}

// fileObjects are the file objects that lie one over the other, some of them
// nil.
type fileObjects [3]*Object

// has reports whether o, which is not nil, is one of them.
func (f *fileObjects) has(o *Object) bool { return o == f[0] || o == f[1] || o == f[2] }

// heldBy reports whether o is another object that has one of them as an attribute.
func (f *fileObjects) heldBy(o *Object) bool { return !f.has(o) && instanceHas(Value{O: o}, f) }

// hasOrHeldBy reports whether o is one of them or has one as an attribute.
func (f *fileObjects) hasOrHeldBy(o *Object) bool { return f.has(o) || instanceHas(Value{O: o}, f) }

const waitForGoMax = 100 * time.Millisecond

// waits reports whether need accepts an object that waits for its finalizer. The
// registry need not have it: it drops the entries of dead objects (compactRegistry).
func (fs *finalizerState) waits(ts *ThreadState, need func(o *Object) bool) bool {
	if fs.unqueued {
		fs.finalizersWait()
	}
	return fs.finalizerQueueLen() > 0 && fs.queuedNeeds(ts, need)
}

// queuedNeeds reports whether need accepts an object of the queue, or whether that
// may be so: in a finalizer, which can run no Python code of the queue, it looks at
// 256 entries only, as each of many finalizers may ask.
func (fs *finalizerState) queuedNeeds(ts *ThreadState, need func(o *Object) bool) bool {
	fs.mu.Lock()
	batch, queue := fs.batch, fs.queue
	fs.mu.Unlock()
	if ts.finalizers > 0 && len(batch)+len(queue) > 256 {
		return true
	}
	needed := func(q finQueued) bool { return q.o != nil && need(q.o) }
	return slices.ContainsFunc(batch, needed) || slices.ContainsFunc(queue, needed)
}

// finalizersWait reports whether finalizers of objects that Go has found dead
// wait for their turn. An object whose weak pointer is nil may be one of them.
// Go queues them a moment after it has cleared the pointers. When a finalizer
// of the host keeps Go's goroutine busy, only the first call waits for it.
func (fs *finalizerState) finalizersWait() bool {
	limit := cmp.Or(fs.goMax, waitForGoMax)
	if fs.finalizersSlow != [2]bool{} {
		_, ran := goFinalizers()
		for i, slow := range fs.finalizersSlow {
			if slow && ran[i] == fs.finalizersRan[i] {
				limit = 0
			}
		}
	}
	fs.finalizersSlow = [2]bool{}
	if waitGoFinalizers(limit) {
		fs.unqueued, fs.unqueuedHolder = false, false
	} else {
		queued, ran := goFinalizers()
		for i := range ran {
			fs.finalizersSlow[i] = ran[i] < queued[i]
		}
		fs.finalizersRan = ran
	}
	return fs.finalizerQueueLen() > 0
}

// holderMark is what a file object remembers of the looks for the objects that may still
// have to write to it: those of a Python class with a finalizer that have it, or one of
// the file objects over or under it, as an attribute. A GzipFile, a ZipFile or a
// Wave_write writes what it still holds when it is finalized. A closed one no longer
// refers to its file.
type holderMark struct {
	// seq is the number up to which the objects have been looked at, and owners are
	// those that had it then, the newest first. It is not nil either when the last look
	// has found one whose finalizer runs or waits.
	seq    uint64
	owners *[]holderEntry
	// near is the number after which the objects begin that are a little older than the
	// file object.
	near uint64
}

// idle reports whether a look would find what the last one found: nothing.
func (m *holderMark) idle(fs *finalizerState) bool { return m.owners == nil && fs.lastHolder <= m.seq }

// scan adds the objects with the numbers after to last that have one of files to the
// owners.
func (m *holderMark) scan(fs *finalizerState, files *fileObjects, after, last uint64) {
	var owners []holderEntry
	n := 0
	for i := len(fs.holders) - 1; i >= 0 && fs.holders[i].seq > after; i-- {
		e := fs.holders[i]
		if e.seq > last {
			i = sort.Search(i, func(i int) bool { return fs.holders[i].seq > last })
			continue
		}
		n++
		if o := e.obj.Value(); o == nil {
			fs.unqueuedHolder = true
		} else if files.heldBy(o) && (m.owners == nil || !slices.Contains(*m.owners, e)) {
			owners = append(owners, e)
		}
	}
	if n > nearOld+nearNew {
		fs.looked += n
	}
	if owners == nil {
		return
	}
	if m.owners != nil {
		owners = append(owners, *m.owners...)
		slices.SortFunc(owners, func(a, b holderEntry) int { return cmp.Compare(b.seq, a.seq) })
	}
	m.owners = &owners
}

// gave takes the owners off that have none of files any more, and reports whether there
// was one.
func (m *holderMark) gave(files *fileObjects) bool {
	if m.owners == nil {
		return false
	}
	n := len(*m.owners)
	*m.owners = slices.DeleteFunc(*m.owners, func(e holderEntry) bool {
		o := e.obj.Value()
		return o != nil && !files.heldBy(o)
	})
	return len(*m.owners) != n
}

// look looks for the objects that have one of files, and reports whether there is one,
// and dropMaybe when the program may have dropped one, or dropGone when a finalizer runs
// or waits that may be that of one. An object that a look has seen without the file can
// have it now from an owner. So when an owner has it no longer, all are looked at again
// (as far as lookFrom allows it).
// While there is an owner, the newest are looked at each time, as many as again says.
func (m *holderMark) look(ts *ThreadState, files fileObjects) (found bool, state dropState) {
	fs := &ts.interp.fin
	call, _ := neededElsewhere(ts, files.hasOrHeldBy)
	gone := call != nil
	if !gone {
		after := m.seq
		if m.gave(&files) {
			after = 0
		} else if m.owners != nil {
			after = min(after, fs.nearHolders(fs.again()))
		}
		if fs.lastHolder > after {
			m.scan(fs, &files, fs.lookFrom(after, m.near), fs.lastHolder)
			m.seq = fs.lastHolder
		}
		if m.owners != nil {
			found, state = m.ask(ts, &files)
			if state == dropMaybe && fs.enough() {
				return true, state
			}
		}
		if fs.unqueuedHolder {
			fs.finalizersWait()
		}
		gone = fs.queuedHolders.Load() > 0 && fs.queuedNeeds(ts, files.heldBy)
	}
	if gone {
		if m.owners == nil {
			m.owners = new([]holderEntry)
		}
		return true, dropGone
	}
	return found, state
}

// ask looks at the owners, and forgets those that are dead: their finalizers wait, or
// have run.
func (m *holderMark) ask(ts *ThreadState, files *fileObjects) (found bool, state dropState) {
	fs := &ts.interp.fin
	live := (*m.owners)[:0]
	for _, e := range *m.owners {
		o := e.obj.Value()
		if o == nil {
			fs.unqueuedHolder = true
			continue
		}
		held := files.heldBy(o)
		if held && isFinalizedObject(Value{O: o}) {
			continue
		}
		live = append(live, e)
		// The newest may be the one that reads what an older one left.
		if held && (state != dropMaybe || !fs.enough()) {
			found = true
			if !framesHold(ts, o) {
				state = fs.maybe(e.seq)
			}
		}
	}
	clear((*m.owners)[len(live):])
	if *m.owners = live; len(live) == 0 {
		m.owners = nil
	}
	return found, state
}

// settle finalizes what the program dropped and that still has to write to
// self, the file object of m.
func (m *holderMark) settle(ts *ThreadState, self *Object) {
	files := fileObjects{self}
	pending := func() dropState {
		_, state := m.look(ts, files)
		return state
	}
	settleQueue(ts)
	if pending() != dropNone {
		collectDropped(ts, collectLookup, files.hasOrHeldBy, pending)
	}
}

// settleDatabases finalizes the shelves and the databases of dbm.dumb that
// the program dropped and that hold changes: the caller opens a file, which
// may be theirs.
func settleDatabases(ts *ThreadState) {
	fs := &ts.interp.fin
	if fs.databases == nil { // empty when what is left of them is in the queue
		return
	}
	pending := func() dropState {
		state := dropNone
		live := fs.databases[:0]
		for _, d := range fs.databases {
			o := d.obj.Value()
			if o == nil {
				fs.unqueued = true
				continue
			}
			live = append(live, d)
			if databaseChanged(ts, Value{O: o}) && !framesHold(ts, o) {
				state = fs.maybe(d.seq)
			}
		}
		clear(fs.databases[len(live):])
		fs.databases = live
		changed := func(o *Object) bool { return isDatabase(o.ObType) && databaseChanged(ts, Value{O: o}) }
		if state == dropNone && fs.waits(ts, changed) {
			state = dropGone
		}
		if state == dropNone && finalizingElsewhere(ts, changed) {
			state = dropGone
		}
		return state
	}
	settleQueue(ts)
	if pending() != dropNone {
		collectDropped(ts, collectLookup, func(o *Object) bool { return isDatabase(o.ObType) }, pending)
	}
}

// databaseChanged reports whether v, a shelve.Shelf or a dbm.dumb database,
// has something to write when it is finalized: the cache of a shelf with
// writeback, or an index that changed.
func databaseChanged(ts *ThreadState, v Value) bool {
	if cache := instanceAttr(ts, v, "cache"); !cache.IsNULL() && PyDict_Check(cache) && PyDict_Size(ts, cache) > 0 {
		return true
	}
	return Is(instanceAttr(ts, v, "_modified"), Py_True)
}

// instanceAttr returns the attribute name in the __dict__ of v, or NULL. It runs
// no Python code.
func instanceAttr(ts *ThreadState, v Value, name string) Value {
	x, _ := instanceAttrQuiet(ts, v, name)
	return x
}

// instanceAttrQuiet is instanceAttr, and says whether that is sure (dictGetQuiet).
func instanceAttrQuiet(ts *ThreadState, v Value, name string) (x Value, sure bool) {
	key := PyUnicode_InternFromString(ts, name)
	if dictptr := _PyObject_ComputedDictPointer(v); dictptr != nil && *dictptr != nil {
		return dictGetQuiet(*dictptr, key)
	}
	if ext, ok := instanceShapeStorage(v); ok {
		x, _, _ = shapeLookupSlot(ext, key)
	}
	return x, true
}

// typeAttrQuiet returns what _PyType_Lookup finds for name, but runs no Python code
// and says whether that is sure (dictGetQuiet).
func typeAttrQuiet(ts *ThreadState, tp *TypeObject, name *StrObject) (x Value, sure bool) {
	mro := lookup_tp_mro(tp)
	if mro == nil {
		return NULL, false
	}
	for _, base := range mro.ObItem {
		if x, sure = dictGetQuiet(lookup_tp_dict(ts, asType(base)), name); !sure || !x.IsNULL() {
			return x, sure
		}
	}
	return NULL, true
}
