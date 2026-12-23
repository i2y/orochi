package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot"
)

// TestRecursionLimits checks the compiled operations that the interpreter
// makes through a call that counts the C recursion (a comparison of a bool
// or of None, PyObject_RichCompare; the builtins and math functions of
// METH_O, abs and min and max; floor and ceil of an int, which call
// int.__floor__): at the depth of calls from Go where the interpreter raises
// RecursionError, compiled code stops, so that the limits are the
// interpreter's, with its exceptions. Where the interpreter raises in the
// operation (a comparison, max of floats, floor of an int), the compiled code
// stops at the limit. The other calls (abs, the math functions of a float, log2
// of an int) raise no RecursionError at the count of a running frame, once
// their inline caches are filled, at the top of the search: their compiled code
// does not stop (TestColdRecursion checks a first call at the limit).
func TestRecursionLimits(t *testing.T) {
	out, c := kernelCompare(t, `
import sys
import blt, mathfns, ops

sys.setrecursionlimit(10**6)

def limit(call):
    def g(n):
        if n > 0:
            return next(map(g, [n - 1]))
        return call()
    lo, hi = 0, 1
    while True:
        try:
            g(hi)
        except RecursionError:
            break
        lo, hi = hi, hi * 2
    while hi - lo > 1:
        mid = (lo + hi) // 2
        try:
            g(mid)
            lo = mid
        except RecursionError:
            hi = mid
    try:
        g(hi)
    except RecursionError as e:
        return lo, g(lo), type(e).__name__, str(e)

for label, call in [
        ('eq_bb', lambda: ops.eq_bb(True, False)),
        ('lt_bi', lambda: ops.lt_bi(True, 5)),
        ('ge_fb', lambda: ops.ge_fb(0.5, True)),
        ('eq_none_i', lambda: ops.eq_none_i(3)),
        ('ne_f_none', lambda: ops.ne_f_none(3.0)),
        ('lt_if big', lambda: ops.lt_if(2**62 + 1, 1e18)),
        ('lt_if same exponent', lambda: ops.lt_if(2**62 + 1, 2.0**62)),
        ('gt_fi same exponent', lambda: ops.gt_fi(-2.0**62, -2**62 - 3)),
        ('lt_if small', lambda: ops.lt_if(3, 1e18)),
        ('abs_i', lambda: blt.abs_i(-5)),
        ('abs_f', lambda: blt.abs_f(-5.0)),
        ('min_ii', lambda: blt.min_ii(3, 4)),
        ('max_ff', lambda: blt.max_ff(3.0, 4.0)),
        ('int_f', lambda: blt.int_f(3.5)),
        ('float_i', lambda: blt.float_i(3)),
        ('bool_f', lambda: blt.bool_f(3.0)),
        ('mi_floor', lambda: mathfns.mi_floor(7)),
        ('mb_floor', lambda: mathfns.mb_floor(True)),
        ('m_floor', lambda: mathfns.m_floor(7.5)),
        ('m_sqrt', lambda: mathfns.m_sqrt(2.0)),
        ('m_cos', lambda: mathfns.m_cos(2.0)),
        ('m_log', lambda: mathfns.m_log(2.0)),
        ('mi_log2', lambda: mathfns.mi_log2(8)),
        ('m_atan2', lambda: mathfns.m_atan2(1.0, 2.0)),
        ('m_isnan', lambda: mathfns.m_isnan(2.0)),
        ]:
    print(label, limit(call))
`)
	aotCheckOutput(t, out, "eq_bb (9997, False, 'RecursionError', 'maximum recursion depth exceeded in comparison')",
		"max_ff (9997, 4.0, 'RecursionError', 'maximum recursion depth exceeded in comparison')",
		"lt_if same exponent (9998, False, 'RecursionError', 'maximum recursion depth exceeded')",
		"min_ii (9998, 3, 'RecursionError', 'maximum recursion depth exceeded')",
		"mi_floor (9997, 7, 'RecursionError', 'maximum recursion depth exceeded while calling a Python object')")
	for _, name := range []string{"ops.eq_bb", "ops.lt_bi", "ops.ge_fb", "ops.eq_none_i", "ops.ne_f_none",
		"blt.max_ff", "mathfns.mi_floor", "mathfns.mb_floor"} {
		if i := funcIndex(name); c.entries[i] == 0 || c.kinds[i][aot.StopCRecursion] == 0 {
			t.Errorf("the compiled code of %s did not run, or did not stop at the limit: %s: %v", name, kindsOf(c, i), c)
		}
	}
	// int(x), float(x), bool(x), the min of two ints and the comparison of an
	// int with a float count nothing, and the hits of abs, of
	// the math functions of a float and of log2 of an int raise no
	// RecursionError here: their compiled code does not stop.
	for _, name := range []string{"ops.lt_if", "ops.gt_fi", "blt.min_ii", "blt.int_f", "blt.float_i", "blt.bool_f",
		"blt.abs_i", "blt.abs_f", "mathfns.m_floor", "mathfns.m_sqrt", "mathfns.m_cos",
		"mathfns.m_log", "mathfns.mi_log2", "mathfns.m_atan2", "mathfns.m_isnan"} {
		if i := funcIndex(name); c.entries[i] == 0 || c.stops[i] != 0 {
			t.Errorf("the compiled code of %s did not run, or stopped: %s: %v", name, kindsOf(c, i), c)
		}
	}
}
