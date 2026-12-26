//go:build darwin || linux

package orochi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// childCommand is the child of the Executors of the tests: the test binary, or
// the program that OROCHI_TEST_CHILD names, such as a build of the test binary
// without the race detector, which makes a run of the host side under -race
// fast.
func childCommand() []string {
	if p := os.Getenv("OROCHI_TEST_CHILD"); p != "" {
		return []string{p}
	}
	return []string{os.Args[0]}
}

// childOpts makes opts the options of the ChildProcess backend, whose child
// is the test binary.
func childOpts(opts ExecOptions) ExecOptions {
	opts.Backend = ChildProcess
	opts.Command = childCommand()
	return opts
}

func newChildExecutor(t *testing.T, opts ExecOptions) *Executor {
	t.Helper()
	e, err := NewExecutor(childOpts(opts))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return e
}

// sameResult compares the Results of the two backends, without the fields
// that differ by their nature: the time, and the memory of the process.
func sameResult(a, b *Result) bool {
	x, y := *a, *b
	x.Duration, y.Duration, x.ProcessMemory, y.ProcessMemory = 0, 0, 0, 0
	return reflect.DeepEqual(x, y)
}

var diffTools = []Tool{
	{Name: "add", Description: "Add a and b.", Params: []string{"a", "b"}, Call: func(ctx context.Context, args string) (string, error) {
		var in struct{ A, B float64 }
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", err
		}
		return fmt.Sprint(in.A + in.B), nil
	}},
	{Name: "echo", Call: func(ctx context.Context, args string) (string, error) { return args, nil }},
	{Name: "text", Call: func(ctx context.Context, args string) (string, error) { return "plain text \xff\xfe é", nil }},
	{Name: "fail", Call: func(ctx context.Context, args string) (string, error) {
		return "", errors.New("the service is down \xff")
	}},
	{Name: "wait", Call: func(ctx context.Context, args string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}},
}

