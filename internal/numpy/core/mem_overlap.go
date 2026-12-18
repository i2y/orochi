// Translates numpy/_core/src/common/mem_overlap.c of NumPy 2.5.5: solving
// for memory overlap of strided arrays as a bounded Diophantine problem
// (Copyright (c) 2015 Pauli Virtanen; see the C file for the explanation
// of the method).
//
// orochi: how this differs from NumPy: the work arrays (Ep, Gamma,
// Epsilon) are Go slices, so the memory-error result disappears; qsort is
// sort.SliceStable with diophantine_sort_A's order (C's qsort is not
// stable, but terms with equal coefficients are interchangeable for the
// decision).

package core

import "sort"

// mem_overlap_t is the answer of the solver (mem_overlap.h).
type mem_overlap_t = int

const (
	MEM_OVERLAP_NO       mem_overlap_t = 0  /* no solution exists */
	MEM_OVERLAP_YES      mem_overlap_t = 1  /* solution found */
	MEM_OVERLAP_TOO_HARD mem_overlap_t = -1 /* max_work exceeded */
	MEM_OVERLAP_OVERFLOW mem_overlap_t = -2 /* algorithm failed due to integer overflow */
	MEM_OVERLAP_ERROR    mem_overlap_t = -3 /* invalid input */
)

// diophantine_term_t is a term of the problem (mem_overlap.h).
type diophantine_term_t struct {
	a  int64
	ub int64
}

/**
 * Euclid's algorithm for GCD.
 *
 * Solves for gamma*a1 + epsilon*a2 == gcd(a1, a2)
 * providing |gamma| < |a2|/gcd, |epsilon| < |a1|/gcd.
 */
func euclid(a1, a2 int64, a_gcd, gamma, epsilon *int64) {
	var gamma1, gamma2, epsilon1, epsilon2, r int64

	gamma1 = 1
	gamma2 = 0
	epsilon1 = 0
	epsilon2 = 1

	/* The numbers remain bounded by |a1|, |a2| during
	   the iteration, so no integer overflows */
	for {
		if a2 > 0 {
			r = a1 / a2
			a1 -= r * a2
			gamma1 -= r * gamma2
			epsilon1 -= r * epsilon2
		} else {
			*a_gcd = a1
			*gamma = gamma1
			*epsilon = epsilon1
			break
		}

		if a1 > 0 {
			r = a2 / a1
			a2 -= r * a1
			gamma2 -= r * gamma1
			epsilon2 -= r * epsilon1
		} else {
			*a_gcd = a2
			*gamma = gamma2
			*epsilon = epsilon2
			break
		}
	}
}

/**
 * Precompute GCD and bounds transformations
 */
func diophantine_precompute(n int,
	E []diophantine_term_t,
	Ep []diophantine_term_t,
	Gamma, Epsilon []int64) bool {
	var a_gcd, gamma, epsilon, c1, c2 int64
	overflow := false

	euclid(E[0].a, E[1].a, &a_gcd, &gamma, &epsilon)
	Ep[0].a = a_gcd
	Gamma[0] = gamma
	Epsilon[0] = epsilon

	if n > 2 {
		c1 = E[0].a / a_gcd
		c2 = E[1].a / a_gcd

		/* Ep[0].ub = E[0].ub * c1 + E[1].ub * c2; */
		Ep[0].ub = safe_add(safe_mul(E[0].ub, c1, &overflow),
			safe_mul(E[1].ub, c2, &overflow), &overflow)
		if overflow {
			return true
		}
	}

	for j := 2; j < n; j++ {
		euclid(Ep[j-2].a, E[j].a, &a_gcd, &gamma, &epsilon)
		Ep[j-1].a = a_gcd
		Gamma[j-1] = gamma
		Epsilon[j-1] = epsilon

		if j < n-1 {
			c1 = Ep[j-2].a / a_gcd
			c2 = E[j].a / a_gcd

			/* Ep[j-1].ub = c1 * Ep[j-2].ub + c2 * E[j].ub; */
			Ep[j-1].ub = safe_add(safe_mul(c1, Ep[j-2].ub, &overflow),
				safe_mul(c2, E[j].ub, &overflow), &overflow)

			if overflow {
				return true
			}
		}
	}

	return false
}

/**
 * Depth-first bounded Euclid search
 */
