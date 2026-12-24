package greenlet

import (
	"runtime"
	"strings"
	"testing"
)

// The programs of this file end the process with greenlet's C code, or hang there.

// TestParentStartsInOtherThread: a greenlet that has not started is moved to
// another thread, and starts there, while greenlets of the first one have it for
// their parent.
func TestParentStartsInOtherThread(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import threading
from greenlet import greenlet, getcurrent, error
main = getcurrent()

def attempt(name, f, *args):
    try:
        print(name, f(*args))
    except error as e:
        print(name, "error:", str(e).split("\n")[0])

def run(before, after, ends=False):
    # before makes, in a thread, a greenlet with the parent p, and after uses it,
    # when p has started in the main thread.
    box, ready, go = [], threading.Event(), threading.Event()
    def thread():
        p = greenlet(lambda *args: main.switch("p waits"), getcurrent())
        g = before(p)
        box.append(p)
        ready.set()
        go.wait()
        after(g)
        attempt("the thread works", greenlet(lambda x: x + 1).switch, 1)
    t = threading.Thread(target=thread)
    t.start()
    ready.wait()
    p = box.pop()
    p.parent = main
    print(p.switch())
    if ends:
        attempt("p ends", p.switch, "result")
    go.set()
    t.join()
    if not ends:
        attempt("p works", p.switch, "again")
    print(p.dead)

def waits(p):
    thread_main = getcurrent()
    g = greenlet(lambda: thread_main.switch("g waits"), p)
    print(g.switch())
    return g

def dead(p):
    g = greenlet(lambda: "g ends")
    print(g.switch(), g.dead)
    g.parent = p
    return g

for ends in False, True:
    print("-", ends)
    run(waits, lambda g: attempt("g returns", g.switch, "x"), ends)
    run(waits, lambda g: attempt("g raises", g.throw, KeyError), ends)
    run(dead, lambda g: attempt("switch to a dead one", g.switch, "x"), ends)
    run(dead, lambda g: attempt("throw in a dead one", g.throw, KeyError), ends)

print("- the thread of the parent has ended")
def thread():
    global p
    p = greenlet(lambda: "p ends")
    p.switch()
t = threading.Thread(target=thread)
t.start(); t.join()
attempt("switch", p.switch)
g = greenlet(lambda: "g ends")
g.switch()
try:
    g.parent = p
except ValueError as e:
    print(e)
`, `- False
g waits
p waits
g returns error: Cannot switch to a different thread
the thread works 2
p works again
True
g waits
p waits
g raises error: Cannot switch to a different thread
the thread works 2
p works again
True
g ends True
p waits
switch to a dead one error: Cannot switch to a different thread
the thread works 2
p works again
True
g ends True
p waits
throw in a dead one error: Cannot switch to a different thread
the thread works 2
p works again
True
- True
g waits
p waits
p ends result
g returns error: Cannot switch to a different thread
the thread works 2
True
g waits
p waits
p ends result
g raises error: Cannot switch to a different thread
the thread works 2
True
g ends True
p waits
p ends result
switch to a dead one error: Cannot switch to a different thread
the thread works 2
True
g ends True
p waits
p ends result
throw in a dead one error: Cannot switch to a different thread
the thread works 2
True
- the thread of the parent has ended
switch error: cannot switch to a different thread (which happens to have exited)
parent cannot be on a different thread
`)
	waitGoroutines(t, before)
}

// TestDroppedBecomesParent: the handler of a greenlet that gets GreenletExit, as
// the program has dropped it, makes the greenlet a parent of its parent.
func TestDroppedBecomesParent(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import gc
from greenlet import greenlet, getcurrent
main = getcurrent()
kept = []

def drop(handler):
    p = greenlet(lambda *args: ("p", args))
    def body():
        try:
            main.switch()
        except BaseException:
            kept.append(getcurrent())
            handler(p, getcurrent())
    greenlet(body, p).switch()
    for i in range(3):
        gc.collect()
    g = kept.pop()
    chain, n = g, 0
    while chain is not None and n < 10:
        chain, n = chain.parent, n + 1
    print(g.dead, n, g.parent is p)
    try:
        greenlet(lambda: None).parent = g
    except ValueError as e:
        print(e)
    print(g.switch("x"), p.switch("y"))

drop(lambda p, me: None)
drop(lambda p, me: setattr(p, "parent", me))
drop(lambda p, me: setattr(me, "parent", greenlet(lambda *args: ("another", args), p)))
drop(lambda p, me: setattr(p, "parent", greenlet(lambda *args: ("between", args), me)))
`, `True 3 True
('p', ('x',)) y
True 2 False
x ('p', ('y',))
True 4 False
x y
True 2 False
x ('between', (('p', ('y',)),))
`)
	waitGoroutines(t, before)
}

