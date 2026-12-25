package orochi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// asyncCell is an Execute and what it gives. value and stdout are compared
// whole; trace, hint and stderr are parts.
type asyncCell struct {
	code   string
	value  string
	stdout string
	stop   StopReason // finished or exception by default
	exc    string
	trace  string // the whole traceback, when it begins with "Traceback"
	hint   string
	stderr string
	exit   int
}

func runAsyncCells(t *testing.T, e *Executor, cells []asyncCell) {
	t.Helper()
	for _, c := range cells {
		if c.stop == "" {
			c.stop = StopFinished
			if c.exc != "" {
				c.stop = StopException
			}
		}
		res := execute(t, e, c.code)
		var trace, exc string
		if res.Exception != nil {
			trace, exc = res.Exception.Traceback, res.Exception.Type
		}
		ok := res.Stop == c.stop && res.Value == c.value && res.Stdout == c.stdout && exc == c.exc &&
			res.ExitCode == c.exit && strings.Contains(res.Stderr, c.stderr) && (c.stderr != "" || res.Stderr == "") &&
			strings.Contains(res.Hint, c.hint) && (c.hint != "" || res.Hint == "")
		if strings.HasPrefix(c.trace, "Traceback") {
			ok = ok && cellNumber.ReplaceAllString(trace, "<cell>") == c.trace
		} else {
			ok = ok && strings.Contains(trace, c.trace)
		}
		for _, not := range []string{"orochi._a", "asyncio/base_events.py", "selectors.py"} {
			// Code that calls asyncio.run itself sees the frames of asyncio.
			ok = ok && (!strings.Contains(trace, not) || strings.HasPrefix(not, "asyncio") && strings.Contains(c.code, "asyncio.run("))
		}
		if !ok {
			t.Errorf("%s\n%s\n%s\nwant %+v", c.code, resultJSON(res), trace, c)
		}
	}
}

var cellNumber = regexp.MustCompile(`<cell-\d+>`)

// until waits for cond, which something that happens makes true, and returns an
// error when that has not happened within a minute.
func until(what string, cond func() bool) error {
	for deadline := time.Now().Add(time.Minute); !cond(); time.Sleep(100 * time.Microsecond) {
		if time.Now().After(deadline) {
			return errors.New("after a minute: " + what)
		}
	}
	return nil
}

// gateEmpty waits until every call of a tool has returned or left the gate. The
// tools have then done all that they do.
func gateEmpty(t *testing.T, e *Executor) {
	t.Helper()
	var running int
	if err := until("calls run or wait at the gate", func() bool {
		e.gate.mu.Lock()
		running = len(e.gate.running)
		e.gate.mu.Unlock()
		return running == 0 && e.gate.waits() == 0
	}); err != nil {
		t.Fatalf("%v: %d and %d", err, running, e.gate.waits())
	}
}

// startedCalls is the calls of the tools of a test, in the order in which they
// started.
type startedCalls struct {
	mu   sync.Mutex
	list []string
}

func (c *startedCalls) add(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, call)
}

func (c *startedCalls) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.list)
}

// take returns the calls since the last take.
func (c *startedCalls) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := fmt.Sprint(c.list)
	c.list = nil
	return s
}

// begun is a tool of the code that returns when n calls have started.
func (c *startedCalls) begun() Tool {
	return Tool{Name: "begun", Params: []string{"n"}, Async: true, Call: func(ctx context.Context, args string) (string, error) {
		var in struct{ N int }
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", err
		}
		return "null", until("fewer calls than "+args+" have started", func() bool { return c.len() >= in.N || ctx.Err() != nil })
	}}
}

// interrupter ends the context of an Execute at a place of its code, with its
// tools. The code awaits end() in a task, which starts when the rest of the code
// waits, and calls now() where it does not wait. delay is the time from there to
// the end of the context: without one the interrupt comes before the event loop
// waits in its selector, or before the next step of a loop, with one mostly in it.
// What the tests check holds for both.
type interrupter struct {
	mu     sync.Mutex
	cancel context.CancelFunc // nil when something else ends the context
	delay  time.Duration
	over   chan struct{} // closed when the Execute has returned
}

func (i *interrupter) state() (cancel context.CancelFunc, delay time.Duration, over chan struct{}) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.cancel, i.delay, i.over
}

func (i *interrupter) tools() []Tool {
	interrupt := func() (done bool) {
		cancel, delay, _ := i.state()
		if cancel == nil {
			return false
		}
		if delay == 0 {
			cancel()
			return true
		}
		time.AfterFunc(delay, cancel)
		return false
	}
	return []Tool{
		{Name: "end", Async: true, Call: func(ctx context.Context, args string) (string, error) {
			_, _, over := i.state()
			interrupt()
			<-over
			return "null", nil
		}},
		{Name: "now", Call: func(ctx context.Context, args string) (string, error) {
			if interrupt() {
				return "", ctx.Err()
			}
			return "null", nil
		}},
	}
}

func (i *interrupter) run(t *testing.T, ctx context.Context, e *Executor, code string, cancel context.CancelFunc, delay time.Duration) *Result {
	t.Helper()
	over := make(chan struct{})
	i.mu.Lock()
	i.cancel, i.delay, i.over = cancel, delay, over
	i.mu.Unlock()
	defer close(over)
	return waitExecute(t, goExecute(ctx, e, code))
}

// shortGrace makes an Executor with a short grace, for code that needs its end. The
// host does not kill a child process that takes long after it.
func shortGrace(t *testing.T, mk mkExec, opts ExecOptions) *Executor {
	t.Helper()
	opts.CancelGrace = 100 * time.Millisecond
	return withoutKill(t, mk, opts)
}

func withoutKill(t *testing.T, mk mkExec, opts ExecOptions) *Executor {
	t.Helper()
	e := mk(t, opts)
	if e.cfg != nil {
		e.cfg.killGrace = time.Minute
	}
	return e
}

// interruptDelays are the delays with which the tests run each code.
var interruptDelays = []time.Duration{0, 3 * time.Millisecond}

// execute runs code whose calls of the tools end the context: as its deadline does
// in process, and as a cancel() does for a child process, which has a clock of its
// own. stop is the StopReason for that.
func (i *interrupter) execute(t *testing.T, e *Executor, code string, delay time.Duration) (res *Result, stop StopReason) {
	t.Helper()
	if e.cfg == nil {
		ctx := newEndableContext()
		return i.run(t, ctx, e, code, func() { ctx.end(context.DeadlineExceeded) }, delay), StopTime
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	return i.run(t, ctx, e, code, cancel, delay), StopCancelled
}

// executeLimited runs code under a deadline, whose tools end nothing.
func (i *interrupter) executeLimited(t *testing.T, e *Executor, code string, limit time.Duration) *Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return i.run(t, ctx, e, code, nil, 0)
}

