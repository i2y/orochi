package orochi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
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

// TestExecutorAwait checks code with an await at its top level: where the await
// may be, one event loop for the statements and the last expression, and the
// names of the session.
func TestExecutorAwait(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}})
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
		e := mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}})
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
		start := time.Now()
		res := execute(t, e, `
import sys, types
tb = None
for _ in range(100_000): tb = types.TracebackType(tb, sys._getframe(), 0, 1)
raise BaseExceptionGroup('many', [ValueError(i).with_traceback(tb) for i in range(9000)])`)
		if res.Stop != StopException || res.Exception.Type != "ExceptionGroup" {
			t.Errorf("many exceptions with a long traceback:\n%s", resultJSON(res))
		}
		if d := time.Since(start); d > 15*time.Second {
			t.Errorf("many exceptions with a long traceback took %v", d)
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
		e := mk(t, ExecOptions{CancelGrace: 100 * time.Millisecond})
		checkStop(t, execute(t, e, "import asyncio, gc, time\nasync def busy():\n    while True: pass\nawait asyncio.sleep(0)"), StopFinished, "")
		for _, c := range []struct {
			code string
			stop StopReason
		}{
			{"await asyncio.sleep(60)", StopTime},
			{"while True:\n    try: await asyncio.sleep(60)\n    except BaseException: pass", StopTime},
			{"t = asyncio.create_task(busy())\nawait asyncio.sleep(60)", StopTime},
			{"async with asyncio.TaskGroup() as g: g.create_task(busy())", StopTime},
			{"await asyncio.to_thread(time.sleep, 5)", StopTime},
			{"await asyncio.sleep(0)\nraise SystemExit(3)", StopExit},
			{"await asyncio.sleep(0)\nraise KeyboardInterrupt", StopException},
			{"await asyncio.sleep(0)\nraise ValueError", StopException},
		} {
			timeout := time.Minute
			if c.stop == StopTime {
				timeout = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			res, err := e.Execute(ctx, c.code)
			cancel()
			if err != nil {
				t.Fatalf("%s\n%v", c.code, err)
			}
			if res.Stop != c.stop || res.Stderr != "" {
				t.Errorf("%s\n%s\nwant %q", c.code, resultJSON(res), c.stop)
			}
			for _, later := range []string{"g = t = None\ngc.collect(), gc.collect()", "await asyncio.sleep(0)"} {
				if res := execute(t, e, later); res.Stderr != "" {
					t.Errorf("after %s\n%s\n%s", c.code, later, res.Stderr)
				}
			}
		}
	})
}

