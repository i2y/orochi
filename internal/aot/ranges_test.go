package aot

import (
	"math"
	"math/big"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestRangeOfOperations checks the ranges of the results of the operations, and
// what the comparisons say of their operands, on ints out of random ranges
// against math/big.
func TestRangeOfOperations(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	ends := []int64{math.MinInt64, math.MinInt64 + 1, -1 << 62, -1 << 32, -1 << 31, -100, -64, -63, -8, -2, -1, 0, 1, 2, 3, 7, 8, 62, 63, 64, 100, 1 << 31, 1 << 32, 1 << 62, math.MaxInt64 - 1, math.MaxInt64}
	between := func(r intRange) int64 {
		switch rnd.IntN(4) {
		case 0:
			return r.lo
		case 1:
			return r.hi
		case 2: // close to one of the ends, or one of the ints above
			if x := ends[rnd.IntN(len(ends))]; r.lo <= x && x <= r.hi {
				return x
			}
		}
		if n := uint64(r.hi) - uint64(r.lo) + 1; n != 0 {
			return int64(uint64(r.lo) + rnd.Uint64N(n))
		}
		return int64(rnd.Uint64())
	}
	some := func() intRange {
		a, b := ends[rnd.IntN(len(ends))], ends[rnd.IntN(len(ends))]
		return intRange{min(a, b), max(a, b)}
	}
	in := func(r intRange, x *big.Int) bool {
		return x.Cmp(big.NewInt(r.lo)) >= 0 && x.Cmp(big.NewInt(r.hi)) <= 0
	}
	ops := []bytecode.Op{bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpFloorDivide, bytecode.OpRemainder,
		bytecode.OpLshift, bytecode.OpRshift, bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor}
	narrowed := 0
	for range 400_000 {
		op, ra, rb := ops[rnd.IntN(len(ops))], some(), some()
		a, b := between(ra), between(rb)
		x, y, z := big.NewInt(a), big.NewInt(b), new(big.Int)
		switch op {
		case bytecode.OpAdd:
			z.Add(x, y)
		case bytecode.OpSubtract:
			z.Sub(x, y)
		case bytecode.OpMultiply:
			z.Mul(x, y)
		case bytecode.OpFloorDivide, bytecode.OpRemainder:
			if b == 0 {
				continue
			}
			// The quotient rounded down, and the remainder with the sign of b.
			q, m := new(big.Int).QuoRem(x, y, new(big.Int))
			if m.Sign() != 0 && m.Sign() != y.Sign() {
				q.Sub(q, big.NewInt(1))
				m.Add(m, y)
			}
			if z = q; op == bytecode.OpRemainder {
				z = m
			}
		case bytecode.OpLshift, bytecode.OpRshift:
			if b < 0 {
				continue
			}
			if n := uint(min(b, 200)); op == bytecode.OpLshift {
				z.Lsh(x, n)
			} else {
				z.Rsh(x, n)
			}
		case bytecode.OpAnd:
			z.And(x, y)
		case bytecode.OpOr:
			z.Or(x, y)
		case bytecode.OpXor:
			z.Xor(x, y)
		}
		r, s := ra.binary(op, rb)
		if r != anyInt {
			narrowed++
		}
		switch {
		case !z.IsInt64():
			// A quotient that is too wide stops in any case.
			if low := z.Sign() < 0; op != bytecode.OpFloorDivide && (low && !s.low || !low && !s.high) {
				t.Fatalf("%d %s %d is %d, but %v and %v leave the int64s so: %+v", a, op, b, z, ra, rb, s)
			}
		case !in(r, z):
			t.Fatalf("%d %s %d is %d, but the results of %v and %v are in %v", a, op, b, z, ra, rb, r)
		}
		if n, wide := ra.negated(); a != math.MinInt64 && !in(n, z.Neg(x)) || a == math.MinInt64 && !wide.high {
			t.Fatalf("-%d is not in %v of %v, or %v is wrong", a, n, ra, wide)
		}
	}
	if narrowed < 100_000 {
		t.Errorf("only %d of the ranges say something", narrowed)
	}
	for op, c := range compareOps {
		if c.goOp == "" {
			continue
		}
		for range 50_000 {
			ra, rb := some(), some()
			a, b := between(ra), between(rb)
			if rnd.IntN(3) == 0 && ra.lo <= b && b <= ra.hi {
				a = b
			}
			result := map[string]bool{"<": a < b, "<=": a <= b, "==": a == b, "!=": a != b, ">": a > b, ">=": a >= b}[c.goOp]
			if !result {
				continue
			}
			na, nb, ok := ra.tested(op, rb)
			if !ok || a < na.lo || a > na.hi || b < nb.lo || b > nb.hi {
				t.Fatalf("%d %s %d, but %v and %v are then %v and %v (%t)", a, c.goOp, b, ra, rb, na, nb, ok)
			}
			if !na.within(ra) || !nb.within(rb) {
				t.Fatalf("%s makes %v and %v wider: %v and %v", c.goOp, ra, rb, na, nb)
			}
		}
	}
}

// TestRangesInCode checks which tests the generated code of a function has.
func TestRangesInCode(t *testing.T) {
	for _, v := range []struct {
		name, src string
		kind      StopKind
		n         int // the instructions with a stop of kind
	}{
		{"the index of a loop", "def f(a: list[int]) -> int:\n    i = 0\n    n = 0\n    while i < 10:\n        n = i * 3\n        i += 1\n    return n\n", StopIntOverflow, 0},
		{"a sum that grows", "def f(a: list[int]) -> int:\n    n = 1\n    for i in range(10):\n        n += n\n    return n\n", StopIntOverflow, 1},
		{"a length", "def f(a: list[int]) -> int:\n    return len(a) * 2 + 1\n", StopIntOverflow, 0},
		{"any two ints", "def f(a: int, b: int) -> int:\n    return a + b\n", StopIntOverflow, 1},
		{"a small product", "def f(a: int, b: int) -> int:\n    if 0 <= a < 1000 and -5 < b < 5:\n        return a * b - 1\n    return 0\n", StopIntOverflow, 0},
		{"the other way of a test", "def f(a: int, b: int) -> int:\n    if 0 <= a < 1000:\n        return 0\n    return a * 2\n", StopIntOverflow, 2}, // the code has the return twice
		{"a copy", "def f(a: int, b: int) -> int:\n    c = a\n    if a < 0 or a > 9:\n        return 0\n    return c + 1\n", StopIntOverflow, 0},
		{"a copy that was written", "def f(a: int, b: int) -> int:\n    c = a\n    a = b\n    if a < 0 or a > 9:\n        return 0\n    return c + 1\n", StopIntOverflow, 1},
		{"a divisor", "def f(a: int, b: int) -> int:\n    return a % 7 + a // 7\n", StopZeroDivisor, 0},
		{"a divisor that was tested", "def f(a: int, b: int) -> int:\n    if b == 0:\n        return 0\n    return a % b\n", StopZeroDivisor, 1},
		{"a divisor above 0", "def f(a: int, b: int) -> int:\n    if b <= 0:\n        return 0\n    return a % b\n", StopZeroDivisor, 0},
		{"a shift", "def f(a: int, b: int) -> int:\n    return a >> (b & 7)\n", StopNegativeShift, 0},
		{"a shift by any int", "def f(a: int, b: int) -> int:\n    return a >> b\n", StopNegativeShift, 1},
		{"bytes", "def f(a: bytes) -> int:\n    n = 0\n    for x in a:\n        n = x * 256 + x\n    return n\n", StopIntOverflow, 0},
		{"down to 0", "def f(a: list[int]) -> int:\n    n = 0\n    for i in range(100, -1, -1):\n        n = i - 1\n    return n\n", StopIntOverflow, 0},
		{"an empty range", "def f(a: list[int]) -> int:\n    n = 0\n    for i in range(5, 1):\n        n += i\n    return n + 1\n", StopIntOverflow, 1}, // in the body, which never runs
	} {
		m := genModule(t, "m", "m.py", v.src)
		src, err := Generate([]GenModule{m}, GenOptions{Package: "gen", Counters: true, NoLoops: true})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), "aotFast_m_Sf(") {
			t.Errorf("%s: the function has no code:\n%s", v.name, src)
		}
		if n := strings.Count(string(src), "// "+v.kind.String()+"\n"); n != v.n {
			t.Errorf("%s: %d stops of kind %s, want %d:\n%s", v.name, n, v.kind, v.n, src)
		}
	}
}