func diophantine_dfs(n, v int,
	E []diophantine_term_t,
	Ep []diophantine_term_t,
	Gamma, Epsilon []int64,
	b int64,
	max_work int,
	require_ub_nontrivial bool,
	x []int64,
	count *int) mem_overlap_t {
	var a_gcd, gamma, epsilon, a1, u1, a2, u2, c, r, c1, c2, t, t_l, t_u, b2, x1, x2 int64
	var x10, x20, t_l1, t_l2, t_u1, t_u2 npy_extint128_t
	var res mem_overlap_t
	overflow := false

	if max_work >= 0 && *count >= max_work {
		return MEM_OVERLAP_TOO_HARD
	}

	/* Fetch precomputed values for the reduced problem */
	if v == 1 {
		a1 = E[0].a
		u1 = E[0].ub
	} else {
		a1 = Ep[v-2].a
		u1 = Ep[v-2].ub
	}

	a2 = E[v].a
	u2 = E[v].ub

	a_gcd = Ep[v-1].a
	gamma = Gamma[v-1]
	epsilon = Epsilon[v-1]

	/* Generate set of allowed solutions */
	c = b / a_gcd
	r = b % a_gcd
	if r != 0 {
		*count++
		return MEM_OVERLAP_NO
	}

	c1 = a2 / a_gcd
	c2 = a1 / a_gcd

	/*
	  The set to enumerate is:
	  x1 = gamma*c + c1*t
	  x2 = epsilon*c - c2*t
	  t integer
	  0 <= x1 <= u1
	  0 <= x2 <= u2
	  and we have c, c1, c2 >= 0
	*/

	x10 = mul_64_64(gamma, c)
	x20 = mul_64_64(epsilon, c)

	t_l1 = ceildiv_128_64(neg_128(x10), c1)
	t_l2 = ceildiv_128_64(sub_128(x20, to_128(u2), &overflow), c2)

	t_u1 = floordiv_128_64(sub_128(to_128(u1), x10, &overflow), c1)
	t_u2 = floordiv_128_64(x20, c2)

	if overflow {
		return MEM_OVERLAP_OVERFLOW
	}

	if gt_128(t_l2, t_l1) {
		t_l1 = t_l2
	}

	if gt_128(t_u1, t_u2) {
		t_u1 = t_u2
	}

	if gt_128(t_l1, t_u1) {
		*count++
		return MEM_OVERLAP_NO
	}

	t_l = to_64(t_l1, &overflow)
	t_u = to_64(t_u1, &overflow)

	x10 = add_128(x10, mul_64_64(c1, t_l), &overflow)
	x20 = sub_128(x20, mul_64_64(c2, t_l), &overflow)

	t_u = safe_sub(t_u, t_l, &overflow)
	t_l = 0
	x1 = to_64(x10, &overflow)
	x2 = to_64(x20, &overflow)

	if overflow {
		return MEM_OVERLAP_OVERFLOW
	}

	/* The bounds t_l, t_u ensure the x computed below do not overflow */

	if v == 1 {
		/* Base case */
		if t_u >= t_l {
			x[0] = x1 + c1*t_l
			x[1] = x2 - c2*t_l
			if require_ub_nontrivial {
				is_ub_trivial := true
				for j := 0; j < n; j++ {
					if x[j] != E[j].ub/2 {
						is_ub_trivial = false
						break
					}
				}
				if is_ub_trivial {
					/* Ignore 'trivial' solution */
					*count++
					return MEM_OVERLAP_NO
				}
			}
			return MEM_OVERLAP_YES
		}
		*count++
		return MEM_OVERLAP_NO
	} else {
		/* Recurse to all candidates */
		for t = t_l; t <= t_u; t++ {
			x[v] = x2 - c2*t

			/* b2 = b - a2*x[v]; */
			b2 = safe_sub(b, safe_mul(a2, x[v], &overflow), &overflow)
			if overflow {
				return MEM_OVERLAP_OVERFLOW
			}

			res = diophantine_dfs(n, v-1, E, Ep, Gamma, Epsilon,
				b2, max_work, require_ub_nontrivial,
				x, count)
			if res != MEM_OVERLAP_NO {
				return res
			}
		}
		*count++
		return MEM_OVERLAP_NO
	}
}