// TestChildDifferential runs the same programs in both backends, and
// requires the same Result, field by field and byte by byte.
func TestChildDifferential(t *testing.T) {
	tmp, shared := t.TempDir(), t.TempDir()
	goes, did := filepath.Join(shared, "goes"), filepath.Join(shared, "did")
	// between lets the thread of a case go on while no Execute runs, and waits
	// until it has done its work.
	between := func(t *testing.T) {
		if err := os.WriteFile(goes, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if !comesTrue(func() bool { _, err := os.Stat(did); return err == nil }) {
			t.Fatal("the thread does not go on")
		}
		os.Remove(goes)
		os.Remove(did)
	}
	const thread = "import os, threading, time\ndef later(work):\n    while not os.path.exists(%s): time.sleep(0.001)\n    work()\n    open(%s, 'w').close()\n"
	later := fmt.Sprintf(thread, pyStr(goes), pyStr(did))
	threads := &Sandbox{Write: []string{shared}}
	type diffCase struct {
		name  string
		opts  ExecOptions
		codes []string
		// between runs before the last Execute.
		between func(t *testing.T)
		// limit is the time that the ctx of the first Execute has.
		limit time.Duration
		// loose compares the Stop and the exception type only, for the stops
		// that land where the clock puts them.
		loose bool
		once  bool // RunCode of codes[0]
	}
	cases := []diffCase{
		// The exception of a cell is described within a grace of
		// CancelGrace (at least a second), which a loaded machine can
		// exceed for the 1000 frames of the RecursionError below. The
		// session gives it ten: no code of the session waits for the grace.
		{name: "session", opts: ExecOptions{CancelGrace: 10 * time.Second}, codes: []string{
			"x = 41\nprint('hi')\nx + 1", "x", "x = 5", "None", "'a' * 3",
			"import sys\nprint('err', file=sys.stderr)\n[x, 'é']",
			"def f():\n    return g()\ndef g():\n    raise ValueError('bad')\nf()",
			"1 +", "x = (1,\n", "def f():\nreturn 1", "return 5",
			"import json\njson.loads('{')", "class E(Exception): pass\nraise E('mine')",
			"def r(n): return r(n + 1)\nr(0)",
			"exit()", "quit(4)", "import sys; sys.exit(3)", "raise SystemExit", "raise SystemExit('bye')", "exit('text')",
			"print('still here'); x", "exit",
			"import numpy as np", "from pandas.core import frame", "import no_such_module_here",
			"help(f)",
		}},
		{name: "future", codes: []string{
			"from __future__ import annotations", "def f(x: undefined_name): pass\nf.__annotations__"}},
		{name: "stdin env args", opts: ExecOptions{Stdin: []byte("line1\nl\xffine2\n"), Env: []string{"K=v\xff", "PATH=/x"}, Args: []string{"prog", "a b", "é"}},
			codes: []string{"import sys, os\n(sys.stdin.readline(), os.environ['K'], sorted(os.environ), sys.argv)", "sys.stdin.read()", "sys.stdin.read()"}},
		{name: "path", opts: ExecOptions{Path: []string{"/nonexistent-dir"}}, codes: []string{"import sys\nsys.path[0]"}},
		{name: "thread output", opts: ExecOptions{Sandbox: threads}, codes: []string{
			later + "threading.Thread(target=later, args=(lambda: print('from thread'),)).start()", "1"}, between: between},
		{name: "tools", opts: ExecOptions{Tools: diffTools, Limits: Limits{MaxToolCalls: 5, Timeout: time.Minute}}, codes: []string{
			"import tools\n(tools.add(1, 2), tools.add(a=1, b=0.5), tools.echo(x=[1, 'b'], y=None), tools.echo({'k': 1}), tools.text(), tools.add.__doc__)",
			"try:\n    tools.fail()\nexcept tools.ToolError as e:\n    print('caught', repr(str(e)))\ntools.fail()",
			"tools.add(1, 2, 3)", "tools.add(1, a=2)", "tools.echo(x=object())",
			"for i in range(10):\n    tools.echo(i=i)",
			"tools.echo(s='\\udcff')",
		}},
		{name: "tools threads", opts: ExecOptions{Tools: diffTools}, codes: []string{
			"import tools, threading\nout = []\ndef w(i):\n    out.append(tools.add(i, 1))\nts = [threading.Thread(target=w, args=(i,)) for i in range(8)]\n" +
				"[t.start() for t in ts]\n[t.join() for t in ts]\nsorted(out)"}},
		{name: "tools between", opts: ExecOptions{Tools: diffTools, Sandbox: threads}, codes: []string{
			later + "import tools\nout = []\ndef work():\n    try:\n        tools.echo()\n    except tools.ToolError as e:\n        out.append(str(e))\n" +
				"threading.Thread(target=later, args=(work,)).start()", "out"}, between: between},
		{name: "timeout", opts: ExecOptions{Limits: Limits{Timeout: 400 * time.Millisecond}, CancelGrace: 200 * time.Millisecond},
			codes: []string{"while True: pass"}},
		{name: "deadline", opts: ExecOptions{CancelGrace: 200 * time.Millisecond}, limit: 400 * time.Millisecond,
			codes: []string{"while True: pass", "6 * 7"}},
		{name: "deadline in sleep", opts: ExecOptions{CancelGrace: 200 * time.Millisecond}, limit: 400 * time.Millisecond,
			codes: []string{"import time\ntime.sleep(3600)", "6 * 7"}, loose: true},
		{name: "timeout catching", opts: ExecOptions{Limits: Limits{Timeout: 400 * time.Millisecond}, CancelGrace: 200 * time.Millisecond},
			codes: []string{"while True:\n    try:\n        while True: pass\n    except BaseException:\n        pass"}, loose: true},
		{name: "steps", opts: ExecOptions{Limits: Limits{MaxSteps: 10_000}}, codes: []string{"while True: pass", "sum(range(10))"}},
		{name: "tool calls", opts: ExecOptions{Tools: diffTools, Limits: Limits{MaxToolCalls: 3}}, codes: []string{
			"import tools\nfor i in range(10):\n    tools.echo(i=i)", "1"}},
		{name: "result size", opts: ExecOptions{Limits: Limits{MaxResultSize: 1 << 20}}, codes: []string{"while True: print('y' * 1000)", "1"}, loose: true},
		{name: "output cut", opts: ExecOptions{Limits: Limits{MaxOutput: 10}}, codes: []string{
			"print('あ' * 10)", "print('abc')\n'い' * 10", "import sys\nprint('x', file=sys.stderr)\nprint('あいう')\n'abcdefghijkl'"}},
		{name: "output cut every size", opts: ExecOptions{Limits: Limits{MaxOutput: 7}}, codes: []string{
			"print('é' * 20)", "print('a€' * 20)", "print('a😀' * 20)", "'😀' * 20"}},
		{name: "big output", opts: ExecOptions{Limits: Limits{MaxOutput: 1 << 16, MaxResultSize: 8 << 20}}, codes: []string{
			"print('x' * 5_000_000)", "print('あ' * 100_000)\n'い' * 100_000"}},
		{name: "sandbox", codes: []string{
			"open('/etc/hosts')", "import os\nos.listdir('/')", "import subprocess\nsubprocess.run(['true'])", "import os\nos._exit(3)",
			"import socket\nsocket.create_connection(('127.0.0.1', 9), timeout=1)"}},
		// The write closes its file: a file object that a program drops is
		// closed, and its buffer written, when Go's collector finds it, not
		// when its last reference goes, so the read could come first.
		{name: "sandbox write", opts: ExecOptions{Sandbox: &Sandbox{Write: []string{tmp}}}, codes: []string{
			"with open(" + pyStr(filepath.Join(tmp, "f")) + ", 'w') as f:\n    n = f.write('data')\nn", "open(" + pyStr(filepath.Join(tmp, "f")) + ").read()",
			"open('/etc/hosts')"}},
		{name: "no sandbox", opts: ExecOptions{NoSandbox: true}, codes: []string{"import os\nos.path.exists('/etc')"}},
		{name: "bad bytes", codes: []string{
			"import sys\nsys.stdout.buffer.write(b'\\xff\\xfe abc\\n')\nsys.stdout.flush()\nprint('\\udcff')",
			"print('\\ud800\\udfff')", "'\\udcff'", "raise ValueError('\\udcff \\ud800')", "x = '\\udc80'\nx", "import sys\nprint('\\udcff', file=sys.stderr)",
			"exit('\\udcff')"}},
		{name: "invalid source", codes: []string{"x = 1\nprint(x)\n\xff", "'abc\\xff'", "print(b'\\xff'.decode('latin-1'))"}},
		{name: "run code", once: true, codes: []string{"import atexit, sys\natexit.register(lambda: print('at exit'))\nprint('hello')\n6 * 7"}},
		{name: "run code threads", once: true, opts: ExecOptions{Limits: Limits{Timeout: time.Minute}}, codes: []string{
			"import threading, time\ngo = threading.Event()\nthreading.Thread(target=lambda: (go.wait(), time.sleep(0.1), print('thread'))).start()\nprint('main')\ngo.set()"}},
		{name: "run code exception", once: true, codes: []string{"1/0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run := func(backend Backend) []*Result {
				opts := c.opts
				opts.Backend = backend
				if backend == ChildProcess {
					opts.Command = childCommand()
				}
				if opts.Stdlib == nil && backend == InProcess {
					opts.Stdlib = stdlib.FS
				}
				if c.once {
					res, err := RunCode(context.Background(), c.codes[0], opts)
					if err != nil {
						t.Fatalf("backend %d: %v", backend, err)
					}
					return []*Result{res}
				}
				e, err := NewExecutor(opts)
				if err != nil {
					t.Fatalf("backend %d: %v", backend, err)
				}
				defer e.Close()
				var out []*Result
				for i, code := range c.codes {
					if i == len(c.codes)-1 && c.between != nil {
						c.between(t)
					}
					ctx, cancel := context.WithCancel(context.Background())
					if i == 0 && c.limit != 0 {
						ctx, cancel = context.WithTimeout(ctx, c.limit)
					}
					res, err := e.Execute(ctx, code)
					cancel()
					if err != nil {
						t.Fatalf("backend %d: %v", backend, err)
					}
					out = append(out, res)
				}
				return out
			}
			in, child := run(InProcess), run(ChildProcess)
			t.Logf("%d Results compared", len(in))
			// The time was over before the first line ran, as on a busy machine.
			early := func(r *Result) bool {
				return r.Exception != nil && strings.Contains(r.Exception.Traceback, "line 0, in")
			}
			for i := range in {
				if child[i].SessionLost {
					t.Errorf("%q: the session was lost:\n%s", c.codes[min(i, len(c.codes)-1)], resultJSON(child[i]))
					continue
				}
				if c.loose || early(in[i]) || early(child[i]) {
					if in[i].Stop != child[i].Stop || (in[i].Exception == nil) != (child[i].Exception == nil) ||
						in[i].Exception != nil && in[i].Exception.Type != child[i].Exception.Type {
						t.Errorf("%q: in process\n%s\nchild process\n%s", c.codes[i], resultJSON(in[i]), resultJSON(child[i]))
					}
				} else if !sameResult(in[i], child[i]) {
					t.Errorf("%q: in process\n%s\nchild process\n%s", c.codes[min(i, len(c.codes)-1)], resultJSON(in[i]), resultJSON(child[i]))
				}
			}
		})
	}
}

