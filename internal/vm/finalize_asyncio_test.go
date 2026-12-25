package vm

import (
	"math"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"
)

// showWarnings makes the warnings of a program print their message and line.
const showWarnings = `
import gc, sys, warnings
warnings.simplefilter("always")
def showwarning(message, category, filename, lineno, file=None, line=None):
    print("WARNING", category.__name__, message, lineno)
warnings.showwarning = showwarning
`

// TestUnawaitedCoroutineSameAsCPython: a coroutine that is never awaited is
// reported; when a statement makes and drops it, at that statement.
func TestUnawaitedCoroutineSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, showWarnings+`
import functools
async def f(*args, **kwargs): return args
class C:
    async def m(self, x=1): pass
    @staticmethod
    async def s(): pass
    @classmethod
    async def c(cls): pass
    def call(self):
        self.m()
        self.m(x=2)
f()
f(1, 2)
f(a=1)
f(*[1, 2], **{"b": 1})
C().m()
C.s()
C.c()
C().call()
def nested(flag):
    if flag:
        f()
    else:
        print("no")
    for i in range(2):
        f(i)
    while flag:
        f()
        flag = False
    with warnings.catch_warnings():
        f()
    try:
        f()
    finally:
        print("finally")
    f() if not flag else print("yes")
nested(True)
print("dropped later")
x = f(); del x; gc.collect()
functools.partial(f, 1)(); gc.collect()
list(map(f, [1, 2])); gc.collect()
print("held")
held = []
held.append(f(1))
held.extend(map(f, [2, 3]))
held += [f(4)]
d = dict(a=f(5))
y = f(6)
def ret(): return f(7)
z = ret()
gc.collect()
for c in held + [d.pop("a"), y, z]:
    try: c.send(None)
    except StopIteration as e: print(e.value)
del c, y, z; held.clear(); gc.collect()
print("closed")
c = f(); c.close(); del c; gc.collect()
c = f()
try: c.throw(ValueError)
except ValueError: print("thrown")
del c; gc.collect()
print("started after a collection")
c = f(8); gc.collect()
try: c.send(None)
except StopIteration as e: print(e.value)
del c; gc.collect()
`)
}

// TestUnawaitedCoroutineErrorSameAsCPython: a warning that a filter turns
// into an error is unraisable, and the message has the origin of the
// coroutine in debug mode.
func TestUnawaitedCoroutineErrorSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, showWarnings+`
sys.unraisablehook = lambda u: print("UNRAISABLE", type(u.exc_value).__name__, u.exc_value, u.err_msg.split(" at 0x")[0])
async def f(): pass
with warnings.catch_warnings():
    warnings.simplefilter("error")
    f()
    print("after")
sys.set_coroutine_origin_tracking_depth(2)
def make():
    f()
make()
c = f(); del c; gc.collect()
sys.set_coroutine_origin_tracking_depth(0)
# The source of the warning is the coroutine, which can still be awaited.
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter("always")
    f()
c = w[0].source
print(type(c).__name__, c.cr_code.co_name)
w.clear()
try: c.send(None)
except StopIteration: print("awaited")
`)
}

// TestUnawaitedAgenMethodSameAsCPython: the awaitables of an async generator
// that are never awaited are reported.
func TestUnawaitedAgenMethodSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, strings.Replace(showWarnings, "message, lineno", `str(message).split(" at 0x")[0], lineno`, 1)+`
async def gen():
    yield 1
    yield 2
def run(aw):
    try: aw.send(None)
    except StopIteration as e: print("value", e.value)
    except StopAsyncIteration: print("end")
g = gen()
a = g.asend(None); del a; gc.collect()
a = g.__anext__(); del a; gc.collect()
a = g.athrow(ValueError); del a; gc.collect()
a = g.aclose(); del a; gc.collect()
g.asend(None); gc.collect()
print("awaited")
run(g.asend(None))
a = g.__anext__(); gc.collect(); run(a); del a; gc.collect()
a = g.asend(None); a.close(); del a; gc.collect()
async def main():
    async for x in gen(): print(x)
    print(await gen().__anext__())
    print(await anext(gen()))
run(main()); gc.collect()
`)
}