// TestExecutorAwait checks code with an await at its top level: where the await
// may be, one event loop for the statements and the last expression, and the
// names of the session.
func TestExecutorAwait(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}, CancelGrace: time.Minute})
		runAsyncCells(t, e, []asyncCell{
			// Code without a top-level await has no loop and no asyncio.
			{code: "import sys\n'asyncio' in sys.modules, 'contextvars' in sys.modules", value: "(False, False)"},
			{code: "async def f(n): return n * 2\n'asyncio' in sys.modules", value: "False"},
			{code: "await f(2)", value: "4"},
			{code: "import asyncio\nx = await f(3)"},
			{code: "x", value: "6"},
			{code: "x = await f(4)\nx + 1", value: "9"},
			{code: "x = 1\nx + await f(4)", value: "9"},
			// A task that a statement makes, awaited by the last expression.
			{code: "async def g():\n    await asyncio.sleep(0)\n    return 'g'\nt = asyncio.create_task(g())\nawait t", value: "'g'"},
			{code: "t.done(), t.result()", value: "(True, 'g')"},
			{code: "l1 = asyncio.get_running_loop(); await f(1)\nl1 is asyncio.get_running_loop()", value: "True"},
			{code: "l1.is_closed(), asyncio._get_running_loop()", value: "(True, None)"},
			{code: "await f(1)\nl1 is asyncio.get_running_loop()", value: "False"},
			{code: "async def gen():\n    for i in range(3): yield i\nasync for i in gen(): print(i)", stdout: "0\n1\n2\n"},
			{code: "[i async for i in gen()], {i: await f(i) for i in range(2)}", value: "([0, 1, 2], {0: 0, 1: 2})"},
			{code: "_y = [i async for i in gen()]"},
			{code: "_y", value: "[0, 1, 2]"},
			{code: "import contextlib\n@contextlib.asynccontextmanager\nasync def cm():\n    print('in'); yield 5; print('out')\nasync with cm() as z: print(z)", stdout: "in\n5\nout\n"},
			{code: "try:\n    await f('a' + 1)\nexcept TypeError as exc:\n    print('no', await f(1))", stdout: "no 2\n"},
			{code: "await f(0)\nglobal gg\ngg = 4\nimport json as _j\ndel x\nclass K:\n    y = [1 for _ in range(2)]\ndef h(): return gg, K.y"},
			{code: "h(), _j.__name__, 'x' in globals()", value: "((4, [1, 1]), 'json', False)"},
			{code: "await f(0)\nlocals() is globals(), __name__", value: "(True, '__main__')"},
			{code: "from __future__ import annotations\nv: nope = await f(1)\n__annotations__", value: "{'v': 'nope'}"},
			{code: "await f(0)\ndef k(a: nope): pass\nk.__annotations__", value: "{'a': 'nope'}"},
			// What the code sets in its context stays, as without a loop.
			{code: "import contextvars, decimal\ncv = contextvars.ContextVar('cv')\nawait f(1)\ncv.set(7); decimal.getcontext().prec = 5"},
			{code: "cv.get(), decimal.Decimal(1) / 3", value: "(7, Decimal('0.33333'))"},
			{code: "await asyncio.sleep(0, cv.get())", value: "7"},
			// asyncio.run in code without a top-level await, and in a thread.
			{code: "asyncio.run(f(5))", value: "10"},
			{code: "import threading\nr = []\nth = threading.Thread(target=lambda: r.append(asyncio.run(f(6))))\nth.start(); await asyncio.to_thread(th.join)\nr", value: "[12]"},
		})
	})
}

// TestExecutorAwaitErrors checks the exceptions of code with a top-level await:
// the tracebacks have the frames of the code alone, with their lines.
func TestExecutorAwaitErrors(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}, CancelGrace: time.Minute})
		runAsyncCells(t, e, []asyncCell{
			{code: "import asyncio, sys\nasync def f(n):\n    await asyncio.sleep(0)\n    return 1 / n"},
			{code: "await asyncio.sleep(0)\n\nawait f(0)\n", exc: "ZeroDivisionError", trace: `Traceback (most recent call last):
  File "<cell>", line 3, in <module>
    await f(0)
  File "<cell>", line 4, in f
    return 1 / n
           ~~^~~
ZeroDivisionError: division by zero
`},
			{code: "await f(1)\nx = 1 +\\\n  None\n5", exc: "TypeError", trace: "line 2, in <module>\n    x = 1 +"},
			{code: "await asyncio.create_task(f(0))", exc: "ZeroDivisionError", trace: "line 1, in <module>\n    await asyncio.create_task(f(0))\n  File"},
			// Another task raises the same exception once the code has ended with it.
			{code: "async def also(t):\n    try: await t\n    except ZeroDivisionError as exc: e = exc\n    try: await asyncio.sleep(3600)\n    except asyncio.CancelledError: pass\n    raise e\nt = asyncio.create_task(f(0)); asyncio.create_task(also(t))\nawait t",
				exc: "ZeroDivisionError", stderr: "unhandled exception during asyncio.run() shutdown", trace: `Traceback (most recent call last):
  File "<cell>", line 8, in <module>
    await t
  File "<cell>", line 4, in f
    return 1 / n
           ~~^~~
ZeroDivisionError: division by zero
`},
			// The syntax errors of code without a top-level await.
			{code: "def g():\n    await f(1)", exc: "SyntaxError", trace: "SyntaxError: 'await' outside async function"},
			{code: "await f(1)\nreturn 5", exc: "SyntaxError", trace: "SyntaxError: 'return' outside function"},
			{code: "lambda: await f(1)", exc: "SyntaxError"},
			{code: "await f(1)\nyield 1", exc: "SyntaxError", trace: "SyntaxError: 'yield' outside function"},
			{code: "async with asyncio.TaskGroup() as tg:\n    tg.create_task(f(0))\n    tg.create_task(f(0))", exc: "ExceptionGroup", trace: "| ZeroDivisionError: division by zero"},
			// The end of the code.
			{code: "await f(1)\nsys.exit(3)", stop: StopExit, exit: 3},
			{code: "async def ex(): sys.exit(4)\nt = asyncio.create_task(ex())\nawait asyncio.sleep(60)", stop: StopExit, exit: 4},
			{code: "await f(1)\nraise MemoryError", stop: StopMemory, exc: "MemoryError"},
			// Hints.
			{code: "await f(1)\nasyncio.run(f(1))", exc: "RuntimeError", hint: "write await main() instead of asyncio.run(main())"},
			{code: "asyncio.create_task(f(1))", exc: "RuntimeError", hint: "Only code with a top-level await"},
			{code: "lock = asyncio.Lock()\nawait lock.acquire()\nw = asyncio.create_task(lock.acquire())\nawait asyncio.sleep(0)"},
			{code: "async with lock: pass", exc: "RuntimeError", hint: "event loop of its own"},
		})
		res := execute(t, e, "f(1)")
		if !strings.HasPrefix(res.Value, "<coroutine object f") || !strings.Contains(res.Hint, "await it") || !strings.Contains(res.Stderr, "coroutine 'f' was never awaited") {
			t.Errorf("a coroutine as the value:\n%s", resultJSON(res))
		}
		if res := execute(t, e, "[f(1), f(2)]"); !strings.Contains(res.Hint, "gather") {
			t.Errorf("a list of coroutines:\n%s", resultJSON(res))
		}
	})
}

