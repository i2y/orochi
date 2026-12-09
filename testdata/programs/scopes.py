# Scopes, closures and comprehensions.
x = "global"

def outer():
    x = "enclosing"
    def inner():
        return x
    return inner()

print(outer(), x)

def make_adders():
    return [lambda n, i=i: n + i for i in range(3)]

print([f(10) for f in make_adders()])
funcs = [lambda: i for i in range(3)]
print([f() for f in funcs])

class C:
    attr = 1
    values = [attr * 2 for _ in range(2)] if False else None
    def method(self):
        return attr_lookup()

def attr_lookup():
    return "module-level"

print(C().method(), C.attr)

def counter_factory():
    count = 0
    def increment():
        nonlocal count
        count += 1
        return count
    def get():
        return count
    return increment, get

inc, get = counter_factory()
inc(); inc()
print(get())

def gen_scope():
    y = 10
    return list(y + z for z in range(3))

print(gen_scope())
matrix = [[i * j for j in range(4)] for i in range(3)]
print(matrix, [row[1] for row in matrix], {i: [j for j in range(i)] for i in range(3)})
print([(a, b) for a in range(3) for b in range(a) if (a + b) % 2])
print(sum(x * x for x in range(10)), any(c.isupper() for c in "abC"))

def deco_with_args(prefix):
    def deco(fn):
        def wrapped(*a):
            return prefix + fn(*a)
        return wrapped
    return deco

@deco_with_args(">> ")
def shout(s):
    return s.upper()

print(shout("hi"))

class Outer:
    class Inner:
        def where(self):
            return type(self).__qualname__
    def make(self):
        return self.Inner()

print(Outer().make().where())

def default_eval_time(items=[]):
    items.append(len(items))
    return items

default_eval_time(); print(default_eval_time())
y = 5
def shadow():
    y = 1
    def f():
        return y
    y = 2
    return f()
print(shadow())

def del_local():
    v = 1
    del v
    try:
        return v
    except UnboundLocalError as e:
        return str(e)
print(del_local())
try:
    exec_free = lambda: undefined_thing
    exec_free()
except NameError as e:
    print(e)