// asyncioReports is the start of the programs that print the reports of
// the event loop's exception handler.
const asyncioReports = showWarnings + `
import asyncio, os, traceback
lib = os.path.dirname(asyncio.__file__)
def show(loop, context):
    thing = context.get("task") or context.get("future")
    print("REPORT", context["message"], sorted(context), type(thing).__name__, thing.done(), thing.cancelled())
    if isinstance(thing, asyncio.Task):
        coro = thing.get_coro()
        print("  ", thing.get_name(), coro.__qualname__, coro.__name__, coro.cr_code.co_name, thing.cancelling())
    exc = context.get("exception")
    if exc is not None:
        print("  ", type(exc).__name__, exc.args, thing._exception is exc)
        print("".join(traceback.format_exception(exc)).replace(lib, "asyncio"))
    if "source_traceback" in context:
        print("  ", [fs.lineno for fs in context["source_traceback"] if fs.filename == "<string>"])
loop = asyncio.new_event_loop()
loop.set_exception_handler(show)
def run(): loop.run_until_complete(asyncio.sleep(0))
async def waits(fut):
    return await fut
async def outer(fut):
    return await waits(fut)
`

// TestPendingTaskDestroyedSameAsCPython: a task that dies before it is done is
// reported, though it is part of a cycle with the future it waits for.
func TestPendingTaskDestroyedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, asyncioReports+`
t = loop.create_task(waits(loop.create_future()), name="a"); run(); del t; gc.collect()
t = loop.create_task(outer(loop.create_future())); t.set_name("b"); run(); del t; gc.collect()
print("changed after a collection")
f = loop.create_future()
t = loop.create_task(waits(f), name="c"); run(); gc.collect(); gc.collect()
t.set_name("renamed"); del t, f; gc.collect()
async def two(f1, f2):
    await f1
    await f2
f = loop.create_future()
t = loop.create_task(two(f, loop.create_future()), name="d"); run(); gc.collect()
f.set_result(1); run(); run(); del t, f; gc.collect()
t = loop.create_task(waits(loop.create_future()), name="e"); run(); gc.collect()
t._log_destroy_pending = False; del t; gc.collect()
print("debug mode")
loop.set_debug(True)
t = loop.create_task(waits(loop.create_future()), name="f"); run(); del t; gc.collect()
loop.set_debug(False)
print("finished and cancelled tasks")
f = loop.create_future()
t = loop.create_task(waits(f), name="g"); run(); gc.collect(); f.set_result(None); run(); run(); print(t.done()); del t, f; gc.collect()
t = loop.create_task(waits(loop.create_future()), name="h"); run(); gc.collect(); t.cancel(); run(); run(); print(t.cancelled()); del t; gc.collect()
print("subclass")
class T(asyncio.Task):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.attr = self
t = T(waits(loop.create_future()), loop=loop, name="i"); run(); del t; gc.collect()
class R(asyncio.Task):
    def __repr__(self): return "<R %s>" % self.missing
try: t = R(5, loop=loop)
except TypeError as e: print(e)
print(len(asyncio.all_tasks(loop)))
print("a step that cannot be scheduled")
async def nothing(): pass
class Loop(asyncio.SelectorEventLoop):
    def call_soon(self, *args, **kwargs): raise ValueError("call_soon")
bad = Loop(); bad.set_exception_handler(show)
c = nothing()
try: bad.create_task(c, name="j")
except ValueError as e: print(e)
c.close(); del c; gc.collect()
print(asyncio.all_tasks(bad))
bad.close(); run(); loop.close()
`)
}