// TestEndedGreenletReleases: a greenlet that has ended switches away in the lookup
// of the run of its parent, inside builtins that hold locks: they are released.
func TestEndedGreenletReleases(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import io, sqlite3, threading
from greenlet import greenlet, getcurrent
main = getcurrent()
con = sqlite3.connect(":memory:", check_same_thread=False)
con.create_function("away", 0, lambda: main.switch("in SQLite"))

class Raw(io.RawIOBase):
    away = True
    def writable(self): return True
    def write(self, b):
        if Raw.away:
            Raw.away = False
            main.switch("in a buffered file")
        return len(b)
raw = Raw()
file = io.BufferedWriter(raw)

class Parent(greenlet):
    def __getattribute__(self, name):
        if name == "run" and self.uses:
            use, self.uses = self.uses, None
            try:
                use()
            finally:
                print("not reached")
        return super().__getattribute__(name)

def write():
    file.write(b"x")
    file.flush()

for use in lambda: con.execute("select away()").fetchall(), write:
    p = Parent(lambda *args: args)
    p.uses = use
    print(greenlet(lambda: "ends", p).switch())
    print(p.switch(1))

def thread():
    print(con.execute("select 1").fetchall())
    file.write(b"y")
    file.flush()
    print("flushed")
t = threading.Thread(target=thread, daemon=True)
t.start()
t.join(20)
print(t.is_alive())
con.close()
`, `in SQLite
(1,)
in a buffered file
(1,)
[(1,)]
flushed
False
`)
	waitGoroutines(t, before)
}

// TestUnwindRunsNoCode: no Python code runs as a greenlet is unwound: no handlers,
// no methods of the exception, no hooks and trace functions, and no function that
// a builtin calls after the switch failed.
func TestUnwindRunsNoCode(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import builtins, sys, sqlite3
from greenlet import greenlet, getcurrent, GreenletExit
main = getcurrent()

def reached(*args):
    print("reached", args)

class Item:
    def __init__(self, n): self.n = n
    def __lt__(self, other):
        main.switch("compares")
        reached()
    def __iter__(self):
        yield 1
        try:
            main.switch("yields")
        except BaseException:
            reached()
        finally:
            reached()
    def __enter__(self): return self
    def __exit__(self, *args): reached()
    def __del__(self): pass
    def close(self): reached()

def with_statement():
    with Item(1):
        main.switch("in a with statement")
    reached()

def callbacks():
    con = sqlite3.connect(":memory:")
    con.set_trace_callback(lambda s: main.switch("traces"))
    con.create_function("f", 0, reached)
    con.execute("select f() from (select 1 union select 2)").fetchall()
    reached()

class Index:
    def __index__(self):
        main.switch("in an index")
        reached()

def handles():
    try:
        Index() in b"abc" # a TypeError follows the exception that ends __index__
    except TypeError:
        print("the handler runs")
    reached()

def trace(frame, event, arg):
    if event == "call":
        sys.settrace(None)
        main.switch("in a trace function")
        reached()
    return reached

def traced():
    sys.settrace(trace)
    (lambda: None)()
    reached()

def loop():
    for x in map(lambda x: main.switch("maps"), [1, 2]):
        reached()

builtins.kept = [greenlet(f) for f in (lambda: sorted([Item(1), Item(2)]), lambda: list(Item(1)), with_statement, callbacks,
                                       traced, loop, lambda: loop() or reached(), handles)]
print([g.switch() for g in kept])
sys.unraisablehook = sys.excepthook = reached
GreenletExit.__init__ = GreenletExit.__new__ = GreenletExit.__str__ = reached
sys.settrace(None)
`, "['compares', 'yields', 'in a with statement', 'traces', 'in a trace function', 'maps', 'maps', 'in an index']\n")
	waitGoroutines(t, before)
}