// TestExecutorTrimHostileTracebacks has exceptions whose tracebacks the code
// made: with a frame whose globals run code when they are looked at, and long
// ones that many exceptions share.
func TestExecutorTrimHostileTracebacks(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}})
		runAsyncCells(t, e, []asyncCell{
			{code: `
entries, looked = [], []
class Key:
    def __hash__(self): return hash('__name__')
    def __eq__(self, other):
        looked.append(other)
        for tb in entries: tb.tb_next = None
        return False
names = {Key(): 1, '__name__': 'orochi._async'}
exec("def f(): raise ValueError('mine')", names)
looked.clear()
try: names['f']()
except ValueError as exc:
    tb = exc.__traceback__
    while tb: entries.append(tb); tb = tb.tb_next
    raise`, exc: "ValueError", trace: "ValueError: mine"},
		})
		res := execute(t, e, `
import sys, types
tb = None
for _ in range(100_000): tb = types.TracebackType(tb, sys._getframe(), 0, 1)
many = BaseExceptionGroup('many', [ValueError(i).with_traceback(tb) for i in range(9000)])
raise many`)
		if res.Stop != StopException || res.Exception.Type != "ExceptionGroup" {
			t.Errorf("many exceptions with a long traceback:\n%s", resultJSON(res))
		}
		if e.interp == nil {
			return // the session is that of the child process
		}
		// The work has a bound: the 900 million entries are not all looked at.
		looked := 0
		if err, _ := e.interp.runMain(context.Background(), 0, 0, false, func(t *Thread) error {
			dict, err := t.mainDict()
			if err != nil {
				return err
			}
			many, err := t.Item(t.wrap(dict), t.NewStr("many"))
			if err != nil {
				return err
			}
			look := func(string) bool { looked++; return false }
			vm.PyException_TrimTraceback(t.ts, many.value, look, look)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if looked < 100_000 || looked > 5_000_000 {
			t.Errorf("the tracebacks were looked at %d times", looked)
		}
	})
}

// TestExecutorAwaitEnd checks the end of the event loop, which is that of
// asyncio.run: it comes before repr() of the value, and what it writes is in the
// Result.
func TestExecutorAwaitEnd(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}})
		runAsyncCells(t, e, []asyncCell{
			{code: `import asyncio, threading, time
class R:
    def __repr__(self): print('repr'); return 'R'
async def late():
    try: await asyncio.sleep(60)
    finally:
        await asyncio.sleep(0); print('late ends')
async def agen():
    try: yield 1
    finally:
        await asyncio.sleep(0); print('agen ends')
t = asyncio.create_task(late())
a = agen()
await anext(a)
R()`, value: "R", stdout: "late ends\nagen ends\nrepr\n"},
			{code: "t.cancelled()", value: "True"},
			{code: "async def bad():\n    try: await asyncio.sleep(60)\n    finally: 1/0\nt = asyncio.create_task(bad())\nawait asyncio.sleep(0)", stderr: "ZeroDivisionError"},
			{code: "n = threading.active_count()\nawait asyncio.to_thread(time.sleep, 0.01)\nthreading.active_count() - n", value: "1"},
			{code: "threading.active_count() - n", value: "0"},
		})
	})
}

// TestExecutorAwaitReportsOnce checks that the exception with which an Execute
// ends is in its Result alone: a later Execute, which collects the tasks of the
// event loop, writes nothing of an exception that was never retrieved.
func TestExecutorAwaitReportsOnce(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var i interrupter
		e := shortGrace(t, mk, ExecOptions{Tools: i.tools(), Limits: Limits{Timeout: time.Minute}})
		checkStop(t, execute(t, e, "import asyncio, gc, threading, tools\nasync def busy(n=0):\n    while True: n or tools.now(); n = 1\nawait asyncio.sleep(0)"), StopFinished, "")
		for _, c := range []struct {
			code string
			stop StopReason // none for the end of the context
		}{
			{"t = asyncio.create_task(tools.end())\nawait asyncio.sleep(3600)", ""},
			{"t = asyncio.create_task(tools.end())\nwhile True:\n    try: await asyncio.sleep(3600)\n    except BaseException: pass", ""},
			{"t = asyncio.create_task(busy())\nawait asyncio.sleep(3600)", ""},
			{"async with asyncio.TaskGroup() as g: g.create_task(busy())", ""},
			// The thread does not end, and the grace ends the wait for it.
			{"t = asyncio.create_task(tools.end())\nawait asyncio.to_thread(threading.Event().wait)", ""},
			{"await asyncio.sleep(0)\nraise SystemExit(3)", StopExit},
			{"await asyncio.sleep(0)\nraise KeyboardInterrupt", StopException},
			{"await asyncio.sleep(0)\nraise ValueError", StopException},
		} {
			for _, delay := range interruptDelays {
				res, stop := i.execute(t, e, c.code, delay)
				if c.stop != "" {
					stop = c.stop
				}
				if res.Stop != stop || res.Stderr != "" {
					t.Errorf("%s\n%s\nwant %q", c.code, resultJSON(res), stop)
				}
				for _, later := range []string{"g = t = None\ngc.collect(), gc.collect()", "await asyncio.sleep(0)"} {
					if res := execute(t, e, later); res.Stop != StopFinished || res.Stderr != "" {
						t.Errorf("after %s\n%s\n%s", c.code, later, resultJSON(res))
					}
				}
			}
		}
	})
}

// TestExecutorAwaitCloseCutOff: an interrupt in the middle of the close() of the event
// loop leaves a loop that is half closed. The end of the Execute does the rest, and the
// next one does not hear of it.
func TestExecutorAwaitCloseCutOff(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute}})
	checkStop(t, execute(t, e, `import asyncio, gc
class Cut:
    def __init__(self, part): self.part, self.cut = part, True
    def __getattr__(self, name):
        if name == 'close' and self.cut:
            self.cut = False
            raise KeyboardInterrupt
        return getattr(self.part, name)`), StopFinished, "")
	for _, name := range []string{"_ssock", "_csock", "_selector"} {
		code := "await asyncio.sleep(0)\nloop = asyncio.get_running_loop()\nparts = loop._ssock, loop._csock, loop._selector\nloop." + name + " = Cut(loop." + name + ")"
		if res := execute(t, e, code); res.Exception == nil || res.Exception.Type != "KeyboardInterrupt" {
			t.Errorf("%s: %s", name, resultJSON(res))
		}
		res := execute(t, e, "closed = loop.is_closed(), parts[0].fileno(), parts[1].fileno(), parts[2].get_map()\ndel loop, parts; gc.collect()\nclosed")
		if res.Value != "(True, -1, -1, None)" || res.Stderr != "" {
			t.Errorf("after an interrupt in the close() of %s: %s", name, resultJSON(res))
		}
	}
	// One in the making of the two tasks that end the loop: nothing begins their coroutines.
	execute(t, e, "await asyncio.sleep(0)\ndef call_soon(*args, **kwargs): raise KeyboardInterrupt\nasyncio.get_running_loop().call_soon = call_soon")
	if res := execute(t, e, "gc.collect()"); strings.Contains(res.Stderr, "never awaited") {
		t.Errorf("after an interrupt in the end of the loop: %s", resultJSON(res))
	}
}