// TestExecutorAwaitLimits checks that the limits stop code that waits in the
// event loop, and code that runs in it, as they stop other code, that no code
// swallows the interrupt, and that the session goes on.
func TestExecutorAwaitLimits(t *testing.T) {
	const grace = 400 * time.Millisecond
	forBackends(t, func(t *testing.T, mk mkExec) {
		const setup = "import asyncio, time\nasync def stubborn():\n    while True:\n        try: await asyncio.sleep(60)\n        except asyncio.CancelledError: pass\nawait asyncio.sleep(0)"
		// The import of asyncio takes long on a slow machine. When the limit ends it,
		// the next Execute has less to do, as it finds the other modules.
		start := time.Now()
		execute(t, mk(t, ExecOptions{}), setup)
		timeout := max(400*time.Millisecond, 2*time.Since(start))
		t.Logf("the time limit is %v", timeout)
		e := mk(t, ExecOptions{Limits: Limits{Timeout: timeout}, CancelGrace: grace})
		res := execute(t, e, setup)
		for i := 0; res.Stop == StopTime && i < 10; i++ {
			res = execute(t, e, setup)
		}
		checkStop(t, res, StopFinished, "")
		for _, c := range []struct{ code, trace, stdout string }{
			{"\nawait asyncio.sleep(60)", "line 2, in <module>\n    await asyncio.sleep(60)", ""},
			{"await asyncio.sleep(0)\nwhile True: pass", "line 2, in <module>\n    while True: pass", ""},
			{"async def busy():\n    while True: pass\nt = asyncio.create_task(busy())\nawait asyncio.sleep(60)", "line 2, in busy", ""},
			{"while True:\n    try: await asyncio.sleep(60)\n    except BaseException: pass", "line 2, in <module>", ""},
			{"try: await asyncio.sleep(60)\nexcept BaseException: print('caught')\nawait asyncio.sleep(60)", "line 1, in <module>", "caught\n"},
			{"try: await asyncio.sleep(60)\nfinally:\n    await asyncio.sleep(0.01)\n    print('cleaned')", "line 1, in <module>", "cleaned\n"},
			// At the end of the code: a task that swallows its cancellation, and
			// an asynchronous generator that does not end.
			{"t = asyncio.create_task(stubborn())\nawait asyncio.sleep(0)", "in stubborn", ""},
			{"async def agen():\n    try: yield 1\n    finally: await asyncio.sleep(60)\na = agen()\nawait anext(a)", "line 3, in agen", ""},
			{"await asyncio.to_thread(time.sleep, 5)", "line 1, in <module>", ""},
			// In a task of a group, which raises the interrupt again.
			{"async def busy():\n    while True: pass\nasync with asyncio.TaskGroup() as g: g.create_task(busy())", "line 2, in busy", ""},
			// In a callback, once the code has ended, before the loop has seen that,
			// with another task left.
			{"def spin():\n    while True: pass\nt = asyncio.create_task(asyncio.sleep(60))\nawait asyncio.sleep(0)\nasyncio.get_running_loop().call_soon(spin)", "line 2, in spin", ""},
		} {
			res := execute(t, e, c.code)
			if res.Stop != StopTime || res.SessionLost || res.Exception == nil || res.Exception.Type != "KeyboardInterrupt" ||
				!strings.Contains(res.Exception.Traceback, c.trace) || strings.Contains(res.Exception.Traceback, "base_events.py") || res.Stdout != c.stdout {
				t.Errorf("%s\n%s\nwant the traceback to have %q", c.code, resultJSON(res), c.trace)
			}
			if res.Duration < timeout || res.Duration > timeout+2*grace+3*time.Second {
				t.Errorf("%s\nstopped after %v", c.code, res.Duration)
			}
			if res := execute(t, e, "await asyncio.sleep(0, 42)"); res.Stop != StopFinished || res.Value != "42" || res.Stderr != "" {
				t.Fatalf("after %s\n%s", c.code, resultJSON(res))
			}
		}
		// The context of the caller.
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		var err error
		res, err = e.Execute(ctx, "await asyncio.sleep(60)")
		if err != nil {
			t.Fatal(err)
		}
		checkStop(t, res, StopCancelled, "KeyboardInterrupt")
		// What is left of an import of asyncio that was interrupted.
		e = mk(t, ExecOptions{Limits: Limits{Timeout: time.Minute}})
		execute(t, e, "import sys, asyncio\ndel sys.modules['asyncio'], asyncio")
		res = execute(t, e, "import asyncio\ntry: await asyncio.wait_for(asyncio.sleep(60), 0.01)\nexcept TimeoutError: print('timeout')")
		if res.Stop != StopFinished || res.Stdout != "timeout\n" {
			t.Errorf("after an interrupted import of asyncio:\n%s", resultJSON(res))
		}
		// A limit in the import of asyncio, which comes before the code.
		e = mk(t, ExecOptions{Limits: Limits{MaxSteps: 2000}})
		res = execute(t, e, "await x")
		checkStop(t, res, StopSteps, "KeyboardInterrupt")
		if res.Exception.Traceback != "KeyboardInterrupt\n" {
			t.Errorf("a limit in the import of asyncio:\n%s", res.Exception.Traceback)
		}
	})
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Limits: Limits{MaxSteps: 3_000_000, MaxResultSize: 1000, MaxToolCalls: 2, Timeout: time.Minute}, CancelGrace: grace,
			Tools: []Tool{{Name: "echo", Params: []string{"x"}, Async: true, Call: func(ctx context.Context, args string) (string, error) { return args, nil }}}})
		execute(t, e, "import asyncio, tools\nawait asyncio.sleep(0)")
		checkStop(t, execute(t, e, "while True: await asyncio.sleep(0)"), StopSteps, "KeyboardInterrupt")
		checkStop(t, execute(t, e, "while True:\n    print('x' * 100); await asyncio.sleep(0)"), StopResultSize, "")
		checkStop(t, execute(t, e, "await tools.echo('x' * 2000)\nawait asyncio.sleep(60)"), StopResultSize, "")
		res := execute(t, e, "await tools.echo(1)\nfor i in range(9): await asyncio.gather(tools.echo(1), return_exceptions=True)\nawait asyncio.sleep(60)")
		checkStop(t, res, StopToolCalls, "")
		if res.ToolCalls != 2 {
			t.Errorf("%s", resultJSON(res))
		}
		if res := execute(t, e, "await tools.echo(5)"); res.Value != "{'x': 5}" {
			t.Errorf("%s", resultJSON(res))
		}
		// The interrupt comes in the coroutine of a tool, in a task that is not
		// the main one: the traceback shows where the code waits. Now and then it
		// comes only once the code has ended with the error of the call.
		shown := 0
		for range 20 {
			res := execute(t, e, "await asyncio.gather(*[tools.echo(i) for i in range(20)])")
			checkStop(t, res, StopToolCalls, "")
			if res.Exception == nil || strings.Contains(res.Stderr, "unhandled exception") {
				t.Fatalf("%s", resultJSON(res))
			}
			if strings.Contains(res.Exception.Traceback, "<cell-") {
				shown++
			}
		}
		if shown <= 10 {
			t.Errorf("%d of 20 tracebacks show the code", shown)
		}
	})
}

