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

// Translates Modules/_decimal/libmpdec/mpdecimal.h, mpdecimal.c,
// basearith.c and constants.c of CPython 3.15.3's vendored libmpdec 2.5.1:
// decimal arithmetic in the CONFIG_64 configuration (MPD_RADIX = 10**19).
//
// orochi: the coefficient is not a mutable vector of base-10**19 words.
// libmpdec's operations only depend on the coefficient as a non-negative
// decimal integer, its digit count and the rounding indicator of decimal
// right shifts, so it is represented by an immutable small uint64 or a
// positive math/big.Int. The uint64 fast paths use math/bits for the
// double-word arithmetic that basearith.c uses for limbs. The allocation
// machinery and allocation-failure paths of mpalloc.c disappear (Go
// allocations do not fail in the same way); MPD_Malloc_error remains for
// the API and for sizes libmpdec itself rejects. Values are immutable in
// practice: every operation returns a fresh Mpd, where C writes through a
// result pointer that may alias an operand.
package mpdec

import (
	"math"
	"math/big"
	"math/bits"
)

const (
	MPD_MAJOR_VERSION = 2
	MPD_MINOR_VERSION = 5
	MPD_MICRO_VERSION = 1
	MPD_VERSION       = "2.5.1"
)

// Version is mpd_version().
func Version() string { return MPD_VERSION }

// CONFIG_64 types and limits.
type Uint = uint64
type Ssize = int64

const (
	MPD_BITS_PER_UINT   = 64
	MPD_UINT_MAX        = math.MaxUint64
	MPD_SSIZE_MAX       = math.MaxInt64
	MPD_SSIZE_MIN       = math.MinInt64
	MPD_RADIX           = uint64(10000000000000000000) // 10**19
	MPD_RDIGITS         = 19
	MPD_MAX_POW10       = 19
	MPD_EXPDIGITS       = 19
	MPD_MAXTRANSFORM_2N = uint64(4294967296)
	MPD_MAX_PREC        = int64(999999999999999999)
	MPD_MAX_PREC_LOG2   = 64
	MPD_ELIMIT          = int64(1000000000000000000)
	MPD_MAX_EMAX        = int64(999999999999999999)
	MPD_MIN_EMIN        = int64(-999999999999999999)
	MPD_MIN_ETINY       = MPD_MIN_EMIN - (MPD_MAX_PREC - 1)
	MPD_EXP_INF         = int64(2000000000000000001)
	MPD_EXP_CLAMP       = int64(-4000000000000000001)
	MPD_MAXIMPORT       = int64(105263157894736842)
)

const (
	MPD_ROUND_UP = iota
	MPD_ROUND_DOWN
	MPD_ROUND_CEILING
	MPD_ROUND_FLOOR
	MPD_ROUND_HALF_UP
	MPD_ROUND_HALF_DOWN
	MPD_ROUND_HALF_EVEN
	MPD_ROUND_05UP
	MPD_ROUND_TRUNC
	MPD_ROUND_GUARD
)

const (
	MPD_CLAMP_DEFAULT = iota
	MPD_CLAMP_IEEE_754
	MPD_CLAMP_GUARD
)

var RoundString = [MPD_ROUND_GUARD]string{
	"ROUND_UP",
	"ROUND_DOWN",
	"ROUND_CEILING",
	"ROUND_FLOOR",
	"ROUND_HALF_UP",
	"ROUND_HALF_DOWN",
	"ROUND_HALF_EVEN",
	"ROUND_05UP",
	"ROUND_TRUNC",
}

var ClampString = [MPD_CLAMP_GUARD]string{
	"CLAMP_DEFAULT",
	"CLAMP_IEEE_754",
}

// Context is mpd_context_t.
type Context struct {
	Prec    int64
	Emax    int64
	Emin    int64
	Traps   uint32
	Status  uint32
	Newtrap uint32
	Round   int
	Clamp   int
	Allcr   int

	// Work is what the operations with this context can be stopped with. A
	// context that a function derives from another one has it too.
	Work *Work
}

