// Tests of the _tracemalloc module, which does not trace: what works
// without tracing is compared with CPython 3.15.

package vm

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

func TestTracemallocModule(t *testing.T) {
	checkSameAsCPython(t, `
import _tracemalloc, tracemalloc, gc, sys
print(_tracemalloc.__doc__, sorted(n for n in dir(_tracemalloc) if n not in ('__file__',)))
for n in 'is_tracing clear_traces _get_traces _get_object_traceback start stop get_traceback_limit get_tracemalloc_memory get_traced_memory reset_peak'.split():
    f = getattr(_tracemalloc, n)
    print(f, f.__doc__, f.__text_signature__)
def t(f, *a, **k):
    try: r = f(*a, **k)
    except BaseException as e: print(type(e).__name__, e)
    else: print(repr(r))
for n in 'is_tracing clear_traces _get_traces stop get_traceback_limit get_tracemalloc_memory get_traced_memory reset_peak'.split():
    f = getattr(_tracemalloc, n)
    t(f); t(f, 1); t(f, x=1)
t(_tracemalloc._get_object_traceback, []); t(_tracemalloc._get_object_traceback); t(_tracemalloc._get_object_traceback, 1, 2)
t(tracemalloc.get_object_traceback, object())
t(tracemalloc.take_snapshot)
for a in (0,), (-1,), (65536,), (2**30,), (2**31,), (10**30,), ('1',), (1.5,), (None,), (1, 2):
    t(tracemalloc.start, *a)
t(tracemalloc.start, nframe=1)
print(tracemalloc.is_tracing(), tracemalloc.get_traceback_limit())
`)
}

// TestTracemallocSnapshot uses the snapshots, which are Python code over
// lists of traces, with traces made by hand.
func TestTracemallocSnapshot(t *testing.T) {
	checkSameAsCPython(t, `
import tracemalloc as tm, os, tempfile
def snap(*sizes):
    return tm.Snapshot([(0, s, (('a.py', i % 3 + 1), ('b.py', 4)), 3) for i, s in enumerate(sizes)] + [(1, 7, (('<unknown>', 0),), 1)], 2)
a, b = snap(10, 20, 3000, 5), snap(10, 25, 3000, 5, 70, 90000)
for key in 'lineno', 'filename', 'traceback':
    for s in b.statistics(key): print(key, s)
    for s in b.compare_to(a, key): print(key, s)
for s in b.statistics('lineno', cumulative=True): print(s)
f = b.filter_traces([tm.Filter(True, 'a.py', 1), tm.DomainFilter(False, 1)])
print(len(f.traces), f.traces[0], f.traces[0].traceback.format())
with tempfile.TemporaryDirectory() as d:
    b.dump(os.path.join(d, 's')); c = tm.Snapshot.load(os.path.join(d, 's'))
print(c.traces == b.traces, c.traceback_limit)
`)
}

// TestTracemallocStart checks the error of start(), which CPython does not
// have, and that nothing is traced after it.
func TestTracemallocStart(t *testing.T) {
	const src = `
import tracemalloc
for a in (), (1,), (65535,):
    try: tracemalloc.start(*a)
    except RuntimeError as e: print(type(e).__name__, e)
print(tracemalloc.is_tracing(), tracemalloc.get_traceback_limit(), tracemalloc.get_traced_memory())
`
	const line = "NotImplementedError " + tracemalloc_not_supported + "\n"
	if out, errOut, status := runOrochi(src); out != strings.Repeat(line, 3)+"False 1 (0, 0)\n" || errOut != "" || status != 0 {
		t.Errorf("got %q, %q, status %d", out, errOut, status)
	}
}

// TestTracemallocOptions compares the errors of -X tracemalloc and
// PYTHONTRACEMALLOC with CPython's, and checks the line that a valid number
// prints.
func TestTracemallocOptions(t *testing.T) {
	const src = "import sys, tracemalloc; print(tracemalloc.is_tracing(), sys._xoptions)"
	args := func(opts ...string) []string { return append(opts, "-c", src) }
	firstLines := func(r pymainResult) string {
		// the lines after the exception are the dump of the threads
		head, _, _ := strings.Cut(r.stderr, "\n\n")
		return head
	}
	for _, c := range []struct {
		args []string
		env  string
	}{
		{args("-X", "tracemalloc=0"), ""},
		{args("-X", "tracemalloc=-1"), ""},
		{args("-X", "tracemalloc=x"), ""},
		{args("-X", "tracemalloc="), ""},
		{args("-X", "tracemalloc=65536"), ""},
		{args("-X", "tracemalloc=1073741824"), ""},
		{args(), "PYTHONTRACEMALLOC=0"},
		{args(), "PYTHONTRACEMALLOC=-1"},
		{args(), "PYTHONTRACEMALLOC=y"},
		{args(), "PYTHONTRACEMALLOC=65536"},
		{args("-E"), "PYTHONTRACEMALLOC=1"},
		{args("-X", "tracemalloc=0"), "PYTHONTRACEMALLOC=5"},
	} {
		env := cpytest.Env()
		if c.env != "" {
			env = append(env, c.env)
		}
		want := runPymainCPython(t, cpython(t), "orochi", c.args, "", env)
		got := runPymainOrochi(c.args, "", env)
		if got.stdout != want.stdout || got.status != want.status || firstLines(got) != firstLines(want) {
			t.Errorf("%q %s: got %+v, want %+v", c.args, c.env, got, want)
		}
	}
	const notice = "orochi: -X tracemalloc and PYTHONTRACEMALLOC have no effect: " + tracemalloc_not_supported + "\n"
	for _, c := range []struct {
		args []string
		env  string
		want string
	}{
		{args("-X", "tracemalloc"), "", "False {'tracemalloc': True}\n"},
		{args("-X", "tracemalloc=65535"), "", "False {'tracemalloc': '65535'}\n"},
		{args(), "PYTHONTRACEMALLOC=3", "False {}\n"},
	} {
		env := cpytest.Env()
		if c.env != "" {
			env = append(env, c.env)
		}
		got := runPymainOrochi(c.args, "", env)
		if got.stdout != c.want || got.stderr != notice || got.status != 0 {
			t.Errorf("%q %s: got %+v", c.args, c.env, got)
		}
	}
}

// TestTracemallocSubinterpreter checks that an interpreter with its own GIL
// cannot import the module, as C's single-phase module cannot be.
func TestTracemallocSubinterpreter(t *testing.T) {
	checkSameAsCPython(t, `
import concurrent.interpreters as ci
i = ci.create()
try: i.exec('import _tracemalloc')
except ci.ExecutionFailed as e: print(str(e).splitlines()[0])
i.exec('import warnings; warnings.warn("x", ResourceWarning, source=[])')
i.close()
`)
}
