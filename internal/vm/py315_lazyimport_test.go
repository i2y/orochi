package vm

// Differential tests of the lazy import runtime of CPython 3.15.3 (PEP 810)
// against CPython 3.15. The programs write their modules into a temporary
// directory and put it first on sys.path.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	cppytest "github.com/i2y/orochi/internal/cpytest"
)

// lazyModSetup is the common prelude of the lazy import tests: a temporary
// directory on sys.path with the modules the tests import lazily. Paths
// never reach the output, so the two runs stay comparable.
const lazyModSetup = `
import os, sys, tempfile
d = tempfile.mkdtemp()
def w(name, src):
    p = os.path.join(d, name)
    os.makedirs(os.path.dirname(p), exist_ok=True)
    with open(p, 'w') as f:
        f.write(src)
w('lazmod_a.py', 'print("lazmod_a executing")\nx = 42\ny = "why"\n')
os.makedirs(os.path.join(d, 'lpkg'), exist_ok=True)
w('lpkg/__init__.py', 'print("lpkg executing")\n')
w('lpkg/sub.py', 'print("lpkg.sub executing")\nval = 7\n')
w('lpkg/deep/__init__.py', 'print("lpkg.deep executing")\n')
w('lpkg/deep/leaf.py', 'print("lpkg.deep.leaf executing")\nleafval = 9\n')
w('lazmod_b.py', 'print("lazmod_b executing")\n')
w('raisemod.py', 'raise RuntimeError("boom")\n')
sys.path.insert(0, d)
`

func TestPy315LazyImportBasic(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
lazy import lazmod_a
print('1:', type(globals()['lazmod_a']).__name__)
print('2:', 'lazmod_a' in sys.lazy_modules)
print('3:', 'lazmod_a' in sys.modules)
print('4:', lazmod_a.x)
print('5:', type(globals()['lazmod_a']).__name__)
print('6:', 'lazmod_a' in sys.lazy_modules)
print('7:', 'lazmod_a' in sys.modules)
def f():
    return lazmod_a.y
print('8:', f())
print('9:', getattr(lazmod_a, 'x'))
from lazmod_a import x
print('10:', x)
`)
}

func TestPy315LazyImportDotted(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
lazy import lpkg.deep.leaf
print('1:', type(globals()['lpkg']).__name__)
print('2:', sorted(m for m in sys.lazy_modules if m.startswith('lpkg')))
print('3:', 'lpkg' in sys.modules)
print('4:', lpkg.deep.leaf.leafval)
print('5:', type(globals()['lpkg']).__name__)
print('6:', sorted(m for m in sys.modules if m.startswith('lpkg')))
`)
}

func TestPy315LazyImportFrom(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
lazy from lpkg.sub import val
print('1:', type(globals()['val']).__name__)
print('2:', 'lpkg.sub' in sys.modules)
print('3:', val)
print('4:', type(globals()['val']).__name__)
`)
}

func TestPy315LazyImportRelative(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
w('lpkg/reluser.py', 'lazy from . import sub\nlazy from .sub import val\ndef use():\n    return sub.val + val\n')
import lpkg.reluser
print('1:', sorted(m for m in sys.lazy_modules if 'reluser' in m or m.endswith('.sub')))
print('2:', lpkg.reluser.use())
`)
}

func TestPy315LazyModulesList(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
__lazy_modules__ = ['skipme']
__lazy_modules__.append('lazmod_a')
print('1:', type(__lazy_modules__).__name__)
import lazmod_a
print('2:', type(globals()['lazmod_a']).__name__)
__lazy_modules__.clear()
import lazmod_b
print('3:', type(globals()['lazmod_b']).__name__)
lazy import lpkg
print('4:', type(globals()['lpkg']).__name__)
`)
}

func TestPy315SysSetLazyImports(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
print('1:', sys.get_lazy_imports())
sys.set_lazy_imports('all')
print('2:', sys.get_lazy_imports(), sys.flags.lazy_imports)
import lazmod_a
print('3:', type(globals()['lazmod_a']).__name__)
try:
    sys.set_lazy_imports('none')
except ValueError as e:
    print('4:', e)
print('4:', sys.get_lazy_imports())
sys.set_lazy_imports('normal')
print('5:', sys.get_lazy_imports())
for bad in (1, None):
    try:
        sys.set_lazy_imports(bad)
    except TypeError as e:
        print('6:', type(e).__name__, e)
try:
    sys.set_lazy_imports('bogus')
except ValueError as e:
    print('7:', type(e).__name__, e)
`)
}

