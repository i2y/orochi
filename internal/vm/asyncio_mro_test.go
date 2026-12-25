package vm

import "testing"

// TestTaskWithoutTaskInMRO: the mro() of a metaclass takes _asyncio.Task or _asyncio.Future
// out of the MRO of a class while a task of it runs, or has a future of it to report. The
// tasks end, and the loop goes on.
func TestTaskWithoutTaskInMRO(t *testing.T) {
	stdout, stderr, status := runOrochi(`
import asyncio, gc
class Meta(type):
    hides = False
    def mro(cls): return [c for c in super().mro() if not cls.hides or c.__module__ != '_asyncio']
def hide(cls): cls.hides = True; cls.__bases__ = cls.__bases__
class Task(asyncio.Task, metaclass=Meta): pass
class Future(asyncio.Future, metaclass=Meta): pass
ended = []
async def work(name):
    try:
        await asyncio.sleep(0); hide(Task); await asyncio.sleep(0)
        if name == 'raises': raise ValueError
        await asyncio.sleep(1e-6)
    finally: print(name, 'ends'); ended.append(name)
async def main():
    loop = asyncio.get_running_loop(); loop.set_exception_handler(lambda loop, context: None)
    tasks = [Task(work(name), loop=loop) for name in ('returns', 'raises')]; futures = [Future(loop=loop) for i in range(2)]
    futures[0].set_exception(ValueError()); hide(Future)
    while len(ended) < 2: await asyncio.sleep(0)
    del tasks, futures; gc.collect(); await asyncio.sleep(0)
    print([c.__name__ for cls in (Task, Future) for c in cls.__mro__], len(asyncio.all_tasks()))
asyncio.run(main())
`)
	if want := "raises ends\nreturns ends\n['Task', 'object', 'Future', 'object'] 1\n"; stdout != want || stderr != "" || status != 0 {
		t.Errorf("%q, %q, status %d, want %q", stdout, stderr, status, want)
	}
}
