//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// asyncParts finds the objects behind the coroutine functions, which a program
// can reach: new(args, kwargs), which makes the awaitable of a call, and the
// drain() of a loop, with the descriptor that the loop watches for it. A byte
// comes there when a work has returned, and is there until the next drain(), so
// rung(fd) waits for the return itself.
const asyncParts = `
import select, sys, threading, time

def maker(f):
    return dict(zip(f.__code__.co_freevars, f.__closure__))['new'].cell_contents

def port(loop=None):
    for key in (loop or asyncio.get_running_loop())._selector.get_map().values():
        callback = key.data[0]._callback
        if getattr(callback, '__name__', '') == 'drain':
            return key.fd, callback
    raise AssertionError('no port')

def rung(fd):
    assert select.select([fd], [], [], 60)[0], 'no work returns'
`

// TestAsyncFuncPartsMisused uses the objects behind a coroutine function in ways
// that the coroutine does not.
func TestAsyncFuncPartsMisused(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, asyncParts+`
echo, wait = maker(host.echo), maker(host.wait)
for args in (), (1,), ((), {}, 1), ([], {}), ((), []), (1, 2):
    raises(TypeError, 'new() takes', echo, *args)
raises(TypeError, 'cannot create', type(echo((), {})))

c = echo((1,), {})
raises(RuntimeError, 'no running event loop', c.send, None)
for step in lambda: c.send(None), lambda: next(c), lambda: c.send(1):
    raises(RuntimeError, 'cannot reuse', step)
assert c.close() is None and c.close() is None
raises(KeyError, 'mine', c.throw, KeyError('mine'))
raises(TypeError, 'exceptions must be', c.throw, 1)
raises(TypeError, 'throw expected at least 1', c.throw)
c = echo((1,), {})
raises(KeyError, 'mine', c.throw, KeyError, 'mine')
raises(RuntimeError, 'cannot reuse', next, c)
c = echo((1,), {})
c.close()
raises(RuntimeError, 'cannot reuse', next, c)

async def main():
    # A step before the work has returned: the call is over.
    c = wait((1,), {})
    fut = c.send(None)
    assert type(fut) is asyncio.Future and not fut.done()
    raises(RuntimeError, "await wasn't used with future", c.send, None)
    raises(RuntimeError, 'cannot reuse', c.send, None)
    await until(lambda: host.counts() == (1, 1, 1))

    # The steps of a call, one by one.
    c = wait((2,), {})
    fut = next(c)
    host.release(2)
    fut._asyncio_future_blocking = False
    await fut
    assert raises(StopIteration, '2', next, c).value == 2
    raises(RuntimeError, 'cannot reuse', next, c)

    # A future that somebody else sets: while the work runs, when it has returned
    # and the loop does not know it yet, and at any moment.
    fd, drain = port()
    for set, outcome in [
        (lambda f: f.set_result('theirs'), None),
        (lambda f: f.set_exception(KeyError('theirs')), KeyError),
        (lambda f: f.cancel(), asyncio.CancelledError),
    ]:
        for moment in 'running', 'returned', 'any':
            c = wait((3,), {}) if moment == 'running' else echo((3,), {})
            fut = next(c)
            if moment == 'returned':
                rung(fd)
            set(fut)
            try:
                next(c)
            except StopIteration as e:
                assert e.value == 3 and outcome is None and moment != 'running'
            except RuntimeError as e:
                assert 'is done, but not the work' in str(e) and outcome is None and moment != 'returned', e
            except (KeyError, asyncio.CancelledError) as e:
                assert type(e) is outcome
            else:
                raise AssertionError('the call waits on')
            # In the first turn the loop finds the byte, and at the end of the
            # second it has called drain(), for a work whose call has gone.
            await asyncio.sleep(0)
            await asyncio.sleep(0)
    c = host.wait(4)
    fut = c.send(None)
    fut.set_result('theirs')
    raises(RuntimeError, 'is done, but not the work', c.send, None)

    # A call that its own start uses.
    calls = []
    def use():
        for f in lambda: calls[0].send(None), lambda: calls[0].close(), lambda: calls[0].throw(KeyError()):
            raises(RuntimeError, 'already executing', f)
        raise LookupError('used')
    calls.append(maker(host.starterror)((use,), {}))
    raises(LookupError, 'used', next, calls[0])

    # drain() by the program.
    for i in range(3):
        drain()
    raises(TypeError, 'takes no arguments', drain, 1)
    tasks = [asyncio.create_task(host.echo(i)) for i in range(10)]
    await asyncio.sleep(0)
    rung(fd)
    drain()
    assert any(t._fut_waiter.done() for t in tasks)
    drain()
    assert await asyncio.gather(*tasks) == list(range(10))
    errors = []
    def other():
        try:
            drain()
        except RuntimeError as e:
            errors.append(str(e))
    th = threading.Thread(target=other)
    th.start()
    th.join()
    assert len(errors) == 1 and 'its thread' in errors[0], errors
    return drain

drain = asyncio.run(main())
raises(RuntimeError, 'its thread', drain)
async def other():
    raises(RuntimeError, 'its thread', drain)
    return await host.echo(1)
assert asyncio.run(other()) == 1
`)
}

