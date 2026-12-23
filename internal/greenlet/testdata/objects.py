# The attributes of greenlets and of the module, and the errors of both.
import copy
import gc
import pickle
import re
import sys
import weakref
import greenlet
import greenlet._greenlet
from greenlet import getcurrent, GreenletExit

G = greenlet.greenlet
main = getcurrent()


def text(v):
    return re.sub(r"0x[0-9a-f]+", "0x", v if isinstance(v, str) else repr(v))


def show(label, f, *args, **kwargs):
    try:
        print(label, "->", text(f(*args, **kwargs)))
    except BaseException as e:
        print(label, "raises", type(e).__name__, text(str(e)))


print(greenlet.__all__)
print(greenlet.__name__, greenlet.__doc__)
print(sorted(n for n in dir(greenlet._greenlet) if n != "get_tstate_trash_delete_nesting" and n[:2] != "__"))
print(greenlet._greenlet.__name__, greenlet._greenlet.__doc__, greenlet._greenlet.__package__)
print(greenlet.GREENLET_USE_GC, greenlet.GREENLET_USE_TRACING, greenlet.GREENLET_USE_CONTEXT_VARS,
      greenlet._greenlet.GREENLET_USE_STANDARD_THREADING, greenlet.CLOCKS_PER_SEC)
print(text(greenlet._C_API))
for t in (G, greenlet.error, GreenletExit, greenlet._greenlet.UnswitchableGreenlet):
    print(t, t.__mro__, t.__module__, t.__qualname__, t.__doc__)
print(type(main) is G)
# The class is not a static one in orochi, so that it has __module__ of its own.
print(sorted(set(vars(G)) - {"__doc__", "__module__"}))
print(G.__basicsize__, G.__dictoffset__, G.__weakrefoffset__, hex(G.__flags__ & (1 << 8 | 1 << 10 | 1 << 14)))
for n in ("getcurrent", "settrace", "gettrace", "error", "GreenletExit"):
    print(n, getattr(G, n) is getattr(greenlet, n), text(getattr(greenlet, n)))
for n in ("switch", "throw", "__getstate__", "run", "parent", "gr_frame", "gr_context", "dead", "_stack_saved", "__dict__"):
    print(n, text(vars(G)[n]), vars(G)[n].__doc__)
for n in ("getcurrent", "settrace", "gettrace", "enable_optional_cleanup", "get_total_main_greenlets",
          "get_pending_cleanup_count", "get_clocks_used_doing_optional_cleanup", "set_thread_local"):
    f = getattr(greenlet._greenlet, n)
    print(n, f.__module__, f.__doc__)

# repr() in each state.


def body():
    print("current", text(getcurrent()))
    print("main from another", text(main))
    main.switch()


class Sub(G):
    pass


for cls in (G, Sub):
    g = cls(body)
    print("new", text(g), bool(g), g.dead)
    g.switch()
    print("suspended", text(g), bool(g), g.dead)
    g.switch()
    print("ended", text(g), bool(g), g.dead)
print("main", text(main), bool(main), main.dead)

# Arguments of the class.
show("no arguments", lambda: G().parent is main)
show("run", lambda: G(1).run)
show("parent None", lambda: G(None, None).parent is main)
show("run None", lambda: G(None).run)
show("keywords", lambda: G(run=body, parent=main).run is body)
show("bad parent", G, body, 1)
show("bad keyword", lambda: G(x=1))
show("too many", G, 1, main, 3)
show("switch without run", G().switch)
show("switch with run None", G(None).switch)
show("throw without run", G().throw)
show("switch with run 1", G(1).switch)

# run.
g = G(body)
show("run", lambda: g.run is body)
g.run = len
show("run", lambda: g.run)
show("del run", lambda: delattr(g, "run"))
show("run after del", lambda: g.run)
g = G(body)
g.switch()
show("run of a started one", lambda: g.run)
show("set run of a started one", lambda: setattr(g, "run", 1))
g.switch()
show("run of a dead one", lambda: g.run)
show("run of main", lambda: main.run)
show("set run of main", lambda: setattr(main, "run", 1))

