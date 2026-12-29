// Tests of the _lsprof module and of profiling.tracing (cProfile) over it,
// against CPython 3.15. The times are not compared, except those of external
// timers, which are exact.

package vm

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// profileStatsProbe defines show, which prints the entries of a profiler in
// the order of their names (getstats gives them in the order of addresses).
const profileStatsProbe = `
import _lsprof, cProfile, sys
def lab(c):
    return c if isinstance(c, str) else f'{c.co_firstlineno}:{c.co_qualname}'
def show(p, times=False):
    out = []
    for e in p.getstats():
        subs = [(lab(s.code), s.callcount, s.reccallcount) + ((s.totaltime, s.inlinetime) if times else ()) for s in e.calls or ()]
        out.append((lab(e.code), e.callcount, e.reccallcount) + ((e.totaltime, e.inlinetime) if times else ()) + (e.calls and sorted(subs),))
    for l in sorted(out, key=str): print(' ', *l)
`

func TestLsprofModule(t *testing.T) {
	checkSameAsCPython(t, `
import _lsprof
print(_lsprof.__doc__, sorted(n for n in dir(_lsprof) if n[0] != '_' ))
P = _lsprof.Profiler
print(P.__doc__, P.__text_signature__, P.__basicsize__, P.__module__, P.__name__, P.__qualname__)
print(sorted(n for n in vars(P) if n != '__module__'))
for n in 'getstats enable disable clear _pystart_callback _pythrow_callback _pyreturn_callback _ccall_callback _creturn_callback'.split():
    f = getattr(P, n)
    print(f, f.__doc__, f.__text_signature__)
for T in _lsprof.profiler_entry, _lsprof.profiler_subentry:
    print(T, T.__doc__, T.n_fields, T.n_sequence_fields, T.n_unnamed_fields, T.__match_args__, T.__flags__)
    for n in T.__match_args__: print('  ', n, getattr(T, n).__doc__)
    print(repr(T(range(T.n_fields))))
class Q(P):
    def __init__(self): pass
q = Q()
print(q.getstats(), q.disable(), q.clear(), q.__dict__)
try: P.x = 1
except TypeError as e: print(e)
`)
}

func TestLsprofArguments(t *testing.T) {
	checkSameAsCPython(t, `
import _lsprof
def t(f, *a, **k):
    try: r = f(*a, **k)
    except BaseException as e: print(type(e).__name__, e)
    else: print(r)
class B:
    def __bool__(self): raise ValueError('bool')
class F:
    def __float__(self): return 0.5
class I:
    def __index__(self): return 2
P = _lsprof.Profiler
def new(*a, **k):
    P(*a, **k)
    return 'ok'
for a, k in [((), {}), ((None,), {}), ((1, 2, 3, 4, 5), {}), ((None, 'x'), {}), ((None, F()), {}), ((None, I()), {}),
             ((None, 1, B()), {}), ((None, 1, 1, B()), {}), ((), dict(timer=len)), ((), dict(timeunit=None)),
             ((), dict(subcalls=B())), ((), dict(builtins=B())), ((), dict(x=1)), ((None,), dict(timer=None)),
             ((None, 10**400), {})]:
    t(new, *a, **k)
p = P()
for m in 'getstats', 'disable', 'clear':
    t(getattr(p, m), 1); t(getattr(p, m), x=1)
for a, k in [((1, 2, 3), {}), ((B(),), {}), ((1, B()), {}), ((), dict(x=1)), ((), dict(builtins=B())), ((1,), dict(subcalls=1))]:
    t(p.enable, *a, **k)
for m in '_pystart_callback', '_pythrow_callback', '_pyreturn_callback', '_ccall_callback', '_creturn_callback':
    f = getattr(p, m)
    for n in range(6):
        if n == (2 if m == '_pystart_callback' else 3 if m in ('_pythrow_callback', '_pyreturn_callback') else 4): continue
        t(f, *range(n))
    t(f, code=1)
# the callbacks called by hand, with wrong objects too
def code(): pass
code = code.__code__
print(p._pystart_callback(code, 0), p._pyreturn_callback(code, 0, None), p._pyreturn_callback('x', 0, None))
print(p._ccall_callback(code, 0, len, []), p._creturn_callback(code, 0, len, []))
import sys
M = sys.monitoring.MISSING
print(p._ccall_callback(code, 0, list.append, []), p._creturn_callback(code, 0, list.append, []))
for f, a in (list.append, M), (list.append, 5), (3, 4), (code, code), (None, M), (list, []):
    print(p._ccall_callback(code, 0, f, a), p._creturn_callback(code, 0, f, a))
print(sorted((str(e.code)[:12], e.callcount, e.reccallcount) for e in p.getstats()))
`)
}

