package orochi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/stdlib"
)

// newTestExecutor opens a session with the embedded standard library and
// opts, which the test closes at its end.
func newTestExecutor(t *testing.T, opts ExecOptions) *Executor {
	t.Helper()
	if opts.Stdlib == nil {
		opts.Stdlib = stdlib.FS
	}
	if runtime.GOOS == "windows" && opts.Sandbox == nil {
		opts.NoSandbox = true
	}
	e, err := NewExecutor(opts)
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

func execute(t *testing.T, e *Executor, code string) *Result {
	t.Helper()
	res, err := e.Execute(context.Background(), code)
	if err != nil {
		t.Fatalf("Execute(%q): %v", code, err)
	}
	return res
}

func resultJSON(res *Result) string {
	b, _ := json.MarshalIndent(res, "", "  ")
	return string(b)
}

// checkStop checks that res stopped for stop and, when excType is not
// empty, with an exception of that type.
func checkStop(t *testing.T, res *Result, stop StopReason, excType string) {
	t.Helper()
	if res.Stop != stop {
		t.Fatalf("Stop = %q, want %q\n%s", res.Stop, stop, resultJSON(res))
	}
	switch {
	case excType == "" && res.Exception != nil && (stop == StopFinished || stop == StopExit):
		t.Fatalf("unexpected exception\n%s", resultJSON(res))
	case excType != "" && (res.Exception == nil || res.Exception.Type != excType):
		t.Fatalf("exception is not %s\n%s", excType, resultJSON(res))
	}
}

// TestExecutorImportsTraceback checks that a session starts with the
// traceback module imported, so that describing its first exception does
// not have to import it within the grace of the description.
func TestExecutorImportsTraceback(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{})
	res := execute(t, e, "import sys\n'traceback' in sys.modules")
	if res.Stop != StopFinished || res.Value != "True" {
		t.Fatalf("traceback not imported at the start:\n%s", resultJSON(res))
	}
}

// TestExecutorSession checks that the Executes of a session share their
// names, as a notebook's cells do, and what each returns: the value of a
// last expression, the output, the exceptions as the traceback module
// formats them, and the exits.
func TestExecutorSession(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{})
	for _, c := range []struct {
		code, stdout, stderr, value string
		stop                        StopReason
		excType, traceback          string
		exitCode                    int
	}{
		{code: "x = 41\nprint('hi')\nx + 1", stdout: "hi\n", value: "42"},
		{code: "x", value: "41"},
		{code: "x = 5", value: ""},
		{code: "None", value: ""},
		{code: "'a' * 3", value: "'aaa'"},
		{code: "import sys\nprint('err', file=sys.stderr)\n[x, 'é']", stderr: "err\n", value: "[5, 'é']"},
		{code: "def f():\n    return g()\ndef g():\n    raise ValueError('bad')\nf()", stop: StopException, excType: "ValueError",
			traceback: "Traceback (most recent call last):\n  File \"<cell-7>\", line 5, in <module>\n    f()\n    ~^^\n" +
				"  File \"<cell-7>\", line 2, in f\n    return g()\n  File \"<cell-7>\", line 4, in g\n    raise ValueError('bad')\nValueError: bad\n"},
		{code: "1 +", stop: StopException, excType: "SyntaxError",
			traceback: "  File \"<cell-8>\", line 1\n    1 +\n       ^\nSyntaxError: invalid syntax\n"},
		{code: "x = (1,\n", stop: StopException, excType: "SyntaxError",
			traceback: "  File \"<cell-9>\", line 1\n    x = (1,\n        ^\nSyntaxError: '(' was never closed\n"},
		{code: "def f():\nreturn 1", stop: StopException, excType: "IndentationError",
			traceback: "  File \"<cell-10>\", line 2\n    return 1\n    ^^^^^^\nIndentationError: expected an indented block after function definition on line 1\n"},
		{code: "return 5", stop: StopException, excType: "SyntaxError",
			traceback: "  File \"<cell-11>\", line 1\nSyntaxError: 'return' outside function\n"},
		{code: "import json\njson.loads('{')", stop: StopException, excType: "json.decoder.JSONDecodeError"},
		{code: "class E(Exception): pass\nraise E('mine')", stop: StopException, excType: "E"},
		{code: "def r(n): return r(n + 1)\nr(0)", stop: StopException, excType: "RecursionError"},
		{code: "exit()", stop: StopExit},
		{code: "quit(4)", stop: StopExit, exitCode: 4},
		{code: "import sys; sys.exit(3)", stop: StopExit, exitCode: 3},
		{code: "raise SystemExit", stop: StopExit},
		{code: "raise SystemExit('bye')", stop: StopExit, stderr: "bye\n", exitCode: 1},
		{code: "print('still here'); x", stdout: "still here\n", value: "5"},
		{code: "exit", value: "Use exit() or Ctrl-D (i.e. EOF) to exit"},
	} {
		res := execute(t, e, c.code)
		stop := c.stop
		if stop == "" {
			stop = StopFinished
		}
		checkStop(t, res, stop, c.excType)
		if res.Stdout != c.stdout || res.Stderr != c.stderr || res.Value != c.value || res.ExitCode != c.exitCode {
			t.Errorf("%q:\n%s", c.code, resultJSON(res))
		}
		if c.traceback != "" && res.Exception.Traceback != c.traceback {
			t.Errorf("%q: traceback\n%s\nwant\n%s", c.code, res.Exception.Traceback, c.traceback)
		}
	}
}

