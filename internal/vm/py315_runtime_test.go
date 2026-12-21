package vm

import (
	"bytes"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// runtimeShow defines show(), which prints what a call returns or raises,
// so that the programs below compare results and error messages with
// CPython's.
const runtimeShow = `
def show(label, f, *a, **k):
    try:
        r = f(*a, **k)
    except BaseException as e:
        print(label, 'raises', type(e).__name__, e)
    else:
        print(label, 'returns', repr(r))
`

func TestRuntimeGCStatsFields(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import gc
st = gc.get_stats()
print(len(st))
for d in st:
    print(list(d), [type(v).__name__ for v in d.values()])
infos = []
def cb(phase, info):
    infos.append((phase, dict(info)))
gc.callbacks.append(cb)
gc.collect(0)
gc.callbacks.remove(cb)
for phase, info in infos[:2]:
    print(phase, list(info), [type(v).__name__ for v in info.values()], info['generation'])
print(gc.get_stats()[0]['duration'] > 0.0)
`)
}

func TestRuntimeAbcInstanceCheckWithoutClass(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import abc, collections.abc

class A(abc.ABC):
    pass

class NoClass:
    @property
    def __class__(self):
        raise AttributeError('no class here')

class BadClass:
    @property
    def __class__(self):
        raise ValueError('bad class')

class Sized2:
    def __len__(self):
        return 0
    @property
    def __class__(self):
        raise AttributeError('x')

show('A', isinstance, NoClass(), A)
show('A bad', isinstance, BadClass(), A)
show('Sized', isinstance, Sized2(), collections.abc.Sized)
show('Hashable', isinstance, NoClass(), collections.abc.Hashable)
show('A.__instancecheck__', A.__instancecheck__, NoClass())
show('object', isinstance, NoClass(), object)
`)
}

func TestRuntimeDequeCopyMaxlen(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import collections, copy

class D(collections.deque):
    pass

for n in (0, 5, 2**31 - 1, 2**31, 2**32 + 7, 2**40, 2**62):
    d = collections.deque([1, 2, 3], maxlen=n)
    show('copy %d' % n, lambda: copy.copy(d).maxlen)
    show('dunder %d' % n, lambda: d.__copy__().maxlen)
    e = D([1, 2], maxlen=n)
    show('sub %d' % n, lambda: (type(copy.copy(e)).__name__, copy.copy(e).maxlen, list(copy.copy(e))))
show('nomax', lambda: copy.copy(collections.deque([1])).maxlen)
`)
}

func TestRuntimeCSVDialectAttributeErrors(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import csv

class Partial:
    delimiter = ';'
    quotechar = '"'
    lineterminator = '\n'
    quoting = csv.QUOTE_MINIMAL
    skipinitialspace = False
    strict = False

class Missing:
    delimiter = ';'

class Boom:
    delimiter = ';'
    @property
    def doublequote(self):
        raise RuntimeError('boom doublequote')

class BoomLast:
    delimiter = ';'
    quotechar = '"'
    @property
    def strict(self):
        raise KeyError('boom strict')

class AttrErr:
    delimiter = ';'
    @property
    def escapechar(self):
        raise AttributeError('absent')

def mk(dialect, **kw):
    r = csv.reader([], dialect, **kw)
    d = r.dialect
    return (d.delimiter, d.doublequote, d.escapechar, d.quotechar, d.quoting, d.skipinitialspace, d.strict)

show('partial', mk, Partial())
show('missing', mk, Missing())
show('boom', mk, Boom())
show('boom last', mk, BoomLast())
show('attr err', mk, AttrErr())
show('boom with kw', mk, Boom(), doublequote=False)
show('writer boom', csv.writer, [], Boom())
show('register', csv.register_dialect, 'xx', Boom())
`)
}

