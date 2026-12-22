package orochi

import (
	"runtime"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// TestExecutorCloseEndsSubinterpreter checks that Executor.Close returns
// within its grace periods when an exit function of a subinterpreter that the
// code left behind runs forever.
func TestExecutorCloseEndsSubinterpreter(t *testing.T) {
	e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, CancelGrace: 200 * time.Millisecond,
		NoSandbox: runtime.GOOS == "windows"})
	if err != nil {
		t.Fatal(err)
	}
	res := execute(t, e, `
import _interpreters
_interpreters.exec(_interpreters.create(), '''
import atexit
@atexit.register
def f():
    while True: pass
''')
`)
	if res.Stop != StopFinished {
		t.Fatalf("%s", resultJSON(res))
	}
	done := make(chan error, 1)
	go func() { done <- e.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close: %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("Close did not return")
	}
}