// TestExceptionNeverRetrievedSameAsCPython: a future or task whose exception
// nobody retrieved is reported when it dies, though the exception's
// traceback refers to it.
func TestExceptionNeverRetrievedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, asyncioReports+`
def fut(exc):
    f = loop.create_future(); f.set_exception(exc); run()
fut(ValueError("x", 1)); gc.collect()
fut(KeyError); gc.collect()
fut(OSError(2, "no file", "name")); gc.collect()
fut(SyntaxError("bad", ("file", 1, 2, "text", 1, 3))); gc.collect()
fut(UnicodeDecodeError("utf-8", b"abc", 1, 2, "why")); gc.collect()
fut(ImportError("m", name="n", path="p")); gc.collect()
class E(Exception):
    __slots__ = ("slot",)
    def __init__(self, a, *, b):
        super().__init__(a)
        self.b, self.slot = b, [b]
    def __str__(self): return f"{self.args[0]} {self.b} {self.slot}"
e = E("a", b="b"); e.add_note("a note"); fut(e); del e; gc.collect()
print("tasks")
def level(n):
    if n: level(n - 1)
    else: raise ValueError("deep")
async def fails(): level(2)
async def chained():
    try: level(0)
    except ValueError as e:
        try: raise KeyError("context")
        except KeyError as k: raise RuntimeError("caused") from e
async def context():
    try: level(0)
    except ValueError: [].missing
async def group():
    async with asyncio.TaskGroup() as tg:
        tg.create_task(fails()); tg.create_task(chained())
for co in fails, chained, context, group:
    loop.create_task(co(), name=co.__name__); run(); run(); run(); run(); gc.collect()
print("cycles")
class Service:
    def __init__(self): self.task = loop.create_task(self.run(), name="service")
    async def run(self):
        me = self
        raise ValueError("in a cycle")
Service(); run(); run(); gc.collect()
f = loop.create_future()
def own(f):
    try: raise ValueError("own")
    except ValueError as e: f.set_exception(e)
own(f); run(); del f; gc.collect()
print("retrieved")
def failed():
    f = loop.create_future(); f.set_exception(ValueError()); return f
f = failed(); f.exception(); del f; gc.collect()
f = failed(); gc.collect(); f.exception(); del f; gc.collect()
f = failed(); gc.collect(); gc.collect()
try: f.result()
except ValueError: print("raised")
del f; gc.collect()
f = failed(); gc.collect(); f._log_traceback = False; del f; gc.collect()
f = failed(); gc.collect(); f.cancel(); del f; gc.collect()
print("the exception itself")
keep = ValueError("kept")
loop.set_exception_handler(lambda loop, context: print(context["exception"] is keep))
fut(keep); gc.collect()
loop.close()
`)
}

// TestAsyncioReportsAtExitSameAsCPython: what is alive at the exit is
// reported there.
func TestAsyncioReportsAtExitSameAsCPython(t *testing.T) {
	const atExit = `
import asyncio, gc
loop = asyncio.new_event_loop()
def run(): loop.run_until_complete(asyncio.sleep(0))
async def waits(fut): await fut
`
	checkSameAsCPython(t, atExit+`
t = loop.create_task(waits(loop.create_future()), name="exit"); run()
print("exit")
`)
	checkSameAsCPython(t, atExit+`
t = loop.create_task(waits(loop.create_future()), name="collected"); run(); gc.collect()
print("exit")
`)
	checkSameAsCPython(t, atExit+`
f = loop.create_future(); f.set_exception(ValueError("exit")); run()
print("exit")
`)
	checkSameAsCPython(t, atExit+`
f = loop.create_future(); f.set_exception(ValueError("exit")); run(); gc.collect()
print("exit")
`)
	checkSameAsCPython(t, `
async def f(): pass
c = f()
print("exit")
`)
}

// TestAsyncioReportStandIn: what a report shows of a task that died, and that
// a program can do anything with the stand-in.
func TestAsyncioReportStandIn(t *testing.T) {
	out, errs, status := runOrochi(asyncioReports + `
reports = []
loop.set_exception_handler(lambda loop, context: reports.append(context))
async def inner(f):
    x = 1
    await f
async def two(f1, f2):
    await f1
    await f2
f = loop.create_future()
t = loop.create_task(two(f, loop.create_future()), name="a"); run(); gc.collect()
f.set_result(1); run(); run(); del t, f; gc.collect()
i = loop.create_task(inner(loop.create_future()), name="i")
t = loop.create_task(waits(i), name="o"); run(); run(); del t, i; gc.collect()
class R(asyncio.Task):
    def __repr__(self): return self.missing
class F(asyncio.Future): pass
t = R(waits(F(loop=loop)), loop=loop, name="r"); run(); t.cancel(); del t; gc.collect()
t = loop.create_task(two(None, None), name="n"); loop._ready.clear(); del t; gc.collect()
for c in reports: print(c["task"])
def poke(what):
    try: what()
    except BaseException as e: print(type(e).__name__, e)
for c in list(reports):
    t = c["task"]; co = t.get_coro(); w = t._fut_waiter
    for what in (lambda: co.send(None), lambda: co.throw(ValueError), co.close, lambda: co.cr_frame.clear(),
                 lambda: print(dict(co.cr_frame.f_locals), co.cr_running, co.cr_await, co.cr_origin),
                 lambda: co.cr_frame.f_locals.update(x=1, f=2),
                 lambda: t.print_stack(file=sys.stdout), t.get_stack, t.get_context, t.result, t.exception,
                 lambda: t.add_done_callback(print), t.uncancel, lambda: t.set_name("n"),
                 lambda: w and w.set_result(1), lambda: w and w.cancel(), t.cancel, lambda: t.cancel("again"), run, run,
                 lambda: hash(t), lambda: t.__del__(), lambda: repr(t), lambda: repr(w)):
        poke(what)
reports.clear(); t = co = w = c = what = None; gc.collect(); run(); gc.collect()
print("done")
`)
	if status != 0 || errs != "" {
		t.Errorf("exit status %d, stderr:\n%s", status, errs)
	}
	for _, want := range []string{
		"<Task pending name='a' coro=<two() done, defined at <string>:35> wait_for=<Future pending cb=[Task.task_wakeup()]>>\n",
		"<Task pending name='i' coro=<inner() done, defined at <string>:32> wait_for=<Future pending cb=[Task.task_wakeup()]>>\n",
		"<Task pending name='o' coro=<waits() done, defined at <string>:25> wait_for=<Task pending name='i' coro=<inner() done, defined at <string>:32> " +
			"wait_for=<Future pending cb=[Task.task_wakeup()]> cb=[Task.task_wakeup()]>>\n",
		"<Task pending name='n' coro=<two() running at <string>:35>>\n",
		"\ndone\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout has no %q:\n%s", want, out)
		}
	}
}

