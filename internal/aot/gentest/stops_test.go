package gentest_test

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest/compiled"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/vm"
)

// stopPCs returns the index of the compiled function module.name and the
// instructions of it whose stops have kind, or that are op when op is not
// zero.
func stopPCs(t *testing.T, module, name string, kind aot.StopKind, op bytecode.Op) (fn int, pcs []int) {
	t.Helper()
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != module {
			continue
		}
		v := reports[i].Verdict(name)
		if v == nil || v.Func == nil {
			t.Fatalf("%s.%s is not compiled", module, name)
		}
		for pc, in := range v.Func.Instrs {
			if in.Reachable && (op != 0 && v.Func.Code.Instrs[pc].Op == op || op == 0 && slices.Contains(in.Stops, kind)) {
				pcs = append(pcs, pc)
			}
		}
		if len(pcs) == 0 {
			t.Fatalf("%s.%s has no stop %s (%s)", module, name, kind, op)
		}
		return funcIndex(module + "." + name), pcs
	}
	t.Fatalf("no module %s", module)
	return 0, nil
}

// stopCase is a stop that a call of a compiled function makes: before an
// instruction that has the stop's kind (or that is op), after a call that
// has it or after pending work done there, or by the unwinding of the frame
// after an error; or, where is "pending", pending work that the compiled
// code did at the check of the eval breaker of such an instruction, and
// went on.
type stopCase struct {
	module, name string
	kind         aot.StopKind
	op           bytecode.Op
	where        string // "before", "after", "unwind" or "pending"
}

// stopCount returns the count of where of the compiled function fn at the
// instructions pcs from c: its stops before them or after them, its
// unwinds, or the pending work that it did there.
func stopCount(c counts, fn int, pcs []int, where string) int64 {
	if where == "unwind" {
		return c.unwinds[fn]
	}
	var n int64
	for _, pc := range pcs {
		switch where {
		case "before":
			n += c.stopsAt[fn][pc]
		case "after":
			n += c.aftersAt[fn][pc]
		case "pending":
			n += c.pendingAt[fn][pc]
		}
	}
	return n
}

// checkStops fails the test unless each case stopped, or did the pending
// work.
func checkStops(t *testing.T, c counts, cases []stopCase) {
	t.Helper()
	for _, sc := range cases {
		fn, pcs := stopPCs(t, sc.module, sc.name, sc.kind, sc.op)
		if stopCount(c, fn, pcs, sc.where) == 0 {
			t.Errorf("%s.%s did not stop (%s, %s) at %v: %v", sc.module, sc.name, sc.kind, sc.where, pcs, c)
		}
	}
}

