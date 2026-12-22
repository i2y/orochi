package vm

import (
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// Compiled code that does not pay.
//
// Compiled code is made for guesses: the kinds of arguments, of items, of what
// a call returns. Where a guess is wrong every time, entering the code and
// leaving it again costs more than the code saves. So the interpreter counts
// how often it enters a loop or a start (aot_loop.go), and how often a call of
// compiled code, its own or one of other compiled code, was refused or left to
// the interpreter before its end. Where that takes a part of the time that
// matters, it times the next ones, and switches off what loses: the interpreter
// runs the loop or the function then as if it was not compiled. At a later frame
// sweep, which also makes the call sites look again whom they call, the code
// gets another try: the kinds may have been those of the program's start only.
//
// The counts are a code object's, which belongs to one interpreter: a thread
// that uses them has its GIL.
//
// orochi: none of this is CPython's.

var (
	// aotUseCount is the number of counted entries after which the clock is
	// read for the first time, and aotUseSamples the number of entries that
	// are timed then (AOTUseClock).
	aotUseCount   int32 = 64
	aotUseSamples int32 = 64
)

const (
	// aotUseMaxCount is the largest number of entries after which the clock
	// is read: a way that has paid is counted for twice as long each time.
	aotUseMaxCount = 1 << 20
	// aotUseShare: entries whose costs are less than the time divided by this
	// are not looked at any further.
	aotUseShare = 32
	// aotUseSpeed is how many times faster than the interpreter compiled code
	// is taken to be: what is known is the time that it took.
	aotUseSpeed = 3

	// What it costs to enter a loop or a start and to go on in the
	// interpreter after it, to make the frames of a call that stopped, and to
	// make a call after compiled code refused it, against the interpreter
	// alone (BenchmarkAOTEntry; an M4 Max).
	aotEnterCost  = 6 * time.Nanosecond
	aotLeaveCost  = 35 * time.Nanosecond
	aotRefuseCost = 26 * time.Nanosecond

	// aotUseWait is how long a way stays off at first; each time that it goes
	// off again it is twice the time.
	aotUseWait = 50 * time.Millisecond
)

// aotUse is what is known of the use of one way into compiled code: a loop, a
// start, or the entry of a code object.
type aotUse struct {
	count, limit int32 // the entries counted since the clock was read, and when to read it again
	samples      int32 // of the entries that are timed now, those that have ended
	timing       bool
	off          bool
	since        time.Duration // when the clock was read; 0: never
	saved        time.Duration // what the timed entries saved; negative when they lost
	// began is when the running call of an entry that is timed began, or 0,
	// and spent the time to where it left.
	began, spent time.Duration
	wait, due    time.Duration // how long the way stays off, and until when
}

// The ways into the compiled code of a code object that are not a loop, whose
// number is its index.
const (
	aotWayEntry  = -1
	aotWayStart  = -2
	aotWayDirect = -3 // the calls that compiled code with a frame makes
)

// The values of PyCodeObject.coAOTEntry.
const (
	aotEntryOn    = iota
	aotEntryTimed // the calls go through aotEntryTiming
	aotEntryOff
)

// aotKeep, which tests set, keeps the compiled code that does not pay.
var aotKeep atomic.Bool

// AOTKeep says whether compiled code stays in use when it does not pay, for the
// tests that make it stop often, and returns what held before.
func AOTKeep(keep bool) (before bool) { return aotKeep.Swap(keep) }

// AOTUseClock has clock say what pays, first after so many entries and then for
// as many, for tests, until the returned function is called.
func AOTUseClock(clock func() time.Duration, entries int32) (stop func()) {
	before, cost, count, samples := aotClock, aotClockCost, aotUseCount, aotUseSamples
	aotClock, aotClockCost = clock, func() time.Duration { return 0 }
	aotUseCount, aotUseSamples = entries, entries
	return func() { aotClock, aotClockCost, aotUseCount, aotUseSamples = before, cost, count, samples }
}

// aotClock is the time since the start of the program, and aotClockCost the
// time that one reading of it takes, or -1 when it is too coarse to time a
// call.
var (
	aotClock     = func() time.Duration { return time.Since(aotEpoch) }
	aotClockCost = sync.OnceValue(aotMeasureClock)
	aotEpoch     = time.Now()
)

func aotMeasureClock() time.Duration {
	const reads = 32
	cost := time.Duration(-1)
	for range 8 {
		began := aotClock()
		last, steps := began, 0
		for range reads {
			if now := aotClock(); now != last {
				last = now
				steps++
			}
		}
		// The thread can have lost the processor: the shortest time counts.
		if took := (last - began) / reads; steps >= 4 && (cost < 0 || took < cost) {
			cost = took
		}
	}
	return cost
}

// look reads the clock after limit counted entries of the given cost. It starts
// to time the next ones, and reports true, when the time since the last look
// says that the entries matter.
func (u *aotUse) look(cost time.Duration) bool {
	now := aotClock()
	since := u.since
	u.since, u.count = now, 0
	if since == 0 || now-since > time.Duration(u.limit)*cost*aotUseShare || aotKeep.Load() || aotClockCost() < 0 {
		return false
	}
	u.time()
	return true
}

// time starts to time the entries.
func (u *aotUse) time() {
	u.count, u.samples, u.timing, u.saved, u.began = u.limit, 0, true, 0, 0
}

// add takes the time that one more entry saved, and reports whether the way has
// lost with the last of them. If it has not, it is counted again.
func (u *aotUse) add(saved time.Duration) (lost bool) {
	u.saved += saved
	if u.samples++; u.samples < aotUseSamples {
		return false
	}
	u.timing, u.count, u.since, u.began = false, 0, 0, 0
	if u.saved < 0 {
		return true
	}
	u.limit, u.wait = min(2*u.limit, aotUseMaxCount), 0
	return false
}

// aotRunCounted runs the compiled code of l, a loop or the start of code, whose
// count has reached its limit.
//
//go:noinline
func aotRunCounted(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, l *aotLoopState, way int) int {
	u := &l.use
	if !u.timing && !u.look(aotEnterCost) {
		return l.enter(ts, frame)
	}
	began := aotClock()
	at := l.enter(ts, frame)
	// The code can have run the same loop in other frames, which ended the
	// timing.
	if !u.timing {
		return at
	}
	saved := -aotEnterCost
	if at != AOTLoopRefused {
		saved += (aotUseSpeed - 1) * (aotClock() - began - aotClockCost())
	}
	if u.add(saved) {
		aotSwitchOff(ts, code, u, way)
	}
	return at
}

// aotCodeStateOf returns the state of the compiled code of co.
func aotCodeStateOf(co *PyCodeObject) *aotCodeState {
	if co.coAOTState == nil {
		co.coAOTState = newAOTCodeState(co)
	}
	return co.coAOTState
}

// aotLeft counts a call of the compiled function co that goes on in the
// interpreter now. It reports whether compiled code made the call, as far as
// that is known: while the entries are timed, or off.
func aotLeft(ts *ThreadState, co *PyCodeObject) (direct bool) {
	if co.coAOT == nil {
		return false
	}
	switch u := &aotCodeStateOf(co).entry; {
	case u.timing && u.began != 0:
		u.spent, u.began = aotClock()-u.began, 0
	case u.timing || u.off:
		aotStopped(ts, co)
		return true
	default:
		aotCountEntry(co, u, aotLeaveCost)
	}
	return false
}

// aotNoteRefused counts a call of the compiled function co that the
// interpreter makes, because of its arguments or of what its code depends on.
//
//go:noinline
func aotNoteRefused(ts *ThreadState, co *PyCodeObject) {
	if AOTNoEntry(ts) {
		return
	}
	u := &aotCodeStateOf(co).entry
	if !u.timing {
		aotCountEntry(co, u, aotRefuseCost)
	} else if u.add(-aotRefuseCost) {
		aotSwitchOff(ts, co, u, aotWayEntry)
	} else if !u.timing {
		co.coAOTEntry = aotEntryOn
	}
}

func aotCountEntry(co *PyCodeObject, u *aotUse, cost time.Duration) {
	if u.off {
		return
	}
	if u.count++; u.count >= u.limit && u.look(cost) {
		co.coAOTEntry = aotEntryTimed
	}
}

// aotStopped counts a call of the compiled function co, by compiled code that has
// a frame, that goes on in the interpreter now. The caller goes on after it, so
// that its own entry says nothing of what such calls cost. What they save is
// the time that compiled code took since the last of them ended (aotResumed).
func aotStopped(ts *ThreadState, co *PyCodeObject) {
	env := aotEnvOf(ts)
	since := env.resumed
	env.resumed = 0
	u := &aotCodeStateOf(co).direct
	switch {
	case u.off:
	case !u.timing:
		if u.count++; u.count >= u.limit && u.look(aotLeaveCost) {
			env.timed++
		}
	case since != 0:
		lost := u.add((aotUseSpeed-1)*(aotClock()-since-aotClockCost()) - aotLeaveCost)
		if !u.timing {
			env.timed--
		}
		if lost {
			aotSwitchOff(ts, co, u, aotWayDirect)
		}
	}
}

// aotResumed is called when a call that aotStopped counted has ended.
func aotResumed(ts *ThreadState) {
	if env := ts.aotEnv; env.timed != 0 {
		env.resumed = aotClock()
	}
}

// aotDirectOff reports whether no compiled code may call that of co: the checks
// of the names of its callers fail.
func aotDirectOff(co *PyCodeObject) bool { return co.coAOTState != nil && co.coAOTState.direct.off }

// aotEntryTiming is the call of the compiled function fn with args while its
// calls are timed.
//
//go:noinline
func aotEntryTiming(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
	co := fn.funcCode
	u := &co.coAOTState.entry
	outer := u.began
	began := aotClock()
	u.began = began
	res := co.coAOT.Entry(ts, fn, args)
	if !u.timing {
		return res // the calls inside this one were the last
	}
	var saved time.Duration
	switch {
	case aotIsRefused(res):
		// The caller counts it.
		u.began = outer
		return res
	case u.began == 0:
		saved = (aotUseSpeed-1)*(u.spent-aotClockCost()) - aotLeaveCost
	default:
		saved = (aotUseSpeed - 1) * (aotClock() - began - aotClockCost())
	}
	u.began = outer
	if u.add(saved) {
		aotSwitchOff(ts, co, u, aotWayEntry)
	} else if !u.timing {
		co.coAOTEntry = aotEntryOn
	}
	return res
}

// aotOff is a way into compiled code that is off.
type aotOff struct {
	code weak.Pointer[PyCodeObject]
	way  int
}

// use returns the use of the way of st.
func (st *aotCodeState) use(way int) *aotUse {
	switch way {
	case aotWayEntry:
		return &st.entry
	case aotWayStart:
		return &st.start.use
	case aotWayDirect:
		return &st.direct
	}
	return &st.loops[way].use
}

// aotSwitchOff takes a way into the compiled code of co out of use.
func aotSwitchOff(ts *ThreadState, co *PyCodeObject, u *aotUse, way int) {
	u.off = true
	u.wait = max(2*u.wait, aotUseWait)
	u.due = aotClock() + u.wait
	env := aotEnvOf(ts)
	switch way {
	case aotWayEntry:
		co.coAOTEntry = aotEntryOff
	case aotWayStart:
		if co.code[0].Op == opStartAOT {
			co.code[0].Op = bytecode.OpNop
			co.coEntry = 1
		}
	case aotWayDirect:
		env.changed()
	default:
		co.coAOTState.loops[way].uninstall(co.code)
	}
	env.off = append(env.off, aotOff{weak.Make(co), way})
}

// retry puts the ways that have been off for their time into use again, and
// times them. It runs at a frame sweep, which empties the caches of the call
// sites: they find the entries again.
func (env *aotEnv) retry() {
	now := aotClock()
	left := env.off[:0]
	for _, o := range env.off {
		co := o.code.Value()
		if co == nil {
			continue
		}
		u := co.coAOTState.use(o.way)
		if now < u.due {
			left = append(left, o)
			continue
		}
		u.off = false
		u.time()
		switch md := co.coMonitoring; {
		case o.way == aotWayEntry:
			co.coAOTEntry = aotEntryTimed
		case o.way == aotWayDirect:
			env.timed++
			env.changed()
		case md == nil || !md.inPlace:
			aotInstall(co)
		}
	}
	clear(env.off[len(left):])
	env.off = left
}
