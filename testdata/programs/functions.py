# Functions, closures and decorators.
def f(a, b=2, *args, c, d=4, **kwargs):
    return (a, b, args, c, d, kwargs)

print(f(1, c=3))
print(f(1, 2, 3, 4, c=5, e=6))
print(f(*[1, 2], **{"c": 3, "z": 0}))

def pos_only(a, b, /, c):
    return a + b + c

print(pos_only(1, 2, c=3))
for call in (lambda: f(), lambda: f(1), lambda: f(1, c=1, c2=2, **{"c": 3}), lambda: pos_only(a=1, b=2, c=3)):
    try:
        call()
    except TypeError as e:
        print("TypeError:", e)

def counter():
    count = 0
    def inc(step=1):
        nonlocal count
        count += step
        return count
    return inc

c = counter()
c(); c(); print(c(10))

def deco(fn):
    def wrapper(*a, **k):
        return "<" + str(fn(*a, **k)) + ">"
    wrapper.__name__ = fn.__name__
    return wrapper

@deco
def greet(name):
    return "hi " + name

print(greet("bob"), greet.__name__)
square = lambda x: x * x
print(list(map(square, range(5))), square.__name__)

def fib(n):
    return n if n < 2 else fib(n - 1) + fib(n - 2)

print(fib(20))
G = 1
def use_global():
    global G
    G += 1
    return G
print(use_global(), G)

def kwonly(*, a, b=2):
    return a, b
print(kwonly(a=1), kwonly(b=3, a=4))

def recursion(n):
    return recursion(n + 1)
try:
    recursion(0)
except RecursionError as e:
    print("RecursionError:", e)

def defaults(x=[]):
    x.append(1)
    return x
print(defaults(), defaults())
print(f.__name__, f.__qualname__, f.__defaults__, f.__kwdefaults__, f.__code__.co_argcount, f.__code__.co_kwonlyargcount)

def outer():
    def inner():
        return "inner"
    return inner.__qualname__
print(outer())
