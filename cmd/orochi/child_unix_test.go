//go:build darwin || linux

package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// TestExecutorChildCommand runs an Executor of the ChildProcess backend with
// the orochi command (this test binary, which runs main for a child) as its
// child: a session, a tool, a memory limit, and the loss of a session.
func TestExecutorChildCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tools := []orochi.Tool{{Name: "double", Params: []string{"n"}, Call: func(ctx context.Context, args string) (string, error) {
		return `{"result": 42}`, nil
	}}, {Name: "end", Call: func(context.Context, string) (string, error) {
		time.AfterFunc(10*time.Millisecond, cancel)
		return "", nil
	}}}
	e, err := orochi.NewExecutor(orochi.ExecOptions{
		Backend: orochi.ChildProcess, Command: []string{os.Args[0]}, Tools: tools, MemoryLimit: 256 << 20,
		Limits: orochi.Limits{Timeout: 5 * time.Minute}, CancelGrace: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	run := func(code string) *orochi.Result {
		t.Helper()
		res, err := e.Execute(context.Background(), code)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := run("import tools, sys\nx = tools.double(21)['result']\nprint('hi', file=sys.stderr)\nx")
	if res.Stop != orochi.StopFinished || res.Value != "42" || res.Stderr != "hi\n" {
		t.Fatalf("%+v", res)
	}
	if res := run("bytearray(1 << 40)"); res.Stop != orochi.StopMemory || res.SessionLost {
		t.Fatalf("%+v", res)
	}
	if res := run("x"); res.Value != "42" {
		t.Fatalf("%+v", res)
	}
	// The interrupt that comes before the wait is caught.
	res, err = e.Execute(ctx, "import _stuck\ntry:\n    tools.end()\n    _stuck.wait()\nexcept BaseException:\n    _stuck.wait()")
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != orochi.StopCancelled && res.Stop != orochi.StopCrash || !res.SessionLost {
		t.Fatalf("%+v", res)
	}
	if res := run("x"); res.Exception == nil || res.Exception.Type != "NameError" {
		t.Fatalf("%+v", res)
	}
}
