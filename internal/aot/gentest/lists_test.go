package gentest_test

// The stops of the operations on lists and tuples (the module lists of the
// corpus), and a list that the code a compiled loop calls changes while the
// loop iterates over it.

import (
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/bytecode"
)

// checkStopKinds fails the test unless each case counted a stop of its kind in
// its function: checkStops counts the stops by instruction, and one
// instruction may stop with several kinds.
func checkStopKinds(t *testing.T, c counts, cases []stopCase) {
	t.Helper()
	for _, sc := range cases {
		if n := c.kinds[funcIndex(sc.module+"."+sc.name)][sc.kind]; n == 0 {
			t.Errorf("%s.%s did not stop with %s: %s", sc.module, sc.name, sc.kind, kindsOf(c, funcIndex(sc.module+"."+sc.name)))
		}
	}
}

// TestStopsLists checks the stops of the reads and stores of lists and
// tuples: an index out of range (GetItem of a list and of a tuple,
// StoreItem), an item of another type (at GetItem, ForIter of a list and of
// a tuple, and UnpackSequence) and an unpacking of another length. The
// interpreter goes on from the instruction, with the interpreter's result
// or exception, and the list is the interpreter's.
func TestStopsLists(t *testing.T) {
	out, c := kernelCompare(t, `
import traceback
import lists

def show(label, f, *lists_):
    try:
        r = f()
    except Exception as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, repr(r), *lists_)

class LS(list):
    pass

xs = [1]
show('index', lambda: lists.get_i([1, 2], 5))
show('index negative', lambda: lists.get_t((1,), -2))
show('index store', lambda: lists.set_i(xs, 3, 0), xs)
show('index negative store', lambda: lists.set_i(xs, -1, 7), xs)
show('item get', lambda: lists.get_i([1, 2.5], 1))
show('item get big', lambda: lists.get_f([1.0, 2**70], 1))
show('item get bool', lambda: lists.get_b([True, 0], 1))
show('item for', lambda: lists.sum_l([1, 2, 2**70, 3]))
show('item for bool', lambda: lists.count_true([True, 1, False, True]))
show('item for tuple', lambda: lists.sum_t((1, 2.5, 3)))
show('item unpack', lambda: lists.unpack2([1, 2.0]))
show('item unpack tuple', lambda: lists.unpack_b((True, None)))
show('unpack length', lambda: lists.unpack2([1, 2, 3]))
show('unpack length tuple', lambda: lists.unpack_t((1.0,)))
show('subclass', lambda: lists.sum_l(LS([1, 2])))
show('store of None', lambda: lists.set_b(xs, 0, True), xs)
`)
	aotCheckOutput(t, out, "index raises IndexError list index out of range\n",
		"index negative raises IndexError tuple index out of range\n",
		"index store raises IndexError list assignment index out of range\n",
		"index negative store NoneType None [7]\n",
		"item get float 2.5\n", "item get big int 1180591620717411303424\n", "item get bool int 0\n",
		"item for int 1180591620717411303430\n", "item for bool int 3\n", "item for tuple float 6.5\n",
		"item unpack float 12.0\n", "item unpack tuple bool True\n",
		"unpack length raises ValueError ", "unpack length tuple raises ValueError ",
		"subclass int 3\n", "store of None int 1 [None]\n")
	cases := []stopCase{
		{"lists", "get_i", aot.StopIndex, 0, "before"},
		{"lists", "get_t", aot.StopIndex, 0, "before"},
		{"lists", "set_i", aot.StopIndex, 0, "before"},
		{"lists", "get_i", aot.StopItemType, bytecode.OpGetItem, "before"},
		{"lists", "get_f", aot.StopItemType, bytecode.OpGetItem, "before"},
		{"lists", "get_b", aot.StopItemType, bytecode.OpGetItem, "before"},
		{"lists", "sum_l", aot.StopItemType, bytecode.OpForIter, "before"},
		{"lists", "count_true", aot.StopItemType, bytecode.OpForIter, "before"},
		{"lists", "sum_t", aot.StopItemType, bytecode.OpForIter, "before"},
		{"lists", "unpack2", aot.StopItemType, bytecode.OpUnpackSequence, "before"},
		{"lists", "unpack_b", aot.StopItemType, bytecode.OpUnpackSequence, "before"},
		{"lists", "unpack2", aot.StopUnpackLength, 0, "before"},
		{"lists", "unpack_t", aot.StopUnpackLength, 0, "before"},
	}
	checkStops(t, c, cases)
	checkStopKinds(t, c, cases)
}

// TestListsMutated checks a compiled loop over a list that the code it
// calls changes while it iterates: lists.iter_mutated calls lists.hook,
// whose call of mutate, rebound to a Python function, runs in the
// interpreter. That function appends to the list, shrinks it with del
// xs[1:], and stores a float into it: the compiled loop reads the list's
// length at each item, as the interpreter's iterator does, and stops at the
// float. The outputs, the lists included, are the interpreter's.
func TestListsMutated(t *testing.T) {
	out, c := kernelCompare(t, `
import lists

def grow(xs, i):
    if i < 3:
        xs.append(i + 10)
    return i

def shrink(xs, i):
    if i == 1:
        del xs[1:]
    return i

def empty(xs, i):
    xs.clear()
    return i

def float_next(xs, i):
    if i == 0:
        xs[1] = 2.5
    return i

real = lists.mutate
for f, xs in ((grow, [1, 2]), (shrink, [5, 6, 7, 8]), (empty, [3, 4]), (float_next, [1, 2, 3])):
    lists.mutate = f
    print(f.__name__, lists.iter_mutated(xs), xs)
lists.mutate = real
print('real', lists.iter_mutated([1, 2, 3]))
`)
	aotCheckOutput(t, out, "grow 328005 [1, 2, 10, 11, 12]\n", "shrink 22002 [5]\n", "empty 3001 []\n",
		"float_next 24503.0 [1, 2.5, 3]\n", "real 23003\n")
	i := funcIndex("lists.iter_mutated")
	if c.entries[i] != 5 {
		t.Errorf("lists.iter_mutated: %d entries, want 5: %s", c.entries[i], kindsOf(c, i))
	}
	// Only the float stops the loop.
	if c.stops[i] != 1 || c.kinds[i][aot.StopItemType] != 1 {
		t.Errorf("lists.iter_mutated: %d stops %s; want 1, %s", c.stops[i], kindsOf(c, i), aot.StopItemType)
	}
	checkStops(t, c, []stopCase{
		{"lists", "hook", aot.StopGlobal, 0, "before"},
	})
}
