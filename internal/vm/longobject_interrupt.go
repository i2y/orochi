// Arithmetic on large ints that a signal can interrupt.
//
// CPython checks the signals for each digit in the loops of its arithmetic
// on ints (SIGCHECK). orochi's is math/big's, whose loops cannot stop, and a
// product or a power of large ints takes minutes. So a longWork splits an
// operation that takes long into pieces of about a millisecond, by the
// algorithms that math/big has for large numbers too, and checks the signals
// between them. An operation that takes less goes to math/big as it is.

package vm

import (
	"bytes"
	"math/big"
	"math/bits"
	"strings"
)

const (
	// longPieceWork is the most products of two words that a piece makes.
	longPieceWork = 1 << 22

	// longPieceWords is the number of words of a square piece.
	longPieceWords = 1 << 11

	// longPowWork is the most work of a piece of a power with a modulus:
	// the square of the words of the modulus for each word of the exponent.
	// That of numbers of 8192 bits is one piece.
	longPowWork = 3 << 20

	// longBarrettWords is the number of words of a modulus from which on
	// powMod is about as fast as math/big's Exp.
	longBarrettWords = 48

	// longGCDWords is the number of words up to which a greatest common
	// divisor is one piece.
	longGCDWords = 1 << 11

	// longPieceDigits is the number of digits of a string that is one
	// piece.
	longPieceDigits = 1 << 13
)

// longWork is a computation of ts on ints. Its operations do not change
// their operands. Once a check has raised an exception, failed is set, and
// they return at once: their results mean nothing then.
type longWork struct {
	ts     *ThreadState
	failed bool
}

// check handles the signals, and reports whether the work goes on.
func (w *longWork) check() bool {
	if !w.failed && PyErr_CheckSignals(w.ts) != 0 {
		w.failed = true
	}
	return !w.failed
}

// natOf returns the number whose words are x, without a copy.
func natOf(x []big.Word) *big.Int {
	return new(big.Int).SetBits(x)
}

// natLow returns the lowest n words of x, and natHigh the others.
func natLow(x *big.Int, n int) *big.Int {
	b := x.Bits()
	return natOf(b[:min(n, len(b))])
}

func natHigh(x *big.Int, n int) *big.Int {
	b := x.Bits()
	return natOf(b[min(n, len(b)):])
}

// natJoin returns high * 2**(n*W) + low, where low has at most n words.
func natJoin(high, low *big.Int, n int) *big.Int {
	z := make([]big.Word, n+len(high.Bits()))
	copy(z, low.Bits())
	copy(z[n:], high.Bits())
	return natOf(z)
}

// natAddTo adds x to z, which has room for the sum.
func natAddTo(z, x []big.Word) {
	var c uint
	for i := range x {
		var s uint
		s, c = bits.Add(uint(z[i]), uint(x[i]), c)
		z[i] = big.Word(s)
	}
	for i := len(x); c != 0; i++ {
		var s uint
		s, c = bits.Add(uint(z[i]), 0, c)
		z[i] = big.Word(s)
	}
}

// longWorkFits reports whether m * n products are one piece.
func longWorkFits(m, n int) bool {
	return n == 0 || m <= longPieceWork/n
}

// mul returns x * y.
func (w *longWork) mul(x, y *big.Int) *big.Int {
	if longWorkFits(len(x.Bits()), len(y.Bits())) {
		return new(big.Int).Mul(x, y)
	}
	z := w.mulNat(x, y)
	if x.Sign() != y.Sign() {
		z.Neg(z)
	}
	return z
}

