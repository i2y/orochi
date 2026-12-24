package vm

// Tests of the subinterpreters of a run (pylifecycle.go, pystate.go,
// interpconfig.go): Py_NewInterpreterFromConfig and Py_EndInterpreter with
// their own GIL and with the main interpreter's, made one after another
// and at once on goroutines of their own, swapping thread states on one
// goroutine, finalize_subinterpreters, the interpreter IDs, the dict form
// of the configuration, and what goes with the thread from one interpreter
// to the next (the context of a Run and its cancellation) or is the run's
// (the embedder's audit hook).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// lockedBuffer is a bytes.Buffer for the standard streams of a run whose
// interpreters write at once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newSubinterpRun starts a run with the isolated configuration (-I) and
// returns its main thread state, which holds the GIL, and the output of
// its standard streams. The run is finalized when the test ends, unless
// the test did it.
func newSubinterpRun(t *testing.T) (*ThreadState, *lockedBuffer) {
	t.Helper()
	out := &lockedBuffer{}
	return newSubinterpRunWith(t, strings.NewReader(""), out, out.String), out
}

// newSubinterpRunWith is newSubinterpRun with stdin for the standard input
// and out for the standard output and error, whose text output returns;
// setup changes the configuration of the run.
func newSubinterpRunWith(t *testing.T, stdin io.Reader, out io.Writer, output func() string,
	setup ...func(*PyConfig)) *ThreadState {
	t.Helper()
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = stdin
	config.Stdout = out
	config.Stderr = out
	config.WriteBytecode = 0
	for _, f := range setup {
		f(&config)
	}
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, output())
	}
	t.Cleanup(func() {
		if ts.interp.runtime.initialized != 0 {
			if !_PyThreadState_IsAttached(ts) {
				t.Errorf("the main thread state is not attached at the end of the test")
				return
			}
			Py_FinalizeEx(ts)
		}
		if t.Failed() {
			t.Logf("the run's output:\n%s", output())
		}
	})
	return ts
}

// subinterpExec runs src in the __main__ module of the interpreter of ts,
// which is attached, and returns the exception it raised, as "Type:
// message", or "".
func subinterpExec(ts *ThreadState, src string) string {
	m := PyImport_AddModuleRef(ts, "__main__")
	if !m.IsNULL() {
		d := PyModule_GetDict(ts, m)
		if !PyRun_StringFlags(ts, []byte(src), Py_file_input, d, d, nil).IsNULL() {
			return ""
		}
	}
	s := formatExceptionForPanic(ts)
	PyErr_Clear(ts)
	return s
}

// subinterpEval returns str() of the expression expr in the __main__
// module of the interpreter of ts.
func subinterpEval(t *testing.T, ts *ThreadState, expr string) string {
	t.Helper()
	m := PyImport_AddModuleRef(ts, "__main__")
	if m.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	d := PyModule_GetDict(ts, m)
	v := PyRun_StringFlags(ts, []byte(expr), Py_eval_input, d, d, nil)
	if v.IsNULL() {
		t.Fatalf("%s: %s", expr, formatExceptionForPanic(ts))
	}
	s := PyObject_Str(ts, v)
	if s.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	return PyUnicode_AsUTF8(asStr(s))
}

// newSubinterp makes a subinterpreter of the run of caller with config,
// and returns its thread state, attached in place of caller's.
func newSubinterp(t *testing.T, caller *ThreadState, config PyInterpreterConfig) *ThreadState {
	t.Helper()
	var sub *ThreadState
	status := Py_NewInterpreterFromConfig(caller, &sub, &config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("Py_NewInterpreterFromConfig: %s: %s", status.Func, status.ErrMsg)
	}
	return sub
}

// subinterpIDs returns the IDs of the interpreters of runtime, newest
// first.
func subinterpIDs(runtime *_PyRuntimeState) []int64 {
	HEAD_LOCK(runtime)
	defer HEAD_UNLOCK(runtime)
	var ids []int64
	for interp := runtime.interpreters.head; interp != nil; interp = interp.next {
		ids = append(ids, interp.id)
	}
	return ids
}

// subinterpWork is code that a subinterpreter runs: imports of modules
// with state, threads, exceptions and a collection.
const subinterpWork = `
import collections, functools, itertools, json, re, struct, array, io
import math, operator, string, textwrap, enum, dataclasses, weakref, gc
import threading, queue, decimal, datetime, random, hashlib, _thread

@dataclasses.dataclass
class Point:
    x: int
    y: int

counts = collections.Counter(re.findall(r"\w+", "a b a c b a"))
assert counts.most_common(1) == [("a", 3)], counts
data = json.loads(json.dumps({"p": [Point(1, 2).x, Point(3, 4).y]}))
assert data == {"p": [1, 4]}, data
assert struct.unpack("<i", struct.pack("<i", -5)) == (-5,)
assert array.array("i", range(5)).tolist() == [0, 1, 2, 3, 4]
assert str(decimal.Decimal(1) / decimal.Decimal(8)) == "0.125"
assert hashlib.sha256(b"x").hexdigest().startswith("2d711642")
assert functools.reduce(operator.add, itertools.islice(itertools.count(), 10)) == 45
random.seed(1)
assert len({random.random() for _ in range(10)}) == 10

q = queue.Queue()
def worker(n):
    q.put(sum(range(n)))
threads = [threading.Thread(target=worker, args=(n,)) for n in range(1, 5)]
for th in threads:
    th.start()
for th in threads:
    th.join()
assert sorted(q.get() for _ in range(4)) == [0, 1, 3, 6]

try:
    {}["missing"]
except KeyError as e:
    caught = e
assert caught.args == ("missing",)
gc.collect()
is_main = _thread._is_main_interpreter()
`

