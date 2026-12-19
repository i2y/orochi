package gentest_test

import (
	"strconv"
	"strings"
	"testing"
)

// TestGenericMegamorphic calls three compiled functions through one call
// site, which turns megamorphic after the first misses. Every call of the
// site, the ones through the generic CALL too, enters compiled code.
func TestGenericMegamorphic(t *testing.T) {
	_, c := kernelCompare(t, `
import ops

fns = (ops.add_ii, ops.sub_ii, ops.mul_ii)
total = 0
for r in range(50):
    x = r % 7 + 3
    for fn in fns:
        total += fn(x, x + 1)
print(total)
`)
	for _, name := range []string{"ops.add_ii", "ops.sub_ii", "ops.mul_ii"} {
		if entries := c.entries[funcIndex(name)]; entries != 50 {
			t.Errorf("%s: %d entries, want 50", name, entries)
		}
	}
}

// TestGenericCallEx calls compiled code through CALL_FUNCTION_EX, with a
// tuple of arguments and with a list, which _MAKE_CALLARGS_A_TUPLE turns
// into one.
func TestGenericCallEx(t *testing.T) {
	_, c := kernelCompare(t, `
import ops

total = 0
for i in range(30):
    total += ops.add_ii(*(i, i + 1))
    total += ops.mul_ii(*[i, i + 1])
print(total)
`)
	for _, name := range []string{"ops.add_ii", "ops.mul_ii"} {
		if entries := c.entries[funcIndex(name)]; entries != 30 {
			t.Errorf("%s: %d entries, want 30", name, entries)
		}
	}
}

// TestGenericException raises in compiled code entered through a
// megamorphic CALL and through CALL_FUNCTION_EX. The exception and its
// traceback are the interpreter's.
func TestGenericException(t *testing.T) {
	out, c := kernelCompare(t, `
import traceback
import aotmod, ops

fns = (ops.add_ii, aotmod.idiv, ops.mul_ii)

def mega(a, b, fn):
    return fn(a, b)

for _ in range(10):
    for fn in fns:
        mega(12, 3, fn)

def show(label, call):
    try:
        call()
    except Exception as e:
        print(label)
        print(traceback.format_exc(), end='')

show('mega', lambda: mega(1, 0, aotmod.idiv))
show('star', lambda: aotmod.idiv(*(1, 0)))
`)
	for _, part := range []string{"mega\nTraceback", "star\nTraceback", "ZeroDivisionError"} {
		if !strings.Contains(out, part) {
			t.Errorf("the output does not contain %q:\n%s", part, out)
		}
	}
	// Ten calls of the loop, then the ones through the megamorphic site
	// and through CALL_FUNCTION_EX.
	if entries := c.entries[aotIdivIdx]; entries != 12 {
		t.Errorf("aotmod.idiv: %d entries, want 12", entries)
	}
}

// TestGenericRecursionLimit reaches the Python recursion limit in an
// interpreted recursive function whose compiled calls go through a
// megamorphic site. Compiled code has the interpreter's recursion counts,
// so the depth and the exception are the interpreted run's.
func TestGenericRecursionLimit(t *testing.T) {
	out, c := kernelCompare(t, `
import sys
import aotmod, ops

sys.setrecursionlimit(40)
fns = (ops.add_ii, aotmod.iadd, ops.sub_ii)
depth = 0

def rec(n):
    global depth
    depth += 1
    total = 0
    for fn in fns:
        total += fn(n, 1)
    if n == 0:
        return total
    return total + rec(n - 1)

try:
    rec(1000)
except RecursionError as e:
    print('depth', depth, type(e).__name__, str(e))
`)
	depth := -1
	for line := range strings.Lines(out) {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "depth" {
			n, err := strconv.Atoi(fields[1])
			if err != nil {
				t.Fatalf("the depth is not an integer: %q", line)
			}
			depth = n
			break
		}
	}
	if depth < 4 {
		t.Fatalf("no recursion depth of at least 4 in the output:\n%s", out)
	}
	// The deepest frame entered has no Python recursion room for the first
	// compiled callee; every shallower frame calls each function once.
	want := int64(depth - 1)
	for _, name := range []string{"ops.add_ii", "aotmod.iadd", "ops.sub_ii"} {
		if entries := c.entries[funcIndex(name)]; entries != want {
			t.Errorf("%s: %d entries, want %d (depth %d)", name, entries, want, depth)
		}
	}
}

// TestGenericKeywordCallsUnchanged leaves CALL_KW out of the generic entry:
// the keyword calls of a megamorphic site bind and run as before. The
// positional calls count the functions' entries; the keyword calls add none.
func TestGenericKeywordCallsUnchanged(t *testing.T) {
	out, c := kernelCompare(t, `
import calls

fns = (calls.twice, calls.inv, calls.is_pos)

def pos(fn):
    return fn(1)

def kw(fn):
    return fn(a=1)

pos_total = 0
for _ in range(20):
    for fn in fns:
        pos_total += pos(fn)
print('positional', pos_total)

kw_total = 0
for _ in range(20):
    for fn in fns:
        kw_total += kw(fn)
print('keyword', kw_total)
`)
	if !strings.Contains(out, "keyword ") {
		t.Errorf("the keyword calls did not run:\n%s", out)
	}
	for _, name := range []string{"calls.twice", "calls.inv", "calls.is_pos"} {
		if entries := c.entries[funcIndex(name)]; entries != 20 {
			t.Errorf("%s: %d entries, want 20 (the keyword calls enter no compiled code)", name, entries)
		}
	}
}