func TestPy315LazyImportsFilter(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
calls = []
def filt(modname, name, fromlist):
    calls.append((modname, name, fromlist))
    return name != 'lazmod_a'
sys.set_lazy_imports_filter(filt)
print('1:', sys.get_lazy_imports_filter() is filt)
sys.set_lazy_imports('all')
import lazmod_a
import lpkg
print('2:', type(globals()['lazmod_a']).__name__, type(globals()['lpkg']).__name__)
print('3:', calls)
sys.set_lazy_imports_filter(None)
print('4:', sys.get_lazy_imports_filter())
sys.set_lazy_imports('normal')
try:
    sys.set_lazy_imports_filter(42)
except ValueError as e:
    print('5:', type(e).__name__, e)
`)
}

func TestPy315LazyImportBuiltinDirect(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
import builtins
def show(n, lz):
    print(n, type(lz).__name__, lz, 'lazmod_a' in sys.modules)
    r = lz.resolve()
    print(n, type(r).__name__, getattr(r, 'x', r), lz.resolve() is r)
show('1:', builtins.__lazy_import__('lazmod_a'))
show('2:', builtins.__lazy_import__('lazmod_a', fromlist=('x',)))
show('3:', builtins.__lazy_import__('lazmod_a', fromlist='x'))
try:
    builtins.__lazy_import__('lazmod_a', fromlist=['x'])
except TypeError as e:
    print('4:', e)
for args in [('lazmod_a', None), (None,), (123,)]:
    try:
        r = builtins.__lazy_import__(*args)
        print('5:', args, type(r).__name__)
    except (TypeError, ValueError) as e:
        print('5:', args, type(e).__name__, e)
`)
}

func TestPy315LazyImportBuiltinReplaced(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
import builtins
seen = []
def mine(name, gl, lo, fromlist, level):
    seen.append((name, fromlist, level))
    return builtins.__import__(name, gl, lo, fromlist, level)
builtins.__lazy_import__ = mine
lazy import lazmod_a
print('1:', seen)
print('2:', type(globals()['lazmod_a']).__name__)
del builtins.__lazy_import__
try:
    exec("lazy import lazmod_a")
except ImportError as e:
    print('3:', type(e).__name__, e)
`)
}

func TestPy315LazyImportErrorMissing(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
lazy import no_such_module_xyz
print('1: declared')
try:
    no_such_module_xyz.q
except ImportError as e:
    print('2:', type(e).__name__, e)
    print('3: cause:', type(e.__cause__).__name__, str(e.__cause__))
`)
}

func TestPy315LazyImportErrorRaising(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
lazy import raisemod
try:
    raisemod.q
except Exception as e:
    print('1:', type(e).__name__, e)
    c = e.__cause__
    while c is not None:
        print('cause:', type(c).__name__, str(c)[:40])
        c = c.__cause__
    print('2: notes:', getattr(e, '__notes__', None))
`)
}

func TestPy315LazyImportFromMissingAttr(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
lazy from lazmod_a import nosuchattr
print('1: declared')
try:
    nosuchattr
except ImportError as e:
    print('2:', type(e).__name__, str(e).replace(d, 'TMP'))
    print('3: cause:', type(e.__cause__).__name__)
`)
}

func TestPy315LazyImportRepr(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
lazy import lazmod_a
lz = globals()['lazmod_a']
print('1:', repr(lz).replace(d, 'TMP'))
print('2:', repr(type(lz)))
lazy from lpkg.sub import val
print('3:', repr(globals()['val']).replace(d, 'TMP'))
def attrs(lz):
    for f in (lambda: type(lz)(), lambda: lz.anything, lambda: setattr(lz, 'x', 1), lambda: lz.__class__, lambda: hash(lz) == hash(lz)):
        try:
            print('4:', f())
        except (TypeError, AttributeError, ImportError) as e:
            print('4:', type(e).__name__, str(e).replace(d, 'TMP'))
attrs(globals()['lazmod_a'])
print('5:', 'lazmod_a' in sys.modules)
`)
}

func TestPy315LazyImportClassBodyAndComprehension(t *testing.T) {
	// LOAD_FROM_DICT_OR_GLOBALS in a class body and the closure load of a
	// comprehension reify the placeholder as the module level does.
	checkSameAsCPython(t, lazyModSetup+`
lazy import lazmod_a
class C:
    ref = lazmod_a
print('1:', type(C.ref).__name__)
def f():
    return [lazmod_a for _ in range(1)][0]
print('2:', type(f()).__name__)
`)
}

func TestPy315LazyImportThreads(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
import threading
lazy import lazmod_a
results = []
lock = threading.Lock()
def use():
    try:
        r = lazmod_a.x
        with lock:
            results.append(('ok', r))
    except Exception as e:
        with lock:
            results.append(('err', type(e).__name__))
ts = [threading.Thread(target=use) for _ in range(4)]
for th in ts:
    th.start()
for th in ts:
    th.join()
print('1:', sorted(set(results)))
`)
}