func TestSubinterpLifecycle(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	if !_Py_IsMainInterpreter(main.interp) || main.interp.id != 0 ||
		_PyInterpreterState_GetWhence(main.interp) != _PyInterpreterState_WHENCE_RUNTIME {
		t.Fatalf("the main interpreter: main %v, id %d, whence %d", _Py_IsMainInterpreter(main.interp),
			main.interp.id, _PyInterpreterState_GetWhence(main.interp))
	}
	var mainConfig PyInterpreterConfig
	_PyInterpreterConfig_InitFromState(&mainConfig, main.interp)
	wantMain := _PyInterpreterConfig_LEGACY_INIT()
	wantMain.Gil = PyInterpreterConfig_OWN_GIL
	if mainConfig != wantMain {
		t.Errorf("the main interpreter's configuration: %+v, want %+v", mainConfig, wantMain)
	}

	for i, config := range []PyInterpreterConfig{_PyInterpreterConfig_INIT(), _PyInterpreterConfig_LEGACY_INIT()} {
		sub := newSubinterp(t, main, config)
		interp := sub.interp
		if _PyThreadState_IsAttached(main) || !_PyThreadState_IsAttached(sub) {
			t.Fatalf("after Py_NewInterpreterFromConfig: main attached %v, sub attached %v",
				_PyThreadState_IsAttached(main), _PyThreadState_IsAttached(sub))
		}
		if _Py_IsMainInterpreter(interp) || interp.runtime != runtime || interp.id != int64(i+1) ||
			_PyInterpreterState_GetWhence(interp) != _PyInterpreterState_WHENCE_CAPI ||
			!_PyInterpreterState_IsReady(interp) {
			t.Errorf("subinterpreter %d: main %v, id %d, whence %d", i, _Py_IsMainInterpreter(interp),
				interp.id, _PyInterpreterState_GetWhence(interp))
		}
		if got := subinterpIDs(runtime); fmt.Sprint(got) != fmt.Sprint([]int64{int64(i + 1), 0}) {
			t.Errorf("the run's interpreters: %v", got)
		}
		var got PyInterpreterConfig
		_PyInterpreterConfig_InitFromState(&got, interp)
		if got != config {
			t.Errorf("subinterpreter %d runs with %+v, want %+v", i, got, config)
		}
		ownGil := config.Gil == PyInterpreterConfig_OWN_GIL
		if (interp.ceval.gil == main.interp.ceval.gil) == ownGil || (interp.ceval.ownGil != 0) != ownGil {
			t.Errorf("subinterpreter %d: own GIL %v, shares the main interpreter's %v", i,
				interp.ceval.ownGil, interp.ceval.gil == main.interp.ceval.gil)
		}
		if interp.modules == main.interp.modules || interp.builtins == main.interp.builtins ||
			interp.sysdict == main.interp.sysdict {
			t.Errorf("subinterpreter %d shares the main interpreter's modules", i)
		}
		// The thread is the main thread, which does not handle signals
		// outside the main interpreter.
		if !_Py_IsMainThread(sub) || _Py_ThreadCanHandleSignals(sub, interp) {
			t.Errorf("subinterpreter %d: main thread %v, handles signals %v", i,
				_Py_IsMainThread(sub), _Py_ThreadCanHandleSignals(sub, interp))
		}

		if e := subinterpExec(sub, subinterpWork); e != "" {
			t.Fatalf("subinterpreter %d: %s", i, e)
		}
		if got := subinterpEval(t, sub, "is_main"); got != "False" {
			t.Errorf("_thread._is_main_interpreter() in subinterpreter %d: %s", i, got)
		}
		if e := subinterpExec(sub, "raise ValueError('boom')"); e != "ValueError: boom" {
			t.Errorf("subinterpreter %d raised %q", i, e)
		}

		Py_EndInterpreter(sub)
		if _PyThreadState_IsAttached(sub) || interp.threads.head != nil {
			t.Errorf("subinterpreter %d: its thread state is still attached or listed", i)
		}
		if _PyThreadState_Swap(runtime, nil, main) != nil {
			t.Fatal("_PyThreadState_Swap returned a thread state for none")
		}
		if got := subinterpIDs(runtime); fmt.Sprint(got) != "[0]" {
			t.Errorf("the run's interpreters after Py_EndInterpreter: %v", got)
		}
		if e := subinterpExec(main, "x = 1 + 1"); e != "" {
			t.Fatalf("the main interpreter after subinterpreter %d: %s", i, e)
		}
		if got := subinterpEval(t, main, "x"); got != "2" {
			t.Errorf("the main interpreter's x: %s", got)
		}
	}
}

func TestSubinterpSequential(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	for i := 0; i < 5; i++ {
		sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
		if sub.interp.id != int64(i+1) {
			t.Errorf("subinterpreter %d has ID %d", i, sub.interp.id)
		}
		if e := subinterpExec(sub, fmt.Sprintf("import sys, json\nn = %d\nassert json.loads('[%d]') == [n]", i, i)); e != "" {
			t.Fatalf("subinterpreter %d: %s", i, e)
		}
		Py_EndInterpreter(sub)
		_PyThreadState_Swap(runtime, nil, main)
	}
	if got := subinterpIDs(runtime); fmt.Sprint(got) != "[0]" {
		t.Errorf("the run's interpreters: %v", got)
	}
}

// subinterpModulesWork is code that uses the state of many modules of
// the standard library, which subinterpreters with GILs of their own run
// at once in TestSubinterpModulesConcurrent.
const subinterpModulesWork = `
import sys, importlib
for name in sorted(sys.builtin_module_names):
    if name not in ("_suggestions", "_tracemalloc"):
        importlib.import_module(name)

import asyncio, bz2, codecs, contextvars, copy, csv, enum, fractions
import heapq, io, json, lzma, operator, pickle, re, socket, sqlite3, ssl
import statistics, string, tempfile, textwrap, time, traceback, typing
import unicodedata, unittest, warnings, weakref, zlib, abc, ast, inspect
import datetime, decimal, hashlib, locale, select, selectors, struct, array
import xml.etree.ElementTree as ET

async def main(n):
    await asyncio.sleep(0)
    return sum(await asyncio.gather(*(asyncio.sleep(0, result=i) for i in range(n))))
assert asyncio.run(main(5)) == 10

con = sqlite3.connect(":memory:")
con.execute("create table t (x)")
con.executemany("insert into t values (?)", [(i,) for i in range(10)])
assert con.execute("select sum(x) from t").fetchone() == (45,)
con.create_function("twice", 1, lambda x: 2 * x)
assert con.execute("select twice(21)").fetchone() == (42,)
con.close()

ctx = ssl.create_default_context()
assert ctx.verify_mode == ssl.CERT_REQUIRED

for data in (b"spam" * 100, bytes(range(256))):
    assert zlib.decompress(zlib.compress(data)) == data
    assert bz2.decompress(bz2.compress(data)) == data
    assert lzma.decompress(lzma.compress(data)) == data
assert "\u65e5\u672c".encode("shift_jis").decode("shift_jis") == "\u65e5\u672c"
assert codecs.decode(codecs.encode("abc", "rot13"), "rot13") == "abc"
assert pickle.loads(pickle.dumps({"a": [1, 2.5, None]})) == {"a": [1, 2.5, None]}
out = io.StringIO()
csv.writer(out).writerow(["a", 1])
assert next(csv.reader([out.getvalue()])) == ["a", "1"]
root = ET.fromstring("<a><b>x</b><b>y</b></a>")
assert [b.text for b in root.iter("b")] == ["x", "y"]
assert unicodedata.name("\u00e9") == "LATIN SMALL LETTER E WITH ACUTE"
assert str(fractions.Fraction(1, 3) + fractions.Fraction(1, 6)) == "1/2"
assert statistics.mean([1, 2, 3, 4]) == 2.5
a, b = socket.socketpair()
a.sendall(b"ping")
assert b.recv(4) == b"ping"
a.close(); b.close()
with tempfile.TemporaryDirectory() as d:
    pass
assert ast.literal_eval("[1, (2, 3)]") == [1, (2, 3)]
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter("always")
    warnings.warn("spam")
assert len(w) == 1

class T(unittest.TestCase):
    def test(self):
        self.assertEqual(1 + 1, 2)
result = unittest.TextTestRunner(stream=io.StringIO()).run(unittest.defaultTestLoader.loadTestsFromTestCase(T))
assert result.wasSuccessful()

def f():
    raise ValueError("boom")
try:
    f()
except ValueError:
    tb = traceback.format_exc()
assert "boom" in tb

calls = []
def tracer(frame, event, arg):
    calls.append(event)
    return tracer
sys.settrace(tracer)
f2 = lambda: 1
f2()
sys.settrace(None)
assert "call" in calls
`