/**
 * Solve bounded Diophantine equation
 *
 * The problem considered is::
 *
 *     A[0] x[0] + A[1] x[1] + ... + A[n-1] x[n-1] == b
 *     0 <= x[i] <= U[i]
 *     A[i] > 0
 *
 * Solve via depth-first Euclid's algorithm, as explained in [1].
 *
 * If require_ub_nontrivial!=0, look for solutions to the problem
 * where b = A[0]*(U[0]/2) + ... + A[n]*(U[n-1]/2) but ignoring
 * the trivial solution x[i] = U[i]/2. All U[i] must be divisible by 2.
 * The value given for `b` is ignored in this case.
 */
func solve_diophantine(n int, E []diophantine_term_t, b int64,
	max_work int, require_ub_nontrivial bool, x []int64) mem_overlap_t {
	for j := 0; j < n; j++ {
		if E[j].a <= 0 {
			return MEM_OVERLAP_ERROR
		} else if E[j].ub < 0 {
			return MEM_OVERLAP_NO
		}
	}

	if require_ub_nontrivial {
		ub_sum := int64(0)
		overflow := false
		for j := 0; j < n; j++ {
			if E[j].ub%2 != 0 {
				return MEM_OVERLAP_ERROR
			}
			ub_sum = safe_add(ub_sum,
				safe_mul(E[j].a, E[j].ub/2, &overflow),
				&overflow)
		}
		if overflow {
			return MEM_OVERLAP_ERROR
		}
		b = ub_sum
	}

	if b < 0 {
		return MEM_OVERLAP_NO
	}

	if n == 0 {
		if require_ub_nontrivial {
			/* Only trivial solution for 0-variable problem */
			return MEM_OVERLAP_NO
		}
		if b == 0 {
			return MEM_OVERLAP_YES
		}
		return MEM_OVERLAP_NO
	} else if n == 1 {
		if require_ub_nontrivial {
			/* Only trivial solution for 1-variable problem */
			return MEM_OVERLAP_NO
		}
		if b%E[0].a == 0 {
			x[0] = b / E[0].a
			if x[0] >= 0 && x[0] <= E[0].ub {
				return MEM_OVERLAP_YES
			}
		}
		return MEM_OVERLAP_NO
	} else {
		count := 0
		Ep := make([]diophantine_term_t, n)
		Epsilon := make([]int64, n)
		Gamma := make([]int64, n)

		if diophantine_precompute(n, E, Ep, Gamma, Epsilon) {
			return MEM_OVERLAP_OVERFLOW
		}
		return diophantine_dfs(n, n-1, E, Ep, Gamma, Epsilon, b, max_work,
			require_ub_nontrivial, x, &count)
	}
}

// diophantine_sort_A sorts terms by decreasing coefficient.
func diophantine_sort_A(E []diophantine_term_t) {
	sort.SliceStable(E, func(i, j int) bool { return E[i].a > E[j].a })
}

/**
 * Simplify Diophantine decision problem.
 *
 * Combine identical coefficients, remove unnecessary variables, and trim
 * bounds.
 *
 * The feasible/infeasible decision result is retained.
 *
 * Returns: 0 (success), -1 (integer overflow).
 */
func diophantine_simplify(n *int, E []diophantine_term_t, b int64) int {
	overflow := false

	/* Skip obviously infeasible cases */
	for j := 0; j < *n; j++ {
		if E[j].ub < 0 {
			return 0
		}
	}

	if b < 0 {
		return 0
	}

	/* Sort vs. coefficients */
	diophantine_sort_A(E[:*n])

	/* Combine identical coefficients */
	m := *n
	i := 0
	for j := 1; j < m; j++ {
		if E[i].a == E[j].a {
			E[i].ub = safe_add(E[i].ub, E[j].ub, &overflow)
			*n--
		} else {
			i++
			if i != j {
				E[i] = E[j]
			}
		}
	}

	/* Trim bounds and remove unnecessary variables */
	m = *n
	i = 0
	for j := 0; j < m; j++ {
		E[j].ub = min(E[j].ub, b/E[j].a)
		if E[j].ub == 0 {
			/* If the problem is feasible at all, x[i]=0 */
			*n--
		} else {
			if i != j {
				E[i] = E[j]
			}
			i++
		}
	}

	if overflow {
		return -1
	}
	return 0
}

