package vm

import "testing"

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