// TestSubinterpModulesConcurrent runs subinterpreters with GILs of their own
// at once, each importing every built-in module and using the state of
// many: under -race it finds state that the run's interpreters share.
func TestSubinterpModulesConcurrent(t *testing.T) {
	main, _ := newSubinterpRun(t)
	const n = 4
	errs := make(chan string, n)
	_PyThreadState_Detach(main)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			caller := PyThreadState_New(main.interp)
			var sub *ThreadState
			config := _PyInterpreterConfig_INIT()
			if status := Py_NewInterpreterFromConfig(caller, &sub, &config); _PyStatus_EXCEPTION(status) {
				errs <- fmt.Sprintf("goroutine %d: %s", i, status.ErrMsg)
				return
			}
			for round := 0; round < 2; round++ {
				if e := subinterpExec(sub, subinterpModulesWork); e != "" {
					errs <- fmt.Sprintf("goroutine %d: %s", i, e)
					break
				}
			}
			Py_EndInterpreter(sub)
			_PyThreadState_Attach(caller)
			PyThreadState_Clear(caller)
			_PyThreadState_DeleteCurrent(caller)
		}(i)
	}
	wg.Wait()
	_PyThreadState_Attach(main)
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestSubinterpModuleSlots checks what the slots of a module definition
// say about subinterpreters (PyModule_FromDef, as PyModule_FromDefAndSpec2
// does): an isolated subinterpreter imports every built-in module but
// _suggestions and _tracemalloc, which do not support subinterpreters, unless
// _imp._override_multi_interp_extensions_check says otherwise; a module
// without slots goes into a subinterpreter that shares the GIL, not into
// one with its own; a legacy subinterpreter, which does not check, takes
// any.
func TestSubinterpModuleSlots(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	if e := subinterpExec(main, "import _imp\n_imp._override_multi_interp_extensions_check(1)"); e !=
		"RuntimeError: _imp._override_multi_interp_extensions_check() cannot be used in the main interpreter" {
		t.Errorf("the override in the main interpreter: %q", e)
	}
	// The slots are checked in the order of the definition.
	for _, c := range []struct {
		slots []PyModuleDef_Slot
		want  string
	}{
		{[]PyModuleDef_Slot{{Py_mod_multiple_interpreters, Py_MOD_MULTIPLE_INTERPRETERS_SUPPORTED},
			{Py_mod_multiple_interpreters, Py_MOD_MULTIPLE_INTERPRETERS_SUPPORTED}},
			"SystemError: module spam has more than one 'multiple interpreters' slots"},
		{[]PyModuleDef_Slot{{Py_mod_gil, Py_MOD_GIL_USED}, {Py_mod_gil, Py_MOD_GIL_NOT_USED}},
			"SystemError: module spam has more than one 'gil' slot"},
		{[]PyModuleDef_Slot{{Py_mod_gil, Py_MOD_GIL_USED}, {99, 0}},
			"SystemError: module spam uses unknown slot ID 99"},
	} {
		if m := PyModule_FromDef(main, &PyModuleDef{MName: "spam", MSlots: c.slots}); !m.IsNULL() {
			t.Errorf("%v: made a module", c.slots)
		} else if got := formatExceptionForPanic(main); got != c.want {
			t.Errorf("%v: %q, want %q", c.slots, got, c.want)
		}
		PyErr_Clear(main)
	}
	if m := _PyModule_CreateInitialized(main, &PyModuleDef{MName: "spam", MSlots: perInterpreterGILModuleSlots}); !m.IsNULL() {
		t.Error("_PyModule_CreateInitialized made a module with slots")
	} else if got, want := formatExceptionForPanic(main),
		"SystemError: module spam: PyModule_Create is incompatible with m_slots"; got != want {
		t.Errorf("_PyModule_CreateInitialized: %q, want %q", got, want)
	}
	PyErr_Clear(main)
	notSupported := &PyModuleDef{MName: "eggs", MSlots: suggestionsModuleSlots}
	noSlots := &PyModuleDef{MName: "ham"}
	for _, def := range []*PyModuleDef{notSupported, noSlots} {
		if PyModule_FromDef(main, def).IsNULL() {
			t.Errorf("the main interpreter refuses %s: %s", def.MName, formatExceptionForPanic(main))
			PyErr_Clear(main)
		}
	}

	refused := func(ts *ThreadState, def *PyModuleDef) string {
		if !PyModule_FromDef(ts, def).IsNULL() {
			return ""
		}
		e := formatExceptionForPanic(ts)
		PyErr_Clear(ts)
		return e
	}
	isolated := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if e := subinterpExec(isolated, `
import sys, importlib
refused = []
for name in sorted(sys.builtin_module_names):
    try:
        importlib.import_module(name)
    except ImportError as e:
        refused.append(f"{name}: {e}")
`); e != "" {
		t.Fatal(e)
	}
	if got, want := subinterpEval(t, isolated, "refused"),
		"['_suggestions: module _suggestions does not support loading in subinterpreters', "+
			"'_tracemalloc: module _tracemalloc does not support loading in subinterpreters']"; got != want {
		t.Errorf("the isolated subinterpreter refuses %s, want %s", got, want)
	}
	if e := subinterpExec(isolated, `
import _imp
assert _imp._override_multi_interp_extensions_check(-1) == 0
import _suggestions
assert _suggestions._generate_suggestions(["spam", "eggs"], "spamm") == "spam"
assert _imp._override_multi_interp_extensions_check(0) == -1
`); e != "" {
		t.Errorf("the override in the isolated subinterpreter: %s", e)
	}
	for _, def := range []*PyModuleDef{notSupported, noSlots} {
		if got, want := refused(isolated, def),
			"ImportError: module "+def.MName+" does not support loading in subinterpreters"; got != want {
			t.Errorf("the isolated subinterpreter and %s: %q, want %q", def.MName, got, want)
		}
	}
	Py_EndInterpreter(isolated)

	sharedChecked := _PyInterpreterConfig_INIT()
	sharedChecked.UseMainObmalloc = 1
	sharedChecked.Gil = PyInterpreterConfig_SHARED_GIL
	shared := newSubinterp(t, main, sharedChecked)
	if got, want := refused(shared, notSupported),
		"ImportError: module eggs does not support loading in subinterpreters"; got != want {
		t.Errorf("a subinterpreter that shares the GIL and checks, and eggs: %q, want %q", got, want)
	}
	if got := refused(shared, noSlots); got != "" {
		t.Errorf("a subinterpreter that shares the GIL refuses a module without slots: %s", got)
	}
	Py_EndInterpreter(shared)

	legacy := newSubinterp(t, main, _PyInterpreterConfig_LEGACY_INIT())
	for _, def := range []*PyModuleDef{notSupported, noSlots} {
		if got := refused(legacy, def); got != "" {
			t.Errorf("the legacy subinterpreter refuses %s: %s", def.MName, got)
		}
	}
	if e := subinterpExec(legacy, "import _suggestions"); e != "" {
		t.Errorf("the legacy subinterpreter: %s", e)
	}
	Py_EndInterpreter(legacy)
	_PyThreadState_Swap(runtime, nil, main)
}

