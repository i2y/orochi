package gentest_test

import (
	"runtime"
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/bytecode"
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
// has it, or by the unwinding of the frame after a callee's error.
type stopCase struct {
	module, name string
	kind         aot.StopKind
	op           bytecode.Op
	where        string // "before", "after" or "unwind"
}

// checkStops fails the test unless each case stopped.
func checkStops(t *testing.T, c counts, cases []stopCase) {
	t.Helper()
	for _, sc := range cases {
		fn, pcs := stopPCs(t, sc.module, sc.name, sc.kind, sc.op)
		var n int64
		for _, pc := range pcs {
			switch sc.where {
			case "before":
				n += c.stopsAt[fn][pc]
			case "after":
				n += c.aftersAt[fn][pc]
			}
		}
		if sc.where == "unwind" {
			n = c.unwinds[fn]
		}
		if n == 0 {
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
show('callee raised', lambda: calls.inv_plus(1))
show('callee result', lambda: calls.rec_fact(25))
show('callee result, a temporary live', lambda: calls.live_across(25))
`)
	aotCheckOutput(t, out, "maybe raises UnboundLocalError", "callee result int 15511210043330985984000000\n",
		"callee result, a temporary live int 15511210043330985984000050\n",
		"long range int 3\n", "pow complex complex ")
	checkStops(t, c, []stopCase{
		{"control", "maybe", aot.StopUnbound, 0, "before"},
		{"control", "unbound", aot.StopUnbound, 0, "before"},
		{"ops", "add_ii", aot.StopIntOverflow, 0, "before"},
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

// TestStopsSignals checks the stops of signals: at a loop's back edge,
// after the call of a builtin or a math function (the pending check of
// CALL), and after a call of compiled code during which a signal handler
// wrote the caller's locals through f_locals.
func TestStopsSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no setitimer on Windows")
	}
	out, c := kernelCompare(t, `
import signal, traceback
import stops

got = []
def handler(sig, frame):
    if frame.f_code.co_name == 'spin' and frame.f_back.f_code.co_name.startswith('watched'):
        frame.f_back.f_locals['k'] = VALUE
        # The caller's line is the call's.
        got.append((frame.f_back.f_code.co_name, frame.f_back.f_lineno,
                    traceback.format_stack(frame.f_back)[-1]))
signal.signal(signal.SIGALRM, handler)

def run(label, call):
    del got[:]
    signal.setitimer(signal.ITIMER_REAL, 0.0005, 0.0005)
    try:
        while not got:
            try:
                r = call()
            except Exception as e:
                r = '%s: %s' % (type(e).__name__, e)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
    print(label, got[:1], r)

VALUE = 5
run('watched', lambda: stops.watched(10**6))
run('watched_maybe', lambda: stops.watched_maybe(10**6, True))
VALUE = 'five'
run('watched', lambda: stops.watched(10**6))
run('watched_maybe', lambda: stops.watched_maybe(10**6, False))
VALUE = 2**70
run('watched', lambda: stops.watched(10**6))

ticks = []
def tick(sig, frame):
    ticks.append(1)
signal.signal(signal.SIGALRM, tick)
signal.setitimer(signal.ITIMER_REAL, 0.0005, 0.0005)
while len(ticks) < 100:
    r = stops.pending(1000)
signal.setitimer(signal.ITIMER_REAL, 0)
print(r)
`)
	call := `File "<dir>/stops.py", line 35, in watched\n    r = spin(n)\n'`
	aotCheckOutput(t, out, "watched [('watched', 35, '  "+call+")] 7\n",
		"watched_maybe [('watched_maybe', 42, '  File \"<dir>/stops.py\", line 42, in watched_maybe\\n    r = spin(n)\\n')] 5\n",
		"watched [('watched', 35, '  "+call+")] TypeError: unsupported operand type(s) for +: 'int' and 'str'\n",
		"watched [('watched', 35, '  "+call+")] 1180591620717411303426\n")
	checkStops(t, c, []stopCase{
		{"stops", "spin", aot.StopBreaker, 0, "before"},
		{"stops", "watched", aot.StopCallLocals, 0, "after"},
		{"stops", "watched_maybe", aot.StopCallLocals, 0, "after"},
		{"stops", "pending", aot.StopBreaker, 0, "before"},
	})
	// Some signals came during the calls of the builtins and of math.sin.
	fn := funcIndex("stops.pending")
	var after int64
	for _, n := range c.aftersAt[fn] {
		after += n
	}
	if after == 0 {
		t.Errorf("no signal was handled after a call of a builtin in stops.pending: %v", c)
	}
}

// TestStopsThreads checks the stop of a compiled loop at its back edge when
// another thread asks for the GIL: the threads run in turn, with the
// interpreter's results.
func TestStopsThreads(t *testing.T) {
	_, c := kernelCompare(t, `
import sys, threading
import control

sys.setswitchinterval(1e-5)
results = {}
def work(name, n):
    results[name] = (control.loop_while(n), control.collatz(n))
threads = [threading.Thread(target=work, args=('t%d' % i, 200000 + i)) for i in range(3)]
for th in threads:
    th.start()
work('main', 300000)
for th in threads:
    th.join()
print(sorted(results.items()))
`)
	checkStops(t, c, []stopCase{
		{"control", "loop_while", aot.StopBreaker, 0, "before"},
	})
}
