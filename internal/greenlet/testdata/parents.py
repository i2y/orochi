# Python code in the middle of a switch: the lookup of the run of a greenlet that
# has not started, and greenlets whose class or __del__ changes.
import gc, sys, weakref
from greenlet import greenlet, getcurrent, settrace, GreenletExit

main = getcurrent()


def show(name, f, *args):
    try:
        result = f(*args)
    except BaseException as e:
        result = type(e).__name__, str(e)[:60]
    print(name, result, getcurrent() is main)


class Looks(greenlet):
    """The first lookup of run calls look."""
    look = None

    def __getattribute__(self, name):
        if name == "run":
            look, self.look = self.look, None
            if look:
                look(self)
        return super().__getattribute__(name)


def looks(look, run=lambda *args: ("run", args), parent=None):
    p = Looks(run, parent)
    p.look = look
    return p


print("- a greenlet ends, and the lookup of the run of its parent switches away")
log = []


def away(target, *args):
    def look(p):
        log.append(("dead", getcurrent().dead, bool(getcurrent()), getcurrent() is main))
        log.append(("back", target().switch(*args)))
        for i in range(20000):  # the thread is another one's by now
            log.append(i)
            log.pop()
    return look


p = looks(away(lambda: main, "from the lookup"))
c = greenlet(lambda: "result", p)
show("switch", c.switch)
print(c.dead, p.dead, bool(p), log)
total = 0
for i in range(100000):
    total += i
print(total, log)
show("the parent", p.switch, 5)
show("the child", c.switch, 6)

log.clear()
p = looks(away(lambda: main, "from the lookup"))
c = greenlet(lambda: 1 / 0, p)
show("raise", c.switch)
show("the parent", p.throw, KeyError, "k")
print(c.dead, p.dead, log)

log.clear()
other = greenlet(lambda *args: (main.switch("other", args), "end of other"))
p = looks(away(lambda: other, "from the lookup"))
c = greenlet(lambda: "result", p)
show("to a third one", c.switch)
show("the third one", other.switch, "x")
print(c.dead, p.dead, other.dead, log)

log.clear()
p = looks(away(lambda: greenlet(lambda x: x * 2), 21))
c = greenlet(lambda: "result", p)
show("to a new one that ends", c.switch)
print(c.dead, p.dead, log)

log.clear()
p = looks(away(lambda: main, "outer"))
q = looks(away(lambda: main, "inner"), parent=p)
c = greenlet(lambda: "result", q)
show("two parents", c.switch)
show("two parents", q.switch)
show("two parents", p.switch)
print(c.dead, q.dead, p.dead, log)

print("- the lookup starts or changes the greenlet")
p = looks(lambda p: print("inner", p.switch("inner")))
show("starts", p.switch, "outer")
p = looks(lambda p: setattr(p, "run", lambda *args: ("other run", args)))
show("sets run", p.switch, 1)
p = looks(lambda p: setattr(p, "parent", greenlet(lambda *args: ("new parent", args))))
show("sets parent", p.switch, 1)
p = looks(lambda p: 1 / 0)
show("raises", p.switch, 1)
show("raises once", p.switch, 1)
p = looks(lambda p: 1 / 0)
c = greenlet(lambda: "result", p)
show("raises in the parent", c.switch)
print(c.dead, p.dead)
p = looks(None, run=5)
show("not callable", p.switch, 1)
print(p.dead)


class Property(greenlet):
    @property
    def run(self):
        main.switch("from the property")
        return lambda *args: ("property", args)


p = Property()
c = greenlet(lambda: "result", p)
show("property", c.switch)
print(c.dead, p.dead)
show("property", p.switch, 1)
show("property", main.switch, 1)

print("- with a trace function")
events = []


def trace(event, args):
    events.append((event, [names.get(g, "?") for g in args]))


p = looks(away(lambda: main, "from the lookup"))
c = greenlet(lambda: "result", p)
names = {main: "main", p: "p", c: "c"}
settrace(trace)
show("switch", c.switch)
show("the parent", p.switch, 5)
settrace(None)
print(events)

print("- __del__ and the class change")


class Del(greenlet):
    def __del__(self):
        print("del", self.name, self.dead)


class Plain(greenlet):
    pass


def waits():
    try:
        main.switch("waits")
    except GreenletExit:
        print("GreenletExit")
        raise


def collect():
    for i in range(3):
        gc.collect()


def life(name, cls, before=None, after=None):
    g = cls(waits)
    g.name = name
    if before:
        before(g)
    print(name, g.switch(), g.dead)
    if after:
        after(g)
    ref = weakref.ref(g)
    del g
    collect()
    print("gone", ref() is None)


def becomes(cls):
    return lambda g: setattr(g, "__class__", cls)


life("del", Del)
life("plain", Plain)
life("del, then plain", Del, before=becomes(Plain))
life("del, then plain while it waits", Del, after=becomes(Plain))
life("plain, then del while it waits", Plain, after=becomes(Del))


class Loses(greenlet):
    def __del__(self):
        print("del of Loses")


def lose(g):
    del Loses.__del__


life("loses __del__", Loses, before=lose)
print("end")
