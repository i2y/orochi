# What switch() and throw() pass, and how greenlets end.
import sys
import greenlet
from greenlet import getcurrent, GreenletExit

G = greenlet.greenlet
main = getcurrent()


def show(label, f, *args, **kwargs):
    try:
        print(label, "->", repr(f(*args, **kwargs)))
    except BaseException as e:
        print(label, "raises", type(e).__name__, e)


def echo(*args, **kwargs):
    while True:
        got = main.switch((args, kwargs))
        args, kwargs = ("resumed", got), {}


# The values of a switch.
for a, k in [((), {}), ((1,), {}), ((None,), {}), ((1, 2), {}), ((), {"x": 1}), ((1,), {"x": 1}),
             (((1, 2),), {}), (((),), {}), ((1, 2), {"y": 3})]:
    g = G(echo)
    show("first %r %r" % (a, k), g.switch, *a, **k)
    show("again %r %r" % (a, k), g.switch, *a, **k)
    show("to itself %r %r" % (a, k), main.switch, *a, **k)
    g.throw()
    show("dead %r %r" % (a, k), g.switch, *a, **k)

# The end of a greenlet: its result, an exception, GreenletExit.
show("result", G(lambda *a: a).switch, 1, 2)
show("no result", G(lambda: None).switch)
show("result ()", G(lambda: ()).switch)
show("result tuple", G(lambda: (1,)).switch)
show("exception", G(lambda: 1 / 0).switch)


def leave(*args):
    raise GreenletExit(*args)


show("GreenletExit", G(leave).switch)
show("GreenletExit(1)", G(leave).switch, 1)
show("GreenletExit(1, 2)", G(leave).switch, 1, 2)
show("SystemExit", G(lambda: sys.exit(3)).switch)


def interrupt():
    raise KeyboardInterrupt("k")


show("KeyboardInterrupt", G(interrupt).switch)

# throw().


def waits():
    try:
        r = main.switch("waiting")
        print("  waits got", repr(r))
    except BaseException as e:
        print("  waits caught", type(e).__name__, e.args, e.__traceback__ is not None)
        raise
    finally:
        print("  waits ends")
    return "waits returned"


class Custom(Exception):
    def __init__(self, *args):
        print("  Custom", args)
        super().__init__(*args)


for args in [(), (GreenletExit,), (GreenletExit, 5), (GreenletExit(7),), (ValueError,), (ValueError, "v"),
             (ValueError, ("v", "w")), (ValueError("made"),), (Custom,), (Custom, (1, 2)), (Custom, Custom(3)),
             (ValueError, None, None), (ValueError("made"), None)]:
    print("throw", args)
    g = G(waits)
    g.switch()
    show(" suspended", g.throw, *args)
    print(" dead", g.dead, bool(g))
    show(" dead", g.throw, *args)
    show(" not started", G(waits).throw, *args)

for args in [(1,), ("text",), (ValueError("made"), 1), (ValueError, 1, 2), (None,), (int,), (object(),)]:
    g = G(waits)
    g.switch()
    try:
        print("bad throw ->", g.throw(*args))
    except BaseException as e:
        print("bad throw", type(args[0]).__name__, len(args), "raises", type(e).__name__, str(e).split(" at 0x")[0])
    print(" dead", g.dead)
    if not g.dead:
        g.throw()
show("throw of too many", G(waits).throw, 1, 2, 3, 4)
show("throw of a keyword", lambda: G(waits).throw(typ=ValueError))

# A traceback that is passed keeps its entries.


def deep():
    raise KeyError("deep")


try:
    deep()
except KeyError as e:
    tb = e.__traceback__
g = G(waits)
g.switch()
try:
    g.throw(KeyError, "again", tb)
except KeyError as e:
    names = []
    t = e.__traceback__
    while t is not None:
        names.append(t.tb_frame.f_code.co_name)
        t = t.tb_next
    print("traceback", names)

# throw to the current greenlet raises there.
show("throw to main", main.throw, ValueError, "self")
show("throw to main, no arguments", main.throw)

# An exception that nobody catches goes up the parents, and the greenlets on
# the way end.


def inner():
    raise LookupError("from inner")


def middle():
    try:
        g_inner.switch()
    except LookupError as e:
        print("middle caught", e)
        raise RuntimeError("from middle") from e


g_middle = G(middle)
g_inner = G(inner, g_middle)
show("middle", g_middle.switch)
print(g_middle.dead, g_inner.dead)

# A greenlet that ends goes to its parent, also when another one switched to it.


def ends():
    return "ended"


def starts_other():
    r = other.switch()
    print("starts_other got", r)


other = G(ends)
s = G(starts_other)
show("the end of other", s.switch)
print("s dead", s.dead, "other dead", other.dead)
show("s goes on", s.switch, "value")

# A parent that has not started begins when its child has ended.


def begins(*args, **kwargs):
    return "began with", args, kwargs


def ends_with(what):
    if isinstance(what, BaseException):
        raise what
    return what


print(G(ends_with, G(begins)).switch("a result"))
print(G(ends_with, G(begins)).switch(GreenletExit("why")))
print(G(ends_with, G(begins)).throw())
try:
    G(ends_with, G(begins)).switch(KeyError("k"))
except KeyError as e:
    print(repr(e))
