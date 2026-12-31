// The hand-over of the GIL: orochi's own, for the event loops of the servers
// (internal/web), which run synchronous functions in threads.
//
// A loop that gives a thread a function goes on with its other work, and waits
// when it has none. The function begins once the loop lets go of the GIL, and
// its thread then tells the loop that it has ended, which the loop sees in its next turn.
// Most functions of web applications are done sooner than all that takes.
// So the loop lets go of the GIL at once, for the thread, and takes it again
// when the function has returned: then it has the result already.
//
// That must not hold up the loop. It takes the GIL again, too, when the
// thread begins to wait for something that takes time, or has been without the
// GIL for handOverIdle for any other reason, and when it has computed for a
// switch interval, as every thread that wants the GIL does. A thread that lets go of
// the GIL for a moment, for each step of a statement of SQLite or each read
// of a file, does not wake it.

package vm

import (
	"time"
	"unsafe"
)

// GILHandOver is a wait of a thread, that of the loop, for a function that
// another thread of its interpreter runs. The zero value is ready. It serves for
// one wait after the other.
type GILHandOver struct {
	// The mutex of the GIL guards these. runner is the thread that runs the
	// function, from Begin or WaitFor on; begun says that it has had the GIL; ended is
	// set by End; freed is the time since when runner has been without the GIL and has
	// not wanted it, or 0, and free is how long that was before.
	owner  *ThreadState
	runner *ThreadState
	begun  bool
	ended  bool
	freed  PyTime_t
	free   PyTime_t

	wake  chan struct{} // capacity 1
	timer *time.Timer
}

// The results of GILHandOver.Wait.
const (
	HandOverEnded = iota // the function has returned
	HandOverWaits        // its thread waits for something
	HandOverIdles        // its thread has been without the GIL for handOverIdle, at once or in parts
	HandOverRuns         // it has run for a switch interval
	HandOverNone         // no thread has begun it
)

const (
	// handOverIdle is the time without the GIL after which the function is
	// taken for one that waits.
	handOverIdle = 50 * time.Microsecond
	// handOverLook is the longest time between two looks at a function that runs.
	handOverLook = 400 * time.Microsecond
	// handOverMost is the longest wait. It is the default switch interval, also
	// for a program that has set another one.
	handOverMost = DEFAULT_INTERVAL * time.Microsecond
)

// Wait lets go of the GIL, which ts has, until the thread that calls Begin
// meanwhile has called End and waits for its next function, or until ts should
// not wait longer. The function must be on its way: when no thread is about to
// take the GIL, Wait returns HandOverNone at once. HandOverIdles can stand for a
// function that has returned, after it was without the GIL for a good part of
// handOverIdle: ts would have done better to go on. (Half of the function's own
// time as the limit was tried: Django with ten connections answered 14% fewer
// requests than without hand-overs.) Wait returns the time that it took, too,
// without the last wait for the GIL.
func (h *GILHandOver) Wait(ts *ThreadState) (result int, took time.Duration) {
	return h.wait(ts, nil, nil)
}

// WaitFor is Wait for a function that runner will run when it gets a word from
// turn, a channel for one. It gets the word once the GIL is free, and so it is
// woken once and not twice.
func (h *GILHandOver) WaitFor(ts, runner *ThreadState, turn chan<- struct{}) (result int, took time.Duration) {
	return h.wait(ts, runner, turn)
}

func (h *GILHandOver) wait(ts, runner *ThreadState, turn chan<- struct{}) (result int, took time.Duration) {
	const (
		idle    = PyTime_t(handOverIdle)
		longest = PyTime_t(handOverLook)
		most    = PyTime_t(handOverMost)
	)
	gil := ts.interp.ceval.gil
	if h.wake == nil { // the GIL guards these two until they are there
		h.wake = make(chan struct{}, 1)
		h.timer = time.NewTimer(handOverIdle)
	}
	MUTEX_LOCK(&gil.mutex)
	waits := gil.handOver == nil && (runner != nil || gil.coming.Load() != 0)
	if waits {
		select {
		case <-h.wake: // one that came when the last wait had ended already
		default:
		}
		h.owner, h.runner, h.begun, h.ended, h.freed, h.free = ts, runner, false, false, 0, 0
		gil.handOver = h
	}
	MUTEX_UNLOCK(&gil.mutex)
	if !waits {
		rouse(turn)
		return HandOverNone, 0
	}

	var start, now, passed PyTime_t
	ended := false
	PyTime_MonotonicRaw(&start)
	PyEval_SaveThread(ts)
	rouse(turn)
	for look := idle; waits; {
		h.timer.Reset(time.Duration(look))
		woken := false
		select {
		case <-h.wake:
			h.timer.Stop()
			woken = true
		case <-h.timer.C:
		}
		PyTime_MonotonicRaw(&now)
		passed = now - start
		MUTEX_LOCK(&gil.mutex)
		waits = false
		switch {
		case h.ended && h.free >= idle/2:
			result = HandOverIdles // the caller could have worked meanwhile
		case h.ended:
			result = HandOverEnded
		case !h.begun:
			result = HandOverNone
		case woken:
			result = HandOverWaits
		case h.freed != 0 && now-h.freed >= idle:
			result = HandOverIdles
		case passed >= most:
			result = HandOverRuns
		default:
			waits = true
			if h.freed != 0 {
				look = idle - (now - h.freed)
			} else {
				look = min(2*max(look, idle), longest, most-passed)
			}
		}
		if !waits {
			ended = h.ended
			gil.handOver = nil
			h.owner, h.runner = nil, nil
		}
		MUTEX_UNLOCK(&gil.mutex)
	}
	took = time.Duration(passed)
	// The thread has let others run for so long, and longer than it had to
	// after the end of the function: it asks for the GIL the sooner.
	ts.gilWaited = uint64(took / time.Microsecond)
	if ended {
		ts.gilWaited = DEFAULT_INTERVAL
	}
	PyEval_RestoreThread(ts)
	ts.gilWaited = 0
	return result, took
}

