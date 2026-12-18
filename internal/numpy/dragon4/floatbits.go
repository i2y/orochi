// This file translates portions of numpy/_core/src/multiarray/dragon4.c from NumPy 2.5.5.
//
// Copyright (c) 2014 Ryan Juckett
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.
//
// This file contains a modified version of Ryan Juckett's Dragon4
// implementation, obtained from https://www.ryanjuckett.com,
// which has been ported from C++ to C and which has
// modifications specific to printing floats in numpy.
//
// Ryan Juckett's original code was under the Zlib license; he gave numpy
// permission to include it under the MIT license instead.

package dragon4

import "math"

/*
 * IEEE binary16 floating-point format
 *
 * sign:      1 bit
 * exponent:  5 bits
 * mantissa: 10 bits
 */
func printFloatIEEEbinary16(value uint16, opt *Options, scratch *dragon4Scratch) (int32, bool) {
	buffer := scratch.repr[:]
	bufferSize := uint32(len(scratch.repr))
	bigints := &scratch.bigints

	var floatExponent, floatMantissa, floatSign uint32

	var mantissa uint32
	var exponent int32
	var mantissaBit uint32
	var hasUnequalMargins bool
	signbit := byte(0)

	/* deconstruct the floating point value */
	floatMantissa = uint32(value) & bitmask_u32(10)
	floatExponent = (uint32(value) >> 10) & bitmask_u32(5)
	floatSign = uint32(value) >> 15

	/* output the sign */
	if floatSign != 0 {
		signbit = '-'
	} else if opt.Sign {
		signbit = '+'
	}

	/* if this is a special value */
	if floatExponent == bitmask_u32(5) {
		return int32(printInfNan(buffer, bufferSize, uint64(floatMantissa), 3, signbit)), true
	}
	/* else this is a number */

	/* factor the value into its parts */
	if floatExponent != 0 {
		/*
		 * normalized
		 * The floating point equation is:
		 *  value = (1 + mantissa/2^10) * 2 ^ (exponent-15)
		 * We convert the integer equation by factoring a 2^10 out of the
		 * exponent
		 *  value = (1 + mantissa/2^10) * 2^10 * 2 ^ (exponent-15-10)
		 *  value = (2^10 + mantissa) * 2 ^ (exponent-15-10)
		 * Because of the implied 1 in front of the mantissa we have 10 bits of
		 * precision.
		 *   m = (2^10 + mantissa)
		 *   e = (exponent-15-10)
		 */
		mantissa = (1 << 10) | floatMantissa
		exponent = int32(floatExponent) - 15 - 10
		mantissaBit = 10
		hasUnequalMargins = (floatExponent != 1) && (floatMantissa == 0)
	} else {
		/*
		 * denormalized
		 * The floating point equation is:
		 *  value = (mantissa/2^10) * 2 ^ (1-15)
		 * We convert the integer equation by factoring a 2^23 out of the
		 * exponent
		 *  value = (mantissa/2^10) * 2^10 * 2 ^ (1-15-10)
		 *  value = mantissa * 2 ^ (1-15-10)
		 * We have up to 10 bits of precision.
		 *   m = (mantissa)
		 *   e = (1-15-10)
		 */
		mantissa = floatMantissa
		exponent = 1 - 15 - 10
		mantissaBit = logBase2_32(mantissa)
		hasUnequalMargins = false
	}

	bigInt_Set_uint32(&bigints[0], mantissa)
	return formatFloatbits(buffer, bufferSize, bigints, exponent,
		signbit, mantissaBit, hasUnequalMargins, opt)
}

/*
 * IEEE binary32 floating-point format
 *
 * sign:      1 bit
 * exponent:  8 bits
 * mantissa: 23 bits
 */
