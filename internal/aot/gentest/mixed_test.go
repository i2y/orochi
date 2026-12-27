package gentest_test

// The tests of the code without frames of the interpreter, which the packages
// mixed and progmixed have (kernelCompare and progCompare run every other
// program with it too).

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/mixed"
	"github.com/i2y/orochi/internal/aot/gentest/progmixed"
)

// forced are the n of the runs whose code stops at one of n tests of a stop,
// where nothing is wrong. The more often it stops, the fewer calls of compiled
// code run on inside others; the rarer it does, the deeper they are.
var forced = []int64{2, 3, 5, 9, 17}

// fewer makes the programs of diffPrelude call each function with fewer
// arguments.
const fewer = `
_arglists = arglists
def arglists(kinds):
    lists = _arglists(kinds)
    return lists[::len(lists) // 40 + 1]
`

// siteStops are the stops at the instructions of the generated code in a run.
type siteStops struct{ stopped, all int }

// addStops adds the stops of c at the sites of its code to seen, by function
// and instruction, and says how many of the sites have one there.
func addStops(seen map[[3]int]bool, c counts, sites func(i int) [][2]int) siteStops {
	var n siteStops
	done := map[[3]int]bool{}
	for i := range c.entries {
		for _, site := range sites(i) {
			pc, after := site[0], 0
			at := c.stopsAt
			if aot.StopKind(site[1]).After() {
				at, after = c.aftersAt, 1
			}
			key := [3]int{i, pc, after}
			if done[key] {
				continue
			}
			done[key] = true
			n.all++
			if at[i][pc] != 0 {
				seen[key] = true
			}
			if seen[key] {
				n.stopped++
			}
		}
	}
	return n
}

// TestForcedStops runs the functions of the corpus with code that stops at
// tests where nothing is wrong. What the interpreter does from there has to
// give the same results, exceptions and tracebacks. (TestDefs, TestObjects,
// TestMethods and TestOperators do this for the modules that it leaves out.)
func TestForcedStops(t *testing.T) {
	mods, reports := pickCorpus(t)
	var prog strings.Builder
	prog.WriteString(diffPrelude + fewer)
	for i, m := range mods {
		if m.Name == gentest.DefsModule || m.Name == gentest.ArgsModule || m.Name == gentest.ObjectsModule || m.Name == gentest.MethodsModule || m.Name == gentest.ClosuresModule || m.Name == gentest.OperatorsModule || m.Name == gentest.GettersModule || m.Name == gentest.DataModule {
			continue
		}
		fmt.Fprintf(&prog, "import %s as mod\n", m.Name)
		for _, fn := range reports[i].Accepted() {
			if fn.QualName == fn.Name {
				fmt.Fprintf(&prog, "run(%q, %s)\n", fn.Name, diffKinds(fn))
			}
		}
	}
	dir := filepath.Join(corpusDirs(t, "geni"), "geni")
	want := runIn(dir, prog.String())
	if !strings.Contains(want, "-- exit status 0\n") {
		t.Fatalf("the program failed:\n%s", want)
	}
	seen := map[[3]int]bool{}
	for _, n := range forced {
		c := compareMixed(t, prog.String(), want, n)
		s := addStops(seen, c, mixed.Sites)
		t.Logf("one of %d: %s; %d of %d sites have stopped", n, c.total(), s.stopped, s.all)
		if n == forced[1] {
			compareUsed(t, c, func() counts { return compareMixed(t, prog.String(), want, n) })
		}
	}
}

