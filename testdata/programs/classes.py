# Classes, inheritance, properties and special methods.
class Animal:
    kind = "animal"
    count = 0

    def __init__(self, name):
        self.name = name
        Animal.count += 1

    def speak(self):
        return f"{self.name} makes a sound"

    def __repr__(self):
        return f"{type(self).__name__}({self.name!r})"

class Dog(Animal):
    kind = "dog"

    def speak(self):
        return super().speak() + " (woof)"

    @property
    def upper(self):
        return self.name.upper()

    @upper.setter
    def upper(self, value):
        self.name = value.lower()

    @staticmethod
    def static(x):
        return x * 2

    @classmethod
    def create(cls, name):
        return cls(name)

d = Dog("rex")
print(d, d.speak(), d.kind, Animal.kind, d.upper, Dog.static(21), Dog.create("max"), Animal.count)
d.upper = "FIDO"
print(d.name, isinstance(d, Animal), Dog.__mro__, Dog.__bases__, Dog.__name__, Dog.__qualname__)

class Vector:
    __slots__ = ("x", "y")

    def __init__(self, x, y):
        self.x, self.y = x, y

    def __add__(self, other):
        return Vector(self.x + other.x, self.y + other.y)

    def __mul__(self, k):
        return Vector(self.x * k, self.y * k)

    __rmul__ = __mul__

    def __eq__(self, other):
        return isinstance(other, Vector) and (self.x, self.y) == (other.x, other.y)

    def __hash__(self):
        return hash((self.x, self.y))

    def __len__(self):
        return 2

    def __getitem__(self, i):
        return (self.x, self.y)[i]

    def __iter__(self):
        yield self.x
        yield self.y

    def __bool__(self):
        return bool(self.x or self.y)

    def __repr__(self):
        return f"Vector({self.x}, {self.y})"

v = Vector(1, 2) + Vector(3, 4)
print(v, v * 2, 3 * v, v == Vector(4, 6), len(v), v[0], list(v), bool(Vector(0, 0)), {v: 1}[Vector(4, 6)])
try:
    v.z = 1
except AttributeError as e:
    print("AttributeError:", e)

class Meta(type):
    def __new__(mcls, name, bases, ns, **kw):
        ns["tag"] = kw.get("tag", "none")
        return super().__new__(mcls, name, bases, ns)

class Tagged(metaclass=Meta, tag="hello"):
    pass

print(Tagged.tag, type(Tagged).__name__)

class Base:
    def __init_subclass__(cls, **kw):
        cls.registered = kw.get("reg", False)
        super().__init_subclass__()

class Sub(Base, reg=True):
    pass

print(Sub.registered)

class A:
    def who(self): return "A"
class B(A):
    def who(self): return "B" + super().who()
class C(A):
    def who(self): return "C" + super().who()
class D(B, C):
    def who(self): return "D" + super().who()
print(D().who(), [k.__name__ for k in D.__mro__])

class Getattr:
    def __getattr__(self, name):
        return name * 2
g = Getattr()
print(g.ab, getattr(g, "xy"), hasattr(g, "q"))

class Ctx:
    def __enter__(self):
        print("enter")
        return self
    def __exit__(self, typ, val, tb):
        print("exit", typ.__name__ if typ else None, val)
        return True

with Ctx() as cm:
    raise ValueError("suppressed")
print("after with")

class Desc:
    def __set_name__(self, owner, name):
        self.name = name
    def __get__(self, obj, objtype=None):
        return f"desc {self.name} of {type(obj).__name__ if obj else None}"
class UsesDesc:
    attr = Desc()
print(UsesDesc().attr, UsesDesc.attr)
print(dir(Vector(0, 0))[:3], Vector.__dict__["__slots__"], vars(Animal("x")))