// TestExecutorAwaitLimits checks that the limits stop code that waits in the
// event loop, and code that runs in it, as they stop other code, that no code
// swallows the interrupt, and that the session goes on.
func TestExecutorAwaitLimits(t *testing.T) {
	const setup = `import asyncio, tools
async def stubborn():
    t = None
    while True:
        try: await asyncio.sleep(3600)
        except asyncio.CancelledError: t = t or asyncio.create_task(tools.end())
await asyncio.sleep(0)`
	cases := []struct{ code, trace, stdout string }{
		{"t = asyncio.create_task(tools.end())\nawait asyncio.sleep(3600)", "line 2, in <module>\n    await asyncio.sleep(3600)", ""},
		{"n = 0\nawait asyncio.sleep(0)\nwhile True: n or tools.now(); n = 1", "line 3, in <module>\n    while True:", ""},
		{"async def busy(n=0):\n    while True: n or tools.now(); n = 1\nt = asyncio.create_task(busy())\nawait asyncio.sleep(3600)", "line 2, in busy", ""},
		{"t = asyncio.create_task(tools.end())\nwhile True:\n    try: await asyncio.sleep(3600)\n    except BaseException: pass", "line 3, in <module>", ""},
		{"t = asyncio.create_task(tools.end())\ntry: await asyncio.sleep(3600)\nexcept BaseException: print('caught')\nawait asyncio.sleep(3600)", "line 2, in <module>", "caught\n"},
		{"t = asyncio.create_task(tools.end())\ntry: await asyncio.sleep(3600)\nfinally:\n    await asyncio.sleep(0.01)\n    print('cleaned')", "line 2, in <module>", "cleaned\n"},
		// At the end of the code: in the finally blocks of a task that waits, of one that
		// does not, and of an asynchronous generator, and a thread that does not end.
		{"async def late():\n    try: await asyncio.sleep(3600)\n    finally:\n        t = asyncio.create_task(tools.end())\n        try: await asyncio.sleep(3600)\n        finally: await asyncio.sleep(0); print('cleaned')\nt = asyncio.create_task(late())\nawait asyncio.sleep(0)", "line 5, in late", "cleaned\n"},
		{"async def late(n=0):\n    try: await asyncio.sleep(3600)\n    finally:\n        try:\n            while True: n or tools.now(); n = 1\n        finally: await asyncio.sleep(0); print('cleaned')\nt = asyncio.create_task(late())\nawait asyncio.sleep(0)", "line 5, in late", "cleaned\n"},
		{"async def agen():\n    try: yield 1\n    finally: t = asyncio.create_task(tools.end()); await asyncio.sleep(3600)\na = agen()\nawait anext(a)", "line 3, in agen", ""},
		{"import threading, time\ndef late(loop):\n    while not loop._executor_shutdown_called: time.sleep(0.001)\n    try: tools.now()\n    finally: threading.Event().wait()\nloop = asyncio.get_running_loop()\nloop.run_in_executor(None, late, loop)\nawait asyncio.sleep(0)", "KeyboardInterrupt", ""},
		// In the wait for a thread, which ends when the code has the interrupt.
		{"import threading\ndone = threading.Event()\nt = asyncio.create_task(tools.end())\ntry: await asyncio.to_thread(done.wait)\nfinally: done.set()", "line 4, in <module>", ""},
		// In a task of a group, which raises the interrupt again.
		{"async def busy(n=0):\n    while True: n or tools.now(); n = 1\nasync with asyncio.TaskGroup() as g: g.create_task(busy())", "line 2, in busy", ""},
		// In a callback, once the code has ended, before the loop has seen that,
		// with another task left.
		{"def spin(n=0):\n    while True: n or tools.now(); n = 1\nt = asyncio.create_task(asyncio.sleep(3600))\nawait asyncio.sleep(0)\nasyncio.get_running_loop().call_soon(spin)", "line 2, in spin", ""},
	}
	forBackends(t, func(t *testing.T, mk mkExec) {
		var i interrupter
		// The grace is long: the ends that the tools make do not need its end. Those
		// of a deadline come anywhere, and can.
		opts := ExecOptions{Tools: i.tools(), Limits: Limits{Timeout: 3 * time.Minute}, CancelGrace: 2 * time.Minute}
		e := mk(t, opts)
		short := shortGrace(t, mk, opts)
		// Without a grace each call is interrupted: in the end of the event loop too.
		opts.CancelGrace = -1
		none := withoutKill(t, mk, opts)
		goesOn := func(e *Executor, code string) {
			t.Helper()
			if res := execute(t, e, "import gc; gc.collect()\nawait asyncio.sleep(0, 42)"); res.Stop != StopFinished || res.Value != "42" || res.Stderr != "" {
				t.Fatalf("after %s\n%s", code, resultJSON(res))
			}
		}
		// A deadline can come before the code begins, which has no exception then.
		timeUp := func(e *Executor, code string, res *Result) {
			t.Helper()
			begun := execute(t, e, "globals().pop('begun', None)").Value == "1"
			if res.Stop != StopTime || res.SessionLost || res.Exception == nil && begun || res.Exception != nil && res.Exception.Type != "KeyboardInterrupt" {
				t.Errorf("%s\n%s\nwant %q", code, resultJSON(res), StopTime)
			}
		}
		checkStop(t, execute(t, e, setup), StopFinished, "")
		checkStop(t, execute(t, short, setup), StopFinished, "")
		checkStop(t, execute(t, none, setup), StopFinished, "")
		for _, c := range cases {
			for _, delay := range interruptDelays {
				res, stop := i.execute(t, e, c.code, delay)
				if res.Stop != stop || res.SessionLost || res.Exception == nil || res.Exception.Type != "KeyboardInterrupt" ||
					!strings.Contains(res.Exception.Traceback, c.trace) || strings.Contains(res.Exception.Traceback, "base_events.py") || res.Stdout != c.stdout {
					t.Errorf("%s\n%s\nwant %q, and the traceback to have %q", c.code, resultJSON(res), stop, c.trace)
				}
				goesOn(e, c.code)
				if res, stop := i.execute(t, none, c.code, delay); res.Stop != stop || res.SessionLost || res.Exception == nil || res.Exception.Type != "KeyboardInterrupt" {
					t.Errorf("without a grace: %s\n%s\nwant %q", c.code, resultJSON(res), stop)
				}
				goesOn(none, c.code)
			}
			timeUp(short, c.code, i.executeLimited(t, short, "begun = 1\n"+c.code, 30*time.Millisecond))
			goesOn(short, c.code)
		}
		// The end of the grace ends the wait for a thread that does not end, for which
		// the code waits, and for a task that swallows each cancellation.
		for _, delay := range interruptDelays {
			for _, code := range []string{
				"import threading\nt = asyncio.create_task(tools.end())\nawait asyncio.to_thread(threading.Event().wait)",
				"t = asyncio.create_task(stubborn())\nawait asyncio.sleep(0)",
			} {
				if res, stop := i.execute(t, short, code, delay); res.Stop != stop || res.SessionLost {
					t.Errorf("%s\n%s", code, resultJSON(res))
				}
				goesOn(short, code)
			}
		}
		// It comes in the making of a task too, which nothing knows then.
		making := `await asyncio.sleep(0)
ends = [tools.now]
def call_soon(*args, **kwargs):
    while ends: ends.pop()()
    while True: pass
sleep = asyncio.sleep(0)
asyncio.get_running_loop().call_soon = call_soon
asyncio.create_task(sleep)`
		if res, stop := i.execute(t, none, making, 0); res.Stop != stop || res.SessionLost || res.Exception == nil || !strings.Contains(res.Exception.Traceback, "in call_soon") {
			t.Errorf("without a grace: %s\n%s\nwant %q", making, resultJSON(res), stop)
		}
		goesOn(none, making)
		checkStop(t, execute(t, none, "sleep.close()"), StopFinished, "")
		// What is left of an import of asyncio that was interrupted.
		e = mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}})
		execute(t, e, "import sys, asyncio\ndel sys.modules['asyncio'], asyncio")
		res := execute(t, e, "import asyncio\ntry: await asyncio.wait_for(asyncio.sleep(3600), 0.01)\nexcept TimeoutError: print('timeout')")
		if res.Stop != StopFinished || res.Stdout != "timeout\n" {
			t.Errorf("after an interrupted import of asyncio:\n%s", resultJSON(res))
		}
		// A limit in the import of asyncio, which comes before the code.
		e = mk(t, ExecOptions{Limits: Limits{MaxSteps: 2000, Timeout: time.Minute}})
		res = execute(t, e, "await x")
		checkStop(t, res, StopSteps, "KeyboardInterrupt")
		if res.Exception.Traceback != "KeyboardInterrupt\n" {
			t.Errorf("a limit in the import of asyncio:\n%s", res.Exception.Traceback)
		}
		// Limits.Timeout, which the first Executes reach while they import asyncio.
		const timeout = 150 * time.Millisecond
		e = shortGrace(t, mk, ExecOptions{Limits: Limits{Timeout: timeout}})
		for range 3 {
			for _, code := range []string{"import asyncio\nawait asyncio.sleep(3600)", "async def f():\n    while True: pass\nawait f()"} {
				res := waitExecute(t, goExecute(context.Background(), e, "begun = 1\n"+code))
				timeUp(e, code, res)
				if res.Duration < timeout {
					t.Errorf("%s\nended after %v", code, res.Duration)
				}
			}
		}
	})
	forBackends(t, func(t *testing.T, mk mkExec) {
		// Wherever the interrupt comes, nothing waits for the end of the grace.
		opts := ExecOptions{Limits: Limits{MaxSteps: 3_000_000, MaxResultSize: 1000, MaxToolCalls: 2, Timeout: 2 * time.Minute}, CancelGrace: time.Minute,
			Tools: []Tool{
				{Name: "echo", Params: []string{"x"}, Async: true, Call: func(ctx context.Context, args string) (string, error) { return args, nil }},
				// stay has no result, whose conversion the interrupt could come in.
				{Name: "stay", Async: true, Call: func(ctx context.Context, args string) (string, error) {
					<-ctx.Done()
					return "", ctx.Err()
				}},
			}}
		e := mk(t, opts)
		run := func(code string) *Result {
			t.Helper()
			res := execute(t, e, code)
			if res.Duration >= opts.CancelGrace {
				t.Errorf("%s\nended with the grace:\n%s", code, resultJSON(res))
			}
			return res
		}
		run("import asyncio, tools\nawait asyncio.sleep(0)")
		res := run("try:\n    while True: await asyncio.sleep(0)\nfinally: print('cleaned')")
		checkStop(t, res, StopSteps, "KeyboardInterrupt")
		if res.Stdout != "cleaned\n" {
			t.Errorf("the finally block did not run:\n%s", resultJSON(res))
		}
		checkStop(t, run("while True:\n    print('x' * 100); await asyncio.sleep(0)"), StopResultSize, "")
		checkStop(t, run("await tools.echo('x' * 2000)\nawait asyncio.sleep(3600)"), StopResultSize, "")
		res = run("await tools.echo(1)\nfor i in range(9): await asyncio.gather(tools.echo(1), return_exceptions=True)\nawait asyncio.sleep(3600)")
		checkStop(t, res, StopToolCalls, "")
		if res.ToolCalls != 2 {
			t.Errorf("%s", resultJSON(res))
		}
		if res := run("await tools.echo(5)"); res.Value != "{'x': 5}" {
			t.Errorf("%s", resultJSON(res))
		}
		// What a task writes of the error of its call, when a later Execute collects
		// it, must not count there.
		opts.Limits.MaxResultSize = 0
		e = mk(t, opts)
		run("import asyncio, tools\nawait asyncio.sleep(0)")
		// The interrupt comes in the coroutine of a tool, in a task that is not
		// the main one: the traceback shows where the code waits. In the first code it
		// can come only once the code has ended with the error of the call.
		for _, c := range []struct {
			times       int
			code, trace string
		}{
			{20, "await asyncio.gather(*[tools.echo(i) for i in range(20)])", ""},
			{10, "g = asyncio.gather(*[tools.stay() for i in range(20)], return_exceptions=True)\nawait asyncio.sleep(3600)", "line 2, in <module>"},
		} {
			for range c.times {
				res := run(c.code)
				checkStop(t, res, StopToolCalls, "")
				if res.Exception == nil || strings.Contains(res.Stderr, "unhandled exception") || !strings.Contains(res.Exception.Traceback, c.trace) {
					t.Fatalf("%s\n%s", c.code, resultJSON(res))
				}
			}
		}
	})
}