// TestStops checks a stop of each kind that the arguments of a call
// decide: the interpreter goes on from the instruction, with the
// interpreter's result or exception.
func TestStops(t *testing.T) {
	out, c := kernelCompare(t, `
import traceback
import blt, calls, control, mathfns, ops

M = 2**63 - 1
m = -2**63

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, repr(r))

show('maybe', lambda: control.maybe(1, False))
show('maybe set', lambda: control.maybe(1, True))
show('unbound', lambda: control.unbound(1))
show('add', lambda: ops.add_ii(M, 1))
show('mod', lambda: ops.mod_ii(1, 0))
show('lshift', lambda: ops.lshift_ii(1, -1))
show('pow', lambda: ops.pow_ii(2, -1))
show('pow complex', lambda: ops.pow_ff(-8.0, 1 / 3))
show('pow zero', lambda: ops.pow_ff(0.0, -1.0))
show('pow overflow', lambda: ops.pow_ff(10.0, 400.0))
show('int', lambda: blt.int_f(1e300))
show('int nan', lambda: blt.int_f(float('nan')))
show('floor', lambda: mathfns.m_floor(-1e300))
show('sqrt', lambda: mathfns.m_sqrt(-1.0))
show('exp', lambda: mathfns.m_exp(1000.0))
show('range step', lambda: control.loop_range3(0, 10, 0))
show('long range', lambda: control.loop_long(m, M))
show('wide divide', lambda: ops.truediv_ii(2**53 + 1, 3))
for a in 0, 1, 7, 101, 2**63 - 1, -101, -2**63, True:
    show(f'folded {a}', lambda: ops.consts_wide(a))
    show(f'folded caller {a}', lambda: ops.consts_caller(a))
for n in 0, 1, 2, 40:
    show(f'folded loop {n}', lambda: ops.consts_loop(n))
show('callee raised', lambda: calls.inv_plus(1))
show('callee result', lambda: calls.rec_fact(25))
show('callee result, a temporary live', lambda: calls.live_across(25))
`)
	aotCheckOutput(t, out, "maybe raises UnboundLocalError", "callee result int 15511210043330985984000000\n",
		"callee result, a temporary live int 15511210043330985984000050\n",
		"long range int 3\n", "pow complex complex ")
	checkStops(t, c, []stopCase{
		{"control", "maybe", aot.StopUnbound, 0, "before"},
		// The read of the unbound local is where the path begins that only
		// raises.
		{"control", "unbound", aot.StopRaise, 0, "before"},
		{"ops", "add_ii", aot.StopIntOverflow, 0, "before"},
		{"ops", "consts_wide", aot.StopIntOverflow, bytecode.OpLoadConst, "before"},
		{"ops", "consts_loop", aot.StopIntOverflow, bytecode.OpLoadConst, "before"},
		{"ops", "mod_ii", aot.StopZeroDivisor, 0, "before"},
		{"ops", "lshift_ii", aot.StopNegativeShift, 0, "before"},
		{"ops", "pow_ii", aot.StopNegativeExponent, 0, "before"},
		{"ops", "pow_ff", aot.StopFloatPow, 0, "before"},
		{"blt", "int_f", aot.StopIntConversion, 0, "before"},
		{"mathfns", "m_floor", aot.StopIntConversion, 0, "before"},
		{"mathfns", "m_sqrt", aot.StopMathError, 0, "before"},
		{"mathfns", "m_exp", aot.StopMathError, 0, "before"},
		{"control", "loop_range3", aot.StopRangeZeroStep, 0, "before"},
		{"control", "loop_long", aot.StopLongRange, 0, "before"},
		{"ops", "truediv_ii", aot.StopWideDivide, 0, "before"},
		{"calls", "inv_plus", aot.StopCallError, 0, "unwind"},
		{"calls", "rec_fact", aot.StopCallResult, 0, "after"},
		{"calls", "live_across", aot.StopCallResult, 0, "after"},
	})
}

// TestStopsGlobals checks the stops of globals and attributes of math that
// change under compiled code, and of callees that are replaced.
func TestStopsGlobals(t *testing.T) {
	out, c := kernelCompare(t, `
import math, types
import calls, stops

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, 'raises', type(e).__name__, e)
    else:
        print(label, type(r).__name__, repr(r))

show('inner', lambda: stops.inner(4))
real_hook = stops.hook
stops.hook = lambda a: a * 100
show('hook replaced', lambda: stops.inner(4))
stops.hook = calls.twice
show('hook is another compiled function', lambda: stops.inner(4))
del stops.hook
show('hook deleted', lambda: stops.inner(4))
stops.hook = real_hook
show('hook restored', lambda: stops.inner(4))
saved = real_hook.__code__
real_hook.__code__ = calls.twice.__code__
show('hook code replaced', lambda: stops.inner(4))
real_hook.__code__ = saved
show('hook code restored', lambda: stops.inner(4))

show('root', lambda: stops.root(4.0))
class FakeMath:
    @staticmethod
    def sqrt(x):
        return -x
    @staticmethod
    def floor(x):
        return 0
stops.math = FakeMath
show('math is a class', lambda: stops.root(4.0))
fake = types.ModuleType('math')
fake.sqrt = math.sqrt
fake.floor = lambda x: 100
stops.math = fake
show('math is another module', lambda: stops.root(4.0))
stops.math = math
real_sqrt = math.sqrt
del math.sqrt
show('math.sqrt deleted', lambda: stops.root(4.0))
math.sqrt = real_sqrt
show('math restored', lambda: stops.root(4.0))
`)
	aotCheckOutput(t, out, "hook replaced int 1200\n", "hook deleted raises NameError name 'hook' is not defined\n",
		"math is a class float -4.0\n", "math is another module float 102.0\n",
		"math.sqrt deleted raises AttributeError module 'math' has no attribute 'sqrt'\n", "math restored float 6.0\n")
	checkStops(t, c, []stopCase{
		{"stops", "inner", aot.StopCallee, 0, "before"},
		{"stops", "inner", aot.StopGlobal, 0, "before"},
		{"stops", "root", aot.StopMathAttr, 0, "before"},
		// The other module's floor, a lambda, is not math.floor: the
		// call stops before it.
		{"stops", "root", 0, bytecode.OpCall, "before"},
	})
}