// TestAsyncFuncDescriptors checks that Python code can do nothing with the
// descriptors of a port but wait for them, with and without a sandbox.
func TestAsyncFuncDescriptors(t *testing.T) {
	for name, configure := range map[string]func(*Options){
		"plain":   nil,
		"sandbox": func(o *Options) { o.Sandbox = &Sandbox{Read: []string{testLib(t)}} },
	} {
		t.Run(name, func(t *testing.T) {
			k := newAsyncTestKit(t, configure)
			k.exec(t, asyncParts+`
import os, select, selectors, socket, errno

def bad(f, *args):
    try:
        f(*args)
    except OSError as e:
        assert e.errno == errno.EBADF, e
    else:
        raise AssertionError(f'{f} worked')

async def main():
    await host.echo(1)
    fd, drain = port()
    r, w = os.pipe()
    for n in fd, fd + 1:
        bad(os.close, n)
        bad(os.read, n, 1)
        bad(os.write, n, b'x')
        bad(os.dup, n)
        bad(os.dup2, r, n)
        bad(os.fstat, n)
        bad(os.set_inheritable, n, True)
        bad(socket.close, n)
        bad(open, n, 'rb')
    os.closerange(fd - 1, fd + 100)
    os.closerange(fd, fd + 1)
    assert await host.echo(2) == 2

    # It can be waited for, but not the write end.
    assert select.select([fd], [], [], 0) == ([], [], [])
    if hasattr(select, 'poll'):
        p = select.poll()
        p.register(fd, select.POLLIN)
        assert p.poll(0) == [], p.poll(0)
    for kind in selectors.SelectSelector, selectors.DefaultSelector:
        with kind() as s:
            s.register(fd, selectors.EVENT_READ)
            assert s.select(0) == []
            s.unregister(fd)
    assert await host.echo(3) == 3
    os.close(r)
    os.close(w)

asyncio.run(main())

# Each kind of selector as that of a loop.
for kind in selectors.SelectSelector, getattr(selectors, 'PollSelector', None), getattr(selectors, 'KqueueSelector', None), getattr(selectors, 'EpollSelector', None):
    if kind:
        with asyncio.Runner(loop_factory=lambda: asyncio.SelectorEventLoop(kind())) as runner:
            assert runner.run(host.sleep(1, 'x')) == 'x'
            assert runner.run(host.echo('y')) == 'y'
`)
		})
	}
}