func printFloatIEEEbinary32(value float32, opt *Options, scratch *dragon4Scratch) (int32, bool) {
	buffer := scratch.repr[:]
	bufferSize := uint32(len(scratch.repr))
	bigints := &scratch.bigints

	integer := math.Float32bits(value)
	var floatExponent, floatMantissa, floatSign uint32

	var mantissa uint32
	var exponent int32
	var mantissaBit uint32
	var hasUnequalMargins bool
	signbit := byte(0)

	/* deconstruct the floating point value */
	floatMantissa = integer & bitmask_u32(23)
	floatExponent = (integer >> 23) & bitmask_u32(8)
	floatSign = integer >> 31

	/* output the sign */
	if floatSign != 0 {
		signbit = '-'
	} else if opt.Sign {
		signbit = '+'
	}

	/* if this is a special value */
	if floatExponent == bitmask_u32(8) {
		return int32(printInfNan(buffer, bufferSize, uint64(floatMantissa), 6, signbit)), true
	}
	/* else this is a number */

	/* factor the value into its parts */
	if floatExponent != 0 {
		/*
		 * normalized
		 * The floating point equation is:
		 *  value = (1 + mantissa/2^23) * 2 ^ (exponent-127)
		 * We convert the integer equation by factoring a 2^23 out of the
		 * exponent
		 *  value = (1 + mantissa/2^23) * 2^23 * 2 ^ (exponent-127-23)
		 *  value = (2^23 + mantissa) * 2 ^ (exponent-127-23)
		 * Because of the implied 1 in front of the mantissa we have 24 bits of
		 * precision.
		 *   m = (2^23 + mantissa)
		 *   e = (exponent-127-23)
		 */
		mantissa = (1 << 23) | floatMantissa
		exponent = int32(floatExponent) - 127 - 23
		mantissaBit = 23
		hasUnequalMargins = (floatExponent != 1) && (floatMantissa == 0)
	} else {
		/*
		 * denormalized
		 * The floating point equation is:
		 *  value = (mantissa/2^23) * 2 ^ (1-127)
		 * We convert the integer equation by factoring a 2^23 out of the
		 * exponent
		 *  value = (mantissa/2^23) * 2^23 * 2 ^ (1-127-23)
		 *  value = mantissa * 2 ^ (1-127-23)
		 * We have up to 23 bits of precision.
		 *   m = (mantissa)
		 *   e = (1-127-23)
		 */
		mantissa = floatMantissa
		exponent = 1 - 127 - 23
		mantissaBit = logBase2_32(mantissa)
		hasUnequalMargins = false
	}

	bigInt_Set_uint32(&bigints[0], mantissa)
	return formatFloatbits(buffer, bufferSize, bigints, exponent,
		signbit, mantissaBit, hasUnequalMargins, opt)
}

/*
 * IEEE binary64 floating-point format
 *
 * sign:      1 bit
 * exponent: 11 bits
 * mantissa: 52 bits
 */
func printFloatIEEEbinary64(value float64, opt *Options, scratch *dragon4Scratch) (int32, bool) {
	buffer := scratch.repr[:]
	bufferSize := uint32(len(scratch.repr))
	bigints := &scratch.bigints

	integer := math.Float64bits(value)
	var floatExponent, floatSign uint32
	var floatMantissa uint64

	var mantissa uint64
	var exponent int32
	var mantissaBit uint32
	var hasUnequalMargins bool
	signbit := byte(0)

	/* deconstruct the floating point value */
	floatMantissa = integer & bitmask_u64(52)
	floatExponent = uint32(integer>>52) & bitmask_u32(11)
	floatSign = uint32(integer >> 63)

	/* output the sign */
	if floatSign != 0 {
		signbit = '-'
	} else if opt.Sign {
		signbit = '+'
	}

	/* if this is a special value */
	if floatExponent == bitmask_u32(11) {
		return int32(printInfNan(buffer, bufferSize, floatMantissa, 13, signbit)), true
	}
	/* else this is a number */

	/* factor the value into its parts */
	if floatExponent != 0 {
		/*
		 * normal
		 * The floating point equation is:
		 *  value = (1 + mantissa/2^52) * 2 ^ (exponent-1023)
		 * We convert the integer equation by factoring a 2^52 out of the
		 * exponent
		 *  value = (1 + mantissa/2^52) * 2^52 * 2 ^ (exponent-1023-52)
		 *  value = (2^52 + mantissa) * 2 ^ (exponent-1023-52)
		 * Because of the implied 1 in front of the mantissa we have 53 bits of
		 * precision.
		 *   m = (2^52 + mantissa)
		 *   e = (exponent-1023+1-53)
		 */
		mantissa = (uint64(1) << 52) | floatMantissa
		exponent = int32(floatExponent) - 1023 - 52
		mantissaBit = 52
		hasUnequalMargins = (floatExponent != 1) && (floatMantissa == 0)
	} else {
		/*
		 * subnormal
		 * The floating point equation is:
		 *  value = (mantissa/2^52) * 2 ^ (1-1023)
		 * We convert the integer equation by factoring a 2^52 out of the
		 * exponent
		 *  value = (mantissa/2^52) * 2^52 * 2 ^ (1-1023-52)
		 *  value = mantissa * 2 ^ (1-1023-52)
		 * We have up to 52 bits of precision.
		 *   m = (mantissa)
		 *   e = (1-1023-52)
		 */
		mantissa = floatMantissa
		exponent = 1 - 1023 - 52
		mantissaBit = logBase2_64(mantissa)
		hasUnequalMargins = false
	}

	bigInt_Set_uint64(&bigints[0], mantissa)
	return formatFloatbits(buffer, bufferSize, bigints, exponent,
		signbit, mantissaBit, hasUnequalMargins, opt)
}

