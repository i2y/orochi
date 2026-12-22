package vm

// Tests of threadmodule.go: Python programs that use the _thread and
// threading modules, run with orochi and with CPython 3.15, whose outputs
// must be the same.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// threadStartupImports reports whether the start-up installs the import
// system, so that a program run by runOrochi imports threading.
var threadStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import threading\n")
	return status == 0
})

// checkThreadProgram runs src, which imports _thread or threading, with
// orochi and with CPython 3.15 and fails the test when their standard
// output, standard error or exit status differ, once the addresses in
// them (" at 0x...") are masked.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run starts an interpreter as the
// start-up does, puts in sys.modules the modules that threading imports
// (see runThreadProgram), and runs src as the -c command runs it; once the
// start-up imports threading, the test is checkSameAsCPython's.
func checkThreadProgram(t *testing.T, src string) {
	t.Helper()
	var gotOut, gotErr string
	var gotStatus int
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	if threadStartupImports() {
		gotOut, gotErr, gotStatus = runOrochi(src)
	} else {
		gotOut, gotErr, gotStatus = runThreadProgram(t, src)
	}
	same := func(wantOut, wantErr string, wantStatus int) bool {
		return gotStatus == wantStatus &&
			threadMaskAddresses(gotOut) == threadMaskAddresses(wantOut) &&
			threadMaskAddresses(gotErr) == threadMaskAddresses(wantErr)
	}
	if same(wantOut, wantErr, wantStatus) {
		return
	}
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if g, w := threadMaskAddresses(gotOut), threadMaskAddresses(wantOut); g != w {
		t.Errorf("stdout differs:\n%s", lineDiff(g, w))
	}
	if g, w := threadMaskAddresses(gotErr), threadMaskAddresses(wantErr); g != w {
		t.Errorf("stderr differs:\n%s", lineDiff(g, w))
	}
}

var threadAddressRE = regexp.MustCompile(` at 0x[0-9a-f]+`)

// threadMaskAddresses replaces the addresses of objects in s, which differ
// from run to run, with " at 0x?".
func threadMaskAddresses(s string) string {
	return threadAddressRE.ReplaceAllString(s, " at 0x?")
}

// cpythonThreadingFiles caches cpythonThreadingFile by the path of CPython.
var cpythonThreadingFiles sync.Map

// cpythonThreadingFile returns the file name of the threading module of
// CPython 3.15 (cpython), which the threading module of runThreadProgram
// takes, so that the frames of tracebacks name the same file.
func cpythonThreadingFile(t *testing.T) string {
	t.Helper()
	python := cpython(t)
	if f, ok := cpythonThreadingFiles.Load(python); ok {
		return f.(string)
	}
	cmd := exec.Command(python, "-P", "-s", "-B", "-c", "import threading; print(threading.__file__)")
	cmd.Env = cpytest.Env()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3: %v", err)
	}
	f := strings.TrimSpace(string(out))
	cpythonThreadingFiles.Store(python, f)
	return f
}

// threadTestTimeStart is the origin of the clock of the time stand-in.
var threadTestTimeStart = time.Now()

// threadTestModules are the stand-ins of runThreadProgram written in Go:
// time.monotonic and time.sleep, which releases the GIL while it sleeps,
// and _contextvars' Context.run, which calls its argument without a frame
// of its own, as CPython's does.
var threadTestModules = []PyMethodDef{
	{MlName: "monotonic", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, module Value) Value {
		return PyFloat_FromDouble(time.Since(threadTestTimeStart).Seconds())
	})},
	{MlName: "sleep", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, module, arg Value) Value {
		secs := PyFloat_AsDouble(ts, arg)
		if secs == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		save := PyEval_SaveThread(ts)
		time.Sleep(time.Duration(secs * float64(time.Second)))
		PyEval_RestoreThread(save)
		return Py_None
	})},
	{MlName: "call", MlFlags: METH_VARARGS | METH_KEYWORDS, MlMeth: methVarargsKw(func(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
		rest := PyTuple_GetSlice(ts, args.value(), 1, len(args.ObItem))
		if rest.IsNULL() {
			return NULL
		}
		return PyObject_Call(ts, args.ObItem[0], asTuple(rest), kwargs)
	})},
}

// threadTestStandIns is the source of the stand-ins of runThreadProgram
// written in Python, run in a module that has the functions of
// threadTestModules: the modules that threading imports and that orochi
// does not have yet (os, time, _contextvars and types).
const threadTestStandIns = `
import sys
def module(name, **attrs):
    m = type(sys)(name)
    for k, v in attrs.items():
        setattr(m, k, v)
    sys.modules[name] = m
    return m

module('os')
module('time', monotonic=monotonic, sleep=sleep)

class Context:
    run = call
module('_contextvars', Context=Context, copy_context=Context)
module('types', GenericAlias=type(list[int]))
`

// runThreadProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has _thread, _weakref, _collections and itertools, the
// stand-ins of threadTestStandIns, and _weakrefset and threading run from
// CPython's Lib (see checkThreadProgram). It returns what src wrote to the
// standard output and error, and the exit status of the -c command (1 when
// src raised an exception). A panic of the interpreter fails the test.
func runThreadProgram(t *testing.T, src string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	lib := testLibDir()
	weakrefset, err := os.ReadFile(filepath.Join(lib, "_weakrefset.py"))
	if err != nil {
		t.Fatal(err)
	}
	threading, err := os.ReadFile(filepath.Join(lib, "threading.py"))
	if err != nil {
		t.Fatal(err)
	}
	threadingFile := cpythonThreadingFile(t)
	var failure string
	status := 0
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, st := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(st) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", st.Func, st.ErrMsg, stderr.String())
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"_thread", PyInit__thread},
			{"_weakref", PyInit__weakref},
			{"_collections", PyInit__collections},
			{"itertools", PyInit_itertools},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		run := func(name, filename string, src []byte, funcs []PyMethodDef) bool {
			mod := PyImport_AddModuleRef(ts, name)
			if mod.IsNULL() {
				failure = name + ": " + formatExceptionForPanic(ts)
				return false
			}
			d := PyModule_GetDict(ts, mod)
			if funcs != nil && PyModule_AddFunctions(ts, mod, funcs) < 0 {
				failure = name + ": " + formatExceptionForPanic(ts)
				return false
			}
			co := Py_CompileStringExFlags(ts, src, filename, Py_file_input, nil, -1)
			if co.IsNULL() || PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts)) < 0 ||
				PyEval_EvalCode(ts, co, asDict(d), d).IsNULL() {
				failure = name + ": " + formatExceptionForPanic(ts)
				return false
			}
			return true
		}
		if !run("_lane_thread_standins", "<stand-ins>", []byte(threadTestStandIns), threadTestModules) ||
			!run("_weakrefset", filepath.Join(filepath.Dir(threadingFile), "_weakrefset.py"), weakrefset, nil) ||
			!run("threading", threadingFile, threading, nil) {
			return
		}
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) < 0 {
			status = 1
		}
		if Py_FinalizeEx(ts) < 0 {
			status = 120
		}
		// orochi: _Py_Finalize does not mark the thread states of the
		// daemon threads still running as shutting down yet, which makes
		// them end when they wait for the GIL: the test does it.
		for p := _PyThreadState_RemoveExcept(ts); p != nil; p = p.next {
			_PyThreadState_SetShuttingDown(p)
		}
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String(), status
}

func TestThreadModuleAttributes(t *testing.T) {
	checkThreadProgram(t, `import _thread
print(_thread.__name__)
print(_thread.__doc__)
print(sorted(n for n in dir(_thread) if not n.startswith('__')))
print(_thread.error is RuntimeError, _thread.LockType is _thread.lock)
print(_thread.TIMEOUT_MAX, _thread._NAME_MAXLEN)
print(_thread.daemon_threads_allowed(), _thread._is_main_interpreter(), _thread._count())
print(type(_thread.get_ident()), _thread.get_ident() == _thread._get_main_thread_ident())
print(_thread.get_native_id() > 0, _thread.get_ident() > 0)
for t in (_thread.lock, _thread.RLock, _thread._local, _thread._ThreadHandle, _thread._ExceptHookArgs):
    print(t.__name__, t.__qualname__, t.__module__, repr(t.__doc__))
for f in ('start_new_thread', 'start_new', 'start_joinable_thread', 'allocate_lock', 'exit', 'interrupt_main', 'get_ident', '_count', 'stack_size', '_excepthook', 'set_name', '_get_name', '_shutdown', '_make_thread_handle', '_get_main_thread_ident', 'daemon_threads_allowed'):
    print(f, getattr(_thread, f).__text_signature__)
`)
}

// threadShow defines show(label, f), which prints label and repr(f()), or
// the type and message of the exception f raises.
const threadShow = `
def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '->', type(e).__name__, e)
    else:
        print(label, repr(r))
`