// TestStopsMonitoring checks the stop after a call during which a callee
// turned monitoring on: the compiled caller goes on in the interpreter,
// with the events of monitoring.
func TestStopsMonitoring(t *testing.T) {
	out, c := kernelCompare(t, `
import sys
import stops

mon = sys.monitoring
TOOL = 3
mon.use_tool_id(TOOL, 'gentest')
E = mon.events
evs = []
def callback(label):
    def f(code, *args):
        evs.append((label, code.co_name, args[0]))
    return f
ALL = 0
for label, event in (('PY_START', E.PY_START), ('PY_RETURN', E.PY_RETURN), ('LINE', E.LINE)):
    mon.register_callback(TOOL, event, callback(label))
    ALL |= event

real_hook = stops.hook
def turn_on(a):
    mon.set_events(TOOL, ALL)
    return a + 1
stops.hook = turn_on
print(stops.outer(5))
mon.set_events(TOOL, 0)
stops.hook = real_hook
print(stops.outer(5))
for e in evs:
    print(e)
mon.free_tool_id(TOOL)
`)
	aotCheckOutput(t, out, "17\n17\n", "('PY_RETURN', 'inner',", "('PY_RETURN', 'outer',")
	checkStops(t, c, []stopCase{
		{"stops", "outer", aot.StopCallBreaker, 0, "after"},
		{"stops", "inner", aot.StopCallee, 0, "before"},
	})
}

