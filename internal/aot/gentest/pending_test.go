package gentest_test

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/bytecode"
)

// pendingPrelude is the start of the programs of the tests of the pending
// work that compiled code does itself. run(probe, fn, where, action, call)
// calls call until the handler of the signals of _aotprobe.ticker has run
// action(frame) once in a call, where frame is the frame of the
// function fn at a check of the eval breaker on a line that contains where:
// the check of its entry (the def line), of a back edge (the line of its
// last statement), or after the call of a builtin (the call's line). Then
// it prints probe and what the call returned or raised. In the compiled
// run, the loop goes on until the counts show what the probe is for too
// (_aotprobe.seen). A signal that comes late, after the next run cleared
// state, does nothing (probeTicker).
const pendingPrelude = `
import linecache, signal, sys, traceback
import _aotprobe, pending

state = {}

def handler(sig, frame):
    if state.get('done') or frame.f_code.co_name != state.get('fn'):
        return
    if state['where'] not in linecache.getline(frame.f_code.co_filename, frame.f_lineno):
        return
    state['done'] = True
    state['action'](frame)

signal.signal(signal.SIGWINCH, handler)

def run(probe, fn, where, action, call):
    state.clear()
    state.update(fn=fn, where=where, action=action)
    _aotprobe.ticker(True)
    try:
        while True:
            state['done'] = False
            try:
                r = call()
            except Exception as e:
                r = ''.join(traceback.format_exception(e))
            if _aotprobe.seen(probe, state['done']):
                break
    finally:
        _aotprobe.ticker(False)
    print(probe, r)

def add(name, v):
    def act(frame):
        frame.f_locals[name] = frame.f_locals[name] + v
    return act
`

// onelineSite is the check of the entry of oneline of pending.py, whose
// body is on the line of the def, so that its code has no NOP for RESUME.
func onelineSite() probeCond {
	return probeCond{fn: funcIndex("pending.oneline"), pcs: []int{0}}
}

// pendingSites returns the checks of the eval breaker of the functions of
// pending.py that the tests' handlers act at: the back edge of edge, the
// entry of callee and the calls of builtins of after.
func pendingSites(t *testing.T) (edge, entry, calls probeCond) {
	edgeFn, edgePCs := stopPCs(t, "pending", "edge", 0, bytecode.OpJumpBackward)
	afterFn, callPCs := stopPCs(t, "pending", "after", 0, bytecode.OpCall)
	return probeCond{fn: edgeFn, pcs: edgePCs}, probeCond{fn: funcIndex("pending.callee"), pcs: []int{0}}, probeCond{fn: afterFn, pcs: callPCs}
}

// at returns p, counting where.
func (p probeCond) at(where string) probeCond {
	p.where = where
	return p
}