// TestAsyncFuncStrangeLoops awaits in event loops that are none, or that do not
// do what those of asyncio do.
func TestAsyncFuncStrangeLoops(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, asyncParts+`
def step(loop, f=host.echo, *args):
    c = f(*(args or (1,)))
    before = asyncio._get_running_loop()
    asyncio._set_running_loop(loop)
    try:
        return c.send(None)
    finally:
        asyncio._set_running_loop(before)
        c.close()

for loop in 1, 1.5, 'loop', [], object, object(), Exception(), ...:
    raises(TypeError, 'the running event loop is a', step, loop)

class Loop: pass
raises(TypeError, "the running event loop is a 'type' object", step, Loop)
raises(AttributeError, 'add_reader', step, Loop())
raises(NotImplementedError, '', step, asyncio.AbstractEventLoop())

class Loop:
    future = 5
    closed = False
    def add_reader(self, fd, callback): self.fd, self.callback = fd, callback
    def create_future(self): return self.future
    def is_closed(self): return self.closed
for future in 5, None, 'x', object(), []:
    loop = Loop()
    loop.future = future
    raises(TypeError, "can't be awaited", step, loop)

# Futures of Python code.
class Future:
    is_done = False
    def done(self): return self.is_done
    def set_result(self, value): self.is_done = True
    def __await__(self):
        got = 'first'
        while not self.is_done:
            try:
                got = yield got
            except KeyError:
                got = 'caught'
            except LookupError:
                return
class BadDone(Future):
    def done(self): raise ValueError('bad')
class BadSet(Future):
    def set_result(self, value): raise ValueError('bad')
class BadBool(Future):
    def done(self): return self
    def __bool__(self): raise ValueError('bad')

unraisable = []
sys.unraisablehook = lambda u: unraisable.append((type(u.exc_value), u.err_msg))
for kind in Future, BadDone, BadSet, BadBool:
    loop = Loop()
    loop.future = kind()
    asyncio._set_running_loop(loop)
    c = maker(host.echo)((1,), {})
    assert c.send(None) == 'first'
    assert c.send(2) == 2
    assert next(c) is None
    assert c.throw(KeyError()) == 'caught'
    rung(loop.fd)
    loop.callback()
    loop.callback()
    if kind is Future:
        assert unraisable == []
        assert raises(StopIteration, '1', next, c).value == 1
    else:
        assert unraisable == [(ValueError, 'Exception ignored in the wakeup of host function echo')], unraisable
        unraisable.clear()
        # The iterator ends without the future: the work has returned.
        assert raises(StopIteration, '1', c.throw, LookupError()).value == 1

    loop.future = kind()
    c = maker(host.wait)((50,), {})
    c.send(None)
    raises(RuntimeError, 'is done, but not the work', c.throw, LookupError())
    loop.future = kind()
    c = maker(host.wait)((50,), {})
    c.send(None)
    c.close()
    raises(RuntimeError, 'cannot reuse', next, c)
    loop.future = kind()
    c = maker(host.wait)((50,), {})
    c.send(None)
    raises(OSError, 'mine', c.throw, OSError('mine'))
    asyncio._set_running_loop(None)
wait_until(lambda: host.counts()[1] == 12)

# An iterator without throw() and close().
class Bare:
    def __await__(self): return iter([1, 2, 3])
loop = Loop()
loop.future = Bare()
for f in lambda: c.close(), lambda: raises(OSError, 'mine', c.throw, OSError('mine')), lambda: raises(TypeError, '', c.throw, 5):
    asyncio._set_running_loop(loop)
    c = maker(host.wait)((50,), {})
    assert next(c) == 1
    f()
    raises(RuntimeError, 'cannot reuse', next, c)
    asyncio._set_running_loop(None)
del loop, c

class Bad(Exception): pass
def bad(*args): raise Bad('mine')
class Loop2(Loop): create_future = bad
raises(Bad, 'mine', step, Loop2())
class Loop2(Loop): add_reader = bad
loop = Loop2()
raises(Bad, 'mine', step, loop)
raises(Bad, 'mine', step, loop)
# A loop whose is_closed() raises keeps its port. The next one is made all
# the same.
class Loop2(Loop): is_closed = bad
raises(TypeError, '', step, Loop2())
assert asyncio.run(host.echo(1)) == 1
class Loop3(Loop):
    def is_closed(self): raise KeyboardInterrupt
loop3 = Loop3()
raises(TypeError, '', step, loop3)
raises(KeyboardInterrupt, '', lambda: asyncio.run(host.echo(1)))
del loop3
Loop3.is_closed = Loop.is_closed
assert asyncio.run(host.echo(1)) == 1

# A loop that is closed.
loop = asyncio.new_event_loop()
loop.close()
raises(RuntimeError, 'Event loop is closed', step, loop)

# is_closed() that awaits a function of the host.
class Loop4(Loop):
    def is_closed(self):
        try:
            step(Loop())
        except TypeError:
            pass
        return False
loop4 = Loop4()
raises(TypeError, '', step, loop4)
assert asyncio.run(host.echo(1)) == 1
Loop4.is_closed = Loop.is_closed
`)
}