// TestExecutorAwaitImportEnds checks that a top-level await works after an
// interrupt that came while the first one imported asyncio.
func TestExecutorAwaitImportEnds(t *testing.T) {
	for _, module := range []string{"asyncio.events", "asyncio.tasks", "_asyncio", "asyncio.selector_events"} {
		e := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute},
			Tools: []Tool{{Name: "echo", Params: []string{"x"}, Async: true, Call: func(ctx context.Context, args string) (string, error) { return args, nil }}}})
		execute(t, e, `
import sys
class Stops:
    def find_spec(self, name, path, target=None):
        if name == '`+module+`': raise KeyboardInterrupt
sys.meta_path.insert(0, Stops())`)
		const code = "import tools\nawait tools.echo(1)"
		if res := execute(t, e, code); res.Exception == nil || res.Exception.Type != "KeyboardInterrupt" {
			t.Fatalf("%s: %s", module, resultJSON(res))
		}
		execute(t, e, "del sys.meta_path[0]")
		if res := execute(t, e, code); res.Value != "{'x': 1}" {
			t.Errorf("%s: %s", module, resultJSON(res))
		}
		if res := execute(t, e, `
import asyncio
async def waits():
    try: await asyncio.sleep(60)
    except asyncio.CancelledError: return 'cancelled'
t = asyncio.create_task(waits())
await asyncio.sleep(0)
t.cancel()
try: await asyncio.wait_for(asyncio.sleep(60), 0.01)
except TimeoutError: pass
await asyncio.gather(t, tools.echo(2))`); res.Value != "['cancelled', {'x': 2}]" || res.Stderr != "" {
			t.Errorf("%s: %s", module, resultJSON(res))
		}
	}
}