func TestThreadLock(t *testing.T) {
	checkThreadProgram(t, `import _thread, _weakref as weakref`+threadShow+`
l = _thread.allocate_lock()
print(type(l) is _thread.lock, type(_thread.allocate()) is _thread.lock, type(_thread.lock()) is _thread.lock)
print(repr(l))
show('acquire', l.acquire)
print(repr(l), l.locked(), l.locked_lock())
show('acquire(False)', lambda: l.acquire(False))
show('acquire(0)', lambda: l.acquire(0))
show('acquire(blocking=False)', lambda: l.acquire(blocking=False))
show('acquire(timeout=0)', lambda: l.acquire(timeout=0))
show('acquire(timeout=0.01)', lambda: l.acquire(timeout=0.01))
show('acquire(True, 0.02)', lambda: l.acquire(True, 0.02))
show('acquire_lock(timeout=0.01)', lambda: l.acquire_lock(timeout=0.01))
show('release', l.release)
print(l.locked())
show('release again', l.release)
show('release_lock', l.release_lock)
show('acquire(False, 1)', lambda: l.acquire(False, 1))
show('acquire(False, -1)', lambda: (l.acquire(False, -1), l.release())[0])
show('acquire(timeout=-2)', lambda: l.acquire(timeout=-2))
show('acquire(timeout=-1)', lambda: (l.acquire(timeout=-1), l.release()))
show('acquire(timeout=1e20)', lambda: l.acquire(timeout=1e20))
show('acquire(timeout=float(TIMEOUT_MAX))', lambda: (l.acquire(timeout=_thread.TIMEOUT_MAX), l.release()))
show('acquire(timeout=nan)', lambda: l.acquire(timeout=float('nan')))
show('acquire(timeout=x)', lambda: l.acquire(timeout='x'))
show('acquire(blocking=[])', lambda: (l.acquire(blocking=[]), l.release()))
show('acquire(1, 2, 3)', lambda: l.acquire(1, 2, 3))
show('acquire(foo=1)', lambda: l.acquire(foo=1))
show('acquire(1, blocking=1)', lambda: l.acquire(1, blocking=1))
show('lock(1)', lambda: _thread.lock(1))
show('lock(a=1)', lambda: _thread.lock(a=1))
show('release(1)', lambda: l.release(1))
show('locked(1)', lambda: l.locked(1))
with l as v:
    print('with', v, l.locked())
print('after with', l.locked())
show('__enter__', l.__enter__)
show('__exit__', lambda: l.__exit__(None, None, None))
show('__exit__ unlocked', lambda: l.__exit__(1, 2, 3, 4))
l.acquire()
show('_at_fork_reinit', l._at_fork_reinit)
print(l.locked())
r = weakref.ref(l)
print(r() is l)
try:
    class L(_thread.lock):
        pass
except TypeError as e:
    print('subclass:', e)
show('l.x = 1', lambda: setattr(l, 'x', 1))
show('hash', lambda: hash(l) == hash(l))
print(l.acquire.__doc__)
print(l.release.__text_signature__, l.locked.__doc__)
print(l.__exit__.__doc__)
`)
}

func TestThreadRLock(t *testing.T) {
	checkThreadProgram(t, `import _thread, _weakref as weakref`+threadShow+`
me = _thread.get_ident()
def masked(r):
    return repr(r).replace('owner=%d ' % me, 'owner=ME ')
r = _thread.RLock()
print(masked(r), r.locked(), r._is_owned(), r._recursion_count())
show('acquire', r.acquire)
show('acquire again', lambda: r.acquire(timeout=1))
show('acquire(False)', lambda: r.acquire(False))
print(masked(r), r.locked(), r._is_owned(), r._recursion_count())
show('release', r.release)
show('release', r.release)
show('release', r.release)
print(masked(r), r.locked(), r._is_owned(), r._recursion_count())
show('release unowned', r.release)
show('_release_save unowned', r._release_save)
show('acquire(False, 1)', lambda: r.acquire(False, 1))
show('acquire(timeout=-2)', lambda: r.acquire(timeout=-2))
show('acquire(timeout=1e20)', lambda: r.acquire(timeout=1e20))
r.acquire(); r.acquire()
st = r._release_save()
print(st[0], st[1] == me, r.locked(), r._is_owned(), r._recursion_count())
show('_acquire_restore', lambda: r._acquire_restore(st))
print(masked(r), r._is_owned(), r._recursion_count())
st = r._release_save()
show('_acquire_restore((3, 7))', lambda: r._acquire_restore((3, 7)))
print(repr(r), r._is_owned(), r._recursion_count(), r.locked())
show('release foreign', r.release)
show('_release_save foreign', r._release_save)
show('_at_fork_reinit', r._at_fork_reinit)
print(repr(r))
show('_acquire_restore(1)', lambda: r._acquire_restore(1))
show('_acquire_restore((1,))', lambda: r._acquire_restore((1,)))
show('_acquire_restore((1, "x"))', lambda: r._acquire_restore((1, 'x')))
show('_acquire_restore(("x", 1))', lambda: r._acquire_restore(('x', 1)))
show('_acquire_restore((1, -1))', lambda: (r._acquire_restore((1, -1)), repr(r), r._at_fork_reinit())[1])
show('_acquire_restore((1, 2**64 + 5))', lambda: (r._acquire_restore((1, 2**64 + 5)), repr(r), r._at_fork_reinit())[1])
with r:
    with r:
        print('with', r._recursion_count())
print('after with', r._recursion_count(), r.locked())
show('__exit__ unowned', lambda: r.__exit__(None, None, None))
show('RLock(1, x=2)', lambda: type(_thread.RLock(1, x=2)))
class R(_thread.RLock):
    pass
x = R()
print(type(x).__name__, x.acquire(), x._is_owned(), masked(x).startswith('<locked __main__.R object owner=ME count=1'))
x.release()
print(weakref.ref(x)() is x)
print(r.acquire.__doc__)
print(r.locked.__doc__)
print(r._release_save.__doc__)
`)
}