// TestStopsSignals checks the signals of compiled loops: compiled code
// handles them itself at a loop's back edge and after the call of a
// builtin or a math function (the pending check of CALL), and goes on, and
// it stops after a call of compiled code during which a signal handler
// wrote the caller's locals through f_locals.
//
// Where a signal is handled is a race with the code that runs when it
// comes. stops.pending checks the eval breaker after each call of a
// builtin and at its back edge, and the back edge sees a signal only when
// it comes after the last call of an iteration; stops.watched stops after
// its call of spin only when the signal comes during spin, at spin's entry,
// its call of range or its loop, not before the call. So each loop of the
// program goes on until the counts show what it is for (_aotprobe.seen) as
// well as its own end: spin's handling of a signal for the runs whose new k
// has k's type (compiled watched reads it back and does not stop), the
// stop after the call for those whose new k has another type, and the
// handling of both checks of stops.pending. Not a number of signals: a
// deadline ends the loops, and then the test fails on the counts. The
// interpreted run ends each loop as it did: after a signal in spin, or
// after 100 signals in the loop of stops.pending.
func TestStopsSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	spinFn := funcIndex("stops.spin")
	var spinPCs []int
	for pc := range compiled.Snapshot()[spinFn].PendingAt {
		spinPCs = append(spinPCs, pc)
	}
	spin := probeCond{fn: spinFn, pcs: spinPCs, where: "pending"}
	watched := stopCase{"stops", "watched", aot.StopCallLocals, 0, "after"}
	watchedMaybe := stopCase{"stops", "watched_maybe", aot.StopCallLocals, 0, "after"}
	pendEdge := stopCase{"stops", "pending", 0, bytecode.OpJumpBackward, "pending"}
	pendCall := stopCase{"stops", "pending", 0, bytecode.OpCall, "pending"}
	signalProbe = map[string][]probeCond{
		"spin":          {spin},
		"watched":       {probeOf(t, watched)},
		"watched_maybe": {probeOf(t, watchedMaybe)},
		"pending":       {probeOf(t, pendEdge), probeOf(t, pendCall)},
	}
	probeDeadline = time.Now().Add(2 * time.Minute)
	out, c := kernelCompare(t, `
import signal, traceback
import _aotprobe, stops

got = []
def handler(sig, frame):
    if frame.f_code.co_name == 'spin' and frame.f_back.f_code.co_name.startswith('watched'):
        frame.f_back.f_locals['k'] = VALUE
        # The caller's line is the call's.
        got.append((frame.f_back.f_code.co_name, frame.f_back.f_lineno,
                    traceback.format_stack(frame.f_back)[-1]))
signal.signal(signal.SIGWINCH, handler)

def run(label, probe, call):
    del got[:]
    _aotprobe.ticker(True)
    try:
        while True:
            try:
                r = call()
            except Exception as e:
                r = '%s: %s' % (type(e).__name__, e)
            if _aotprobe.seen(probe, bool(got)):
                break
    finally:
        _aotprobe.ticker(False)
    print(label, got[:1], r)

VALUE = 5
run('watched', 'spin', lambda: stops.watched(10**6))
run('watched_maybe', 'spin', lambda: stops.watched_maybe(10**6, True))
VALUE = 'five'
run('watched', 'watched', lambda: stops.watched(10**6))
run('watched_maybe', 'watched_maybe', lambda: stops.watched_maybe(10**6, False))
VALUE = 2**70
run('watched', 'watched', lambda: stops.watched(10**6))

ticks = []
def tick(sig, frame):
    ticks.append(1)
signal.signal(signal.SIGWINCH, tick)
_aotprobe.ticker(True)
r = stops.pending(1000)
while not _aotprobe.seen('pending', len(ticks) >= 100):
    r = stops.pending(1000)
_aotprobe.ticker(False)
print(r)
`)
	call := `File "<dir>/stops.py", line 35, in watched\n    r = spin(n)\n'`
	aotCheckOutput(t, out, "watched [('watched', 35, '  "+call+")] 7\n",
		"watched_maybe [('watched_maybe', 42, '  File \"<dir>/stops.py\", line 42, in watched_maybe\\n    r = spin(n)\\n')] 5\n",
		"watched [('watched', 35, '  "+call+")] TypeError: unsupported operand type(s) for +: 'int' and 'str'\n",
		"watched [('watched', 35, '  "+call+")] 1180591620717411303426\n")
	checkStops(t, c, []stopCase{watched, watchedMaybe, pendEdge, pendCall})
	if stopCount(c, spinFn, spinPCs, "pending") == 0 || c.stops[spinFn] != 0 {
		t.Errorf("stops.spin handled no signal, or stopped: %s: %v", kindsOf(c, spinFn), c)
	}
}

// entryProbeResult is what one probe of TestKernelEntries measured: the
// count of its last attempt and whether one attempt had the full count.
type entryProbeResult struct {
	attempts int64
	count    int64
	ok       bool
}

// entryProbes are the measurements of the entry probes, keyed by the probe's
// name. The probes record nothing in the interpreted run of kernelCompare.
var entryProbes = map[string]*entryProbeResult{}

// resetEntryProbes discards the measurements of an earlier run.
func resetEntryProbes() { entryProbes = map[string]*entryProbeResult{} }

// probeEntries is _aotprobe.entries(name): the entry count of the compiled
// function module.qualname, or 0 in the interpreted run of kernelCompare.
func probeEntries(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 1 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "entries(name)")
		return vm.NULL
	}
	if !compiledRun.Load() {
		return vm.PyLong_FromLong(0)
	}
	name, _ := vm.PyUnicode_AsGoString(args[0])
	return vm.PyLong_FromLong(compiled.Entries(funcIndex(name)))
}

