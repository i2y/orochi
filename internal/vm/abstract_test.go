package vm

// Differential tests of the abstract object operations (abstract.go).

import "testing"

// TestItemDeletionUnsupported checks the messages of the item operations that
// a type lacks: an instance of a Python class has the sequence methods, all
// empty, so del o[0] names the item deletion of a sequence.
func TestItemDeletionUnsupported(t *testing.T) {
	checkSameAsCPython(t, `
def show(f, *a, **k):
    try:
        print('ok', repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)

import operator

class A: pass
class B(int): pass
class C(A): __slots__ = ()
class D:
    def __getitem__(self, i): return i
class E(tuple): pass
class I:
    def __index__(self): return 0
class BadIndex:
    def __index__(self): return 'x'

def delitem(o, k):
    del o[k]

for o in (A(), B(), C(), D(), E(), 5, 2.5, None, object(), len, A, int,
          Exception(), (1,), 'a', b'a', range(3), frozenset(), {1}, 1j, iter([])):
    for k in (0, -1, 2**70, I(), BadIndex(), 'x', None, 1.5, slice(1)):
        print(type(o).__name__, type(k).__name__)
        show(operator.delitem, o, k)
        show(delitem, o, k)
        show(operator.setitem, o, k, 1)
`)
}
