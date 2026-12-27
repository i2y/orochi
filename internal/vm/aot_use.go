package vm

import (
	"slices"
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
	// What it costs to enter a loop or a start and to go on in the
	// interpreter after it, to make the frames of a call that stopped, and to
	// make a call after compiled code refused it, against the interpreter
	// alone (BenchmarkAOTEntry; an M4 Max).
	aotEnterCost  = 6 * time.Nanosecond
	aotLeaveCost  = 35 * time.Nanosecond
	aotRefuseCost = 26 * time.Nanosecond
	// aotLeaveMore is what each frame but the first costs, and aotLeaveReg each
	// register that is written to them.
	aotLeaveMore = 30 * time.Nanosecond
	aotLeaveReg  = 3 * time.Nanosecond
	// aotEntryTime is the time of an entry in which compiled code does nothing
	// of what the interpreter would do: it reads its arguments or registers.
	aotEntryTime = 4 * time.Nanosecond
	// aotUseTries is the number of entries in which the calls that are timed
	// have to stop often enough.
	aotUseTries = 4096
	// aotUseMost bounds what an entry that stops can save, in costs of the stop:
	// a time that is longer can be that of a collection, of another thread or of
	// the lookups after a sweep.
	aotUseMost = 8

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
	// running says that a call of an entry that is timed runs, and has not left.
	// When it has, spent is the time that it worked, and lost what its stops cost.
	running     bool
	spent, lost time.Duration
	wait, due   time.Duration // how long the way stays off, and until when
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

// aotMeter is the stopwatch of compiled code: while something is timed, it runs
// when compiled code does. The entries from the interpreter start it (begin),
// and so does the end of a call that compiled code made and the interpreter
// finished (aotResumed); it stands from where compiled code stops.
type aotMeter struct {
	since time.Duration // when it was started; 0: it stands
	depth int           // the entries that have begun and not ended
	begun int           // the entries since the last way was timed whose calls are direct
	// work is what it counted since a call by compiled code ended that had
	// stopped, when again is set: compiled code went on after it. total is what
	// it counted since the entry that is timed began, whose calls lost so much by
	// their stops.
	again             bool
	work, total, lost time.Duration
}

// aotOuter is what the watch showed of the compiled code that called the
// interpreter, when that enters compiled code again.
type aotOuter struct {
	running, again bool
	work           time.Duration
}

// aotSaved is what compiled code saves that works for the time spent and then
// stops at the given cost, or does not when that is 0. The interpreter is taken
// to need two and a half times as long: ten times for sums of ints, less than
// two for the items of objects of unknown types. spent can be negative: a clock
// that goes on in large steps says 0 of most short entries and a step of the
// others, and only the sum of all is right.
func aotSaved(spent, cost time.Duration) time.Duration {
	saved := spent + spent/2 - cost
	if cost == 0 {
		return max(saved, 0)
	}
	return min(saved, aotUseMost*cost)
}

// begin starts the watch at an entry.
func (w *aotMeter) begin() (outer aotOuter) {
	now := aotClock()
	if w.depth != 0 && w.since != 0 {
		w.stop(now)
		outer = aotOuter{true, w.again, w.work}
	}
	w.again, w.work = false, 0
	w.depth++
	w.begun++
	w.since = now + aotEntryTime
	return outer
}

// end is the end of an entry, for which begin returned outer.
func (w *aotMeter) end(outer aotOuter) {
	now := aotClock()
	w.stop(now)
	w.depth--
	w.again, w.work = outer.again, outer.work
	if outer.running {
		w.since = now
	}
}

func (w *aotMeter) stop(now time.Duration) {
	if w.since == 0 {
		return
	}
	worked := now - w.since - aotClockCost()
	w.work += worked
	w.total += worked
	w.since = 0
}

// time calls enter, an entry that is timed, and returns how long compiled code
// worked in it, and what the stops of the calls that it made cost.
func (env *aotEnv) time(enter func()) (spent, lost time.Duration) {
	w := &env.meter
	env.timed++
	outer := w.begin()
	total, before := w.total, w.lost
	w.total, w.lost = 0, 0
	enter()
	w.end(outer)
	env.timed--
	spent, lost = w.total, w.lost
	w.total, w.lost = total+spent, before+lost
	return spent, lost
}

// timeDirect starts to time the calls that u counts, of a function that compiled
// code calls.
func (env *aotEnv) timeDirect(u *aotUse) {
	env.direct = append(env.direct, u)
	env.timed++
	env.meter.begun = 0
}

// timedDirect is the end of what timeDirect started.
func (env *aotEnv) timedDirect(u *aotUse) {
	if i := slices.Index(env.direct, u); i >= 0 {
		env.direct = slices.Delete(env.direct, i, i+1)
		env.timed--
	}
}

// aotTimed returns the aotEnv of ts when something is timed now, or nil.
func aotTimed(ts *ThreadState) *aotEnv {
	env := ts.aotEnv
	if env == nil || env.timed == 0 {
		return nil
	}
	if env.meter.begun > aotUseTries && len(env.direct) != 0 {
		// The calls that are timed do not stop any more: they are counted again.
		for _, u := range env.direct {
			u.timing, u.count, u.since, u.limit = false, 0, 0, min(2*u.limit, aotUseMaxCount)
		}
		env.timed -= len(env.direct)
		env.direct = nil
	}
	return env
}

// aotEnterWatched is aotEnter while something is timed.
//
//go:noinline
func aotEnterWatched(ts *ThreadState, env *aotEnv, fn *PyFunctionObject, args []Value) Value {
	outer := env.meter.begin()
	res := fn.funcCode.coAOT.Entry(ts, fn, args)
	env.meter.end(outer)
	return res
}

// aotKeep, which tests set, keeps the compiled code that does not pay.
var aotKeep atomic.Bool

// AOTKeep says whether compiled code stays in use when it does not pay, for the
// tests that make it stop often, and returns what held before.
func AOTKeep(keep bool) (before bool) { return aotKeep.Swap(keep) }

// AOTUseClock has clock say what pays, first after so many entries and then for
// as many, for tests, until the returned function is called.
func AOTUseClock(clock func() time.Duration, entries int32) (stop func()) {
	before, cost, count, samples, turns := aotClock, aotClockCost, aotUseCount, aotUseSamples, aotTrialTurns
	aotClock, aotClockCost = clock, func() time.Duration { return 0 }
	aotUseCount, aotUseSamples, aotTrialTurns = entries, entries, int64(entries)
	return func() {
		aotClock, aotClockCost, aotUseCount, aotUseSamples, aotTrialTurns = before, cost, count, samples, turns
	}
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
	u.count, u.samples, u.timing, u.saved, u.running = u.limit, 0, true, 0, false
}

// add takes the time that one more entry saved, and reports whether the way has
// lost with the last of them. If it has not, it is counted again.
func (u *aotUse) add(saved time.Duration) (lost bool) {
	u.saved += saved
	if u.samples++; u.samples < aotUseSamples {
		return false
	}
	if u.saved < 0 {
		u.timing, u.count, u.since, u.running = false, 0, 0, false
		return true
	}
	u.pays()
	return false
}

// pays ends the timing of a way that has not lost: it is counted for twice as
// long before the next one.
func (u *aotUse) pays() {
	u.timing, u.count, u.since, u.running = false, 0, 0, false
	u.limit, u.wait = min(2*u.limit, aotUseMaxCount), 0
}

// aotRunCounted runs the compiled code of l, a loop or the start of code, whose
// count has reached its limit, from the instruction pc.
//
//go:noinline
func aotRunCounted(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, pc int, l *aotLoopState, way int) int {
	u := &l.use
	header, cost := -1, aotEnterCost
	if way >= 0 {
		header, cost = int(code.code[pc].A), aotTripCost
	}
	if !u.timing && !u.look(cost) {
		return aotRunLoop(ts, frame, l)
	}
	if l.trial == nil && header >= 0 && u.samples == 0 {
		if _, _, ok := aotIterAt(aotLoopIter(frame, code, header)); ok {
			l.trial = &aotTrial{}
		}
	}
	if l.trial != nil {
		return aotTry(ts, frame, code, l, way, header)
	}
	var at int
	spent, lost := aotEnvOf(ts).time(func() { at = l.enter(ts, frame) })
	// The code can have run the same loop in other frames, which ended the
	// timing.
	if !u.timing {
		return at
	}
	if at == AOTLoopRefused {
		spent = 0
	}
	if u.add(aotSaved(spent, aotEnterCost+lost)) {
		aotSwitchOff(ts, code, u, way)
	}
	return at
}

// aotRunLoop runs the compiled code of l.
func aotRunLoop(ts *ThreadState, frame *_PyInterpreterFrame, l *aotLoopState) int {
	if env := aotTimed(ts); env != nil {
		outer := env.meter.begin()
		at := l.enter(ts, frame)
		env.meter.end(outer)
		return at
	}
	return l.enter(ts, frame)
}

// aotCodeStateOf returns the state of the compiled code of co.
func aotCodeStateOf(co *PyCodeObject) *aotCodeState {
	if co.coAOTState == nil {
		co.rare().coAOTState = newAOTCodeState(co)
	}
	return co.coAOTState
}

// aotLeft counts a call of the compiled function co that goes on in the
// interpreter now, which costs cost. The compiled code stopped at the time at,
// or now when that is 0. It reports whether compiled code made the call, as far
// as that is known: while the entries are timed, or off.
func aotLeft(ts *ThreadState, co *PyCodeObject, at, cost time.Duration) (direct bool) {
	if co.coAOT == nil {
		return false
	}
	switch u := &aotCodeStateOf(co).entry; {
	case u.timing && u.running:
		if at == 0 {
			at = aotClock()
		}
		w := &aotEnvOf(ts).meter
		w.stop(at)
		u.running, u.spent, u.lost = false, w.total, w.lost+cost
	case u.timing || u.off:
		aotStopped(ts, co, at, cost)
		return true
	default:
		aotCountEntry(co, u, cost)
	}
	return false
}

// cost returns when the compiled code stopped whose records r holds, or 0 when
// nothing is timed, and what it costs to make their frames.
func (r *AOTRec) cost() (at, cost time.Duration) {
	return r.stopped, aotLeaveCost + time.Duration(len(r.recs)-1)*aotLeaveMore + time.Duration(len(r.regs))*aotLeaveReg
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
		co.setAOTEntry(aotEntryOn)
	}
}

