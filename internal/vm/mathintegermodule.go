// Translates Modules/mathintegermodule.c of CPython 3.15.3: the built-in
// module math.integer, whose extension module is _math_integer.
//
// orochi: how this differs from CPython:
//   - The module has no state (m_size is 0) and no types, as in CPython.
//   - There is no dynamic extension loader; PyInit__math_integer is in the
//     built-in module table under _math_integer, and math's exec function
//     imports it, puts it in sys.modules as math.integer and copies its six
//     functions into math.

package vm

import (
	"math"
	"math/bits"
)

// _Py_bit_length returns the number of bits of x: 0 for 0, else
// floor(log2(x)) + 1 (Include/internal/pycore_bitutils.h).
func _Py_bit_length(x uint64) int {
	return bits.Len64(x)
}

const math_integer_gcd__doc__ = "gcd($module, /, *integers)\n" +
	"--\n" +
	"\n" +
	"Greatest Common Divisor."

// math_integer_gcd is the parsing of gcd's arguments that Argument Clinic
// generates.
func math_integer_gcd(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var __clinic_args []Value
	var args_length int

	__clinic_args = args
	args_length = len(args)
	return_value = math_integer_gcd_impl(ts, module, __clinic_args, args_length)

	return return_value
}

/*[clinic input]
math.integer.gcd

    *integers as args: array

Greatest Common Divisor.
[clinic start generated code]*/

func math_integer_gcd_impl(ts *ThreadState, module Value, args []Value, args_length int) Value {
	// Fast-path for the common case: gcd(int, int)
	if args_length == 2 && PyLong_CheckExact(args[0]) && PyLong_CheckExact(args[1]) {
		return _PyLong_GCD(ts, args[0], args[1])
	}

	if args_length == 0 {
		return PyLong_FromLong(0)
	}

	res := PyNumber_Index(ts, args[0])
	if res.IsNULL() {
		return NULL
	}
	if args_length == 1 {
		res = PyNumber_Absolute(ts, res)
		return res
	}

	one := _PyLong_GetOne() // borrowed ref
	for i := 1; i < args_length; i++ {
		x := _PyNumber_Index(ts, args[i])
		if x.IsNULL() {
			return NULL
		}
		if Is(res, one) {
			/* Fast path: just check arguments.
			   It is okay to use identity comparison here. */
			continue
		}
		res = _PyLong_GCD(ts, res, x)
		if res.IsNULL() {
			return NULL
		}
	}
	return res
}

// long_lcm returns the least common multiple of the ints a and b.
func long_lcm(ts *ThreadState, a, b Value) Value {
	var g, m, f, ab Value

	if _PyLong_IsZero(a) || _PyLong_IsZero(b) {
		return PyLong_FromLong(0)
	}
	g = _PyLong_GCD(ts, a, b)
	if g.IsNULL() {
		return NULL
	}
	f = PyNumber_FloorDivide(ts, a, g)
	if f.IsNULL() {
		return NULL
	}
	m = PyNumber_Multiply(ts, f, b)
	if m.IsNULL() {
		return NULL
	}
	ab = PyNumber_Absolute(ts, m)
	return ab
}

const math_integer_lcm__doc__ = "lcm($module, /, *integers)\n" +
	"--\n" +
	"\n" +
	"Least Common Multiple."

// math_integer_lcm is the parsing of lcm's arguments that Argument Clinic
// generates.
func math_integer_lcm(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var __clinic_args []Value
	var args_length int

	__clinic_args = args
	args_length = len(args)
	return_value = math_integer_lcm_impl(ts, module, __clinic_args, args_length)

	return return_value
}

/*[clinic input]
math.integer.lcm

    *integers as args: array

Least Common Multiple.
[clinic start generated code]*/

func math_integer_lcm_impl(ts *ThreadState, module Value, args []Value, args_length int) Value {
	var res, x Value

	if args_length == 0 {
		return PyLong_FromLong(1)
	}
	res = PyNumber_Index(ts, args[0])
	if res.IsNULL() {
		return NULL
	}
	if args_length == 1 {
		res = PyNumber_Absolute(ts, res)
		return res
	}

	zero := _PyLong_GetZero() // borrowed ref
	for i := 1; i < args_length; i++ {
		x = PyNumber_Index(ts, args[i])
		if x.IsNULL() {
			return NULL
		}
		if Is(res, zero) {
			/* Fast path: just check arguments.
			   It is okay to use identity comparison here. */
			continue
		}
		res = long_lcm(ts, res, x)
		if res.IsNULL() {
			return NULL
		}
	}
	return res
}

// count_set_bits returns the number of bits set in n.
func count_set_bits(n uint64) uint64 {
	var count uint64
	for n != 0 {
		count++
		n &= n - 1 /* clear least significant bit */
	}
	return count
}

