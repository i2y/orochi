package orochi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"weak"

	"github.com/i2y/orochi/stdlib"
)

// interruptedStart checks the error of a start that the end of its context
// ended.
func interruptedStart(t *testing.T, where string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) || !strings.Contains(err.Error(), "orochi: ") {
		t.Errorf("%s: error %v, want one that wraps %q", where, err, want)
	}
}

// loseSession makes the next call on e start a new session, as after a loss.
func loseSession(t *testing.T, e *Executor) {
	t.Helper()
	e.cancelSession()
	if err := e.interp.closeContext(e.session, 0); err != nil {
		t.Fatal(err)
	}
	e.interp = nil
}

// TestExecutorStartContext ends the context of RunCode, and of the Execute and
// the Modules that start a new session, in the start.
func TestExecutorStartContext(t *testing.T) {
	done, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := RunCode(done, "1", ExecOptions{Stdlib: stdlib.FS})
	if res != nil {
		t.Errorf("RunCode with a context that is done: %+v", res)
	}
	interruptedStart(t, "RunCode with a context that is done", err, context.Canceled)
	if res, err := RunCode(nil, "1 + 1", ExecOptions{Stdlib: stdlib.FS}); err != nil || res.Value != "2" { //nolint:staticcheck // nil is no context
		t.Errorf("RunCode without a context: %+v, %v", res, err)
	}

	e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for range 3 {
		loseSession(t, e)
		_, err := e.Execute(done, "1")
		interruptedStart(t, "Execute", err, context.Canceled)
		_, err = e.Modules(done)
		interruptedStart(t, "Modules", err, context.Canceled)
		if res, err := e.Execute(context.Background(), "x = 6; x * 7"); err != nil || res.Value != "42" {
			t.Errorf("the Execute after them: %+v, %v", res, err)
		}
	}
	// The session is there: the end of the context is a stop of the Execute.
	if res, err := e.Execute(done, "x"); err != nil || res.Stop != StopCancelled {
		t.Errorf("Execute in a session: %+v, %v", res, err)
	}
}

// TestRunCodeStartAnywhere ends the context at many points of the start of
// RunCode: it returns a Result, or an error that wraps the context's, and
// nothing is left.
func TestRunCodeStartAnywhere(t *testing.T) {
	results, k := 0, 0
	var longest time.Duration
	failedStarts(t, 100, func() weak.Pointer[startFS] {
		after := time.Duration(k) * 300 * time.Microsecond
		if k%10 == 9 {
			after = time.Minute
		}
		k++
		lib := &startFS{base: stdlib.FS}
		tool := Tool{Name: "t", Call: func(context.Context, string) (string, error) { return "", nil }}
		ctx, cancel := context.WithTimeout(context.Background(), after)
		defer cancel()
		start := time.Now()
		res, err := RunCode(ctx, "1", ExecOptions{Stdlib: lib, Tools: []Tool{tool}, CancelGrace: 20 * time.Millisecond})
		longest = max(longest, time.Since(start)-after)
		if (res == nil) == (err == nil) {
			t.Errorf("after %v: %+v, %v", after, res, err)
		}
		if err != nil {
			interruptedStart(t, fmt.Sprint("after ", after), err, context.DeadlineExceeded)
		} else {
			results++
		}
		return weak.Make(lib)
	})
	t.Logf("%d of %d calls had a Result; the longest call returned %v after the end of its context", results, k, longest)
	if results == 0 {
		t.Error("no call had a Result")
	}
	if longest > limitedTestTime {
		t.Errorf("RunCode took %v after the end of its context", longest)
	}
}
