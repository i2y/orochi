package vm

import (
	"strings"
	"testing"
)

const sysNamesPrelude = `
import sys
def show(label, f):
    try:
        print(label, '->', repr(f()))
    except BaseException as e:
        print(label, '->', type(e).__name__ + ':', e)
`

// TestSysImmortalAndInterned compares sys._is_immortal for the objects that
// CPython makes immortal and for others, and the arguments of
// sys.getunicodeinternedsize.
func TestSysImmortalAndInterned(t *testing.T) {
	checkSameAsCPython(t, sysNamesPrelude+`
class C: pass
def f(): pass
for x in (None, True, False, ..., NotImplemented, 0, 1, -5, -6, 1024, 1025, 2**70, 1.5, 'x', '\xe9', '\xff', '\u0100',
          '', b'', b'x', b'\xff', b'xy', (), (1,), frozenset(), int, type, object, dict, C, sys, f, len,
          [1], {}, object(), b'abc'.decode(), 'abc'.encode(), type(sys), type(sys.flags), type(sys.float_info)):
    print(repr(x).split(' at ')[0], sys._is_immortal(x))
show('no argument', lambda: sys._is_immortal())
show('two arguments', lambda: sys._is_immortal(1, 2))
size = sys.getunicodeinternedsize()
immortal = sys.getunicodeinternedsize(_only_immortal=True)
print(type(size).__name__, 0 < immortal < size, sys.getunicodeinternedsize(_only_immortal=0) == size)
keep = sys.intern('a string that was not interned before' + str(size))
print(sys.getunicodeinternedsize() > size, sys.getunicodeinternedsize(_only_immortal=1) == immortal)
show('positional', lambda: sys.getunicodeinternedsize(True))
show('unknown', lambda: sys.getunicodeinternedsize(x=1))
print(type(sys.getallocatedblocks()).__name__, sys.getallocatedblocks() >= 0)
show('getallocatedblocks(1)', lambda: sys.getallocatedblocks(1))
show('_debugmallocstats(1)', lambda: sys._debugmallocstats(1))
`)
}

// TestSysDlopenFlags compares sys.getdlopenflags and sys.setdlopenflags.
func TestSysDlopenFlags(t *testing.T) {
	checkSameAsCPython(t, sysNamesPrelude+`
old = sys.getdlopenflags()
print(old, sys.setdlopenflags(old + 1), sys.getdlopenflags())
sys.setdlopenflags(-5)
print(sys.getdlopenflags())
sys.setdlopenflags(old)
show('none', lambda: sys.setdlopenflags())
show('str', lambda: sys.setdlopenflags('1'))
show('float', lambda: sys.setdlopenflags(1.0))
show('big', lambda: sys.setdlopenflags(2**31))
show('get(1)', lambda: sys.getdlopenflags(1))
import _interpreters
i = _interpreters.create()
sys.setdlopenflags(old + 8)
_interpreters.exec(i, 'import sys; print(sys.getdlopenflags()); sys.setdlopenflags(3); sys.stdout.flush()')
print(sys.getdlopenflags() - old)
_interpreters.destroy(i)
`)
}

// TestSysDebugMallocStats checks the format of what sys._debugmallocstats
// writes, which is CPython's without pymalloc.
func TestSysDebugMallocStats(t *testing.T) {
	_, want, _ := runCPythonFull(t, "import sys; sys._debugmallocstats()")
	out, got, status := runOrochi("import sys; sys._debugmallocstats()")
	if out != "" || status != 0 {
		t.Fatalf("status %d, stdout %q", status, out)
	}
	// The counts of free objects differ: compare the lines without digits
	// and what aligns them.
	mask := func(s string) []string {
		var lines []string
		for line := range strings.Lines(s) {
			if !strings.Contains(line, "free Py") && !strings.Contains(line, "-sized PyTuple") {
				continue
			}
			_, line, _ = strings.Cut(strings.TrimLeft(line, " "), " ")
			line, _, _ = strings.Cut(line, "=")
			lines = append(lines, line)
		}
		return lines
	}
	g, w := strings.Join(mask(got), "\n"), strings.Join(mask(want), "\n")
	if g != w || g == "" {
		t.Errorf("got:\n%s\nwant:\n%s", g, w)
	}
	for line := range strings.Lines(got) {
		if eq := strings.IndexByte(line, '='); eq < 35 || len(line)-eq != 23 {
			t.Errorf("the line %q is not a line of printone", line)
		}
	}
}