func aotCountEntry(co *PyCodeObject, u *aotUse, cost time.Duration) {
	if u.off {
		return
	}
	if u.count++; u.count >= u.limit && u.look(cost) {
		co.setAOTEntry(aotEntryTimed)
	}
}

// aotStopped counts a call of the compiled function co, by compiled code that has
// a frame, that goes on in the interpreter now, as aotLeft. A caller that makes
// many such calls goes on after each: what one saves is the time that the caller
// worked since the last of them ended. What the calls of a caller cost that makes
// few is a part of what the timing of its own entry says.
func aotStopped(ts *ThreadState, co *PyCodeObject, at, cost time.Duration) {
	env := aotEnvOf(ts)
	w, u := &env.meter, &aotCodeStateOf(co).direct
	if env.timed != 0 {
		if at == 0 {
			at = aotClock()
		}
		w.stop(at)
		w.lost += cost
	}
	switch {
	case u.off:
	case !u.timing:
		if u.count++; u.count >= u.limit && u.look(cost) {
			env.timeDirect(u)
		}
	case w.again:
		lost := u.add(aotSaved(w.work, cost))
		if !u.timing {
			env.timedDirect(u)
		}
		if lost {
			aotSwitchOff(ts, co, u, aotWayDirect)
		}
	}
	w.since, w.again, w.work = 0, false, 0
}

// aotResumed is called when a call that aotStopped counted has ended.
func aotResumed(ts *ThreadState) {
	if env := aotTimed(ts); env != nil {
		w := &env.meter
		w.since, w.again, w.work = aotClock(), true, 0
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
	outer := u.running
	u.running = true
	var res Value
	spent, lost := aotEnvOf(ts).time(func() { res = co.coAOT.Entry(ts, fn, args) })
	if !u.timing {
		return res // the calls inside this one were the last
	}
	left := !u.running
	u.running = outer
	if aotIsRefused(res) {
		return res // the caller counts it
	}
	if left {
		spent, lost = u.spent, u.lost
	}
	if u.add(aotSaved(spent, lost)) {
		aotSwitchOff(ts, co, u, aotWayEntry)
	} else if !u.timing {
		co.setAOTEntry(aotEntryOn)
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
		co.setAOTEntry(aotEntryOff)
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
			co.setAOTEntry(aotEntryTimed)
		case o.way == aotWayDirect:
			env.timeDirect(u)
			env.changed()
		case md == nil || !md.inPlace:
			aotInstall(co)
		}
	}
	clear(env.off[len(left):])
	env.off = left
}
