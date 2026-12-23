package vm

import (
	"fmt"
	"testing"
)

// TestSuperMethodOfAClass covers super().name(...) where the object is a
// class: a function that super() finds there is not bound to the class.
func TestSuperMethodOfAClass(t *testing.T) {
	checkSameAsCPython(t, `
import enum

class A:
    def __new__(cls, v): return v
    def f(self): return self
    @classmethod
    def c(cls): return cls
    @staticmethod
    def s(*a): return a
class B(A): pass
# __new__ as a plain function in the dict of the class: super().__new__ is
# the function, not a method.
B.__new__ = A.__new__
class C(B):
    def __new__(cls, v): return super().__new__(cls, v)
    def g(self): return super().f(), super().c(), super().s(self), super().f, super().s
    @classmethod
    def h(cls): return super().f(cls), super().c(), super().s(cls), super().f, super().c
    @classmethod
    def bad(cls): return super().f()
class G(C):
    def __getattr__(self, name): return name
    def g(self): return super().f(), super().c(), super().s(self), super().f, super().s
class M(type):
    def f(cls): return cls
class N(M):
    def g(cls): return super().f(), super().mro()
class D(metaclass=N): pass
for i in range(3):
    print(C(1), C.h()[:3] == (C, C, (C,)), D.g())
    for K in C, G:
        o = object.__new__(K)
        r = o.g()
        print(r[0] is o, r[1], r[2] == (o,), type(r[3]), type(r[4]))
    try:
        C.bad()
    except TypeError as e:
        print(e)
for E in enum.Enum, enum.IntEnum, enum.Flag, enum.IntFlag, enum.StrEnum:
    try:
        class BadSuper(E):
            def __new__(cls, value):
                return super().__new__(cls, value)
            failed = 1
    except Exception as e:
        print(type(e).__name__, e, type(e.__context__))
`)
}

// TestSuperOfClassMethodCall checks calls super().f(...) of a super object
// bound to a class: a plain function found in the MRO is called without the
// class, as LOAD_SUPER_ATTR_METHOD asks for an unbound method only for an
// object whose tp_getattro is PyObject_GenericGetAttr.
func TestSuperOfClassMethodCall(t *testing.T) {
	checkSameAsCPython(t, `
class A:
    def __new__(cls, *args): return args
    def __init_subclass__(cls):
        if '__new__' not in cls.__dict__:
            cls.__new__ = cls.__new__
class B(A): pass
class C(B):
    def __new__(cls, *args): return super().__new__(cls, *args)
print(C(), C(1, 2))

class P:
    def f(*args, **kwargs): return args, kwargs
    @staticmethod
    def s(*args): return args
    @classmethod
    def c(*args): return args
    def __str__(self): return 'P'
class Q(P):
    @classmethod
    def f(cls, *args): return super().f(*args, k=1)
    @classmethod
    def g(cls): return super().f(cls), super().s(cls), super().c(1), super().f
    @staticmethod
    def h(o): return super(Q, o).f(1), super(Q, o).s(1), super(Q, o).c(1)
    def i(self): return super().f(1), super().s(1), super().c(1)
print(Q.f(), Q.f(1), Q.g()[:3], Q.g()[3] is P.__dict__['f'])
print(Q.h(Q))
q = Q()
print(len(q.i()[0][0]), q.i()[1:], len(Q.h(q)[0][0]))

class M(type):
    def m(*args): return len(args)
    def __setattr__(cls, name, value): super().__setattr__(name, value)
class N(M):
    def m(cls, *args): return super().m(*args)
class T(metaclass=N): pass
T.x = 1
print(T.x, T.m(), T.m(1), super(N, T).m(1))

m = M('m', (M,), {})
super(M, type(m)).__setattr__(m, 'bar', 1)  # a slot wrapper of type
print(m.bar)
super(M, m).__setattr__(m, 'bar', 2)
print(m.bar)

class G(P):  # tp_getattro is not PyObject_GenericGetAttr
    def __getattr__(self, name): return name
    def f(self, *args): return super().f(*args)
g = G()
print(g.f(1)[0][0] is g, len(g.f(1)[0]))
class H(P):
    def __getattribute__(self, name): return object.__getattribute__(self, name)
    def f(self, *args): return super().f(*args)
h = H()
print(h.f(1)[0][0] is h, len(h.f(1)[0]))
class F:  # descriptors of another type
    u = str.upper
    n = str.__len__
class F1(F):
    def u(self): return super().u()
    def n(self): return super().n()
class F2(F1):
    def __getattr__(self, name): return name
    def u(self): return super().u(), super(F1, self).u()
    def v(self): return super(F1, self).u()
    def w(self): return super(F1, self).n()
for f in F1().u, F2().u, F2().v, F2().n, F2().w:
    try: print(f())
    except TypeError as e: print(e)
for f in lambda: super(Q, Q).f(self=1), lambda: super(Q, Q).__str__(), lambda: super(Q, 1).f():
    try: print(f())
    except TypeError as e: print(e)
`)
}

