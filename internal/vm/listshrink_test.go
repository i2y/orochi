package vm

import "testing"

// TestListShrinkSameAsCPython checks pop, del and slice deletion, which
// resize a list down by one or more items, against CPython: the results,
// the lengths, the order, the errors, and the allocated size that
// sys.getsizeof shows (list_resize keeps the over-allocation until the list
// is under half of it).
func TestListShrinkSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def shape(l):
    return (len(l), sys.getsizeof(l))

# pop of the last item at every size: the allocated size follows list_resize
l = []
for i in range(70):
    l.append(i)
trace = []
while l:
    trace.append((l.pop(), shape(l)))
print(trace)

# pop(), pop(-1), pop(i), del l[-1], del l[i:], l.clear() and slice deletion
l = list(range(10))
print(l.pop(), l.pop(-1), l.pop(0), l.pop(3), l.pop(-2), l, shape(l))
for k in range(1, 40):
    l = list(range(40))
    del l[-1]
    del l[len(l) - k % 7:]
    print(k, shape(l), l[-3:])
l = list(range(100))
del l[10:]
print(shape(l))
del l[5:6]
print(shape(l))
l[2:3] = []
print(shape(l), l)

# a list that grows and shrinks around the over-allocation boundaries
l = []
sizes = []
for i in range(200):
    l.append(i)
    if i % 3 == 0:
        l.pop()
    sizes.append(sys.getsizeof(l))
while l:
    l.pop()
    sizes.append(sys.getsizeof(l))
print(sizes, l)

# a list without items that still has room: an empty slice of it gives the room back
for change in (lambda l: l.__delitem__(slice(0, 0)), lambda l: l.__setitem__(slice(0, 0), []), lambda l: l.__setitem__(slice(2, 5), ())):
    l = []
    l.extend(x for x in ())
    a = shape(l)
    change(l)
    print(a, shape(l))

# errors
for f in (lambda: [].pop(), lambda: [1].pop(1), lambda: [1].pop(-2), lambda: [1].pop("a"),
          lambda: [1].pop(1, 2), lambda: [1, 2].pop(1.0)):
    try:
        print(f())
    except Exception as e:
        print(type(e).__name__, e)

# subclasses overriding pop and __delitem__ are called as before
class L(list):
    def pop(self, *a):
        print("pop", a)
        return super().pop(*a)
l = L([1, 2, 3])
print(l.pop(), l.pop(0), l, shape(l))
class D(list):
    def __delitem__(self, i):
        print("del", i)
        super().__delitem__(i)
d = D([1, 2, 3])
del d[-1]
print(d)

# items popped are not kept in the list: a cycle through a popped item
import weakref
class Item: pass
l = [Item() for _ in range(5)]
refs = [weakref.ref(x) for x in l]
last = l.pop()
print(len(l), refs[4]() is last, [r() is not None for r in refs])
`)
}

// TestListShrinkClearsSlots checks that the slots a list gives up are
// emptied, so that it keeps no object alive that it no longer holds.
func TestListShrinkClearsSlots(t *testing.T) {
	ts := newTestThreadState(t)
	l := PyList_New(0)
	lv := valueOf(l)
	for i := 0; i < 20; i++ {
		if PyList_Append(ts, lv, MakeInt(int64(i+1))) != 0 {
			t.Fatal("PyList_Append")
		}
	}
	pop := func(args ...Value) Value {
		t.Helper()
		return mustOK(t, ts, list_pop(ts, lv, args))
	}
	rest := func(step string) {
		t.Helper()
		items := l.ObItem[:cap(l.ObItem)]
		for i := len(l.ObItem); i < len(items); i++ {
			if !items[i].IsNULL() {
				t.Errorf("%s: slot %d past the length %d holds %v", step, i, len(l.ObItem), items[i])
			}
		}
	}
	for l.allocated > 0 && len(l.ObItem) > 0 {
		pop()
		rest("pop")
	}
	for i := 0; i < 20; i++ {
		PyList_Append(ts, lv, MakeInt(int64(i+1)))
	}
	pop(MakeInt(3))
	rest("pop(3)")
	pop(MakeInt(0))
	rest("pop(0)")
	for len(l.ObItem) > 0 {
		pop(MakeInt(-1))
		rest("pop(-1)")
	}
}
