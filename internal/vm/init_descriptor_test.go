package vm

import "testing"

// TestInitDescriptor checks that a call of a class whose __init__ is not a
// function gets it from its descriptor once, also while a profile function or
// a tool of sys.monitoring watches the calls.
func TestInitDescriptor(t *testing.T) {
	checkSameAsCPython(t, `
import functools
class D:
    n = 0
    def __get__(self, obj, cls):
        D.n += 1
        print('get', D.n, type(obj).__name__, cls.__name__)
        return lambda *a, **k: print('init', a, k)
class A:
    __init__ = D()
for i in range(3): A(i, k=i)
def f(cls, *a): return cls(*a)
for i in range(3): f(A, i)
class B:
    @property
    def __init__(self): print('property'); return lambda: None
for _ in range(3): B(); f(B)
class C:
    @property
    def __init__(self): print('raises'); raise KeyError(1)
for _ in range(3):
    try: f(C)
    except KeyError as e: print(repr(e))
class E:
    __init__ = functools.partialmethod(lambda self, a, b: print(a, b), 1)
class F: __init__ = classmethod(lambda cls, *a: print(cls.__name__, a))
class G: __init__ = staticmethod(lambda *a: print(a))
for cls in E, F, G:
    for i in range(3): f(cls, i)
class H:
    def __init__(self, *a): self.a = a
def g(cls): return cls(1)
for _ in range(3): print(g(H).a)
H.__init__ = D(); g(H); g(H)
H.__init__ = lambda self, a: print('function', a); g(H); g(H)
del H.__init__
for _ in range(2):
    try: g(H)
    except TypeError as e: print(e)

import sys
D.n = 0
def calls():
    for i in range(3): f(A, i)
    for _ in range(3): f(B)
    for _ in range(3): f(H)
def H_init(self, *a): pass
H.__init__ = H_init
events = []
def name(o): return getattr(o, '__name__', type(o).__name__)
sys.setprofile(lambda frame, event, arg: events.append((event, frame.f_code.co_name, name(arg))))
calls()
sys.setprofile(None)
for e in events: print(*e)
events.clear()
mon = sys.monitoring; E = mon.events
mon.use_tool_id(1, 'test')
for event in 'CALL', 'C_RETURN', 'PY_START':
    mon.register_callback(1, getattr(E, event), lambda code, offset, *a, event=event: events.append((event, code.co_name, *map(name, a))))
mon.set_events(1, E.CALL | E.PY_START)
calls()
mon.set_events(1, 0); mon.free_tool_id(1)
for e in events: print(*e)
`)
}