// TestSubinterpFeatures checks what the configuration of a subinterpreter
// allows (its feature flags): threads (do_start_new_thread), daemon
// threads (_thread.daemon_threads_allowed, which threading checks), exec
// (os.execv and os.execve) and preexec_fn (_posixsubprocess.fork_exec,
// which no subinterpreter allows).
func TestSubinterpFeatures(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	noThreads := _PyInterpreterConfig_INIT()
	noThreads.AllowThreads = 0
	for _, c := range []struct {
		name   string
		config PyInterpreterConfig
		want   map[string]string
	}{
		{"isolated", _PyInterpreterConfig_INIT(), map[string]string{
			"daemon_threads_allowed": "False",
			"thread":                 "",
			"daemon":                 "RuntimeError: daemon threads are disabled in this (sub)interpreter",
			"execv":                  "RuntimeError: exec not supported for isolated subinterpreters",
			"execve":                 "RuntimeError: exec not supported for isolated subinterpreters",
			"preexec_fn":             "RuntimeError: preexec_fn not supported within subinterpreters",
		}},
		{"without threads", noThreads, map[string]string{
			"daemon_threads_allowed": "False",
			"thread":                 "RuntimeError: thread is not supported for isolated subinterpreters",
			"daemon":                 "RuntimeError: daemon threads are disabled in this (sub)interpreter",
			"start_new_thread":       "RuntimeError: thread is not supported for isolated subinterpreters",
		}},
		{"legacy", _PyInterpreterConfig_LEGACY_INIT(), map[string]string{
			"daemon_threads_allowed": "True",
			"thread":                 "",
			"daemon":                 "",
			"start_new_thread":       "",
			"execv":                  "ValueError: execv() arg 2 must not be empty",
			"execve":                 "ValueError: execve: argv must not be empty",
			"preexec_fn":             "RuntimeError: preexec_fn not supported within subinterpreters",
		}},
	} {
		sub := newSubinterp(t, main, c.config)
		if e := subinterpExec(sub, `
import _thread, os, subprocess, sys, threading
def call(f, *args, **kwargs):
    try:
        f(*args, **kwargs)
    except Exception as e:
        return f"{type(e).__name__}: {e}"
    return ""
def run_thread(daemon):
    th = threading.Thread(target=lambda: None, daemon=daemon)
    th.start()
    th.join()
def start_new_thread():
    done = _thread.allocate_lock()
    done.acquire()
    _thread.start_new_thread(done.release, ())
    done.acquire()
results = {
    "daemon_threads_allowed": str(_thread.daemon_threads_allowed()),
    "thread": call(run_thread, False),
    "daemon": call(run_thread, True),
    "start_new_thread": call(start_new_thread),
    "execv": call(os.execv, "/bin/true", []),
    "execve": call(os.execve, "/bin/true", [], {}),
    "preexec_fn": call(subprocess.run, ["/bin/true"], preexec_fn=lambda: None),
}
`); e != "" {
			t.Fatalf("%s: %s", c.name, e)
		}
		for key, want := range c.want {
			if got := subinterpEval(t, sub, fmt.Sprintf("results[%q]", key)); got != want {
				t.Errorf("%s: %s: %q, want %q", c.name, key, got, want)
			}
		}
		Py_EndInterpreter(sub)
		_PyThreadState_Swap(runtime, nil, main)
	}
	if got := subinterpEval(t, main, "__import__('_thread').daemon_threads_allowed()"); got != "True" {
		t.Errorf("the main interpreter: daemon_threads_allowed() is %s", got)
	}
}

// TestSubinterpConcurrent runs subinterpreters at once on goroutines of
// their own, each with its own GIL, or all with the main interpreter's.
func TestSubinterpConcurrent(t *testing.T) {
	for _, config := range []PyInterpreterConfig{_PyInterpreterConfig_INIT(), _PyInterpreterConfig_LEGACY_INIT()} {
		name := "own"
		if config.Gil == PyInterpreterConfig_SHARED_GIL {
			name = "shared"
		}
		t.Run(name, func(t *testing.T) {
			main, _ := newSubinterpRun(t)
			runtime := main.interp.runtime
			const n = 4
			errs := make(chan string, n)
			// The goroutines' thread states of the main interpreter take
			// its GIL to end.
			_PyThreadState_Detach(main)
			var wg sync.WaitGroup
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					// A thread state of the goroutine, which it does not
					// run: CPython's caller without a current thread
					// state.
					caller := PyThreadState_New(main.interp)
					var sub *ThreadState
					status := Py_NewInterpreterFromConfig(caller, &sub, &config)
					if _PyStatus_EXCEPTION(status) {
						errs <- fmt.Sprintf("goroutine %d: %s", i, status.ErrMsg)
						return
					}
					if sub.threadId != caller.threadId {
						errs <- fmt.Sprintf("goroutine %d: the subinterpreter's thread %d is not the caller's %d",
							i, sub.threadId, caller.threadId)
					}
					for round := 0; round < 3; round++ {
						if e := subinterpExec(sub, subinterpWork); e != "" {
							errs <- fmt.Sprintf("goroutine %d: %s", i, e)
							break
						}
					}
					Py_EndInterpreter(sub)
					_PyThreadState_Attach(caller)
					PyThreadState_Clear(caller)
					_PyThreadState_DeleteCurrent(caller)
				}(i)
			}
			wg.Wait()
			_PyThreadState_Attach(main)
			close(errs)
			for e := range errs {
				t.Error(e)
			}
			if got := subinterpIDs(runtime); fmt.Sprint(got) != "[0]" {
				t.Errorf("the run's interpreters: %v", got)
			}
		})
	}
}

// TestSubinterpConfigCopy makes and ends subinterpreters while a thread of
// the main interpreter changes the fields of its configuration that change
// after the start-up: the run's own environment, which os.environ writes,
// and sys.set_int_max_str_digits. new_interpreter copies the configuration
// of the caller's interpreter, after it detached the caller, or that of
// the main interpreter for a caller that runs none, while that thread
// runs. Run it with -race.
func TestSubinterpConfigCopy(t *testing.T) {
	out := &lockedBuffer{}
	main := newSubinterpRunWith(t, strings.NewReader(""), out, out.String, func(config *PyConfig) {
		config.Environ = []string{"SUBINTERP_TEST=1"}
	})
	runtime := main.interp.runtime
	if e := subinterpExec(main, `
import os, sys, threading
stop = threading.Event()
started = threading.Event()
def churn():
    i = 0
    while not stop.is_set():
        os.environ["SUBINTERP_A"] = str(i)
        os.environ["SUBINTERP_B"] = str(i)
        del os.environ["SUBINTERP_A"]
        sys.set_int_max_str_digits(5000 + i % 2)
        i += 1
        started.set()
churner = threading.Thread(target=churn)
churner.start()
started.wait()
`); e != "" {
		t.Fatal(e)
	}
	// The caller runs the main interpreter.
	for i := 0; i < 20; i++ {
		sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
		if i == 0 {
			if got := subinterpEval(t, sub, "__import__('os').environ['SUBINTERP_TEST']"); got != "1" {
				t.Errorf("the subinterpreter's environment has SUBINTERP_TEST=%s", got)
			}
		}
		Py_EndInterpreter(sub)
		_PyThreadState_Swap(runtime, nil, main)
	}
	// The callers run no interpreter.
	_PyThreadState_Detach(main)
	const n = 2
	errs := make(chan string, n)
	var wg sync.WaitGroup
	for g := 0; g < n; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			caller := PyThreadState_New(main.interp)
			for i := 0; i < 10; i++ {
				var sub *ThreadState
				config := _PyInterpreterConfig_INIT()
				if status := Py_NewInterpreterFromConfig(caller, &sub, &config); _PyStatus_EXCEPTION(status) {
					errs <- status.ErrMsg
					break
				}
				Py_EndInterpreter(sub)
			}
			_PyThreadState_Attach(caller)
			PyThreadState_Clear(caller)
			_PyThreadState_DeleteCurrent(caller)
		}()
	}
	wg.Wait()
	_PyThreadState_Attach(main)
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if e := subinterpExec(main, "stop.set()\nchurner.join()"); e != "" {
		t.Fatal(e)
	}
}