// Status flags.
const (
	MPD_Clamped             = 0x00000001
	MPD_Conversion_syntax   = 0x00000002
	MPD_Division_by_zero    = 0x00000004
	MPD_Division_impossible = 0x00000008
	MPD_Division_undefined  = 0x00000010
	MPD_Fpu_error           = 0x00000020
	MPD_Inexact             = 0x00000040
	MPD_Invalid_context     = 0x00000080
	MPD_Invalid_operation   = 0x00000100
	MPD_Malloc_error        = 0x00000200
	MPD_Not_implemented     = 0x00000400
	MPD_Overflow            = 0x00000800
	MPD_Rounded             = 0x00001000
	MPD_Subnormal           = 0x00002000
	MPD_Underflow           = 0x00004000
	MPD_Max_status          = 0x00008000 - 1
)

const MPD_IEEE_Invalid_operation = MPD_Conversion_syntax |
	MPD_Division_impossible |
	MPD_Division_undefined |
	MPD_Fpu_error |
	MPD_Invalid_context |
	MPD_Invalid_operation |
	MPD_Malloc_error

const MPD_Errors = MPD_IEEE_Invalid_operation | MPD_Division_by_zero

const MPD_Traps = MPD_IEEE_Invalid_operation |
	MPD_Division_by_zero |
	MPD_Overflow |
	MPD_Underflow

const (
	MPD_DECIMAL32  = 32
	MPD_DECIMAL64  = 64
	MPD_DECIMAL128 = 128
)

// Mpd flags.
const (
	MPD_POS     uint8 = 0
	MPD_NEG     uint8 = 1
	MPD_INF     uint8 = 2
	MPD_NAN     uint8 = 4
	MPD_SNAN    uint8 = 8
	MPD_SPECIAL       = MPD_INF | MPD_NAN | MPD_SNAN
)

// Mpd is mpd_t: sign and kind in Flags, a positive coefficient and a base-10
// exponent. Digits is the number of coefficient digits; zero has one digit.
type Mpd struct {
	Flags  uint8
	Exp    int64
	Digits int64
	Coeff  coefficient
}

func maxcontext(ctx *Context) {
	*ctx = Context{
		Prec:  MPD_MAX_PREC,
		Emax:  MPD_MAX_EMAX,
		Emin:  MPD_MIN_EMIN,
		Round: MPD_ROUND_HALF_EVEN,
		Traps: MPD_Traps,
	}
}

// Maxcontext is mpd_maxcontext().
func Maxcontext() Context {
	var ctx Context
	maxcontext(&ctx)
	return ctx
}

// maxcontextWith is Maxcontext for a part of the operation of wk.
func maxcontextWith(wk *Work) Context {
	ctx := Maxcontext()
	ctx.Work = wk
	return ctx
}

// Defaultcontext is mpd_defaultcontext().
func Defaultcontext() Context {
	ctx := Maxcontext()
	ctx.Prec = 28
	ctx.Emax = 999999
	ctx.Emin = -999999
	ctx.Traps = MPD_IEEE_Invalid_operation | MPD_Division_by_zero | MPD_Overflow
	ctx.Status = 0
	ctx.Clamp = MPD_CLAMP_DEFAULT
	ctx.Allcr = 1
	return ctx
}

// Basiccontext is mpd_basiccontext().
func Basiccontext() Context {
	ctx := Defaultcontext()
	ctx.Traps = MPD_IEEE_Invalid_operation | MPD_Division_by_zero | MPD_Overflow | MPD_Underflow
	ctx.Status = MPD_Max_status
	return ctx
}

func (ctx *Context) etiny() int64 { return ctx.Emin - (ctx.Prec - 1) }
func (ctx *Context) etop() int64  { return ctx.Emax - (ctx.Prec - 1) }

// Etiny is mpd_etiny().
func (ctx Context) Etiny() int64 { return ctx.etiny() }

// Etop is mpd_etop().
func (ctx Context) Etop() int64 { return ctx.etop() }

// adjexp is mpd_adjexp().
func (a *Mpd) adjexp() int64 { return a.Exp + a.Digits - 1 }

// Adjexp is mpd_adjexp().
func (a Mpd) Adjexp() int64 { return a.adjexp() }

