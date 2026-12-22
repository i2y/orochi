package orochi

import (
	"context"
	"sync"
	"testing"
)

// The reports about asynchronous objects that die unfinished are each
// interpreter's: interpreters that make them on several threads, and are
// opened and closed while the others run, get their own ones and no others.
func TestAsyncReportsInterpretersInParallel(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 3 {
				it, err := tryStartTestInterpreter(nil)
				if err != nil {
					t.Errorf("interpreter %d: %v", i, err)
					return
				}
				err = it.Exec(context.Background(), `
import asyncio, collections, gc, threading, warnings
log = []
warnings.simplefilter("always")
warnings.showwarning = lambda message, *args: log.append(str(message))
async def f(): pass
async def waits(fut): await fut
async def fails(): raise ValueError
def drop(loop):
    for i in range(10):
        loop.create_task(waits(loop.create_future()))
        loop.create_task(waits(asyncio.Queue().get()))
        loop.create_task(fails())
        c = f()
        for k in range(3): loop.run_until_complete(asyncio.sleep(0))
        if i == 5: gc.collect()
loops = []
def run():
    loop = asyncio.new_event_loop()
    loops.append(loop)
    loop.set_exception_handler(lambda own, context: log.append((context["message"], own is loop)))
    drop(loop)
threads = [threading.Thread(target=run) for i in range(3)]
for t in threads: t.start()
for t in threads: t.join()
gc.collect(); gc.collect()
got = sorted(collections.Counter(log).items(), key=repr)
want = sorted({("Task was destroyed but it is pending!", True): 60, ("Task exception was never retrieved", True): 30,
    "coroutine 'f' was never awaited": 30}.items(), key=repr)
assert got == want, got
log.clear()
def left():
    # Left for Close.
    loop = loops[0]
    global c, t
    c, t = f(), loop.create_task(waits(loop.create_future()))
    loop.run_until_complete(asyncio.sleep(0))
warnings.simplefilter("ignore")
for loop in loops: loop.set_exception_handler(lambda own, context: None)
left()
for loop in loops: loop.close()
`)
				if err != nil {
					t.Errorf("interpreter %d: %v", i, err)
				}
				if err := it.Close(); err != nil {
					t.Errorf("Close of interpreter %d: %v", i, err)
				}
			}
		}()
	}
	wg.Wait()
}