// mulNat returns |x| * |y|: by Karatsuba's algorithm when they have about the
// same size, else piece by piece of the longer one.
func (w *longWork) mulNat(x, y *big.Int) *big.Int {
	if w.failed {
		return new(big.Int)
	}
	xw, yw := x.Bits(), y.Bits()
	if len(xw) < len(yw) {
		x, y, xw, yw = y, x, yw, xw
	}
	m, n := len(xw), len(yw)
	if longWorkFits(m, n) {
		w.check()
		z := new(big.Int).Mul(x, y)
		return z.Abs(z)
	}
	z := make([]big.Word, m+n)
	h := (m + 1) / 2
	if n <= h {
		piece := max(n, longPieceWork/n)
		for i := 0; i < m; i += piece {
			p := w.mulNat(natOf(xw[i:min(i+piece, m)]), y)
			if w.failed {
				break
			}
			natAddTo(z[i:], p.Bits())
		}
		return natOf(z)
	}
	x0, x1 := natOf(xw[:h]), natOf(xw[h:])
	xs := new(big.Int).Add(x0, x1)
	y0, y1, ys := x0, x1, xs // math/big squares a number given twice faster
	if x != y {
		y0, y1 = natOf(yw[:h]), natOf(yw[h:])
		ys = new(big.Int).Add(y0, y1)
	}
	p0, p2, p1 := w.mulNat(x0, y0), w.mulNat(x1, y1), w.mulNat(xs, ys)
	if w.failed {
		return p0
	}
	p1.Sub(p1, p0)
	p1.Sub(p1, p2)
	copy(z, p0.Bits())
	copy(z[2*h:], p2.Bits())
	natAddTo(z[h:], p1.Bits())
	return natOf(z)
}

// quoRem returns the quotient and the remainder of x / y truncated towards
// zero, for y != 0.
func (w *longWork) quoRem(x, y *big.Int) (q, r *big.Int) {
	if w.failed { // y may be 0 then
		return new(big.Int), new(big.Int)
	}
	m, n := len(x.Bits()), len(y.Bits())
	if m < n || longWorkFits(m-n+1, n) {
		return new(big.Int).QuoRem(x, y, new(big.Int))
	}
	q, r = w.quoRemNat(new(big.Int).Abs(x), new(big.Int).Abs(y))
	if x.Sign() != y.Sign() {
		q.Neg(q)
	}
	if x.Sign() < 0 {
		r.Neg(r)
	}
	return q, r
}

// quoRemNat is quoRem for x >= 0 and y > 0: a long division whose digits
// have as many words as y, or more when that is few.
func (w *longWork) quoRemNat(x, y *big.Int) (q, r *big.Int) {
	digit := len(y.Bits())
	shift := uint(0)
	if digit <= longPieceWords {
		digit = longPieceWork / digit
	} else {
		// div2by1 halves the digits.
		k := bits.Len(uint((digit - 1) / longPieceWords))
		digit = ((digit-1)>>k + 1) << k
		shift = uint(digit*bits.UintSize - y.BitLen())
		x, y = new(big.Int).Lsh(x, shift), new(big.Int).Lsh(y, shift)
	}
	xw := x.Bits()
	qw := make([]big.Word, len(xw)+digit)
	r = new(big.Int)
	for i := (len(xw) - 1) / digit * digit; i >= 0; i -= digit {
		part := natJoin(r, natOf(xw[i:min(i+digit, len(xw))]), digit)
		var qi *big.Int
		if len(y.Bits()) <= longPieceWords {
			w.check()
			qi, r = new(big.Int).QuoRem(part, y, new(big.Int))
		} else {
			qi, r = w.div2by1(part, y, digit)
		}
		if w.failed {
			break
		}
		copy(qw[i:], qi.Bits())
	}
	return natOf(qw), r.Rsh(r, shift)
}