/* Integer square root

Given a nonnegative integer `n`, we want to compute the largest integer
`a` for which `a * a <= n`, or equivalently the integer part of the exact
square root of `n`.

We use an adaptive-precision pure-integer version of Newton's iteration. Given
a positive integer `n`, the algorithm produces at each iteration an integer
approximation `a` to the square root of `n >> s` for some even integer `s`,
with `s` decreasing as the iterations progress. On the final iteration, `s` is
zero and we have an approximation to the square root of `n` itself.

At every step, the approximation `a` is strictly within 1.0 of the true square
root, so we have

    (a - 1)**2 < (n >> s) < (a + 1)**2

After the final iteration, a check-and-correct step is needed to determine
whether `a` or `a - 1` gives the desired integer square root of `n`.

The algorithm is remarkable in its simplicity. There's no need for a
per-iteration check-and-correct step, and termination is straightforward: the
number of iterations is known in advance (it's exactly `floor(log2(log2(n)))`
for `n > 1`). The only tricky part of the correctness proof is in establishing
that the bound `(a - 1)**2 < (n >> s) < (a + 1)**2` is maintained from one
iteration to the next. A sketch of the proof of this is given below.

In addition to the proof sketch, a formal, computer-verified proof
of correctness (using Lean) of an equivalent recursive algorithm can be found
here:

    https://github.com/mdickinson/snippets/blob/master/proofs/isqrt/src/isqrt.lean


Here's Python code equivalent to the C implementation below:

    def isqrt(n):
        """
        Return the integer part of the square root of the input.
        """
        n = operator.index(n)

        if n < 0:
            raise ValueError("isqrt() argument must be nonnegative")
        if n == 0:
            return 0

        c = (n.bit_length() - 1) // 2
        a = 1
        d = 0
        for s in reversed(range(c.bit_length())):
            # Loop invariant: (a-1)**2 < (n >> 2*(c - d)) < (a+1)**2
            e = d
            d = c >> s
            a = (a << d - e - 1) + (n >> 2*c - e - d + 1) // a

        return a - (a*a > n)


Sketch of proof of correctness
------------------------------

The delicate part of the correctness proof is showing that the loop invariant
is preserved from one iteration to the next. That is, just before the line

    a = (a << d - e - 1) + (n >> 2*c - e - d + 1) // a

is executed in the above code, we know that

    (1)  (a - 1)**2 < (n >> 2*(c - e)) < (a + 1)**2.

(since `e` is always the value of `d` from the previous iteration). We must
prove that after that line is executed, we have

    (a - 1)**2 < (n >> 2*(c - d)) < (a + 1)**2

To facilitate the proof, we make some changes of notation. Write `m` for
`n >> 2*(c-d)`, and write `b` for the new value of `a`, so

    b = (a << d - e - 1) + (n >> 2*c - e - d + 1) // a

or equivalently:

    (2)  b = (a << d - e - 1) + (m >> d - e + 1) // a

Then we can rewrite (1) as:

    (3)  (a - 1)**2 < (m >> 2*(d - e)) < (a + 1)**2

and we must show that (b - 1)**2 < m < (b + 1)**2.

From this point on, we switch to mathematical notation, so `/` means exact
division rather than integer division and `^` is used for exponentiation. We
use the `√` symbol for the exact square root. In (3), we can remove the
implicit floor operation to give:

    (4)  (a - 1)^2 < m / 4^(d - e) < (a + 1)^2

Taking square roots throughout (4), scaling by `2^(d-e)`, and rearranging gives

    (5)  0 <= | 2^(d-e)a - √m | < 2^(d-e)

Squaring and dividing through by `2^(d-e+1) a` gives

    (6)  0 <= 2^(d-e-1) a + m / (2^(d-e+1) a) - √m < 2^(d-e-1) / a

We'll show below that `2^(d-e-1) <= a`. Given that, we can replace the
right-hand side of (6) with `1`, and now replacing the central
term `m / (2^(d-e+1) a)` with its floor in (6) gives

    (7) -1 < 2^(d-e-1) a + m // 2^(d-e+1) a - √m < 1

Or equivalently, from (2):

    (7) -1 < b - √m < 1

and rearranging gives that `(b-1)^2 < m < (b+1)^2`, which is what we needed
to prove.

We're not quite done: we still have to prove the inequality `2^(d - e - 1) <=
a` that was used to get line (7) above. From the definition of `c`, we have
`4^c <= n`, which implies

    (8)  4^d <= m

also, since `e == d >> 1`, `d` is at most `2e + 1`, from which it follows
that `2d - 2e - 1 <= d` and hence that

    (9)  4^(2d - 2e - 1) <= m

Dividing both sides by `4^(d - e)` gives

    (10)  4^(d - e - 1) <= m / 4^(d - e)

But we know from (4) that `m / 4^(d-e) < (a + 1)^2`, hence

    (11)  4^(d - e - 1) < (a + 1)^2

Now taking square roots of both sides and observing that both `2^(d-e-1)` and
`a` are integers gives `2^(d - e - 1) <= a`, which is what we needed. This
completes the proof sketch.

*/

/*
   The _approximate_isqrt_tab table provides approximate square roots for
   16-bit integers. For any n in the range 2**14 <= n < 2**16, the value

       a = _approximate_isqrt_tab[(n >> 8) - 64]

   is an approximate square root of n, satisfying (a - 1)**2 < n < (a + 1)**2.

   The table was computed in Python using the expression:

       [min(round(sqrt(256*n + 128)), 255) for n in range(64, 256)]
*/

var _approximate_isqrt_tab = [192]uint8{
	128, 129, 130, 131, 132, 133, 134, 135, 136, 137, 138, 139,
	140, 141, 142, 143, 144, 144, 145, 146, 147, 148, 149, 150,
	151, 151, 152, 153, 154, 155, 156, 156, 157, 158, 159, 160,
	160, 161, 162, 163, 164, 164, 165, 166, 167, 167, 168, 169,
	170, 170, 171, 172, 173, 173, 174, 175, 176, 176, 177, 178,
	179, 179, 180, 181, 181, 182, 183, 183, 184, 185, 186, 186,
	187, 188, 188, 189, 190, 190, 191, 192, 192, 193, 194, 194,
	195, 196, 196, 197, 198, 198, 199, 200, 200, 201, 201, 202,
	203, 203, 204, 205, 205, 206, 206, 207, 208, 208, 209, 210,
	210, 211, 211, 212, 213, 213, 214, 214, 215, 216, 216, 217,
	217, 218, 219, 219, 220, 220, 221, 221, 222, 223, 223, 224,
	224, 225, 225, 226, 227, 227, 228, 228, 229, 229, 230, 230,
	231, 232, 232, 233, 233, 234, 234, 235, 235, 236, 237, 237,
	238, 238, 239, 239, 240, 240, 241, 241, 242, 242, 243, 243,
	244, 244, 245, 246, 246, 247, 247, 248, 248, 249, 249, 250,
	250, 251, 251, 252, 252, 253, 253, 254, 254, 255, 255, 255,
}

/* Approximate square root of a large 64-bit integer.

   Given `n` satisfying `2**62 <= n < 2**64`, return `a`
   satisfying `(a - 1)**2 < n < (a + 1)**2`. */

func _approximate_isqrt(n uint64) uint32 {
	u := uint32(_approximate_isqrt_tab[(n>>56)-64])
	u = (u << 7) + uint32(n>>41)/u
	return (u << 15) + uint32((n>>17)/uint64(u))
}

const math_integer_isqrt__doc__ = "isqrt($module, n, /)\n" +
	"--\n" +
	"\n" +
	"Return the integer part of the square root of the input."

/*[clinic input]
math.integer.isqrt

    n: object
    /

Return the integer part of the square root of the input.
[clinic start generated code]*/