func (a *Mpd) isnegative() bool { return a.Flags&MPD_NEG != 0 }
func (a *Mpd) ispositive() bool { return a.Flags&MPD_NEG == 0 }
func (a *Mpd) sign() uint8      { return a.Flags & MPD_NEG }
func (a *Mpd) arithSign() int {
	if a.isnegative() {
		return -1
	}
	return 1
}
func (a *Mpd) isspecial() bool  { return a.Flags&MPD_SPECIAL != 0 }
func (a *Mpd) isinfinite() bool { return a.Flags&MPD_INF != 0 }
func (a *Mpd) isnan() bool      { return a.Flags&(MPD_NAN|MPD_SNAN) != 0 }
func (a *Mpd) isqnan() bool     { return a.Flags&MPD_NAN != 0 }
func (a *Mpd) issnan() bool     { return a.Flags&MPD_SNAN != 0 }
func (a *Mpd) isfinite() bool   { return !a.isspecial() }
func (a *Mpd) iszero() bool     { return !a.isspecial() && a.Coeff.isZero() }
func (a *Mpd) iszerocoeff() bool {
	return a.Coeff.isZero()
}
func (a *Mpd) isnormal(ctx *Context) bool {
	return a.isfinite() && !a.iszerocoeff() && a.adjexp() >= ctx.Emin
}
func (a *Mpd) issubnormal(ctx *Context) bool {
	return a.isfinite() && !a.iszerocoeff() && a.adjexp() < ctx.Emin
}

func (a *Mpd) Isnegative() bool              { return a.isnegative() }
func (a *Mpd) Isspecial() bool               { return a.isspecial() }
func (a *Mpd) Isinfinite() bool              { return a.isinfinite() }
func (a *Mpd) Isnan() bool                   { return a.isnan() }
func (a *Mpd) Isqnan() bool                  { return a.isqnan() }
func (a *Mpd) Issnan() bool                  { return a.issnan() }
func (a *Mpd) Isfinite() bool                { return a.isfinite() }
func (a *Mpd) Iszero() bool                  { return a.iszero() }
func (a *Mpd) Isnormal(ctx *Context) bool    { return a.isnormal(ctx) }
func (a *Mpd) Issubnormal(ctx *Context) bool { return a.issubnormal(ctx) }
func (a *Mpd) Sign() uint8                   { return a.sign() }

// isOddInt is mpd_isodd(): parity of the integer value, defined only for
// integers.
func (a *Mpd) isOddInt() bool {
	if a.Coeff.isZero() {
		return false
	}
	if a.Exp < 0 {
		return a.Coeff.digitAt(-a.Exp)%2 == 1
	}
	if a.Exp > 0 {
		return false
	}
	return a.Coeff.isOdd()
}

// CoeffString returns the coefficient's decimal digits without leading
// zeros ("0" for a zero coefficient).
func (a *Mpd) CoeffString(wk *Work) string { return a.Coeff.digits(wk) }

// CoeffIsZero reports whether the coefficient is zero.
func (a *Mpd) CoeffIsZero() bool { return a.Coeff.isZero() }

// CoeffWord returns the coefficient when it has at most 19 digits.
func (a *Mpd) CoeffWord() (x uint64, ok bool) { return a.Coeff.small, a.Coeff.w == nil }

// CoeffMod returns the coefficient modulo p, for 0 < p < 2**63.
func (a *Mpd) CoeffMod(p uint64, wk *Work) uint64 {
	var buf [1]uint64
	u := a.Coeff.view(&buf)
	var r uint64
	for i := len(u) - 1; i >= 0; i-- {
		wk.did(divCost)
		hi, lo := bits.Mul64(r, radix)
		lo, c := bits.Add64(lo, u[i], 0)
		r = bits.Rem64(hi+c, lo, p)
	}
	return r
}

// CoeffWords returns the words of the coefficient in the radix MPD_RADIX, the
// least significant first; nothing may change them.
func (a *Mpd) CoeffWords() []uint64 {
	var buf [1]uint64
	return a.Coeff.view(&buf)
}

// WordsBig returns the number whose words in the radix MPD_RADIX are w, for
// a few hundred of them.
func WordsBig(w []uint64) *big.Int { return wordsToBig(trimWords(w)) }
