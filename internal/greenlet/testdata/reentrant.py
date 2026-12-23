# Code that switches where a switch is under way: the attribute run, finalizers,
# container methods, sort, comparisons, repr.
import functools
import re
import sys
import greenlet
from greenlet import getcurrent, GreenletExit

G = greenlet.greenlet
main = getcurrent()


def show(label, f, *args, **kwargs):
    try:
        print(label, "->", re.sub("0x[0-9a-f]+", "0x", repr(f(*args, **kwargs))))
    except BaseException as e:
        print(label, "raises", type(e).__name__, re.sub("0x[0-9a-f]+", "0x", str(e)))


# The lookup of run starts the greenlet itself.
class Starts(G):
    count = 0

    def __getattribute__(self, name):
        if name == "run":
            Starts.count += 1
            if Starts.count == 1:
                print("  inner switch ->", self.switch("inner"))
        return super().__getattribute__(name)


def body(*args):
    print("  body", args)
    while True:
        got = main.switch(("body", args))
        print("  got", got)
        args = got


g = Starts(body)
show("outer switch", g.switch, "outer")
show("next", g.switch, "next")


# The lookup of run changes the parent.
class Moves(G):
    def __getattribute__(self, name):
        if name == "run":
            self.parent = other
        return super().__getattribute__(name)


def takes(x):
    while True:
        x = main.switch(("other took", x))


other = G(takes)
other.switch(0)
g = Moves(lambda x: x + 1)
show("the parent changes at the start", g.switch, 1)


# Switches in the middle of the interpreter's own work.
def ping(x):
    return main.switch(x)


def driver(f):
    g = G(f)
    r = [g.switch()]
    while not g.dead:
        r.append(g.switch(len(r)))
    return r


print(driver(lambda: sorted([3, 1, 2], key=ping)))


class Item:
    def __init__(self, n):
        self.n = n

    def __lt__(self, other):
        main.switch("lt")
        return self.n < other.n

    def __eq__(self, other):
        main.switch("eq")
        return self.n == other.n

    def __hash__(self):
        main.switch("hash")
        return 1

    def __repr__(self):
        return "Item(%r)" % (main.switch("repr"),)

    def __index__(self):
        return main.switch("index") * 0 + self.n

    def __iter__(self):
        main.switch("iter")
        yield from range(self.n)

    def __enter__(self):
        return main.switch("enter")

    def __exit__(self, *exc):
        main.switch("exit %s" % (exc[0] and exc[0].__name__))
        return True


print(driver(lambda: [i.n for i in sorted([Item(3), Item(1), Item(2)])]))
print(driver(lambda: len({Item(1), Item(1), Item(2)})))
print(driver(lambda: {Item(1): 1}.get(Item(1))))
print(driver(lambda: repr([Item(1), {"k": Item(2)}])))
print(driver(lambda: "%s and %r" % (Item(1), Item(2))))
print(driver(lambda: [10, 20, 30][Item(1)]))
print(driver(lambda: bytes(Item(4))) if False else driver(lambda: tuple(Item(4))))
print(driver(lambda: sum(map(ping, range(3)))))
print(driver(lambda: functools.reduce(lambda a, b: ping(a + b), [1, 2, 3])))
print(driver(lambda: re.sub("[ab]", lambda m: str(ping(m.group())), "xaybz")))
print(driver(lambda: max([1, 2, 3], key=ping)))
print(driver(lambda: type("T", (), {"x": property(lambda self: ping("get"))})().x))


def with_block():
    with Item(1) as x:
        ping("inside %r" % (x,))
        raise ValueError
    return "after"


print(driver(with_block))


def try_block():
    try:
        try:
            1 / 0
        except ZeroDivisionError:
            ping("handler")
            raise
        finally:
            ping("finally")
    except ZeroDivisionError as e:
        return repr(e), repr(sys.exception())


print(driver(try_block))


def comprehension():
    return [ping(i) for i in range(3)], {ping(i) for i in range(2)}, {i: ping(i) for i in range(2)}


print(driver(comprehension))


def generators():
    def inner():
        r = yield ping("inner")
        r = yield ping("inner 2")
        return "returned"

    def outer():
        r = yield from inner()
        yield r
    return list(outer())


print(driver(generators))


def coroutines():
    async def inner():
        return ping("awaited")

    async def outer():
        return [await inner(), await inner()]
    try:
        outer().send(None)
    except StopIteration as e:
        return e.value


print(driver(coroutines))


# Two greenlets that repr() the same list at the same time.
l = []
l.append(Item(1))
l.append(l)
a, b = G(lambda: repr(l)), G(lambda: repr(l))
print(a.switch(), b.switch())
show("a", a.switch, "a")
show("b", b.switch, "b")

# The class body, exec, eval, import and a decorator.


def class_body():
    class C:
        x = ping("x")
        y = ping("y")
    return C.x, C.y


print(driver(class_body))
print(driver(lambda: eval("ping('eval') + 1")))


def execs():
    ns = {"ping": ping}
    exec("a = ping('exec')\nb = ping(a)", ns)
    return ns["a"], ns["b"]


print(driver(execs))

# Greenlets that refer to one another and switch in a ring.
ring = []


def member(i):
    n = i
    while n < 40:
        n = ring[(i + 1) % 5].switch(n + 1)
    return n


ring.extend(G(member) for i in range(5))
order = []


def first(i):
    def f(*args):
        n = args[0] if args else i
        while n < 40:
            order.append(i)
            n = ring[(i + 1) % 5].switch(n + 1)
        return n
    return f


ring[:] = [G(first(i)) for i in range(5)]
print(ring[0].switch(0), order)
print([g.dead for g in ring])
for g in ring:
    if g:
        g.throw()
print([g.dead for g in ring])
