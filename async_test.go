//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// asyncTestKit is the module host of the tests of the coroutine functions.
type asyncTestKit struct {
	*testInterpreter

	mu    sync.Mutex
	gates map[int64]chan struct{}

	// begun, returned and cancelled count the works of wait: those that have
	// started, that have returned, and whose context was done.
	begun, returned, cancelled atomic.Int64
	// contexts receives the context of each work of context().
	contexts chan context.Context
	// called, if not nil, is called by the works of echo and sleep.
	called atomic.Pointer[func()]
}

type asyncKey struct{}

var errAsyncTest = errors.New("the work failed")

// gate returns the channel that release(n) closes.
func (k *asyncTestKit) gate(n int64) chan struct{} {
	k.mu.Lock()
	defer k.mu.Unlock()
	c := k.gates[n]
	if c == nil {
		c = make(chan struct{})
		k.gates[n] = c
	}
	return c
}

func (k *asyncTestKit) module() *Module {
	called := func() {
		if f := k.called.Load(); f != nil {
			(*f)()
		}
	}
	return NewModule("host", Members{
		"echo": AsyncFuncOf("echo", func(ctx context.Context, x any) (any, error) {
			called()
			return x, ctx.Err()
		}),
		"none": AsyncFuncOf("none", func() {}),
		"pair": AsyncFuncOf("pair", func(n int, s string) (int, string, error) { return n + 1, s + "!", nil }),
		"total": AsyncFuncOf("total", func(ctx context.Context, first int, rest ...int) int {
			for _, n := range rest {
				first += n
			}
			return first
		}),
		"fail":   AsyncFuncOf("fail", func() error { return errAsyncTest }),
		"broken": AsyncFuncOf("broken", func() any { return make(chan int) }),
		"sleep": AsyncFuncOf("sleep", func(ctx context.Context, ms int, x any) (any, error) {
			called()
			select {
			case <-time.After(time.Duration(ms) * time.Millisecond):
				return x, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}),
		// wait returns n when release(n) was called.
		"wait": AsyncFuncOf("wait", func(ctx context.Context, n int64) (int64, error) {
			k.begun.Add(1)
			defer k.returned.Add(1)
			select {
			case <-k.gate(n):
				return n, nil
			case <-ctx.Done():
				k.cancelled.Add(1)
				return 0, ctx.Err()
			}
		}),
		// stubborn does not look at its context.
		"stubborn": AsyncFuncOf("stubborn", func(n int64) int64 {
			k.begun.Add(1)
			defer k.returned.Add(1)
			<-k.gate(n)
			return n
		}),
		"release": FuncOf("release", func(n int64) { close(k.gate(n)) }),
		"counts":  FuncOf("counts", func() (int64, int64, int64) { return k.begun.Load(), k.returned.Load(), k.cancelled.Load() }),
		"context": AsyncFuncOf("context", func(ctx context.Context) { k.contexts <- ctx }),
		"value":   AsyncFuncOf("value", func(ctx context.Context) any { return ctx.Value(asyncKey{}) }),
		"syncvalue": FuncOf("syncvalue", func(ctx context.Context, more ...string) string {
			return fmt.Sprintf("%v %v", ctx.Value(asyncKey{}), more)
		}),
		"syncone": FuncOf("syncone", func(ctx context.Context, n int) int { return n }),
		// keywords returns what it was called with.
		"keywords": AsyncFunc("keywords", func(t *Thread, args Args) (AsyncWork, error) {
			positional := args.Len()
			names := args.Keywords()
			url, ok := args.Keyword("url")
			if !ok {
				return nil, t.Raise(t.mustEval("TypeError"), "keywords() needs url")
			}
			text, err := t.String(url)
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context) (any, error) {
				return []any{positional, names, text}, nil
			}, nil
		}),
		"nowork": AsyncFunc("nowork", func(t *Thread, args Args) (AsyncWork, error) { return nil, nil }),
		// raises returns the exception that it is called with as the error of
		// the work, and starterror as that of start.
		"raises": AsyncFunc("raises", func(t *Thread, args Args) (AsyncWork, error) {
			_, err := t.Call(args.Arg(0))
			return func(ctx context.Context) (any, error) { return nil, err }, nil
		}),
		"starterror": AsyncFunc("starterror", func(t *Thread, args Args) (AsyncWork, error) {
			_, err := t.Call(args.Arg(0))
			return nil, err
		}),
		// made calls its argument with the result of the work.
		"made": AsyncFunc("made", func(t *Thread, args Args) (AsyncWork, error) {
			fn := args.Arg(0)
			return func(ctx context.Context) (any, error) {
				n := 42
				return AsyncResult(func(t *Thread) (Object, error) {
					return t.Call(fn, t.NewInt(int64(n)))
				}), nil
			}, nil
		}),
		"plainresult": AsyncFunc("plainresult", func(t *Thread, args Args) (AsyncWork, error) {
			return func(ctx context.Context) (any, error) {
				return func(t *Thread) (Object, error) { return t.NewStr("made"), nil }, nil
			}, nil
		}),
		"invalidresult": AsyncFunc("invalidresult", func(t *Thread, args Args) (AsyncWork, error) {
			return func(ctx context.Context) (any, error) {
				return AsyncResult(func(t *Thread) (Object, error) { return Object{}, nil }), nil
			}, nil
		}),
		"nilresult": AsyncFunc("nilresult", func(t *Thread, args Args) (AsyncWork, error) {
			return func(ctx context.Context) (any, error) { return AsyncResult(nil), nil }, nil
		}),
		"same": AsyncFunc("same", func(t *Thread, args Args) (AsyncWork, error) {
			x := args.Arg(0)
			return func(ctx context.Context) (any, error) { return x, nil }, nil
		}),
		"goexit": AsyncFuncOf("goexit", func() { runtime.Goexit() }),
	})
}

