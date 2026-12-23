package vm

import (
	"runtime"
	"testing"
)

// TestListRoomSameAsCPython checks lists that grow in every way against
// CPython: sys.getsizeof shows C's over-allocation and not the room that the
// array has behind it, and the items stay what they were.
func TestListRoomSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

l, sizes = [], []
for i in range(3000):
    l.append(i)
    sizes.append(sys.getsizeof(l))
print(sizes, l == list(range(3000)))

for n in (0, 3, 15, 16, 17, 31, 40, 100, 1000):
    for k in (1, 2, 5, 40, 500):
        l = list(range(n))
        l.append(-1)
        trace = [sys.getsizeof(l)]
        for step in range(6):
            l.extend(range(k))
            trace.append(sys.getsizeof(l))
            l += (k,) * k
            trace.append(sys.getsizeof(l))
            l.extend(x for x in range(k))
            trace.append(sys.getsizeof(l))
            l[len(l) // 2:len(l) // 2] = [None] * k
            trace.append(sys.getsizeof(l))
            l.insert(1, k)
            trace.append(sys.getsizeof(l))
        print(n, k, trace, len(l), hash(tuple(l)))

# grow, shrink to less than half, grow again
l = []
trace = []
for top, bottom in ((100, 20), (300, 5), (60, 0), (1000, 400), (900, 10)):
    while len(l) < top:
        l.append(len(l))
    trace.append(sys.getsizeof(l))
    del l[bottom:]
    trace.append(sys.getsizeof(l))
    while l and len(l) > bottom // 2:
        l.pop()
    trace.append(sys.getsizeof(l))
    trace.append(sum(l))
print(trace)

# a list display and a slice grow too
a = [1, 2, 3]
b = a[:]
a.append(4)
b.append(5)
print(a, b, sys.getsizeof(a), sys.getsizeof(b))
print(sys.getsizeof([x for x in range(77)]), sys.getsizeof([*range(33), 1]))
`)
}

// TestListRoomGrowth checks that a list that grows item by item gets few new
// arrays, that the slots behind its items are empty, and that the room is
// bounded.
func TestListRoomGrowth(t *testing.T) {
	ts := newTestThreadState(t)
	l := PyList_New(0)
	arrays := 0
	var first *Value
	const n = 200000
	for i := range n {
		if PyList_Append(ts, valueOf(l), MakeInt(int64(i))) != 0 {
			t.Fatal("PyList_Append")
		}
		if &l.ObItem[0] != first {
			first = &l.ObItem[0]
			arrays++
			if l.allocated > cap(l.ObItem) || cap(l.ObItem) > max(4, 2*(i+1)) {
				t.Errorf("%d items: allocated %d, room %d", i+1, l.allocated, cap(l.ObItem))
			}
			for _, v := range l.ObItem[i+1 : cap(l.ObItem)] {
				if !v.IsNULL() {
					t.Fatalf("%d items: a slot behind them is not empty", i+1)
				}
			}
		}
	}
	if arrays > 35 {
		t.Errorf("%d appends made %d arrays", n, arrays)
	}
	for i, v := range l.ObItem {
		if !v.isSmallInt() || v.smallInt() != int64(i) {
			t.Fatalf("item %d is %v", i, v)
		}
	}
}

// TestListFromSliceRoom checks that a list made of a part of an array does not
// grow into the rest of it.
func TestListFromSliceRoom(t *testing.T) {
	ts := newTestThreadState(t)
	array := []Value{MakeInt(1), MakeInt(2), MakeInt(3), MakeInt(4), MakeInt(5), MakeInt(6), MakeInt(7), MakeInt(8)}
	l := listFromSlice(array[:2])
	if PyList_Append(ts, valueOf(l), MakeInt(9)) != 0 {
		t.Fatal("PyList_Append")
	}
	if array[2].smallInt() != 3 {
		t.Error("the append changed the array behind the list")
	}
}

// TestListRoomMemoryLimit checks that a list which grows under a limit of the
// memory gets no array larger than what is counted against the limit, that it
// raises MemoryError at the limit, and that it can be used after that.
func TestListRoomMemoryLimit(t *testing.T) {
	runtime.GC()
	prev := PyMem_SetMemoryLimit(noMemoryLimit)
	t.Cleanup(func() { PyMem_SetMemoryLimit(prev) })
	PyMem_SetMemoryLimit(PyMem_GetMemoryInUse() + 256<<20)

	ts := newTestThreadState(t)
	l := PyList_New(0)
	for i := range 100000 {
		if PyList_Append(ts, valueOf(l), MakeInt(int64(i))) != 0 {
			t.Fatal("PyList_Append")
		}
		if size := cap(l.ObItem) * sizeofValue; size >= memLargeAlloc && cap(l.ObItem) != l.allocated {
			t.Fatalf("%d items: room for %d, %d are counted", i+1, cap(l.ObItem), l.allocated)
		}
	}

	PyMem_SetMemoryLimit(noMemoryLimit)
	l, ts = nil, nil
	runtime.GC()
	PyMem_SetMemoryLimit(PyMem_GetMemoryInUse() + 64<<20)
	stdout, stderr, status := runOrochi(`
l = []
try:
    while True:
        l.append(None)
except MemoryError:
    print('MemoryError', 1_000_000 < len(l) < 4_500_000)
n = len(l)
del l[1000:]
print(n > len(l), len(l), set(l))
for i in range(200_000):
    l.append(i)
print(len(l), sum(l[1000:]))
`)
	if stdout != "MemoryError True\nTrue 1000 {None}\n201000 19999900000\n" || stderr != "" || status != 0 {
		t.Errorf("status %d\nstdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
}

// TestListRoomShrinks checks that a list that has grown gives its array back
// when it shrinks, however it does.
func TestListRoomShrinks(t *testing.T) {
	ts := newTestThreadState(t)
	for _, n := range []int{33, 60, 100, 1000, 5000, 100000} {
		for name, shrink := range map[string]func(lv Value, to int) int{
			"pop": func(lv Value, to int) int {
				for len(asList(lv).ObItem) > to {
					if list_pop(ts, lv, nil).IsNULL() {
						return -1
					}
				}
				return 0
			},
			"del of a slice": func(lv Value, to int) int {
				return PyList_SetSlice(ts, lv, to, len(asList(lv).ObItem), NULL)
			},
			"clear": func(lv Value, to int) int { return PyList_Clear(ts, lv) },
		} {
			l := PyList_New(0)
			for i := range n {
				if PyList_Append(ts, valueOf(l), MakeInt(int64(i))) != 0 {
					t.Fatal("PyList_Append")
				}
			}
			to := n / 5
			if shrink(valueOf(l), to) != 0 {
				t.Fatal(name)
			}
			if most := max(LIST_SMALL_ALLOCATED, 3*to); cap(l.ObItem) > most {
				t.Errorf("%s from %d to %d items: the array has room for %d", name, n, len(l.ObItem), cap(l.ObItem))
			}
		}
	}
}