func formatHalfPositional(bits uint16, opt *Options) (string, bool) {
	scratch := dragon4Scratch{}
	o := copyOptions(opt, false)
	n, ok := printFloatIEEEbinary16(bits, &o, &scratch)
	if n < 0 || !ok {
		return "", false
	}
	return string(scratch.repr[:n]), true
}

func formatHalfScientific(bits uint16, opt *Options) (string, bool) {
	scratch := dragon4Scratch{}
	o := copyOptions(opt, true)
	n, ok := printFloatIEEEbinary16(bits, &o, &scratch)
	if n < 0 || !ok {
		return "", false
	}
	return string(scratch.repr[:n]), true
}

func formatFloat32Positional(v float32, opt *Options) (string, bool) {
	scratch := dragon4Scratch{}
	o := copyOptions(opt, false)
	n, ok := printFloatIEEEbinary32(v, &o, &scratch)
	if n < 0 || !ok {
		return "", false
	}
	return string(scratch.repr[:n]), true
}

func formatFloat32Scientific(v float32, opt *Options) (string, bool) {
	scratch := dragon4Scratch{}
	o := copyOptions(opt, true)
	n, ok := printFloatIEEEbinary32(v, &o, &scratch)
	if n < 0 || !ok {
		return "", false
	}
	return string(scratch.repr[:n]), true
}

func formatFloat64Positional(v float64, opt *Options) (string, bool) {
	scratch := dragon4Scratch{}
	o := copyOptions(opt, false)
	n, ok := printFloatIEEEbinary64(v, &o, &scratch)
	if n < 0 || !ok {
		return "", false
	}
	return string(scratch.repr[:n]), true
}

func formatFloat64Scientific(v float64, opt *Options) (string, bool) {
	scratch := dragon4Scratch{}
	o := copyOptions(opt, true)
	n, ok := printFloatIEEEbinary64(v, &o, &scratch)
	if n < 0 || !ok {
		return "", false
	}
	return string(scratch.repr[:n]), true
}

// PositionalHalf formats the IEEE binary16 value whose bits are in bits in
// positional notation. It translates Dragon4_Positional_Half. An empty return
// value means that NumPy's fixed formatting buffer was too small.
func PositionalHalf(bits uint16, opt *Options) string {
	s, _ := formatHalfPositional(bits, opt)
	return s
}

// ScientificHalf formats the IEEE binary16 value whose bits are in bits in
// scientific notation. It translates Dragon4_Scientific_Half. As in C, scientific
// output is truncated within the fixed formatting buffer rather than reported
// through the positional formatter's error path.
func ScientificHalf(bits uint16, opt *Options) string {
	s, _ := formatHalfScientific(bits, opt)
	return s
}

// PositionalFloat32 formats v in positional notation. It translates
// Dragon4_Positional_Float. An empty return value means that NumPy's fixed
// formatting buffer was too small.
func PositionalFloat32(v float32, opt *Options) string {
	s, _ := formatFloat32Positional(v, opt)
	return s
}

// ScientificFloat32 formats v in scientific notation. It translates
// Dragon4_Scientific_Float. As in C, scientific output is truncated within the
// fixed formatting buffer rather than reported through the positional
// formatter's error path.
func ScientificFloat32(v float32, opt *Options) string {
	s, _ := formatFloat32Scientific(v, opt)
	return s
}

// PositionalFloat64 formats v in positional notation. It translates
// Dragon4_Positional_Double. An empty return value means that NumPy's fixed
// formatting buffer was too small.
func PositionalFloat64(v float64, opt *Options) string {
	s, _ := formatFloat64Positional(v, opt)
	return s
}

// ScientificFloat64 formats v in scientific notation. It translates
// Dragon4_Scientific_Double. As in C, scientific output is truncated within the
// fixed formatting buffer rather than reported through the positional
// formatter's error path.
func ScientificFloat64(v float64, opt *Options) string {
	s, _ := formatFloat64Scientific(v, opt)
	return s
}