// TestSubinterpStdio runs subinterpreters with GILs of their own at once
// on the standard streams of a run that are Go values which are not safe
// for concurrent use (a bytes.Buffer, a strings.Reader): each reads part
// of the input and writes lines, through the locks of the run's C streams
// (cStdioReader, cStdioWriter), so that no byte is read twice or lost and
// no line is torn, and -race sees no race.
func TestSubinterpStdio(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&input, "input line %d\n", i)
	}
	out := &bytes.Buffer{}
	var outMu sync.Mutex // for the output of a failed test only
	main := newSubinterpRunWith(t, strings.NewReader(input.String()), out, func() string {
		outMu.Lock()
		defer outMu.Unlock()
		return out.String()
	})
	const n, lines = 4, 200
	errs := make(chan string, n)
	read := make(chan int, n)
	_PyThreadState_Detach(main)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			caller := PyThreadState_New(main.interp)
			var sub *ThreadState
			config := _PyInterpreterConfig_INIT()
			if status := Py_NewInterpreterFromConfig(caller, &sub, &config); _PyStatus_EXCEPTION(status) {
				errs <- fmt.Sprintf("goroutine %d: %s", i, status.ErrMsg)
				return
			}
			if e := subinterpExec(sub, fmt.Sprintf(`
import sys
nread = 0
while chunk := sys.stdin.read(1000):
    nread += len(chunk)
for j in range(%d):
    print(f"sub {%d} line {j}", flush=True)
    print(f"sub {%d} error {j}", file=sys.stderr, flush=True)
`, lines, i, i)); e != "" {
				errs <- fmt.Sprintf("goroutine %d: %s", i, e)
			} else {
				m := PyImport_AddModuleRef(sub, "__main__")
				nread := PyDict_GetItemString(sub, PyModule_GetDict(sub, m), "nread")
				read <- int(PyLong_AsLong(sub, nread))
			}
			Py_EndInterpreter(sub)
			_PyThreadState_Attach(caller)
			PyThreadState_Clear(caller)
			_PyThreadState_DeleteCurrent(caller)
		}(i)
	}
	wg.Wait()
	_PyThreadState_Attach(main)
	close(errs)
	close(read)
	for e := range errs {
		t.Error(e)
	}
	total := 0
	for nread := range read {
		total += nread
	}
	if total != input.Len() {
		t.Errorf("the subinterpreters read %d bytes of the input's %d", total, input.Len())
	}
	seen := map[string]int{}
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		seen[line]++
	}
	for i := 0; i < n; i++ {
		for j := 0; j < lines; j++ {
			for _, line := range []string{fmt.Sprintf("sub %d line %d", i, j), fmt.Sprintf("sub %d error %d", i, j)} {
				if seen[line] != 1 {
					t.Errorf("%q is written %d times", line, seen[line])
				}
				delete(seen, line)
			}
		}
	}
	for line := range seen {
		t.Errorf("a line that no subinterpreter wrote: %q", line)
	}
}

// blockingWriter is a Go writer whose writes wait until release is closed;
// started is closed when the first write starts.
type blockingWriter struct {
	started, release chan struct{}
	once             sync.Once
	buf              lockedBuffer
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return w.buf.Write(p)
}

// TestSubinterpStdioBlocked blocks a write to the run's stdout, a Go writer
// that waits, in a subinterpreter with a GIL of its own: another one
// writes to the run's stderr meanwhile, as the C library's streams each
// have a lock of their own.
func TestSubinterpStdioBlocked(t *testing.T) {
	stdout := &blockingWriter{started: make(chan struct{}), release: make(chan struct{})}
	stderr := &lockedBuffer{}
	main := newSubinterpRunWith(t, strings.NewReader(""), stdout, stderr.String, func(config *PyConfig) {
		config.Stderr = stderr
	})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(stdout.release) }) }
	defer release()
	_PyThreadState_Detach(main)
	run := func(src string) <-chan string {
		done := make(chan string, 1)
		go func() {
			caller := PyThreadState_New(main.interp)
			var sub *ThreadState
			config := _PyInterpreterConfig_INIT()
			if status := Py_NewInterpreterFromConfig(caller, &sub, &config); _PyStatus_EXCEPTION(status) {
				done <- status.ErrMsg
				return
			}
			e := subinterpExec(sub, src)
			Py_EndInterpreter(sub)
			_PyThreadState_Attach(caller)
			PyThreadState_Clear(caller)
			_PyThreadState_DeleteCurrent(caller)
			done <- e
		}()
		return done
	}
	outDone := run("print('to stdout', flush=True)")
	<-stdout.started
	errDone := run("import sys\nprint('to stderr', file=sys.stderr, flush=True)")
	var e string
	select {
	case e = <-errDone:
	case <-time.After(time.Minute):
		t.Error("the write to stderr waited for the write to stdout")
		release()
		e = <-errDone
	}
	if e != "" {
		t.Error(e)
	}
	release()
	if e := <-outDone; e != "" {
		t.Error(e)
	}
	_PyThreadState_Attach(main)
	if got := stdout.buf.String(); got != "to stdout\n" {
		t.Errorf("stdout: %q", got)
	}
	if got := stderr.String(); got != "to stderr\n" {
		t.Errorf("stderr: %q", got)
	}
}

// TestSubinterpSwap swaps the thread states of the main interpreter and of
// subinterpreters on one goroutine, as _PyThreadState_Swap does on one OS
// thread, with a shared GIL and with one of the subinterpreter's own.
func TestSubinterpSwap(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	shared := newSubinterp(t, main, _PyInterpreterConfig_LEGACY_INIT())
	_PyThreadState_Swap(runtime, shared, main)
	own := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	_PyThreadState_Swap(runtime, own, main)

	for i, ts := range []*ThreadState{main, shared, own} {
		if i > 0 {
			_PyThreadState_Swap(runtime, main, ts)
		}
		if e := subinterpExec(ts, fmt.Sprintf("who = %d", i)); e != "" {
			t.Fatal(e)
		}
		if i > 0 {
			_PyThreadState_Swap(runtime, ts, main)
		}
	}
	for i, ts := range []*ThreadState{main, shared, own} {
		if i > 0 {
			_PyThreadState_Swap(runtime, main, ts)
		}
		if got := subinterpEval(t, ts, "who"); got != fmt.Sprint(i) {
			t.Errorf("interpreter %d sees who = %s", i, got)
		}
		if i > 0 {
			_PyThreadState_Swap(runtime, ts, main)
		}
	}

	// A thread of the subinterpreter that shares the GIL runs while the
	// main interpreter's thread state, which takes the same GIL, runs too.
	var ticks atomic.Int64
	def := func(ts *ThreadState, name string, f func()) {
		def := &PyMethodDef{MlName: name, MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
			f()
			return PyLong_FromLong(ticks.Load())
		})}
		if PyDict_SetItemString(ts, PyModule_GetDict(ts, PyImport_AddModuleRef(ts, "__main__")), name, PyCFunction_NewEx(def, NULL, NULL)) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	def(main, "ticks", func() {})
	_PyThreadState_Swap(runtime, main, shared)
	def(shared, "tick_once", func() { ticks.Add(1) })
	if e := subinterpExec(shared, `
import threading, time
done = threading.Event()
def tick():
    while not done.is_set():
        tick_once()
        time.sleep(0.001)
th = threading.Thread(target=tick)
th.start()
`); e != "" {
		t.Fatal(e)
	}
	_PyThreadState_Swap(runtime, shared, main)
	if e := subinterpExec(main, `
import time
deadline = time.monotonic() + 60
first = ticks()
while ticks() < first + 10:
    assert time.monotonic() < deadline, "the thread does not run"
`); e != "" {
		t.Fatal(e)
	}
	_PyThreadState_Swap(runtime, main, shared)
	if e := subinterpExec(shared, "done.set()\nth.join()"); e != "" {
		t.Fatal(e)
	}
	Py_EndInterpreter(shared)
	_PyThreadState_Swap(runtime, nil, own)
	Py_EndInterpreter(own)
	_PyThreadState_Swap(runtime, nil, main)
	if got := subinterpIDs(runtime); fmt.Sprint(got) != "[0]" {
		t.Errorf("the run's interpreters: %v", got)
	}
}