/* Gets a half-open range [start, end) of offsets from the data pointer */
func offset_bounds_from_strides(itemsize npy_intp, nd int, dims, strides []npy_intp,
	lower_offset, upper_offset *npy_intp) {
	lower := npy_intp(0)
	upper := npy_intp(0)

	for i := 0; i < nd; i++ {
		if dims[i] == 0 {
			/* If the array size is zero, return an empty range */
			*lower_offset = 0
			*upper_offset = 0
			return
		}
		/* Expand either upwards or downwards depending on stride */
		max_axis_offset := strides[i] * (dims[i] - 1)
		if max_axis_offset > 0 {
			upper += max_axis_offset
		} else {
			lower += max_axis_offset
		}
	}
	/* Return a half-open range */
	upper += itemsize
	*lower_offset = lower
	*upper_offset = upper
}

/* Gets a half-open range [start, end) which contains the array data */
// orochi: the addresses are those of the data's Go buffer (dataptr.addr),
// compared only with each other.
func get_array_memory_extents(arr *PyArrayObject, out_start, out_end *npy_uintp, num_bytes *npy_uintp) {
	var low, upper npy_intp
	offset_bounds_from_strides(PyArray_ITEMSIZE(arr), PyArray_NDIM(arr),
		PyArray_DIMS(arr), PyArray_STRIDES(arr),
		&low, &upper)
	*out_start = npy_uintp(PyArray_DATA(arr).addr()) + npy_uintp(low)
	*out_end = npy_uintp(PyArray_DATA(arr).addr()) + npy_uintp(upper)

	*num_bytes = npy_uintp(PyArray_ITEMSIZE(arr))
	for j := 0; j < PyArray_NDIM(arr); j++ {
		*num_bytes *= npy_uintp(PyArray_DIM(arr, j))
	}
}

func strides_to_terms(arr *PyArrayObject, terms []diophantine_term_t,
	nterms *int, skip_empty bool) bool {
	for i := 0; i < PyArray_NDIM(arr); i++ {
		if skip_empty {
			if PyArray_DIM(arr, i) <= 1 || PyArray_STRIDE(arr, i) == 0 {
				continue
			}
		}

		terms[*nterms].a = int64(PyArray_STRIDE(arr, i))

		if terms[*nterms].a < 0 {
			terms[*nterms].a = -terms[*nterms].a
		}

		if terms[*nterms].a < 0 {
			/* integer overflow */
			return true
		}

		terms[*nterms].ub = int64(PyArray_DIM(arr, i) - 1)
		*nterms++
	}

	return false
}

/**
 * Determine whether two arrays share some memory.
 *
 * Returns: 0 (no shared memory), 1 (shared memory), or < 0 (failed to solve).
 *
 * Note that failures to solve can occur due to integer overflows, or effort
 * required solving the problem exceeding max_work.  The general problem is
 * NP-hard and worst case runtime is exponential in the number of dimensions.
 * max_work controls the amount of work done, either exact (max_work == -1), only
 * a simple memory extent check (max_work == 0), or set an upper bound
 * max_work > 0 for the number of solution candidates considered.
 */