// TestAsyncioReportsWithoutCollect: a collection that Go starts by itself
// leads to the reports, without a call of gc.collect().
func TestAsyncioReportsWithoutCollect(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import asyncio, warnings
log = []
loop = asyncio.new_event_loop()
loop.set_exception_handler(lambda loop, context: log.append(context["message"]))
warnings.showwarning = lambda message, *args: log.append(str(message))
warnings.simplefilter("always")
async def waits(fut): await fut
async def fails(): raise ValueError
async def f(): pass
def drop():
    t = loop.create_task(waits(loop.create_future()))
    e = loop.create_task(fails())
    loop.run_until_complete(asyncio.sleep(0))
    loop.run_until_complete(asyncio.sleep(0))
    c = f()
drop()
`); err != "" {
		t.Fatal(err)
	}
	want := "['Task exception was never retrieved', 'Task was destroyed but it is pending!', \"coroutine 'f' was never awaited\"]"
	got := ""
	for start := time.Now(); time.Since(start) < time.Minute; {
		runtime.GC()
		time.Sleep(time.Millisecond)
		if err := g.run(g.ts, "for i in range(3): pass\nout = sorted(log)"); err != "" {
			t.Fatal(err)
		}
		if got = reprOf(t, g.ts, g.get("out")); got == want {
			break
		}
	}
	if got != want {
		t.Errorf("reports %s, want %s", got, want)
	}
	if err := g.run(g.ts, "loop.close()"); err != "" {
		t.Fatal(err)
	}
}

// TestAsyncioPassesAreRare: in a program whose collector orochi paces, a collection
// that finds many coroutines ends in a pass over them only when something asked for
// it or when the program has allocated enough since the last one.
func TestAsyncioPassesAreRare(t *testing.T) {
	gcPace.Lock()
	started := gcPace.started
	gcPace.started = true
	gcPace.Unlock()
	paced := func(on bool) {
		gcPace.Lock()
		gcPace.started = on
		gcPace.Unlock()
	}
	defer paced(started)
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	run := func(src string) {
		t.Helper()
		if err := g.run(g.ts, src); err != "" {
			t.Fatal(err)
		}
	}
	check := func(what string, young, recorded int) {
		t.Helper()
		if len(fs.young) != young || len(fs.coros) != recorded {
			t.Errorf("%s: %d young coroutines and %d recorded, want %d and %d", what, len(fs.young), len(fs.coros), young, recorded)
		}
		if !fs.sentinel {
			t.Errorf("%s: nothing waits for the next collection", what)
		}
	}
	runtime.GC() // else the live heap is not known
	run("async def f(): pass\nfew = [f() for i in range(3)]")
	fs.afterCollection(g.ts)
	check("few", 0, 3)

	run("many = [f() for i in range(" + strconv.Itoa(2*passFew) + ")]")
	fs.afterCollection(g.ts)
	check("many more than there were", 0, 2*passFew+3)

	run("more = [f() for i in range(5)]")
	goCollections.begun.Add(1) // as collectGoGarbage
	fs.afterCollection(g.ts)
	check("a collection that was asked for", 0, 2*passFew+8)

	run("much = [f() for i in range(5)]")
	fs.afterCollection(g.ts)
	check("little is allocated", 5, 2*passFew+8)
	fs.demoted.allocated = allocatedBytes() - passBytes*(2*passFew+13)
	fs.afterCollection(g.ts)
	check("much is allocated", 0, 2*passFew+13)

	run("near = [f() for i in range(5)]")
	limit := debug.SetMemoryLimit(int64(fs.demoted.live))
	fs.afterCollection(g.ts)
	debug.SetMemoryLimit(limit)
	check("the heap is at the memory limit", 0, 2*passFew+18)

	run("last = [f() for i in range(5)]")
	paced(false)
	fs.afterCollection(g.ts)
	check("a program that sets its percentage", 0, 2*passFew+23)
	run("for c in few + many + more + much + near + last: c.close()")

	// Tasks that wait count too.
	paced(true)
	run(`
import asyncio
loop = asyncio.new_event_loop()
async def waits(fut): await fut
async def start(): pass
fut = loop.create_future()
tasks = [loop.create_task(waits(fut)) for i in range(` + strconv.Itoa(passFew+100) + `)]
loop.run_until_complete(start())
`)
	for range 2 { // the second finds them alive
		goCollections.begun.Add(1)
		fs.afterCollection(g.ts)
	}
	check("tasks", 0, 0)
	run("more = [f() for i in range(5)]")
	fs.afterCollection(g.ts)
	check("many tasks", 5, 0)

	// The generators that a program drops keep what they refer to until a pass,
	// however large the heap is by then.
	run(`
def g():
    try: yield
    finally: pass
for i in range(` + strconv.Itoa(passYoung*(passFew+100)) + `): next(g())
`)
	fs.afterCollection(g.ts)
	check("many dropped generators", 0, 5)
	run(`
for c in more: c.close()
fut.set_result(None)
loop.run_until_complete(asyncio.gather(*tasks))
loop.close()
import warnings
warnings.simplefilter("ignore")
`)

	// The coroutines that a program drops do not count once they are dead: a
	// program that goes on dropping them has a pass after each collection.
	goCollections.begun.Add(1)
	fs.afterCollection(g.ts)
	for i := range 3 {
		run("for i in range(" + strconv.Itoa(2*passFew) + "): c = f()")
		runtime.GC()
		fs.afterCollection(g.ts)
		if len(fs.young) != 0 {
			t.Errorf("round %d of dropped coroutines: %d are young, want none", i, len(fs.young))
		}
		runtime.GC() // the pass that the interpreter makes itself finds them dead
	}
	run("c.close()")
}

func TestBytesToPass(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		objects int
		live    uint64
		limit   int64
		want    uint64
	}{
		{100 * mb / passBytes, 100 * mb, math.MaxInt64, 100 * mb},
		{100 * mb / passBytes, 5000 * mb, math.MaxInt64, 100 * mb},
		{100 * mb / passBytes, 100 * mb, 2000 * mb, 100 * mb},
		{100 * mb / passBytes, 100 * mb, 200 * mb, 50 * mb},
		{100 * mb / passBytes, 100 * mb, 102 * mb, mb},
		{100 * mb / passBytes, 100 * mb, 100 * mb, 0},
		{100 * mb / passBytes, 100 * mb, 50 * mb, 0},
		{100 * mb / passBytes, 100 * mb, 0, 0},
	} {
		if got := bytesToPass(c.objects, c.live, c.limit); got != c.want {
			t.Errorf("%d objects, live %d MB, limit %d: %d bytes, want %d", c.objects, c.live/mb, c.limit, got, c.want)
		}
	}
}

// TestFutureReportsBounded: the futures with an unretrieved exception that a
// collection found alive keep a bounded number of reports, and a future whose
// exception is retrieved leaves the list.
func TestFutureReportsBounded(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import asyncio, gc
loop = asyncio.new_event_loop()
log = []
loop.set_exception_handler(lambda loop, context: log.append(context["exception"].args[0]))
futs = [loop.create_future() for i in range(300)]
for i, f in enumerate(futs): f.set_exception(ValueError(i))
gc.collect()
`); err != "" {
		t.Fatal(err)
	}
	fs := &g.ts.interp.fin
	if n := len(fs.futures); n != 300 {
		t.Errorf("%d records, want 300", n)
	}
	reports := 0
	for _, r := range fs.futures {
		if r.report != nil {
			reports++
		}
	}
	if reports != futureReportsMax {
		t.Errorf("%d reports, want %d", reports, futureReportsMax)
	}
	if err := g.run(g.ts, "futs[299].exception(); f = None; futs.clear(); gc.collect(); loop.close()\nout = log == list(range(44, 299))"); err != "" {
		t.Fatal(err)
	}
	if got := reprOf(t, g.ts, g.get("out")); got != "True" {
		t.Errorf("reports %s, want the ones of 44 to 298", reprOf(t, g.ts, g.get("log")))
	}
	if n := len(fs.futures); n != 0 {
		t.Errorf("%d records are left", n)
	}
}

