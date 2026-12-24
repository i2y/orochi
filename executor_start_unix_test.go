//go:build darwin || linux

package orochi

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// TestChildStartContext ends the context of a call that waits for a child
// process that does not get ready: the child is killed.
func TestChildStartContext(t *testing.T) {
	done, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := RunCode(done, "1", childOpts(ExecOptions{Stdlib: stdlib.FS}))
	neverRan(t, "RunCode with a context that is done", res, err, StopCancelled)

	dir := t.TempDir()
	pids, marker := filepath.Join(dir, "pids"), filepath.Join(dir, "marker")
	never := `echo $$ >> '` + pids + `'; read init; read more; sleep 1000`
	limited := func(where string, f func(ctx context.Context)) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		start := time.Now()
		f(ctx)
		if d := time.Since(start) - 300*time.Millisecond; d > 2*limitedTestTime {
			t.Errorf("%s took %v after the end of the context", where, d)
		} else {
			t.Logf("%s: %v after the end of the context", where, d)
		}
	}
	limited("RunCode", func(ctx context.Context) {
		res, err := RunCode(ctx, "1", ExecOptions{Backend: ChildProcess, Command: []string{"/bin/sh", "-c", never}, Confine: ConfineNone})
		neverRan(t, "RunCode", res, err, StopTime)
	})

	// A child that gets ready once and then ends; the next one does not.
	opts := fakeChild("exit 0")
	opts.Command[2] = `if [ -e '` + marker + `' ]; then ` + never + `; fi; : > '` + marker + `'; ` + opts.Command[2]
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	waitChildEnd(t, e)
	if res, err := e.Execute(context.Background(), "1"); err != nil || !res.SessionLost {
		t.Fatalf("the Execute that finds the loss: %+v, %v", res, err)
	}
	limited("Execute", func(ctx context.Context) {
		res, err := e.Execute(ctx, "1")
		neverRan(t, "Execute", res, err, StopTime)
	})
	limited("Modules", func(ctx context.Context) {
		_, err := e.Modules(ctx)
		interruptedStart(t, "Modules", err, context.DeadlineExceeded)
	})

	text, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	children := strings.Fields(string(text))
	if len(children) != 3 {
		t.Errorf("%d children, want 3", len(children))
	}
	for _, s := range children {
		pid, err := strconv.Atoi(s)
		if err != nil || pid <= 1 {
			t.Fatalf("process id %q", s)
		}
		if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
			t.Errorf("the child %d is still there: %v", pid, err)
		}
	}
}