// TestPendingLocals checks the pending work that compiled code does at its
// entry, at a back edge and after the call of a builtin, when the work
// writes a local of the frame through f_locals: the value that the local
// has lets the compiled code go on; another value, of the local's type or
// not, stops the frame (StopPendingLocals), and the interpreter goes on
// where it would after the check. Each handler adds to a local once, so the
// results are those of the interpreter whenever it comes.
func TestPendingLocals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	edge, entry, calls := pendingSites(t)
	oneline := onelineSite()
	for _, tc := range []struct {
		label, add string
		stops      bool
		results    []string
	}{
		// edge(10**6) is 1500000, caller(10**5) 5000050000, as
		// lines(10**5), and after(10**5) 5000150002, and the handler adds V to one of their locals.
		{"unchanged", "0", false, []string{"edge 1500000\n", "entry 5000050000\n", "after 5000150002\n", "oneline 5000050000\n", "onecall 1\n"}},
		{"changed", "1000", true, []string{"edge 1501000\n", "entry 5000051000\n", "after 5000151002\n", "oneline 5000051000\n"}},
		{"other type", "2**70", true, []string{"edge 1180591620717412803424\n", "entry 1180591620722411353424\n", "after 1180591620722411453426\n", "oneline 1180591620722411353424\n"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			where := "pending"
			if tc.stops {
				where = "after"
			}
			signalProbe = map[string][]probeCond{
				"edge":    {edge.at(where)},
				"entry":   {entry.at(where)},
				"after":   {calls.at(where)},
				"oneline": {oneline.at(where)},
			}
			probeDeadline = time.Now().Add(2 * time.Minute)
			out, c := framedCompare(t, pendingPrelude+`
V = `+tc.add+`
run('edge', 'edge', 'i += 1', add('s', V), lambda: pending.edge(10**6))
run('entry', 'callee', 'def callee', add('n', V), lambda: pending.caller(10**5))
run('after', 'after', 'abs(', add('k', V), lambda: pending.after(10**5))
run('oneline', 'oneline', 'def oneline', add('n', V), lambda: pending.lines(10**5))
print('onecall', pending.onecall(-3))
`)
			aotCheckOutput(t, out, tc.results...)
			for _, p := range []probeCond{edge, entry, calls, oneline} {
				name := c.names[p.fn]
				if !tc.stops {
					if stopCount(c, p.fn, p.pcs, "pending") == 0 || c.kinds[p.fn][aot.StopPendingLocals] != 0 {
						t.Errorf("%s did no pending work at %v, or stopped for its locals: %s", name, p.pcs, kindsOf(c, p.fn))
					}
				} else if stopCount(c, p.fn, p.pcs, "after") == 0 || c.kinds[p.fn][aot.StopPendingLocals] == 0 {
					t.Errorf("%s did not stop for its locals at %v: %s", name, p.pcs, kindsOf(c, p.fn))
				}
			}
		})
	}
}

// TestPendingLists checks the pending work of a back edge that changes the
// list that a local holds, or binds the local to another object: compiled
// code holds a list as the object, so it goes on when the local still holds
// it, and reads the items that the work stored; when the local holds
// another list or a tuple, the frame stops (StopPendingLocals) and the
// interpreter goes on with it. Each handler adds one item, which the loop
// reads, so the results are those of the interpreter whenever it comes.
func TestPendingLists(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	fn, pcs := stopPCs(t, "pending", "grow", 0, bytecode.OpJumpBackward)
	grow := probeCond{fn: fn, pcs: pcs}
	for _, tc := range []struct {
		label, action string
		stops         bool
	}{
		{"same list", "frame.f_locals['xs'].append(1000)", false},
		{"another list", "frame.f_locals['xs'] = frame.f_locals['xs'] + [1000]", true},
		{"tuple", "frame.f_locals['xs'] = tuple(frame.f_locals['xs']) + (1000,)", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			where := "pending"
			if tc.stops {
				where = "after"
			}
			signalProbe = map[string][]probeCond{"grow": {grow.at(where)}}
			probeDeadline = time.Now().Add(2 * time.Minute)
			out, c := kernelCompare(t, pendingPrelude+`
def act(frame):
    `+tc.action+`

run('grow', 'grow', 'i += 1', act, lambda: pending.grow(list(range(10**5))))
`)
			// sum(range(10**5)) is 4999950000.
			aotCheckOutput(t, out, "grow 4999951000\n")
			if !tc.stops {
				if stopCount(c, grow.fn, grow.pcs, "pending") == 0 || c.kinds[grow.fn][aot.StopPendingLocals] != 0 {
					t.Errorf("grow did no pending work at %v, or stopped for its locals: %s", grow.pcs, kindsOf(c, grow.fn))
				}
			} else if stopCount(c, grow.fn, grow.pcs, "after") == 0 || c.kinds[grow.fn][aot.StopPendingLocals] == 0 {
				t.Errorf("grow did not stop for its locals at %v: %s", grow.pcs, kindsOf(c, grow.fn))
			}
		})
	}
}