// The cache tests: each read loop fills an inline cache entry before the
// lazy value is stored over the same key, and must never observe the lazy
// object itself.

func TestPy315LazyCacheLoadGlobal(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
x = 1
def f():
    s = 0
    for _ in range(100):
        s += x
    return s
print('1:', f())
lazy import lazmod_a
globals()['x'] = globals()['lazmod_a']
try:
    print('2:', f())
except TypeError:
    print('2: TypeError')
`)
}

func TestPy315LazyCacheStoreGlobal(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
x = 1
def setter():
    global x
    for _ in range(100):
        x = x
    x = globals()['lazmod_a']
def f():
    s = 0
    for _ in range(100):
        s += x
    return s
lazy import lazmod_a
print('1:', f())
setter()
try:
    print('2:', f())
except TypeError:
    print('2: TypeError')
`)
}

func TestPy315LazyCacheModuleLevel(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
x = 1
lazy import lazmod_a
acc = 0
for i in range(100):
    acc += x
print('1:', acc)
x = globals()['lazmod_a']
acc = 0
try:
    for i in range(100):
        acc += x
    print('2: no error', acc)
except TypeError:
    print('2: TypeError')
`)
}

func TestPy315LazyCacheModuleAttr(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
import types
mod = types.ModuleType('m')
mod.x = 1
def f():
    s = 0
    for _ in range(100):
        s += mod.x
    return s
print('1:', f())
lazy import lazmod_a
setattr(mod, 'x', globals()['lazmod_a'])
try:
    print('2:', f())
except TypeError:
    print('2: TypeError')
`)
}

func TestPy315LazyCacheBuiltin(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
def f():
    return len
for _ in range(100):
    f()
print('1:', type(f()).__name__)
lazy import lazmod_a
globals()['len'] = globals()['lazmod_a']
print('2:', type(f()).__name__)
`)
}

func TestPy315LazyCacheReload(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
w('xmod.py', 'xrealval = 5\n')
w('reluser2.py', 'x = 1\ndef f():\n    s = 0\n    for _ in range(100):\n        s += x\n    return s\n')
import reluser2
print('1:', reluser2.f())
with open(os.path.join(d, 'reluser2.py'), 'w') as fp:
    fp.write('lazy import xmod as x\ndef f():\n    s = 0\n    for _ in range(100):\n        s += x\n    return s\n')
import importlib
try:
    importlib.reload(reluser2)
    reluser2.f()
    print('2: no error')
except TypeError:
    print('2: TypeError')
`)
}