// TestExecutorAwaitImportEnds checks that a top-level await works after an
// interrupt that came while the first one imported asyncio.
func TestExecutorAwaitImportEnds(t *testing.T) {
	for _, module := range []string{"asyncio.events", "asyncio.tasks", "_asyncio", "asyncio.selector_events"} {
		e := newTestExecutor(t, ExecOptions{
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
	fds2, goroutines2, heap2 := state()
	t.Logf("after %d Executes: descriptors %d to %d, goroutines %d to %d, heap %d to %d", n, fds, fds2, goroutines, goroutines2, heap, heap2)
	// The source and the code of each cell stay registered for tracebacks.
	if fds2 > fds || goroutines2 > goroutines+2 || heap2-heap > int64(n)*8<<10 {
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
		e := mk(t, ExecOptions{Tools: tools, Limits: Limits{Timeout: time.Minute}})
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
	e := newTestExecutor(t, ExecOptions{Tools: []Tool{{Name: "a", Async: true, Call: func(ctx context.Context, args string) (string, error) {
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
					case <-time.After(50 * time.Millisecond):
					case <-ctx.Done():
					}
					return args, nil
				}}
		}
		e := mk(t, ExecOptions{Tools: []Tool{tool("free", 0, false), tool("three", 3, false), tool("alone", 0, true)},
			Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 6}})
		execute(t, e, `import asyncio, tools
ticks = 0
async def tick():
    global ticks
    while True:
        await asyncio.sleep(0.005); ticks += 1
async def go(tool, n):
    t = asyncio.create_task(tick())
    r = await asyncio.gather(*[tool(i) for i in range(n)])
    return r == [{'i': i} for i in range(n)] and ticks > 1`)
		for _, c := range []struct {
			tool string
			want int32
		}{{"free", 6}, {"three", 3}, {"alone", 1}} {
			most.Store(0)
			res := execute(t, e, "ticks = 0\nawait go(tools."+c.tool+", 9)")
			if res.Value != "True" || most.Load() != c.want || res.ToolCalls != 9 {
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
		started, ended := make(chan string, 16), make(chan struct{}, 16)
		free := make(chan struct{})
		block := Tool{Name: "block", Params: []string{"i"}, Async: true, MaxConcurrent: 1, Call: func(ctx context.Context, args string) (string, error) {
			started <- args
			<-ctx.Done()
			ended <- struct{}{}
			return "", ctx.Err()
		}}
		deaf := Tool{Name: "deaf", Params: []string{"i"}, Async: true, MaxConcurrent: 1, Call: func(ctx context.Context, args string) (string, error) {
			started <- args
			<-free
			return args, nil
		}}
		letGo := Tool{Name: "let_go", Call: func(ctx context.Context, args string) (string, error) {
			close(free)
			return "", nil
		}}
		e := mk(t, ExecOptions{Tools: []Tool{block, deaf, letGo}, Limits: Limits{Timeout: time.Minute}, CancelGrace: time.Second})
		runAsyncCells(t, e, []asyncCell{
			{code: "import asyncio, tools\ntry:\n    async with asyncio.timeout(0.05): await tools.block(1)\nexcept TimeoutError: print('timeout')\nawait asyncio.sleep(0, 'on')", value: "'on'", stdout: "timeout\n"},
			// The second call waits at the gate and is cancelled there.
			{code: `a = asyncio.create_task(tools.deaf(2))
await asyncio.sleep(0.05)
b = asyncio.create_task(tools.deaf(3))
await asyncio.sleep(0.05)
b.cancel(); a.cancel()
await asyncio.gather(a, b, return_exceptions=True)
c = asyncio.create_task(tools.deaf(4))
done, _ = await asyncio.wait([c], timeout=0.1)
print(len(done))
tools.let_go()
await c`, value: "{'i': 4}", stdout: "0\n"},
		})
		var got []string
		for len(started) > 0 {
			got = append(got, <-started)
		}
		if want := `[{"i": 1} {"i": 2} {"i": 4}]`; fmt.Sprint(got) != want {
			t.Errorf("the calls %v, want %s", got, want)
		}
		if len(ended) != 1 {
			t.Errorf("%d calls saw the end of their context, want 1", len(ended))
		}
		// The end of the Execute ends its calls.
		res := execute(t, e, "t = asyncio.create_task(tools.block(5))\nu = asyncio.create_task(tools.block(6))\nawait asyncio.sleep(0.05)")
		checkStop(t, res, StopFinished, "")
		for i := 0; len(ended) != 2 && i < 500; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if len(ended) != 2 || len(started) != 1 || e.gate.waits() != 0 {
			t.Errorf("at the end of the Execute: %d calls ended, %d started, %d wait", len(ended), len(started), e.gate.waits())
		}
	})
}

// TestToolAsyncCancelMany checks what the code cancels with one call: of the calls
// that wait at the gate none is run, also those whose tasks the event loop comes to
// after the first tools have returned.
func TestToolAsyncCancelMany(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var mu sync.Mutex
		var starts, ends, late int // late are the calls that started after the end of one
		call := func(ctx context.Context, args string) (string, error) {
			mu.Lock()
			starts++
			if ends != 0 {
				late++
			}
			mu.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(30 * time.Second):
			}
			mu.Lock()
			ends++
			mu.Unlock()
			return "", ctx.Err()
		}
		e := mk(t, ExecOptions{Tools: []Tool{
			{Name: "read", Params: []string{"i"}, Async: true, Call: call},
			{Name: "write", Params: []string{"i"}, Async: true, Mutating: true, Call: call},
		}, Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 4}})
		runAsyncCells(t, e, []asyncCell{{code: `import asyncio, tools
async def group(tool):
    async with asyncio.TaskGroup() as g:
        for i in range(50): g.create_task(tool(i))
async def limit(*coros):
    try:
        async with asyncio.timeout(0.2): await asyncio.gather(*coros)
    except TimeoutError: return 'timeout'
async def fail(tool):
    try:
        async with asyncio.TaskGroup() as g:
            for i in range(50): g.create_task(tool(i))
            await asyncio.sleep(0.2)
            raise ValueError
    except* ValueError: pass
    return 'failed'
async def python(*coros):
    # With the futures of asyncio.futures, which do not tell of their cancel().
    loop = asyncio.get_running_loop()
    loop.create_future = lambda: asyncio.futures._PyFuture(loop=loop)
    try: return await limit(*coros)
    finally: del loop.create_future`}})
		for _, tool := range []string{"read", "write"} {
			for _, c := range []struct{ code, value string }{
				{"await limit(*[tools.T(i) for i in range(50)])", "'timeout'"},
				{"await fail(tools.T)", "'failed'"},
				{"await limit(*[tools.T(i) for i in range(4)], group(tools.T))", "'timeout'"},
				{"await limit(group(tools.T), *[tools.T(i) for i in range(4)])", "'timeout'"},
				{"await python(*[tools.T(i) for i in range(50)])", "'timeout'"},
			} {
				code := strings.ReplaceAll(c.code, "tools.T", "tools."+tool)
				runAsyncCells(t, e, []asyncCell{{code: code, value: c.value}})
				mu.Lock()
				for i := 0; ends != starts && i < 500; i++ {
					mu.Unlock()
					time.Sleep(10 * time.Millisecond)
					mu.Lock()
				}
				if starts == 0 || late != 0 {
					t.Errorf("%s: %d calls ran, %d of them after the end of another", code, starts, late)
				}
				starts, ends, late = 0, 0, 0
				mu.Unlock()
			}
		}
		if n := e.gate.waits(); n != 0 {
			t.Errorf("%d calls wait", n)
		}
	})
}