func math_integer_isqrt(ts *ThreadState, module, n Value) Value {
	var a_too_large, c_bit_length int
	var c, d int64
	var m uint64
	var u uint32
	var a, b, cmp Value

	n = _PyNumber_Index(ts, n)
	if n.IsNULL() {
		return NULL
	}

	if _PyLong_IsNegative(n) {
		PyErr_SetString(ts,
			PyExc_ValueError,
			"isqrt() argument must be nonnegative")
		goto error
	}
	if _PyLong_IsZero(n) {
		return PyLong_FromLong(0)
	}

	/* c = (n.bit_length() - 1) // 2 */
	c = _PyLong_NumBits(n)
	c = (c - 1) / 2

	/* Fast path: if c <= 31 then n < 2**64 and we can compute directly with a
	   fast, almost branch-free algorithm. */
	if c <= 31 {
		shift := 31 - int(c)
		m = PyLong_AsUnsignedLongLong(ts, n)
		if m == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		u = _approximate_isqrt(m<<(2*shift)) >> shift
		if uint64(u)*uint64(u) > m {
			u--
		}
		return PyLong_FromUnsignedLong(uint64(u))
	}

	/* Slow path: n >= 2**64. We perform the first five iterations in C integer
	   arithmetic, then switch to using Python long integers. */

	/* From n >= 2**64 it follows that c.bit_length() >= 6. */
	c_bit_length = 6
	for (c >> c_bit_length) > 0 {
		c_bit_length++
	}

	/* Initialise d and a. */
	d = c >> (c_bit_length - 5)
	b = _PyLong_Rshift(ts, n, 2*c-62)
	if b.IsNULL() {
		goto error
	}
	m = PyLong_AsUnsignedLongLong(ts, b)
	if m == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		goto error
	}
	u = _approximate_isqrt(m) >> (31 - d)
	a = PyLong_FromUnsignedLong(uint64(u))

	for s := c_bit_length - 6; s >= 0; s-- {
		var q Value
		e := d

		d = c >> s

		/* q = (n >> 2*c - e - d + 1) // a */
		q = _PyLong_Rshift(ts, n, 2*c-d-e+1)
		if q.IsNULL() {
			goto error
		}
		q = PyNumber_FloorDivide(ts, q, a)
		if q.IsNULL() {
			goto error
		}

		/* a = (a << d - 1 - e) + q */
		a = _PyLong_Lshift(ts, a, d-1-e)
		if a.IsNULL() {
			goto error
		}
		a = PyNumber_Add(ts, a, q)
		if a.IsNULL() {
			goto error
		}
	}

	/* The correct result is either a or a - 1. Figure out which, and
	   decrement a if necessary. */

	/* a_too_large = n < a * a.  Compare by value: n can be an instance
	   of an int subclass with an overridden __lt__ method. */
	b = PyNumber_Multiply(ts, a, a)
	if b.IsNULL() {
		goto error
	}
	cmp = PyLong_Type.TpRichcompare(ts, n, b, Py_LT)
	if cmp.IsNULL() {
		goto error
	}
	a_too_large = 0
	if Is(cmp, Py_True) {
		a_too_large = 1
	}

	if a_too_large != 0 {
		a = PyNumber_Subtract(ts, a, _PyLong_GetOne())
	}
	return a

error:
	return NULL
}

/* Divide-and-conquer factorial algorithm
 *
 * Based on the formula and pseudo-code provided at:
 * http://www.luschny.de/math/factorial/binarysplitfact.html
 *
 * Faster algorithms exist, but they're more complicated and depend on
 * a fast prime factorization algorithm.
 *
 * Notes on the algorithm
 * ----------------------
 *
 * factorial(n) is written in the form 2**k * m, with m odd.  k and m are
 * computed separately, and then combined using a left shift.
 *
 * The function factorial_odd_part computes the odd part m (i.e., the greatest
 * odd divisor) of factorial(n), using the formula:
 *
 *   factorial_odd_part(n) =
 *
 *        product_{i >= 0} product_{0 < j <= n / 2**i, j odd} j
 *
 * Example: factorial_odd_part(20) =
 *
 *        (1) *
 *        (1) *
 *        (1 * 3 * 5) *
 *        (1 * 3 * 5 * 7 * 9) *
 *        (1 * 3 * 5 * 7 * 9 * 11 * 13 * 15 * 17 * 19)
 *
 * Here i goes from large to small: the first term corresponds to i=4 (any
 * larger i gives an empty product), and the last term corresponds to i=0.
 * Each term can be computed from the last by multiplying by the extra odd
 * numbers required: e.g., to get from the penultimate term to the last one,
 * we multiply by (11 * 13 * 15 * 17 * 19).
 *
 * To see a hint of why this formula works, here are the same numbers as above
 * but with the even parts (i.e., the appropriate powers of 2) included.  For
 * each subterm in the product for i, we multiply that subterm by 2**i:
 *
 *   factorial(20) =
 *
 *        (16) *
 *        (8) *
 *        (4 * 12 * 20) *
 *        (2 * 6 * 10 * 14 * 18) *
 *        (1 * 3 * 5 * 7 * 9 * 11 * 13 * 15 * 17 * 19)
 *
 * The factorial_partial_product function computes the product of all odd j in
 * range(start, stop) for given start and stop.  It's used to compute the
 * partial products like (11 * 13 * 15 * 17 * 19) in the example above.  It
 * operates recursively, repeatedly splitting the range into two roughly equal
 * pieces until the subranges are small enough to be computed using only C
 * integer arithmetic.
 *
 * The two-valuation k (i.e., the exponent of the largest power of 2 dividing
 * the factorial) is computed independently in the main math_integer_factorial
 * function.  By standard results, its value is:
 *
 *    two_valuation = n//2 + n//4 + n//8 + ....
 *
 * It can be shown (e.g., by complete induction on n) that two_valuation is
 * equal to n - count_set_bits(n), where count_set_bits(n) gives the number of
 * '1'-bits in the binary expansion of n.
 */

/* factorial_partial_product: Compute product(range(start, stop, 2)) using
 * divide and conquer.  Assumes start and stop are odd and stop > start.
 * max_bits must be >= bit_length(stop - 2). */

