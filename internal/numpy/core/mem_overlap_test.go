package core

import (
	"math/rand"
	"testing"
)

// TestMemOverlapDiophantineFuzz follows NumPy's test_diophantine_fuzz
// (numpy/_core/tests/test_mem_overlap.py): random bounded Diophantine
// problems, small enough to check by brute force, solved exactly
// (max_work -1), with and without diophantine_simplify.
func TestMemOverlapDiophantineFuzz(t *testing.T) {
	rng := rand.New(rand.NewSource(1234))
	pow6 := func(x int64) int64 { return x * x * x * x * x * x }
	for ndim := 0; ndim < 6; ndim++ {
		feasible, infeasible := 0, 0
		min_count := 200 / (ndim + 1)
		for tries := 0; min(feasible, infeasible) < min_count && tries < 100000; tries++ {
			A_max := 1 + pow6(rng.Int63n(5))
			U_max := pow6(rng.Int63n(4))
			A := make([]int64, ndim)
			U := make([]int64, ndim)
			b_ub := int64(0)
			for j := range A {
				A[j] = 1 + rng.Int63n(A_max)
				U[j] = rng.Int63n(U_max + 2)
				b_ub += A[j] * U[j]
			}
			b := rng.Int63n(b_ub+3) - 1
			if ndim == 0 && feasible < min_count {
				b = 0
			}

			E := make([]diophantine_term_t, ndim)
			for j := range E {
				E[j] = diophantine_term_t{A[j], U[j]}
			}
			x := make([]int64, ndim)
			res := solve_diophantine(ndim, E, b, -1, false, x)

			Es := make([]diophantine_term_t, ndim)
			copy(Es, E)
			n := ndim
			if diophantine_simplify(&n, Es, b) != 0 {
				t.Fatalf("diophantine_simplify overflowed for A=%v U=%v b=%d", A, U, b)
			}
			xs := make([]int64, ndim)
			res_simplified := solve_diophantine(n, Es, b, -1, false, xs)
			if res_simplified != res {
				t.Fatalf("A=%v U=%v b=%d: %d, simplified %d", A, U, b, res, res_simplified)
			}

			// Brute force: enumerate x with 0 <= x[j] <= U[j].
			size := int64(1)
			for j := range U {
				size *= U[j] + 1
				if size > 100000 {
					break
				}
			}
			exists := false
			if size <= 100000 {
				cur := make([]int64, ndim)
				for {
					s := int64(0)
					for j := range cur {
						s += A[j] * cur[j]
					}
					if s == b {
						exists = true
						break
					}
					j := 0
					for ; j < ndim; j++ {
						if cur[j] < U[j] {
							cur[j]++
							break
						}
						cur[j] = 0
					}
					if j == ndim {
						break
					}
				}
			}
			switch res {
			case MEM_OVERLAP_NO:
				if size <= 100000 {
					if exists {
						t.Fatalf("A=%v U=%v b=%d: no solution found, but one exists", A, U, b)
					}
					infeasible++
				}
			case MEM_OVERLAP_YES:
				s := int64(0)
				for j := range x {
					if x[j] < 0 || x[j] > U[j] {
						t.Fatalf("A=%v U=%v b=%d: solution %v out of bounds", A, U, b, x)
					}
					s += A[j] * x[j]
				}
				if s != b {
					t.Fatalf("A=%v U=%v b=%d: %v is not a solution", A, U, b, x)
				}
				feasible++
			default:
				t.Fatalf("A=%v U=%v b=%d: result %d", A, U, b, res)
			}
		}
		if min(feasible, infeasible) < min_count {
			t.Errorf("ndim %d: only %d feasible and %d infeasible problems", ndim, feasible, infeasible)
		}
	}
}

// TestMemOverlapExtint128 checks the 128-bit helpers against Go's
// arithmetic on values that fit in 64 bits.
func TestMemOverlapExtint128(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 10000; i++ {
		a := rng.Int63n(1<<31) - 1<<30
		b := rng.Int63n(1<<31) - 1<<30
		overflow := false
		if got := to_64(mul_64_64(a, b), &overflow); got != a*b || overflow {
			t.Fatalf("mul_64_64(%d, %d) = %d", a, b, got)
		}
		if got := to_64(add_128(to_128(a), to_128(b), &overflow), &overflow); got != a+b || overflow {
			t.Fatalf("add_128(%d, %d) = %d", a, b, got)
		}
		if b > 0 {
			fl := a / b
			if a%b != 0 && a < 0 {
				fl--
			}
			if got := to_64(floordiv_128_64(to_128(a), b), &overflow); got != fl {
				t.Fatalf("floordiv_128_64(%d, %d) = %d, want %d", a, b, got, fl)
			}
			ce := a / b
			if a%b != 0 && a > 0 {
				ce++
			}
			if got := to_64(ceildiv_128_64(to_128(a), b), &overflow); got != ce {
				t.Fatalf("ceildiv_128_64(%d, %d) = %d, want %d", a, b, got, ce)
			}
		}
		if got := safe_mul(a, b, &overflow); got != a*b || overflow {
			t.Fatalf("safe_mul(%d, %d) = %d", a, b, got)
		}
	}
	// A 128-bit product divided back.
	big := mul_64_64(1<<62, 12)
	overflow := false
	if got := to_64(floordiv_128_64(big, 12), &overflow); got != 1<<62 || overflow {
		t.Fatalf("floordiv_128_64 of a 128-bit product = %d", got)
	}
	overflow = false
	safe_mul(1<<62, 4, &overflow)
	if !overflow {
		t.Fatal("safe_mul(1<<62, 4) did not overflow")
	}
	overflow = false
	safe_add(1<<62, 1<<62, &overflow)
	if !overflow {
		t.Fatal("safe_add(1<<62, 1<<62) did not overflow")
	}
	overflow = false
	safe_sub(-1<<62, 1<<62+1, &overflow)
	if !overflow {
		t.Fatal("safe_sub(-1<<62, 1<<62+1) did not overflow")
	}
}