// TestToolAsyncCancelHold checks which calls start between the cancel() of a call
// and the moment at which the event loop has passed: those of threads, but none that
// the loop awaits. The end of a call that is not cancelled starts the next one
// while the loop is busy, and what an Execute leaves holds up no later one.
func TestToolAsyncCancelHold(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var mu sync.Mutex
		var log []string
		tool := func(name string, async bool, limit int, d time.Duration) Tool {
			return Tool{Name: name, Params: []string{"i"}, Async: async, MaxConcurrent: limit, Call: func(ctx context.Context, args string) (string, error) {
				mu.Lock()
				log = append(log, name+strings.Trim(args, `{"i: }`))
				mu.Unlock()
				select {
				case <-ctx.Done():
				case <-time.After(d):
				}
				return "", ctx.Err()
			}}
		}
		e := mk(t, ExecOptions{Tools: []Tool{
			tool("slow", true, 0, 30*time.Second), tool("short", true, 0, 300*time.Millisecond),
			tool("one", true, 1, 100*time.Millisecond), tool("note", false, 0, 0),
		}, Limits: Limits{Timeout: time.Minute, MaxConcurrentToolCalls: 2}})
		for _, c := range []struct{ code, want string }{
			// The place of short goes to the thread, though slow(3) waits longer.
			{`import asyncio, threading, time, tools
a = asyncio.create_task(tools.slow(1))
await asyncio.sleep(0.02)
b = asyncio.create_task(tools.short(2))
await asyncio.sleep(0.02)
c = asyncio.create_task(tools.slow(3))
await asyncio.sleep(0.02)
a.cancel()
t = threading.Thread(target=tools.note, args=(4,)); t.start(); t.join(5)
await asyncio.sleep(0.2)`, "[slow1 short2 note4 slow3]"},
			{`a, b = asyncio.create_task(tools.one(1)), asyncio.create_task(tools.one(2))
await asyncio.sleep(0)
time.sleep(0.5)
tools.note(3)
await asyncio.gather(a, b)
None`, "[one1 one2 note3]"},
			{`a, b = asyncio.create_task(tools.one(1)), asyncio.create_task(tools.one(2))
await asyncio.sleep(0.02)
a.cancel()
None`, ""}, // b may start before the end
			{"await tools.one(4)\nNone", "[one4]"},
		} {
			runAsyncCells(t, e, []asyncCell{{code: c.code}})
			mu.Lock()
			if got := fmt.Sprint(log); c.want != "" && got != c.want {
				t.Errorf("%s\nthe calls %s, want %s", c.code, got, c.want)
			}
			log = nil
			mu.Unlock()
		}
	})
}

// TestToolAsyncPanic checks that a panic of an asynchronous tool goes on out of
// Execute, as that of another tool, and that the session is good after it.
func TestToolAsyncPanic(t *testing.T) {
	boom := func(ctx context.Context, args string) (string, error) { panic("boom") }
	e := newTestExecutor(t, ExecOptions{Tools: []Tool{{Name: "a", Async: true, Call: boom}, {Name: "s", Call: boom}, {Name: "g", Async: true, Call: func(context.Context, string) (string, error) {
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
		Limits: Limits{MaxConcurrentToolCalls: calls},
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
