package orochi

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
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

// neverRan checks what a call returned whose code did not run, as the end of its
// context ended the start of the session.
func neverRan(t *testing.T, where string, res *Result, err error, want StopReason) {
	t.Helper()
	if err != nil || res.Stop != want || !strings.HasPrefix(res.Hint, "The code did not run: ") || res.Exception != nil {
		t.Errorf("%s: %+v, %v; want %s and a hint", where, res, err, want)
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
// the Modules that start a new session, in the start: the code does not run, and
// the Result says so, as that of a context that is done once the session is there.
func TestExecutorStartContext(t *testing.T) {
	done, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := RunCode(done, "1", ExecOptions{Stdlib: stdlib.FS})
	neverRan(t, "RunCode with a context that is done", res, err, StopCancelled)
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
		res, err := e.Execute(done, "1")
		neverRan(t, "Execute", res, err, StopCancelled)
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
// RunCode, at or soon after an Open of its library or by a deadline: the Result
// says that the code did not run, or what it did, and nothing is left.
func TestRunCodeStartAnywhere(t *testing.T) {
	const times = 60
	results, k := 0, 0
	var opens int64 // of a start
	failedStarts(t, times, func() weak.Pointer[startFS] {
		ends := newEndableContext()
		ctx := context.Context(ends)
		where, stop, reason := "never", StopCancelled, context.Canceled
		if k%3 == 0 {
			stop, reason = StopTime, context.DeadlineExceeded
		}
		var at func(n int64) error
		switch {
		case k%20 == 0:
			// The first of them counts the Opens.
		case k%5 != 1:
			after := time.Duration(k-2) * 300 * time.Microsecond
			where, stop = fmt.Sprint("after ", after), StopTime
			limited, cancel := context.WithTimeout(ctx, after)
			defer cancel()
			ctx = limited
		default:
			last := 1 + int64(k)*opens/times
			where = fmt.Sprintf("at Open %d of %d", last, opens)
			at = func(n int64) error {
				if n == last && k%2 == 0 {
					ends.end(reason)
				} else if n == last {
					time.AfterFunc(rand.N(300*time.Microsecond), func() { ends.end(reason) })
				}
				return nil
			}
		}
		lib := &startFS{base: stdlib.FS, at: at}
		tool := Tool{Name: "t", Call: func(context.Context, string) (string, error) { return "", nil }}
		res, err := RunCode(ctx, "1", ExecOptions{Stdlib: lib, Tools: []Tool{tool}, Limits: Limits{Timeout: time.Minute}, CancelGrace: 20 * time.Millisecond})
		switch {
		case err != nil:
			t.Errorf("%s: %v", where, err)
		case res.Hint != "":
			neverRan(t, where, res, err, stop)
		case res.Stop == StopFinished && res.Value == "1" || res.Stop == stop:
			results++
		default:
			t.Errorf("%s: %+v", where, res)
		}
		if k == 0 {
			opens = lib.opens.Load()
		}
		k++
		return weak.Make(lib)
	})
	t.Logf("%d of %d calls ran the code; a start opens %d files", results, k, opens)
	if results == 0 || results == k {
		t.Errorf("%d of %d calls ran the code", results, k)
	}
}