// TestUnwindKeepsTracing: a greenlet that waits in a trace function and does not
// end with GreenletExit is unwound: the events of the thread, which were suspended
// meanwhile, come again, and the function stays.
func TestUnwindKeepsTracing(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import gc, sys
from greenlet import greenlet, getcurrent, gettrace, settrace
main = getcurrent()
sys.stderr = None
events = []

def waits():
    while getcurrent() is not main:
        try:
            main.switch()
        except BaseException:
            pass

def trace(frame, event, arg):
    waits()
    events.append(event)
    return trace

def switches(event, args):
    waits()
    events.append(event)

def function():
    pass

for get, set, function, trace in (sys.gettrace, sys.settrace, function, trace), (gettrace, settrace, main.switch, switches):
    g = greenlet(lambda: None)
    set(trace)
    g.switch()
    del events[:], g
    function()
    print(events)
    for i in range(5):
        gc.collect()
    function()
    print(events, get() is trace)
    set(None)
`, `[]
['call', 'line', 'return'] True
['switch']
['switch', 'switch'] True
`)
	waitGoroutines(t, before)
}

// TestCompilationsOfGreenlets: two greenlets cannot compile statements with one
// connection of SQLite at a time.
func TestCompilationsOfGreenlets(t *testing.T) {
	checkOutput(t, `
import sqlite3
from greenlet import greenlet, getcurrent
main = getcurrent()
con = sqlite3.connect(":memory:")
con.executescript("create table t (x); insert into t values (1);")
other = sqlite3.connect(":memory:")

def authorizer(*args):
    if getcurrent() is not main:
        main.switch("waits")
    return sqlite3.SQLITE_OK

def query(n):
    return con.execute("select x + %d from t" % n).fetchall()

def finish(g):
    while (result := g.switch(sqlite3.SQLITE_OK)) == "waits":
        pass
    return result

def attempt(f, *args):
    try:
        print(f(*args))
    except sqlite3.Error as e:
        print(type(e).__name__, e)

con.set_authorizer(authorizer)
a = greenlet(query)
print(a.switch(1))
attempt(greenlet(query).switch, 2)
attempt(con.execute, "select 3")
attempt(con.commit)
attempt(con.close)
print(other.execute("select 4").fetchall())
print(finish(a))
b = greenlet(query)
print(b.switch(5))
print(finish(b))
print(con.execute("select 6").fetchall())

con.set_authorizer(None)
def makes(n):
    con.execute("create table u%d (y)" % n)
    return "made"
con.create_function("makes", 1, makes)
print(con.execute("select makes(1)").fetchall())
con.close()
`, `waits
ProgrammingError SQLite objects cannot be used while another greenlet compiles a statement with the connection.
ProgrammingError SQLite objects cannot be used while another greenlet compiles a statement with the connection.
ProgrammingError SQLite objects cannot be used while another greenlet compiles a statement with the connection.
ProgrammingError SQLite objects cannot be used while another greenlet compiles a statement with the connection.
[(4,)]
[(2,)]
waits
[(6,)]
[(6,)]
[('made',)]
`)
}

// TestCallbacksOfGreenlets: a greenlet can use a connection of SQLite while another one
// waits in a function that the connection calls, but not while SQLite is in the middle
// of a statement that it runs itself.
func TestCallbacksOfGreenlets(t *testing.T) {
	checkOutput(t, `
import sqlite3
from greenlet import greenlet, getcurrent
main = getcurrent()
con = sqlite3.connect(":memory:", isolation_level=None)
con.executescript("""create table t (x); insert into t values (1), (2);
    create virtual table f using fts5(x); insert into f values ('a b'), ('b')""")

def waits(x=0):
    if getcurrent() is not main:
        main.switch("waits")
    return x

def query(sql):
    return con.execute(sql).fetchall()

def attempt(sql):
    try:
        return str(query(sql))
    except sqlite3.Error as e:
        return f"{type(e).__name__} {e}"

con.create_function("waits", 1, waits)
a, b = greenlet(query), greenlet(query)
print(a.switch("select waits(x) from t where x = 1"), b.switch("select waits(x) + 10 from t where x = 1"))
print(attempt("select count(*) from f where f match 'b'"))
print(a.switch(), b.switch())
print(attempt("select count(waits(x)) from t"))

con.set_progress_handler(waits, 1)
c, seen = greenlet(query), set()
result = c.switch("select * from f where f match 'a' order by rank")
while result == "waits":
    seen.add(attempt("select x from t"))
    result = c.switch()
con.set_progress_handler(None, 0)
print(result, *sorted(seen), sep="\n")
con.close()
`, `waits waits
[(2,)]
[(1,)] [(11,)]
[(2,)]
[('a b',)]
ProgrammingError A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
ProgrammingError SQLite objects cannot be used while another greenlet compiles a statement with the connection.
[(1,), (2,)]
`)
}

// TestThreadEndsAfterDrop: the code of the greenlets that a thread has dropped
// just before it ended gets GreenletExit.
func TestThreadEndsAfterDrop(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import gc, threading
from greenlet import greenlet, getcurrent
ended = []

def body(main):
    try:
        main.switch()
    finally:
        ended.append(1)

def thread():
    main = getcurrent()
    for i in range(20):
        greenlet(body).switch(main)
    gc.collect()

for i in range(60):
    t = threading.Thread(target=thread)
    t.start()
    t.join()
print(len(ended))
`, "1200\n")
	waitGoroutines(t, before)
}

