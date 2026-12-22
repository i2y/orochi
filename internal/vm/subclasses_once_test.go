package vm

import "testing"

// TestSubclassesOnce checks that a class is once in the __subclasses__() of a
// base, whatever an mro() of its metaclass does with the bases.
func TestSubclassesOnce(t *testing.T) {
	checkSameAsCPython(t, `
import threading
class M(type):
    def mro(cls):
        if hook: hook.pop()(cls)
        seen = []
        for k in super().mro() if not twice else [cls, *cls.__bases__[0].__mro__]:
            if k not in seen: seen.append(k)
        return seen
hook = []; twice = False
def names(k): return [s.__name__ for s in k.__subclasses__()]
class A(metaclass=M): pass
class B(metaclass=M): pass

def same(cls): cls.__bases__ = cls.__bases__
hook.append(same)
class C(A): pass
print(names(A), C.__bases__, C.__mro__)
def other(cls): cls.__bases__ = (B,)
hook.append(other)
class D(A): pass
print(names(A), names(B), D.__bases__, D.__mro__)
hook.append(same); C.__bases__ = (B,)
print(names(A), names(B), C.__bases__)
hook.append(other); C.__bases__ = (A,)
print(names(A), names(B), C.__bases__)
C.__bases__ = (A, B); print(names(A), names(B)); C.__bases__ = (A,); print(names(A), names(B))

twice = True
try: E = M('E', (A, A), {})
except TypeError as e: print(e)
else: print(names(A), names(B), E.__bases__)
twice = False

inside, done = threading.Event(), threading.Event()
def wait(cls): inside.set(); done.wait(30)
hook.append(wait)
def assign(): C.__bases__ = (B,)
t = threading.Thread(target=assign); t.start(); inside.wait(30)
C.__bases__ = (B, A)
done.set(); t.join()
print(names(A), names(B), C.__bases__, C.__mro__)
C.__bases__ = (B,); print(names(A), names(B))
`)
}