// probeEntryDone is _aotprobe.entry_done(name, count, want), the end of one
// attempt of a loop of TestKernelEntries. In the compiled run it records the
// attempt's count and reports whether it is want, or whether the deadline
// passed; in the interpreted run it ends the loop after its one attempt.
func probeEntryDone(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 3 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "entry_done(name, count, want)")
		return vm.NULL
	}
	if !compiledRun.Load() {
		return vm.Py_True
	}
	name, _ := vm.PyUnicode_AsGoString(args[0])
	count := vm.PyLong_AsLong(ts, args[1])
	want := vm.PyLong_AsLong(ts, args[2])
	if vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}
	r := entryProbes[name]
	if r == nil {
		r = &entryProbeResult{}
		entryProbes[name] = r
	}
	r.attempts++
	r.count = count
	if count == want {
		r.ok = true
	}
	return vm.PyBool_FromLong(r.ok || time.Now().After(probeDeadline))
}

// probeEntryZero is _aotprobe.entry_zero(name, count): it records the count
// of the one exact attempt of TestKernelEntries. It ends no loop, since the
// exact checks are not retried.
func probeEntryZero(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "entry_zero(name, count)")
		return vm.NULL
	}
	if !compiledRun.Load() {
		return vm.Py_True
	}
	name, _ := vm.PyUnicode_AsGoString(args[0])
	count := vm.PyLong_AsLong(ts, args[1])
	if vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}
	r := entryProbes[name]
	if r == nil {
		r = &entryProbeResult{}
		entryProbes[name] = r
	}
	r.attempts++
	r.count = count
	r.ok = count == 0
	return vm.Py_True
}

// probeCond is a stop that _aotprobe.seen waits for: one at an instruction
// pcs of the compiled function fn, as where of a stopCase has it (a stop
// before the instruction or after it, an unwinding, or pending work done
// there).
type probeCond struct {
	fn    int
	pcs   []int
	where string
}

// probeOf returns the probeCond of the stopCase sc of a test, the one that
// checkStops checks.
func probeOf(t *testing.T, sc stopCase) probeCond {
	fn, pcs := stopPCs(t, sc.module, sc.name, sc.kind, sc.op)
	return probeCond{fn: fn, pcs: pcs, where: sc.where}
}

// signalProbe holds, for each name that the program of TestStopsSignals or
// of a TestPending test gives _aotprobe.seen, the stops that end its loop
// in the compiled run; probeDeadline is when every loop ends anyway.
var (
	signalProbe   map[string][]probeCond
	probeDeadline time.Time
)

// probeSeen is _aotprobe.seen(name, done): in the interpreted run of
// kernelCompare, done (the program's own end of the loop); in the compiled
// run, done and whether the counts have each stop of signalProbe[name]; in
// both, true once the deadline passed.
func probeSeen(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "seen(name, done)")
		return vm.NULL
	}
	name, _ := vm.PyUnicode_AsGoString(args[0])
	conds, ok := signalProbe[name]
	if !ok {
		vm.PyErr_SetString(ts, vm.PyExc_KeyError, name)
		return vm.NULL
	}
	done := vm.PyObject_IsTrue(ts, args[1])
	if done < 0 {
		return vm.NULL
	}
	if time.Now().After(probeDeadline) {
		return vm.Py_True
	}
	if !compiledRun.Load() || done == 0 {
		return vm.PyBool_FromLong(done == 1)
	}
	all := true
	for _, p := range conds {
		var n int64
		if p.where == "unwind" {
			n = compiled.Unwinds(p.fn)
		}
		for _, pc := range p.pcs {
			before, after := compiled.At(p.fn, pc)
			switch p.where {
			case "before":
				n += before
			case "after":
				n += after
			case "pending":
				n += compiled.PendingAt(p.fn, pc)
			}
		}
		all = all && n > 0
	}
	return vm.PyBool_FromLong(all)
}

// ticker is the goroutine of _aotprobe.ticker while it sends signals: stop
// ends it, and done is closed once it has ended.
var ticker struct {
	stop, done chan struct{}
}

