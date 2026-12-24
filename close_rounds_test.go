package orochi

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// closeWithin calls close and fails the test when it does not
// return.
func closeWithin(t *testing.T, close func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close: %v", err)
		}
	case <-time.After(hangTime):
		t.Fatal("Close did not return")
	}
}

// endlessExit are programs whose exit starts new work each time. The threads
// are started by exit functions, because those that a Run starts are daemons.
var endlessExit = map[string]string{
	"an exit function that starts a thread that registers it": `
import atexit, threading, time
def register():
    time.sleep(0.001)  # until atexit has emptied its list
    atexit.register(f)
@atexit.register
def f():
    threading.Thread(target=register).start()
`,
	"a thread that nothing waits for": `
import atexit, sys, threading
@atexit.register
def f():
    threading.Thread(target=threading.Event().wait).start()
    del sys.modules['threading']
`,
	"a subinterpreter": `
import _interpreters
_interpreters.exec(_interpreters.create(), '''
import atexit, threading, time
def register():
    time.sleep(0.001)
    atexit.register(f)
@atexit.register
def f():
    threading.Thread(target=register).start()
''')
`,
}

// TestCloseEnds checks that Interpreter.Close returns whatever the exit
// functions and the threads of the code start, and that no thread is left.
func TestCloseEnds(t *testing.T) {
	for name, code := range endlessExit {
		t.Run(name, func(t *testing.T) {
			threads := interpreterThreads()
			var out bytes.Buffer
			i, err := New(Options{Stdlib: stdlib.FS, Stdout: &out, Stderr: &out})
			if err != nil {
				t.Fatal(err)
			}
			if err := i.Run(context.Background(), func(th *Thread) error {
				return th.Exec(code)
			}); err != nil {
				t.Fatal(err)
			}
			closeWithin(t, i.Close)
			if left := threadsLeft(threads); left != "" {
				t.Errorf("a thread is left:\n%s", left)
			}
		})
	}
}

// TestCloseRunsLaterExitFunctions checks that Close calls the exit functions
// that exit functions and threads register, as CPython 3.15 does.
func TestCloseRunsLaterExitFunctions(t *testing.T) {
	var out bytes.Buffer
	i, err := New(Options{Stdlib: stdlib.FS, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatal(err)
	}
	if err := i.Run(context.Background(), func(th *Thread) error {
		return th.Exec(`
import atexit, threading, time
def register(n):
    while atexit._ncallbacks(): time.sleep(0.001)  # until atexit has emptied its list
    atexit.register(f, n)
def f(n):
    print(n)
    if n:
        threading.Thread(target=register, args=(n - 1,)).start()
atexit.register(f, 5)
`)
	}); err != nil {
		t.Fatal(err)
	}
	closeWithin(t, i.Close)
	if got := strings.Fields(out.String()); strings.Join(got, "") != "543210" {
		t.Errorf("got %q", out.String())
	}
}

// TestExecutorCloseEndsAgain checks that Executor.Close returns within its
// grace periods when the exit goes on without an end.
func TestExecutorCloseEndsAgain(t *testing.T) {
	programs := map[string]string{
		"an exit function of a subinterpreter that runs forever": `
import _interpreters
_interpreters.exec(_interpreters.create(), '''
import atexit
@atexit.register
def f():
    while True: pass
''')
`,
		"an exit function that swallows the interrupt": `
import atexit
def f():
    atexit.register(f)
    try:
        while True: pass
    except BaseException:
        pass
f2 = atexit.register(f)
`,
	}
	for name, code := range endlessExit {
		programs[name] = code
	}
	for name, code := range programs {
		t.Run(name, func(t *testing.T) {
			e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, CancelGrace: 200 * time.Millisecond,
				NoSandbox: runtime.GOOS == "windows"})
			if err != nil {
				t.Fatal(err)
			}
			if res := execute(t, e, code); res.Stop != StopFinished {
				t.Fatalf("%s", resultJSON(res))
			}
			closeWithin(t, e.Close)
		})
	}
}