// TestForcedProgramStops is TestForcedStops for the program corpus, whose
// functions call those of other modules.
func TestForcedProgramStops(t *testing.T) {
	prog, _ := theProgram(t)
	var driver strings.Builder
	driver.WriteString(diffPrelude + fewer)
	for _, m := range prog.Modules {
		if m.Path == "lzy_bad.py" {
			continue // its import raises
		}
		fmt.Fprintf(&driver, "mod = sys.modules[%q]\n", m.Names[0])
		for _, fn := range m.Report.Accepted() {
			if fn.QualName == fn.Name {
				fmt.Fprintf(&driver, "run(%q, %s)\n", fn.Name, diffKinds(fn))
			}
		}
	}
	dir := filepath.Join(programDirs(t, "progi"), "progi")
	want := runProgram(t, dir, driver.String())
	if !strings.Contains(want, "-- exit status 0\n") {
		t.Fatalf("the program failed:\n%s", want)
	}
	seen := map[[3]int]bool{}
	for _, n := range forced {
		c := compareProgMixed(t, driver.String(), want, n)
		s := addStops(seen, c, progmixed.Sites)
		t.Logf("one of %d: %s; %d of %d sites have stopped", n, c.total(), s.stopped, s.all)
		if n == forced[1] {
			compareUsed(t, c, func() counts { return compareProgMixed(t, driver.String(), want, n) })
		}
	}
}

// framelessRun compares the runs of prog with the interpreted corpus, with the
// one of package compiled and with that of package mixed, and returns the counts
// of the last.
func framelessRun(t *testing.T, prog string) counts {
	t.Helper()
	out, _ := framedCompare(t, prog)
	return compareMixed(t, prog, out, 0)
}

// TestFramelessSignals checks the frames that the interpreter makes for the
// calls of frameless code when a signal comes: the handler sees each call of
// fib that is running, with its argument and at the line and the columns of
// the call that it makes, and an exception that it raises has them in its
// traceback. The interrupted calls go on in the interpreter to the same
// result.
func TestFramelessSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	signalProbe = map[string][]probeCond{"walk": nil, "raise": nil}
	probeDeadline = time.Now().Add(2 * time.Minute)
	c := framelessRun(t, `
import signal
import _aotprobe

LINE = '    return n if n < 2 else fib(n - 1) + fib(n - 2)'
problems = []
deepest = 0

def check(calls):
    # calls are the frames of fib from the outermost one, with the index of
    # the instruction of each: the text of its position is the call of the
    # next one.
    global deepest
    deepest = max(deepest, len(calls))
    for (frame, lasti), (inner, _) in zip(calls, calls[1:]):
        n, m = frame.f_locals['n'], inner.f_locals['n']
        line, end, col, end_col = list(frame.f_code.co_positions())[lasti // 2]
        text = LINE[col:end_col] if line == end == 5 else line
        if text != 'fib(n - %d)' % (n - m):
            problems.append((n, m, text))

raising = False

def handler(sig, frame):
    top = frame is not None and frame.f_code.co_name == 'fib'
    calls = []
    while frame is not None:
        if frame.f_code.co_name == 'fib':
            calls.append((frame, frame.f_lasti))
        frame = frame.f_back
    calls.reverse()
    check(calls)
    if raising and top and len(calls) > 5:
        raise ValueError(len(calls))

signal.signal(signal.SIGWINCH, handler)

def watch(probe):
    global deepest
    deepest = 0
    raised = 0
    _aotprobe.ticker(True)
    try:
        while True:
            try:
                r = aotmod.fib(20)
                if r != 6765:
                    problems.append(r)
            except ValueError as e:
                raised += 1
                tb, calls = e.__traceback__, []
                while tb is not None:
                    if tb.tb_frame.f_code.co_name == 'fib':
                        calls.append((tb.tb_frame, tb.tb_lasti))
                    tb = tb.tb_next
                if len(calls) != e.args[0]:
                    problems.append((len(calls), e.args[0]))
                check(calls)
            if _aotprobe.seen(probe, deepest > 5 and (raised > 20 or not raising)):
                break
    finally:
        _aotprobe.ticker(False)
    print(probe, deepest > 5, raised > 20, problems[:5])

watch('walk')
raising = True
watch('raise')
`)
	if c.kinds[c.index("aotmod.fib")][aot.StopCallRoom] == 0 {
		t.Errorf("fib did not stop for a signal: %v", c)
	}
}