func factorial_partial_product(ts *ThreadState, start, stop, max_bits uint64) Value {
	const SIZEOF_LONG = 8
	var midpoint, num_operands uint64
	var left, right, result Value

	/* If the return value will fit an unsigned long, then we can
	 * multiply in a tight, fast loop where each multiply is O(1).
	 * Compute an upper bound on the number of bits required to store
	 * the answer.
	 *
	 * Storing some integer z requires floor(lg(z))+1 bits, which is
	 * conveniently the value returned by bit_length(z).  The
	 * product x*y will require at most
	 * bit_length(x) + bit_length(y) bits to store, based
	 * on the idea that lg product = lg x + lg y.
	 *
	 * We know that stop - 2 is the largest number to be multiplied.  From
	 * there, we have: bit_length(answer) <= num_operands *
	 * bit_length(stop - 2)
	 */

	num_operands = (stop - start) / 2
	/* The "num_operands <= 8 * SIZEOF_LONG" check guards against the
	 * unlikely case of an overflow in num_operands * max_bits. */
	if num_operands <= 8*SIZEOF_LONG &&
		num_operands*max_bits <= 8*SIZEOF_LONG {
		var j, total uint64
		for total, j = start, start+2; j < stop; j += 2 {
			total *= j
		}
		return PyLong_FromUnsignedLong(total)
	}

	// orochi: the interrupt of the Run and the memory limit (_Py_CheckVisit)
	// stop the products of small ints, of which a large n has very many.
	if _Py_CheckVisit(ts) != 0 {
		return NULL
	}

	/* find midpoint of range(start, stop), rounded up to next odd number. */
	midpoint = (start + num_operands) | 1
	left = factorial_partial_product(ts, start, midpoint,
		uint64(_Py_bit_length(midpoint-2)))
	if left.IsNULL() {
		goto error
	}
	right = factorial_partial_product(ts, midpoint, stop, max_bits)
	if right.IsNULL() {
		goto error
	}
	result = PyNumber_Multiply(ts, left, right)

error:
	return result
}

/* factorial_odd_part:  compute the odd part of factorial(n). */

func factorial_odd_part(ts *ThreadState, n uint64) Value {
	var i int
	var v, lower, upper uint64
	var partial, tmp, inner, outer Value

	inner = PyLong_FromLong(1)
	outer = inner

	upper = 3
	for i = _Py_bit_length(n) - 2; i >= 0; i-- {
		v = n >> i
		if v <= 2 {
			continue
		}
		lower = upper
		/* (v + 1) | 1 = least odd integer strictly larger than n / 2**i */
		upper = (v + 1) | 1
		/* Here inner is the product of all odd integers j in the range (0,
		   n/2**(i+1)].  The factorial_partial_product call below gives the
		   product of all odd integers j in the range (n/2**(i+1), n/2**i]. */
		partial = factorial_partial_product(ts, lower, upper, uint64(_Py_bit_length(upper-2)))
		/* inner *= partial */
		if partial.IsNULL() {
			goto error
		}
		tmp = PyNumber_Multiply(ts, inner, partial)
		if tmp.IsNULL() {
			goto error
		}
		inner = tmp
		/* Now inner is the product of all odd integers j in the range (0,
		   n/2**i], giving the inner product in the formula above. */

		/* outer *= inner; */
		tmp = PyNumber_Multiply(ts, outer, inner)
		if tmp.IsNULL() {
			goto error
		}
		outer = tmp
	}
	return outer

error:
	return NULL
}

/* Lookup table for small factorial values */

var SmallFactorials = [...]uint64{
	1, 1, 2, 6, 24, 120, 720, 5040, 40320,
	362880, 3628800, 39916800, 479001600,
	// SIZEOF_LONG >= 8
	6227020800, 87178291200, 1307674368000,
	20922789888000, 355687428096000, 6402373705728000,
	121645100408832000, 2432902008176640000,
}

const math_integer_factorial__doc__ = "factorial($module, n, /)\n" +
	"--\n" +
	"\n" +
	"Find n!."

/*[clinic input]
math.integer.factorial

    n as arg: object
    /

Find n!.
[clinic start generated code]*/

func math_integer_factorial(ts *ThreadState, module, arg Value) Value {
	var x, two_valuation int64
	var overflow int
	var result, odd_part Value

	// orochi: PyLong_AsLongLongAndOverflow, as C's long is long long on
	// orochi's targets (and that one takes __index__ objects).
	x, overflow = PyLong_AsLongLongAndOverflow(ts, arg)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	} else if overflow == 1 {
		PyErr_Format(ts, PyExc_OverflowError,
			"factorial() argument should not exceed %ld",
			int64(math.MaxInt64)) // LONG_MAX
		return NULL
	} else if overflow == -1 || x < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"factorial() not defined for negative values")
		return NULL
	}

	/* use lookup table if x is small */
	if x < int64(len(SmallFactorials)) {
		return PyLong_FromUnsignedLong(SmallFactorials[x])
	}

	/* else express in the form odd_part * 2**two_valuation, and compute as
	   odd_part << two_valuation. */
	odd_part = factorial_odd_part(ts, uint64(x))
	if odd_part.IsNULL() {
		return NULL
	}
	two_valuation = x - int64(count_set_bits(uint64(x)))
	result = _PyLong_Lshift(ts, odd_part, two_valuation)
	return result
}