// TestCloseEndsQuery: the finalization of the interpreter ends a greenlet that
// waits in a callback of a query without end.
func TestCloseEndsQuery(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import sqlite3
from greenlet import greenlet, getcurrent
main = getcurrent()
con = sqlite3.connect(":memory:")
inner = sqlite3.connect(":memory:")
con.set_trace_callback(lambda s: main.switch("waits"))
endless = "with recursive c(x) as (select 1 union all select x + 1 from c) select count(*) from c"
inner.create_function("query", 0, lambda: con.execute(endless).fetchall())
def body():
    try:
        inner.execute("select query() from (select 1 union select 2)").fetchall()
    finally:
        print("not reached")
import builtins
builtins.g = greenlet(body)
print(g.switch())
`, "waits\n")
	waitGoroutines(t, before)
}

// collectsPrelude makes the main greenlet unwind others: starts(collects) is a
// greenlet that waits in a callback of gc.collect(), and that does not end when
// GreenletExit is raised in it. gc.collect() does nothing meanwhile, so churn uses
// memory until Go's collector has done what until asks for.
const collectsPrelude = `
import gc, sys, threading, time, weakref
from greenlet import greenlet, getcurrent
sys.stderr = None
refusals = []

def churn(until):
    for i in range(400):
        bytearray(8 << 20)
        time.sleep(0.001)
        if until():
            return
    print("nothing after", i)

def collects(main):
    def callback(phase, info):
        while getcurrent() is not main:
            try:
                main.switch("waits in a callback")
            except BaseException as e:
                refusals.append(type(e).__name__)
    gc.callbacks.append(callback)
    gc.collect()
    print("reached")
`

// TestUnwindSeesFrames: the functions that are called first while a greenlet is
// unwound need inline caches, and take those of functions that no frame runs. Those
// of the greenlet that unwinds it run.
func TestUnwindSeesFrames(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, collectsPrelude+`
class Object: pass
names = {}
for i in range(60):
    exec(f"def f{i}(r):\n" + "    a = r.x; b = a + 1; r.y = b\n" * 60, names)

def add(x):
    return x + 1

def work():
    g = greenlet(collects)
    print(g.switch(getcurrent()))
    del g
    churn(lambda: refusals)
    gc.callbacks.clear()
    refs = []
    for i in range(60):
        # The functions start while the greenlet is unwound, or after it.
        o = Object()
        o.self = o
        refs.append(weakref.ref(o, names[f"f{i}"]))
        del o
    churn(lambda: all(r() is None for r in refs))
    total = 0
    for i in range(10):
        total += add(i) + len(refs)
    return total
print(work(), refusals)
`, `waits in a callback
655 ['GreenletExit']
`)
	waitGoroutines(t, before)
}

// TestUnwindInUnwind: gc.collect(), which goes on in a greenlet that is unwound,
// finds another one that has to be unwound. Each gets GreenletExit first, as the thread
// ends.
func TestUnwindInUnwind(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, collectsPrelude+`
def refuses(main):
    while True:
        try:
            main.switch("waits")
        except BaseException as e:
            refusals.append(type(e).__name__)

def work():
    a = greenlet(refuses)
    print(a.switch(getcurrent()))
    del a
    churn(lambda: refusals)
    b = greenlet(collects)
    print(b.switch(getcurrent()))
    kept.append(b)
    return "work returns"

kept = []
for i in range(3):
    thread = threading.Thread(target=lambda: print(work()))
    thread.start()
    thread.join()
    gc.callbacks.clear()
    print(refusals, kept.pop().dead)
    refusals.clear()
`, `waits
waits in a callback
work returns
['GreenletExit', 'GreenletExit', 'GreenletExit'] True
waits
waits in a callback
work returns
['GreenletExit', 'GreenletExit', 'GreenletExit'] True
waits
waits in a callback
work returns
['GreenletExit', 'GreenletExit', 'GreenletExit'] True
`)
	waitGoroutines(t, before)
}

// TestUnwindWhileEnding: a greenlet ends those that another thread has found dropped,
// and waits in the second one as its thread ends. When it is unwound there, the third
// one, which has to be unwound too, is left for the next greenlet of the thread.
func TestUnwindWhileEnding(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, collectsPrelude+`
kept, ending = [], []
dropped, found = threading.Event(), threading.Event()

def work():
    main = getcurrent()
    def refuses(name):
        while getcurrent() is not main:
            try:
                main.switch(name)
            except BaseException:
                refusals.append(name)
                if name == "third" and not kept[2:]:
                    kept.append(getcurrent()) # it is used again
    def ends():
        kept.clear()
        dropped.set()
        found.wait()
        for i in range(10):
            getcurrent()
        print("reached")
    for name in "first", "second", "third":
        g = greenlet(refuses)
        print(g.switch(name))
        if name != "third":
            kept.append(g)
    del g
    churn(lambda: refusals)
    ending.append(greenlet(ends))
    print(refusals, len(kept), ending[0].switch())

thread = threading.Thread(target=work)
thread.start()
dropped.wait()
for i in range(3):
    gc.collect()
found.set()
thread.join()
print(sorted(set(refusals)), ending[0].dead)
`, `first
second
third
['third', 'first'] 3 first
['first', 'second', 'third'] True
`)
	waitGoroutines(t, before)
}

// TestUnwindKeepsFinalizers: the finalizers and the callbacks of weak references
// that are due while a greenlet is unwound run after it, also when the greenlet waits
// in one of them, and other ones run while it waits.
func TestUnwindKeepsFinalizers(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, collectsPrelude+`
class Object:
    def __init__(self, n): self.n = n
    def __del__(self): deleted.append(self.n)
deleted, called = [], []

def dropped(n):
    objects = [Object(i) for i in range(n)]
    return [weakref.ref(o, lambda r: called.append(1)) for o in objects]

def small():
    return [0] * 50

main = getcurrent()
g = greenlet(collects)
print(g.switch(main))
del g
churn(lambda: refusals)
gc.callbacks.clear()
refs = dropped(20)
small()
churn(lambda: len(called) == 20)
print(sorted(deleted) == list(range(20)), len(called), all(r() is None for r in refs))

# A greenlet that waits in a finalizer, or in a callback.
class Waits:
    def __init__(self, ref=False):
        self.ref = ref
    def __del__(self):
        if not self.ref:
            waits()

def waits(*args):
    while getcurrent() is not main:
        try:
            main.switch("waits here")
        except BaseException as e:
            refusals.append(type(e).__name__)

def drops(ref):
    def f():
        o = Waits(ref)
        r = ref and [weakref.ref(o, waits), weakref.ref(o, lambda r: called.append(2))]
        del o
        for i in range(400):
            gc.collect()
        print("reached")
    return f

for ref in False, True:
    deleted.clear(), called.clear(), refusals.clear()
    g = greenlet(drops(ref))
    print(g.switch())
    refs = dropped(5)
    small()
    churn(lambda: len(deleted) == 5 and called.count(1) == 5)
    print(sorted(deleted), called.count(1))
    del g
    churn(lambda: refusals)
    refs = dropped(5)
    small()
    churn(lambda: len(deleted) == 10 and called.count(1) == 10)
    print(len(deleted), called.count(1), called.count(2), refusals)
`, `waits in a callback
True 20 True
waits here
[0, 1, 2, 3, 4] 5
10 10 0 ['GreenletExit']
waits here
[0, 1, 2, 3, 4] 5
10 10 1 ['GreenletExit']
`)
	waitGoroutines(t, before)
}

// TestUnwindFromBreaker: a greenlet waits in a finalizer that the check of the eval
// breaker runs, or a wait. When it is unwound the function that made the check ends
// too, and the wait does not begin again.
func TestUnwindFromBreaker(t *testing.T) {
	const program = collectsPrelude + `
class Waits:
    def __del__(self):
        waiting.append(1)
        while True:
            try:
                main.switch("waits in __del__")
            except BaseException as e:
                refusals.append(type(e).__name__)

def small():
    if waiting:
        marks.append("runs on")
        marks.append("and on")

def uses_memory():
    Waits()
    while True:
        bytearray(8 << 20)
        if waiting: marks.append("runs on")
        small()

def acquires():
    Waits()
    while True:
        bytearray(8 << 20)
        lock.acquire(timeout=0.001)

def selects():
    Waits()
    while True:
        bytearray(8 << 20)
        select.select([r], [], [], 0.001)

import os, select
main = getcurrent()
lock = threading.Lock()
lock.acquire()
r, w = os.pipe()
waiting, marks = [], []
for f in uses_memory, acquires, selects:
    for i in range(2):
        waiting.clear(), refusals.clear(), marks.clear()
        g = greenlet(f)
        print(g.switch())
        marks.clear()
        del g
        churn(lambda: refusals)
        for j in range(3):
            gc.collect()
        print(refusals, marks)
os.close(r), os.close(w)
`
	want := strings.Repeat("waits in __del__\n['GreenletExit'] []\n", 6)
	checkOutput(t, program, want)
	before := runtime.NumGoroutine() // with that of os/signal, which a wait starts and which stays
	checkOutput(t, program, want)
	waitGoroutines(t, before)
}

// TestUnwindReleasesImportLock: importlib calls the finders with the import lock. A
// greenlet that waits in one, and is unwound, leaves it free, and the lock of the
// module too: another thread can import.
func TestUnwindReleasesImportLock(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, collectsPrelude+`
import _imp
main = getcurrent()

class Finder:
    def find_spec(self, name, path=None, target=None):
        if name != "nowhere":
            return None
        while waits and getcurrent() is not main:
            try:
                main.switch("waits in a finder")
            except BaseException as e:
                refusals.append(type(e).__name__)

def imports():
    try:
        import nowhere
    except ImportError as e:
        print(e)

sys.meta_path.insert(0, Finder())
waits = True
g = greenlet(imports)
print(g.switch())
del g
churn(lambda: refusals)
churn(lambda: not _imp.lock_held())
print(refusals)
waits = False
thread = threading.Thread(target=imports)
thread.start()
thread.join()
imports()
`, `waits in a finder
['GreenletExit']
No module named 'nowhere'
No module named 'nowhere'
`)
	waitGoroutines(t, before)
}

// TestUnwindInSwitch: a greenlet that is unwound in the Python code which a switch runs
// first does not switch any more, also when a C function has dropped the exception.
func TestUnwindInSwitch(t *testing.T) {
	before := runtime.NumGoroutine()
	// The end of a greenlet whose parent has not started. A finalizer switches to main
	// in the lookup of the run of the parent.
	checkOutput(t, collectsPrelude+`
main = getcurrent()
box = []

class Waits:
    def __del__(self):
        refusals.append(getcurrent() is main)
        main.switch("from __del__")

class Parent(greenlet):
    run = property(gc.collect)
    def __index__(self): # the generation to collect
        box.clear()
        return 2

for i in range(5):
    box.append(Waits())
    parent = Parent(main)
    print(greenlet(lambda: "ends", parent).switch(), refusals, parent.dead, getcurrent() is main)
    refusals.clear()
`, strings.Repeat("from __del__ [False] False True\n", 5))

	// A switch that ends a dropped greenlet first, which switches to main.
	checkOutput(t, collectsPrelude+`
import _thread, operator
marks, kept, box = [], [], []
dropped, found = _thread.allocate_lock(), _thread.allocate_lock()

def work():
    main = getcurrent()
    def refuses(name):
        while getcurrent() is not main:
            try:
                main.switch(name)
            except BaseException:
                refusals.append(name)
    def switches():
        try:
            main.switch("third")
        except BaseException:
            # Without a check of the eval breaker, at which the first would end.
            list(map(operator.call, [box.clear, dropped.release, found.acquire, kept[0].switch, lambda: marks.append("reached")]))
    box.append(greenlet(refuses))
    kept.append(greenlet(refuses))
    print(box[0].switch("first"), kept[0].switch("second"))
    kept.append(greenlet(switches))
    print(kept[1].switch())

with dropped, found:
    thread = threading.Thread(target=work)
    thread.start()
    dropped.acquire()
    for i in range(3):
        gc.collect()
    found.release()
    thread.join()
print(sorted(set(refusals)), marks, [g.dead for g in kept])
`, `first second
third
['first', 'second'] [] [True, True]
`)
	waitGoroutines(t, before)
}