// TestFramelessLoops checks a loop of frameless code whose thread gets signals:
// it stops at a back edge, where the handler finds the locals of the turn that
// ends, and goes on in the interpreter to the same result; an exception of the
// handler has the frame of the loop in its traceback.
func TestFramelessLoops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGWINCH on Windows")
	}
	signalProbe = map[string][]probeCond{"walk": nil, "raise": nil}
	probeDeadline = time.Now().Add(2 * time.Minute)
	c := framelessRun(t, `
import signal
import _aotprobe

problems = []
inside = 0
raising = False

def handler(sig, frame):
    global inside
    if frame is None or frame.f_code.co_name != 'floop':
        return
    f = frame.f_locals
    if 'i' in f:
        inside += 1
        # The signal comes at the back edge, after s += i * 0.5.
        if f['s'] != f['i'] * (f['i'] + 1) / 4 or f['n'] != N or frame.f_lineno not in (10, 11):
            problems.append((dict(f), frame.f_lineno))
        if raising:
            raise ValueError(f['i'])

signal.signal(signal.SIGWINCH, handler)
N = 20000

def watch(probe):
    global inside
    inside = raised = 0
    _aotprobe.ticker(True)
    try:
        while True:
            try:
                r = aotmod.floop(N)
                if r != N * (N - 1) / 4:
                    problems.append(r)
            except ValueError as e:
                raised += 1
                tb = e.__traceback__
                while tb.tb_next is not None and tb.tb_frame.f_code.co_name != 'floop':
                    tb = tb.tb_next
                if tb.tb_frame.f_locals.get('i') != e.args[0] or tb.tb_lineno not in (10, 11):
                    problems.append((dict(tb.tb_frame.f_locals), tb.tb_lineno, e.args[0]))
            if _aotprobe.seen(probe, inside > 20 and (raised > 20 or not raising)):
                break
    finally:
        _aotprobe.ticker(False)
    print(probe, inside > 20, raised > 20, problems[:5])

watch('walk')
raising = True
watch('raise')
`)
	if c.kinds[c.index("aotmod.floop")][aot.StopLoopPending] == 0 {
		t.Errorf("floop did not stop for a signal: %v", c)
	}
}

// TestFramelessThreads checks that threads whose calls run in frameless code
// take turns: a thread that waits for the GIL gets it at a call.
func TestFramelessThreads(t *testing.T) {
	const program = `
import sys, threading

sys.setswitchinterval(1e-5)
results = {}
def work(name):
    results[name] = [aotmod.fib(20 + i % 3) for i in range(12)]
threads = [threading.Thread(target=work, args=('t%d' % i,)) for i in range(3)]
for th in threads:
    th.start()
work('main')
for th in threads:
    th.join()
print(sorted(results.items()))
`
	var c counts
	for range 5 {
		c = framelessRun(t, program)
		if c.kinds[c.index("aotmod.fib")][aot.StopCallRoom] != 0 {
			return
		}
	}
	t.Errorf("fib did not stop for a thread that waits: %v", c)
}

// TestFramelessEntries checks which code runs frameless: calls inside a
// function without a loop, a recursion among functions, and the calls of
// framed loops.
func TestFramelessEntries(t *testing.T) {
	c := framelessRun(t, `
import calls
print(aotmod.fib(15), calls.rec_even(9), calls.loop_calls(10))
`)
	for name, want := range map[string]int64{
		"aotmod.fib":       1973,
		"calls.rec_even":   5,
		"calls.rec_odd":    5,
		"calls.sq":         20,
		"calls.norm":       10,
		"calls.twice":      10,
		"calls.rec_sum":    0,
		"calls.loop_calls": 1,
	} {
		if got := c.entries[c.index(name)]; got != want {
			t.Errorf("%s ran %d times, want %d", name, got, want)
		}
	}
	for i, n := range c.stops {
		if n != 0 {
			t.Errorf("%s stopped %d times", c.names[i], n)
		}
	}
}