// superInComprehension calls super() without arguments in comprehensions whose
// variable has the name of the first argument. %[1]s is what the methods do
// before, and %[2]s what a function made in a comprehension returns.
const superInComprehension = `
import types
class B:
    def m(self): return 'm of ' + type(self).__name__
class C(B):
    def values(self, *a):
        %[1]s
        return [super() for self in a]
    def methods(self, *a):
        %[1]s
        return [super().m() for self in a], super().m(), type(self).__name__
    def bound(self, *a):
        %[1]s
        return [super().m for self in a][-1](), super().m()
    def filtered(self, *a):
        %[1]s
        return [type(self).__name__ for self in a if super().m()], {type(super()).__name__ for self in a}
    def dicts(self, *a):
        %[1]s
        return {type(self).__name__: super().m() for self in a}, type(super()).__name__
    def nested(self, *a):
        %[1]s
        r = [[type(super().m()) for self in (self, a[0])] for self in a]
        return r, [super().m() for x in a], [(super().m(), [super().m() for self in a]) for self in a], super().m()
    def inner(self, *a):
        %[1]s
        return [x for self in a for x in [super().m()]], [super().m() for x in [super().m()] for self in a]
    def captures(self, *a):
        %[1]s
        r = [(lambda: type(self).__name__, super().m()) for self in a]
        return [(f(), x) for f, x in r], super().m()
    def captures_nested(self, *a):
        %[1]s
        return [(lambda: %[2]s, [super().m() for self in a], super().m())[1:] for self in a], super().m()
    def after(self, *a):
        %[1]s
        try:
            [super() for self in a]
        except TypeError as e:
            return str(e), super().m()
        return super().m()
    def generator(self, *a):
        %[1]s
        return list(super() for self in a)
    def yields(self, *a):
        %[1]s
        def g(self=self):
            %[1]s
            yield [super().m() for self in a]
            yield super().m()
        return list(g())
    def loop(self, *a):
        %[1]s
        for x in a:
            r = [super().m() for self in a], super().m()
        return r
    def deleted(self, *a):
        %[1]s
        del self
        return super()
    def deleted_before(self, *a):
        %[1]s
        del self
        r = [super().m() for self in a]
        try: return r, super()
        except RuntimeError as e: return r, str(e)
    def assigned(self, *a):
        %[1]s
        self = a[0]
        return super().m(), [super().m() for self in a]
    def in_class(self, *a):
        %[1]s
        class D:
            r = [self for self in a]
            super()
    def second(self, x, *a):
        %[1]s
        return [super().m() for x in a], x is not None
class D(C): pass
o = D()
class Meta(type): pass
values = {
    'objects': (D(), C()), 'float': (1.5,), 'int': (3,), 'large': (10 ** 30,), 'text': ('text',), 'none': (None, o),
    'type': (D, C), 'tuple': ((o,),), 'function': (len, print), 'nothing': (),
}
for name in [n for n, f in C.__dict__.items() if isinstance(f, types.FunctionType)]:
    for what, a in values.items():
        if what == 'none' and name not in ('values', 'generator'):
            continue  # CPython's error of super().m depends on whether it has specialized the instruction
        try:
            r = getattr(o, name)(*a)
            if name in ('values', 'generator'): r = [(x.__thisclass__, x.__self__ is y) for x, y in zip(r, a)]
        except Exception as e: r = type(e).__name__, str(e)
        print(name, what, r)
`

// TestSuperInComprehensionOfCapturedArgument checks super() in a comprehension
// that names its variable as the first argument: it takes the value of the
// variable, whether or not a closure captures the argument. CPython is asked for
// the second only, as for the first it takes the value for a cell.
func TestSuperInComprehensionOfCapturedArgument(t *testing.T) {
	plain := fmt.Sprintf(superInComprehension, "pass", "0")
	checkSameAsCPython(t, plain)
	want, stderr, code := runOrochi(plain)
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr)
	}
	got, stderr, code := runOrochi(fmt.Sprintf(superInComprehension, "h = lambda: self", "self"))
	if code != 0 {
		t.Fatalf("with a closure: exit code %d: %s", code, stderr)
	}
	if got != want {
		t.Errorf("with a closure:\n%s\nwithout:\n%s", got, want)
	}
}
