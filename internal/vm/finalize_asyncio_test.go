package vm

import (
	"runtime"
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
for c in reports: print(c["task"])
def poke(what):
    try: what()
    except BaseException as e: print(type(e).__name__, e)
for c in list(reports):
    t = c["task"]; co = t.get_coro(); w = t._fut_waiter
    for what in (lambda: co.send(None), lambda: co.throw(ValueError), co.close, co.cr_frame.clear,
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
		"<Task pending name='a' coro=<two() running at <string>:37> wait_for=<Future pending cb=[Task.task_wakeup()]>>\n",
		"<Task pending name='i' coro=<inner() running at <string>:34> wait_for=<Future pending cb=[Task.task_wakeup()]>>\n",
		"<Task pending name='o' coro=<waits() running at <string>:26> wait_for=<Task pending name='i' coro=<inner() running at <string>:34> " +
			"wait_for=<Future pending cb=[Task.task_wakeup()]> cb=[Task.task_wakeup()]>>\n",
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
	for range 100 {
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

// TestFutureRecordsBounded: the futures with an unretrieved exception that
// went through a collection keep a bounded number of records.
func TestFutureRecordsBounded(t *testing.T) {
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
	if n := len(g.ts.interp.fin.futures); n != futureRecordsMax {
		t.Errorf("%d records, want %d", n, futureRecordsMax)
	}
	if err := g.run(g.ts, "futs[299].exception(); f = None; futs.clear(); gc.collect(); loop.close()\nout = log == list(range(44, 299))"); err != "" {
		t.Fatal(err)
	}
	if got := reprOf(t, g.ts, g.get("out")); got != "True" {
		t.Errorf("reports %s, want the ones of 44 to 298", reprOf(t, g.ts, g.get("log")))
	}
	if n := len(g.ts.interp.fin.futures); n != 0 {
		t.Errorf("%d records are left", n)
	}
}
