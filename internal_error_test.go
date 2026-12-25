//go:build darwin || linux

package orochi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// The end of an interpreter by a mistake in orochi's own code (runtime_end.go in
// internal/vm).

// The test binary, and so the child processes that it runs, have a built-in module
// _mistake, whose functions make mistakes in the code of internal/vm, with what
// it never gets from Python code.
func init() {
	mistake := func(name string, f func(ts *vm.ThreadState)) vm.PyMethodDef {
		return vm.PyMethodDef{MlName: name, MlMeth: func(ts *vm.ThreadState, _ vm.Value, _ []vm.Value) vm.Value {
			f(ts)
			return vm.Py_None
		}, MlFlags: vm.METH_FASTCALL}
	}
	def := &vm.PyModuleDef{MName: "_mistake",
		MMethods: []vm.PyMethodDef{
			mistake("pointer", func(*vm.ThreadState) { vm.PyErr_Clear(nil) }),
			mistake("fatal", func(*vm.ThreadState) { vm.Py_FatalError("of a test") }),
			mistake("list", func(ts *vm.ThreadState) { vm.PyList_New(-1) }),
		},
		MSlots: []vm.PyModuleDef_Slot{{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED}},
	}
	vm.PyImport_AppendInittab("_mistake", func(ts *vm.ThreadState) vm.Value { return vm.PyModule_FromDef(ts, def) })
}

// checkInternalError checks that err is that of a mistake whose value has the text
// value, that a later Run gets it too, and that Close returns.
func checkInternalError(t testing.TB, it *testInterpreter, err error, value string) {
	t.Helper()
	var mistake *InternalError
	if !errors.As(err, &mistake) {
		t.Errorf("error %v, want an InternalError\nstderr:\n%s", err, it.stderr.String())
	} else if text := fmt.Sprint(mistake.Value); !strings.Contains(text, value) || !strings.Contains(err.Error(), text) ||
		!bytes.Contains(mistake.Stack, []byte("internal/vm.")) {
		t.Errorf("%v\nvalue %v, want one with %q\n%s", err, mistake.Value, value, mistake.Stack)
	}
	if it.stderr.Len() != 0 {
		t.Errorf("stderr:\n%s", it.stderr.String())
	}
	checkEnded(t, it, err)
}

// TestInternalError makes mistakes in each kind of goroutine that runs Python code:
// each ends its interpreter with an error, and another interpreter goes on.
func TestInternalError(t *testing.T) {
	other := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, other)
	if err := other.Exec(context.Background(), "n = 0"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, code, value string }{
		{"pointer", "_mistake.pointer()", "nil pointer"},
		{"fatal", "_mistake.fatal()", "Fatal Python error: of a test"},
		{"argument", "_mistake.list()", "PyList_New"},
		{"handlers", "try:\n    _mistake.pointer()\nexcept BaseException:\n    print('except')\nfinally:\n    print('finally')", "nil pointer"},
		{"finalizer", "class A:\n    def __del__(self): _mistake.pointer()\na = A()\na = None\nwhile True: gc.collect()", "nil pointer"},
		{"thread", "threading.Thread(target=_mistake.pointer).start()\nwhile True: pass", "nil pointer"},
		{"waits", "threading.Thread(target=_mistake.pointer).start()\nthreading.Event().wait()", "nil pointer"},
		{"task", "async def f(): _mistake.pointer()\nasync def g(): await asyncio.gather(asyncio.sleep(3600), f())\nasyncio.run(g())", "nil pointer"},
		{"subinterpreter", "interp = interpreters.create()\ninterp.exec('import _mistake; _mistake.pointer()')", "nil pointer"},
		{"callback", "c = sqlite3.connect(':memory:')\nc.create_function('f', 0, _mistake.pointer)\nc.execute('select f()')", "nil pointer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			it := startTestInterpreter(t, nil)
			ctx, cancel := context.WithTimeout(context.Background(), hangTime)
			defer cancel()
			checkInternalError(t, it, it.Exec(ctx, "import _mistake, asyncio, gc, sqlite3, threading\nfrom concurrent import interpreters\n"+tt.code), tt.value)
			if it.stdout.Len() != 0 {
				t.Errorf("Python code ran after the mistake: %q", it.stdout.String())
			}
			if err := other.Exec(context.Background(), "n += 1; assert sum(range(1000)) == 499500"); err != nil {
				t.Errorf("another interpreter: %v", err)
			}
		})
	}
}