// TestSubinterpFinalize finalizes a run whose subinterpreters are alive:
// finalize_subinterpreters warns and ends them, which runs their atexit
// functions and waits for their threads, also when the caller of
// Py_FinalizeEx runs a subinterpreter (resolve_final_tstate).
func TestSubinterpFinalize(t *testing.T) {
	for _, fromSub := range []bool{false, true} {
		t.Run(fmt.Sprintf("fromSub=%v", fromSub), func(t *testing.T) {
			main, out := newSubinterpRun(t)
			runtime := main.interp.runtime
			var last *ThreadState
			for i, config := range []PyInterpreterConfig{_PyInterpreterConfig_INIT(), _PyInterpreterConfig_LEGACY_INIT()} {
				sub := newSubinterp(t, main, config)
				if e := subinterpExec(sub, fmt.Sprintf(`
import atexit, threading, time
atexit.register(print, "atexit of subinterpreter %d")
def late():
    time.sleep(0.02)
    print("thread of subinterpreter %d")
threading.Thread(target=late).start()
`, i, i)); e != "" {
					t.Fatal(e)
				}
				last = sub
				if !fromSub || i == 0 {
					_PyThreadState_Swap(runtime, sub, main)
					last = main
				}
			}
			if Py_FinalizeEx(last) < 0 {
				t.Error("Py_FinalizeEx failed")
			}
			got := out.String()
			for _, want := range []string{
				"RuntimeWarning: remaining subinterpreters; close them with Interpreter.close()",
				"atexit of subinterpreter 0", "atexit of subinterpreter 1",
				"thread of subinterpreter 0", "thread of subinterpreter 1",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("the output lacks %q:\n%s", want, got)
				}
			}
			if got := subinterpIDs(runtime); len(got) != 0 {
				t.Errorf("the finalized run's interpreters: %v", got)
			}
		})
	}
}

// TestSubinterpReinitialize finalizes a run and starts it again from the
// same configuration, whose runtime it reuses: the new interpreter is the
// run's main interpreter, with ID 0, alone in the runtime's list, and it
// is the one that handles the signals; the finalization leaves the list
// empty.
func TestSubinterpReinitialize(t *testing.T) {
	out := &lockedBuffer{}
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = out
	config.Stderr = out
	config.WriteBytecode = 0
	for round := 0; round < 3; round++ {
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			t.Fatalf("round %d: start-up: %s: %s\n%s", round, status.Func, status.ErrMsg, out.String())
		}
		runtime := ts.interp.runtime
		if runtime != config.runtime {
			t.Fatalf("round %d: the run has a new runtime", round)
		}
		if ts.interp != _PyInterpreterState_Main(runtime) || ts.interp.id != 0 {
			t.Errorf("round %d: the new interpreter is not the main interpreter (ID %d)", round, ts.interp.id)
		}
		if got := fmt.Sprint(subinterpIDs(runtime)); got != "[0]" {
			t.Errorf("round %d: the run's interpreters: %s", round, got)
		}
		sub := newSubinterp(t, ts, _PyInterpreterConfig_INIT())
		if sub.interp.id != 1 {
			t.Errorf("round %d: the subinterpreter's ID is %d", round, sub.interp.id)
		}
		Py_EndInterpreter(sub)
		_PyThreadState_Swap(runtime, nil, ts)
		if e := subinterpExec(ts, `
import _thread, signal
assert _thread._is_main_interpreter()
handler = signal.getsignal(signal.SIGINT)
if handler is not None:
    signal.signal(signal.SIGINT, handler)
`); e != "" {
			t.Errorf("round %d: %s", round, e)
		}
		if Py_FinalizeEx(ts) < 0 {
			t.Errorf("round %d: the finalization failed", round)
		}
		if got := subinterpIDs(runtime); len(got) != 0 || _PyInterpreterState_Main(runtime) != nil {
			t.Errorf("round %d: the finalized run's interpreters: %v", round, got)
		}
		if _PyThreadState_IsAttached(ts) {
			t.Errorf("round %d: the finalization left the main thread state attached", round)
		}
	}
	if t.Failed() {
		t.Logf("the run's output:\n%s", out.String())
	}
}

func TestSubinterpLookUpID(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if got := _PyInterpreterState_LookUpID(sub, 0); got != main.interp {
		t.Errorf("ID 0 is %p, want the main interpreter", got)
	}
	if got := _PyInterpreterState_LookUpIDObject(sub, MakeInt(1)); got != sub.interp {
		t.Errorf("ID 1 is %p, want the subinterpreter", got)
	}
	if got := _PyInterpreterState_LookUpID(sub, 7); got != nil ||
		formatExceptionForPanic(sub) != "concurrent.interpreters.InterpreterNotFoundError: unrecognized interpreter ID 7" {
		t.Errorf("ID 7: %p, %s", got, formatExceptionForPanic(sub))
	}
	PyErr_Clear(sub)
	for _, tc := range []struct {
		id   Value
		want string
	}{
		{MakeInt(-1), "ValueError: interpreter ID must be a non-negative int, got -1"},
		{PyUnicode_FromString("1"), "TypeError: interpreter ID must be an int, got str"},
	} {
		if got := _PyInterpreterState_LookUpIDObject(sub, tc.id); got != nil || formatExceptionForPanic(sub) != tc.want {
			t.Errorf("%v: %p, %s", tc.id, got, formatExceptionForPanic(sub))
		}
		PyErr_Clear(sub)
	}
	if id := PyInterpreterState_GetID(sub, sub.interp); id != 1 {
		t.Errorf("PyInterpreterState_GetID: %d", id)
	}

	// An interpreter that requires references to its ID ends with the last
	// one.
	_PyInterpreterState_RequireIDRef(sub.interp, true)
	_PyInterpreterState_IDIncref(sub.interp)
	_PyInterpreterState_IDIncref(sub.interp)
	_PyThreadState_Swap(runtime, sub, main)
	_PyInterpreterState_IDDecref(main, sub.interp)
	if got := subinterpIDs(runtime); fmt.Sprint(got) != "[1 0]" {
		t.Errorf("the run's interpreters after a reference went: %v", got)
	}
	_PyInterpreterState_IDDecref(main, sub.interp)
	if got := subinterpIDs(runtime); fmt.Sprint(got) != "[0]" {
		t.Errorf("the run's interpreters after the last reference went: %v", got)
	}
	if !_PyThreadState_IsAttached(main) {
		t.Error("the main thread state is not attached again")
	}
}