func TestLsprofCounts(t *testing.T) {
	checkSameAsCPython(t, profileStatsProbe+`
import functools, contextlib, io, types
def fib(n): return n if n < 2 else fib(n - 1) + fib(n - 2)
class A:
    def __init__(self): self.l = [3, 1, 2]
    @property
    def p(self): return len(self.l)
    def __getitem__(self, i): return self.l[i]
    def __len__(self): return 3
    def __bool__(self): return True
    def m(self, x): self.l.append(x); return self.l.pop()
    @classmethod
    def c(cls): return cls()
    @staticmethod
    def s(): return 's'
def gen(n):
    for i in range(n): yield i
def dele(): return (yield from gen(2))
@types.coroutine
def tick(): yield
async def co(): await tick()
def raiser():
    try: int('x', base=3); len(3)
    except ValueError: pass
    try: len(3)
    except TypeError: pass
@contextlib.contextmanager
def cm(): yield 1
def drive(c):
    try:
        while True: c.send(None)
    except StopIteration: pass
def job():
    fib(6)
    a = A()
    for i in range(3): a.p, a[0], a[0:2], a.m(i), len(a), not a
    A.c(); A.s()
    list(gen(3)); list(dele()); sum(x for x in gen(2)); drive(co())
    raiser()
    with cm(): pass
    sorted([3, 1, 2], key=lambda x: -x); max([1, 2], key=abs); ''.join(['a']); 'a'.upper(); dict.fromkeys([1])
    str.maketrans('a', 'b'); functools.reduce(lambda a, b: a + b, [1, 2, 3]); [].append(1); list.append([], 1)
    f = [].append; f(1); f(*[1]); max(*[[1]], **{}); len(*([],)); print(end='', file=io.StringIO())
    object(); int('3'); bytes.fromhex('00'); io.StringIO().write('x'); exec('len([])'); eval('abs(-1)')
    g = gen(3); next(g); g.close(); g = gen(3); next(g)
    try: g.throw(KeyError)
    except KeyError: pass
job()
for kw in {}, dict(builtins=False), dict(subcalls=False), dict(subcalls=False, builtins=False):
    print(kw)
    p = cProfile.Profile(**kw)
    p.enable(**kw); job(); p.disable()
    show(p)
print('runctx'); p = cProfile.Profile(); p.runctx('job()', globals(), {}); show(p)
print('runcall'); p = cProfile.Profile(); print(p.runcall(fib, 5)); show(p)
print('run'); p = cProfile.Profile(); p.run('fib(3)'); show(p)
print('with')
with cProfile.Profile() as p: fib(3)
show(p); p.clear(); print(p.getstats())
# frames that return after enable() and were not entered under it, and frames
# still open at disable()
print('open')
p = cProfile.Profile()
def inner(): p.enable(); fib(2)
def outer(): inner(); fib(3)
outer(); fib(1)
def closes(): p.disable()
closes(); show(p)
p.enable(); fib(2); p.disable(); show(p)
`)
}

func TestLsprofTimers(t *testing.T) {
	checkSameAsCPython(t, profileStatsProbe+`
class Clock:
    def __init__(self, unit): self.t = 0; self.unit = unit
    def __call__(self): self.t += 1; return self.t * self.unit
def leaf(): pass
def f(n):
    leaf(); len([])
    if n: f(n - 1)
def go(p):
    p.enable(); f(3); p.disable(); show(p, True)
print('int'); go(_lsprof.Profiler(Clock(1), 0.001))
print('int, no unit'); go(_lsprof.Profiler(Clock(1)))
print('float'); go(_lsprof.Profiler(Clock(0.25)))
print('negative unit'); go(_lsprof.Profiler(Clock(1), -2.0))
print('float with a unit')
sys.unraisablehook = lambda u: print('unraisable', u.err_msg.split(' at 0x')[0].split(' <')[0], u.exc_type, u.exc_value, u.object)
p = _lsprof.Profiler(Clock(0.5), 0.5)
p.enable(); leaf(); p.disable(); show(p, True)
for bad in (lambda: 1 // 0), (lambda: 'x'), (lambda: None), (lambda: 10**30), (lambda: float('nan')):
    p = _lsprof.Profiler(bad); p.enable(); leaf(); p.disable(); show(p, True)
# a timer that uses the profiler itself
def timer():
    for m in 'disable', 'clear', '__init__':
        try: getattr(p, m)()
        except RuntimeError as e: errors.append(str(e))
    leaf()
    return 1
errors = []
p = _lsprof.Profiler(timer)
p.enable(); leaf(); p.disable()
print(len(errors), sorted(set(errors))); show(p, True)
p.clear(); p.__init__(); print(p.getstats())
`)
}