func TestPy315LazyImportCycleError(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
print('1:', ImportCycleError.__mro__[1].__name__)
print('2:', ImportCycleError.__module__)
w('cyclic1.py', 'import sys\nm = sys.modules["__main__"]\nx = m.cyclic1\n')
lazy import cyclic1
try:
    cyclic1.anything
except ImportCycleError as e:
    print('3:', type(e).__name__, str(e)[:60])
except Exception as e:
    print('3: other:', type(e).__name__, str(e)[:60])
`)
}

func TestPy315LazyImportFromModuleAttr(t *testing.T) {
	// A lazy submodule of a package is loaded by the attribute access on
	// the package, through the pending-submodules machinery.
	checkSameAsCPython(t, lazyModSetup+`
lazy import lpkg.sub
print('1:', type(globals()['lpkg']).__name__)
print('2:', 'lpkg' in sys.modules)
m = lpkg
print('3:', type(m).__name__)
print('4:', m.sub.val)
print('5:', sorted(x for x in sys.modules if x.startswith('lpkg')))
`)
}

func TestPy315LazyModuleDir(t *testing.T) {
	// __dir__ of a module resolves a lazy import, as __getattr__ does.
	checkSameAsCPython(t, lazyModSetup+`
import types
w('dirs.py', 'print("dirs executing")\ndef f(): return ["z", "k"]\nn = 3\n')
w('lazydir.py', 'lazy from dirs import f as __dir__\n')
w('baddir.py', 'lazy from dirs import missing as __dir__\n')
w('intdir.py', 'lazy from dirs import n as __dir__\n')
w('selfdir.py', '''
def f():
    return ['own']
lazy from selfdir import g as __dir__
def __getattr__(name):
    print('getattr', name, dir(sys.modules['selfdir'])[:3])
    return f
import sys
''')
def show(name):
    m = __import__(name)
    for _ in range(2):
        try:
            print(name, dir(m), type(m.__dict__['__dir__']).__name__)
        except Exception as e:
            print(name, type(e).__name__, str(e).replace(d, 'D'), type(m.__dict__['__dir__']).__name__)
for name in ('lazydir', 'baddir', 'intdir', 'selfdir'):
    show(name)

class Sub(types.ModuleType):
    pass
import lazydir
s = Sub('s')
print(dir(s)[:2])
lazy from dirs import f as lazyf
s.__dict__['__dir__'] = globals()['lazyf']
print(dir(s))
class Other(types.ModuleType):
    @property
    def __dict__(self):
        return {'__dir__': lambda: ['other']}
print(dir(Other('o')))
`)
}

// runOrochiArgs runs src in-process with the given extra command-line
// arguments, as runOrochi does.
func runOrochiArgs(args []string, src string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	argv := append([]string{"orochi"}, args...)
	argv = append(argv, "-c", src)
	status := Py_BytesMain(argv, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// runCPythonArgs runs src with CPython 3.15 and the same arguments.
func runCPythonArgs(t testing.TB, args []string, src string, env ...string) (string, string, int) {
	t.Helper()
	argv := append([]string{cpython(t)}, args...)
	argv = append(argv, "-c", src)
	cmd := cppytest.Child(t, argv[0], argv[1:]...)
	cmd.Env = append(cppytest.Env(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3.15: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

func TestPy315LazyImportsXOption(t *testing.T) {
	src := `import sys
print('1:', sys.get_lazy_imports(), sys.flags.lazy_imports)
`
	for _, args := range [][]string{
		{"-P", "-s", "-B", "-X", "lazy_imports=all"},
		{"-P", "-s", "-B", "-X", "lazy_imports=normal"},
	} {
		gotOut, gotErr, gotStatus := runOrochiArgs(args, src)
		wantOut, wantErr, wantStatus := runCPythonArgs(t, args, src)
		if gotOut != wantOut || gotStatus != wantStatus {
			t.Errorf("args %v: got (%q, %d), want (%q, %d)", args, gotOut, gotStatus, wantOut, wantStatus)
		}
		_ = gotErr
		_ = wantErr
	}
}

func TestPy315LazyImportsXOptionBad(t *testing.T) {
	// A bad -X lazy_imports value is a fatal error in both; compare only
	// the message core, since the fatal-error framing can differ.
	src := `pass`
	gotOut, gotErr, _ := runOrochiArgs([]string{"-P", "-s", "-B", "-X", "lazy_imports=bogus"}, src)
	wantOut, wantErr, _ := runCPythonArgs(t, []string{"-P", "-s", "-B", "-X", "lazy_imports=bogus"}, src)
	const core = "config_init_lazy_imports: -X lazy_imports: invalid value; expected 'all' or 'normal'"
	if !strings.Contains(gotErr, core) {
		t.Errorf("orochi stderr missing fatal error %q:\n%s", core, gotErr)
	}
	if !strings.Contains(wantErr, core) {
		t.Fatalf("reference stderr missing fatal error %q:\n%s", core, wantErr)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs: got %q want %q", gotOut, wantOut)
	}
}

func TestPy315LazyImportsEnvVar(t *testing.T) {
	// PYTHON_LAZY_IMPORTS is only read outside isolated mode. The in-process
	// runs read the process environment, so the variable is set for both.
	src := `import sys
print('1:', sys.get_lazy_imports(), sys.flags.lazy_imports)
`
	t.Setenv("PYTHON_LAZY_IMPORTS", "all")
	gotOut, _, gotStatus := runOrochiArgs([]string{}, src)
	wantOut, _, wantStatus := runCPythonArgs(t, []string{}, src, "PYTHON_LAZY_IMPORTS=all")
	if gotOut != wantOut || gotStatus != wantStatus {
		t.Errorf("PYTHON_LAZY_IMPORTS=all: got (%q, %d), want (%q, %d)", gotOut, gotStatus, wantOut, wantStatus)
	}
	if os.Getenv("PYTHON_LAZY_IMPORTS") != "all" {
		t.Fatalf("test environment lost")
	}
}

func TestPy315LazyImportSetLazyAttributes(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
import _imp
lazy import lpkg.sub
print('1:', sorted(m for m in sys.lazy_modules if m.startswith('lpkg')))
import lpkg
print('2:', sorted(m for m in sys.lazy_modules if m.startswith('lpkg')))
print('3:', _imp._set_lazy_attributes(lpkg, 'lpkg.sub'),
      sorted(m for m in sys.lazy_modules if m.startswith('lpkg')))
try:
    lpkg.sub
except AttributeError as e:
    print('4:', type(e).__name__, str(e)[:50])
`)
}