// TestExecutorAwaitMany checks that an event loop leaves nothing behind: no
// descriptor, no goroutine and no memory after a thousand Executes.
func TestExecutorAwaitMany(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute},
		Tools: []Tool{{Name: "echo", Params: []string{"x"}, Async: true, Call: func(ctx context.Context, args string) (string, error) { return args, nil }}}})
	const code = "async def nap(): await asyncio.sleep(60)\nt = asyncio.create_task(nap())\nawait asyncio.gather(tools.echo(1), asyncio.sleep(0))"
	execute(t, e, "import asyncio, tools, gc")
	state := func() (fds, goroutines int, heap int64) {
		for range 3 {
			execute(t, e, "gc.collect()")
			runtime.GC()
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if files, err := os.ReadDir("/dev/fd"); err == nil {
			fds = len(files)
		}
		return fds, runtime.NumGoroutine(), int64(m.HeapAlloc)
	}
	for range 50 {
		execute(t, e, code)
	}
	fds, goroutines, heap := state()
	n := 1000
	if raceEnabled || testing.Short() {
		n = 100
	}
	for range n {
		if res := execute(t, e, code); res.Value != "[{'x': 1}, None]" {
			t.Fatalf("%s", resultJSON(res))
		}
	}
	// What the last Executes left can take a moment to end.
	var fds2, goroutines2 int
	var heap2 int64
	err := until("something is left", func() bool {
		fds2, goroutines2, heap2 = state()
		// The source and the code of each cell stay registered for tracebacks.
		return fds2 <= fds && goroutines2 <= goroutines+2 && heap2-heap <= int64(n)*8<<10
	})
	t.Logf("after %d Executes: descriptors %d to %d, goroutines %d to %d, heap %d to %d", n, fds, fds2, goroutines, goroutines2, heap, heap2)
	if err != nil {
		t.Errorf("after %d Executes: descriptors %d to %d, goroutines %d to %d, heap %d to %d", n, fds, fds2, goroutines, goroutines2, heap, heap2)
	}
	if res := execute(t, e, "len(asyncio.tasks._scheduled_tasks), asyncio._get_running_loop()"); res.Stop != StopException && res.Value != "(0, None)" {
		t.Errorf("tasks left: %s", resultJSON(res))
	}
}

// TestToolAsync checks Tool.Async: coroutine functions that behave as other
// tools do.
func TestToolAsync(t *testing.T) {
	type key struct{}
	call := func(ctx context.Context, args string) (string, error) {
		if _, ok := ctx.Deadline(); !ok {
			return "", errors.New("no deadline")
		}
		if strings.Contains(args, "fail") {
			return "", errors.New("failed: " + args)
		}
		if strings.Contains(args, "text") {
			return "not JSON", nil
		}
		return args, nil
	}
	tools := []Tool{
		{Name: "a", Description: "Tool A.", Params: []string{"x", "y"}, Call: call, Async: true},
		{Name: "s", Description: "Tool A.", Params: []string{"x", "y"}, Call: call},
	}
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Tools: tools, Limits: Limits{Timeout: time.Minute}, CancelGrace: time.Minute})
		runAsyncCells(t, e, []asyncCell{
			{code: "import asyncio, inspect, tools\ninspect.iscoroutinefunction(tools.a), inspect.iscoroutinefunction(tools.s), tools.a.__name__, tools.a.__module__, tools.a.__doc__ == tools.s.__doc__", value: "(True, False, 'a', 'tools', True)"},
			{code: "await asyncio.gather(tools.a(1), tools.a(2, y=[None]), tools.a({'x': 1}), tools.a())", value: "[{'x': 1}, {'x': 2, 'y': [None]}, {'x': {'x': 1}}, {}]"},
			{code: "await tools.a('text')", value: "'not JSON'"},
			{code: "async def m(): return await tools.a(3)\nasyncio.run(m())", value: "{'x': 3}"},
			{code: "await tools.a('fail')", exc: "tools.ToolError", trace: `Traceback (most recent call last):
  File "<cell>", line 1, in <module>
    await tools.a('fail')
tools.ToolError: failed: {"x": "fail"}
`},
			{code: "async def m2():\n    await tools.a('fail')\nasyncio.run(m2())", exc: "tools.ToolError", trace: "in m2\n    await tools.a('fail')\ntools.ToolError"},
			{code: "await asyncio.gather(tools.a(1), tools.a('fail'), return_exceptions=True)", value: `[{'x': 1}, ToolError('failed: {"x": "fail"}')]`},
		})
		for _, args := range []string{"1, 2, 3", "1, x=1", "object()"} {
			async, sync := execute(t, e, "await tools.a("+args+")"), execute(t, e, "tools.s("+args+")")
			if async.Exception == nil || sync.Exception == nil || async.Exception.Type != sync.Exception.Type ||
				async.Exception.Message != strings.Replace(sync.Exception.Message, "s()", "a()", 1) || async.ToolCalls != sync.ToolCalls {
				t.Errorf("a(%s): %s\n%s", args, resultJSON(async), resultJSON(sync))
			}
		}
		res := execute(t, e, "await tools.a(1)\ntools.a(2)\n0")
		if !strings.Contains(res.Stderr, "coroutine 'a' was never awaited") || res.ToolCalls != 1 {
			t.Errorf("a forgotten await:\n%s", resultJSON(res))
		}
		if res := execute(t, e, "tools.a(2)"); !strings.Contains(res.Hint, "await it") || res.ToolCalls != 0 {
			t.Errorf("a forgotten await as the value:\n%s", resultJSON(res))
		}
	})
	// The context has the values of the Execute's in process.
	seen := make(chan any, 1)
	e := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute}, Tools: []Tool{{Name: "a", Async: true, Call: func(ctx context.Context, args string) (string, error) {
		seen <- ctx.Value(key{})
		return "1", nil
	}}}})
	if _, err := e.Execute(context.WithValue(context.Background(), key{}, "v"), "import tools\nawait tools.a()"); err != nil {
		t.Fatal(err)
	}
	if v := <-seen; v != "v" {
		t.Errorf("the value of the context is %v", v)
	}
}

// TestToolAsyncConcurrent checks that calls under one gather run at once, up to
// the limits, in the order of the code, and that the event loop goes on while
// calls wait at the gate.
func TestToolAsyncConcurrent(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var cur, most atomic.Int32
		var release atomic.Pointer[chan struct{}]
		tool := func(name string, limit int, mutating bool) Tool {
			return Tool{Name: name, Params: []string{"i"}, Async: true, MaxConcurrent: limit, Mutating: mutating,
				Keys: func(string) ([]string, error) {
					if mutating {
						return []string{"k"}, nil
					}
					return []string{}, nil
				},
				Call: func(ctx context.Context, args string) (string, error) {
					n := cur.Add(1)
					defer cur.Add(-1)
					for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
					}
					select {
					case <-*release.Load():
					case <-ctx.Done():
					}
					return args, nil
				}}
		}
		e := mk(t, ExecOptions{Tools: []Tool{tool("free", 0, false), tool("three", 3, false), tool("alone", 0, true)},
			Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 6}})
		// The last call is made by the event loop after it has gone on for a while,
		// with the others at the gate or in their tools.
		execute(t, e, `import asyncio, tools
async def go(tool, n):
    calls = [asyncio.create_task(tool(i)) for i in range(n - 1)]
    for i in range(5): await asyncio.sleep(0.001 * (i % 2))
    r = await asyncio.gather(*calls, tool(n - 1))
    return r == [{'i': i} for i in range(n)]`)
		for _, c := range []struct {
			tool string
			want int
		}{{"free", 6}, {"three", 3}, {"alone", 1}} {
			most.Store(0)
			calls := make(chan struct{})
			release.Store(&calls)
			done := goExecute(context.Background(), e, "await go(tools."+c.tool+", 9)")
			err := until("the calls are not all there", func() bool { return int(cur.Load()) == c.want && e.gate.waits() == 9-c.want })
			if err != nil {
				t.Errorf("%s: %d calls run and %d wait, want %d and %d: %v", c.tool, cur.Load(), e.gate.waits(), c.want, 9-c.want, err)
			}
			close(calls)
			res := waitExecute(t, done)
			if res.Value != "True" || int(most.Load()) != c.want || res.ToolCalls != 9 {
				t.Errorf("%s: %d calls at once, want %d\n%s", c.tool, most.Load(), c.want, resultJSON(res))
			}
		}
	})
}