// TestRetrievedExceptionIsNotKept: a future whose exception is retrieved
// before the next failure does not wait for a collection in a list.
func TestRetrievedExceptionIsNotKept(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import asyncio
loop = asyncio.new_event_loop()
for i in range(50):
    f = loop.create_future(); f.set_exception(ValueError(i)); f.exception()
loop.close()
`); err != "" {
		t.Fatal(err)
	}
	if n := len(g.ts.interp.fin.youngFutures); n != 0 {
		t.Errorf("%d futures are held", n)
	}
}

// TestPendingTaskReprSameAsCPython: the message shows the task as CPython
// does, whose collector closes the coroutine of a waiting task first. (The
// callbacks of the task itself are left out: a stand-in has none.)
func TestPendingTaskReprSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, asyncioReports+`
loop.set_exception_handler(lambda loop, context: print(context["message"], repr(context["task"]).replace("> cb=[Task.task_wakeup()]>", ">>")))
async def inner(f):
    x = 1
    await f
async def younger(): await loop.create_task(inner(loop.create_future()), name="younger")
async def nothing(): pass
t = loop.create_task(waits(loop.create_future()), name="a"); run(); del t; gc.collect()
t = loop.create_task(outer(loop.create_future()), name="b"); run(); t.cancel(); t.uncancel(); del t; gc.collect()
i = loop.create_task(inner(loop.create_future()), name="older")
t = loop.create_task(waits(i), name="c"); run(); run(); del t, i; gc.collect()
t = loop.create_task(younger(), name="d"); run(); run(); run(); del t; gc.collect()
a = loop.create_task(waits(loop.create_future()), name="e"); b = loop.create_task(waits(loop.create_future()), name="f"); run()
del b, a; gc.collect()
t = loop.create_task(nothing(), name="g"); loop._ready.clear(); del t; gc.collect()
loop.close()
`)
}

// TestManyExceptionsNeverRetrievedSameAsCPython: every future and task that
// dies with an unretrieved exception is reported, however many there are, and
// so are the ones that are alive at the exit.
func TestManyExceptionsNeverRetrievedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, gc
loop = asyncio.new_event_loop()
log = []
loop.set_exception_handler(lambda loop, context: log.append(context["exception"].args[0]))
async def fails(i): raise ValueError(i)
def make(n):
    for i in range(n): loop.create_task(fails(i))
    for i in range(3): loop.run_until_complete(asyncio.sleep(0))
make(1000); gc.collect(); gc.collect()
print(len(log), sorted(log) == list(range(1000)))
class Handler:
    n = 0
    def __call__(self, loop, context):
        self.n += 1
        if self.n in (1, 600): print("alive at the exit", self.n)
loop.set_exception_handler(Handler())
futs = [loop.create_future() for i in range(600)]
for i, f in enumerate(futs): f.set_exception(ValueError(i))
gc.collect()
`)
}