// probeTicker is _aotprobe.ticker(on): it stops the signals that it sent,
// returning once no more is sent, and with on starts sending the process
// SIGWINCH every half millisecond, as an interval timer sends SIGALRM. On a
// loaded machine a thread of Go's can take a signal late: after a program
// changed its handler, or after its end, when the interpreter's
// finalization gave the signal its default action back. A C program has
// one thread, which takes the signal when it is sent. SIGWINCH is ignored
// by default, where SIGALRM ends the process, and the programs' handlers
// do nothing with a signal that comes late.
func probeTicker(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 1 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "ticker(on)")
		return vm.NULL
	}
	on := vm.PyObject_IsTrue(ts, args[0])
	if on < 0 {
		return vm.NULL
	}
	if ticker.stop != nil {
		close(ticker.stop)
		<-ticker.done
		ticker.stop, ticker.done = nil, nil
	}
	if on == 1 {
		stop, done := make(chan struct{}), make(chan struct{})
		ticker.stop, ticker.done = stop, done
		go func() {
			defer close(done)
			tick := time.NewTicker(500 * time.Microsecond)
			defer tick.Stop()
			for {
				select {
				case <-stop:
					return
				case <-tick.C:
					sendTick()
				}
			}
		}()
	}
	return vm.Py_True
}

func init() {
	def := &vm.PyModuleDef{
		MName: "_aotprobe",
		MMethods: []vm.PyMethodDef{
			{MlName: "seen", MlMeth: probeSeen, MlFlags: vm.METH_FASTCALL},
			{MlName: "ticker", MlMeth: probeTicker, MlFlags: vm.METH_FASTCALL},
			{MlName: "entries", MlMeth: probeEntries, MlFlags: vm.METH_FASTCALL},
			{MlName: "entry_done", MlMeth: probeEntryDone, MlFlags: vm.METH_FASTCALL},
			{MlName: "entry_zero", MlMeth: probeEntryZero, MlFlags: vm.METH_FASTCALL},
		},
	}
	vm.PyImport_AppendInittab("_aotprobe", func(ts *vm.ThreadState) vm.Value {
		return vm.PyModule_FromDef(ts, def)
	})
}

// TestStopsThreads checks a compiled loop's back edge when another thread
// asks for the GIL: the loop drops the GIL there, as the interpreter's
// does, the threads run in turn, with the interpreter's results, and the
// loop goes on. A thread asks for the GIL when it has waited the
// switch interval for it. On Linux, Go waits for a timer of less than a
// millisecond in epoll, whose timeout counts milliseconds, so that the wait
// can last a millisecond, seven times as long as a compiled call of
// loop_while(200000) on an Apple M4 Max. Each thread calls it 20 times, so
// that the requests come while compiled loops run. On a busy machine none may
// come then, so the program runs again, up to five times.
func TestStopsThreads(t *testing.T) {
	const program = `
import sys, threading
import control

sys.setswitchinterval(1e-5)
results = {}
def work(name, n):
    for _ in range(20):
        r = control.loop_while(n)
    results[name] = (r, control.collatz(n))
threads = [threading.Thread(target=work, args=('t%d' % i, 200000 + i)) for i in range(3)]
for th in threads:
    th.start()
work('main', 300000)
for th in threads:
    th.join()
print(sorted(results.items()))
`
	fn, pcs := stopPCs(t, "control", "loop_while", 0, bytecode.OpJumpBackward)
	_, c := kernelCompare(t, program)
	for try := 1; try < 5 && stopCount(c, fn, pcs, "pending") == 0; try++ {
		_, c = kernelCompare(t, program)
	}
	// The compiled loops drop the GIL themselves, at their back edges,
	// and go on.
	checkStops(t, c, []stopCase{
		{"control", "loop_while", 0, bytecode.OpJumpBackward, "pending"},
	})
	if i := funcIndex("control.loop_while"); c.stops[i] != 0 {
		t.Errorf("control.loop_while stopped: %s: %v", kindsOf(c, i), c)
	}
}