// div2by1 returns the quotient and the remainder of x / y, where y has n
// words and its highest bit is set, and x < y * 2**(n*W): the algorithm of
// Burnikel and Ziegler, "Fast Recursive Division" (1998).
func (w *longWork) div2by1(x, y *big.Int, n int) (q, r *big.Int) {
	if n <= longPieceWords {
		w.check()
		return new(big.Int).QuoRem(x, y, new(big.Int))
	}
	h := n / 2
	y1, y0 := natHigh(y, h), natLow(y, h)
	q1, r := w.div3by2(natHigh(x, n), natLow(natHigh(x, h), h), y, y1, y0, h)
	if w.failed {
		return q1, r
	}
	q0, r := w.div3by2(r, natLow(x, h), y, y1, y0, h)
	if w.failed {
		return q0, r
	}
	return natJoin(q1, q0, h), r
}

// div3by2 returns the quotient and the remainder of (x1 * 2**(n*W) + x0) / y,
// where y is y1 * 2**(n*W) + y0, and x0, y1 and y0 have n words.
func (w *longWork) div3by2(x1, x0, y, y1, y0 *big.Int, n int) (q, r *big.Int) {
	if natHigh(x1, n).Cmp(y1) == 0 {
		// The quotient is at most 2**(n*W) - 1.
		q = new(big.Int).Lsh(big.NewInt(1), uint(n*bits.UintSize))
		q.Sub(q, big.NewInt(1))
		r = new(big.Int).Sub(x1, new(big.Int).Lsh(y1, uint(n*bits.UintSize)))
		r.Add(r, y1)
	} else {
		q, r = w.div2by1(x1, y1, n)
	}
	p := w.mulNat(q, y0)
	if w.failed {
		return q, r
	}
	r = natJoin(r, x0, n)
	r.Sub(r, p)
	for r.Sign() < 0 {
		q.Sub(q, big.NewInt(1))
		r.Add(r, y)
	}
	return q, r
}

// mod returns x modulo y, in [0, y), for y > 0.
func (w *longWork) mod(x, y *big.Int) *big.Int {
	_, r := w.quoRem(x, y)
	if r.Sign() < 0 {
		r.Add(r, y)
	}
	return r
}

// pow returns x**e for e >= 0, a number of about nbits bits.
func (w *longWork) pow(x, e *big.Int, nbits float64) *big.Int {
	if nbits <= longPieceWords*bits.UintSize {
		return new(big.Int).Exp(x, e, nil)
	}
	z := x
	for i := e.BitLen() - 2; i >= 0 && !w.failed; i-- {
		z = w.mul(z, z)
		if e.Bit(i) != 0 {
			z = w.mul(z, x)
		}
	}
	return z
}

// powMod returns x**e modulo m, for x >= 0, e >= 0 and m > 1.
func (w *longWork) powMod(x, e, m *big.Int) *big.Int {
	n, ew := len(m.Bits()), e.Bits()
	// The words of the exponent that are a piece.
	piece := int(longPowWork / (64 + float64(n)*float64(n)))
	if len(ew) <= piece {
		return new(big.Int).Exp(x, e, m)
	}
	if n < longBarrettWords {
		// A power of the words done so far for each piece of the exponent.
		z := big.NewInt(1)
		scale := new(big.Int).Lsh(big.NewInt(1), uint(piece*bits.UintSize))
		for i := (len(ew) - 1) / piece * piece; i >= 0 && w.check(); i -= piece {
			z.Exp(z, scale, m)
			y := new(big.Int).Exp(x, natOf(ew[i:min(i+piece, len(ew))]), m)
			z.Mod(y.Mul(y, z), m)
		}
		return z
	}

	// Barrett's reduction ("Handbook of Applied Cryptography", algorithm
	// 14.42).
	inverse, _ := w.quoRem(natJoin(big.NewInt(1), new(big.Int), 2*n), m)
	if w.failed {
		return inverse
	}
	reduce := func(x *big.Int) *big.Int {
		if !w.check() {
			return x
		}
		q := natHigh(w.mul(natHigh(x, n-1), inverse), n+1)
		x.Sub(x, w.mul(q, m))
		for !w.failed && x.Cmp(m) >= 0 {
			x.Sub(x, m)
		}
		return x
	}

	// From the highest bits of the exponent, a window of some bits at a
	// time (algorithm 14.82).
	nbits := e.BitLen()
	window := 1
	switch {
	case nbits > 1000:
		window = 5
	case nbits > 80:
		window = 3
	}
	powers := make([]*big.Int, 1<<window)
	powers[1] = w.mod(x, m)
	for i := 2; i < len(powers) && !w.failed; i++ {
		powers[i] = reduce(w.mul(powers[i-1], powers[1]))
	}
	var z *big.Int
	for i := (nbits - 1) / window * window; i >= 0 && !w.failed; i -= window {
		v := 0
		for j := window - 1; j >= 0; j-- {
			v = v<<1 | int(e.Bit(i+j))
			if z != nil {
				z = reduce(w.mul(z, z))
			}
		}
		switch {
		case v == 0:
		case z == nil:
			z = powers[v]
		default:
			z = reduce(w.mul(z, powers[v]))
		}
	}
	return z
}