// TestChildModules checks that Modules is the same in both backends.
func TestChildModules(t *testing.T) {
	tools := []Tool{{Name: "f", Call: func(context.Context, string) (string, error) { return "", nil }}}
	in := newTestExecutor(t, ExecOptions{Tools: tools, Path: []string{t.TempDir()}})
	child := newChildExecutor(t, ExecOptions{Tools: tools, Path: []string{t.TempDir()}})
	a, err := in.Modules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := child.Modules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) || len(a) < 100 {
		t.Errorf("in process %d names, child process %d names\n%v\n%v", len(a), len(b), a, b)
	}
}

// TestChildHostModules checks ExecOptions.Modules with a child process: the
// session has the modules of the child's ChildMain that the host names, and a
// child without one of them, or of a version that does not know the option,
// is an error of NewExecutor.
func TestChildHostModules(t *testing.T) {
	checkExecutorModules(t, newChildExecutor(t, ExecOptions{Modules: geoModules[:2]}))
	checkNoHostModules(t, newChildExecutor(t, ExecOptions{}))
	missing := childOpts(ExecOptions{Modules: []*Module{geoModules[0], NewModule("elsewhere", nil)}})
	old := fakeChild("read y")
	old.Modules = geoModules[:1]
	for want, opts := range map[string]ExecOptions{`has no module "elsewhere"`: missing, "an older build of orochi": old} {
		e, err := NewExecutor(opts)
		if err == nil {
			e.Close()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want one with %q", err, want)
		}
	}
}