/*
	least significant 64 bits of the odd part of factorial(n), for n in range(128).

Python code to generate the values:

	import math

	for n in range(128):
	    fac = math.factorial(n)
	    fac_odd_part = fac // (fac & -fac)
	    reduced_fac_odd_part = fac_odd_part % (2**64)
	    print(f"{reduced_fac_odd_part:#018x}u")
*/
var reduced_factorial_odd_part = [128]uint64{
	0x0000000000000001, 0x0000000000000001, 0x0000000000000001, 0x0000000000000003,
	0x0000000000000003, 0x000000000000000f, 0x000000000000002d, 0x000000000000013b,
	0x000000000000013b, 0x0000000000000b13, 0x000000000000375f, 0x0000000000026115,
	0x000000000007233f, 0x00000000005cca33, 0x0000000002898765, 0x00000000260eeeeb,
	0x00000000260eeeeb, 0x0000000286fddd9b, 0x00000016beecca73, 0x000001b02b930689,
	0x00000870d9df20ad, 0x0000b141df4dae31, 0x00079dd498567c1b, 0x00af2e19afc5266d,
	0x020d8a4d0f4f7347, 0x335281867ec241ef, 0x9b3093d46fdd5923, 0x5e1f9767cc5866b1,
	0x92dd23d6966aced7, 0xa30d0f4f0a196e5b, 0x8dc3e5a1977d7755, 0x2ab8ce915831734b,
	0x2ab8ce915831734b, 0x81d2a0bc5e5fdcab, 0x9efcac82445da75b, 0xbc8b95cf58cde171,
	0xa0e8444a1f3cecf9, 0x4191deb683ce3ffd, 0xddd3878bc84ebfc7, 0xcb39a64b83ff3751,
	0xf8203f7993fc1495, 0xbd2a2a78b35f4bdd, 0x84757be6b6d13921, 0x3fbbcfc0b524988b,
	0xbd11ed47c8928df9, 0x3c26b59e41c2f4c5, 0x677a5137e883fdb3, 0xff74e943b03b93dd,
	0xfe5ebbcb10b2bb97, 0xb021f1de3235e7e7, 0x33509eb2e743a58f, 0x390f9da41279fb7d,
	0xe5cb0154f031c559, 0x93074695ba4ddb6d, 0x81c471caa636247f, 0xe1347289b5a1d749,
	0x286f21c3f76ce2ff, 0x00be84a2173e8ac7, 0x1595065ca215b88b, 0xf95877595b018809,
	0x9c2efe3c5516f887, 0x373294604679382b, 0xaf1ff7a888adcd35, 0x18ddf279a2c5800b,
	0x18ddf279a2c5800b, 0x505a90e2542582cb, 0x5bacad2cd8d5dc2b, 0xfe3152bcbff89f41,
	0xe1467e88bf829351, 0xb8001adb9e31b4d5, 0x2803ac06a0cbb91f, 0x1904b5d698805799,
	0xe12a648b5c831461, 0x3516abbd6160cfa9, 0xac46d25f12fe036d, 0x78bfa1da906b00ef,
	0xf6390338b7f111bd, 0x0f25f80f538255d9, 0x4ec8ca55b8db140f, 0x4ff670740b9b30a1,
	0x8fd032443a07f325, 0x80dfe7965c83eeb5, 0xa3dc1714d1213afd, 0x205b7bbfcdc62007,
	0xa78126bbe140a093, 0x9de1dc61ca7550cf, 0x84f0046d01b492c5, 0x2d91810b945de0f3,
	0xf5408b7f6008aa71, 0x43707f4863034149, 0xdac65fb9679279d5, 0xc48406e7d1114eb7,
	0xa7dc9ed3c88e1271, 0xfb25b2efdb9cb30d, 0x1bebda0951c4df63, 0x5c85e975580ee5bd,
	0x1591bc60082cb137, 0x2c38606318ef25d7, 0x76ca72f7c5c63e27, 0xf04a75d17baa0915,
	0x77458175139ae30d, 0x0e6c1330bc1b9421, 0xdf87d2b5797e8293, 0xefa5c703e1e68925,
	0x2b6b1b3278b4f6e1, 0xceee27b382394249, 0xd74e3829f5dab91d, 0xfdb17989c26b5f1f,
	0xc1b7d18781530845, 0x7b4436b2105a8561, 0x7ba7c0418372a7d7, 0x9dbc5c67feb6c639,
	0x502686d7f6ff6b8f, 0x6101855406be7a1f, 0x9956afb5806930e7, 0xe1f0ee88af40f7c5,
	0x984b057bda5c1151, 0x9a49819acc13ea05, 0x8ef0dead0896ef27, 0x71f7826efe292b21,
	0xad80a480e46986ef, 0x01cdc0ebf5e0c6f7, 0x6e06f839968f68db, 0xdd5943ab56e76139,
	0xcdcf31bf8604c5e7, 0x7e2b4a847054a1cb, 0x0ca75697a4d3d0f5, 0x4703f53ac514a98b,
}