// gcd returns the greatest common divisor g of a >= 0 and b >= 0 and, when
// cofactor is set, a number u with u * a = g modulo b: Lehmer's algorithm, as
// CPython's _PyLong_GCD has it.
func (w *longWork) gcd(a, b *big.Int, cofactor bool) (g, u *big.Int) {
	// a = u*a0 and b = v*a0 modulo b0
	u, v := big.NewInt(1), new(big.Int)
	// combine sets *x and *y to p**x - q**y and s**y - r**x. It uses the
	// numbers of tmp again and again, as each is large.
	var tmp [3]*big.Int
	for i := range tmp {
		tmp[i] = new(big.Int)
	}
	var word big.Int
	combine := func(x, y **big.Int, p, q, r, s int64) {
		word.SetInt64(p)
		tmp[0].Mul(*x, &word)
		word.SetInt64(q)
		tmp[2].Mul(*y, &word)
		tmp[0].Sub(tmp[0], tmp[2])
		word.SetInt64(s)
		tmp[1].Mul(*y, &word)
		word.SetInt64(r)
		tmp[2].Mul(*x, &word)
		tmp[1].Sub(tmp[1], tmp[2])
		*x, *y, tmp[0], tmp[1] = tmp[0], tmp[1], *x, *y
	}
	a, b = new(big.Int).Set(a), new(big.Int).Set(b)
	for max(len(a.Bits()), len(b.Bits())) > longGCDWords && b.Sign() != 0 {
		if !w.check() {
			return a, u
		}
		var A, B, C, D int64 = 1, 0, 0, 1
		k := 0
		if a.Cmp(b) >= 0 {
			// The highest 60 bits of a, and those of b at the same place.
			shift := uint(a.BitLen() - 60)
			x, y := int64(natBitsAt(a, shift)), int64(natBitsAt(b, shift))
			for y != C {
				q := (x + (A - 1)) / (y - C)
				s := B + q*D
				t := x - q*y
				if s > t {
					break
				}
				x, y = y, t
				t = A + q*C
				A, B, C, D = D, C, s, t
				k++
			}
		}
		if k == 0 {
			// No progress: a step of the Euclidean algorithm.
			q, r := w.quoRem(a, b)
			if w.failed {
				return a, u
			}
			a, b = b, r
			if cofactor {
				u, v = v, new(big.Int).Sub(u, w.mul(q, v))
			}
			continue
		}
		if k%2 != 0 {
			a, b, u, v = b, a, v, u
		}
		combine(&a, &b, A, B, C, D)
		if cofactor {
			combine(&u, &v, A, B, C, D)
		}
	}
	if !cofactor {
		return new(big.Int).GCD(nil, nil, a, b), nil
	}
	x, y := new(big.Int), new(big.Int)
	g = new(big.Int).GCD(x, y, a, b)
	return g, x.Add(w.mul(x, u), w.mul(y, v))
}