// mustEval is Eval for the tests' host functions.
func (t *Thread) mustEval(expr string) Object {
	obj, err := t.Eval(expr)
	if err != nil {
		panic(err)
	}
	return obj
}

func newAsyncTestKit(t testing.TB, configure func(*Options)) *asyncTestKit {
	t.Helper()
	k := &asyncTestKit{gates: make(map[int64]chan struct{}), contexts: make(chan context.Context, 100)}
	k.testInterpreter = startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{k.module()}
		if configure != nil {
			configure(o)
		}
	})
	t.Cleanup(func() { closeTestInterpreter(t, k.testInterpreter) })
	return k
}

// exec runs src, which starts with the imports that the tests need.
func (k *asyncTestKit) exec(t testing.TB, src string) {
	t.Helper()
	if err := k.Exec(context.Background(), asyncTestImports+src); err != nil {
		t.Fatalf("%v\n%s\n%s", err, asyncTraceback(err), k.stderr.String())
	}
}

// asyncUntil is the Python code with which the tests wait for what a work does on
// its goroutine: while until() waits, the event loop runs, and while wait_until()
// does, it does not. The minute only ends a test that would hang.
const asyncUntil = `
import asyncio, time

def wait_until(ok):
    end = time.monotonic() + 60
    while not ok():
        assert time.monotonic() < end, 'it does not come'
        time.sleep(0.001)

async def until(ok):
    end = time.monotonic() + 60
    while not ok():
        assert time.monotonic() < end, 'it does not come'
        await asyncio.sleep(0)
`

const asyncTestImports = asyncUntil + `
import host

def raises(kind, text, f, *args):
    try:
        f(*args)
    except BaseException as e:
        assert type(e) is kind and text in str(e), repr(e)
        return e
    raise AssertionError(f'no {kind.__name__}')
`

func asyncTraceback(err error) string {
	var exc *Exception
	if errors.As(err, &exc) {
		return exc.Traceback
	}
	return ""
}