/*
	inverses of reduced_factorial_odd_part values modulo 2**64.

Python code to generate the values:

	import math

	for n in range(128):
	    fac = math.factorial(n)
	    fac_odd_part = fac // (fac & -fac)
	    inverted_fac_odd_part = pow(fac_odd_part, -1, 2**64)
	    print(f"{inverted_fac_odd_part:#018x}u")
*/
var inverted_factorial_odd_part = [128]uint64{
	0x0000000000000001, 0x0000000000000001, 0x0000000000000001, 0xaaaaaaaaaaaaaaab,
	0xaaaaaaaaaaaaaaab, 0xeeeeeeeeeeeeeeef, 0x4fa4fa4fa4fa4fa5, 0x2ff2ff2ff2ff2ff3,
	0x2ff2ff2ff2ff2ff3, 0x938cc70553e3771b, 0xb71c27cddd93e49f, 0xb38e3229fcdee63d,
	0xe684bb63544a4cbf, 0xc2f684917ca340fb, 0xf747c9cba417526d, 0xbb26eb51d7bd49c3,
	0xbb26eb51d7bd49c3, 0xb0a7efb985294093, 0xbe4b8c69f259eabb, 0x6854d17ed6dc4fb9,
	0xe1aa904c915f4325, 0x3b8206df131cead1, 0x79c6009fea76fe13, 0xd8c5d381633cd365,
	0x4841f12b21144677, 0x4a91ff68200b0d0f, 0x8f9513a58c4f9e8b, 0x2b3e690621a42251,
	0x4f520f00e03c04e7, 0x2edf84ee600211d3, 0xadcaa2764aaacdfd, 0x161f4f9033f4fe63,
	0x161f4f9033f4fe63, 0xbada2932ea4d3e03, 0xcec189f3efaa30d3, 0xf7475bb68330bf91,
	0x37eb7bf7d5b01549, 0x46b35660a4e91555, 0xa567c12d81f151f7, 0x4c724007bb2071b1,
	0x0f4a0cce58a016bd, 0xfa21068e66106475, 0x244ab72b5a318ae1, 0x366ce67e080d0f23,
	0xd666fdae5dd2a449, 0xd740ddd0acc06a0d, 0xb050bbbb28e6f97b, 0x70b003fe890a5c75,
	0xd03aabff83037427, 0x13ec4ca72c783bd7, 0x90282c06afdbd96f, 0x4414ddb9db4a95d5,
	0xa2c68735ae6832e9, 0xbf72d71455676665, 0xa8469fab6b759b7f, 0xc1e55b56e606caf9,
	0x40455630fc4a1cff, 0x0120a7b0046d16f7, 0xa7c3553b08faef23, 0x9f0bfd1b08d48639,
	0xa433ffce9a304d37, 0xa22ad1d53915c683, 0xcb6cbc723ba5dd1d, 0x547fb1b8ab9d0ba3,
	0x547fb1b8ab9d0ba3, 0x8f15a826498852e3, 0x32e1a03f38880283, 0x3de4cce63283f0c1,
	0x5dfe6667e4da95b1, 0xfda6eeeef479e47d, 0xf14de991cc7882df, 0xe68db79247630ca9,
	0xa7d6db8207ee8fa1, 0x255e1f0fcf034499, 0xc9a8990e43dd7e65, 0x3279b6f289702e0f,
	0xe7b5905d9b71b195, 0x03025ba41ff0da69, 0xb7df3d6d3be55aef, 0xf89b212ebff2b361,
	0xfe856d095996f0ad, 0xd6e533e9fdf20f9d, 0xf8c0e84a63da3255, 0xa677876cd91b4db7,
	0x07ed4f97780d7d9b, 0x90a8705f258db62f, 0xa41bbb2be31b1c0d, 0x6ec28690b038383b,
	0xdb860c3bb2edd691, 0x0838286838a980f9, 0x558417a74b36f77d, 0x71779afc3646ef07,
	0x743cda377ccb6e91, 0x7fdf9f3fe89153c5, 0xdc97d25df49b9a4b, 0x76321a778eb37d95,
	0x7cbb5e27da3bd487, 0x9cff4ade1a009de7, 0x70eb166d05c15197, 0xdcf0460b71d5fe3d,
	0x5ac1ee5260b6a3c5, 0xc922dedfdd78efe1, 0xe5d381dc3b8eeb9b, 0xd57e5347bafc6aad,
	0x86939040983acd21, 0x395b9d69740a4ff9, 0x1467299c8e43d135, 0x5fe440fcad975cdf,
	0xcaa9a39794a6ca8d, 0xf61dbd640868dea1, 0xac09d98d74843be7, 0x2b103b9e1a6b4809,
	0x2ab92d16960f536f, 0x6653323d5e3681df, 0xefd48c1c0624e2d7, 0xa496fefe04816f0d,
	0x1754a7b07bbdd7b1, 0x23353c829a3852cd, 0xbf831261abd59097, 0x57a8e656df0618e1,
	0x16e9206c3100680f, 0xadad4c6ee921dac7, 0x635f2b3860265353, 0xdd6d0059f44b3d09,
	0xac4dd6b894447dd7, 0x42ea183eeaa87be3, 0x15612d1550ee5b5d, 0x226fa19d656cb623,
}

/* exponent of the largest power of 2 dividing factorial(n), for n in range(68)

Python code to generate the values:

import math

for n in range(128):
    fac = math.factorial(n)
    fac_trailing_zeros = (fac & -fac).bit_length() - 1
    print(fac_trailing_zeros)
*/

var factorial_trailing_zeros = [128]uint8{
	0, 0, 1, 1, 3, 3, 4, 4, 7, 7, 8, 8, 10, 10, 11, 11, //  0-15
	15, 15, 16, 16, 18, 18, 19, 19, 22, 22, 23, 23, 25, 25, 26, 26, // 16-31
	31, 31, 32, 32, 34, 34, 35, 35, 38, 38, 39, 39, 41, 41, 42, 42, // 32-47
	46, 46, 47, 47, 49, 49, 50, 50, 53, 53, 54, 54, 56, 56, 57, 57, // 48-63
	63, 63, 64, 64, 66, 66, 67, 67, 70, 70, 71, 71, 73, 73, 74, 74, // 64-79
	78, 78, 79, 79, 81, 81, 82, 82, 85, 85, 86, 86, 88, 88, 89, 89, // 80-95
	94, 94, 95, 95, 97, 97, 98, 98, 101, 101, 102, 102, 104, 104, 105, 105, // 96-111
	109, 109, 110, 110, 112, 112, 113, 113, 116, 116, 117, 117, 119, 119, 120, 120, // 112-127
}

/* Number of permutations and combinations.
 * P(n, k) = n! / (n-k)!
 * C(n, k) = P(n, k) / k!
 */

/* Maps k to the maximal n so that 2*k-1 <= n <= 127 and C(n, k)
 * fits into a uint64_t.  Exclude k = 1, because the second fast
 * path is faster for this case.*/
var fast_comb_limits1 = [...]uint8{
	0, 0, 127, 127, 127, 127, 127, 127, // 0-7
	127, 127, 127, 127, 127, 127, 127, 127, // 8-15
	116, 105, 97, 91, 86, 82, 78, 76, // 16-23
	74, 72, 71, 70, 69, 68, 68, 67, // 24-31
	67, 67, 67, // 32-34
}

/* Maps k to the maximal n so that 2*k-1 <= n <= 127 and C(n, k)*k
 * fits into a long long (which is at least 64 bit).  Only contains
 * items larger than in fast_comb_limits1. */
var fast_comb_limits2 = [...]uint64{
	0, math.MaxUint64, 4294967296, 3329022, 102570, 13467, 3612, 1449, // 0-7
	746, 453, 308, 227, 178, 147, // 8-13
}

/* Maps k to the maximal n so that k <= n and P(n, k)
 * fits into a long long (which is at least 64 bit). */
var fast_perm_limits = [...]uint64{
	0, math.MaxUint64, 4294967296, 2642246, 65537, 7133, 1627, 568, // 0-7
	259, 142, 88, 61, 45, 36, 30, 26, // 8-15
	24, 22, 21, 20, 20, // 16-20
}

/* Calculate C(n, k) for n in the 63-bit range. */

