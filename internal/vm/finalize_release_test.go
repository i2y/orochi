package vm

import "testing"

// TestReprDoesNotPinObjectSameAsCPython: taking the repr of an object does
// not keep it alive (Py_ReprLeave left the object in the unused slot of the
// repr stack, so a file whose repr had been taken was never collected and
// finalized).
func TestReprDoesNotPinObjectSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class C: pass
def f():
    c = C()
    repr(c)
    return weakref.ref(c)
wr = f()
gc.collect()
print(wr() is None)
class R:
    def __repr__(self): return "R" + repr([self])
def g():
    r = R()
    try:
        repr(r)
    except RecursionError:
        pass
    return weakref.ref(r)
class L(list): pass
def h():
    l = L()
    l.append(l)
    repr(l)
    return weakref.ref(l)
wr = g()
gc.collect()
print(wr() is None)
wr = h()
gc.collect()
print(wr() is None)
`)
}