func TestThreadStartNewThread(t *testing.T) {
	checkThreadProgram(t, `import _thread, sys`+threadShow+`
main = _thread.get_ident()
done = _thread.allocate_lock()
done.acquire()
out = []
def f(a, b, *, c=0):
    out.append((a, b, c, _thread.get_ident() != main, _thread._count()))
    done.release()
ident = _thread.start_new_thread(f, (1, 2), {'c': 3})
done.acquire()
print(out, type(ident) is int, ident != main)
ident2 = _thread.start_new(f, (4, 5))
done.acquire()
print(out[-1], ident2 != main)

# SystemExit and _thread.exit() end a thread silently.
def g():
    done.release()
    raise SystemExit(3)
_thread.start_new_thread(g, ())
done.acquire()
def h():
    done.release()
    _thread.exit()
_thread.start_new_thread(h, ())
done.acquire()
show('exit()', _thread.exit)
show('exit_thread()', _thread.exit_thread)

# Other exceptions go to sys.unraisablehook.
def hook(u):
    print('unraisable:', u.exc_type.__name__, u.exc_value, u.err_msg.replace(repr(boom), '<boom>'), u.object, file=sys.stdout)
    done.release()
sys.unraisablehook = hook
def boom():
    raise ValueError('boom')
_thread.start_new_thread(boom, ())
done.acquire()
sys.unraisablehook = sys.__unraisablehook__

# Thread identifiers of living threads are different.
lock = _thread.allocate_lock()
idents = []
gate = _thread.allocate_lock()
gate.acquire()
n = 5
def worker():
    with lock:
        idents.append(_thread.get_ident())
        if len(idents) == n:
            done.release()
    gate.acquire()
    gate.release()
    with lock:
        idents.append(None)
        if len(idents) == 2 * n:
            done.release()
for i in range(n):
    _thread.start_new_thread(worker, ())
done.acquire()
print(len(set(idents)), main in idents, _thread._count() == n)
gate.release()
done.acquire()

show('no args', lambda: _thread.start_new_thread(f))
show('4 args', lambda: _thread.start_new_thread(f, (), {}, 1))
show('not callable', lambda: _thread.start_new_thread(1, ()))
show('args list', lambda: _thread.start_new_thread(f, []))
show('kwargs list', lambda: _thread.start_new_thread(f, (), []))
`)
}

func TestThreadJoinableThread(t *testing.T) {
	checkThreadProgram(t, `import _thread`+threadShow+`
main = _thread.get_ident()
gate = _thread.allocate_lock()
gate.acquire()
out = []
def f():
    gate.acquire()
    out.append(_thread.get_ident())
h = _thread.start_joinable_thread(f)
print(type(h).__name__, type(h.ident), h.ident != main, h.is_done())
print(repr(h) == '<_thread._ThreadHandle object: ident=%d>' % h.ident)
show('join(0)', lambda: h.join(0))
show('join(0.01)', lambda: h.join(0.01))
show('join(None)?', lambda: h.is_done())
gate.release()
show('join()', h.join)
print(h.is_done(), out == [h.ident])
show('join again', lambda: h.join(None))
show('join(-1)', lambda: h.join(-1))
show('_set_done', h._set_done)

h2 = _thread._ThreadHandle()
print(repr(h2), h2.ident, h2.is_done())
show('join not started', h2.join)
show('_set_done not started', h2._set_done)
r = _thread.start_joinable_thread(f, handle=h2, daemon=False)
print(r is h2)
gate.release()
h2.join()
show('start twice', lambda: _thread.start_joinable_thread(f, handle=h2))

def selfjoin():
    try:
        me.join()
    except RuntimeError as e:
        out.append(str(e))
me = _thread.start_joinable_thread(selfjoin)
me.join()
print(out[-1])

show('not callable', lambda: _thread.start_joinable_thread(1))
show('bad handle', lambda: _thread.start_joinable_thread(f, handle=5))
show('handle None', lambda: type(_thread.start_joinable_thread(lambda: None, handle=None, daemon=0).join()))
show('no args', lambda: _thread.start_joinable_thread())
show('daemon=[]', lambda: _thread.start_joinable_thread(lambda: None, daemon=[]).join())
show('join(1, 2)', lambda: h.join(1, 2))
show('join(x)', lambda: h.join('x'))
show('join(timeout=1)', lambda: h.join(timeout=1))

m = _thread._make_thread_handle(main)
print(m.ident == main, m.is_done())
show('join main', m.join)
show('_make_thread_handle(x)', lambda: _thread._make_thread_handle('x'))
show('_make_thread_handle(-1)', lambda: _thread._make_thread_handle(-1))
show('_make_thread_handle(2**64)', lambda: _thread._make_thread_handle(2**64))
m2 = _thread._make_thread_handle(12345)
show('_set_done', m2._set_done)
print(m2.is_done(), m2.ident)
show('join done', m2.join)
`)
}