# parent.
show("parent of main", lambda: main.parent)
show("set parent of main", lambda: setattr(main, "parent", g))
show("del parent of main", lambda: delattr(main, "parent"))
a, b = G(body), G(body)
b.parent = a
show("cycle", lambda: setattr(a, "parent", b))
show("self", lambda: setattr(a, "parent", a))
show("parent 1", lambda: setattr(a, "parent", 1))
show("parent None", lambda: setattr(a, "parent", None))
show("del parent", lambda: delattr(a, "parent"))
print(b.parent is a, a.parent is main)

# The attributes that only read.
for n in ("dead", "gr_frame", "_stack_saved"):
    show("set " + n, lambda: setattr(a, n, 1))
    show("del " + n, lambda: delattr(a, n))

# The dict and the attributes of a program.
a.colour = "red"
print(a.__dict__, a.colour)
show("set __dict__", lambda: setattr(a, "__dict__", {"x": 1}))
print(a.__dict__, a.x)
show("set __dict__ 1", lambda: setattr(a, "__dict__", 1))
show("del __dict__", lambda: delattr(a, "__dict__"))
show("no attribute", lambda: a.colour)

# Weak references, copies, comparisons.
r = weakref.ref(a)
print(r() is a, hash(a) == hash(a), a == a, a == b, a != b)
show("order", lambda: a < b)
for f in (copy.copy, copy.deepcopy, pickle.dumps):
    show(f.__name__, f, a)
    show(f.__name__ + " of a subclass", f, Sub())
show("__getstate__", a.__getstate__)
print(gc.is_tracked(a))

# Subclasses.


class Runs(G):
    def __init__(self, n):
        super().__init__()
        self.n = n

    def run(self, x):
        self.n += x
        self.n += self.parent.switch(self.n)
        return "end %d" % self.n


s = Runs(10)
print(s.switch(1), s.switch(5), s.n, s.dead, s.run.__name__)


class Lazy(G):
    @property
    def run(self):
        print("run is looked up")
        return lambda *a: a


print(Lazy().switch(1, 2))


class Falls(G):
    def __getattribute__(self, name):
        if name == "run":
            raise AttributeError("no run here")
        return super().__getattribute__(name)


show("no run", Falls().switch)
f = Falls()
show("no run", f.throw, ValueError, "x")
print(text(f), f.dead)


class New(G):
    def __new__(cls, *args, **kwargs):
        print("__new__", args, kwargs)
        return super().__new__(cls, *args, **kwargs)

    def __init__(self, *args, **kwargs):
        print("__init__", args, kwargs)


n = New(1, 2, 3, x=4)
print(n.parent is main)
show("run of one without __init__", lambda: n.run)

# The functions of the module.
show("settrace()", greenlet.settrace)
show("settrace(1, 2)", greenlet.settrace, 1, 2)
show("gettrace", greenlet.gettrace)
show("gettrace(1)", greenlet.gettrace, 1)
show("getcurrent(1)", getcurrent, 1)
print(greenlet._greenlet.get_total_main_greenlets(), greenlet._greenlet.get_pending_cleanup_count())
print(greenlet.enable_optional_cleanup(True), type(greenlet.get_clocks_used_doing_optional_cleanup()))
print(greenlet.enable_optional_cleanup(False), greenlet.get_clocks_used_doing_optional_cleanup())
print(greenlet._greenlet.set_thread_local("k", 1))
show("set_thread_local", greenlet._greenlet.set_thread_local, "k")

print("- the module is made again")
import importlib, sys, greenlet as package
first = sys.modules["greenlet._greenlet"]
print(importlib.reload(first).greenlet is package.greenlet)
del sys.modules["greenlet._greenlet"]
second = importlib.import_module("greenlet._greenlet")
print([getattr(second, n) is getattr(package, n) for n in ("greenlet", "GreenletExit", "error", "getcurrent")])
print(second.UnswitchableGreenlet is first.UnswitchableGreenlet, second._C_API is first._C_API)
print(second.greenlet(lambda: 5, package.greenlet(lambda x: x * 2)).switch())
print(repr(package.greenlet(lambda: 1).throw(second.GreenletExit("x"))), second.get_total_main_greenlets())
del sys.modules["greenlet._greenlet"], sys.modules["greenlet"]
import greenlet as again
print(again is package, again.greenlet is package.greenlet, again.getcurrent() is package.getcurrent())
