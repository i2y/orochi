// The notice of Modules/_decimal/libmpdec (the same text heads each of its C files, as mpdecimal.c has it):
/*
 * Copyright (c) 2008-2020 Stefan Krah. All rights reserved.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 *
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 *
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 *
 * THIS SOFTWARE IS PROVIDED BY THE AUTHOR AND CONTRIBUTORS "AS IS" AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE AUTHOR OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */

// Translates the number-theoretic transform multiplication of libmpdec:
// numbertheory.c (the three primes, their primitive roots, the transform
// kernels), fnt.c and difradix2.c (the radix-2 transforms), convolute.c (the
// cyclic convolution), crt.c (the Chinese remainder step) and _mpd_fntmul of
// mpdecimal.c.
//
// orochi: the transforms are the plain in-place radix-2 decimation-in-
// frequency transform (forward) and its decimation-in-time counterpart
// (inverse), which cancel the bit-reversed order, instead of libmpdec's
// DIF-only pair; the four-step and six-step cache-blocking variants
// (fourstep.c, sixstep.c, transpose.c) are an optimization of the same
// transform and are not translated. Modular multiplication uses Montgomery
// reduction in place of libmpdec's x64 assembly or division by the magic
// constant, which math/bits does not provide. The three-moduli product
// exceeds every coefficient of a convolution of up to 2**32 words, so the
// results are exact.
package mpdec

import (
	"math/bits"
	"sync"
)

// maxTransform2N is MPD_MAXTRANSFORM_2N, the largest power-of-two transform
// length (all three moduli are 1 mod 2**32).
const maxTransform2N = 1 << 32

var fntModuli = [3]uint64{18446744069414584321, 18446744056529682433, 18446742974197923841}
var fntRoots = [3]uint64{7, 10, 19}

// montgomery holds the constants of one modulus.
type montgomery struct {
	p    uint64
	pinv uint64 // p**-1 mod 2**64
	one  uint64 // 2**64 mod p: 1 in Montgomery form
	r2   uint64 // 2**128 mod p
}

func newMontgomery(p uint64) *montgomery {
	inv := p
	for i := 0; i < 6; i++ {
		inv *= 2 - p*inv
	}
	m := &montgomery{p: p, pinv: inv, one: -p}
	hi, lo := bits.Mul64(m.one, m.one)
	_, m.r2 = bits.Div64(hi, lo, p)
	return m
}

// redc computes (hi*2**64 + lo) / 2**64 mod p, for hi*2**64+lo < p*2**64.
func (m *montgomery) redc(hi, lo uint64) uint64 {
	q, _ := bits.Mul64(lo*m.pinv, m.p)
	if hi >= q {
		return hi - q
	}
	return hi - q + m.p
}

// mul is the Montgomery product a*b/2**64 mod p (a < 2**64, b < p).
func (m *montgomery) mul(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return m.redc(hi, lo)
}

func (m *montgomery) add(a, b uint64) uint64 {
	s, c := bits.Add64(a, b, 0)
	if c != 0 || s >= m.p {
		s -= m.p
	}
	return s
}

func (m *montgomery) sub(a, b uint64) uint64 {
	d, borrow := bits.Sub64(a, b, 0)
	if borrow != 0 {
		d += m.p
	}
	return d
}

// toMont converts a < p to Montgomery form.
func (m *montgomery) toMont(a uint64) uint64 { return m.mul(a, m.r2) }

// fromMont converts back from Montgomery form.
func (m *montgomery) fromMont(a uint64) uint64 { return m.redc(0, a) }

// powMont is base**e for a base in Montgomery form; the result is in
// Montgomery form.
func (m *montgomery) powMont(base, e uint64) uint64 {
	r := m.one
	for e != 0 {
		if e&1 != 0 {
			r = m.mul(r, base)
		}
		base = m.mul(base, base)
		e >>= 1
	}
	return r
}

var fntMont [3]*montgomery

func init() {
	for i, p := range fntModuli {
		fntMont[i] = newMontgomery(p)
	}
}

// fntTable has the twiddle tables (Montgomery form) per modulus and
// transform length: w[k] = omega**k and wi[k] = omega**-k for k < n/2.
type fntTable struct {
	w, wi []uint64
	nInv  uint64 // n**-1 * 2**128 mod p, to normalize after the inverse transform
}

var fntCache struct {
	sync.Mutex
	m map[[2]int]*fntTable
}

func getFntTable(wk *Work, modnum int, n int) *fntTable {
	key := [2]int{modnum, n}
	fntCache.Lock()
	t := fntCache.m[key]
	fntCache.Unlock()
	if t != nil {
		// The checks of newFntTable, so that their number does not depend on
		// the operations before this one.
		for i := 0; wk != nil && i < n/2; {
			i = wk.next(i, n/2, 2*butterflyCost)
		}
		return t
	}
	// Without the lock, as the check of wk may wait for others that want it.
	t = newFntTable(wk, modnum, n)
	fntCache.Lock()
	defer fntCache.Unlock()
	if fntCache.m == nil {
		fntCache.m = make(map[[2]int]*fntTable)
	}
	// Keep the cache small: transforms of different sizes are rarely mixed.
	if len(fntCache.m) >= 24 {
		for k := range fntCache.m {
			delete(fntCache.m, k)
			break
		}
	}
	fntCache.m[key] = t
	return t
}