func TestLsprofEnable(t *testing.T) {
	checkSameAsCPython(t, profileStatsProbe+`
import gc
M = sys.monitoring
def t(f, *a):
    try: print(f(*a))
    except BaseException as e: print(type(e).__name__, e)
p, q = _lsprof.Profiler(), _lsprof.Profiler()
t(p.enable); print(M.get_tool(2), M.get_events(2)); t(q.enable); t(p.enable); t(p.disable); print(M.get_tool(2), M.get_events(2))
t(q.enable); t(q.disable); t(q.disable)
M.use_tool_id(2, 'other'); t(p.enable); M.free_tool_id(2)
# a disable() whose tool id is gone
t(p.enable); M.free_tool_id(2); t(p.disable); print(M.get_tool(2))
# sys.monitoring without what it needs
saved = sys.monitoring
del sys.monitoring
t(_lsprof.Profiler); t(p.enable)
sys.monitoring = saved
def timer(): return 1
r = gc.get_referents(_lsprof.Profiler(timer))
print(len(r), r[0], r[1] is timer, r[2] is M.MISSING)
class S(_lsprof.Profiler): __slots__ = ()
r = gc.get_referents(S(timer)); print(len(r), r[0], r[1] is timer, r[2] is M.MISSING)
# threads: the profiler sees the calls of all of them
import threading
def work():
    for i in range(3): len([])
p = _lsprof.Profiler()
th = threading.Thread(target=work)
p.enable(); th.start(); th.join(); p.disable()
print([(lab(e.code), e.callcount) for e in p.getstats() if lab(e.code).endswith(':work')])
`)
}

// TestLsprofSubinterpreter profiles in subinterpreters and in the main one. It shows
// the entry of f only, as callbacks of weak references to the locks of the modules that
// cProfile imports can run while the profiler is on.
func TestLsprofSubinterpreter(t *testing.T) {
	checkSameAsCPython(t, `
import concurrent.interpreters as ci
import _lsprof
code = '''
import cProfile, _lsprof
def f(n): return n and f(n - 1)
p = cProfile.Profile()
p.enable(); f(3); p.disable()
print([(e.code.co_name, e.callcount, type(e) is _lsprof.profiler_entry) for e in p.getstats() if e.code is f.__code__])
'''
p = _lsprof.Profiler()
p.enable()
interps = [ci.create() for i in range(2)]
for i in interps: i.exec(code)
p.disable()
for i in interps: i.close()
exec(code)
`)
}

// TestProfileCommand compares "python -m cProfile" and "python -m
// profiling.tracing": the report of a script, without its times.
func TestProfileCommand(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "prog.py")
	src := `import sys
def fact(n): return 1 if n < 2 else n * fact(n - 1)
def main():
    out = []
    for i in range(4):
        out.append(fact(i + 1))
    out.sort(reverse=True)
    return out
print(main(), sys.argv, __name__, __spec__)
`
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	// The report's times go, and the total and the ratio of recursive
	// calls stay.
	normalize := func(out string) string {
		var b strings.Builder
		for line := range strings.Lines(out) {
			f := strings.Fields(line)
			switch {
			case strings.Contains(line, "function calls"):
				line = line[:strings.Index(line, " in ")] + "\n"
			case len(f) > 5 && strings.Count(f[1], ".") == 1 && f[0][0] >= '0' && f[0][0] <= '9':
				line = f[0] + " " + strings.Join(f[5:], " ") + "\n"
			}
			b.WriteString(line)
		}
		return b.String()
	}
	for _, args := range [][]string{
		{"-m", "cProfile", "-s", "stdname", script, "a", "b"},
		{"-m", "profiling.tracing", "-s", "name", script},
		{"-m", "profiling.tracing"},
		{"-m", "cProfile", "-s", "nothing", script},
		{"-m", "cProfile", "-o", filepath.Join(dir, "out.pstats"), script},
		{"-m", "profiling.tracing", "-s", "ncalls", filepath.Join(dir, "missing.py")},
	} {
		show := func(r pymainResult) (string, string) {
			lines := strings.Split(strings.TrimSpace(r.stderr), "\n")
			return normalize(r.stdout), strconv.Itoa(r.status) + " " + lines[len(lines)-1]
		}
		wantOut, wantErr := show(runPymainCPython(t, cpython(t), "orochi", args, "", cpytest.Env()))
		// No collection of Go's runs meanwhile: after one, the callbacks of
		// importlib's weak references to the locks of the imports run, and the
		// profile would count them.
		runtime.GC()
		percent := debug.SetGCPercent(-1)
		result := runPymainOrochi(args, "", cpytest.Env())
		debug.SetGCPercent(percent)
		gotOut, gotErr := show(result)
		if gotOut != wantOut {
			t.Errorf("%q: stdout differs:\n%s", args, lineDiff(gotOut, wantOut))
		}
		if gotErr != wantErr {
			t.Errorf("%q: got %s, want %s", args, gotErr, wantErr)
		}
	}
}