// TestChildOptions checks the options that each backend refuses.
func TestChildOptions(t *testing.T) {
	good := childOpts(ExecOptions{})
	for _, c := range []struct {
		name string
		opts ExecOptions
		want string
	}{
		{"command in process", ExecOptions{Command: []string{"x"}}, "Command"},
		{"memory limit in process", ExecOptions{MemoryLimit: 1 << 30}, "SetMemoryLimit"},
		{"negative memory limit", childOpts(ExecOptions{MemoryLimit: -1}), "MemoryLimit"},
		{"fds", childOpts(ExecOptions{Sandbox: &Sandbox{FDs: []int{5}}}), "FDs"},
		{"both sandboxes", childOpts(ExecOptions{Sandbox: &Sandbox{}, NoSandbox: true}), "both Sandbox and NoSandbox"},
		{"tool name", childOpts(ExecOptions{Tools: []Tool{{Name: "no name", Call: diffTools[1].Call}}}), "identifier"},
		{"limits", childOpts(ExecOptions{Limits: Limits{MaxSteps: -1}}), "MaxSteps"},
		{"empty command", ExecOptions{Backend: ChildProcess, Command: []string{}}, "no program"},
	} {
		e, err := NewExecutor(c.opts)
		if err == nil {
			e.Close()
			t.Errorf("%s: no error", c.name)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	_ = good
}

// TestChildStartErrors checks the errors of NewExecutor for a program that is
// not a child of an Executor, and that the error of the child's own
// NewExecutor is the in-process one.
func TestChildStartErrors(t *testing.T) {
	// The shell is not orochi, and needs more than the Sandbox to run:
	// it is not confined by the system.
	shell := func(script string) ExecOptions {
		return ExecOptions{Backend: ChildProcess, Command: []string{"/bin/sh", "-c", script}, Confine: ConfineNone}
	}
	for _, c := range []struct {
		name string
		opts ExecOptions
		want string
	}{
		{"garbage", shell(`read x; echo garbage`), "not JSON"},
		{"another version", shell(`read x; echo '{"type":"ready","version":999}'`), "version 999"},
		{"another message", shell(`read x; echo '{"type":"result"}'`), `answered "result"`},
		{"ends at once", shell(`echo 'oops' >&2; exit 3`), "exit status 3"},
		{"long line", shell(`read x; head -c 70000000 /dev/zero | tr '\0' a`), "more than"},
		{"no such program", ExecOptions{Backend: ChildProcess, Command: []string{"/no/such/program"}}, "/no/such/program"},
	} {
		var e *Executor
		var err error
		mustReturn(t, c.name, func() { e, err = NewExecutor(c.opts) })
		if err == nil {
			e.Close()
			t.Errorf("%s: no error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if c.name == "ends at once" && !strings.Contains(err.Error(), "oops") {
			t.Errorf("%s: the error does not have the child's standard error: %v", c.name, err)
		}
	}
	// A program that is not the orochi command, and is not in PATH.
	t.Setenv("PATH", t.TempDir())
	_, err := NewExecutor(ExecOptions{Backend: ChildProcess})
	if err == nil || !strings.Contains(err.Error(), `"orochi"`) {
		t.Errorf("no orochi in PATH: %v", err)
	}
	// The error of the child's NewExecutor has the text of the in-process one.
	opts := ExecOptions{Sandbox: &Sandbox{Read: []string{"/no/such/dir/at/all"}}, Stdlib: stdlib.FS}
	_, want := NewExecutor(opts)
	_, got := NewExecutor(childOpts(opts))
	if want == nil || got == nil || got.Error() != want.Error() {
		t.Errorf("sandbox error: in process %v, child process %v", want, got)
	}
}

// fake is the command of a child that speaks the protocol by shell script
// lines: it reads init and writes ready, then runs the script. It is not
// confined by the system, as the shell is not orochi.
func fakeChild(script string) ExecOptions {
	return ExecOptions{Backend: ChildProcess, Command: []string{"/bin/sh", "-c",
		`read init; echo '{"type":"ready","version":1}'; ` + script}, CancelGrace: 100 * time.Millisecond,
		Confine: ConfineNone}
}

// TestChildProtocolViolations checks that a child that breaks the protocol is
// killed, and the Result is a crash with the session lost, and that the host
// refuses what it cannot trust.
func TestChildProtocolViolations(t *testing.T) {
	tool := Tool{Name: "t", Call: func(ctx context.Context, args string) (string, error) { return "ok", nil }}
	// The child of these cases breaks the protocol before any request. The
	// Execute starts once the host has read its messages and killed it, and
	// finds the loss: otherwise the Execute's request could come first and
	// the host would take a stray message for the reply to it, which is a
	// violation too, with another description.
	endsFirst := map[string]bool{"unasked reply": true}
	for _, c := range []struct {
		name, script, want string
	}{
		{"not JSON", `read y; echo 'not json'; read z`, "not JSON"},
		{"unknown type", `read y; echo '{"type":"surprise"}'; read z`, "unknown type"},
		{"result for another Execute", `read y; echo '{"type":"result","id":99,"result":{"stop":"finished"}}'; read z`, "identifier 99"},
		{"result without a stop", `read y; echo '{"type":"result","id":1,"result":{"stop":"crash"}}'; read z`, "valid stop"},
		{"unknown tool", `read y; echo '{"type":"tool_call","call":1,"tool":"bm90aGluZw=="}'; read z`, "unknown tool"},
		{"tool call twice", `read y; echo '{"type":"tool_call","call":1,"tool":"dA=="}'; echo '{"type":"tool_call","call":1,"tool":"dA=="}'; read z`, "identifier 1"},
		{"long line", `read y; head -c 70000000 /dev/zero | tr '\0' a; read z`, "more than"},
		{"unasked reply", `echo '{"type":"modules_result"}'; echo '{"type":"modules_result"}'; read y; read z`, "nothing waits"},
	} {
		opts := fakeChild(c.script)
		opts.Tools = []Tool{tool}
		e, err := NewExecutor(opts)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if endsFirst[c.name] {
			waitChildEnd(t, e)
		}
		// Each child lives on after its violation, which the host must not wait
		// for.
		var res *Result
		mustReturn(t, c.name, func() { res, err = e.Execute(context.Background(), "1") })
		if err != nil {
			t.Fatal(err)
		}
		if res.Stop != StopCrash || !res.SessionLost || !strings.Contains(res.Stderr, c.want) || !strings.Contains(res.Hint, "new session") {
			t.Errorf("%s:\n%s", c.name, resultJSON(res))
		}
		e.Close()
	}
}

// TestChildToolRefusals checks that the host refuses a tool call that no
// Execute asks for, and the call past MaxToolCalls, with an error that goes
// back to the child.
func TestChildToolRefusals(t *testing.T) {
	var ran sync.WaitGroup
	calls := 0
	var mu sync.Mutex
	tool := Tool{Name: "t", Call: func(ctx context.Context, args string) (string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return "ok", nil
	}}
	_ = &ran
	// The child answers with the two replies that it read, as the value.
	script := `read y
echo '{"type":"tool_call","call":1,"tool":"dA==","args":"e30="}'
echo '{"type":"tool_call","call":2,"tool":"dA==","args":"e30="}'
read r1; read r2
v=$(printf '%s %s' "$r1" "$r2" | base64 | tr -d '\n')
printf '{"type":"result","id":1,"result":{"stop":"finished","value":"%s"}}\n' "$v"
read z; echo '{"type":"closed"}'`
	opts := fakeChild(script)
	opts.Tools = []Tool{tool}
	opts.Limits.MaxToolCalls = 1
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.Execute(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != StopFinished || res.SessionLost {
		t.Fatalf("%s", resultJSON(res))
	}
	mu.Lock()
	n := calls
	mu.Unlock()
	if n != 1 {
		t.Errorf("the tool ran %d times, want 1", n)
	}
	refusal := base64.StdEncoding.EncodeToString([]byte("tool t refused: the code made 1 tool calls, the limit"))
	if !strings.Contains(res.Value, `"failed":true`) || !strings.Contains(res.Value, refusal) {
		t.Errorf("replies: %s", res.Value)
	}
	if err := e.Close(); err != nil {
		t.Error(err)
	}

	// A call while no Execute runs: the child asks after the result of the
	// first Execute, and gives the reply as the value of the second.
	goes, answered := filepath.Join(t.TempDir(), "goes"), filepath.Join(t.TempDir(), "answered")
	script = `read y
echo '{"type":"result","id":1,"result":{"stop":"finished"}}'
while ! [ -e '` + goes + `' ]; do sleep 0.01; done
echo '{"type":"tool_call","call":1,"tool":"dA==","args":"e30="}'
read r
: > '` + answered + `'
v=$(printf '%s' "$r" | base64 | tr -d '\n')
read y2
printf '{"type":"result","id":2,"result":{"stop":"finished","value":"%s"}}\n' "$v"
read z; echo '{"type":"closed"}'`
	opts = fakeChild(script)
	opts.Tools = []Tool{tool}
	e, err = NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	execute(t, e, "1")
	if err := os.WriteFile(goes, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !comesTrue(func() bool { _, err := os.Stat(answered); return err == nil }) {
		t.Fatal("the call has no answer")
	}
	res = execute(t, e, "1")
	if res.Stop != StopFinished || !strings.Contains(res.Value, `"failed":true`) || !strings.Contains(res.Value, base64.StdEncoding.EncodeToString([]byte("tool t called while no Execute runs"))) {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestChildToolGoexit: a tool that ends its goroutine is an error of the call in
// the child process, and leaves the gate.
func TestChildToolGoexit(t *testing.T) {
	quit := func(context.Context, string) (string, error) { runtime.Goexit(); return "", nil }
	e := newChildExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 1},
		Tools: []Tool{{Name: "quit", Call: quit}, {Name: "aquit", Async: true, Call: quit}}})
	for _, code := range []string{"import tools\ntools.quit()", "await tools.aquit()"} {
		for range 2 {
			res := execute(t, e, code)
			checkStop(t, res, StopException, "tools.ToolError")
			if !strings.Contains(res.Exception.Message, "ended its goroutine") {
				t.Errorf("%s\n%s", code, resultJSON(res))
			}
		}
	}
}

// TestChildMemoryLimit checks that the memory limit is the child's: code that
// passes it gets MemoryError, and the session, and the host, go on.
func TestChildMemoryLimit(t *testing.T) {
	e := newChildExecutor(t, ExecOptions{MemoryLimit: 256 << 20, Limits: Limits{Timeout: time.Minute}})
	for _, code := range []string{
		"x = []\nwhile True: x.append(bytearray(1 << 20))",
		"x = []\nwhile True: x.append([0] * 1000)",
		"bytearray(1 << 40)",
		"'x' * (1 << 40)",
	} {
		res := execute(t, e, code)
		checkStop(t, res, StopMemory, "MemoryError")
		if res.SessionLost {
			t.Fatalf("%q lost the session:\n%s", code, resultJSON(res))
		}
		if res := execute(t, e, "x = None\nimport gc\ngc.collect()\n6 * 7"); res.Stop != StopFinished || res.Value != "42" {
			t.Fatalf("the session after %q:\n%s", code, resultJSON(res))
		}
	}
	res := execute(t, e, "1")
	if res.ProcessMemory <= 0 || res.ProcessMemory > 256<<20 {
		t.Errorf("ProcessMemory = %d", res.ProcessMemory)
	}
	// The host's limit is its own.
	if SetMemoryLimit(-1) == 256<<20 {
		t.Error("the child's limit is the host's")
	}
}

// stuckCode is code that no interrupt reaches after its call of the tool end
// (endTool). An interrupt that comes before the wait is caught.
const stuckCode = "import _stuck, tools\ntry:\n    tools.end()\n    _stuck.wait()\nexcept BaseException:\n    _stuck.wait()"

// endTool is a tool that calls *end a moment after its call.
func endTool(end *context.CancelFunc) Tool {
	return Tool{Name: "end", Call: func(context.Context, string) (string, error) {
		time.AfterFunc(10*time.Millisecond, *end)
		return "", nil
	}}
}

// TestChildHardKill checks that code that no interrupt reaches is killed after
// the grace, with the session lost and a new session for the next Execute.
func TestChildHardKill(t *testing.T) {
	const timeout, grace = time.Second, 200 * time.Millisecond
	killGrace := childKillGrace(grace)
	var end context.CancelFunc
	e := newChildExecutor(t, ExecOptions{Tools: []Tool{endTool(&end)}, CancelGrace: grace})
	execute(t, e, "x = 1\nprint('lost')")
	// The code has the timeout to begin.
	limited, stop := context.WithTimeout(context.Background(), timeout)
	defer stop()
	end = func() {}
	res, err := e.Execute(limited, "print('output of the lost run')\n"+stuckCode)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != StopTime || !res.SessionLost || res.Stdout != "" || res.Exception != nil || !strings.Contains(res.Hint, "killed") {
		t.Fatalf("%s", resultJSON(res))
	}
	if res.Duration < timeout+killGrace {
		t.Errorf("killed after %v, want %v", res.Duration, timeout+killGrace)
	}
	res = execute(t, e, "x")
	checkStop(t, res, StopException, "NameError")
	if res.SessionLost {
		t.Errorf("%s", resultJSON(res))
	}
	if res := execute(t, e, "print('new')\nx = 2\nx * 3"); res.Stop != StopFinished || res.Value != "6" || res.Stdout != "new\n" {
		t.Errorf("%s", resultJSON(res))
	}
	// The cancellation of the ctx is killed after the grace too.
	ctx, cancel := context.WithCancel(context.Background())
	var cancelled time.Time
	end = func() { cancelled = time.Now(); cancel() }
	res, err = e.Execute(ctx, stuckCode)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != StopCancelled || !res.SessionLost {
		t.Fatalf("%s", resultJSON(res))
	}
	if took := time.Since(cancelled); took < killGrace {
		t.Errorf("killed %v after the cancellation, want %v", took, killGrace)
	}
	if res := execute(t, e, "1 + 1"); res.Value != "2" {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestChildCrash checks that the end of the child, by a signal or by the code,
// is a crash of the session and not of the host, and that the session
// restarts.
func TestChildCrash(t *testing.T) {
	e := newChildExecutor(t, ExecOptions{NoSandbox: true})
	for _, c := range []struct{ code, text string }{
		// A signal is delivered when the kernel and Go's runtime get to it, so
		// the code waits for it: the process ends during the Execute.
		{"import os, time\nprint('lost')\nos.kill(os.getpid(), 9)\ntime.sleep(60)", "signal: killed"},
		{"import os\nos._exit(3)", "exit status 3"},
		{"import os, signal, time\nos.kill(os.getpid(), signal.SIGABRT)\ntime.sleep(60)", "SIGABRT"},
		{"import os, sys\nos.write(2, b'last words\\n')\nos._exit(4)", "last words"},
	} {
		execute(t, e, "x = 1")
		res := execute(t, e, c.code)
		if res.Stop != StopCrash || !res.SessionLost || res.Stdout != "" || !strings.Contains(res.Hint, "new session") ||
			!strings.Contains(res.Stderr, c.text) {
			t.Errorf("%q:\n%s", c.code, resultJSON(res))
		}
		res = execute(t, e, "x")
		checkStop(t, res, StopException, "NameError")
		if res := execute(t, e, "1 + 1"); res.Value != "2" || res.SessionLost {
			t.Errorf("%s", resultJSON(res))
		}
	}
	// The child that ends between two Executes: the next Execute reports the
	// loss, without running its code, and the one after runs.
	execute(t, e, "import threading, os, signal\nthreading.Timer(0.1, lambda: os.kill(os.getpid(), signal.SIGKILL)).start()")
	waitChildEnd(t, e)
	res := execute(t, e, "print('not run')")
	if res.Stop != StopCrash || !res.SessionLost || res.Stdout != "" || !strings.Contains(res.Hint, "was not run") {
		t.Errorf("%s", resultJSON(res))
	}
	if res := execute(t, e, "print('run')"); res.Stdout != "run\n" || res.SessionLost {
		t.Errorf("%s", resultJSON(res))
	}
	// Modules reports the same loss as an error, and the next call starts anew.
	execute(t, e, "import threading, os, signal\nthreading.Timer(0.1, lambda: os.kill(os.getpid(), signal.SIGKILL)).start()")
	waitChildEnd(t, e)
	if _, err := e.Modules(context.Background()); err == nil || !strings.Contains(err.Error(), "signal: killed") {
		t.Errorf("Modules of a lost child: %v", err)
	}
	if names, err := e.Modules(context.Background()); err != nil || len(names) < 100 {
		t.Errorf("Modules after the loss: %d names, %v", len(names), err)
	}
}

// waitChildEnd waits for the output of the session's child to end, as it
// does when the child's code has killed it between two Executes.
func waitChildEnd(t *testing.T, e *Executor) {
	t.Helper()
	if !comesTrue(e.child.isDone) {
		t.Fatal("the child did not end")
	}
}

// TestChildCancel checks that the cancellation of the ctx stops code that
// loops, without a loss.
func TestChildCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	e := newChildExecutor(t, ExecOptions{Tools: []Tool{endTool(&cancel)}})
	execute(t, e, "x = 1")
	res, err := e.Execute(ctx, "import tools\ntools.end()\nwhile True: pass")
	if err != nil {
		t.Fatal(err)
	}
	checkStop(t, res, StopCancelled, "KeyboardInterrupt")
	if res.SessionLost {
		t.Errorf("%s", resultJSON(res))
	}
	if res := execute(t, e, "x"); res.Value != "1" {
		t.Errorf("%s", resultJSON(res))
	}
	// A ctx that is cancelled already, and one whose deadline has passed.
	res, _ = e.Execute(ctx, "print('not run')")
	if res.Stop != StopCancelled || res.Stdout != "" || res.SessionLost {
		t.Errorf("%s", resultJSON(res))
	}
	dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dcancel()
	res, _ = e.Execute(dctx, "print('not run')")
	if res.Stop != StopTime || res.Stdout != "" || res.SessionLost {
		t.Errorf("%s", resultJSON(res))
	}
	// A deadline of the ctx.
	dctx, dcancel = context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer dcancel()
	res, _ = e.Execute(dctx, "while True: pass")
	checkStop(t, res, StopTime, "")
	if res.SessionLost {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestChildCancelEndsWaits checks that a tool_cancel ends the waits of its
// Execute at the gate. The child cancels a call only when its Execute ends,
// and it may say so before the host's own context of the Execute ends, whose
// timer may fire later: no call of the Execute that waits may start in the
// slot that the cancelled call leaves. The fake child makes three calls under
// a limit of one, cancels the call that runs, and half a second later the two
// that wait, which must not have run.
func TestChildCancelEndsWaits(t *testing.T) {
	var mu sync.Mutex
	ran := 0
	blk := Tool{Name: "blk", Call: func(ctx context.Context, args string) (string, error) {
		mu.Lock()
		ran++
		mu.Unlock()
		<-ctx.Done()
		return "", ctx.Err()
	}}
	replies := filepath.Join(t.TempDir(), "replies")
	if strings.Contains(replies, "'") {
		t.Skipf("the path %q needs quoting", replies)
	}
	// "Ymxr" is blk, and "e30=" {}, in base64.
	opts := fakeChild(`read y
echo '{"type":"tool_call","call":1,"tool":"Ymxr","args":"e30="}'
echo '{"type":"tool_call","call":2,"tool":"Ymxr","args":"e30="}'
echo '{"type":"tool_call","call":3,"tool":"Ymxr","args":"e30="}'
echo '{"type":"tool_cancel","call":1}'
sleep 0.5
echo '{"type":"tool_cancel","call":2}'
echo '{"type":"tool_cancel","call":3}'
read r1; read r2; read r3
printf '%s\n%s\n%s\n' "$r1" "$r2" "$r3" > '` + replies + `'
echo '{"type":"result","id":1,"result":{"stop":"finished"}}'
sleep 30`)
	opts.Tools = []Tool{blk}
	opts.Limits = Limits{MaxConcurrentToolCalls: 1, Timeout: time.Minute}
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	res, err := e.Execute(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	checkStop(t, res, StopFinished, "")
	mu.Lock()
	n := ran
	mu.Unlock()
	if n != 1 {
		t.Errorf("%d calls ran, want 1", n)
	}
	data, err := os.ReadFile(replies)
	if err != nil {
		t.Fatal(err)
	}
	notRunCalls := map[int64]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var m childMsg
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		if m.Type == "tool_result" && m.Failed && string(m.Error) == notRun("blk") {
			notRunCalls[m.Call] = true
		}
	}
	if !notRunCalls[2] || !notRunCalls[3] || len(notRunCalls) != 2 {
		t.Errorf("the calls that were not run: %v, want 2 and 3\n%s", notRunCalls, data)
	}
	if e.gate.waits() != 0 {
		t.Errorf("waits %d", e.gate.waits())
	}
}

// TestChildToolContext checks the context of the tools in the host: the stop
// of the code, and the end of the Execute, cancel the calls that run.
func TestChildToolContext(t *testing.T) {
	started, ended := make(chan struct{}, 8), make(chan error, 8)
	tools := []Tool{{Name: "wait", Call: func(ctx context.Context, args string) (string, error) {
		started <- struct{}{}
		<-ctx.Done()
		ended <- ctx.Err()
		return "", ctx.Err()
	}}, {Name: "began", Call: func(ctx context.Context, args string) (string, error) {
		select { // until a call of wait runs
		case <-started:
			return "", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}}
	e := newChildExecutor(t, ExecOptions{Tools: tools, Limits: Limits{Timeout: 5 * time.Minute}, CancelGrace: 200 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { // once the call runs
		if comesTrue(func() bool { return len(started) != 0 }) {
			cancel()
		}
	}()
	res, err := e.Execute(ctx, "import tools\ntools.wait()")
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != StopCancelled && res.Stop != StopException || res.SessionLost {
		t.Errorf("%s", resultJSON(res))
	}
	select {
	case <-started:
	default:
		t.Error("the tool did not run")
	}
	select {
	case <-ended:
	case <-time.After(hangTime):
		t.Error("the call of the tool was not cancelled")
	}
	// A thread's call that is still running when the Execute ends: the code
	// waits until it runs, as a call that comes after the end is refused.
	res = execute(t, e, "import threading\nth = threading.Thread(target=tools.wait, daemon=True)\nth.start()\ntools.began()")
	checkStop(t, res, StopFinished, "")
	select {
	case <-ended:
	case <-time.After(hangTime):
		t.Error("the call of the thread was not cancelled at the end of the Execute")
	}
}

// TestChildBigMessages checks the byte fidelity and the size of the messages.
func TestChildBigMessages(t *testing.T) {
	big := strings.Repeat("0123456789abcdef", 1<<18) // 4 MiB
	tools := []Tool{
		{Name: "len", Call: func(ctx context.Context, args string) (string, error) { return strconv.Itoa(len(args)), nil }},
		{Name: "big", Call: func(ctx context.Context, args string) (string, error) { return big, nil }},
		{Name: "huge", Call: func(ctx context.Context, args string) (string, error) { return strings.Repeat("x", 60<<20), nil }},
	}
	e := newChildExecutor(t, ExecOptions{Tools: tools, Limits: Limits{MaxOutput: 8 << 20}})
	res := execute(t, e, "import tools\ns = 'y' * (3 << 20)\n(tools.len(s=s), len(tools.big()))")
	if res.Stop != StopFinished || res.Value != fmt.Sprintf("(%d, %d)", 3<<20+9, len(big)) {
		t.Errorf("%.300s", resultJSON(res))
	}
	// The call whose arguments the child cannot send, and the result that it
	// cannot take: ToolError, and the session goes on.
	res = execute(t, e, "s = 'y' * (70 << 20)\ntools.len(s=s)")
	checkStop(t, res, StopException, "tools.ToolError")
	if !strings.Contains(res.Exception.Message, "arguments") || res.SessionLost {
		t.Errorf("%.300s", resultJSON(res))
	}
	res = execute(t, e, "tools.huge()")
	checkStop(t, res, StopException, "tools.ToolError")
	if !strings.Contains(res.Exception.Message, "result of tool huge") || res.SessionLost {
		t.Errorf("%.300s", resultJSON(res))
	}
	if res := execute(t, e, "1"); res.Value != "1" {
		t.Errorf("%.300s", resultJSON(res))
	}
}

// TestChildProcessGroup checks that the subprocesses of the code end when the
// child is killed.
func TestChildProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newChildExecutor(t, ExecOptions{
		Sandbox: &Sandbox{Write: []string{dir}, Exec: true}, Env: []string{"PATH=/usr/bin:/bin"},
		CancelGrace: 100 * time.Millisecond, Tools: []Tool{endTool(&cancel)},
	})
	res := execute(t, e, "import subprocess\np = subprocess.Popen(['/bin/sleep', '600'])\nwith open("+pyStr(pidFile)+", 'w') as f:\n    f.write(str(p.pid))")
	checkStop(t, res, StopFinished, "")
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(data))
	if pid <= 0 || !processRuns(pid) {
		t.Fatalf("the subprocess %q does not run", data)
	}
	if res, err = e.Execute(ctx, stuckCode); err != nil {
		t.Fatal(err)
	}
	if res.Stop != StopCancelled || !res.SessionLost {
		t.Fatalf("%s", resultJSON(res))
	}
	// The killed process is reaped by the process that inherits it, if that one
	// reaps orphans: processRuns counts a zombie as ended.
	if !comesTrue(func() bool { return !processRuns(pid) }) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("the subprocess %d of the killed child still runs", pid)
	}
}

// processRuns reports whether the process pid runs. A zombie has ended: in a
// container whose first process does not reap the orphans that it inherits, a
// killed subprocess stays a zombie, which kill(pid, 0) still finds.
func processRuns(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		return true // no /proc, as on macOS, where launchd reaps orphans
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false // it ended after kill found it
	}
	// The state follows the command name, which is in parentheses and may
	// contain parentheses itself.
	i := bytes.LastIndexByte(stat, ')')
	return i < 0 || i+2 >= len(stat) || (stat[i+2] != 'Z' && stat[i+2] != 'X')
}

// TestChildClose checks that Close of a child that does not answer is a kill,
// within the time that it has, and that it is idempotent.
func TestChildClose(t *testing.T) {
	const grace = 200 * time.Millisecond
	e, err := NewExecutor(childOpts(ExecOptions{NoSandbox: true, CancelGrace: grace}))
	if err != nil {
		t.Fatal(err)
	}
	pid := e.child.cmd.Process.Pid
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if !comesTrue(func() bool {
		var status syscall.WaitStatus
		p, err := syscall.Wait4(pid, &status, syscall.WUNTRACED|syscall.WNOHANG, nil)
		return err == nil && p == pid && status&0xff == 0x7f // for Stopped, SIGSTOP is none on macOS
	}) {
		t.Fatal("the child does not stop")
	}
	start := time.Now()
	if err := e.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if took := time.Since(start); took < childKillGrace(grace)/2 {
		t.Errorf("Close of a stopped child took %v, kill grace %v", took, childKillGrace(grace))
	}
	if err := e.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := e.Execute(context.Background(), "1"); err == nil {
		t.Error("Execute after Close did not fail")
	}
	if _, err := e.Modules(context.Background()); err == nil {
		t.Error("Modules after Close did not fail")
	}
	// A child that ends by Close is not killed, and takes the time of its
	// threads' grace only.
	e, err = NewExecutor(childOpts(ExecOptions{CancelGrace: grace}))
	if err != nil {
		t.Fatal(err)
	}
	execute(t, e, "import threading\nthreading.Thread(target=lambda: threading.Event().wait()).start()")
	mustReturn(t, "Close", func() { err = e.Close() })
	if err != nil {
		t.Errorf("Close: %v", err)
	}
}

// TestChildParentGone checks that a child exits when the host closes its
// input, even when its code is stuck.
func TestChildParentGone(t *testing.T) {
	s, err := newChildConfigForTest(t, ExecOptions{CancelGrace: 200 * time.Millisecond}).start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.cur = &childExec{ctx: context.Background()}
	s.mu.Unlock()
	s.closing.Store(true)
	s.send(&childMsg{Type: "execute", ID: 1, Code: bstr("import _stuck\n_stuck.wait()")})
	time.Sleep(300 * time.Millisecond)
	s.stdin.Close() // the host is gone
	select {
	case <-s.exited:
	case <-time.After(hangTime):
		s.kill()
		t.Fatal("the child did not exit after the end of its input")
	}
	s.shutdown()
}

func newChildConfigForTest(t *testing.T, opts ExecOptions) *childConfig {
	t.Helper()
	opts = childOpts(opts)
	limits, err := normalizeLimits(opts.Limits)
	if err != nil {
		t.Fatal(err)
	}
	c, err := newChildConfig(opts, limits, &Sandbox{}, "tools")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestChildGoroutines checks that sessions leave no goroutines and no
// descriptors behind, whether they end by Close, by a kill, or by RunCode.
func TestChildGoroutines(t *testing.T) {
	tools := diffTools
	run := func() {
		e, err := NewExecutor(childOpts(ExecOptions{Tools: tools, NoSandbox: true, Limits: Limits{Timeout: 300 * time.Millisecond}, CancelGrace: 100 * time.Millisecond}))
		if err != nil {
			t.Fatal(err)
		}
		execute(t, e, "import tools\ntools.add(1, 2)\nimport threading\nthreading.Thread(target=tools.wait, daemon=True).start()")
		execute(t, e, "import _stuck\n_stuck.wait()") // killed
		execute(t, e, "import os\nos._exit(1)")
		execute(t, e, "1")
		if err := e.Close(); err != nil {
			t.Error(err)
		}
		if res, err := RunCode(context.Background(), "print(1)", childOpts(ExecOptions{})); err != nil || res.Stdout != "1\n" {
			t.Errorf("RunCode: %v %v", res, err)
		}
	}
	run()
	runtime.GC()
	before, fdsBefore := runtime.NumGoroutine(), openFDs()
	for range 3 {
		run()
	}
	var after, fdsAfter int
	if !comesTrue(func() bool {
		runtime.GC()
		after, fdsAfter = runtime.NumGoroutine(), openFDs()
		return after <= before && fdsAfter <= fdsBefore
	}) {
		buf := make([]byte, 1<<20)
		t.Errorf("goroutines %d before, %d after; descriptors %d before, %d after\n%s", before, after, fdsBefore, fdsAfter, buf[:runtime.Stack(buf, true)])
	}
}

// TestChildEnvironment checks what the child's environment holds, and what
// the code sees of it.
func TestChildEnvironment(t *testing.T) {
	t.Setenv("OROCHI_TEST_SECRET", "hunter2")
	t.Setenv("GOGC", "123")
	e := newChildExecutor(t, ExecOptions{NoSandbox: true, Env: []string{"A=b"},
		Tools: nil})
	res := execute(t, e, "import os\nos.environ.copy()")
	if res.Value != "{'A': 'b'}" {
		t.Errorf("%s", resultJSON(res))
	}
	// A subprocess of the code sees what the interpreter gives it, never the
	// marker of the child.
	res = execute(t, e, "import subprocess\nsubprocess.run(['/usr/bin/env'], capture_output=True, text=True).stdout")
	if strings.Contains(res.Value, "OROCHI_EXECUTOR_CHILD") || strings.Contains(res.Value, "hunter2") {
		t.Errorf("%s", resultJSON(res))
	}
	// Descriptors 0 and 1 are not the protocol's.
	res = execute(t, e, "import os\n(os.read(0, 10), os.write(1, b'x\\n'))")
	if res.Stop != StopFinished || res.Value != "(b'', 2)" {
		t.Errorf("%s", resultJSON(res))
	}
}

func TestChildToolErrorAtTheEnd(t *testing.T) { checkToolErrorAtTheEnd(t, newChildExecutor, true) }

// TestChildToolPanic: the panic of a tool leaves the Execute of the child's session, which
// goes on, as without a child process.
func TestChildToolPanic(t *testing.T) {
	value := errors.New("mine")
	fail := func(context.Context, string) (string, error) { panic(value) }
	e := newChildExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 1},
		Tools: []Tool{{Name: "fail", Call: fail}, {Name: "afail", Async: true, Call: fail}}})
	execute(t, e, "import tools, asyncio\nx = 1")
	for _, code := range []string{
		"tools.fail()\nx = 2", "await tools.afail()\nx = 2", "await asyncio.gather(*(tools.afail() for i in range(3)))\nx = 2",
		"import threading\nthreading.Thread(target=tools.fail).start()\nthreading.Event().wait()",
	} {
		for range 3 {
			func() {
				defer func() {
					r := recover()
					if p, ok := r.(*vm.HostPanic); ok && strings.Contains(code, "afail") && strings.Contains(string(p.Stack), "executor_child_unix_test.go") {
						r = p.Value
					}
					if r != value {
						t.Errorf("%s\npanic %v", code, r)
					}
				}()
				res, err := e.Execute(context.Background(), code)
				t.Errorf("%s\nno panic: %s %v", code, resultJSON(res), err)
			}()
			if res := execute(t, e, "x"); res.Value != "1" || res.SessionLost {
				t.Errorf("%s\nafterwards: %s", code, resultJSON(res))
			}
		}
	}
}

// TestChildInternalError: a mistake of orochi's own with a message of the child ends the
// session, whose Result has it in Crash, and the next Execute has a new one.
func TestChildInternalError(t *testing.T) {
	e := newChildExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute},
		Tools: []Tool{{Name: "f", Call: func(context.Context, string) (string, error) { return "1", nil }}}})
	for range 3 {
		execute(t, e, "import tools\nx = tools.f()")
		// Without the gate, which toolCall uses.
		e.child.cfg = &childConfig{tools: e.child.cfg.tools, lineCap: e.child.cfg.lineCap}
		res := execute(t, e, "tools.f()")
		var internal *InternalError
		if res.Stop != StopCrash || !res.SessionLost || !errors.As(res.Crash, &internal) || !strings.Contains(string(internal.Stack), "toolCall") {
			t.Errorf("got %s, %v", resultJSON(res), res.Crash)
		}
		if !strings.Contains(res.Stderr, "after an internal error of orochi") || strings.Contains(resultJSON(res), "goroutine ") {
			t.Errorf("got %s", resultJSON(res))
		}
	}
	if res := execute(t, e, "'x' in globals()"); res.Value != "False" {
		t.Errorf("afterwards: %s", resultJSON(res))
	}
}