func TestThreadLocal(t *testing.T) {
	checkThreadProgram(t, `import _thread`+threadShow+`
done = _thread.allocate_lock()
done.acquire()
loc = _thread._local()
loc.x = 1
print(loc.x, loc.__dict__, type(loc).__name__)
seen = []
def f():
    seen.append(hasattr(loc, 'x'))
    loc.x = 2
    loc.y = 3
    seen.append(sorted(loc.__dict__.items()))
    done.release()
_thread.start_new_thread(f, ())
done.acquire()
print(seen, loc.x, hasattr(loc, 'y'), loc.__dict__)
show('local(1)', lambda: _thread._local(1))
show('local(a=1)', lambda: _thread._local(a=1))
show('set __dict__', lambda: setattr(loc, '__dict__', {}))
show('del __dict__', lambda: delattr(loc, '__dict__'))
show('del x', lambda: delattr(loc, 'x'))
show('del x again', lambda: delattr(loc, 'x'))
show('get x', lambda: loc.x)
print(loc.__class__ is _thread._local)

class L(_thread._local):
    def __init__(self, a, b=0):
        self.a = a
        self.b = b
        inits.append((a, b))
    def total(self):
        return self.a + self.b
inits = []
l2 = L(1, b=2)
def g():
    seen.append((l2.a, l2.b, l2.total()))
    l2.a = 10
    seen.append(l2.total())
    done.release()
_thread.start_new_thread(g, ())
done.acquire()
print(inits, seen[-2:], l2.total())

class Bad(_thread._local):
    n = 0
    def __init__(self):
        Bad.n += 1
        if Bad.n > 1:
            raise ValueError('init %d' % Bad.n)
b = Bad()
def h():
    try:
        b.x
    except ValueError as e:
        seen.append(str(e))
    try:
        b.x
    except ValueError as e:
        seen.append(str(e))
    done.release()
_thread.start_new_thread(h, ())
done.acquire()
print(seen[-2:])

class S(_thread._local):
    __slots__ = ()
print(S.__name__)
class W(_thread._local):
    pass
import _weakref
w = W()
print(_weakref.ref(w)() is w)
`)
}

func TestThreadExceptHook(t *testing.T) {
	// orochi: _PyErr_Display tries traceback._print_exception_bltin
	// first, which orochi cannot import yet, then prints the exception
	// itself to the file given (pythonrun_display.go). CPython's traceback
	// module prints to sys.stderr (sys.__stderr__ when it is None) and
	// shows the source lines of the -c command: the program prints to
	// sys.stderr only, and its tracebacks have frames of code with no
	// source.
	checkThreadProgram(t, `import _thread, sys`+threadShow+`
A = _thread._ExceptHookArgs
print(A.__name__, A.n_fields, A.n_sequence_fields, A.n_unnamed_fields)
a = A((ValueError, ValueError('x'), None, None))
print(a.exc_type, a.exc_value, a.exc_traceback, a.thread, len(a), a)
show('A(3 items)', lambda: A((1, 2, 3)))
show('_excepthook(5)', lambda: _thread._excepthook(5))
show('_excepthook(tuple)', lambda: _thread._excepthook((1, 2, 3, 4)))
class T:
    name = 'T-1'
    _stderr = None
show('hook', lambda: _thread._excepthook(A((ValueError, ValueError('bad value'), None, T()))))
show('SystemExit', lambda: _thread._excepthook(A((SystemExit, SystemExit(1), None, T()))))
ns = {}
exec(compile("def f():\n    try:\n        raise KeyError('k')\n    except KeyError as e:\n        return e\n", "<nofile>", "exec"), ns)
exc = ns['f']()
show('with traceback', lambda: _thread._excepthook(A((KeyError, exc, exc.__traceback__, T()))))
show('traceback on the exception', lambda: _thread._excepthook(A((KeyError, exc, None, T()))))
class Named:
    name = 42
show('name not a str', lambda: _thread._excepthook(A((ValueError, ValueError('v'), None, Named()))))
class Cap:
    def __init__(self):
        self.parts = []
    def write(self, s):
        self.parts.append(s)
        return len(s)
    def flush(self):
        pass
saved = sys.stderr
for thread in (None, object()):
    cap = sys.stderr = Cap()
    r = _thread._excepthook(A((ValueError, ValueError('v'), None, thread)))
    sys.stderr = saved
    print('no name', r, ''.join(cap.parts).replace(str(_thread.get_ident()), 'IDENT'))
sys.stderr = None
show('stderr None, thread None', lambda: _thread._excepthook(A((ValueError, ValueError('v'), None, None))))
show('stderr None, _stderr None', lambda: _thread._excepthook(A((ValueError, ValueError('v'), None, T()))))
class V:
    name = 'V-1'
show('stderr None, no _stderr', lambda: _thread._excepthook(A((ValueError, ValueError('v'), None, V()))))
sys.stderr = saved
class Bad:
    def write(self, s):
        raise OSError('write failed')
sys.stderr = Bad()
r = None
try:
    _thread._excepthook(A((ValueError, ValueError('v'), None, T())))
except OSError as e:
    r = e
sys.stderr = saved
print('write failed', r)
`)
}

