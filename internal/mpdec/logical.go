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

// Translates the logical operations (mpd_qinvert, mpd_qand, mpd_qor,
// mpd_qxor), mpd_qrotate, mpd_qshiftn/mpd_qshift, mpd_qscaleb, mpd_qlogb,
// mpd_class and mpd_qnext_toward of mpdecimal.c. orochi: where C works on
// base-10**19 words, the digit operations use a little-endian decimal
// digit slice of the coefficient, which is the same sequence of decimal
// digits.
package mpdec

// digitsLE returns the coefficient's decimal digits, least significant
// first, without leading zeros (empty for zero).
func digitsLE(c coefficient) []byte {
	s := c.String()
	n := len(s)
	d := make([]byte, n)
	for i := 0; i < n; i++ {
		d[i] = s[n-1-i] - '0'
	}
	return d
}

// coeffFromDigitsLE builds a coefficient from little-endian digits.
func coeffFromDigitsLE(d []byte) coefficient {
	for len(d) > 0 && d[len(d)-1] == 0 {
		d = d[:len(d)-1]
	}
	if len(d) == 0 {
		return coeffSmall(0)
	}
	s := make([]byte, len(d))
	for i := 0; i < len(d); i++ {
		s[len(d)-1-i] = d[i] + '0'
	}
	return coeffFromDigits(string(s))
}

func checkLogicalOperand(a *Mpd) bool {
	if a.isspecial() || a.isnegative() || a.Exp != 0 {
		return false
	}
	for _, digit := range digitsLE(a.Coeff) {
		if digit > 1 {
			return false
		}
	}
	return true
}

// logicalDigits validates both operands and returns their digit slices.
func logicalOperands(a, b *Mpd) ([]byte, []byte, bool) {
	if a.isspecial() || b.isspecial() || a.isnegative() || b.isnegative() ||
		a.Exp != 0 || b.Exp != 0 {
		return nil, nil, false
	}
	da, db := digitsLE(a.Coeff), digitsLE(b.Coeff)
	for _, digit := range da {
		if digit > 1 {
			return nil, nil, false
		}
	}
	for _, digit := range db {
		if digit > 1 {
			return nil, nil, false
		}
	}
	return da, db, true
}

func finishLogical(r coefficient, sign uint8, ctx *Context) Mpd {
	out := settripleCoeff(sign, r, 0).freshDigits()
	return out.capToPrec(ctx.Prec)
}

// Qinvert is mpd_qinvert().
func Qinvert(a *Mpd, ctx *Context, status *uint32) Mpd {
	digits := max(a.Digits, ctx.Prec)
	if digits > maxCoefficientDigits && !a.isspecial() && !a.isnegative() && a.Exp == 0 {
		return Seterror(MPD_Malloc_error, status) // before a look at the digits, as in C
	}
	if !checkLogicalOperand(a) {
		return Seterror(MPD_Invalid_operation, status)
	}
	da := digitsLE(a.Coeff)
	out := make([]byte, digits)
	for i := int64(0); i < digits; i++ {
		bit := byte(0)
		if i < int64(len(da)) {
			bit = da[i]
		}
		if bit == 0 {
			out[i] = 1
		}
	}
	return finishLogical(coeffFromDigitsLE(out), MPD_POS, ctx)
}

func qlogical(a, b *Mpd, ctx *Context, status *uint32, op func(x, y byte) byte) Mpd {
	da, db, ok := logicalOperands(a, b)
	if !ok {
		return Seterror(MPD_Invalid_operation, status)
	}
	n := len(da)
	if len(db) > n {
		n = len(db)
	}
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		var x, y byte
		if i < len(da) {
			x = da[i]
		}
		if i < len(db) {
			y = db[i]
		}
		out[i] = op(x, y)
	}
	return finishLogical(coeffFromDigitsLE(out), MPD_POS, ctx)
}

// Qand is mpd_qand().
func Qand(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	return qlogical(a, b, ctx, status, func(x, y byte) byte {
		if x == 1 && y == 1 {
			return 1
		}
		return 0
	})
}

// Qor is mpd_qor().
func Qor(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	return qlogical(a, b, ctx, status, func(x, y byte) byte {
		if x == 1 || y == 1 {
			return 1
		}
		return 0
	})
}

// Qxor is mpd_qxor().
func Qxor(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	return qlogical(a, b, ctx, status, func(x, y byte) byte {
		if x != y {
			return 1
		}
		return 0
	})
}

// shiftrInplace is mpd_qshiftr_inplace(): a truncating decimal right shift
// of the coefficient, keeping the exponent.
func shiftrInplace(a Mpd, n int64) Mpd {
	if n <= 0 {
		return a
	}
	shifted, _ := shiftrMpd(&a, n)
	return shifted
}

