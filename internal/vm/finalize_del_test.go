package vm

import "testing"

// TestFinalizeDelAfterCollectSameAsCPython: __del__ runs for an object that
// was dropped, when gc.collect() returns, once.
func TestFinalizeDelAfterCollectSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc
class A:
    def __init__(self, n): self.n = n
    def __del__(self): print("del", self.n)
a = A(1)
del a
gc.collect()
print("collected")
gc.collect()
print("collected again")
# an object made and dropped in a function
def f():
    A(2)
    x = A(3)
    return 1
f()
gc.collect()
print("collected f")
# a subclass inherits __del__, a metaclass instance and a slotted class have one
class B(A): pass
class S:
    __slots__ = ("n",)
    def __init__(self): self.n = 4
    def __del__(self): print("del slots", self.n)
b = B(5); s = S()
del b, s
gc.collect()
print("collected subclass")
class L(list):
    def __del__(self): print("del list", len(self))
l = L([1, 2, 3])
del l
gc.collect()
class D(dict):
    def __del__(self): print("del dict", len(self))
d = D(a=1)
del d
gc.collect()
class T(tuple):
    def __del__(self): print("del tuple", len(self))
tt = T((1, 2))
del tt
gc.collect()
class I(int):
    def __del__(self): print("del int", int(self))
i = I(7)
del i
gc.collect()
class St(str):
    def __del__(self): print("del str", str(self))
st = St("abc")
del st
gc.collect()
`)
}

// TestFinalizeDelResurrectionSameAsCPython: a __del__ that stores the object
// somewhere keeps it alive (and its weak references), __del__ is not called
// again when it dies a second time, and gc.is_finalized says so.
func TestFinalizeDelResurrectionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
storage = []
class Lazarus:
    count = 0
    def __del__(self):
        Lazarus.count += 1
        storage.append(self)
lz = Lazarus()
wr = weakref.ref(lz)
print(gc.is_finalized(lz))
del lz
gc.collect()
print(Lazarus.count, len(storage), wr() is storage[0], gc.is_finalized(storage[0]))
storage.clear()
gc.collect()
print(Lazarus.count, len(storage), wr())
# resurrected twice is finalized once, however many times it dies
class Twice:
    def __del__(self):
        print("del Twice")
        keep.append(self)
keep = []
t = Twice()
del t
gc.collect()
obj = keep.pop()
del obj
gc.collect()
gc.collect()
print("end", len(keep))
`)
}

// TestFinalizeDelExceptionSameAsCPython: an exception in __del__ goes to
// sys.unraisablehook, and the interpreter goes on.
func TestFinalizeDelExceptionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys
seen = []
def hook(u):
    seen.append((u.exc_type.__name__, str(u.exc_value), u.err_msg.split(" at 0x")[0], u.object, u.exc_traceback is not None))
sys.unraisablehook = hook
class A:
    def __del__(self): raise ValueError("boom")
a = A()
del a
gc.collect()
print(seen)
class B:
    def __del__(self): 1 / 0
b = B()
del b
gc.collect()
print(seen[1:])
# __del__ is not callable
class C:
    __del__ = 5
c = C()
del c
gc.collect()
print(seen[2:])
# an exception being handled is not disturbed by a finalizer
class D:
    def __del__(self):
        try:
            raise KeyError("inside")
        except KeyError:
            pass
d = D()
try:
    raise RuntimeError("outer")
except RuntimeError:
    del d
    gc.collect()
    print(sys.exception())
`)
}

// TestFinalizeDelWeakrefOrderSameAsCPython: __del__ runs before the callbacks
// of the weak references to the object, and sees them alive.
func TestFinalizeDelWeakrefOrderSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
log = []
class A:
    def __del__(self):
        log.append(("del", wr() is self, wr2() is self, proxy.n, d.get("k") is self))
    n = 1
a = A()
wr = weakref.ref(a, lambda w: log.append(("callback", w() is None, "del" in [x[0] for x in log])))
wr2 = weakref.ref(a)
proxy = weakref.proxy(a)
d = weakref.WeakValueDictionary()
d["k"] = a
fin = weakref.finalize(a, log.append, "finalize")
del a
gc.collect()
print(log)
print(wr(), wr2(), list(d), fin.alive)
try:
    proxy.n
except ReferenceError as e:
    print("ReferenceError", e)
# a weak reference made in __del__ of the object, and one to an object that
# __del__ resurrects
class B:
    def __del__(self):
        log2.append(weakref.ref(self, lambda w: log2.append("late callback")))
        keep2.append(self)
log2 = []
keep2 = []
def part_b():
    b = B()
    return weakref.ref(b, lambda w: log2.append("callback"))
wb = part_b()
gc.collect()
print(log2[:1] == [], len(keep2), wb() is keep2[0])
keep2.clear()
gc.collect()
print(log2[0:0], sorted(x for x in log2 if isinstance(x, str)), wb())
`)
}

// TestFinalizeDelChainSameAsCPython: an object that holds another with a
// __del__ finalizes it too, by the time gc.collect() returns.
func TestFinalizeDelChainSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc
log = []
class Node:
    def __init__(self, name, child=None): self.name = name; self.child = child
    def __del__(self): log.append(self.name)
n = Node("top", Node("middle", Node("bottom")))
del n
gc.collect()
print(sorted(log), len(log))
log.clear()
# a __del__ that makes another object whose __del__ runs
class Maker:
    def __del__(self):
        log.append("maker")
        Maker2()
class Maker2:
    def __del__(self): log.append("maker2")
Maker()
gc.collect()
print(log)
# a __del__ that calls gc.collect()
class Collector:
    def __del__(self):
        log.append("collector start")
        gc.collect()
        log.append("collector end")
log.clear()
Collector()
gc.collect()
print(log)
`)
}

// TestFinalizeDelThreadsSameAsCPython: objects dropped by other threads are
// finalized (CPython runs __del__ in the thread that drops the object; orochi
// in the thread that next reaches a safe point, so what runs where is not
// compared).
func TestFinalizeDelThreadsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, threading
log = []
class A:
    def __init__(self, n): self.n = n
    def __del__(self): log.append(self.n)
def work(n):
    a = A(n)
    del a
ts = [threading.Thread(target=work, args=(i,)) for i in range(5)]
for t in ts: t.start()
for t in ts: t.join()
gc.collect()
print(sorted(log))
# an object kept by a thread's frame until the thread ends
ev = threading.Event()
def hold():
    a = A(10)
    ev.wait()
th = threading.Thread(target=hold); th.start()
gc.collect()
print(sorted(log))
ev.set(); th.join()
gc.collect()
print(sorted(log))
# gc.collect() in a thread finalizes what the main thread dropped
b = A(20)
del b
r = []
def collect():
    gc.collect()
    r.append(sorted(log))
th = threading.Thread(target=collect); th.start(); th.join()
print(r[0][-1], sorted(log)[-1])
`)
}

// TestFinalizeGCDisabledSameAsCPython: gc.collect() finalizes when the
// collector is disabled, and so does the finalization at exit.
func TestFinalizeGCDisabledSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc
gc.disable()
class A:
    def __del__(self): print("del")
a = A()
del a
gc.collect()
print("collected")
b = A()
`)
}