func TestThreadMisc(t *testing.T) {
	checkThreadProgram(t, `import _thread`+threadShow+`
show('stack_size()', _thread.stack_size)
show('stack_size(100)', lambda: _thread.stack_size(100))
show('stack_size(-5)', lambda: _thread.stack_size(-5))
show('stack_size(53248 + 100)', lambda: _thread.stack_size(53248 + 100))
show('stack_size(1 << 20)', lambda: _thread.stack_size(1 << 20))
show('stack_size()', _thread.stack_size)
show('stack_size(0)', lambda: _thread.stack_size(0))
show('stack_size()', _thread.stack_size)
show('stack_size(x)', lambda: _thread.stack_size('x'))
show('stack_size(1, 2)', lambda: _thread.stack_size(1, 2))
done = _thread.allocate_lock()
done.acquire()
_thread.stack_size(1 << 20)
out = []
def f():
    out.append(_thread.stack_size())
    done.release()
_thread.start_new_thread(f, ())
done.acquire()
print(out)
_thread.stack_size(0)

show('interrupt_main(0)', lambda: _thread.interrupt_main(0))
show('interrupt_main(1000)', lambda: _thread.interrupt_main(1000))
show('interrupt_main(x)', lambda: _thread.interrupt_main('x'))
show('interrupt_main(1, 2)', lambda: _thread.interrupt_main(1, 2))

show('_get_name()', _thread._get_name)
show('set_name(main)', lambda: _thread.set_name('main'))
show('_get_name()', _thread._get_name)
show('set_name(long)', lambda: _thread.set_name('x' * 100))
show('_get_name()', _thread._get_name)
show('set_name(nonascii)', lambda: _thread.set_name('é€' * 30))
show('_get_name()', _thread._get_name)
show('set_name(surrogate)', lambda: _thread.set_name('a\udc80b'))
show('_get_name()', _thread._get_name)
show('set_name(nul)', lambda: _thread.set_name('a\0b'))
show('_get_name()', _thread._get_name)
show('set_name(1)', lambda: _thread.set_name(1))
show('set_name(name=x)', lambda: _thread.set_name(name='x'))
show('set_name(x, y)', lambda: _thread.set_name('x', 'y'))
show('set_name()', lambda: _thread.set_name())
show('set_name(nam=x)', lambda: _thread.set_name(nam='x'))
def g():
    out.append(_thread._get_name())
    _thread.set_name('worker')
    out.append(_thread._get_name())
    done.release()
_thread.start_new_thread(g, ())
done.acquire()
print(out[-2:], _thread._get_name())
_thread.set_name('')
show('_count', _thread._count)
show('_shutdown', _thread._shutdown)
show('get_native_id', lambda: _thread.get_native_id() == _thread.get_native_id())
`)
}

func TestThreadingThreads(t *testing.T) {
	checkThreadProgram(t, `import threading, _thread`+threadShow+`
results = []
lock = threading.Lock()
def work(n, *, scale=1):
    for i in range(1000):
        with lock:
            results.append(n * scale)
threads = [threading.Thread(target=work, args=(i,), kwargs={'scale': 10}, name='w%d' % i) for i in range(4)]
print([t.name for t in threads], [t.is_alive() for t in threads], threads[0].ident)
for t in threads:
    t.start()
for t in threads:
    t.join()
print(len(results), sorted(set(results)), [t.is_alive() for t in threads])
print(len(set(t.ident for t in threads)), all(t.ident != threading.get_ident() for t in threads))
print(all(t.native_id is not None for t in threads))
print(repr(threads[0]).startswith('<Thread(w0, stopped '))
print(threading.current_thread() is threading.main_thread(), threading.main_thread().name)
print(threading.active_count(), [t.name for t in threading.enumerate()])
print(threading.get_ident() == _thread.get_ident(), threading.main_thread().ident == _thread.get_ident())

# Names, current_thread and enumerate inside threads.
seen = []
def who():
    me = threading.current_thread()
    seen.append((me.name, me.daemon, me is threading.main_thread(), me in threading.enumerate(), _thread._get_name()))
t = threading.Thread(target=who)
t.start(); t.join()
t = threading.Thread(target=who, name='custom', daemon=True)
t.start(); t.join()
print(seen)

# A subclass with run().
class T(threading.Thread):
    def __init__(self, n):
        super(T, self).__init__()
        self.n = n
    def run(self):
        self.result = sum(range(self.n))
t = T(100)
t.start(); t.join()
print(t.result, t.name.startswith('Thread-'))

# join with a timeout, is_alive.
gate = threading.Event()
t = threading.Thread(target=gate.wait, name='waiter')
t.start()
t.join(0.01)
print(t.is_alive())
gate.set()
t.join()
print(t.is_alive())
show('join unstarted', threading.Thread().join)
show('join self', lambda: threading.current_thread().join())
show('start twice', t.start)
t = threading.Thread(target=lambda: None)
t.daemon = True
print(t.daemon)
t.start(); t.join()
show('set daemon of started', lambda: setattr(t, 'daemon', False))
print(threading.TIMEOUT_MAX == _thread.TIMEOUT_MAX, threading.stack_size())
`)
}