// Qrotate is mpd_qrotate().
func Qrotate(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
	}
	if b.Exp != 0 || b.isinfinite() {
		return Seterror(MPD_Invalid_operation, status)
	}
	workstatus := uint32(0)
	n := QgetI64(b, &workstatus)
	if workstatus&MPD_Invalid_operation != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	if n > ctx.Prec || n < -ctx.Prec {
		return Seterror(MPD_Invalid_operation, status)
	}
	if a.isinfinite() {
		return Qcopy(a, status)
	}
	var lshift, rshift int64
	if n >= 0 {
		lshift = n
		rshift = ctx.Prec - n
	} else {
		lshift = ctx.Prec + n
		rshift = -n
	}
	av := *a
	if av.Digits > ctx.Prec {
		av = av.capToPrec(ctx.Prec)
	}
	big := av
	if lshift > 0 {
		shifted, ok2 := shiftlMpd(&av, lshift, status)
		if !ok2 {
			return Seterror(MPD_Malloc_error, status)
		}
		big = shifted
	}
	big = big.capToPrec(ctx.Prec)
	small := shiftrInplace(av, rshift)
	return qaddsub(&big, &small, small.sign(), ctx, status)
}

// Qshiftn is mpd_qshiftn().
func Qshiftn(a *Mpd, n int64, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		return Qcopy(a, status)
	}
	if n >= 0 && n <= ctx.Prec {
		r, ok := shiftlMpd(a, n, status)
		if !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		return r.capToPrec(ctx.Prec)
	}
	if n < 0 && n >= -ctx.Prec {
		r := Qcopy(a, status).capToPrec(ctx.Prec)
		return shiftrInplace(r, -n)
	}
	return Seterror(MPD_Invalid_operation, status)
}

// Qshift is mpd_qshift().
func Qshift(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
	}
	if b.Exp != 0 || b.isinfinite() {
		return Seterror(MPD_Invalid_operation, status)
	}
	workstatus := uint32(0)
	n := QgetI64(b, &workstatus)
	if workstatus&MPD_Invalid_operation != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	if n > ctx.Prec || n < -ctx.Prec {
		return Seterror(MPD_Invalid_operation, status)
	}
	if a.isinfinite() {
		return Qcopy(a, status)
	}
	if n >= 0 {
		r, ok := shiftlMpd(a, n, status)
		if !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		return r.capToPrec(ctx.Prec)
	}
	r := Qcopy(a, status).capToPrec(ctx.Prec)
	return shiftrInplace(r, -n)
}

// Qscaleb is mpd_qscaleb().
func Qscaleb(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
	}
	if b.Exp != 0 || b.isinfinite() {
		return Seterror(MPD_Invalid_operation, status)
	}
	workstatus := uint32(0)
	n := qabsUint(b, &workstatus)
	maxjump := uint64(2) * uint64(ctx.Emax+ctx.Prec)
	if uint64(n) > maxjump || workstatus&MPD_Invalid_operation != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	if a.isinfinite() {
		return Qcopy(a, status)
	}
	exp := a.Exp + int64(n)*int64(b.arithSign())
	if exp > MPD_EXP_INF {
		exp = MPD_EXP_INF
	}
	if exp < MPD_EXP_CLAMP {
		exp = MPD_EXP_CLAMP
	}
	r := Qcopy(a, status)
	r.Exp = exp
	return Qfinalize(r, ctx, status)
}

// Qlogb is mpd_qlogb().
func Qlogb(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		return Setspecial(MPD_POS, MPD_INF)
	}
	if a.iszerocoeff() {
		*status |= MPD_Division_by_zero
		return Setspecial(MPD_NEG, MPD_INF)
	}
	return QsetI64(a.adjexp(), ctx, status)
}

// Class is mpd_class().
func Class(a *Mpd, ctx *Context) string {
	if a.isnan() {
		if a.isqnan() {
			return "NaN"
		}
		return "sNaN"
	}
	if a.ispositive() {
		if a.isinfinite() {
			return "+Infinity"
		}
		if a.iszero() {
			return "+Zero"
		}
		if a.isnormal(ctx) {
			return "+Normal"
		}
		return "+Subnormal"
	}
	if a.isinfinite() {
		return "-Infinity"
	}
	if a.iszero() {
		return "-Zero"
	}
	if a.isnormal(ctx) {
		return "-Normal"
	}
	return "-Subnormal"
}

// QnextToward is mpd_qnext_toward().
func QnextToward(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if r, ok := qcheckNans(a, b, ctx, status); ok {
		return r
	}
	c := cmpNumeric(a, b)
	if c == 0 {
		return QcopySign(a, b, status)
	}
	var r Mpd
	if c < 0 {
		r = QnextPlus(a, ctx, status)
	} else {
		r = QnextMinus(a, ctx, status)
	}
	if r.isinfinite() {
		*status |= MPD_Overflow | MPD_Rounded | MPD_Inexact
	} else if r.adjexp() < ctx.Emin {
		*status |= MPD_Underflow | MPD_Subnormal | MPD_Rounded | MPD_Inexact
		if r.iszero() {
			*status |= MPD_Clamped
		}
	}
	return r
}