func TestSubinterpConfigDict(t *testing.T) {
	ts, _ := newSubinterpRun(t)
	run := func(src string) string {
		t.Helper()
		if e := subinterpExec(ts, src); e != "" {
			t.Fatal(e)
		}
		return ""
	}
	var config PyInterpreterConfig
	isolated := _PyInterpreterConfig_INIT()
	d := _PyInterpreterConfig_AsDict(ts, &isolated)
	if d.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	m := PyImport_AddModuleRef(ts, "__main__")
	PyDict_SetItemString(ts, PyModule_GetDict(ts, m), "d", d)
	if got := subinterpEval(t, ts, "sorted(d.items())"); got != "[('allow_daemon_threads', False), "+
		"('allow_exec', False), ('allow_fork', False), ('allow_threads', True), "+
		"('check_multi_interp_extensions', True), ('gil', 'own'), ('use_main_obmalloc', False)]" {
		t.Errorf("the dict of the isolated configuration: %s", got)
	}
	if _PyInterpreterConfig_InitFromDict(ts, &config, d) < 0 || config != isolated {
		t.Errorf("InitFromDict: %+v, %s", config, formatExceptionForPanic(ts))
	}
	run("u = {'gil': 'shared', 'allow_fork': True}")
	u := subinterpGlobal(t, ts, "u")
	if _PyInterpreterConfig_UpdateFromDict(ts, &config, u) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	want := isolated
	want.Gil = PyInterpreterConfig_SHARED_GIL
	want.AllowFork = 1
	if config != want {
		t.Errorf("UpdateFromDict: %+v, want %+v", config, want)
	}

	for _, tc := range []struct {
		src    string
		update bool
		want   string
	}{
		{"{}", false, "ValueError: missing config key: use_main_obmalloc"},
		{"dict(d, gil='spam')", false, "ValueError: unsupported interpreter config .gil value 'spam'"},
		{"dict(d, gil='own' + 'x' * 30)", true, "ValueError: unsupported interpreter config .gil value 'ownxxxxxxxxxxxxxxxx'"},
		{"dict(d, allow_fork=1)", false, "TypeError: invalid config type: allow_fork"},
		{"dict(d, gil=1)", true, "TypeError: invalid config type: gil"},
		{"dict(d, spam=1)", false, "ValueError: config dict has 1 extra item ({'spam': 1})"},
		{"{'spam': 1, 'eggs': 2}", true, "ValueError: config dict has 2 extra items ({'spam': 1, 'eggs': 2})"},
		{"[]", true, "TypeError: dict expected"},
	} {
		run("arg = " + tc.src)
		arg := subinterpGlobal(t, ts, "arg")
		var rc int
		c := isolated
		if tc.update {
			rc = _PyInterpreterConfig_UpdateFromDict(ts, &c, arg)
		} else {
			rc = _PyInterpreterConfig_InitFromDict(ts, &c, arg)
		}
		if got := formatExceptionForPanic(ts); rc != -1 || got != tc.want {
			t.Errorf("%s: %d, %s, want %s", tc.src, rc, got, tc.want)
		}
		PyErr_Clear(ts)
	}

	bad := PyInterpreterConfig{Gil: 7}
	if !_PyInterpreterConfig_AsDict(ts, &bad).IsNULL() ||
		formatExceptionForPanic(ts) != "SystemError: invalid interpreter config 'gil' value" {
		t.Errorf("AsDict of gil 7: %s", formatExceptionForPanic(ts))
	}
	PyErr_Clear(ts)

	// The configurations that new_interpreter refuses.
	var sub *ThreadState
	for _, tc := range []struct {
		config PyInterpreterConfig
		want   string
	}{
		{PyInterpreterConfig{Gil: 7, CheckMultiInterpExtensions: 1}, "invalid interpreter config 'gil' value"},
		{PyInterpreterConfig{Gil: PyInterpreterConfig_OWN_GIL}, "per-interpreter obmalloc does not support single-phase init extension modules"},
	} {
		status := Py_NewInterpreterFromConfig(ts, &sub, &tc.config)
		if !_PyStatus_EXCEPTION(status) || status.ErrMsg != tc.want || sub != nil {
			t.Errorf("%+v: %q, %v", tc.config, status.ErrMsg, sub)
		}
		if !_PyThreadState_IsAttached(ts) {
			t.Fatal("the caller's thread state is not attached again")
		}
	}
	if got := subinterpIDs(ts.interp.runtime); fmt.Sprint(got) != "[0]" {
		t.Errorf("the run's interpreters: %v", got)
	}
}

// subinterpGlobal returns the global name of the __main__ module of the
// interpreter of ts.
func subinterpGlobal(t *testing.T, ts *ThreadState, name string) Value {
	t.Helper()
	m := PyImport_AddModuleRef(ts, "__main__")
	var v Value
	if PyDict_GetItemStringRef(ts, PyModule_GetDict(ts, m), name, &v) <= 0 {
		t.Fatalf("no global %s", name)
	}
	return v
}

// TestSubinterpPerInterpreter checks what is the main interpreter's alone
// and what each interpreter has of its own: signal handlers are set in the
// main thread of the main interpreter only, while the trace function, the
// tools of sys.monitoring, the atexit functions and the hooks of
// sys.addaudithook are the interpreter's.
func TestSubinterpPerInterpreter(t *testing.T) {
	main, out := newSubinterpRun(t)
	runtime := main.interp.runtime
	if e := subinterpExec(main, `
import sys, atexit
main_events = []
def hook(event, args):
    if event.startswith("subinterp."):
        main_events.append(event)
sys.addaudithook(hook)
sys.monitoring.use_tool_id(3, "main tool")
def main_trace(frame, event, arg):
    return None
sys.settrace(main_trace)
atexit.register(print, "main atexit")
`); e != "" {
		t.Fatal(e)
	}
	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if e := subinterpExec(sub, `
import sys, signal, atexit
def call(f, *args):
    try:
        f(*args)
    except Exception as e:
        return f"{type(e).__name__}: {e}"
    return ""
results = {
    "signal": call(signal.signal, signal.SIGINT, signal.default_int_handler),
    "set_wakeup_fd": call(signal.set_wakeup_fd, -1),
    "tool 3": str(sys.monitoring.get_tool(3)),
    "trace": str(sys.gettrace()),
}
sub_events = []
def hook(event, args):
    if event.startswith("subinterp."):
        sub_events.append(event)
sys.addaudithook(hook)
sys.audit("subinterp.sub")
results["sub_events"] = str(sub_events)
sys.monitoring.use_tool_id(4, "sub tool")
def sub_trace(frame, event, arg):
    return None
sys.settrace(sub_trace)
atexit.register(print, "sub atexit")
`); e != "" {
		t.Fatal(e)
	}
	for key, want := range map[string]string{
		"signal":        "ValueError: signal only works in main thread of the main interpreter",
		"set_wakeup_fd": "ValueError: set_wakeup_fd only works in main thread of the main interpreter",
		"tool 3":        "None",
		"trace":         "None",
		"sub_events":    "['subinterp.sub']",
	} {
		if got := subinterpEval(t, sub, fmt.Sprintf("results[%q]", key)); got != want {
			t.Errorf("the subinterpreter: %s: %q, want %q", key, got, want)
		}
	}
	Py_EndInterpreter(sub)
	_PyThreadState_Swap(runtime, nil, main)
	if got := out.String(); !strings.Contains(got, "sub atexit") || strings.Contains(got, "main atexit") {
		t.Errorf("the output after the subinterpreter's end: %q", got)
	}
	if e := subinterpExec(main, "sys.audit('subinterp.main')"); e != "" {
		t.Fatal(e)
	}
	for expr, want := range map[string]string{
		"main_events":                  "['subinterp.main']",
		"sys.monitoring.get_tool(3)":   "main tool",
		"sys.monitoring.get_tool(4)":   "None",
		"sys.gettrace() is main_trace": "True",
	} {
		if got := subinterpEval(t, main, expr); got != want {
			t.Errorf("the main interpreter: %s: %q, want %q", expr, got, want)
		}
	}
	if e := subinterpExec(main, "sys.settrace(None)"); e != "" {
		t.Fatal(e)
	}
}