// TestToolAsyncCancel checks the end of an await before that of the call: the
// context of the call is done, a call that waits at the gate is not run, one that
// goes on counts until it returns, and the Execute goes on.
func TestToolAsyncCancel(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var started startedCalls
		var ended atomic.Int32
		var e *Executor
		free := make(chan struct{})
		release := sync.OnceFunc(func() { close(free) })
		defer release()
		block := Tool{Name: "block", Params: []string{"i"}, Async: true, MaxConcurrent: 1, Call: func(ctx context.Context, args string) (string, error) {
			started.add(args)
			<-ctx.Done()
			ended.Add(1)
			return "", ctx.Err()
		}}
		deaf := Tool{Name: "deaf", Params: []string{"i"}, Async: true, MaxConcurrent: 1, Call: func(ctx context.Context, args string) (string, error) {
			started.add(args)
			<-free
			return args, nil
		}}
		letGo := Tool{Name: "let_go", Call: func(ctx context.Context, args string) (string, error) {
			release()
			return "", nil
		}}
		// waiting returns when one call waits at the gate.
		waiting := Tool{Name: "waiting", Async: true, Call: func(ctx context.Context, args string) (string, error) {
			return "null", until("not one call waits at the gate", func() bool { return e.gate.waits() == 1 || ctx.Err() != nil })
		}}
		// ended returns when a call of block has seen the end of its context.
		seen := Tool{Name: "ended", Async: true, Call: func(ctx context.Context, args string) (string, error) {
			return "null", until("no call has seen the end of its context", func() bool { return ended.Load() != 0 || ctx.Err() != nil })
		}}
		e = mk(t, ExecOptions{Tools: []Tool{block, deaf, letGo, waiting, seen, started.begun()}, Limits: Limits{Timeout: time.Minute}, CancelGrace: time.Second})
		// A timeout that expires when n calls have started.
		runAsyncCells(t, e, []asyncCell{{code: `import asyncio, tools
async def expire(timeout, n):
    await tools.begun(n)
    timeout.reschedule(0)
async def limited(i, n):
    try:
        async with asyncio.timeout(None) as timeout:
            t = asyncio.create_task(expire(timeout, n))
            await tools.block(i)
    except TimeoutError: print('timeout')`}})
		runAsyncCells(t, e, []asyncCell{
			{code: "await limited(1, 1)\nawait tools.ended()\nawait asyncio.sleep(0, 'on')", value: "'on'", stdout: "timeout\n"},
			// The second call waits at the gate and is cancelled there. The third
			// waits for the first, which has not returned.
			{code: `a = asyncio.create_task(tools.deaf(2))
await tools.begun(2)
b = asyncio.create_task(tools.deaf(3))
await tools.waiting()
b.cancel(); a.cancel()
await asyncio.gather(a, b, return_exceptions=True)
c = asyncio.create_task(tools.deaf(4))
await tools.waiting()
print(c.done())
tools.let_go()
await c`, value: "{'i': 4}", stdout: "False\n"},
		})
		gateEmpty(t, e)
		if n := ended.Load(); n != 1 {
			t.Errorf("%d calls saw the end of their context, want 1", n)
		}
		// The end of the Execute ends its calls. The call of the next one starts
		// after them.
		res := execute(t, e, "t = asyncio.create_task(tools.block(5))\nawait tools.begun(4)\nu = asyncio.create_task(tools.block(6))\nawait tools.waiting()")
		checkStop(t, res, StopFinished, "")
		gateEmpty(t, e)
		runAsyncCells(t, e, []asyncCell{{code: "await limited(7, 5)", stdout: "timeout\n"}})
		gateEmpty(t, e)
		if got, want := started.take(), `[{"i": 1} {"i": 2} {"i": 4} {"i": 5} {"i": 7}]`; got != want {
			t.Errorf("the calls %v, want %s", got, want)
		}
		if n := ended.Load(); n != 3 {
			t.Errorf("%d calls saw the end of their context, want 3", n)
		}
	})
}

// TestToolAsyncCancelMany checks what the code cancels with one call: of the calls
// that wait at the gate none is run, also those whose tasks the event loop comes to
// after the first tools have returned.
func TestToolAsyncCancelMany(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var starts, ends atomic.Int32
		call := func(ctx context.Context, args string) (string, error) {
			starts.Add(1)
			<-ctx.Done()
			ends.Add(1)
			return "", ctx.Err()
		}
		// ended returns when a call has ended, whose place it takes: it blocks the
		// event loop until then.
		ended := Tool{Name: "ended", Keys: func(string) ([]string, error) { return nil, nil }, Call: func(ctx context.Context, args string) (string, error) {
			return "null", until("no call has ended", func() bool { return ends.Load() != 0 || ctx.Err() != nil })
		}}
		e := mk(t, ExecOptions{Tools: []Tool{
			{Name: "read", Params: []string{"i"}, Async: true, Call: call},
			{Name: "write", Params: []string{"i"}, Async: true, Mutating: true, Call: call},
			ended,
		}, Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 4}})
		runAsyncCells(t, e, []asyncCell{{code: `import asyncio, tools
async def made():
    # Every task has made its call, those of a group in a task too.
    for _ in range(5): await asyncio.sleep(0)
async def expire(timeout):
    await made()
    timeout.reschedule(0)
async def group(tool):
    async with asyncio.TaskGroup() as g:
        for i in range(50): g.create_task(tool(i))
async def slow():
    try: await asyncio.sleep(3600)
    finally: tools.ended()
async def limit(*coros):
    try:
        async with asyncio.timeout(None) as timeout:
            t = asyncio.create_task(expire(timeout))
            await asyncio.gather(*coros)
    except TimeoutError: return 'timeout'
async def fail(tool):
    try:
        async with asyncio.TaskGroup() as g:
            for i in range(50): g.create_task(tool(i))
            await made()
            raise ValueError
    except* ValueError: pass
    return 'failed'
async def python(*coros):
    # With the futures of asyncio.futures, which do not tell of their cancel().
    loop = asyncio.get_running_loop()
    loop.create_future = lambda: asyncio.futures._PyFuture(loop=loop)
    try: return await limit(*coros)
    finally: del loop.create_future`}})
		for _, tool := range []struct {
			name  string
			calls int32 // that run at once
		}{{"read", 4}, {"write", 1}} {
			for _, c := range []struct {
				code, value string
				calls       int
			}{
				{"await limit(*[tools.T(i) for i in range(50)])", "'timeout'", 50},
				{"await fail(tools.T)", "'failed'", 50},
				{"await limit(*[tools.T(i) for i in range(4)], group(tools.T))", "'timeout'", 54},
				{"await limit(group(tools.T), *[tools.T(i) for i in range(4)])", "'timeout'", 54},
				// The first tools have returned when the event loop comes to the group.
				{"await limit(*[tools.T(i) for i in range(4)], slow(), group(tools.T))", "'timeout'", 55},
				{"await python(*[tools.T(i) for i in range(50)])", "'timeout'", 50},
			} {
				code := strings.ReplaceAll(c.code, "tools.T", "tools."+tool.name)
				starts.Store(0)
				ends.Store(0)
				res := execute(t, e, code)
				if res.Value != c.value || res.Stderr != "" || res.ToolCalls != c.calls {
					t.Errorf("%s: %d calls, want %d\n%s", code, res.ToolCalls, c.calls, resultJSON(res))
				}
				gateEmpty(t, e)
				// Those that had started before the first cancel().
				if n := starts.Load(); n != tool.calls || ends.Load() != n {
					t.Errorf("%s: %d calls ran and %d ended, want %d", code, n, ends.Load(), tool.calls)
				}
			}
		}
	})
}

