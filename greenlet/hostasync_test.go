//go:build darwin || linux

package greenlet_test

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/greenlet"
	"github.com/i2y/orochi/stdlib"
)

// TestAsyncFuncInGreenlet: code without async in a greenlet waits for an
// asynchronous function of the host, whose coroutine it gives to its parent, the
// task, as SQLAlchemy does; several of them at once, one of which is cancelled.
// The panic of a work goes on out of a greenlet too.
func TestAsyncFuncInGreenlet(t *testing.T) {
	ended := make(chan error, 1)
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, Modules: []*orochi.Module{
		orochi.NewModule("host", orochi.Members{
			"double": orochi.AsyncFuncOf("double", func(n int) int { return 2 * n }),
			"forever": orochi.AsyncFuncOf("forever", func(ctx context.Context) {
				<-ctx.Done()
				ended <- ctx.Err()
			}),
			"panics": orochi.AsyncFuncOf("panics", func() { panic(errHost) }),
		}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	const program = `
import asyncio, greenlet, host

def wait(coro):
    return greenlet.getcurrent().parent.switch(coro)

async def spawn(f, *args):
    g = greenlet.greenlet(f)
    x = g.switch(*args)
    while not g.dead:
        try:
            value = await x
        except BaseException as e:
            x = g.throw(e)
        else:
            x = g.switch(value)
    return x

def work(n):
    for i in range(3):
        n = wait(host.double(n))
    return n

def endless():
    try:
        wait(host.forever())
    except asyncio.CancelledError:
        return 'cancelled'
`
	// The first event loop starts Go's goroutine for signals, which stays.
	if err := it.Exec(context.Background(), "import asyncio, host; asyncio.run(host.double(1))"); err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	err = it.Exec(context.Background(), program+`
async def main():
    task = asyncio.create_task(spawn(endless))
    assert await asyncio.gather(*[spawn(work, i) for i in range(20)]) == [8 * i for i in range(20)]
    task.cancel()
    assert await task == 'cancelled'

    # A coroutine that a greenlet drives by hand, and another one goes on with.
    c = host.double(4)
    fut = greenlet.greenlet(lambda: c.send(None)).switch()
    fut._asyncio_future_blocking = False
    await fut
    try:
        greenlet.greenlet(lambda: c.send(None)).switch()
    except StopIteration as e:
        assert e.value == 8
    else:
        raise AssertionError('no end')

asyncio.run(main())
`)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != context.Canceled {
		t.Errorf("the context of the cancelled work: %v", err)
	}
	waitGoroutines(t, before)

	r := func() (r any) {
		defer func() { r = recover() }()
		it.Exec(context.Background(), program+"greenlet.greenlet(lambda: asyncio.run(host.panics())).switch()")
		return nil
	}()
	p, ok := r.(*greenlet.Panic)
	if !ok || !errors.Is(p, errHost) {
		t.Fatalf("the value of the panic is %T: %v", r, r)
	}
	if err := it.Exec(context.Background(), program+"assert asyncio.run(spawn(work, 1)) == 8"); err != nil {
		t.Error(err)
	}
	waitGoroutines(t, before)
}