func TestRuntimeNamespaceOrdering(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import types
from types import SimpleNamespace as NS

a, b = NS(x=1), NS(x=2)
for name, f in (('lt', lambda: a < b), ('le', lambda: a <= b), ('gt', lambda: a > b),
                ('ge', lambda: a >= b), ('eq', lambda: a == NS(x=1)), ('ne', lambda: a != b),
                ('eq other', lambda: a == {'x': 1}), ('lt dict', lambda: a < {'x': 2}),
                ('lt empty', lambda: NS() < NS()), ('ge empty', lambda: NS() >= NS())):
    show(name, f)

class Sub(NS):
    pass

show('sub lt', lambda: Sub(x=1) < a)
show('sub eq', lambda: Sub(x=1) == a)
show('sub ne', lambda: Sub(x=1) != a)
class Rev:
    def __gt__(self, other):
        return 'reflected gt'
    def __ge__(self, other):
        return 'reflected ge'
show('refl lt', lambda: a < Rev())
show('refl le', lambda: a <= Rev())
`)
}

func TestRuntimeOpcodeNoSpecializationFT(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import _opcode
print(hasattr(_opcode, 'ENABLE_SPECIALIZATION_FT'))
print('ENABLE_SPECIALIZATION' in dir(_opcode), 'ENABLE_SPECIALIZATION_FT' in dir(_opcode))
show('attr', lambda: _opcode.ENABLE_SPECIALIZATION_FT)
print([n for n in dir(_opcode) if n.startswith('ENABLE')])
`)
}

func TestRuntimeCellDoc(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import types
print(repr(types.CellType.__doc__))
print(repr(types.CellType.__text_signature__))
def f():
    x = 1
    return lambda: x
c = f().__closure__[0]
print(repr(type(c).__doc__))
`)
}

func TestRuntimeInterpConfigSurrogate(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import _interpreters as I

def create_with(**kw):
    cfg = I.new_config('isolated')
    for k, v in kw.items():
        setattr(cfg, k, v)
    interp = I.create(cfg)
    I.destroy(interp)
    return 'created'

show('lone surrogate', create_with, gil='\ud800')
show('trailing surrogate', create_with, gil='own\ud800')
show('low surrogate', create_with, gil='\udfff')
show('int', create_with, gil=5)
show('own', create_with, gil='own')
show('bogus', create_with, gil='bogus')
show('empty', create_with, gil='')
`)
}

// importTimeLines runs src with -X importtime=2 and returns the lines of the
// standard error that name a module whose name has a lone surrogate, with
// their timings replaced, so that they compare.
func importTimeLines(stderr string) string {
	timings := regexp.MustCompile(`^import time:\s+(\d+|cached)\s+\|\s+(\d+|cached)\s+\|`)
	var kept []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, "udc") || strings.Contains(line, "?") {
			kept = append(kept, timings.ReplaceAllString(line, "import time: T | T |"))
		}
	}
	return strings.Join(kept, "\n")
}

func TestRuntimeImportTimeSurrogateName(t *testing.T) {
	const src = `
import sys
sys.modules['a\udcffb'] = type(sys)('cached')
__import__('a\udcffb')
try:
    __import__('q\udcffz')
except ImportError as e:
    print(type(e).__name__)
`
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-X", "importtime=2", "-c", src)
	cmd.Env = cpytest.Env()
	var wantErr, wantOut bytes.Buffer
	cmd.Stderr = &wantErr
	cmd.Stdout = &wantOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("python3: %v\n%s", err, wantErr.String())
	}
	var gotOut, gotErr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-X", "importtime=2", "-c", src},
		strings.NewReader(""), &gotOut, &gotErr)
	if processExitStatus(status) != 0 {
		t.Fatalf("exit status %d\n%s", processExitStatus(status), gotErr.String())
	}
	want, got := importTimeLines(wantErr.String()), importTimeLines(gotErr.String())
	if !strings.Contains(want, `a\udcffb`) || !strings.Contains(want, `q\udcffz`) {
		t.Fatalf("CPython printed other lines:\n%s", want)
	}
	if got != want {
		t.Errorf("-X importtime lines differ:\n got:\n%s\nwant:\n%s", got, want)
	}
	if gotOut.String() != wantOut.String() {
		t.Errorf("stdout %q, want %q", gotOut.String(), wantOut.String())
	}
}

func TestRuntimeGetpathWarnSurrogate(t *testing.T) {
	ts := newTestThreadState(t)
	// A path made of bytes that are not UTF-8 decodes to lone surrogates
	// (surrogateescape), which the warning cannot encode.
	msg := PyUnicode_DecodeUTF8(ts, "\xff", cstr("surrogateescape"))
	if msg.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	args := asTuple(PyTuple_Pack(msg))
	if v := getpath_warn(ts, NULL, args); !v.IsNULL() {
		t.Fatalf("getpath_warn of a lone surrogate returned %v, want an exception", v)
	}
	if !PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
		t.Errorf("getpath_warn raised %s, want UnicodeEncodeError", formatExceptionForPanic(ts))
	}
	PyErr_Clear(ts)
	ok := PyUnicode_FromString("fine")
	if v := getpath_warn(ts, NULL, asTuple(PyTuple_Pack(ok))); v.IsNULL() {
		t.Errorf("getpath_warn of an ASCII message raised %s", formatExceptionForPanic(ts))
	}
}