func TestAsyncFuncDeepRecursion(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
import sys

async def main():
    failed = worked = 0
    def deep(n):
        nonlocal failed, worked
        c = host.echo(1)
        try:
            f = c.send(None)
        except RecursionError:
            failed += 1
        else:
            worked += 1
        c.close()
        deep(n + 1)
    try:
        deep(0)
    except RecursionError:
        pass
    assert worked
    assert await host.echo(1) == 1

    async def down(n):
        return await host.echo(n) if n == 0 else await down(n - 1)
    assert await down(500) == 0
    try:
        await down(100000)
    except RecursionError:
        pass

asyncio.run(main())
`)
}

// TestAsyncFuncInterrupted ends a Run at any moment, by its context, in the first
// 30 works that begin and at random times, and by a budget of steps, while calls
// begin, run, end and are cancelled. The loop goes on in the next Run, or a new
// one works.
func TestAsyncFuncInterrupted(t *testing.T) {
	k := newAsyncTestKit(t, func(o *Options) { o.CancelGrace = 5 * time.Millisecond })
	k.exec(t, `
async def one(i):
    try:
        await host.sleep(i % 3, i)
        await asyncio.wait_for(host.echo(i), 3600)
        try:
            async with asyncio.timeout(0.001 * (i % 2)):
                await host.sleep(1, i)
        except TimeoutError:
            pass
    finally:
        await host.echo('last')

async def main():
    await asyncio.gather(*[one(i) for i in range(10)])
`)
	const program = `
asyncio.run(main())
`
	rounds := 150
	if testing.Short() {
		rounds = 30
	}
	// The program starts 40 works. The timeouts cut at most 10 of them off, for
	// which it does not wait, so that it is not over when the 30th begins.
	for n := range int64(30) {
		ctx := newEndableContext()
		var works atomic.Int64
		k.called.Store(new(func() {
			if works.Add(1) == n+1 {
				ctx.end(context.DeadlineExceeded)
			}
		}))
		if err := k.Exec(ctx, program); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("the context ends in work %d: %v %s", n+1, err, asyncTraceback(err))
		}
	}
	k.called.Store(nil)
	for i := range rounds * 4 / 5 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(rand.IntN(8000))*time.Microsecond)
		err := k.Exec(ctx, program)
		cancel()
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("round %d: %v %s", i, err, asyncTraceback(err))
		}
	}
	for i := range rounds {
		err := k.Run(context.Background(), func(t *Thread) error {
			t.SetMaxSteps(int64(1 + i*7))
			return t.Exec(program)
		})
		if err != nil && !errors.Is(err, ErrMaxSteps) {
			t.Fatalf("budget %d: %v %s", 1+i*7, err, asyncTraceback(err))
		}
	}
	k.exec(t, program)
}

// TestAsyncFuncCancelledAtTheEnd cancels awaits at each moment around the end of
// their works, and checks that each has one outcome.
func TestAsyncFuncCancelledAtTheEnd(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, asyncParts+`
import random

async def main():
    got = cancelled = 0
    moments = ['any'] * 300 + ['running', 'returned', 'told', 'over'] * 25
    random.shuffle(moments)
    for i, moment in enumerate(moments):
        gates = range(10 * i, 10 * i + 10)
        tasks = [asyncio.create_task(host.wait(n)) for n in gates]
        await asyncio.sleep(0)    # each task has started its work
        if moment != 'running':
            for n in gates:
                host.release(n)
                if moment == 'any':
                    for turn in range(random.randrange(3)):
                        await asyncio.sleep(0)
        if moment in ('returned', 'told'):
            fd, drain = port()
            rung(fd)
            if moment == 'told':    # the futures are done, but no task has gone on
                drain()
                assert any(t._fut_waiter.done() for t in tasks)
        elif moment == 'over':
            await asyncio.wait(tasks)
        asked = [t.cancel() for t in tasks]
        assert moment == 'any' or asked == [moment != 'over'] * 10, (moment, asked)
        await asyncio.wait(tasks)
        assert moment == 'any' or [t.cancelled() for t in tasks] == asked, moment
        for n, t, a in zip(gates, tasks, asked):
            assert t.done()
            if t.cancelled():
                assert a
                cancelled += 1
            else:
                assert t.result() == n
                got += 1
    assert got + cancelled == 4000

asyncio.run(main())
`)
	if s := k.stderr.String(); s != "" {
		t.Errorf("stderr: %s", s)
	}
}

// TestAsyncFuncSubinterpreter awaits in a subinterpreter, whose works end with it,
// and not with another interpreter.
func TestAsyncFuncSubinterpreter(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, `
import _interpreters
program = '''
import asyncio, host
async def main():
    assert await asyncio.gather(*[host.sleep(n % 3, n) for n in range(20)]) == list(range(20))
asyncio.run(main())
loop = asyncio.new_event_loop()
task = loop.create_task(host.wait(77))
async def begun():
    while host.counts()[0] == 0:
        await asyncio.sleep(0)
loop.run_until_complete(begun())
'''
asyncio.run(host.echo(1))
i = _interpreters.create('legacy')
failed = _interpreters.exec(i, program)
assert failed is None, failed
assert host.counts() == (1, 0, 0), host.counts()
_interpreters.destroy(i)
wait_until(lambda: host.counts()[1] == 1)
assert host.counts() == (1, 1, 1), host.counts()
assert asyncio.run(host.echo(1)) == 1
`)
}

// asyncPanicError is an error that a work panics with.
type asyncPanicError struct{ n int }

func (e asyncPanicError) Error() string { return fmt.Sprintf("panic number %d", e.n) }

// explode is a function that the stack of a panic shows.
//
//go:noinline
func explodeInTest(x any) { panic(x) }

func TestAsyncFuncPanics(t *testing.T) {
	k := &asyncTestKit{}
	module := NewModule("host", Members{
		"explode": AsyncFuncOf("explode", func() { explodeInTest(asyncPanicError{7}) }),
		"text":    AsyncFuncOf("text", func() { explodeInTest("some text") }),
		"result": AsyncFunc("result", func(t *Thread, args Args) (AsyncWork, error) {
			return func(ctx context.Context) (any, error) {
				return AsyncResult(func(t *Thread) (Object, error) { explodeInTest(asyncPanicError{8}); return None, nil }), nil
			}, nil
		}),
		"thread": AsyncFunc("thread", func(t *Thread, args Args) (AsyncWork, error) {
			return func(ctx context.Context) (any, error) { t.NewInt(1); return nil, nil }, nil
		}),
		"echo": AsyncFuncOf("echo", func(x any) any { return x }),
	})
	k.testInterpreter = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k.testInterpreter)
	for _, test := range []struct {
		call string
		n    int
		text string
	}{
		{"explode", 7, "explodeInTest"},
		{"text", 0, "some text"},
		{"result", 8, "panic number 8"},
		{"thread", 0, "an AsyncWork has no Thread"},
	} {
		func() {
			defer func() {
				r := recover()
				if r == nil {
					t.Errorf("%s: no panic", test.call)
					return
				}
				err, _ := r.(error)
				if err == nil || !strings.Contains(err.Error(), test.text) {
					t.Errorf("%s: panic with %T %v", test.call, r, r)
				}
				var e asyncPanicError
				if errors.As(err, &e) != (test.n != 0) || e.n != test.n {
					t.Errorf("%s: the panic does not unwrap to that of the work: %v", test.call, err)
				}
			}()
			err := k.Exec(context.Background(), asyncTestImports+"asyncio.run(host."+test.call+"())")
			t.Errorf("%s: Exec returned %v", test.call, err)
		}()
		// The interpreter goes on.
		k.exec(t, "assert asyncio.run(host.echo(1)) == 1")
	}
	if s := k.stderr.String(); s != "" {
		t.Errorf("stderr: %s", s)
	}
}

// TestAsyncFuncClose closes an interpreter whose works run, one that looks at its
// context and one that does not. What that returns later is dropped. A third has
// returned, but its event loop has not come to that.
func TestAsyncFuncClose(t *testing.T) {
	k := &asyncTestKit{gates: make(map[int64]chan struct{}), contexts: make(chan context.Context, 10)}
	k.testInterpreter = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{k.module()} })
	k.exec(t, asyncParts+`
import atexit
loop = asyncio.new_event_loop()
tasks = [loop.create_task(host.wait(1)), loop.create_task(host.stubborn(2))]
loop.run_until_complete(until(lambda: host.counts()[0] == 2))
tasks.append(loop.create_task(host.context()))
loop.call_soon(loop.stop)
loop.run_forever()    # one turn: the task has started its work
rung(port(loop)[0])
# The functions of atexit can still await.
atexit.register(lambda: print(host.counts(), asyncio.run(host.echo('at exit'))))
`)
	returned := <-k.contexts
	if err := returned.Err(); err != nil {
		t.Errorf("the context of a work whose result nobody has taken: %v", err)
	}
	closeTestInterpreter(t, k.testInterpreter)
	if got := k.stdout.String(); got != "(2, 0, 0) at exit\n" {
		t.Errorf("stdout: %q, stderr: %s", got, k.stderr.String())
	}
	waitFor(t, "end of the work that looks at its context", func() bool { return k.returned.Load() == 1 })
	if k.cancelled.Load() != 1 {
		t.Error("the context of the work was not done")
	}
	if err := returned.Err(); err != context.Canceled {
		t.Errorf("the context of a work that had returned: %v", err)
	}
	close(k.gate(2))
	waitFor(t, "end of the other work", func() bool { return k.returned.Load() == 2 })
}

// TestAsyncFuncLeavesNothing checks that no goroutine and no descriptor stays
// after many event loops, some of which are dropped with calls in progress and
// some closed so.
func TestAsyncFuncLeavesNothing(t *testing.T) {
	count := func() (goroutines, fds int) { return runtime.NumGoroutine(), openFDs() }
	k := newAsyncTestKit(t, nil)
	k.exec(t, "asyncio.run(host.echo(1))")
	goroutines, fds := count()
	k.exec(t, `
for i in range(300):
    asyncio.run(host.echo(i))
`)
	// The port of the last loop stays until there is another one.
	if _, n := count(); n > fds+2 {
		t.Errorf("%d descriptors after many loops, %d before", n, fds)
	}
	k.exec(t, `
import gc
for i in range(20):
    loop = asyncio.new_event_loop()
    tasks = [loop.create_task(host.wait(1)) for j in range(5)]
    loop.run_until_complete(asyncio.sleep(0))
    for t in tasks:
        t._log_destroy_pending = False
    loop.close()
del loop, t, tasks
gc.collect()
`)
	waitFor(t, "end of the works, their goroutines and the descriptors", func() bool {
		runtime.GC()
		g, n := count()
		return k.returned.Load() == 100 && g <= goroutines && n <= fds
	})
}

// TestAsyncFuncResultLeft: the context of a work that has returned is done when
// its event loop ends before the await goes on, so that the work can close what
// its result refers to.
func TestAsyncFuncResultLeft(t *testing.T) {
	var open atomic.Int64
	found := make(chan struct{})
	rows := AsyncFunc("rows", func(t *Thread, args Args) (AsyncWork, error) {
		return func(ctx context.Context) (any, error) {
			<-found // the loop does not run any more
			open.Add(1)
			stop := context.AfterFunc(ctx, func() { open.Add(-1) })
			return AsyncResult(func(t *Thread) (Object, error) {
				if stop() { // Python code has the rows from here on
					open.Add(-1)
				}
				return None, nil
			}), nil
		}, nil
	})
	k := newAsyncTestKit(t, func(o *Options) {
		o.Modules = append(o.Modules, NewModule("db", Members{
			"rows": rows, "find": FuncOf("find", func() { found <- struct{}{} }), "open": FuncOf("open", open.Load),
		}))
	})
	k.exec(t, asyncParts+`
import db
for turns in range(3):
    loop = asyncio.new_event_loop()
    task = loop.create_task(db.rows())
    task._log_destroy_pending = False
    loop.run_until_complete(asyncio.sleep(0))
    db.find()
    rung(port(loop)[0])
    assert db.open() == 1
    for i in range(turns):    # it takes the work, and then the task goes on
        loop.call_soon(loop.stop)
        loop.run_forever()
    loop.close()
    assert task.done() == (turns == 2), turns
    asyncio.run(host.echo(1))    # finds that the other loop is closed
    wait_until(lambda: not db.open())
`)
}

// TestAsyncFuncMemoryLimit starts more calls than there is memory for. What the
// MemoryError has left of the event loop, the end of the interpreter ends.
func TestAsyncFuncMemoryLimit(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	k.exec(t, "asyncio.run(host.echo(1))")
	goroutines := runtime.NumGoroutine()
	limit := setTestMemoryLimit(t, 128<<20)
	err := k.Exec(context.Background(), asyncTestImports+`
async def main():
    tasks = []
    for i in range(1000):
        tasks += [asyncio.create_task(host.wait(1)) for j in range(1000)]
        await asyncio.sleep(0)
asyncio.run(main())
`)
	SetMemoryLimit(limit + 1<<30)
	// A second MemoryError can keep the event loop from its cleanup: asyncio then
	// raises a RuntimeError. There can be too little memory for a traceback that
	// tells of the first.
	if err == nil || !strings.Contains(err.Error(), "MemoryError") && !strings.Contains(err.Error(), "Cannot close a running event loop") {
		t.Errorf("the error is %v, want a MemoryError\n%s", err, asyncTraceback(err))
	}
	k.exec(t, `
asyncio._set_running_loop(None)
assert asyncio.run(host.echo(1)) == 1
`)
	if err := k.Close(); err != nil {
		t.Error(err)
	}
	waitFor(t, "end of the works", func() bool {
		return k.returned.Load() == k.begun.Load() && runtime.NumGoroutine() <= goroutines
	})
	t.Logf("%d works", k.begun.Load())
	if k.begun.Load() == 0 {
		t.Error("no work began")
	}
}

// TestAsyncioTasksWhileRunsStart asks for the tasks of the loop of another
// thread while Runs begin and end, whose thread states come to the list of the
// interpreter and leave it. It is for the race detector.
func TestAsyncioTasksWhileRunsStart(t *testing.T) {
	k := newAsyncTestKit(t, nil)
	stop, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				ended <- nil
				return
			default:
			}
			if err := k.Run(context.Background(), func(*Thread) error { return nil }); err != nil {
				ended <- err
				return
			}
		}
	}()
	k.exec(t, `
import threading
loop = asyncio.new_event_loop()
async def wait():
    await asyncio.sleep(3600)
async def begin():
    return [asyncio.create_task(wait()) for i in range(3)]
tasks = loop.run_until_complete(begin())
thread = threading.Thread(target=loop.run_forever)
thread.start()
for i in range(500):
    assert asyncio.all_tasks(loop) == set(tasks)
    assert asyncio.current_task(loop) is None
async def end():
    for task in tasks:
        task.cancel()
    await asyncio.wait(tasks)
    loop.stop()
asyncio.run_coroutine_threadsafe(end(), loop)
thread.join()
loop.close()
`)
	close(stop)
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
}