// TestPendingLen checks that a call of len that hits CALL_LEN's cache ends
// with no check of the eval breaker, as CPython's CALL_LEN has none
// (bytecodes.c), in the interpreter and in compiled code: the handler of
// the signals of _aotprobe.ticker runs at the call of abs after it and at
// the back edge, never on the line of len. The handler also collects, and
// the frame sweep that follows drops the cache of the CALL_LEN, which compiled
// code does not read: it does not stop. The first handlers return with the next
// signal pending, so that the first check after them shows itself.
func TestPendingLen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	out, c := kernelCompare(t, `
import gc, linecache, signal, time
import _aotprobe, pending

seen = set()
collects = 0

def handler(sig, frame):
    global collects
    # A tick sent just before the ticker stops can be handled as late as
    # the flush of sys.stdout at exit, which checks for signals after each
    # write (_bufferedwriter_flush_unlocked), with no frame.
    if frame is None or frame.f_code.co_name != 'lens':
        return
    seen.add(linecache.getline(frame.f_code.co_filename, frame.f_lineno).strip())
    if collects < 20:
        collects += 1
        gc.collect()
        big * big  # takes longer than a tick, and no check follows it

big = 1 << 1_000_000
xs = [1, 2, 3]
# The first run of the call of len in the interpreter, a generic CALL, ends
# with the check. Compiled code leaves a tuple to the interpreter, which goes on
# after frameless code that stops at a back edge because a signal is pending.
pending.lens((1, 2, 3))
pending.lens(xs)
signal.signal(signal.SIGWINCH, handler)
_aotprobe.ticker(True)
deadline = time.monotonic() + 60
try:
    while not {'s += abs(n - i)', 'i += 1'} <= seen or collects < 20:
        pending.lens(xs)
        if time.monotonic() > deadline:
            break
finally:
    _aotprobe.ticker(False)
print('len line', 'n = len(xs)' in seen)
print('abs and back edge', {'s += abs(n - i)', 'i += 1'} <= seen)
print('collects', collects)
`)
	aotCheckOutput(t, out, "len line False\n", "abs and back edge True\n", "collects 20\n")
	i := funcIndex("pending.lens")
	if c.entries[i] == 0 || c.stops[i] != 0 {
		t.Errorf("pending.lens: %d entries, %d stops %s; want entries and no stop", c.entries[i], c.stops[i], kindsOf(c, i))
	}
}

// TestPendingBreaker checks pending work that turns monitoring on, at the
// entry, a back edge and after the call of a builtin: the frame continues
// in the interpreter (StopPendingBreaker), which fires its events from
// where it goes on. The callback of LINE prints the first event of the
// function and turns the events off.
func TestPendingBreaker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	edge, entry, calls := pendingSites(t)
	signalProbe = map[string][]probeCond{
		"edge":  {edge.at("after")},
		"entry": {entry.at("after")},
		"after": {calls.at("after")},
	}
	probeDeadline = time.Now().Add(2 * time.Minute)
	out, c := framedCompare(t, pendingPrelude+`
TOOL = 3
events = []

def on_line(code, line):
    if code.co_name == state['fn']:
        events.append(linecache.getline(code.co_filename, line).strip())
        sys.monitoring.set_events(TOOL, 0)

sys.monitoring.use_tool_id(TOOL, 'aotprobe')
sys.monitoring.register_callback(TOOL, sys.monitoring.events.LINE, on_line)

def monitor(frame):
    del events[:]
    sys.monitoring.set_events(TOOL, sys.monitoring.events.LINE)

def watch(call):
    def run_watched():
        try:
            return call(), events[:1]
        finally:
            sys.monitoring.set_events(TOOL, 0)
    return run_watched

run('edge', 'edge', 'i += 1', monitor, watch(lambda: pending.edge(10**6)))
run('entry', 'callee', 'def callee', monitor, watch(lambda: pending.caller(10**5)))
run('after', 'after', 'abs(', monitor, watch(lambda: pending.after(10**5)))
`)
	aotCheckOutput(t, out, "edge (", "['while i < n:'])\n", "entry (", "['return n + 1'])\n", "after (", "['s += min(i, 7)'])\n")
	for _, p := range []probeCond{edge, entry, calls} {
		if stopCount(c, p.fn, p.pcs, "after") == 0 || c.kinds[p.fn][aot.StopPendingBreaker] == 0 {
			t.Errorf("%s did not stop for monitoring at %v: %s", c.names[p.fn], p.pcs, kindsOf(c, p.fn))
		}
	}
}