func solve_may_share_memory(a, b *PyArrayObject, max_work int) mem_overlap_t {
	var rhs int64
	var terms [2*NPY_MAXDIMS + 2]diophantine_term_t
	var start1, end1, size1 npy_uintp
	var start2, end2, size2 npy_uintp
	var uintp_rhs npy_uintp
	var x [2*NPY_MAXDIMS + 2]int64
	var nterms int

	get_array_memory_extents(a, &start1, &end1, &size1)
	get_array_memory_extents(b, &start2, &end2, &size2)

	if !(start1 < end2 && start2 < end1 && start1 < end1 && start2 < end2) {
		/* Memory extents don't overlap */
		return MEM_OVERLAP_NO
	}

	if max_work == 0 {
		/* Too much work required, give up */
		return MEM_OVERLAP_TOO_HARD
	}

	/* Convert problem to Diophantine equation form with positive coefficients.
	   The bounds computed by offset_bounds_from_strides correspond to
	   all-positive strides.

	   start1 + sum(abs(stride1)*x1)
	   == start2 + sum(abs(stride2)*x2)
	   == end1 - 1 - sum(abs(stride1)*x1')
	   == end2 - 1 - sum(abs(stride2)*x2')

	   <=>

	   sum(abs(stride1)*x1) + sum(abs(stride2)*x2')
	   == end2 - 1 - start1

	   OR

	   sum(abs(stride1)*x1') + sum(abs(stride2)*x2)
	   == end1 - 1 - start2

	   We pick the problem with the smaller RHS (they are non-negative due to
	   the extent check above.)
	*/

	uintp_rhs = min(end2-1-start1, end1-1-start2)
	if uintp_rhs > 1<<63-1 {
		/* Integer overflow */
		return MEM_OVERLAP_OVERFLOW
	}
	rhs = int64(uintp_rhs)

	nterms = 0
	if strides_to_terms(a, terms[:], &nterms, true) {
		return MEM_OVERLAP_OVERFLOW
	}
	if strides_to_terms(b, terms[:], &nterms, true) {
		return MEM_OVERLAP_OVERFLOW
	}
	if PyArray_ITEMSIZE(a) > 1 {
		terms[nterms].a = 1
		terms[nterms].ub = int64(PyArray_ITEMSIZE(a) - 1)
		nterms++
	}
	if PyArray_ITEMSIZE(b) > 1 {
		terms[nterms].a = 1
		terms[nterms].ub = int64(PyArray_ITEMSIZE(b) - 1)
		nterms++
	}

	/* Simplify, if possible */
	if diophantine_simplify(&nterms, terms[:], rhs) != 0 {
		/* Integer overflow */
		return MEM_OVERLAP_OVERFLOW
	}

	/* Solve */
	return solve_diophantine(nterms, terms[:], rhs, max_work, false, x[:])
}

/**
 * Determine whether an array has internal overlap.
 *
 * Returns: 0 (no overlap), 1 (overlap), or < 0 (failed to solve).
 *
 * max_work and reasons for solver failures are as in solve_may_share_memory.
 */
func solve_may_have_internal_overlap(a *PyArrayObject, max_work int) mem_overlap_t {
	var terms [NPY_MAXDIMS + 1]diophantine_term_t
	var x [NPY_MAXDIMS + 1]int64
	var i, j, nterms int

	if PyArray_ISCONTIGUOUS(a) {
		/* Quick case */
		return MEM_OVERLAP_NO
	}

	/* The internal memory overlap problem is looking for two different
	   solutions to

	       sum(a*x) = b,   0 <= x[i] <= ub[i]

	   for any b. Equivalently,

	       sum(a*x0) - sum(a*x1) = 0

	   Mapping the coefficients on the left by x0'[i] = x0[i] if a[i] > 0
	   else ub[i]-x0[i] and opposite for x1, we have

	       sum(abs(a)*(x0' + x1')) = sum(abs(a)*ub)

	   Now, x0!=x1 if for some i we have x0'[i] + x1'[i] != ub[i].
	   We can now change variables to z[i] = x0'[i] + x1'[i] so the problem
	   becomes

	       sum(abs(a)*z) = sum(abs(a)*ub),   0 <= z[i] <= 2*ub[i],   z != ub

	   This can be solved with solve_diophantine.
	*/

	nterms = 0
	if strides_to_terms(a, terms[:], &nterms, false) {
		return MEM_OVERLAP_OVERFLOW
	}
	if PyArray_ITEMSIZE(a) > 1 {
		terms[nterms].a = 1
		terms[nterms].ub = int64(PyArray_ITEMSIZE(a) - 1)
		nterms++
	}

	/* Get rid of zero coefficients and empty terms */
	i = 0
	for j = 0; j < nterms; j++ {
		if terms[j].ub == 0 {
			continue
		} else if terms[j].ub < 0 {
			return MEM_OVERLAP_NO
		} else if terms[j].a == 0 {
			return MEM_OVERLAP_YES
		}
		if i != j {
			terms[i] = terms[j]
		}
		i++
	}
	nterms = i

	/* Double bounds to get the internal overlap problem */
	for j = 0; j < nterms; j++ {
		terms[j].ub *= 2
	}

	/* Sort vs. coefficients; cannot call diophantine_simplify because it may
	   change the decision problem inequality part */
	diophantine_sort_A(terms[:nterms])

	/* Solve */
	return solve_diophantine(nterms, terms[:], -1, max_work, true, x[:])
}
