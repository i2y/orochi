//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestInternalErrorMore makes mistakes in the places in which orochi calls Python code
// itself, and beside threads that compute.
func TestInternalErrorMore(t *testing.T) {
	for _, tt := range []struct{ name, code string }{
		{"weak reference", "class A: pass\na = A()\nr = weakref.ref(a, lambda r: _mistake.pointer())\na = None\nwhile True: gc.collect()"},
		{"trace", "def f(): pass\nsys.settrace(lambda *a: _mistake.pointer())\nf()"},
		{"profile", "def f(): pass\nsys.setprofile(lambda *a: _mistake.pointer())\nf()"},
		{"monitoring", "m = sys.monitoring\nm.use_tool_id(1, 'x')\nm.register_callback(1, m.events.PY_START, lambda *a: _mistake.pointer())\nm.set_events(1, m.events.PY_START)\ndef f(): pass\nf()"},
		{"signal in a wait", "threading.Timer(0, _mistake.pointer).start()\ntime.sleep(3600)"},
		{"own GIL", "interp = interpreters.create()\nthreading.Thread(target=interp.exec, args=('import _mistake; _mistake.pointer()',)).start()\nwhile True: pass"},
		{"beside an own GIL", "interp = interpreters.create()\nr, w = os.pipe()\nthreading.Thread(target=interp.exec, args=(f'import os\\nos.write({w}, b\"x\")\\nwhile True: pass',)).start()\nos.read(r, 1)\n_mistake.pointer()"},
		{"generator", "def f():\n    try: yield\n    finally: _mistake.pointer()\ng = f()\nnext(g)\ng.close()"},
		{"import", "import importlib.abc, importlib.machinery\nclass F(importlib.abc.MetaPathFinder):\n    def find_spec(self, *a): _mistake.pointer()\nsys.meta_path.insert(0, F())\nimport not_there"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			it := startTestInterpreter(t, nil)
			ctx, cancel := context.WithTimeout(context.Background(), hangTime)
			defer cancel()
			checkInternalError(t, it, it.Exec(ctx, "import _mistake, gc, os, sys, threading, time, weakref\nfrom concurrent import interpreters\n"+tt.code), "nil pointer")
		})
	}
}

// TestInternalErrorInterrupted makes a mistake in the code that the end of the context
// of a Run, or of a CloseContext, interrupts: the error is that of the mistake, for
// CloseContext that of the context too, and the interpreter has ended.
func TestInternalErrorInterrupted(t *testing.T) {
	const code = `
import _mistake, host
def f():
    try:
        host.end()
        while True: pass
    except KeyboardInterrupt:
        _mistake.pointer()
`
	for _, closes := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), hangTime)
		defer cancel()
		module := NewModule("host", Members{"end": Func("end", func(*Thread, Args) (Object, error) {
			cancel()
			return None, nil
		})})
		it := startTestInterpreter(t, func(o *Options) { o.Modules, o.CancelGrace = []*Module{module}, hangTime })
		if !closes {
			checkInternalError(t, it, it.Exec(ctx, code+"f()"), "nil pointer")
			continue
		}
		if err := it.Exec(context.Background(), code+"import atexit\natexit.register(f)"); err != nil {
			t.Fatal(err)
		}
		closed := make(chan error, 1)
		go func() { closed <- it.CloseContext(ctx) }()
		select {
		case err := <-closed:
			var mistake *InternalError
			if !errors.As(err, &mistake) || !strings.Contains(err.Error(), "nil pointer") || !errors.Is(err, context.Canceled) {
				t.Errorf("CloseContext: %v", err)
			}
		case <-time.After(hangTime):
			t.Fatalf("CloseContext does not return\n%s", goroutineStacks())
		}
	}
}

// TestInternalErrorCloseLeavesNothing makes a mistake at the end of an interpreter that
// has threads in waits, a subinterpreter, open files and a database with a lock:
// nothing of it is left after Close, and another interpreter has the database.
func TestInternalErrorCloseLeavesNothing(t *testing.T) {
	other := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, other)
	file := filepath.Join(t.TempDir(), "db")
	fds, goroutines := openFDs(), runtime.NumGoroutine()
	it := startTestInterpreter(t, func(o *Options) { o.Sandbox = &Sandbox{Read: o.Path, Write: []string{filepath.Dir(file)}} })
	ctx, cancel := context.WithTimeout(context.Background(), hangTime)
	defer cancel()
	if err := it.Exec(ctx, fmt.Sprintf(`
import _mistake, atexit, os, queue, sqlite3, threading, time
from concurrent import interpreters
c = sqlite3.connect(%q, isolation_level=None)
c.execute("create table t (x)")
c.execute("begin exclusive")
i = interpreters.create()
r, w = os.pipe()
for f in time.sleep, lambda n: queue.Queue().get(), lambda n: os.read(r, 1), lambda n: i.exec("import time; time.sleep(3600)"):
    threading.Thread(target=f, args=(3600,), daemon=True).start()
atexit.register(_mistake.pointer)
`, file)); err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- it.Close() }()
	select {
	case err := <-closed:
		var mistake *InternalError
		if !errors.As(err, &mistake) {
			t.Errorf("Close: %v", err)
		}
	case <-time.After(hangTime):
		t.Fatalf("Close does not return\n%s", goroutineStacks())
	}
	if err := other.Exec(ctx, fmt.Sprintf("import sqlite3\nc = sqlite3.connect(%q, timeout=60)\nc.execute('insert into t values (1)')\nc.commit()\nc.close()", file)); err != nil {
		t.Errorf("the database: %v", err)
	}
	if !comesTrue(func() bool { return openFDs() <= fds && runtime.NumGoroutine() <= goroutines }) {
		t.Errorf("%d descriptors and %d goroutines, %d and %d before\n%s", openFDs(), runtime.NumGoroutine(), fds, goroutines, goroutineStacks())
	}
}

// panickingContext is a context of the host whose Done panics.
type panickingContext struct{ context.Context }

func (panickingContext) Done() <-chan struct{} { panic("mine") }

// TestCloseContextHostPanic checks that a panic of the host's own context goes on to the
// host, and that the interpreter can be closed after it.
func TestCloseContextHostPanic(t *testing.T) {
	it := startTestInterpreter(t, nil)
	func() {
		defer func() {
			if r := recover(); r != "mine" {
				t.Errorf("the panic became %v", r)
			}
		}()
		it.CloseContext(panickingContext{context.Background()})
	}()
	done := make(chan error, 1)
	go func() { done <- it.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Minute):
		t.Fatal("Close did not return")
	}
}

// TestInternalErrorAsyncTool makes a mistake in the code of this package on the goroutine
// of an asynchronous tool: it is not the host's, although the package raises it again.
func TestInternalErrorAsyncTool(t *testing.T) {
	var none *Executor
	e := newTestExecutor(t, ExecOptions{Tools: []Tool{{Name: "wrong", Async: true, Call: func(context.Context, string) (string, error) {
		return fmt.Sprint(none.closed), nil
	}}}})
	res := execute(t, e, "import tools\nawait tools.wrong()")
	var mistake *InternalError
	if res.Stop != StopCrash || !errors.As(res.Crash, &mistake) || !strings.Contains(mistake.where, "TestInternalErrorAsyncTool") {
		t.Errorf("%s\n%v", resultJSON(res), res.Crash)
	}
	if res = execute(t, e, "1 + 1"); res.Value != "2" {
		t.Errorf("the next Execute: %s", resultJSON(res))
	}
}