func newFntTable(wk *Work, modnum int, n int) *fntTable {
	mo := fntMont[modnum]
	// omega = root**((p-1)/n), a primitive n-th root of unity (_mpd_getkernel).
	omega := mo.powMont(mo.toMont(fntRoots[modnum]), (mo.p-1)/uint64(n))
	omegaInv := mo.powMont(omega, uint64(n)-1)
	t := &fntTable{w: make([]uint64, n/2), wi: make([]uint64, n/2)}
	x, y := mo.one, mo.one
	for i := 0; i < n/2; {
		for end := wk.next(i, n/2, 2*butterflyCost); i < end; i++ {
			t.w[i] = x
			t.wi[i] = y
			x = mo.mul(x, omega)
			y = mo.mul(y, omegaInv)
		}
	}
	nInv := mo.powMont(mo.toMont(uint64(n)), mo.p-2) // n**-1 * R
	t.nInv = mo.toMont(nInv)                         // n**-1 * R**2
	return t
}

// fntPiece is the number of words of a piece of a pass of a transform. The
// blocks of the pass that are longer are cut, and of the others a piece has
// several.
const fntPiece = 1 << 16

// fntDif is the forward transform (fnt_dif2): natural order in, bit-reversed
// order out.
func fntDif(wk *Work, mo *montgomery, x []uint64, w []uint64) {
	n := len(x)
	for half := n / 2; half >= 1; half >>= 1 {
		step := n / (2 * half)
		if 2*half > fntPiece {
			for start := 0; start < n; start += 2 * half {
				for j := start; j < start+half; j += fntPiece / 2 {
					wk.did(fntPiece / 2 * butterflyCost)
					fntDifRun(mo, x[j:j+fntPiece/2], x[j+half:j+half+fntPiece/2], w[(j-start)*step:], step)
				}
			}
			continue
		}
		for start := 0; start < n; {
			end := min(n, start+fntPiece)
			wk.did((end - start) / 2 * butterflyCost)
			for ; start < end; start += 2 * half {
				lo := x[start : start+half]
				hi := x[start+half : start+2*half]
				for j := 0; j < half; j++ {
					a, b := lo[j], hi[j]
					lo[j] = mo.add(a, b)
					hi[j] = mo.mul(mo.sub(a, b), w[j*step])
				}
			}
		}
	}
}

// fntDifRun is a piece of a block of a pass of fntDif.
func fntDifRun(mo *montgomery, lo, hi []uint64, w []uint64, step int) {
	hi = hi[:len(lo)]
	for j := range lo {
		a, b := lo[j], hi[j]
		lo[j] = mo.add(a, b)
		hi[j] = mo.mul(mo.sub(a, b), w[j*step])
	}
}

// fntDit is the inverse transform without the 1/n scaling: bit-reversed
// order in, natural order out.
func fntDit(wk *Work, mo *montgomery, x []uint64, wi []uint64) {
	n := len(x)
	for half := 1; half < n; half <<= 1 {
		step := n / (2 * half)
		if 2*half > fntPiece {
			for start := 0; start < n; start += 2 * half {
				for j := start; j < start+half; j += fntPiece / 2 {
					wk.did(fntPiece / 2 * butterflyCost)
					fntDitRun(mo, x[j:j+fntPiece/2], x[j+half:j+half+fntPiece/2], wi[(j-start)*step:], step)
				}
			}
			continue
		}
		for start := 0; start < n; {
			end := min(n, start+fntPiece)
			wk.did((end - start) / 2 * butterflyCost)
			for ; start < end; start += 2 * half {
				lo := x[start : start+half]
				hi := x[start+half : start+2*half]
				for j := 0; j < half; j++ {
					a := lo[j]
					b := mo.mul(hi[j], wi[j*step])
					lo[j] = mo.add(a, b)
					hi[j] = mo.sub(a, b)
				}
			}
		}
	}
}

// fntDitRun is a piece of a block of a pass of fntDit.
func fntDitRun(mo *montgomery, lo, hi []uint64, wi []uint64, step int) {
	hi = hi[:len(lo)]
	for j := range lo {
		a := lo[j]
		b := mo.mul(hi[j], wi[j*step])
		lo[j] = mo.add(a, b)
		hi[j] = mo.sub(a, b)
	}
}