// TestInternalErrorHostPanicMeanwhile checks the panics of the host's code that come
// while another thread's mistake ends the interpreter: also that of a deferred
// function, which the end itself runs.
func TestInternalErrorHostPanicMeanwhile(t *testing.T) {
	for _, code := range []string{"host.detached()", "host.deferred()"} {
		var it *testInterpreter
		waits := make(chan struct{})
		end := func() {
			close(waits)
			for !vm.PyInterpreterState_HasEnded(it.vmInterp) {
				time.Sleep(time.Millisecond)
			}
		}
		module := NewModule("host", Members{
			"waits": Func("waits", func(th *Thread, args Args) (Object, error) {
				th.Detach(func() { <-waits })
				return None, nil
			}),
			"detached": Func("detached", func(th *Thread, args Args) (Object, error) {
				th.Detach(func() { end(); panic("mine") })
				return None, nil
			}),
			"deferred": Func("deferred", func(th *Thread, args Args) (Object, error) {
				defer func() { panic("mine") }()
				th.Detach(end)
				return None, nil
			}),
		})
		it = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
		r, err := func() (r any, err error) {
			defer func() { r = recover() }()
			ctx, cancel := context.WithTimeout(context.Background(), hangTime)
			defer cancel()
			return nil, it.Exec(ctx, "import _mistake, host, threading\nthreading.Thread(target=lambda: (host.waits(), _mistake.pointer())).start()\n"+code)
		}()
		if r != "mine" {
			t.Errorf("%s: the panic of the host became %v, error %v", code, r, err)
		}
		checkInternalError(t, it, it.Exec(context.Background(), "pass"), "nil pointer")
	}
}

// TestInternalErrorClose makes mistakes in the code that runs at the end of an
// interpreter: Close tells of them, once, and what comes after them does not run.
func TestInternalErrorClose(t *testing.T) {
	for _, code := range []string{
		"import atexit, _mistake\natexit.register(print, 'no')\natexit.register(_mistake.pointer)",
		"import threading, _mistake\ndef f():\n    threading.main_thread().join()\n    _mistake.pointer()\nthreading.Thread(target=f, daemon=False).start()",
		"import _mistake\nclass A:\n    def __del__(self, f=_mistake.pointer): f()\na = A()",
		"import _mistake, weakref\nclass A: pass\na = A()\nweakref.finalize(a, _mistake.pointer)",
		"import _mistake, sys\nclass O:\n    closed = False\n    def flush(self): _mistake.pointer()\nsys.stdout = O()",
		"import warnings; warnings.simplefilter('ignore')\nfrom concurrent import interpreters\ni = interpreters.create()\ni.exec('import atexit, _mistake; atexit.register(_mistake.pointer)')",
	} {
		for _, limit := range []bool{false, true} {
			it := startTestInterpreter(t, nil)
			if err := it.Exec(context.Background(), code); err != nil {
				t.Fatalf("%s\n%v", code, err)
			}
			closed := make(chan error, 1)
			go func() {
				if limit {
					ctx, cancel := context.WithTimeout(context.Background(), hangTime)
					defer cancel()
					closed <- it.CloseContext(ctx)
				} else {
					closed <- it.Close()
				}
			}()
			select {
			case err := <-closed:
				var mistake *InternalError
				if !errors.As(err, &mistake) || !strings.Contains(err.Error(), "nil pointer") {
					t.Errorf("%s\nClose: %v", code, err)
				}
			case <-time.After(hangTime):
				t.Fatalf("%s\nClose does not return\n%s", code, goroutineStacks())
			}
			if err := it.Close(); err != nil {
				t.Errorf("%s\nthe second Close: %v", code, err)
			}
			if out := it.stdout.String() + it.stderr.String(); out != "" {
				t.Errorf("%s\noutput: %s", code, out)
			}
		}
	}
}

// TestInternalErrorSession checks what a session of an Executor tells of a
// mistake, and that the next code runs in a new session.
func TestInternalErrorSession(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{})
		execute(t, e, "x = 1")
		res := execute(t, e, "import _mistake\nprint('before', flush=True)\n_mistake.pointer()")
		if res.Stop != StopCrash || !res.SessionLost || res.Hint == "" {
			t.Errorf("the mistake: %s", resultJSON(res))
		}
		if e.cfg != nil {
			// The report of the child is that of its interpreter.
			if !strings.Contains(res.Stderr, "nil pointer") || !strings.Contains(res.Stderr, "internal/vm.") || res.Crash != nil {
				t.Errorf("the mistake in the child: %s", resultJSON(res))
			}
		} else {
			var mistake *InternalError
			if !errors.As(res.Crash, &mistake) || !errors.Is(res.Crash, ErrInterpreterEnded) || !strings.Contains(res.Hint, "internal error") ||
				res.Stdout != "before\n" || res.Stderr != "" {
				t.Errorf("the mistake: %v\n%s", res.Crash, resultJSON(res))
			}
		}
		if res := execute(t, e, "'x' in globals()"); res.Stop != StopFinished || res.Value != "False" || res.Crash != nil {
			t.Errorf("the next code: %s", resultJSON(res))
		}
	})
}