// TestExecutorHelp checks that help, which site adds to the builtins,
// writes its text to the output.
func TestExecutorHelp(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{})
	res := execute(t, e, "def f(x):\n    'Return x.'\n    return x\nhelp(f)")
	checkStop(t, res, StopFinished, "")
	if !strings.Contains(res.Stdout, "f(x)") || !strings.Contains(res.Stdout, "Return x.") {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestExecutorFuture checks that the __future__ imports of an Execute hold
// for the next ones, as the REPL's do.
func TestExecutorFuture(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{})
	checkStop(t, execute(t, e, "from __future__ import annotations"), StopFinished, "")
	res := execute(t, e, "def f(x: undefined_name): pass\nf.__annotations__")
	checkStop(t, res, StopFinished, "")
	if res.Value != "{'x': 'undefined_name'}" {
		t.Errorf("value %q", res.Value)
	}
}

// TestExecutorMissingModule checks the result of the import of a module
// that the interpreter does not have.
func TestExecutorMissingModule(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{})
	res := execute(t, e, "import numpy as np\nnp.zeros(3)")
	checkStop(t, res, StopException, "ModuleNotFoundError")
	if res.Exception.Message != "No module named 'numpy'" || res.Exception.MissingModule != "numpy" || !strings.Contains(res.Hint, "standard library") {
		t.Errorf("%s", resultJSON(res))
	}
	res = execute(t, e, "from pandas.core import frame")
	if res.Exception == nil || res.Exception.MissingModule != "pandas" || res.Hint == "" {
		t.Errorf("%s", resultJSON(res))
	}
	res = execute(t, e, "import no_such_module_here")
	if res.Exception == nil || res.Exception.MissingModule != "no_such_module_here" || res.Hint != "" {
		t.Errorf("%s", resultJSON(res))
	}
	// The modules that it names are there.
	res = execute(t, e, "import csv, statistics, math, datetime, collections, json, sqlite3\n"+
		"con = sqlite3.connect(':memory:')\ncon.execute('select 1 + 1').fetchone()[0], statistics.mean([1, 2, 3])")
	checkStop(t, res, StopFinished, "")
	if res.Value != "(2, 2)" {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestExecutorTimeout checks that the time limit stops code that loops,
// and code that catches the KeyboardInterrupt of the stop and loops on,
// after the grace of its handlers, and that the session goes on.
func TestExecutorTimeout(t *testing.T) {
	const timeout, grace = 300 * time.Millisecond, 200 * time.Millisecond
	e := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: timeout}, CancelGrace: grace})
	execute := func(t *testing.T, e *Executor, code string) (res *Result) {
		t.Helper()
		mustReturn(t, "Execute", func() { res = execute(t, e, code) })
		return res
	}
	for _, code := range []string{
		"while True: pass",
		"import time\ntime.sleep(1000)",
		"while True:\n    try:\n        while True: pass\n    except BaseException:\n        pass",
		"import time\nwhile True:\n    try:\n        time.sleep(1000)\n    except KeyboardInterrupt:\n        print('caught')",
	} {
		e.limits.Timeout = timeout
		res := execute(t, e, code)
		checkStop(t, res, StopTime, "")
		if res.Duration < timeout {
			t.Errorf("%q: stopped after %v, want %v", code, res.Duration, timeout)
		}
		if res.Exception == nil || res.Exception.Type != "KeyboardInterrupt" {
			t.Errorf("%q:\n%s", code, resultJSON(res))
		}
		e.limits.Timeout = -1
		if res := execute(t, e, "6 * 7"); res.Stop != StopFinished || res.Value != "42" {
			t.Fatalf("the session after the stop:\n%s", resultJSON(res))
		}
	}
	// An exception whose str() never returns: the Execute returns after
	// the time limit and the grace of the description of the exception.
	// The limit begins to count in the str().
	e.limits.Timeout = -1
	ctx := newEndableContext()
	ends := func(context.Context, string) (string, error) {
		time.AfterFunc(10*time.Millisecond, func() { ctx.end(context.DeadlineExceeded) })
		return "", nil
	}
	es := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: -1}, CancelGrace: grace, Tools: []Tool{{Name: "end", Call: ends}}})
	var res *Result
	var err error
	mustReturn(t, "Execute", func() {
		res, err = es.Execute(ctx, "import tools\nclass E(Exception):\n    def __str__(self):\n        tools.end()\n        while True: pass\nraise E()")
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != StopTime || res.Exception == nil || res.Exception.Type != "E" {
		t.Errorf("str() without end:\n%s", resultJSON(res))
	}
	// The deadline of the caller's context stops the code too, and its
	// cancellation is a stop of its own.
	dctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res, err = e.Execute(dctx, "while True: pass")
	if err != nil {
		t.Fatal(err)
	}
	checkStop(t, res, StopTime, "")
	cctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	if res, err = e.Execute(cctx, "while True: pass"); err != nil {
		t.Fatal(err)
	}
	checkStop(t, res, StopCancelled, "")
}

// TestExecutorSteps checks the step budget of each Execute.
func TestExecutorSteps(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{Limits: Limits{MaxSteps: 10_000}})
	res := execute(t, e, "while True: pass")
	checkStop(t, res, StopSteps, "")
	if res.Steps < 10_000 {
		t.Errorf("Steps = %d", res.Steps)
	}
	res = execute(t, e, "sum(range(10))")
	checkStop(t, res, StopFinished, "")
	if res.Value != "45" || res.Steps <= 0 || res.Steps >= 10_000 {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestExecutorOutput checks that the output past the limit is dropped and
// counted, with a single large print among the cases, and that the size of
// all of it stops the code past its own limit.
func TestExecutorOutput(t *testing.T) {
	const max = 1 << 16
	e := newTestExecutor(t, ExecOptions{Limits: Limits{MaxOutput: max, MaxResultSize: 8 << 20}})
	res := execute(t, e, "print('x' * 5_000_000)")
	checkStop(t, res, StopFinished, "")
	if len(res.Stdout) != max || res.OutputDropped != 5_000_001-max || res.ResultSize != 5_000_001 {
		t.Errorf("kept %d, dropped %d, size %d", len(res.Stdout), res.OutputDropped, res.ResultSize)
	}
	res = execute(t, e, "import sys\nfor i in range(100_000):\n    print(i)\n    print(i, file=sys.stderr)")
	checkStop(t, res, StopFinished, "")
	// stderr is line-buffered, and stdout is not: stdout comes in chunks.
	if len(res.Stdout)+len(res.Stderr) > max || res.OutputDropped == 0 || !strings.HasPrefix(res.Stderr, "0\n1\n") {
		t.Errorf("kept %d+%d, dropped %d", len(res.Stdout), len(res.Stderr), res.OutputDropped)
	}
	res = execute(t, e, "print('あ' * 100_000)\n'い' * 100_000")
	if !utf8.ValidString(res.Stdout) || len(res.Stdout) > max || !utf8.ValidString(res.Value) || !res.ValueTruncated || len(res.Value) > max {
		t.Errorf("cut output: %d bytes, valid %v; value %d bytes, valid %v",
			len(res.Stdout), utf8.ValidString(res.Stdout), len(res.Value), utf8.ValidString(res.Value))
	}
	res = execute(t, e, "while True: print('y' * 1000)")
	checkStop(t, res, StopResultSize, "")
	if res.ResultSize <= 8<<20 || len(res.Stdout) > max {
		t.Errorf("%d bytes counted, %d kept", res.ResultSize, len(res.Stdout))
	}
}

// TestExecutorTools checks the tools that the code calls, the arguments
// and results that pass as JSON, their errors, and the limit of their
// calls.
func TestExecutorTools(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	record := func(name, args string) {
		mu.Lock()
		calls = append(calls, name+" "+args)
		mu.Unlock()
	}
	tools := []Tool{
		{Name: "add", Description: "Add a and b.", Params: []string{"a", "b"}, Call: func(ctx context.Context, args string) (string, error) {
			record("add", args)
			var in struct{ A, B float64 }
			if err := json.Unmarshal([]byte(args), &in); err != nil {
				return "", err
			}
			return fmt.Sprint(in.A + in.B), nil
		}},
		{Name: "echo", Call: func(ctx context.Context, args string) (string, error) {
			record("echo", args)
			return args, nil
		}},
		{Name: "text", Call: func(ctx context.Context, args string) (string, error) {
			return "plain text", nil
		}},
		{Name: "fail", Call: func(ctx context.Context, args string) (string, error) {
			return "", errors.New("the service is down")
		}},
		{Name: "wait", Call: func(ctx context.Context, args string) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}},
	}
	e := newTestExecutor(t, ExecOptions{Tools: tools, Limits: Limits{MaxToolCalls: 5, Timeout: -1}})
	res := execute(t, e, "import tools\n(tools.add(1, 2), tools.add(a=1, b=0.5), tools.echo(x=[1, 'b'], y=None), "+
		"tools.echo({'k': 1}), tools.text(), tools.add.__doc__)")
	checkStop(t, res, StopFinished, "")
	if want := "(3, 1.5, {'x': [1, 'b'], 'y': None}, {'k': 1}, 'plain text', 'Add a and b.')"; res.Value != want {
		t.Errorf("value %s, want %s", res.Value, want)
	}
	if res.ToolCalls != 5 {
		t.Errorf("ToolCalls = %d", res.ToolCalls)
	}
	res = execute(t, e, "try:\n    tools.fail()\nexcept tools.ToolError as e:\n    print('caught', e)\ntools.fail()")
	checkStop(t, res, StopException, "tools.ToolError")
	if res.Stdout != "caught the service is down\n" || res.Exception.Message != "the service is down" {
		t.Errorf("%s", resultJSON(res))
	}
	res = execute(t, e, "tools.add(1, 2, 3)")
	checkStop(t, res, StopException, "TypeError")
	res = execute(t, e, "tools.add(1, a=2)")
	checkStop(t, res, StopException, "TypeError")
	res = execute(t, e, "tools.echo(x=object())")
	checkStop(t, res, StopException, "TypeError")
	// The limit of the calls.
	res = execute(t, e, "for i in range(10):\n    tools.echo(i=i)")
	checkStop(t, res, StopToolCalls, "")
	if res.ToolCalls != 5 {
		t.Errorf("ToolCalls = %d", res.ToolCalls)
	}
	// The time limit ends a tool that waits for its context.
	e.limits.Timeout = 50 * time.Millisecond
	res = execute(t, e, "tools.wait()")
	e.limits.Timeout = -1
	if res.Stop != StopTime && res.Stop != StopException {
		t.Errorf("%s", resultJSON(res))
	}
	// A tool runs only during an Execute.
	res = execute(t, e, "import threading, time\nev = threading.Event()\nout = []\n"+
		"def later():\n    ev.wait()\n    try:\n        tools.echo()\n    except tools.ToolError as e:\n        out.append(str(e))\n"+
		"th = threading.Thread(target=later)\nth.start()")
	checkStop(t, res, StopFinished, "")
	res = execute(t, e, "ev.set(); th.join(); out")
	if res.Value != "['tool echo called while no Execute runs']" && res.Value != "[]" {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestExecutorThreads checks that threads that never end, daemons or not,
// spinning or waiting, catching the KeyboardInterrupt of the stop or not,
// let RunCode return on time and the session's Close too, and that they
// leave no goroutines behind.
func TestExecutorThreads(t *testing.T) {
	const code = `import threading, time
def stubborn():
    while True:
        try:
            time.sleep(1000)
        except BaseException:
            pass
def spin():
    while True:
        pass
threading.Thread(target=time.sleep, args=(10**6,)).start()
threading.Thread(target=lambda: threading.Event().wait()).start()
threading.Thread(target=stubborn).start()
threading.Thread(target=spin, daemon=True).start()
threading.Thread(target=spin).start()
print('started')
`
	const grace = 200 * time.Millisecond
	over := filepath.Join(t.TempDir(), "over")
	opts := ExecOptions{Stdlib: stdlib.FS, Limits: Limits{Timeout: -1}, CancelGrace: grace, Sandbox: &Sandbox{Write: []string{filepath.Dir(over)}}}
	if runtime.GOOS == "windows" {
		opts.NoSandbox, opts.Sandbox = true, nil
	}
	// A thread that writes a file once the main thread has come to its end, where
	// it waits for the threads.
	watch := `import os
def tell(open=open, over=` + strconv.Quote(over) + `):
    while threading.main_thread().is_alive():
        time.sleep(0.001)
    open(over, 'w').close()
threading.Thread(target=tell).start()
`
	run := func() {
		// The time limit ends then.
		os.Remove(over)
		ctx := newEndableContext()
		returned := make(chan struct{})
		var ending sync.WaitGroup
		ending.Go(func() {
			for ; ; time.Sleep(time.Millisecond) {
				if _, err := os.Stat(over); err == nil {
					ctx.end(context.DeadlineExceeded)
					return
				}
				select {
				case <-returned:
					return
				default:
				}
			}
		})
		var res *Result
		var err error
		mustReturn(t, "RunCode", func() { res, err = RunCode(ctx, code+watch, opts) })
		close(returned)
		ending.Wait()
		if err != nil {
			t.Fatal(err)
		}
		if ctx.Err() == nil {
			t.Error("RunCode did not wait for the threads")
		}
		if res.Stop != StopFinished || res.Stdout != "started\n" {
			t.Errorf("%s", resultJSON(res))
		}
		e, err := NewExecutor(opts)
		if err != nil {
			t.Fatal(err)
		}
		mustReturn(t, "Execute", func() { res = execute(t, e, code) })
		if res.Stop != StopFinished {
			t.Errorf("%s", resultJSON(res))
		}
		mustReturn(t, "the next Execute", func() { res = execute(t, e, "threading.active_count()") })
		if res.Value != "6" {
			t.Errorf("threads between Executes:\n%s", resultJSON(res))
		}
		mustReturn(t, "Close", func() { err = e.Close() })
		if err != nil {
			t.Error(err)
		}
	}
	run()
	runtime.GC()
	before := runtime.NumGoroutine()
	fdsBefore := openFDs()
	for range 5 {
		run()
	}
	if fdsAfter := openFDs(); fdsAfter > fdsBefore+2 {
		t.Errorf("descriptors: %d before 5 sessions, %d after", fdsBefore, fdsAfter)
	}
	var after int
	if !comesTrue(func() bool {
		runtime.GC()
		after = runtime.NumGoroutine()
		return after <= before+2
	}) {
		buf := make([]byte, 1<<20)
		t.Errorf("goroutines: %d before 5 sessions, %d after\n%s", before, after, buf[:runtime.Stack(buf, true)])
	}
}

// openFDs returns the number of descriptors that the process has open, or
// 0 where /dev/fd does not list them. A listing leaves one out now and then on
// macOS, so it counts what two of them in a row have.
func openFDs() int {
	for last := -1; ; {
		entries, _ := os.ReadDir("/dev/fd")
		if len(entries) == last {
			return last
		}
		last = len(entries)
	}
}

// TestExecutorConcurrent runs many one-shot calls at once.
func TestExecutorConcurrent(t *testing.T) {
	opts := ExecOptions{Stdlib: stdlib.FS, Limits: Limits{Timeout: time.Minute}}
	if runtime.GOOS == "windows" {
		opts.NoSandbox = true
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := RunCode(context.Background(), fmt.Sprintf("n = %d\nprint(n)\nsum(range(n * 1000))", i), opts)
			if err != nil {
				t.Error(err)
				return
			}
			if want := fmt.Sprint(i * 1000 * (i*1000 - 1) / 2); res.Stop != StopFinished || res.Value != want || res.Stdout != fmt.Sprintf("%d\n", i) {
				t.Errorf("call %d:\n%s", i, resultJSON(res))
			}
		}()
	}
	wg.Wait()
}

// TestExecutorOptions checks the options that NewExecutor refuses, and the
// end of a session.
func TestExecutorOptions(t *testing.T) {
	for _, opts := range []ExecOptions{
		{Sandbox: &Sandbox{}, NoSandbox: true},
		{Backend: 7},
		{Tools: []Tool{{Name: "not a name", Call: func(context.Context, string) (string, error) { return "", nil }}}},
		{Tools: []Tool{{Name: "f"}}},
		{Limits: Limits{MaxSteps: -1}},
	} {
		if e, err := NewExecutor(opts); err == nil {
			e.Close()
			t.Errorf("NewExecutor(%+v) did not fail", opts)
		}
	}
	e := newTestExecutor(t, ExecOptions{})
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Execute(context.Background(), "1"); err == nil {
		t.Error("Execute after Close did not fail")
	}
}

// The cases of TestExecutorDeepNesting: code that nests data or syntax
// deeper than the recursion limits, which must raise RecursionError (or
// another exception, as CPython does) instead of overflowing Go's stack,
// which would end the process.
var deepNestingCases = map[string]string{
	"repr list":      "l = []\nfor _ in range(N): l = [l]\nrepr(l)",
	"str dict":       "d = {}\nfor _ in range(N): d = {'k': d}\nstr(d)",
	"json dumps":     "import json\nl = []\nfor _ in range(N): l = [l]\njson.dumps(l)",
	"json loads":     "import json\njson.loads('[' * N + ']' * N)",
	"pickle dumps":   "import pickle\nl = []\nfor _ in range(N): l = [l]\npickle.dumps(l)",
	"pickle loads":   "import pickle\nx = pickle.loads(b'\\x80\\x04' + b']' * N + b'a' * (N - 1) + b'.')\nlen(x)",
	"compile binop":  "compile('1' + '+1' * N, 's', 'eval')",
	"compile attr":   "compile('a' + '.b' * N, 's', 'eval')",
	"compile call":   "compile('f' + '()' * N, 's', 'eval')",
	"compile index":  "compile('a' + '[0]' * N, 's', 'eval')",
	"compile parens": "compile('(' * N + ')' * N, 's', 'eval')",
	"ast parse":      "import ast\nast.parse('1' + '+1' * N)",
	"eq tuples":      "a = b = ()\nfor _ in range(N): a = (a,); b = (b,)\na == b",
	"hash tuple":     "a = ()\nfor _ in range(N): a = (a,)\nhash(a)",
	"deepcopy":       "import copy\nl = []\nfor _ in range(N): l = [l]\ncopy.deepcopy(l)",
	"re groups":      "import re\nre.compile('(' * N + 'a' + ')' * N)",
	"isinstance":     "t = int\nfor _ in range(N): t = (t,)\nisinstance(1, t)",
	"iterators":      "it = iter([1])\nfor _ in range(N): it = map(abs, it)\nlist(it)",
	"python calls":   "def f(n): return f(n + 1)\nf(0)",
}

// TestExecutorDeepNesting runs each case of deepNestingCases with a
// million levels in a process of its own, which must end normally.
func TestExecutorDeepNesting(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a process for each case")
	}
	for name := range deepNestingCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := runExecutorChild(t, "nesting", name)
			if res.Stop != StopFinished && res.Stop != StopException && res.Stop != StopMemory {
				t.Fatalf("%s", resultJSON(res))
			}
			if res.Exception != nil {
				t.Logf("%s: %s", res.Exception.Type, res.Exception.Message)
			} else {
				t.Logf("finished: %.80s", res.Value)
			}
		})
	}
}