// TestCoroutineOfArgumentsSameAsCPython: a coroutine that an iterator or a
// mapping makes while the call of the same function reads its arguments is not
// the one that the statement drops.
func TestCoroutineOfArgumentsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, showWarnings+`
import itertools
async def f(*args, **kwargs): return len(args)
a, b = itertools.tee(map(f, [1, 2]))
f(*a); gc.collect()
print("dropped")
for c in b:
    try: c.send(None)
    except StopIteration as e: print(e.value)
class Keys:
    def keys(self): return ["a", "b"]
    __getitem__ = staticmethod(f)
class Dict(dict): pass
f(**Keys()); gc.collect()
f(*(1, 2), **{"a": 1})
f(*[1], **Dict(b=2)); gc.collect()
async def drops(*args): pass
async def main():
    await drops(*map(f, [1, 2])); gc.collect()
    x = drops(*map(f, [3])); await x; gc.collect()
    await f(*[1]); y = f(**{}); await y
    print("awaited")
try: main().send(None)
except StopIteration: pass
del a, b, c; gc.collect()
`)
}

// TestAwaitedAtOnceIsNotTracked: the coroutines that the next instruction
// awaits, or the next statement from a variable, are not listed.
func TestAwaitedAtOnceIsNotTracked(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import asyncio
async def f(): pass
async def awaits():
    for i in range(200):
        await f()
        c = f()
        await c
async def stores():
    c, x = f(), 1
    await c
`); err != "" {
		t.Fatal(err)
	}
	for _, c := range []struct {
		src    string
		listed bool
	}{{"awaits().send(None)", false}, {"stores().send(None)", true}} {
		g.ts.interp.fin.demote(g.ts)
		if err := g.run(g.ts, "try: "+c.src+"\nexcept StopIteration: pass"); err != "" {
			t.Fatal(err)
		}
		listed := false
		for _, y := range g.ts.interp.fin.young {
			listed = listed || y.gen.giName.goString() == "f"
		}
		if listed != c.listed {
			t.Errorf("%s: listed %t, want %t", c.src, listed, c.listed)
		}
	}
}

// TestDroppedTaskInWaitSameAsCPython: a pending task that is dropped is
// reported and freed at the next collection, also when its coroutine has a
// `try` that it is not in, when it waits in a coroutine of asyncio that has
// one, and when it awaits a coroutine that a collection found unstarted.
func TestDroppedTaskInWaitSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, asyncioReports+`
import weakref
class Data: pass
def show(loop, context): print("REPORT", context["message"], context["task"].get_name())
loop.set_exception_handler(show)
def drop(co, name, *args):
    data = Data()
    async def holds():
        held = data
        await co(*args)
    async def awaits(): await holds()
    loop.create_task(awaits(), name=name)
    for i in range(3): run()
    return weakref.ref(data)
def check(co, name, *args):
    ref = drop(co, name, *args)
    gc.collect(); gc.collect()
    print(name, ref() is None)
def future(): return asyncio.get_running_loop().create_future()
async def after_try():
    try: await asyncio.sleep(0)
    finally: print("finally")
    await future()
async def before_try():
    await future()
    try: await asyncio.sleep(0)
    finally: print("not reached")
async def put():
    q = asyncio.Queue(1); await q.put(1); await q.put(2)
async def lock():
    l = asyncio.Lock(); await l.acquire(); await l.acquire()
async def stored():
    c = asyncio.Event().wait(); gc.collect(); await c
check(after_try, "after_try")
check(before_try, "before_try")
check(lambda: asyncio.Event().wait(), "Event.wait")
check(lambda: asyncio.Queue().get(), "Queue.get")
check(put, "Queue.put")
check(lock, "Lock.acquire")
check(lambda: asyncio.Semaphore(0).acquire(), "Semaphore.acquire")
check(lambda: asyncio.wait_for(future(), None), "wait_for")
check(lambda: asyncio.wait([future()]), "wait")
check(lambda: asyncio.StreamReader().readline(), "StreamReader.readline")
check(stored, "stored")
print("the waits still clean up")
async def main():
    e, q, l, s = asyncio.Event(), asyncio.Queue(), asyncio.Lock(), asyncio.Semaphore(0)
    await l.acquire()
    def sizes(): return len(e._waiters), len(q._getters), len(l._waiters), len(s._waiters)
    waits = e.wait(), q.get(), l.acquire(), s.acquire(), asyncio.sleep(0.001, "slept"), e.wait(), q.get()
    ts = [asyncio.create_task(w) for w in waits]
    await asyncio.sleep(0); gc.collect(); gc.collect()
    print(sizes())
    ts[-1].cancel(); ts[-2].cancel(); await asyncio.sleep(0)
    print(sizes())
    e.set(); q.put_nowait(5); l.release(); s.release()
    print(await asyncio.gather(*ts[:-2]), [t.cancelled() for t in ts[-2:]], sizes())
loop.run_until_complete(main())
print("a wait that no task runs")
q = asyncio.Queue()
async def by_hand():
    c = q.get(); c.send(None); print(len(q._getters))
    del c; gc.collect(); print(len(q._getters))
loop.run_until_complete(by_hand())
loop.close()
`)
}

// TestTaskEntersTryAfterCollectionSameAsCPython: a coroutine that a collection
// found outside its `try` still runs the handler when it is dropped inside.
func TestTaskEntersTryAfterCollectionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, asyncioReports+`
async def later(f):
    await f
    try: await asyncio.sleep(0)
    finally: print("finally")
def enter():
    f = loop.create_future()
    t = loop.create_task(later(f)); run(); gc.collect()
    f.set_result(1); run(); gc.collect()
    print(t)
    loop._ready.clear()
enter(); gc.collect()
print("collected")
loop.close()
`)
}

// TestDroppedAsyncObjectsWithFrameObjectSameAsCPython: the reports about
// tasks and coroutines whose frames have been looked at, and whose frame
// objects refer to them weakly (genframe.go).
func TestDroppedAsyncObjectsWithFrameObjectSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, showWarnings+`
import asyncio, inspect
loop = asyncio.new_event_loop()
loop.set_exception_handler(lambda loop, context: print("REPORT", context["message"], context["task"].get_coro().__name__))
def run():
    for i in range(3): loop.run_until_complete(asyncio.sleep(0))
async def waits():
    try: await asyncio.sleep(0)
    finally: pass
    await loop.create_future()
async def outer(): await waits()
def look(f):
    t = loop.create_task(f()); loop.run_until_complete(asyncio.sleep(0)); t.get_stack(); t.get_coro().cr_frame.f_locals; gc.collect(); run()
look(waits); gc.collect(); gc.collect()
look(outer); gc.collect(); gc.collect()
async def tried():
    try: await asyncio.sleep(0); await Pause()
    finally: print("finally")
class Pause:
    def __await__(self): yield "paused"
c = tried(); gc.collect(); c.cr_frame.f_locals; print(c.send(None)); print(c.send(None)); print(inspect.getcoroutinestate(c), c.cr_frame.f_lineno)
del c; gc.collect()
print("at the exit"); warnings.simplefilter("ignore", ResourceWarning)
async def cleans():
    try: await asyncio.sleep(0); await loop.create_future()
    finally: print("cleaned up")
look(cleans); gc.collect(); gc.collect()
`)
}

// TestUnawaitedCoroutineInCycleSameAsCPython: a coroutine that is never
// awaited is reported and freed though it is part of a cycle, and one that a
// collection found unstarted behaves as any other.
func TestUnawaitedCoroutineInCycleSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, showWarnings+`
import inspect, weakref
class Service:
    def __init__(self): self.c = self.run(1)
    async def run(self, x):
        try: await Pause()
        finally: print("finally", x)
        return x
class Pause:
    def __await__(self): yield "paused"
ref = weakref.ref(Service()); gc.collect()
print("collected", ref() is None)
def state(c): print(inspect.getcoroutinestate(c), c.cr_running, c.cr_suspended, c.cr_frame is not None, c.cr_await is not None, c.cr_frame and sorted(c.cr_frame.f_locals))
def make():
    c = Service().run(2); gc.collect(); state(c); return c
def new():
    c = Service().run(2); gc.collect(); return c
def attempt(f, *args):
    try: print(f(*args))
    except BaseException as e: print(type(e).__name__, e)
c = make(); attempt(c.send, 5); state(c); attempt(c.send, None); state(c); attempt(c.send, None); state(c)
c = make(); attempt(c.throw, ValueError("thrown")); state(c)
c = make(); attempt(c.close); state(c); attempt(c.send, None)
c = make(); attempt(c.cr_frame.clear); state(c)
c = make(); attempt(c.send, 5); del c; gc.collect()
c = new(); w = c.__await__(); del c; gc.collect(); attempt(next, w); del w; gc.collect()
print("suspended and dropped")
c = new(); attempt(c.send, None); del c; gc.collect()
async def outer(c): return await c
c = outer(make()); gc.collect(); attempt(c.send, None); attempt(c.send, None)
c = None; gc.collect()
with warnings.catch_warnings():
    warnings.simplefilter("error")
    sys.unraisablehook = lambda u: print(u.err_msg.endswith(shown), type(u.exc_value).__name__, u.exc_value)
    async def plain(): pass
    c = plain(); gc.collect(); shown = repr(c); del c; gc.collect()
    c = Service(); shown = repr(c.c); del c; gc.collect()
    sys.unraisablehook = sys.__unraisablehook__
print("origin")
sys.set_coroutine_origin_tracking_depth(1)
async def plain(): pass
c = plain(); gc.collect(); del c; gc.collect()
c = Service(); gc.collect(); del c; gc.collect()
`)
}