func TestAsyncFuncResults(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
async def main():
    for x in None, True, 7, 1 << 80, 1.5, 'text', b'bytes', [1, [2, 'x']], {'a': [None]}:
        r = await host.echo(x)
        assert r == x and type(r) is type(x), (r, x)
    assert await host.none() is None
    assert await host.pair(1, 'a') == (2, 'a!')
    assert await host.total(1) == 1
    assert await host.total(1, 2, 3) == 6
    assert await host.keywords(1, 2, url='u', b=3) == [2, ['url', 'b'], 'u']
    assert await host.made(lambda n: {n}) == {42}
    assert await host.plainresult() == 'made'
    x = object()
    assert await host.same(x) is x

asyncio.run(main())
assert asyncio.run(host.echo('direct')) == 'direct'
`)
}

func TestAsyncFuncErrors(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
run = asyncio.run
raises(RuntimeError, 'the work failed', lambda: run(host.fail()))
raises(RuntimeError, 'cannot convert Go value of type chan int', lambda: run(host.broken()))
raises(RuntimeError, 'host function nowork returned no work and no error', lambda: run(host.nowork()))
raises(RuntimeError, 'host function invalidresult returned an invalid object', lambda: run(host.invalidresult()))
raises(RuntimeError, 'the AsyncResult is nil', lambda: run(host.nilresult()))
raises(RuntimeError, 'ended its goroutine', lambda: run(host.goexit()))

error = LookupError('mine')
def throw(*args):
    raise error
assert raises(LookupError, 'mine', lambda: run(host.raises(throw))) is error
assert raises(LookupError, 'mine', lambda: run(host.starterror(throw))) is error
assert raises(LookupError, 'mine', lambda: run(host.made(throw))) is error

# The errors of the arguments are the await's, as those of the body of an
# async def function are.
for kind, text, call in [
    (TypeError, 'pair() takes 2 arguments (1 given)', lambda: host.pair(1)),
    (TypeError, 'pair() takes 2 arguments (3 given)', lambda: host.pair(1, 'a', 2)),
    (TypeError, 'total() takes at least 1 arguments (0 given)', lambda: host.total()),
    (TypeError, 'pair() takes no keyword arguments', lambda: host.pair(n=1)),
    (TypeError, 'int', lambda: host.pair('a', 'a')),
    (TypeError, 'keywords() needs url', lambda: host.keywords()),
    (TypeError, "cannot convert 'object' object to a Go value", lambda: host.echo(object())),
    (TypeError, "cannot convert 'set' object to a Go value", lambda: host.echo([{'a': set()}])),
]:
    c = call()
    raises(kind, text, lambda: run(c))

c = host.echo(1)
raises(RuntimeError, 'no running event loop', lambda: c.send(None))
`)
}

func TestAsyncFuncIsCoroutineFunction(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
import inspect, pickle, warnings, gc, types

f = host.echo
assert type(f) is types.FunctionType
assert inspect.iscoroutinefunction(f) and asyncio.iscoroutinefunction(f)
assert (f.__name__, f.__qualname__, f.__module__) == ('echo', 'echo', 'host')
assert f.__doc__ == 'echo(...)\n\nHost function implemented in Go.', f.__doc__
assert repr(f).startswith('<function echo at 0x'), repr(f)
assert pickle.loads(pickle.dumps(f)) is f
assert str(inspect.signature(f)) == '(*args, **kwargs)'
c = f(1)
assert inspect.iscoroutine(c) and c.__qualname__ == 'echo' and c.cr_code.co_name == 'echo'
assert repr(c).startswith('<coroutine object echo at 0x'), repr(c)
c.close()

with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    f(1)
    del c
    gc.collect()
assert [str(x.message) for x in w] == ["coroutine 'echo' was never awaited"], w
`)
}

// TestAsyncFuncImports checks that a host module with coroutine functions
// imports neither asyncio nor the module that they are made in.
func TestAsyncFuncImports(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	if err := k.Exec(context.Background(), `
import sys
before = set(sys.modules)
import host
new = set(sys.modules) - before
assert new == {'host'}, new
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
}