// TestExecutorMemoryBomb runs code that takes memory without end, in a
// process of its own with a memory limit: MemoryError stops it, and the
// process lives on.
func TestExecutorMemoryBomb(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a process")
	}
	for _, name := range []string{"bytearrays", "list"} {
		t.Run(name, func(t *testing.T) {
			res := runExecutorChild(t, "memory", name)
			if res.Stop != StopMemory {
				t.Fatalf("%s", resultJSON(res))
			}
		})
	}
}

// runExecutorChild runs TestExecutorChild for the case name of kind in a
// new process of the test binary, and returns the Result that it printed.
func runExecutorChild(t *testing.T, kind, name string) *Result {
	t.Helper()
	cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestExecutorChild$", "-test.v")
	cmd.Env = append(os.Environ(), "OROCHI_EXECUTOR_CHILD="+kind+":"+name)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the process of %s ended with %v:\n%.4000s", name, err, out)
	}
	_, after, ok := strings.Cut(string(out), "RESULT ")
	if !ok {
		t.Fatalf("no result:\n%.4000s", out)
	}
	line, _, _ := strings.Cut(after, "\n")
	var res Result
	if err := json.Unmarshal([]byte(line), &res); err != nil {
		t.Fatalf("%v: %s", err, line)
	}
	return &res
}