// perm_comb_small returns C(n, k) if iscomb, else P(n, k), for n in the
// 63-bit range and k != 0. orochi: the static tables of its blocks are
// the package variables above.
func perm_comb_small(ts *ThreadState, n, k uint64, iscomb int) Value {
	var j uint64
	var a, b Value

	/* For small enough n and k the result fits in the 64-bit range and can
	 * be calculated without allocating intermediate PyLong objects. */
	if iscomb != 0 {
		if k < uint64(len(fast_comb_limits1)) && n <= uint64(fast_comb_limits1[k]) {
			/*
			   comb(n, k) fits into a uint64_t. We compute it as

			       comb_odd_part << shift

			   where 2**shift is the largest power of two dividing comb(n, k)
			   and comb_odd_part is comb(n, k) >> shift. comb_odd_part can be
			   calculated efficiently via arithmetic modulo 2**64, using three
			   lookups and two uint64_t multiplications.
			*/
			comb_odd_part := reduced_factorial_odd_part[n] *
				inverted_factorial_odd_part[k] *
				inverted_factorial_odd_part[n-k]
			shift := int(factorial_trailing_zeros[n]) -
				int(factorial_trailing_zeros[k]) -
				int(factorial_trailing_zeros[n-k])
			return PyLong_FromUnsignedLongLong(comb_odd_part << shift)
		}

		if k < uint64(len(fast_comb_limits2)) && n <= fast_comb_limits2[k] {
			/* C(n, k) = C(n, k-1) * (n-k+1) / k */
			result := n
			for i := uint64(1); i < k; {
				n--
				result *= n
				i++
				result /= i
			}
			return PyLong_FromUnsignedLongLong(result)
		}
	} else {
		if k < uint64(len(fast_perm_limits)) && n <= fast_perm_limits[k] {
			if n <= 127 {
				/* P(n, k) fits into a uint64_t. */
				perm_odd_part := reduced_factorial_odd_part[n] *
					inverted_factorial_odd_part[n-k]
				shift := int(factorial_trailing_zeros[n]) -
					int(factorial_trailing_zeros[n-k])
				return PyLong_FromUnsignedLongLong(perm_odd_part << shift)
			}

			/* P(n, k) = P(n, k-1) * (n-k+1) */
			result := n
			for i := uint64(1); i < k; {
				n--
				result *= n
				i++
			}
			return PyLong_FromUnsignedLongLong(result)
		}
	}

	/* For larger n use recursive formulas:
	 *
	 *   P(n, k) = P(n, j) * P(n-j, k-j)
	 *   C(n, k) = C(n, j) * C(n-j, k-j) // C(k, j)
	 */
	if _Py_CheckVisit(ts) != 0 { // orochi: see factorial_partial_product
		return NULL
	}
	j = k / 2
	a = perm_comb_small(ts, n, j, iscomb)
	if a.IsNULL() {
		return NULL
	}
	b = perm_comb_small(ts, n-j, k-j, iscomb)
	if b.IsNULL() {
		goto error
	}
	a = PyNumber_Multiply(ts, a, b)
	if iscomb != 0 && !a.IsNULL() {
		b = perm_comb_small(ts, k, j, 1)
		if b.IsNULL() {
			goto error
		}
		a = PyNumber_FloorDivide(ts, a, b)
	}
	return a

error:
	return NULL
}

/* Calculate P(n, k) or C(n, k) using recursive formulas.
 * It is more efficient than sequential multiplication thanks to
 * Karatsuba multiplication.
 */
func perm_comb(ts *ThreadState, n Value, k uint64, iscomb int) Value {
	if k == 0 {
		return PyLong_FromLong(1)
	}
	if k == 1 {
		return n
	}

	/* P(n, k) = P(n, j) * P(n-j, k-j) */
	/* C(n, k) = C(n, j) * C(n-j, k-j) // C(k, j) */
	j := k / 2
	var a, b Value
	var t Value
	a = perm_comb(ts, n, j, iscomb)
	if a.IsNULL() {
		return NULL
	}
	t = PyLong_FromUnsignedLongLong(j)
	n = PyNumber_Subtract(ts, n, t)
	if n.IsNULL() {
		goto error
	}
	b = perm_comb(ts, n, k-j, iscomb)
	if b.IsNULL() {
		goto error
	}
	a = PyNumber_Multiply(ts, a, b)
	if iscomb != 0 && !a.IsNULL() {
		b = perm_comb_small(ts, k, j, 1)
		if b.IsNULL() {
			goto error
		}
		a = PyNumber_FloorDivide(ts, a, b)
	}
	return a

error:
	return NULL
}

const math_integer_perm__doc__ = "perm($module, n, k=None, /)\n" +
	"--\n" +
	"\n" +
	"Number of ways to choose k items from n items without repetition and with order.\n" +
	"\n" +
	"Evaluates to n! / (n - k)! when k <= n and evaluates\n" +
	"to zero when k > n.\n" +
	"\n" +
	"If k is not specified or is None, then k defaults to n\n" +
	"and the function returns n!.\n" +
	"\n" +
	"Raises ValueError if either of the arguments are negative."

// math_integer_perm is the parsing of perm's arguments that Argument Clinic
// generates.
func math_integer_perm(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var n Value
	k := Py_None

	if !_PyArg_CheckPositional(ts, "perm", nargs, 1, 2) {
		goto exit
	}
	n = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	k = args[1]
skip_optional:
	return_value = math_integer_perm_impl(ts, module, n, k)

exit:
	return return_value
}

/*[clinic input]
math.integer.perm

    n: object
    k: object = None
    /

Number of ways to choose k items from n items without repetition and with order.

Evaluates to n! / (n - k)! when k <= n and evaluates
to zero when k > n.

If k is not specified or is None, then k defaults to n
and the function returns n!.

Raises ValueError if either of the arguments are negative.
[clinic start generated code]*/

func math_integer_perm_impl(ts *ThreadState, module, n, k Value) Value {
	const LLONG_MAX = math.MaxInt64
	result := NULL
	var overflow, cmp int
	var ki, ni int64

	if Is(k, Py_None) {
		return math_integer_factorial(ts, module, n)
	}
	n = PyNumber_Index(ts, n)
	if n.IsNULL() {
		return NULL
	}
	k = PyNumber_Index(ts, k)
	if k.IsNULL() {
		return NULL
	}

	if _PyLong_IsNegative(n) {
		PyErr_SetString(ts, PyExc_ValueError,
			"n must be a non-negative integer")
		goto error
	}
	if _PyLong_IsNegative(k) {
		PyErr_SetString(ts, PyExc_ValueError,
			"k must be a non-negative integer")
		goto error
	}

	cmp = PyObject_RichCompareBool(ts, n, k, Py_LT)
	if cmp != 0 {
		if cmp > 0 {
			result = PyLong_FromLong(0)
			goto done
		}
		goto error
	}

	ki, overflow = PyLong_AsLongLongAndOverflow(ts, k)
	if overflow > 0 {
		PyErr_Format(ts, PyExc_OverflowError,
			"k must not exceed %lld",
			int64(LLONG_MAX))
		goto error
	}

	ni, overflow = PyLong_AsLongLongAndOverflow(ts, n)
	if overflow == 0 && ki > 1 {
		result = perm_comb_small(ts, uint64(ni), uint64(ki), 0)
	} else {
		result = perm_comb(ts, n, uint64(ki), 0)
	}

done:
	return result

error:
	return NULL
}