func TestThreadingSynchronization(t *testing.T) {
	checkThreadProgram(t, `import threading`+threadShow+`
# Condition: a bounded producer and consumer.
cond = threading.Condition()
items = []
consumed = []
def producer():
    for i in range(20):
        with cond:
            while len(items) >= 3:
                cond.wait()
            items.append(i)
            cond.notify_all()
def consumer():
    for i in range(20):
        with cond:
            while not items:
                cond.wait()
            consumed.append(items.pop(0))
            cond.notify_all()
ts = [threading.Thread(target=producer), threading.Thread(target=consumer)]
for t in ts: t.start()
for t in ts: t.join()
print(consumed)
with cond:
    print('wait timeout', cond.wait(0.01))
    print('wait_for', cond.wait_for(lambda: True), cond.wait_for(lambda: 0, timeout=0.01))
show('wait unowned', lambda: cond.wait(0))
show('notify unowned', cond.notify)

# Condition over an RLock held twice.
rc = threading.Condition(threading.RLock())
flag = []
def setter():
    with rc:
        flag.append(1)
        rc.notify()
with rc:
    with rc:
        t = threading.Thread(target=setter)
        t.start()
        while not flag:
            rc.wait()
        print('rlock wait', flag, rc._is_owned())
t.join()

# Event.
ev = threading.Event()
print(ev.is_set(), ev.wait(0.01))
def later():
    ev.set()
t = threading.Thread(target=later)
t.start()
print(ev.wait(), ev.is_set())
t.join()
ev.clear()
print(ev.is_set())

# Semaphores.
sem = threading.Semaphore(2)
active = []
peak = []
plock = threading.Lock()
def limited(i):
    with sem:
        with plock:
            active.append(i)
            peak.append(len(active))
        ev2.wait(0.005)
        with plock:
            active.remove(i)
ev2 = threading.Event()
ts = [threading.Thread(target=limited, args=(i,)) for i in range(6)]
for t in ts: t.start()
for t in ts: t.join()
print(max(peak) <= 2, len(peak))
b = threading.BoundedSemaphore(1)
print(b.acquire(), b.acquire(False), b.acquire(timeout=0.01))
b.release()
show('bounded over-release', b.release)
show('Semaphore(-1)', lambda: threading.Semaphore(-1))

# Barrier.
bar = threading.Barrier(3)
out = []
olock = threading.Lock()
def party(i):
    r = bar.wait()
    with olock:
        out.append(r)
ts = [threading.Thread(target=party, args=(i,)) for i in range(3)]
for t in ts: t.start()
for t in ts: t.join()
print(sorted(out), bar.n_waiting, bar.broken)
bar2 = threading.Barrier(2, timeout=0.01)
show('barrier timeout', bar2.wait)
print(bar2.broken)

# Timer.
fired = threading.Event()
tm = threading.Timer(0.01, fired.set)
tm.start()
print(fired.wait(5), tm.is_alive() in (True, False))
tm.join()
tm2 = threading.Timer(10, fired.clear)
tm2.start()
tm2.cancel()
tm2.join()
print(fired.is_set())

# RLock through threading.
r = threading.RLock()
print(type(r).__name__, r.acquire(), r.acquire(), r._recursion_count())
r.release(); r.release()
show('release unowned', r.release)
def other():
    out.append(r.acquire(blocking=False))
r.acquire()
t = threading.Thread(target=other)
t.start(); t.join()
r.release()
print(out[-1])
`)
}

func TestThreadingLocalAndHooks(t *testing.T) {
	checkThreadProgram(t, `import threading, sys`+threadShow+`
data = threading.local()
data.x = 'main'
out = []
def f(n):
    out.append(getattr(data, 'x', None))
    data.x = n
    out.append(data.x)
ts = [threading.Thread(target=f, args=(i,)) for i in range(3)]
for t in ts:
    t.start()
    t.join()
print(out, data.x)

class MyLocal(threading.local):
    initial = 'class'
    def __init__(self, v):
        self.v = v
loc = MyLocal(7)
def g():
    out.append((loc.v, loc.initial))
    loc.v = 8
t = threading.Thread(target=g)
t.start(); t.join()
print(out[-1], loc.v)

# Exceptions of threads go to threading.excepthook.
def boom():
    raise ValueError('boom')
def hook(args):
    print('hook:', args.exc_type.__name__, args.exc_value, args.thread.name, args.exc_traceback is not None)
threading.excepthook = hook
t = threading.Thread(target=boom, name='B')
t.start(); t.join()
def quiet():
    raise SystemExit(5)
t = threading.Thread(target=quiet, name='Q')
t.start(); t.join()
print('after SystemExit', t.is_alive())

# The default hook writes to sys.stderr.
threading.excepthook = threading.__excepthook__
print(threading.excepthook is threading.__excepthook__)
class Cap:
    def __init__(self):
        self.parts = []
    def write(self, s):
        self.parts.append(s)
        return len(s)
    def flush(self):
        pass
cap = Cap()
sys.stderr = cap
t = threading.Thread(target=boom, name='D')
t.start(); t.join()
sys.stderr = sys.__stderr__
lines = ''.join(cap.parts).splitlines()
print(lines[0], '|', lines[1], '|', lines[-1])

# A hook that raises goes to sys.excepthook.
def badhook(args):
    raise KeyError('in hook')
threading.excepthook = badhook
def syshook(tp, val, tb):
    print('sys.excepthook:', tp.__name__, val)
sys.excepthook = syshook
t = threading.Thread(target=boom, name='E')
t.start(); t.join()
sys.excepthook = sys.__excepthook__
threading.excepthook = threading.__excepthook__

# settrace and setprofile hooks are installed in new threads.
print(threading.gettrace(), threading.getprofile())
`)
}