// TestExecutorChild is the process of runExecutorChild.
func TestExecutorChild(t *testing.T) {
	kind, name, ok := strings.Cut(os.Getenv("OROCHI_EXECUTOR_CHILD"), ":")
	if !ok {
		t.Skip("runs in the processes of other tests")
	}
	opts := ExecOptions{Stdlib: stdlib.FS, Limits: Limits{Timeout: 2 * time.Minute}}
	if runtime.GOOS == "windows" {
		opts.NoSandbox = true
	}
	var code string
	switch kind {
	case "nesting":
		code = "N = 1_000_000\n" + deepNestingCases[name]
	case "memory":
		setTestMemoryLimit(t, 512<<20)
		code = map[string]string{
			"bytearrays": "x = []\nwhile True: x.append(bytearray(1 << 20))",
			"list":       "x = []\nwhile True: x.append([0] * 1000)",
		}[name]
	}
	res, err := RunCode(context.Background(), code, opts)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	fmt.Printf("RESULT %s\n", b)
}

// TestExecutorModules checks the modules that Modules describes: each of
// them imports, and the modules of the standard library that it leaves out
// for their C part are still missing it.
func TestExecutorModules(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{Tools: []Tool{{Name: "f", Call: func(context.Context, string) (string, error) { return "", nil }}}})
	names, err := e.Modules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, name := range names {
		have[name] = true
	}
	for _, name := range []string{"json", "sqlite3", "math", "csv", "statistics", "datetime", "collections", "re", "sys", "tools", "threading"} {
		if !have[name] {
			t.Errorf("%s is not in %v", name, names)
		}
	}
	for _, name := range []string{"numpy", "ctypes", "tkinter", "_json", "turtle"} {
		if have[name] {
			t.Errorf("%s is in the modules", name)
		}
	}
	var code strings.Builder
	code.WriteString("import importlib\nfailed = []\n")
	for _, name := range names {
		if name == "antigravity" || name == "this" {
			continue // they open a web browser or print
		}
		fmt.Fprintf(&code, "try:\n    importlib.import_module(%q)\nexcept BaseException as e:\n    failed.append(%q + ': ' + repr(e))\n", name, name)
	}
	for name := range unavailableModules {
		fmt.Fprintf(&code, "try:\n    importlib.import_module(%q)\n    failed.append(%q + ' imports')\nexcept ImportError:\n    pass\n", name, name)
	}
	code.WriteString("failed")
	if res := execute(t, e, code.String()); res.Stop != StopFinished || res.Value != "[]" {
		t.Errorf("%s", resultJSON(res))
	}
}