// TestSysRemoteExecErrors compares the errors of sys.remote_exec before it
// reaches the process, the audit event, and the errors of
// sys._dump_tracelets and sys.activate_stack_trampoline.
func TestSysRemoteExecErrors(t *testing.T) {
	checkSameAsCPython(t, sysNamesPrelude+`
import os, tempfile
def hook(name, args):
    if name in ('sys.remote_exec', 'open') and 'missing' in str(args):
        print('audit', name, args)
sys.addaudithook(hook)
show('missing', lambda: sys.remote_exec(-12, '/missing/script.py'))
show('missing bytes', lambda: sys.remote_exec(pid=-12, script=b'/missing/script.py'))
from pathlib import Path
show('missing path', lambda: sys.remote_exec(-12, Path('/missing/script.py')))
show('no arguments', lambda: sys.remote_exec())
show('one argument', lambda: sys.remote_exec(1))
show('pid str', lambda: sys.remote_exec('1', '/missing'))
show('pid big', lambda: sys.remote_exec(2**40, '/missing'))
show('script int', lambda: sys.remote_exec(-12, 1))
show('script nul', lambda: sys.remote_exec(-12, 'a\0b'))
show('unknown', lambda: sys.remote_exec(-12, scrip='x'))
if os.getuid() != 0:
    with tempfile.NamedTemporaryFile() as f:
        os.chmod(f.name, 0)
        show('unreadable', lambda: sys.remote_exec(-12, f.name))
show('is_remote_debug_enabled(1)', lambda: sys.is_remote_debug_enabled(1))
show('dump missing', lambda: sys._dump_tracelets('/missing/out'))
show('dump none', lambda: sys._dump_tracelets())
show('dump int', lambda: sys._dump_tracelets(1.5))
with tempfile.NamedTemporaryFile() as f:
    f.write(b'data'); f.flush()
    show('dump', lambda: sys._dump_tracelets(outpath=f.name))
    print(os.path.getsize(f.name))
show('activate none', lambda: sys.activate_stack_trampoline())
show('activate int', lambda: sys.activate_stack_trampoline(1))
show('activate nul', lambda: sys.activate_stack_trampoline('perf\0'))
show('activate surrogate', lambda: sys.activate_stack_trampoline('\udc80'))
show('deactivate', lambda: sys.deactivate_stack_trampoline())
show('active', lambda: sys.is_stack_trampoline_active())
show('active(1)', lambda: sys.is_stack_trampoline_active(1))
`)
}

// TestSysWithoutRemoteDebug checks what sys says in a build without the
// remote debugger, the perf trampoline and the JIT, as CPython's sources
// have it for such builds: the reference build has the first two.
func TestSysWithoutRemoteDebug(t *testing.T) {
	out, errOut, status := runOrochi(sysNamesPrelude + `
import tempfile
print(sys.is_remote_debug_enabled(), sys._jit.is_available())
with tempfile.NamedTemporaryFile() as f:
    show('exec', lambda: sys.remote_exec(-12, f.name))
show('perf', lambda: sys.activate_stack_trampoline('perf'))
show('x', lambda: sys.activate_stack_trampoline('x'))
`)
	const want = `False False
exec -> RuntimeError: Remote debugging support has not been compiled in
perf -> ValueError: perf trampoline not available
x -> ValueError: perf trampoline not available
`
	if out != want || errOut != "" || status != 0 {
		t.Errorf("status %d\nstdout:\n%s\nstderr:\n%s", status, out, errOut)
	}
}

// TestSysLazyImportsArguments compares the arguments of
// sys.set_lazy_imports and sys.set_lazy_imports_filter.
func TestSysLazyImportsArguments(t *testing.T) {
	checkSameAsCPython(t, sysNamesPrelude+`
def filter(*args): return True
for name, good in (('set_lazy_imports', 'normal'), ('set_lazy_imports_filter', filter)):
    f = getattr(sys, name)
    key = {'set_lazy_imports': 'mode', 'set_lazy_imports_filter': 'filter'}[name]
    print(f.__text_signature__)
    print(f.__doc__)
    show('positional', lambda: f(good))
    show('keyword', lambda: f(**{key: good}))
    show('none', lambda: f(None))
    show('nothing', lambda: f())
    show('two', lambda: f(good, good))
    show('both', lambda: f(good, **{key: good}))
    show('unknown', lambda: f(x=1))
print(sys.get_lazy_imports(), sys.get_lazy_imports_filter())
for name in ('_settraceallthreads', '_setprofileallthreads'):
    print(getattr(sys, name).__text_signature__, getattr(sys, name).__doc__)
`)
}