// TestToolAsyncCancelHold checks which calls start between the cancel() of a call
// and the moment at which the event loop has passed: those of threads, but none that
// the loop awaits. The end of a call that is not cancelled starts the next one
// while the loop is busy, and what an Execute leaves holds up no later one.
func TestToolAsyncCancelHold(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var started startedCalls
		var e *Executor
		busy := make(chan struct{}) // closed when next blocks the event loop
		tool := func(name string, async bool, limit int, work func(ctx context.Context, i string) error) Tool {
			return Tool{Name: name, Params: []string{"i"}, Async: async, MaxConcurrent: limit, Call: func(ctx context.Context, args string) (string, error) {
				i := strings.Trim(args, `{"i: }`)
				started.add(name + i)
				return "null", work(ctx, i)
			}}
		}
		waits := func(ctx context.Context, n int) error {
			return until(fmt.Sprintf("not %d calls wait at the gate", n), func() bool { return e.gate.waits() == n || ctx.Err() != nil })
		}
		e = mk(t, ExecOptions{Tools: []Tool{
			tool("slow", true, 0, func(ctx context.Context, i string) error {
				<-ctx.Done()
				return ctx.Err()
			}),
			// short ends when slow(3) and the call of the thread wait.
			tool("short", true, 0, func(ctx context.Context, i string) error { return waits(ctx, 2) }),
			// one(1) ends when one(2) waits and the event loop is busy, in next.
			tool("one", true, 1, func(ctx context.Context, i string) error {
				if i != "1" {
					return nil
				}
				select {
				case <-busy:
					return waits(ctx, 1)
				case <-ctx.Done():
					return ctx.Err()
				}
			}),
			tool("note", false, 0, func(ctx context.Context, i string) error { return nil }),
			{Name: "next", Call: func(ctx context.Context, args string) (string, error) {
				close(busy)
				return "null", until("one(2) has not started", func() bool { return started.len() == 2 || ctx.Err() != nil })
			}},
			started.begun(),
		}, Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 2}})
		for _, c := range []struct{ code, want string }{
			// The place of short goes to the thread, though slow(3) waits longer.
			{`import asyncio, threading, tools
a = asyncio.create_task(tools.slow(1))
await tools.begun(1)
b = asyncio.create_task(tools.short(2))
await asyncio.sleep(0)
c = asyncio.create_task(tools.slow(3))
await asyncio.sleep(0)
a.cancel()
t = threading.Thread(target=tools.note, args=(4,)); t.start(); t.join()
await tools.begun(4)`, "[slow1 short2 note4 slow3]"},
			{`a, b = asyncio.create_task(tools.one(1)), asyncio.create_task(tools.one(2))
await asyncio.sleep(0)
tools.next()
tools.note(3)
await asyncio.gather(a, b)
None`, "[one1 one2 note3]"},
			{`a, b = asyncio.create_task(tools.one(1)), asyncio.create_task(tools.one(2))
await tools.begun(1)
a.cancel()
None`, "[one1] or [one1 one2]"}, // b may start before the end
			{"await tools.one(4)\nNone", "[one4]"},
		} {
			runAsyncCells(t, e, []asyncCell{{code: c.code}})
			gateEmpty(t, e)
			busy = make(chan struct{})
			if got := started.take(); !slices.Contains(strings.Split(c.want, " or "), got) {
				t.Errorf("%s\nthe calls %s, want %s", c.code, got, c.want)
			}
		}
	})
}

// TestToolAsyncPanic checks that a panic of an asynchronous tool goes on out of
// Execute, as that of another tool, and that the session is good after it.
func TestToolAsyncPanic(t *testing.T) {
	boom := func(ctx context.Context, args string) (string, error) { panic("boom") }
	e := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: time.Minute}, Tools: []Tool{{Name: "a", Async: true, Call: boom}, {Name: "s", Call: boom}, {Name: "g", Async: true, Call: func(context.Context, string) (string, error) {
		runtime.Goexit()
		return "", nil
	}}}})
	for _, code := range []string{"import tools\nawait tools.a()", "try: await tools.g()\nexcept RuntimeError: await tools.a()", "import asyncio\nasync def f(): tools.s()\nawait f()", "await asyncio.gather(tools.a(), tools.a())"} {
		func() {
			defer func() {
				v := recover()
				if p, ok := v.(*vm.HostPanic); ok {
					if v = p.Value; !strings.Contains(string(p.Stack), "TestToolAsyncPanic") {
						t.Errorf("%s: the stack does not have the tool:\n%s", code, p.Stack)
					}
				}
				if v != "boom" {
					t.Errorf("%s: panic %v", code, v)
				}
			}()
			res, err := e.Execute(context.Background(), code)
			t.Errorf("%s: no panic: %v %s", code, err, resultJSON(res))
		}()
		if res := execute(t, e, "import asyncio\nawait asyncio.sleep(0, 1)"); res.Value != "1" {
			t.Errorf("after the panic of %s:\n%s", code, resultJSON(res))
		}
	}
}

// TestToolAsyncPanics checks that a panic goes on out of Execute when other calls
// panic at the same time: their errors must not end the code before it.
func TestToolAsyncPanics(t *testing.T) {
	const calls = 8
	var begun atomic.Pointer[sync.WaitGroup]
	opts := ExecOptions{
		Tools: []Tool{{Name: "a", Async: true, Call: func(ctx context.Context, args string) (string, error) {
			all := begun.Load()
			all.Done()
			all.Wait()
			panic("boom")
		}}},
		Limits: Limits{MaxConcurrentToolCalls: calls, Timeout: time.Minute},
	}
	code := fmt.Sprintf("import asyncio, tools\nawait asyncio.gather(*[tools.a() for _ in range(%d)])", calls)
	for range 10 {
		e := newTestExecutor(t, opts)
		for range 20 { // not many more: each panic leaves the frames of its code
			func() {
				defer func() {
					if p, ok := recover().(*vm.HostPanic); !ok || p.Value != "boom" {
						t.Errorf("panic %v", p)
					}
				}()
				all := new(sync.WaitGroup)
				all.Add(calls)
				begun.Store(all)
				res, err := e.Execute(context.Background(), code)
				t.Errorf("no panic: %v %s", err, resultJSON(res))
			}()
		}
		// The calls whose panics did not go on have ended.
		if res := execute(t, e, "1"); res.Value != "1" {
			t.Errorf("after the panics:\n%s", resultJSON(res))
		}
	}
}