// fntConvolute is fnt_convolute(): the cyclic convolution of u and v modulo
// the modulus, of length n (a power of two at least 4), in a fresh array.
func fntConvolute(wk *Work, u, v []uint64, n int, modnum int) []uint64 {
	mo := fntMont[modnum]
	tb := getFntTable(wk, modnum, n)
	a := make([]uint64, n)
	copy(a, u)
	b := make([]uint64, n)
	copy(b, v)
	fntDif(wk, mo, a, tb.w)
	fntDif(wk, mo, b, tb.w)
	for i := 0; i < n; {
		for end := wk.next(i, n, butterflyCost); i < end; i++ {
			a[i] = mo.mul(a[i], b[i])
		}
	}
	fntDit(wk, mo, a, tb.wi)
	for i := 0; i < n; {
		for end := wk.next(i, n, butterflyCost); i < end; i++ {
			a[i] = mo.mul(a[i], tb.nInv)
		}
	}
	return a
}

// crt constants (crt.c): inverses in Montgomery form of the respective moduli.
var crtConst struct {
	once         sync.Once
	invP1ModP2   uint64 // P1**-1 mod P2, Montgomery form mod P2
	p1ModP3      uint64 // P1 mod P3, Montgomery form mod P3
	invP1P2ModP3 uint64 // (P1*P2)**-1 mod P3, Montgomery form mod P3
	p12lo, p12hi uint64 // P1*P2 as two words
}

func initCrt() {
	m2, m3 := fntMont[1], fntMont[2]
	p1, p2, p3 := fntModuli[0], fntModuli[1], fntModuli[2]
	crtConst.invP1ModP2 = m2.powMont(m2.toMont(p1%p2), p2-2)
	crtConst.p1ModP3 = m3.toMont(p1 % p3)
	hi, lo := bits.Mul64(p1, p2)
	crtConst.p12lo, crtConst.p12hi = lo, hi
	_, p12 := bits.Div64(hi%p3, lo, p3)
	crtConst.invP1P2ModP3 = m3.powMont(m3.toMont(p12), p3-2)
}

// mulWordsFNT multiplies two non-empty word vectors through the transform
// (_mpd_fntmul); the result has len(u)+len(v) words.
func mulWordsFNT(wk *Work, u, v []uint64) []uint64 {
	rsize := len(u) + len(v)
	n := 4
	for n < rsize-1 {
		n <<= 1
	}
	crtConst.once.Do(initCrt)
	r1 := fntConvolute(wk, u, v, n, 0)
	r2 := fntConvolute(wk, u, v, n, 1)
	r3 := fntConvolute(wk, u, v, n, 2)

	m2, m3 := fntMont[1], fntMont[2]
	p1, p2, p3 := fntModuli[0], fntModuli[1], fntModuli[2]
	w := make([]uint64, rsize)
	var c0, c1, c2 uint64 // carry, three words
	for i := 0; i < rsize-1; i++ {
		if i%loopPiece == 0 {
			wk.did(loopPiece * crtCost)
		}
		x1 := r1[i]
		// x2 := (r2 - x1) * P1**-1 mod P2
		y := x1
		if y >= p2 {
			y -= p2
		}
		x2 := m2.mul(m2.sub(r2[i], y), crtConst.invP1ModP2)
		// x3 := (r3 - (x1 + x2*P1)) * (P1*P2)**-1 mod P3
		y = x1
		if y >= p3 {
			y -= p3
		}
		z := m3.add(y, m3.mul(x2, crtConst.p1ModP3))
		x3 := m3.mul(m3.sub(r3[i], z), crtConst.invP1P2ModP3)
		// value := x1 + x2*P1 + x3*P1*P2, in three words
		h2, l2 := bits.Mul64(x2, p1)
		v0, c := bits.Add64(x1, l2, 0)
		v1, c := bits.Add64(h2, 0, c)
		v2 := c
		h3, l3 := bits.Mul64(x3, crtConst.p12lo)
		h4, l4 := bits.Mul64(x3, crtConst.p12hi)
		v0, c = bits.Add64(v0, l3, 0)
		v1, c = bits.Add64(v1, h3, c)
		v2 += c
		v1, c = bits.Add64(v1, l4, 0)
		v2 += c
		v2 += h4
		// add the carry from the previous word and divide by the radix
		v0, c = bits.Add64(v0, c0, 0)
		v1, c = bits.Add64(v1, c1, c)
		v2 += c2 + c
		q2, r2w := v2/radix, v2%radix
		q1, r1w := bits.Div64(r2w, v1, radix)
		q0, r0w := bits.Div64(r1w, v0, radix)
		w[i] = r0w
		c0, c1, c2 = q0, q1, q2
	}
	w[rsize-1] = c0
	return w
}

// fntWorthwhile reports whether the transform beats Karatsuba for operands of
// the given word counts. libmpdec switches at 256 words (schoolbook) and
// 1024 result words (Karatsuba); with math/bits the schoolbook kernel is
// faster than libmpdec's, so the measured crossover (BenchmarkMul) is higher.
func fntWorthwhile(m, n int) bool {
	if n < m {
		m = n
	}
	return m >= fntMinWords
}

// fntMinWords is the smaller operand length from which the transform is used.
const fntMinWords = 1500