// TestPy315ModuleAttrMissHashesName checks the lookups of a missing module
// attribute in the pending lazy children: the name of the module is looked
// up and hashed as CPython 3.15 does, with no pending child as with one, so
// a str subclass's __hash__ runs, and a module's own __getattr__ still
// answers after them.
func TestPy315ModuleAttrMissHashesName(t *testing.T) {
	checkSameAsCPython(t, `import types
class S(str):
    calls = 0
    def __hash__(self):
        S.calls += 1
        return str.__hash__(self)
m = types.ModuleType('m')
m.__name__ = S('m')
print('1:', getattr(m, 'missing', None), S.calls)
try:
    m.missing
except AttributeError as e:
    print('2:', e, S.calls)
print('3:', hasattr(m, 'missing'), S.calls)
m.__name__ = 'plain'
print('4:', getattr(m, 'missing', 'default'), S.calls)
m.__getattr__ = lambda name: 'from __getattr__ ' + name
print('5:', m.missing, S.calls)
del m.__name__
print('6:', getattr(m, 'other', None))
m.__name__ = 42
print('7:', getattr(m, 'other2', None))
class Bad(str):
    def __hash__(self):
        raise RuntimeError('no hash')
del m.__getattr__
m.__name__ = Bad('b')
try:
    getattr(m, 'missing', None)
except RuntimeError as e:
    print('8:', e)
import os
print('9:', getattr(os, '__path__', None))
`)
}

// TestPy315LazyImportDeclarationLocation checks the file, function and line
// that the errors of a lazy import name: for code that was compiled, code
// that marshal read (with and without its positions decoded before), a
// declaration of several lines, from imports, submodules and an error that
// has a cause already, which gets a note.
func TestPy315LazyImportDeclarationLocation(t *testing.T) {
	checkSameAsCPython(t, lazyModSetup+`
import marshal
w('causemod.py', 'try:\n    1/0\nexcept ZeroDivisionError as e:\n    raise RuntimeError("late") from e\n')
src = '''"""doc"""

lazy import no_such_module_1
x = 1
lazy from no_such_module_2 import (
    aaa,
    bbb as ccc,
)


lazy import lpkg.nothing
lazy import raisemod, causemod
lazy from lpkg import missing
if x:
    lazy import no_such_module_3 as short
'''
def report(e):
    print('  ', type(e).__name__, str(e).replace(d, 'TMP'), getattr(e, '__notes__', None))
    c = e.__cause__
    if c is not None:
        print('   cause', type(c).__name__, str(c).replace(d, 'TMP'))
def tryall(code):
    g = {'__name__': 'm'}
    exec(code, g)
    del code
    for expr in ('no_such_module_1', 'aaa', 'ccc', 'lpkg.nothing', 'raisemod', 'causemod', 'missing', 'short', 'no_such_module_1'):
        print(expr)
        try:
            eval(expr, g)
        except Exception as e:
            report(e)
c = compile(src, 'the_file.py', 'exec')
tryall(c)
tryall(marshal.loads(marshal.dumps(c)))
c = marshal.loads(marshal.dumps(c))
print(len(list(c.co_lines())) > 3)
tryall(c)
tryall(c.replace(co_filename='other.py', co_name='renamed', co_firstlineno=101))
`)
}

// TestPy315LazyImportFreesModuleCode checks that the placeholder of a lazy
// import does not keep the code of its module alive. orochi: CPython's does
// (lz_code), but the code object is smaller there.
func TestPy315LazyImportFreesModuleCode(t *testing.T) {
	src := lazyModSetup + `
import gc, marshal, weakref
c = compile('lazy import lazmod_a\nlazy from lpkg import sub\ndef f(): return lazmod_a.x\n', 'f.py', 'exec')
codes = [marshal.loads(marshal.dumps(c)), c]
del c
while codes:
    g = {'__name__': 'm'}
    exec(codes[-1], g)
    ref = weakref.ref(codes.pop())
    for i in range(3): gc.collect()
    print(ref() is None, type(dict.__getitem__(g, 'lazmod_a')).__name__)
print(g['f']())
`
	want := "True lazy_import\nTrue lazy_import\nlazmod_a executing\n42\n"
	got, stderr, status := runOrochiArgs([]string{"-I"}, src)
	if got != want || status != 0 {
		t.Errorf("got %q, status %d, want %q\n%s", got, status, want, stderr)
	}
}