// TestSubinterpCancel cancels the context of a Run while its thread runs
// a subinterpreter: the subinterpreter's thread state raises the
// interrupt, and the cancellation goes back to the Run's thread state when
// the subinterpreter ends.
func TestSubinterpCancel(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	PyThreadState_WatchContext(main, ctx, time.Second)
	c := PyThreadState_Cancellation(main)
	defer c.Release()

	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if sub.cancel != c || main.cancel != nil || PyThreadState_Context(sub) != ctx {
		t.Fatalf("the subinterpreter's thread state holds %p (want %p), the Run's %p",
			sub.cancel, c, main.cancel)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if e := subinterpExec(sub, "while True:\n    pass"); e != "KeyboardInterrupt" {
		t.Errorf("the subinterpreter raised %q", e)
	}
	if c.Interrupted() == nil {
		t.Error("the cancellation does not say that the thread raised the interrupt")
	}
	if sub.cancelExc.IsNULL() || !main.cancelExc.IsNULL() {
		t.Error("the interrupt is not the subinterpreter's thread state's alone")
	}
	Py_EndInterpreter(sub)
	if main.cancel != c || c.ts != main {
		t.Fatalf("the cancellation did not go back to the Run's thread state")
	}
	_PyThreadState_Swap(runtime, nil, main)
	// The Run's context is done: the main interpreter's code is
	// interrupted too.
	if e := subinterpExec(main, "while True:\n    pass"); e != "KeyboardInterrupt" {
		t.Errorf("the main interpreter raised %q", e)
	}
}

// TestSubinterpCancelDone makes a subinterpreter on the thread of a Run
// whose context is done already: the start-up of the subinterpreter is not
// interrupted, and the subinterpreter's code is, at its first check.
func TestSubinterpCancelDone(t *testing.T) {
	main, out := newSubinterpRun(t)
	runtime := main.interp.runtime
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	PyThreadState_WatchContext(main, ctx, time.Second)
	c := PyThreadState_Cancellation(main)
	defer c.Release()
	for c.stage.Load() == cancelNone {
		time.Sleep(time.Millisecond)
	}

	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if sub.cancel != c || main.cancel != nil {
		t.Fatalf("the subinterpreter's thread state holds %p (want %p), the Run's %p",
			sub.cancel, c, main.cancel)
	}
	if got := out.String(); got != "" {
		t.Errorf("the start-up of the subinterpreter wrote %q", got)
	}
	if e := subinterpExec(sub, "while True:\n    pass"); e != "KeyboardInterrupt" {
		t.Errorf("the subinterpreter raised %q", e)
	}
	Py_EndInterpreter(sub)
	_PyThreadState_Swap(runtime, nil, main)
	if main.cancel != c || !_Py_eval_breaker_bit_is_set(main, _PY_CANCEL_BIT) {
		t.Errorf("the cancellation did not go back to the Run's thread state")
	}
}

// TestSubinterpSteps gives the Run a step budget: the steps that its
// thread takes in a subinterpreter are the Run's, against its budget, and
// the budget goes back to the Run's thread state with the cancellation.
func TestSubinterpSteps(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	errBudget := errors.New("budget")
	PyThreadState_WatchContext(main, context.Background(), time.Second)
	if !PyThreadState_SetMaxSteps(main, 100000, errBudget) {
		t.Fatal("PyThreadState_SetMaxSteps refused the budget")
	}
	c := PyThreadState_Cancellation(main)
	defer c.Release()
	if e := subinterpExec(main, "for i in range(1000):\n    pass"); e != "" {
		t.Fatal(e)
	}
	before := PyThreadState_Steps(main)
	if before < 1000 {
		t.Fatalf("the main interpreter took %d steps", before)
	}

	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if got := PyThreadState_Steps(sub); got != before {
		t.Errorf("the subinterpreter's thread state starts at %d steps, not at the Run's %d", got, before)
	}
	if e := subinterpExec(sub, "for i in range(10**6):\n    pass"); e != "KeyboardInterrupt" {
		t.Errorf("the loop of the subinterpreter raised %q, not the interrupt of the budget", e)
	}
	if i, overflow := PyLong_AsLongAndOverflow(subinterpGlobal(t, sub, "i")); overflow != 0 || i >= 999999 {
		t.Errorf("the loop of the subinterpreter ran to its end")
	}
	steps := PyThreadState_Steps(sub)
	if steps <= 100000 || steps > 101000 {
		t.Errorf("the budget of 100000 steps stopped the subinterpreter after %d", steps)
	}
	if err := c.Interrupted(); err != errBudget {
		t.Errorf("the cancellation's error is %v, not the budget's", err)
	}
	Py_EndInterpreter(sub)
	_PyThreadState_Swap(runtime, nil, main)
	if got := PyThreadState_Steps(main); got < steps {
		t.Errorf("the Run's thread state has %d steps back, not the %d that its thread took", got, steps)
	}
	if !_Py_eval_breaker_bit_is_set(main, _PY_STEPS_BIT) {
		t.Errorf("the budget did not go back to the Run's thread state")
	}
	if e := subinterpExec(main, "while True:\n    pass"); e != "KeyboardInterrupt" {
		t.Errorf("the main interpreter raised %q", e)
	}
	PyThreadState_SetMaxSteps(main, 0, nil)
}

// TestSubinterpAudit checks the audit event of a new interpreter, raised
// in the caller's, and the embedder's audit hook, which the run's
// subinterpreters share.
func TestSubinterpAudit(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	var mu sync.Mutex
	events := map[string][]int64{}
	PySys_SetInterpreterAuditHook(main.interp, func(ts *ThreadState, event string, args Value) int {
		if strings.HasPrefix(event, "cpython.") || event == "subinterp.test" {
			mu.Lock()
			events[event] = append(events[event], ts.interp.id)
			mu.Unlock()
		}
		if event == "subinterp.deny" {
			PyErr_SetString(ts, PyExc_PermissionError, "denied")
			return -1
		}
		return 0
	})
	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if e := subinterpExec(sub, "import sys\nsys.audit('subinterp.test')"); e != "" {
		t.Fatal(e)
	}
	if e := subinterpExec(sub, "import sys\nsys.audit('subinterp.deny')"); e != "PermissionError: denied" {
		t.Errorf("the hook did not deny the event in the subinterpreter: %q", e)
	}
	Py_EndInterpreter(sub)
	_PyThreadState_Swap(runtime, nil, main)
	mu.Lock()
	defer mu.Unlock()
	for event, want := range map[string]string{
		"cpython.PyInterpreterState_New":   "[0]",
		"subinterp.test":                   "[1]",
		"cpython.PyInterpreterState_Clear": "[1]",
	} {
		if got := fmt.Sprint(events[event]); got != want {
			t.Errorf("%s in interpreters %s, want %s", event, got, want)
		}
	}
}