// natBitsAt returns the 64 bits of x >= 0 from the bit shift on.
func natBitsAt(x *big.Int, shift uint) uint64 {
	var z uint64
	b := x.Bits()
	for have := uint(0); have < 64; {
		at := shift + have
		i := int(at / bits.UintSize)
		if i >= len(b) {
			break
		}
		z |= uint64(b[i]>>(at%bits.UintSize)) << have
		have += bits.UintSize - at%bits.UintSize
	}
	return z
}

// modInverse returns the inverse of x modulo n, in [0, n), for n > 1; or nil
// when there is none, or the work failed.
func (w *longWork) modInverse(x, n *big.Int) *big.Int {
	if len(n.Bits()) <= longGCDWords && len(x.Bits()) <= longPieceWords {
		return new(big.Int).ModInverse(x, n)
	}
	x = w.mod(x, n)
	if w.failed {
		return nil
	}
	g, u := w.gcd(x, n, true)
	if w.failed || !g.IsUint64() || g.Uint64() != 1 {
		return nil
	}
	return w.mod(u, n)
}

// powers returns base**longPieceDigits and its squares, while more is true
// of the last one and of the digits that it stands for.
func (w *longWork) powers(base int, more func(p *big.Int, digits int) bool) []*big.Int {
	p := new(big.Int).Exp(big.NewInt(int64(base)), big.NewInt(longPieceDigits), nil)
	ps := []*big.Int{p}
	for digits := longPieceDigits; !w.failed && more(p, digits); digits *= 2 {
		p = w.mul(p, p)
		ps = append(ps, p)
	}
	return ps
}

// decimal returns the decimal digits of x, with its sign.
func (w *longWork) decimal(x *big.Int) string {
	if x.BitLen() <= 3*longPieceDigits {
		return x.Text(10)
	}
	var out bytes.Buffer
	if x.Sign() < 0 {
		out.WriteByte('-')
		x = new(big.Int).Abs(x)
	}
	ps := w.powers(10, func(p *big.Int, _ int) bool { return 2*p.BitLen() <= x.BitLen()+1 })
	// write writes x, which is less than the square of ps[i], with zeros
	// before it when it is not the start of the number.
	var write func(x *big.Int, i int, start bool)
	write = func(x *big.Int, i int, start bool) {
		if i < 0 {
			if w.check() {
				s := x.Text(10)
				if !start {
					for range longPieceDigits - len(s) {
						out.WriteByte('0')
					}
				}
				out.WriteString(s)
			}
			return
		}
		if start && x.Cmp(ps[i]) < 0 {
			write(x, i-1, true)
			return
		}
		q, r := w.quoRem(x, ps[i])
		if !w.failed {
			write(q, i-1, start)
			write(r, i-1, false)
		}
	}
	write(x, len(ps)-1, true)
	return out.String()
}

// parse returns the number with the digits s in base.
func (w *longWork) parse(s string, base int) *big.Int {
	// math/big takes the digits of these bases as the bits that they are.
	if len(s) <= longPieceDigits || base == 2 || base == 4 || base == 16 {
		return longParse(s, base)
	}
	s = strings.TrimLeft(s, "0")
	ps := w.powers(base, func(_ *big.Int, digits int) bool { return 2*digits < len(s) })
	var read func(s string, i int) *big.Int
	read = func(s string, i int) *big.Int {
		if i < 0 {
			if s == "" || !w.check() {
				return new(big.Int)
			}
			return longParse(s, base)
		}
		low := longPieceDigits << i
		if len(s) <= low {
			return read(s, i-1)
		}
		z := w.mul(read(s[:len(s)-low], i-1), ps[i])
		return z.Add(z, read(s[len(s)-low:], i-1))
	}
	return read(s, len(ps)-1)
}

// longParse returns the number with the digits s in base, which are valid.
func longParse(s string, base int) *big.Int {
	z, ok := new(big.Int).SetString(s, base)
	if !ok {
		panic("orochi: longParse of an invalid string")
	}
	return z
}
