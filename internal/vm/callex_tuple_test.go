package vm

import "testing"

// TestCallTypeWithTuple calls types with an argument tuple: a type without a
// vectorcall passes the tuple itself to its tp_new and tp_init.
func TestCallTypeWithTuple(t *testing.T) {
	checkSameAsCPython(t, `
t = (1, 2)
class E(Exception): pass
class E2(Exception):
    def __new__(cls, *args): return super().__new__(cls, *args)
class E3(Exception):
    def __init__(self, *args, **kwargs): self.kw = kwargs
class C:
    def __init__(self, *args): self.args = args
class D:
    def __new__(cls, *args, **kwargs): return args, kwargs
class M(type):
    def __call__(cls, *args): return args is t, super().__call__(*args)
class N(Exception, metaclass=M): pass
for cls in Exception, ValueError, KeyError, StopIteration, OSError, E, E2, E3, C:
    print(cls.__name__, cls(*t).args is t, cls(*t, **{}).args is t, cls(*t).args)
print(N(*t)[0], N(*t)[1].args)
print(D(*t), D(*t, **{}), D(*t, **{'a': 1}), E3(*t, **{'a': 1}).kw)
print(dict(*(), **{'a': 1}), list(*('ab',)), type(*(1,)), type(*('X', (), {})).__name__)
import abc
class A(abc.ABC):
    @abc.abstractmethod
    def f(self): pass
def deep(n):
    class R:
        def __new__(cls, *args): return cls(*args)
    return R(*t)
for f in (lambda: E(*t, **{'a': 1}), lambda: A(*t), lambda: A(*()), lambda: object(*t), lambda: type(*t),
          lambda: list(*t), lambda: C(*t, **{'k': 1}), lambda: int(*('x',)), lambda: type(None)(*t)):
    try: print(f())
    except Exception as e: print(type(e).__name__, e)
try: deep(0)
except RecursionError as e: print('RecursionError')
`)
}
