# Greenlets that the program drops while they wait: GreenletExit is raised in
# them, in the thread that they belong to.
import contextvars
import gc
import sys
import threading
import warnings
import weakref
import greenlet
from greenlet import getcurrent, GreenletExit

G = greenlet.greenlet
main = getcurrent()
out = []


def collect(label):
    gc.collect()
    print(label, out)
    out.clear()


sys.unraisablehook = lambda e: out.append("unraisable %r in a %s, %s" % (
    e.exc_value, type(e.object).__name__, e.err_msg))


def waits(name, *values):
    try:
        main.switch("waiting")
        out.append("never")
    except BaseException as e:
        out.append("%s: %s %s" % (name, type(e).__name__, e))
        out.append("%s: the parent is the current one: %s" % (name, getcurrent().parent is main))
        raise
    finally:
        out.append(name + " ends")


g = G(waits)
print(g.switch("one"))
del g
collect("dropped")

# With the current greenlet that finds it as the parent, not its own.
p = G(lambda: main.switch("parent"))
p.switch()
g = G(waits, p)
g.switch("two")
del g
collect("dropped, with another parent")
print("the other parent", p.dead, bool(p))

# Nothing happens to one that has not started, or that has ended.
G(waits)
g = G(lambda: 1)
g.switch()
del g
collect("not started, and ended")


# What the greenlet raises instead of GreenletExit is reported, and what it
# returns or passes to another one is lost.
def raises():
    try:
        main.switch()
    except GreenletExit:
        raise ValueError("instead of GreenletExit")


def returns():
    try:
        main.switch()
    except GreenletExit:
        return "a result"


g = G(raises)
g.switch()
del g
collect("raises")
g = G(returns)
g.switch()
del g
collect("returns")


# One that switches in its cleanup.
def cleans():
    try:
        main.switch()
    finally:
        out.append("cleaning")
        G(lambda: out.append("another greenlet")).switch()
        out.append("cleaned")


g = G(cleans)
g.switch()
del g
collect("switches in its cleanup")


# One that is stored again.
stored = []


def stores():
    while True:
        try:
            main.switch("alive")
            return "end"
        except GreenletExit:
            stored.append(getcurrent())


g = G(stores)
g.switch()
del g
collect("stored")
print(len(stored), bool(stored[0]), stored[0].dead, stored[0].switch())
print(stored.pop().dead)
collect("after it")


# Subclasses with __del__, attributes and slots.
class Del(G):
    __slots__ = ("slot",)

    def __del__(self):
        out.append("__del__ %s %s %s" % (self.dead, bool(self), getattr(self, "slot", None)))


g = Del(waits)
g.slot = "slot"
g.switch("with __del__")
del g
collect("a subclass with __del__")
g = Del(lambda: "x")
g.switch()
del g
collect("one that has ended")
Del(None)
collect("one that never started")


class Attributes(G):
    def __init__(self, run):
        super().__init__(run)
        self.values = [1, 2]


def uses():
    try:
        main.switch()
    finally:
        me = getcurrent()
        out.append("%s %s" % (type(me).__name__, me.values))


g = Attributes(uses)
g.switch()
del g
collect("a subclass with attributes")

# Weak references.
g = G(waits)
r = weakref.ref(g, lambda r: out.append("callback %s" % (r() is None)))
g.switch("weak")
print(r() is g)
del g
gc.collect()
out.sort()
collect("weak reference")
print(r())

# What its frames hold goes with it.


class Held:
    def __del__(self):
        out.append("Held.__del__")


def holds():
    held = Held()
    main.switch()


g = G(holds)
g.switch()
collect("while it waits")
del g
gc.collect()
collect("held")

# A chain: the frame of each holds the next one, whose parent is main.


def link(n):
    if n:
        inner = G(link, main)
        inner.switch(n - 1)
    try:
        main.switch()
    finally:
        out.append("link %d" % n)


g = G(link)
g.switch(3)
print("resumed", g.switch())
del g
for i in range(5):
    gc.collect()
print(sorted(out))
out.clear()

# In this one, the parent of each is the one before, so that it is a cycle
# through frames that wait, which nothing finds.


def link2(n):
    if n:
        inner = G(link2)
        inner.switch(n - 1)
    try:
        main.switch()
    finally:
        out.append("link2 %d" % n)


g = G(link2)
g.switch(3)
del g
collect("a chain of parents")

# The context is that of the greenlet.
var = contextvars.ContextVar("var")
var.set("main")


def context():
    var.set("greenlet")
    try:
        main.switch()
    finally:
        out.append(var.get())


g = G(context)
g.switch()
del g
collect("context")
print(var.get())

# The current exception and the one that is handled stay.
g = G(waits)
g.switch("three")
try:
    try:
        raise KeyError("handled")
    except KeyError:
        del g
        gc.collect()
        print(repr(sys.exception()))
        out.clear()
        raise
except KeyError as e:
    print(repr(e), repr(e.__context__))


# A greenlet that another thread drops ends in its own thread, when that uses
# greenlets the next time.
def in_thread(name):
    try:
        getcurrent().parent.switch()
    finally:
        out.append("%s ends in its thread: %s" % (name, threading.get_ident() == main_ident))


main_ident = threading.get_ident()
box = [G(in_thread)]
box[0].switch("dropped by another thread")


def drops():
    box.clear()
    gc.collect()


t = threading.Thread(target=drops)
t.start()
t.join()
getcurrent()
gc.collect()
getcurrent()
collect("dropped by another thread")

# A greenlet in a cycle with its own frame stays.


def cycle():
    me = getcurrent()
    try:
        main.switch()
    finally:
        out.append("never while the program runs")


g = G(cycle)
g.switch()
del g
gc.collect()
collect("in a cycle")


# A finalizer that switches to another greenlet: what that one warns about is a
# warning of its own code, and makes the registry in its module.
class Switches:
    def __del__(self):
        main.switch("in __del__")


def drops_and_goes_on():
    Switches()
    gc.collect()
    return "goes on"


g = G(drops_and_goes_on)
print(g.switch())
module = {"__name__": "m", "warnings": warnings}
with warnings.catch_warnings(record=True) as caught:
    warnings.simplefilter("default")
    exec("warnings.warn('meanwhile')", module)
print([str(w.message) for w in caught], "__warningregistry__" in module)
print(g.switch())
