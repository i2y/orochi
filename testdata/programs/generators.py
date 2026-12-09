# Generators, yield from, send/throw/close.
def count(n):
    i = 0
    while i < n:
        yield i
        i += 1
    return "done"

print(list(count(5)), sum(count(10)))
g = count(2)
print(next(g), next(g))
try:
    next(g)
except StopIteration as e:
    print("StopIteration", e.value)

def echo():
    received = []
    while True:
        x = yield len(received)
        if x is None:
            break
        received.append(x)
    return received

g = echo()
print(next(g), g.send("a"), g.send("b"))
try:
    g.send(None)
except StopIteration as e:
    print("returned", e.value)

def delegate():
    r = yield from count(3)
    print("inner returned", r)
    yield from "ab"

print(list(delegate()))

def catcher():
    while True:
        try:
            yield
        except ValueError as e:
            print("caught", e)

c = catcher()
next(c)
c.throw(ValueError("boom"))
c.throw(ValueError("again"))
c.close()
print(c.gi_running, c.gi_frame)

gen = (x * x for x in range(4))
print(gen.__name__, list(gen), list(gen))

def fib():
    a, b = 0, 1
    while True:
        yield a
        a, b = b, a + b

it = fib()
print([next(it) for _ in range(10)])

def closing():
    try:
        yield 1
        yield 2
    except GeneratorExit:
        print("GeneratorExit")
        raise
c = closing()
next(c)
c.close()

def bad_stop():
    yield 1
    raise StopIteration("inside")
try:
    list(bad_stop())
except RuntimeError as e:
    print("RuntimeError:", e, type(e.__cause__).__name__)

def subgen():
    x = yield "sub"
    return x * 2
def outer():
    r = yield from subgen()
    yield r
o = outer()
print(next(o), o.send(21))
print(type(count).__name__, type(count(1)).__name__, count(1).__qualname__)