// TestExecutorCloseInterruptsFlush checks that Close returns no error when the
// end of its grace interrupts the flush of sys.stdout or sys.stderr at the end
// of the interpreter: the output is dropped then.
func TestExecutorCloseInterruptsFlush(t *testing.T) {
	for _, name := range []string{"stdout", "stderr"} {
		e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, CancelGrace: 50 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		res := execute(t, e, `
import sys
class Stream:
    closed = False
    def write(self, s):
        return len(s)
    def flush(self):
        while True:
            pass
sys.`+name+` = sys.__`+name+`__ = Stream()
`)
		checkStop(t, res, StopFinished, "")
		if err := e.Close(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestExecutorCancelBlockedImport checks that a thread which waited for the lock of a
// module when the Execute was cancelled does not count as one that waits: another thread
// that has this lock would find a deadlock where there is none.
func TestExecutorCancelBlockedImport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newTestExecutor(t, ExecOptions{CancelGrace: 100 * time.Millisecond, Limits: Limits{Timeout: -1},
		Tools: []Tool{{Name: "cancel", Call: func(context.Context, string) (string, error) {
			cancel()
			return "", nil
		}}}})
	execute(t, e, `
import importlib._bootstrap as B, importlib.util, sys, threading, time, tools
class Loader:
    def find_spec(self, name, path=None, target=None):
        return importlib.util.spec_from_loader(name, self) if name in ("first", "second") else None
    def create_module(self, spec):
        return None
    def exec_module(self, module):
        if module.__name__ == "first":
            has_first.set()
            while not B._module_locks["first"]().waiters:
                time.sleep(0.001)
            tools.cancel()
            has_second.wait()
            imports("second")
        else:
            has_second.set()
            while not found and not B._module_locks["second"]().waiters:
                time.sleep(0.001)
        module.done = True
sys.meta_path.insert(0, Loader())
def imports(name):
    try:
        if not hasattr(__import__(name), "done"):
            found.append("half-made")
    except Exception as e:
        found.append(type(e).__name__)
found, interrupts = [], []
has_first, has_second = threading.Event(), threading.Event()
thread = threading.Thread(target=imports, args=("first",))
thread.start()
has_first.wait()
`)
	if res, err := e.Execute(ctx, `
try:
    import first
except BaseException:
    try:
        import first # until the grace is over
    except BaseException as e:
        interrupts.append(e) # its traceback keeps what the frames of importlib have
`); err == nil && res.Stop == "" {
		t.Errorf("the Execute was not cancelled: %+v", res)
	}
	res := execute(t, e, `
imports("second")
thread.join()
print(len(interrupts) > 0, found)
`)
	if res.Stdout != "True []\n" {
		t.Errorf("%+v", res)
	}
}