// TestPendingNames checks pending work that changes what a name says while the
// code has loaded what it said: held of pending.py calls same with the result of
// a call of min, after which the handler runs. The call is that of the function
// that was loaded, with the code that it has then, and the next turn of the loop
// loads the names again. shown is how many turns after the handler's an
// exception ends the loop.
func TestPendingNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	fn, pcs := stopPCs(t, "pending", "held", 0, bytecode.OpCall)
	held := probeCond{fn: fn, pcs: pcs}
	for _, tc := range []struct {
		label, action, shown string
		stops                bool
	}{
		{"code", "pending.same.__code__ = bad.__code__", "ZeroDivisionError 0", true},
		{"function", "pending.same = bad", "ZeroDivisionError 1", true},
		{"deleted", "del pending.same", "NameError 1", true},
		{"hidden builtin", "pending.min = bad", "ZeroDivisionError 1", true},
		{"nothing", "real = pending.same; pending.same = bad; pending.same = real", "None", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			where := "pending"
			if tc.stops {
				where = "after"
			}
			signalProbe = map[string][]probeCond{"held": {held.at(where)}}
			probeDeadline = time.Now().Add(2 * time.Minute)
			out, c := kernelCompare(t, pendingPrelude+`
def bad(*args):
    return 1 // 0

real, code = pending.same, pending.same.__code__
xs = [0, 0]
at = 0

def act(frame):
    global at
    at = xs[0]
    if at == 10**5 - 1:
        state['done'] = False # no turn follows
        return
    `+tc.action+`

def call():
    try:
        pending.held(10**5, xs)
    except Exception as e:
        return type(e).__name__, xs[0] - at
    finally:
        pending.same = real
        real.__code__ = code
        vars(pending).pop('min', None)

run('held', 'held', 'same(min(', act, call)
`)
			want := "held None\n"
			if name, turns, ok := strings.Cut(tc.shown, " "); ok {
				want = "held ('" + name + "', " + turns + ")\n"
			}
			aotCheckOutput(t, out, want)
			if stopped := c.kinds[held.fn][aot.StopPendingLocals] != 0; stopped != tc.stops {
				t.Errorf("held stopped for what it holds after pending work: %t, want %t: %s", stopped, tc.stops, kindsOf(c, held.fn))
			}
		})
	}
}

// TestPendingRaise checks pending work that raises, at the entry, a back
// edge and after the call of a builtin: the frame unwinds from the check,
// with the interpreter's traceback.
func TestPendingRaise(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	edge, entry, calls := pendingSites(t)
	oneline := onelineSite()
	fn, pcs := stopPCs(t, "pending", "retry", 0, bytecode.OpCall)
	retry := probeCond{fn: fn, pcs: pcs}
	signalProbe = map[string][]probeCond{
		"edge":    {edge.at("unwind")},
		"entry":   {entry.at("unwind")},
		"after":   {calls.at("unwind")},
		"oneline": {oneline.at("unwind")},
		"retry":   {retry.at("unwind")},
	}
	probeDeadline = time.Now().Add(2 * time.Minute)
	out, c := framedCompare(t, pendingPrelude+`
def boom(frame):
    raise ValueError('pending')

run('edge', 'edge', 'i += 1', boom, lambda: pending.edge(10**6))
run('entry', 'callee', 'def callee', boom, lambda: pending.caller(10**5))
run('after', 'after', 'abs(', boom, lambda: pending.after(10**5))
run('oneline', 'oneline', 'def oneline', boom, lambda: pending.lines(10**5))
# The handler of retry goes on with the loop.
run('retry', 'retry', 'abs(', boom, lambda: pending.retry(10))
`)
	aotCheckOutput(t, out, "retry 4\n",
		"line 13, in edge\n    i += 1\n",
		"line 27, in caller\n    t += callee(i)\n",
		"line 17, in callee\n    def callee(n: int) -> int:\n",
		"line 40, in after\n    s += abs(i - 5)\n",
		"in oneline\n    def oneline(n: int) -> int: return n + 1\n",
		"ValueError: pending\n")
	for _, p := range []probeCond{edge, entry, calls, oneline, retry} {
		if c.unwinds[p.fn] == 0 {
			t.Errorf("%s did not unwind: %v", c.names[p.fn], c)
		}
	}
}