const math_integer_comb__doc__ = "comb($module, n, k, /)\n" +
	"--\n" +
	"\n" +
	"Number of ways to choose k items from n items without repetition and without order.\n" +
	"\n" +
	"Evaluates to n! / (k! * (n - k)!) when k <= n and evaluates\n" +
	"to zero when k > n.\n" +
	"\n" +
	"Also called the binomial coefficient because it is equivalent\n" +
	"to the coefficient of k-th term in polynomial expansion of the\n" +
	"expression (1 + x)**n.\n" +
	"\n" +
	"Raises ValueError if either of the arguments are negative."

// math_integer_comb is the parsing of comb's arguments that Argument Clinic
// generates.
func math_integer_comb(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var n, k Value

	if !_PyArg_CheckPositional(ts, "comb", nargs, 2, 2) {
		goto exit
	}
	n = args[0]
	k = args[1]
	return_value = math_integer_comb_impl(ts, module, n, k)

exit:
	return return_value
}

/*[clinic input]
math.integer.comb

    n: object
    k: object
    /

Number of ways to choose k items from n items without repetition and without order.

Evaluates to n! / (k! * (n - k)!) when k <= n and evaluates
to zero when k > n.

Also called the binomial coefficient because it is equivalent
to the coefficient of k-th term in polynomial expansion of the
expression (1 + x)**n.

Raises ValueError if either of the arguments are negative.

[clinic start generated code]*/

func math_integer_comb_impl(ts *ThreadState, module, n, k Value) Value {
	const LLONG_MAX = math.MaxInt64
	result := NULL
	var temp Value
	var overflow, cmp int
	var ki, ni int64

	n = PyNumber_Index(ts, n)
	if n.IsNULL() {
		return NULL
	}
	k = PyNumber_Index(ts, k)
	if k.IsNULL() {
		return NULL
	}

	if _PyLong_IsNegative(n) {
		PyErr_SetString(ts, PyExc_ValueError,
			"n must be a non-negative integer")
		goto error
	}
	if _PyLong_IsNegative(k) {
		PyErr_SetString(ts, PyExc_ValueError,
			"k must be a non-negative integer")
		goto error
	}

	ni, overflow = PyLong_AsLongLongAndOverflow(ts, n)
	if overflow == 0 {
		ki, overflow = PyLong_AsLongLongAndOverflow(ts, k)
		if overflow != 0 || ki > ni {
			result = PyLong_FromLong(0)
			goto done
		}

		ki = min(ki, ni-ki)
		if ki > 1 {
			result = perm_comb_small(ts, uint64(ni), uint64(ki), 1)
			goto done
		}
		/* For k == 1 just return the original n in perm_comb(). */
	} else {
		/* k = min(k, n - k) */
		temp = PyNumber_Subtract(ts, n, k)
		if temp.IsNULL() {
			goto error
		}
		if _PyLong_IsNegative(temp) {
			result = PyLong_FromLong(0)
			goto done
		}
		cmp = PyObject_RichCompareBool(ts, temp, k, Py_LT)
		if cmp > 0 {
			k = temp
		} else {
			if cmp < 0 {
				goto error
			}
		}

		ki, overflow = PyLong_AsLongLongAndOverflow(ts, k)
		if overflow != 0 {
			PyErr_Format(ts, PyExc_OverflowError,
				"min(n - k, k) must not exceed %lld",
				int64(LLONG_MAX))
			goto error
		}
	}

	result = perm_comb(ts, n, uint64(ki), 1)

done:
	return result

error:
	return NULL
}

// math_integer_exec fixes the __name__ attribute of the module and the
// __module__ attribute of its functions.
func math_integer_exec(ts *ThreadState, module Value) int {
	name := PyUnicode_FromString("math.integer")
	if PyObject_SetAttrString(ts, module, "__name__", name) < 0 {
		return -1
	}
	for i := range math_integer_methods {
		obj := PyObject_GetAttrString(ts, module, math_integer_methods[i].MlName)
		if obj.IsNULL() {
			return -1
		}
		if PyObject_SetAttrString(ts, obj, "__module__", name) < 0 {
			return -1
		}
	}
	return 0
}

// math_integer_methods are the functions of the math.integer module.
var math_integer_methods = []PyMethodDef{
	{MlName: "comb", MlMeth: methFastcall(math_integer_comb), MlFlags: METH_FASTCALL, MlDoc: math_integer_comb__doc__},
	{MlName: "factorial", MlMeth: methO(math_integer_factorial), MlFlags: METH_O, MlDoc: math_integer_factorial__doc__},
	{MlName: "gcd", MlMeth: methFastcall(math_integer_gcd), MlFlags: METH_FASTCALL, MlDoc: math_integer_gcd__doc__},
	{MlName: "isqrt", MlMeth: methO(math_integer_isqrt), MlFlags: METH_O, MlDoc: math_integer_isqrt__doc__},
	{MlName: "lcm", MlMeth: methFastcall(math_integer_lcm), MlFlags: METH_FASTCALL, MlDoc: math_integer_lcm__doc__},
	{MlName: "perm", MlMeth: methFastcall(math_integer_perm), MlFlags: METH_FASTCALL, MlDoc: math_integer_perm__doc__},
}

// math_integer_module_doc is the doc of the module (C's module_doc).
const math_integer_module_doc = "This module provides access to integer related mathematical functions."

// math_integer_module is the definition of the math.integer module.
var math_integer_module = PyModuleDef{
	MName:    "math.integer",
	MDoc:     math_integer_module_doc,
	MMethods: math_integer_methods,
	MExec:    math_integer_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__math_integer makes the math.integer module.
func PyInit__math_integer(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &math_integer_module)
}

func init() {
	PyImport_AppendInittab("_math_integer", PyInit__math_integer)
}