// Begin says that ts, which has the GIL, runs the function for which h waits.
func (h *GILHandOver) Begin(ts *ThreadState) {
	gil := ts.interp.ceval.gil
	MUTEX_LOCK(&gil.mutex)
	if gil.handOver == h && h.runner == nil && ts != h.owner {
		h.runner, h.begun = ts, true
	}
	MUTEX_UNLOCK(&gil.mutex)
}

// End says that the function that ts has begun has returned.
func (h *GILHandOver) End(ts *ThreadState) {
	gil := ts.interp.ceval.gil
	MUTEX_LOCK(&gil.mutex)
	if gil.handOver == h && h.runner == ts {
		h.ended = true
	}
	MUTEX_UNLOCK(&gil.mutex)
}

// released notes that ts has let go of gil, whose mutex the caller holds. It
// ends the wait at once when there is nothing more to wait for.
func (h *GILHandOver) released(ts *ThreadState, gil *_gil_runtime_state) {
	enough := false
	switch {
	case ts == nil || ts == h.owner:
		return
	case ts == h.runner:
		enough = h.ended || ts.waitsLong
		PyTime_MonotonicRaw(&h.freed)
	case h.runner == nil:
		enough = gil.coming.Load() == 0 // nobody comes to begin the function
	}
	if enough {
		rouse(h.wake)
	}
}

// rouse puts a word into c, a channel for one, unless one is there. c can be nil.
func rouse(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// taken notes that ts has taken the GIL, whose mutex the caller holds.
func (h *GILHandOver) taken(ts *ThreadState) {
	if ts != h.runner {
		return
	}
	h.begun = true
	h.wants(ts)
}

// wants notes that ts wants the GIL. The runner is not without it by its own will
// from then on, but because another thread has it, for which the loop would wait, too.
func (h *GILHandOver) wants(ts *ThreadState) {
	if ts == h.runner && h.freed != 0 {
		var now PyTime_t
		PyTime_MonotonicRaw(&now)
		h.free += now - h.freed
		h.freed = 0
	}
}

// PyEval_SaveThreadToWait is PyEval_SaveThread for a wait that takes time, or
// may: for a lock, a sleep, data from the network. An event loop that has handed
// the GIL over to ts goes on at once.
func PyEval_SaveThreadToWait(ts *ThreadState) *ThreadState {
	ts.waitsLong = true
	PyEval_SaveThread(ts)
	ts.waitsLong = false
	return ts
}

// CalleeKey is a number for the code that a call of f with args runs, so that a loop
// can remember how its functions behave. A functools.partial or a method that
// calls another function (Context.run, as asyncio.to_thread has it) counts as that one.
// The number is an address: after the end of the code it can stand for another one.
func CalleeKey(f, args Value) uintptr {
	for range 16 { // a chain can be of any length
		var given Value // the function that f gets: it takes the time
		if !args.IsNULL() && PyTuple_Check(args) {
			for _, a := range asTuple(args).ObItem {
				if PyFunction_Check(a) || PyMethod_Check(a) || Py_IS_TYPE(a, &partial_type) {
					given = a
				}
			}
		}
		switch {
		case !given.IsNULL():
			f, args = given, NULL
		case Py_IS_TYPE(f, &partial_type):
			p := cast[partialobject](f.O)
			f, args = p.fn, p.args
		case PyMethod_Check(f):
			f, args = asMethod(f).imFunc, NULL
		case PyFunction_Check(f):
			return uintptr(unsafe.Pointer(asFunction(f).funcCode))
		case Py_IS_TYPE(f, &PyCFunction_Type):
			return uintptr(unsafe.Pointer(cast[PyCFunctionObject](f.O).mMl))
		default:
			return uintptr(unsafe.Pointer(Py_TYPE(f)))
		}
	}
	return 0
}
