# What a greenlet has of its own: frames, the handled exception, the context,
# the depth of the recursion; and what the thread keeps.
import contextvars
import sys
import threading
import greenlet
from greenlet import getcurrent

G = greenlet.greenlet
main = getcurrent()


def names(frame):
    out = []
    while frame is not None:
        out.append(frame.f_code.co_name)
        frame = frame.f_back
    return out


def show(label, f, *args, **kwargs):
    try:
        print(label, "->", repr(f(*args, **kwargs)))
    except BaseException as e:
        print(label, "raises", type(e).__name__, str(e).split(" at 0x")[0])


# Frames.


def leaf(n):
    if n:
        return leaf(n - 1)
    print("inside", names(sys._getframe()), getcurrent().gr_frame, main.gr_frame.f_code.co_name)
    main.switch("suspended")
    return "leaf"


def top():
    local = 5
    r = leaf(2)
    local += 1
    return r


def calls(g):
    return g.switch()


g = G(top)
print("gr_frame of a new one", g.gr_frame)
print(calls(g))
print(names(g.gr_frame), g.gr_frame.f_lineno - leaf.__code__.co_firstlineno, g.gr_frame.f_back.f_back.f_back.f_locals)
print(g.switch(), g.gr_frame, main.gr_frame)
show("getframe", lambda: G(lambda: sys._getframe(5)).switch())
print("current frames", names(sys._current_frames()[threading.get_ident()]))

# Generators that run in different greenlets.


def gen():
    for i in range(3):
        print("gen", i, names(sys._getframe()))
        main.switch("from gen %d" % i)
        yield i


def drive(it):
    return list(map(str, it))


it = gen()
g = G(drive)
print(g.switch(it))
show("a generator that runs elsewhere", next, it)
print(names(g.gr_frame), it.gi_running)
print(g.switch())
print(g.switch())
print(g.switch())

# The exception that is handled belongs to the greenlet.


def reraises():
    raise


def handles():
    print("handled in the new one", sys.exc_info()[0], sys.exception())
    try:
        raise KeyError("child")
    except KeyError:
        main.switch("in the handler")
        print("handled after the switch", repr(sys.exception()))
        try:
            raise ValueError("second")
        except ValueError as e:
            print("context", repr(e.__context__))
    print("handled after the handler", sys.exception())
    show("raise", reraises)


g = G(handles)
try:
    raise OSError("main")
except OSError:
    print(g.switch())
    print("handled in main", repr(sys.exception()))
    g.switch()
    print("handled in main", repr(sys.exception()))


def raises_in_child():
    raise LookupError("child")


try:
    try:
        raise OSError("main")
    except OSError:
        G(raises_in_child).switch()
except LookupError as e:
    print("context across greenlets", repr(e.__context__))

# Inside a generator that handles one.


def gen2():
    try:
        raise TypeError("gen")
    except TypeError:
        main.switch("gen2 waits")
        yield repr(sys.exception())


g = G(lambda: next(gen2()))
try:
    raise OSError("outer")
except OSError:
    print(g.switch())
    print(repr(sys.exception()))
    print(g.switch())
    print(repr(sys.exception()))

# Contexts.
var = contextvars.ContextVar("var", default="default")
var.set("main")


def reads():
    print("context of the new one", var.get(), getcurrent().gr_context is None)
    var.set("child")
    print(type(getcurrent().gr_context).__name__)
    main.switch()
    print("after the switch", var.get())


g = G(reads)
print("gr_context", g.gr_context)
g.switch()
print("main has", var.get(), g.gr_context[var], len(g.gr_context))
g.switch()
print("dead", g.gr_context[var])
g = G(reads)
g.gr_context = contextvars.copy_context()
g.switch()
print("main has", var.get(), g.gr_context[var])
g.gr_context = None
show("the next read", g.switch)
show("bad context", lambda: setattr(g, "gr_context", 1))
show("del context", lambda: delattr(g, "gr_context"))
print(main.gr_context[var])


def switches_inside():
    var.set("inside")
    ctx2 = contextvars.copy_context()
    ctx2.run(main.switch, "in ctx2")
    print("back in", var.get())
    return "x"


g = G(switches_inside)
print(g.switch(), var.get())
print(g.switch(), var.get())
ctx = contextvars.copy_context()
g = G(lambda: ctx.run(main.switch, "entered"))
print(g.switch())
show("a context that another greenlet entered", ctx.run, print)
g.switch()
show("the context again", ctx.run, print, "entered again")
main.gr_context = ctx
print(main.gr_context is ctx)
main.gr_context = None
print(main.gr_context, var.get())

# The recursion depth: each greenlet starts at the depth of the one that
# starts it.
sys.setrecursionlimit(200)


def depth(n=0):
    try:
        return depth(n + 1)
    except RecursionError:
        return n


def down(n, f):
    return down(n - 1, f) if n else f()


whole = depth()
print("a new greenlet has less", G(depth).switch() < whole)
print("deeper", down(50, lambda: G(depth).switch()) + 45 < whole)


def parks():
    down(100, lambda: main.switch())
    return depth()


g = G(parks)
g.switch()
print("main has its own", depth() == whole)
print("and the other its own", abs(g.switch() - whole) < 5, depth() == whole)


def chain(n):
    if n == 0:
        return "bottom"
    return G(chain).switch(n - 1)


print(chain(20))
show("a chain that is too long", chain, 400)
print(depth() == whole)


# The limit is that of the interpreter, also for a greenlet that waits.
g, h = G(parks), G(parks)
g.switch()
sys.setrecursionlimit(400)
print("a higher limit", abs(g.switch() - whole - 200) < 5)
h.switch()
sys.setrecursionlimit(200)
print("a lower limit", abs(h.switch() - whole) < 5, depth() == whole)