func TestAsyncFuncTraceback(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
import traceback, io

async def user():
    await host.fail()    # the user's line

try:
    asyncio.run(user())
except RuntimeError as e:
    names = [f.name for f in traceback.extract_tb(e.__traceback__)]
    assert names[-2:] == ['user', 'fail'], names
    text = ''.join(traceback.format_exception(e))
    assert 'in user' in text and text.endswith('RuntimeError: the work failed\n'), text

async def main():
    t = asyncio.create_task(host.wait(1))
    await asyncio.sleep(0)
    out = io.StringIO()
    t.print_stack(file=out)
    assert 'in wait' in out.getvalue(), out.getvalue()
    host.release(1)
    assert await t == 1

asyncio.run(main())
`)
}

func TestAsyncFuncWithAsyncio(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
import contextvars

async def main():
    # Other tasks run while the work does.
    order = []
    async def other():
        order.append('other')
        host.release(1)
    task = asyncio.create_task(other())
    order.append(await host.wait(1))
    assert order == ['other', 1], order
    await task

    # In the order of the calls, whatever the order of the ends.
    tasks = {n: asyncio.create_task(host.wait(n)) for n in (11, 12, 13)}
    gathered = asyncio.gather(*tasks.values())
    for n in 12, 13, 11:
        assert not tasks[n].done() and not gathered.done()
        host.release(n)
        assert await tasks[n] == n
    assert await gathered == [11, 12, 13]
    r = await asyncio.gather(host.fail(), host.echo(1), return_exceptions=True)
    assert isinstance(r[0], RuntimeError) and r[1] == 1

    async with asyncio.TaskGroup() as tg:
        a, b = tg.create_task(host.echo(1)), tg.create_task(host.echo(2), name='b')
    assert (a.result(), b.result()) == (1, 2)

    try:
        async with asyncio.TaskGroup() as tg:
            slow = tg.create_task(host.wait(2))
            tg.create_task(host.fail())
    except* RuntimeError as e:
        assert [str(x) for x in e.exceptions] == ['the work failed']
    assert slow.cancelled()

    try:
        await asyncio.wait_for(host.wait(3), 0.01)
    except TimeoutError:
        pass
    else:
        raise AssertionError('no TimeoutError')
    try:
        async with asyncio.timeout(0.01):
            await host.wait(4)
    except TimeoutError:
        pass
    else:
        raise AssertionError('no TimeoutError')

    # shield keeps the call.
    task = asyncio.create_task(host.wait(5))
    outer = asyncio.shield(task)
    await asyncio.sleep(0)
    outer.cancel()
    host.release(5)
    assert await task == 5

    async for x in many():
        pass

    # The first call ends only when the result of the second is there.
    done = []
    for f in asyncio.as_completed([host.wait(6), host.echo('early')]):
        done.append(await f)
        if len(done) == 1:
            host.release(6)
    assert done == ['early', 6], done

async def many():
    for i in range(3):
        yield await host.echo(i)

asyncio.run(main())

async def eager():
    loop = asyncio.get_running_loop()
    loop.set_task_factory(asyncio.eager_task_factory)
    t = asyncio.create_task(host.echo('eager'))
    assert await t == 'eager'
    t = asyncio.create_task(host.pair(1))
    assert t.done() and isinstance(t.exception(), TypeError)

asyncio.run(eager())
`)
	k.mu.Lock() // a work that was cancelled can begin now
	k.gates = make(map[int64]chan struct{})
	k.mu.Unlock()
	k.exec(t, `asyncio.run(main(), debug=True)`)
}

// TestAsyncFuncManyAtOnce checks 1,000 calls at once whose works end in any
// order, while other tasks run.
func TestAsyncFuncManyAtOnce(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
import random

async def main():
    turns = 0
    async def other():
        nonlocal turns
        while True:
            turns += 1
            await asyncio.sleep(0)
    task = asyncio.create_task(other())
    async def one(i):
        assert await host.sleep(random.randrange(20), i) == i
        assert await host.echo([i]) == [i]
        return i
    assert await asyncio.gather(*[one(i) for i in range(1000)]) == list(range(1000))
    assert turns > 1
    task.cancel()

asyncio.run(main())
`)
}

func TestAsyncFuncCancel(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
async def main():
    # Before the first step: there is no work.
    task = asyncio.create_task(host.wait(1))
    task.cancel()
    try:
        await task
    except asyncio.CancelledError:
        pass
    assert host.counts() == (0, 0, 0), host.counts()

    # While it runs.
    task = asyncio.create_task(host.wait(1))
    await until(lambda: host.counts()[0] == 1)
    task.cancel('why')
    try:
        await task
    except asyncio.CancelledError as e:
        assert e.args == ('why',)
    await until(lambda: host.counts()[1] == 1)
    assert host.counts() == (1, 1, 1), host.counts()

    # A work that does not look at its context: the await ends at once.
    task = asyncio.create_task(host.stubborn(2))
    await until(lambda: host.counts()[0] == 2)
    task.cancel()
    try:
        await task
    except asyncio.CancelledError:
        pass
    assert host.counts() == (2, 1, 1), host.counts()
    host.release(2)

    # A coroutine that is closed.
    c = host.wait(3)
    f = c.send(None)
    c.close()
    await until(lambda: host.counts()[1] == 3)
    assert host.counts() == (3, 3, 2), host.counts()
    assert not f.done()

    # After the end.
    task = asyncio.create_task(host.echo(1))
    await asyncio.wait([task])
    assert not task.cancel() and await task == 1

asyncio.run(main())
`)
}