// TestPendingResult checks the pending work at the end of the call of a builtin
// whose result is for a local: the handler finds the old value of the local, also
// in an except clause after it has raised, and the result replaces what the handler
// writes there. The back edge of kept is on the line of the call too, and outside of
// the except clause: the handler leaves that check alone.
func TestPendingResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	site := func(name string) probeCond {
		fn, pcs := stopPCs(t, "pending", name, 0, bytecode.OpCall)
		if name == "kept" {
			pcs = pcs[1:] // not the call of range
		}
		return probeCond{fn: fn, pcs: pcs}
	}
	stored, kept := site("stored"), site("kept")
	signalProbe = map[string][]probeCond{
		"look":   {stored.at("pending")},
		"write":  {stored.at("after")},
		"other":  {stored.at("after")},
		"raise":  {kept.at("unwind")},
		"unwind": {stored.at("unwind")},
	}
	probeDeadline = time.Now().Add(2 * time.Minute)
	out, _ := framedCompare(t, pendingPrelude+`
import dis
seen = set()
def look(frame):
    seen.add(frame.f_locals['k'])
def write(frame):
    look(frame)
    frame.f_locals['k'] = 1000
def boom(frame):
    if dis.opname[frame.f_code.co_code[frame.f_lasti]] != 'CALL':
        state['done'] = False
        return
    look(frame)
    raise ValueError('pending')
def unwind():
    try:
        pending.stored(10**5)
    except ValueError as e:
        tb = e.__traceback__
        while tb.tb_frame.f_code.co_name != 'stored':
            tb = tb.tb_next
        return tb.tb_frame.f_code.co_name, tb.tb_lineno, tb.tb_frame.f_locals['k']

run('look', 'stored', 'abs(', look, lambda: pending.stored(10**5))
run('write', 'stored', 'abs(', write, lambda: pending.stored(10**5))
run('other', 'stored', 'abs(', add('s', 1000), lambda: pending.stored(10**5))
run('raise', 'kept', 'abs(', boom, lambda: pending.kept(10**5))
run('unwind', 'stored', 'abs(', boom, unwind)
print(seen)
`)
	aotCheckOutput(t, out, "look 4999450030\n", "write 4999450030\n", "other 4999451030\n", "raise -1\n", "unwind ('stored', 117, -1)\n", "{-1}\n")
}

// TestPendingCollections checks the work that a collection of Go's leaves
// to the eval breaker, the sweep of stale references in frames
// (_PY_FRAME_SWEEP_BIT): compiled code does it at a back edge and after the
// call of a builtin, and goes on, without a stop. A goroutine runs Go's
// collector over and over during both runs of the program.
func TestPendingCollections(t *testing.T) {
	edge := stopCase{"control", "loop_while", 0, bytecode.OpJumpBackward, "pending"}
	_, _, calls := pendingSites(t)
	signalProbe = map[string][]probeCond{
		"gc": {probeOf(t, edge), calls.at("pending")},
	}
	probeDeadline = time.Now().Add(2 * time.Minute)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
	})
	out, c := kernelCompare(t, `
import _aotprobe, control, pending
while True:
    r = control.loop_while(10**5), pending.after(10**4)
    if _aotprobe.seen('gc', True):
        break
print('gc', r)
`)
	aotCheckOutput(t, out, "gc (333328333350000, 50015002)\n")
	checkStops(t, c, []stopCase{edge})
	for _, name := range []string{"control.loop_while", "pending.after"} {
		if i := funcIndex(name); c.stops[i] != 0 {
			t.Errorf("%s stopped: %s: %v", name, kindsOf(c, i), c)
		}
	}
}