func TestRuntimeStrerror(t *testing.T) {
	ts := newTestThreadState(t)
	for _, test := range []struct {
		code int
		want string
	}{
		{2, "No such file or directory"},
		{13, "Permission denied"},
	} {
		v := _Py_strerror(ts, test.code)
		if v.IsNULL() {
			t.Fatalf("_Py_strerror(%d) raised %s", test.code, formatExceptionForPanic(ts))
		}
		if got := PyUnicode_AsUTF8(asStr(v)); got != test.want {
			t.Errorf("_Py_strerror(%d) = %q, want %q", test.code, got, test.want)
		}
	}
	// Every code gives a str, as os.strerror does for the codes that
	// the C library does not know.
	for _, code := range []int{0, 100000, -1} {
		if v := _Py_strerror(ts, code); v.IsNULL() || !PyUnicode_Check(v) {
			t.Errorf("_Py_strerror(%d) did not return a str", code)
		}
	}
	checkSameAsCPython(t, runtimeShow+`
import os
for code in (0, 1, 2, 13, 22, 35, 60, 100000, -1):
    show(code, os.strerror, code)
`)
}

func TestRuntimeLockPythonLockAtFinalization(t *testing.T) {
	ts := newTestThreadState(t)
	var m PyMutex
	PyMutex_Lock(nil, &m)
	// Not finalizing: a timed wait of a lock that others hold times out.
	if r := _PyMutex_LockTimed(ts, &m, PyTime_t(1000*1000), _PY_LOCK_PYTHONLOCK|_PY_LOCK_DETACH); r != PY_LOCK_FAILURE {
		t.Fatalf("a timed wait of a held lock gave %d, want PY_LOCK_FAILURE", r)
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("a timeout raised %s", formatExceptionForPanic(ts))
	}
	// At the finalization of the interpreter the thread that finalizes it
	// holds the only thread state that can run, so a wait for a lock that
	// is held would hang: it raises instead.
	_PyRuntimeState_SetFinalizing(ts.interp.runtime, ts)
	defer _PyRuntimeState_SetFinalizing(ts.interp.runtime, nil)
	if r := _PyMutex_LockTimed(ts, &m, -1, _PY_LOCK_PYTHONLOCK|_PY_LOCK_DETACH); r != PY_LOCK_FAILURE {
		t.Fatalf("a wait at finalization gave %d, want PY_LOCK_FAILURE", r)
	}
	if !PyErr_ExceptionMatches(ts, PyExc_PythonFinalizationError) {
		t.Fatalf("a wait at finalization raised %s", formatExceptionForPanic(ts))
	}
	PyErr_Clear(ts)
	// Without the flag nothing is raised: the lock times out.
	if r := _PyMutex_LockTimed(ts, &m, PyTime_t(1000*1000), _PY_LOCK_DETACH); r != PY_LOCK_FAILURE || PyErr_Occurred(ts) != nil {
		t.Errorf("a timed wait without the flag gave %d", r)
	}
	// The lock of a free mutex is taken at once.
	PyMutex_Unlock(&m)
	if r := _PyMutex_LockTimed(ts, &m, -1, _PY_LOCK_PYTHONLOCK|_PY_LOCK_DETACH); r != PY_LOCK_ACQUIRED {
		t.Errorf("the lock of a free mutex gave %d", r)
	}
}

func TestRuntimeTaskTransferAtDelete(t *testing.T) {
	ts := newTestThreadState(t)
	interp := ts.interp
	ts2 := PyThreadState_New(interp)
	PyThreadState_Clear(ts2)
	// A finalizer that runs while the thread state is cleared, or after,
	// may register a task with it: PyThreadState_Delete moves the task to
	// the interpreter's list.
	node := &asyncioTaskNode{}
	asyncioLListInsertTail(&ts2.asyncioTasksHead, node)
	PyThreadState_Delete(ts2)
	if asyncioLListEmpty(&interp.asyncioTasksHead) || interp.asyncioTasksHead.next != node {
		t.Errorf("the task registered after PyThreadState_Clear was not moved to the interpreter's list")
	}
	if !asyncioLListEmpty(&ts2.asyncioTasksHead) {
		t.Errorf("the thread state keeps its tasks")
	}
}