func TestAsyncFuncContext(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), asyncKey{}, "of the run"))
	defer cancel()
	if err := k.Exec(ctx, asyncTestImports+`
assert asyncio.run(host.value()) == 'of the run'
assert host.syncvalue() == 'of the run []'
assert host.syncvalue('a', 'b') == 'of the run [a b]'
raises(TypeError, 'syncone() takes 1 arguments (0 given)', host.syncone)
raises(TypeError, 'syncone() takes 1 arguments (2 given)', host.syncone, 1, 2)
assert host.syncone(3) == 3
asyncio.run(host.context())
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
	// The call has its result, and nobody waits any more.
	if err := (<-k.contexts).Err(); err != context.Canceled {
		t.Errorf("the context after the call: %v", err)
	}

	// The end of the Run's context is that of the works.
	done := make(chan error, 1)
	go func() {
		done <- k.Exec(ctx, asyncTestImports+`asyncio.run(host.wait(1))`)
	}()
	waitFor(t, "begin of the work", func() bool { return k.begun.Load() == 1 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Exec: %v", err)
	}
	waitFor(t, "end of the work", func() bool { return k.returned.Load() == 1 })
	if k.cancelled.Load() != 1 {
		t.Error("the context of the work is not done")
	}
}

// waitFor waits until ok returns true. The minute only ends a test that would
// hang.
func waitFor(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

// TestAsyncFuncLoops checks a loop that goes on in a later Run, whose works then
// outlive the first, and loops in several threads.
func TestAsyncFuncLoops(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
loop = asyncio.new_event_loop()
task = loop.create_task(host.wait(1))
loop.run_until_complete(until(lambda: host.counts()[0] == 1))
assert not task.done()
`)
	k.exec(t, `
host.release(1)
assert loop.run_until_complete(task) == 1
loop.close()

import threading
def run(i):
    async def main():
        for j in range(20):
            assert await asyncio.gather(*[host.sleep(j % 3, (i, j, n)) for n in range(5)]) == [[i, j, n] for n in range(5)]
        results.append(i)
    asyncio.run(main())
results = []
threads = [threading.Thread(target=run, args=(i,)) for i in range(8)]
for t in threads: t.start()
for t in threads: t.join()
assert sorted(results) == list(range(8)), results
`)
}

func TestAsyncFuncInterpretersInParallel(t *testing.T) {
	var wg sync.WaitGroup
	for range 4 {
		k := newAsyncTestKit(t, nil)
		wg.Go(func() {
			if err := k.Exec(context.Background(), asyncTestImports+`
async def main():
    for i in range(20):
        assert await asyncio.gather(*[host.sleep(n % 3, n) for n in range(50)]) == list(range(50))
asyncio.run(main())
`); err != nil {
				t.Error(err, asyncTraceback(err))
			}
		})
	}
	wg.Wait()
}

func TestAsyncFuncMisuse(t *testing.T) {
	start := func(t *Thread, args Args) (AsyncWork, error) { return nil, nil }
	assertPanics(t, "empty name", func() { AsyncFunc("", start) })
	assertPanics(t, "nil start", func() { AsyncFunc("f", nil) })
	assertPanics(t, "no function", func() { AsyncFuncOf("f", 1) })
	assertPanics(t, "nil", func() { AsyncFuncOf("f", nil) })
	assertPanics(t, "nil function", func() { AsyncFuncOf("f", (func())(nil)) })
	assertPanics(t, "error first", func() { AsyncFuncOf("f", func() (error, int) { return nil, 0 }) })
	type node struct {
		Next *node
		Objs map[string][]Object
	}
	assertPanics(t, "Object", func() { AsyncFuncOf("f", func(Object) {}) })
	assertPanics(t, "variadic Object", func() { AsyncFuncOf("f", func(context.Context, ...Object) {}) })
	assertPanics(t, "Object in a struct", func() { AsyncFuncOf("f", func(node) {}) })
	defer func() {
		if s := fmt.Sprint(recover()); !strings.Contains(s, "could not use without the GIL") {
			t.Errorf("the panic for an Object: %s", s)
		}
	}()
	AsyncFuncOf("f", func(int, []Object) {})
}