func TestThreadingShutdown(t *testing.T) {
	checkThreadProgram(t, `import threading, _thread
# A non-daemon thread still running when the program ends is waited for;
# a daemon thread is not.
gate = threading.Event()
blocked = threading.Lock()
blocked.acquire()
def slow():
    gate.wait()
    print('non-daemon thread done')
def forever():
    print('daemon started')
    blocked.acquire()
    print('never')
d = threading.Thread(target=forever, daemon=True)
d.start()
t = threading.Thread(target=slow)
t.start()
def release():
    gate.set()
threading.Timer(0.02, release).start()
print('main done', _thread._count() >= 2)
`)
}

// TestThreadImportable imports _thread through the import system, which
// importlib._bootstrap._setup imports first (its _thread, _warnings and
// _weakref). It is skipped while importlib cannot be installed.
func TestThreadImportable(t *testing.T) {
	it := newImportTest(t, false)
	ts := it.ts
	mod := PyImport_ImportModule(ts, "_thread")
	if mod.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if _, ok := asModule(mod).mdState.(*thread_module_state); !ok || asModule(mod).mdDef != &thread_module {
		t.Fatal("import _thread did not make the module of threadmodule.go")
	}
	src := `import _thread, sys
import _frozen_importlib as _bootstrap
assert _bootstrap._thread is sys.modules['_thread'] is _thread, _bootstrap._thread
assert _thread.__spec__.origin == 'built-in', _thread.__spec__
lock = _bootstrap._ModuleLock('m')
assert lock.acquire() and lock.release() is None
`
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts)) < 0 ||
		PyRun_StringFlags(ts, []byte(src), Py_file_input, globals, globals, nil).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
}

// TestThreadUnraisable checks the report of an exception that ends a
// thread of _thread.start_new_thread: sys.unraisablehook's default hook
// prints it, which the program waits for.
func TestThreadUnraisable(t *testing.T) {
	checkThreadProgram(t, `import _thread, sys
done = _thread.allocate_lock()
done.acquire()
def hook(u):
    sys.__unraisablehook__(u)
    sys.stderr.flush()
    done.release()
sys.unraisablehook = hook
def boom(a, *, b):
    raise ValueError('boom %s %s' % (a, b))
_thread.start_new_thread(boom, (1,), {'b': 2})
done.acquire()
class Callable:
    def __call__(self):
        raise KeyError('k')
    def __repr__(self):
        return '<Callable>'
_thread.start_new_thread(Callable(), ())
done.acquire()
_thread.start_new_thread(boom, ())
done.acquire()
print('end')
`)
}

// TestThreadRLockSubclassArguments checks which arguments RLock.__new__
// refuses: those of a subclass with an __init__ of its own go to it.
func TestThreadRLockSubclassArguments(t *testing.T) {
	checkThreadProgram(t, `import _thread`+threadShow+`
class A(_thread.RLock):
    def __init__(self, a, *, b):
        self.args = a, b
x = A(1, b=2)
print(x.args, x.acquire(), x.locked(), x.release())
show('A()', lambda: A())
class B(_thread.RLock):
    pass
show('B(1)', lambda: B(1))
show('B(x=1)', lambda: B(x=1))
class C(A):
    pass
print(C(3, b=4).args)
class D(_thread.RLock):
    def __new__(cls, *args, **kwargs):
        return super().__new__(cls)
show('D(1)', lambda: type(D(1)).__name__)
show('D(x=1)', lambda: type(D(x=1)).__name__)
del A.__init__
show('A(1, b=2)', lambda: A(1, b=2))
show('RLock.__new__(A, 1)', lambda: _thread.RLock.__new__(A, 1))
show('RLock(1)', lambda: _thread.RLock(1))
show('RLock(x=1)', lambda: _thread.RLock(x=1))
show('lock(1)', lambda: _thread.lock(1))
show('lock(x=1)', lambda: _thread.lock(x=1))
`)
}
