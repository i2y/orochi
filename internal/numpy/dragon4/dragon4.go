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

// DigitMode is the Go translation of dragon4.c's DigitMode enum.
type DigitMode int32

const (
	// DigitModeUnique rounds digits to print the shortest uniquely identifiable number.
	DigitModeUnique DigitMode = iota
	// DigitModeExact outputs the digits of the number as if with infinite precision.
	DigitModeExact
)

// CutoffMode is the Go translation of dragon4.c's CutoffMode enum.
type CutoffMode int32

const (
	// CutoffModeTotalLength interprets precision as a count of significant digits.
	CutoffModeTotalLength CutoffMode = iota
	// CutoffModeFractionLength interprets precision as a count of digits past the decimal point.
	CutoffModeFractionLength
)

// TrimMode is the Go translation of dragon4.c's TrimMode enum.
type TrimMode int32

const (
	// TrimModeNone does not trim zeros and always leaves a decimal point.
	TrimModeNone TrimMode = iota
	// TrimModeLeaveOneZero trims all but the zero before the decimal point.
	TrimModeLeaveOneZero
	// TrimModeZeros trims all trailing zeros and leaves the decimal point.
	TrimModeZeros
	// TrimModeDptZeros trims trailing zeros and the trailing decimal point.
	TrimModeDptZeros
)

// Options is the Go translation of dragon4.c's Dragon4_Options struct.
//
// Scientific controls whether scientific notation is used in the underlying
// formatter. As in C's enumerated Dragon4_Positional_* and Dragon4_Scientific_*
// entry points, the exported Positional* functions force it false and the
// exported Scientific* functions force it true; the scientific entry points
// likewise force CutoffModeTotalLength and DigitsRight=-1, while the positional
// entry points force ExpDigits=-1. DigitMode selects
// unique or exact digit generation. CutoffMode controls whether Precision
// refers to all digits or digits past the decimal point. Precision, when
// negative, asks for as many digits as are needed for a unique number; when
// non-negative it is the maximum number of digits to print. Sign controls
// whether positive values receive an explicit plus sign. TrimMode controls
// trailing zero and decimal point removal. DigitsLeft and DigitsRight pad
// with whitespace to the requested number of characters on the sides of the
// decimal point; negative values disable padding. ExpDigits affects only
// scientific output: when positive, the exponent is padded with zeroes to at
// least that many digits; when negative, sufficient digits are used (with the
// usual minimum of two).
type Options struct {
	Scientific  bool
	DigitMode   DigitMode
	CutoffMode  CutoffMode
	Precision   int32
	MinDigits   int32
	Sign        bool
	TrimMode    TrimMode
	DigitsLeft  int32
	DigitsRight int32
	ExpDigits   int32
}

// defaultOptions returns the options corresponding to NumPy's public
// format_float_positional/format_float_scientific defaults.
func defaultOptions(scientific bool) Options {
	return Options{
		Scientific:  scientific,
		DigitMode:   DigitModeUnique,
		CutoffMode:  CutoffModeFractionLength,
		Precision:   -1,
		MinDigits:   -1,
		Sign:        false,
		TrimMode:    TrimModeNone,
		DigitsLeft:  -1,
		DigitsRight: -1,
		ExpDigits:   -1,
	}
}

func copyOptions(opt *Options, scientific bool) Options {
	if opt == nil {
		return defaultOptions(scientific)
	}
	out := *opt
	out.Scientific = scientific
	if scientific {
		out.CutoffMode = CutoffModeTotalLength
		out.DigitsRight = -1
	} else {
		out.ExpDigits = -1
	}
	return out
}

/*
 * This is an implementation the Dragon4 algorithm to convert a binary number in
 * floating point format to a decimal number in string format. The function
 * returns the number of digits written to the output buffer and the output is
 * not NUL terminated.
 *
 * The floating point input value is (mantissa * 2^exponent).
 *
 * See the following papers for more information on the algorithm:
 *  "How to Print Floating-Point Numbers Accurately"
 *    Steele and White
 *    https://kurtstephens.com/files/p372-steele.pdf
 *  "Printing Floating-Point Numbers Quickly and Accurately"
 *    Burger and Dybvig
 *    https://citeseerx.ist.psu.edu/viewdoc/download?doi=10.1.1.72.4656
 *
 * This implementation is essentially a port of the "Figure 3" Scheme code from
 * Burger and Dybvig, but with the following additional differences:
 *   1. Instead of finding the highest k such that high < B**k, we search
 *      for the one where v < B**k. This has a downside that if a power
 *      of 10 exists between v and high, we will output a 9 instead of a 1 as
 *      first digit, violating the "no-carry" guarantee of the paper. This is
 *      accounted for in a new post-processing loop which implements a carry
 *      operation. The upside is one less BigInt multiplication.
 *   2. The approximate value of k found is offset by a different amount
 *      (0.69), in order to hit the "fast" branch more often. This is
 *      extensively described on Ryan Juckett's website.
 *   3. The fixed precision mode is much simpler than proposed in the paper.
 *      It simply outputs digits by repeatedly dividing by 10. The new "carry"
 *      loop at the end rounds this output nicely.
 *  There is also some new code to account for details of the BigInt
 *  implementation, which are not present in the paper since it does not specify
 *  details of the integer calculations.
 *
 * There is some more documentation of these changes on Ryan Juckett's website
 * at https://www.ryanjuckett.com/printing-floating-point-numbers/
 *
 * This code also has a few implementation differences from Ryan Juckett's
 * version:
 *  1. fixed overflow problems when mantissa was 64 bits (in float128 types),
 *     by replacing multiplication by 2 or 4 by BigInt_ShiftLeft calls.
 *  2. Increased c_BigInt_MaxBlocks, for 128-bit floats
 *  3. Added more entries to the g_PowerOf10_Big table, for 128-bit floats.
 *  4. Added unbiased rounding calculation with isEven. Ryan Juckett's
 *     implementation did not implement "IEEE unbiased rounding", except in the
 *     last digit. This has been added back, following the Burger & Dybvig
 *     code, using the isEven variable.
 *
 * Arguments:
 *   * bigints - memory to store all bigints needed (7) for dragon4 computation.
 *               The first BigInt should be filled in with the mantissa.
 *   * exponent - value exponent in base 2
 *   * mantissaBit - index of the highest set mantissa bit
 *   * hasUnequalMargins - is the high margin twice as large as the low margin
 *   * cutoffMode - how to interpret cutoff_*: fractional or total digits?
 *   * cutoff_max - cut off printing after this many digits. -1 for no cutoff
 *   * cutoff_min - print at least this many digits. -1 for no cutoff
 *   * pOutBuffer - buffer to output into
 *   * bufferSize - maximum characters that can be printed to pOutBuffer
 *   * pOutExponent - the base 10 exponent of the first digit
 *
 * Returns the number of digits written to the output buffer.
 */
func dragon4Core(bigints *[bigint_dragon4_groupsize]bigInt, exponent int32,
	mantissaBit uint32, hasUnequalMargins bool,
	digitMode DigitMode, cutoffMode CutoffMode,
	cutoffMax int32, cutoffMin int32, outBuffer []byte,
	bufferSize uint32, outExponent *int32) uint32 {

	curDigit := 0

	/*
	 * We compute values in integer format by rescaling as
	 *   mantissa = scaledValue / scale
	 *   marginLow = scaledMarginLow / scale
	 *   marginHigh = scaledMarginHigh / scale
	 * Here, marginLow and marginHigh represent 1/2 of the distance to the next
	 * floating point value above/below the mantissa.
	 *
	 * scaledMarginHigh will point to scaledMarginLow in the case they must be
	 * equal to each other, otherwise it will point to optionalMarginHigh.
	 */
	mantissa := &bigints[0] /* the only initialized bigint */
	scale := &bigints[1]
	scaledValue := &bigints[2]
	scaledMarginLow := &bigints[3]
	var scaledMarginHigh *bigInt
	optionalMarginHigh := &bigints[4]

	temp1 := &bigints[5]
	temp2 := &bigints[6]

	const log10_2 = 0.30102999566398119521373889472449
	var digitExponent, hiBlock int32
	var cutoffMaxExponent, cutoffMinExponent int32
	var outputDigit uint32 /* current digit being output */
	var outputLen uint32
	isEven := bigInt_IsEven(mantissa)
	var cmp int32

	/* values used to determine how to round */
	var low, high, roundDown bool

	/* if the mantissa is zero, the value is zero regardless of the exponent */
	if bigInt_IsZero(mantissa) {
		outBuffer[curDigit] = '0'
		*outExponent = 0
		return 1
	}

	bigInt_Copy(scaledValue, mantissa)

	if hasUnequalMargins {
		/* if we have no fractional component */
		if exponent > 0 {
			/*
			 * 1) Expand the input value by multiplying out the mantissa and
			 *    exponent. This represents the input value in its whole number
			 *    representation.
			 * 2) Apply an additional scale of 2 such that later comparisons
			 *    against the margin values are simplified.
			 * 3) Set the margin value to the lowest mantissa bit's scale.
			 */

			/* scaledValue      = 2 * 2 * mantissa*2^exponent */
			bigInt_ShiftLeft(scaledValue, uint32(exponent+2))
			/* scale            = 2 * 2 * 1 */
			bigInt_Set_uint32(scale, 4)
			/* scaledMarginLow  = 2 * 2^(exponent-1) */
			bigInt_Pow2(scaledMarginLow, uint32(exponent))
			/* scaledMarginHigh = 2 * 2 * 2^(exponent-1) */
			bigInt_Pow2(optionalMarginHigh, uint32(exponent+1))
		} else {
			/* else we have a fractional exponent */
			/*
			 * In order to track the mantissa data as an integer, we store it as
			 * is with a large scale
			 */

			/* scaledValue      = 2 * 2 * mantissa */
			bigInt_ShiftLeft(scaledValue, 2)
			/* scale            = 2 * 2 * 2^(-exponent) */
			bigInt_Pow2(scale, uint32(-exponent+2))
			/* scaledMarginLow  = 2 * 2^(-1) */
			bigInt_Set_uint32(scaledMarginLow, 1)
			/* scaledMarginHigh = 2 * 2 * 2^(-1) */
			bigInt_Set_uint32(optionalMarginHigh, 2)
		}

		/* the high and low margins are different */
		scaledMarginHigh = optionalMarginHigh
	} else {
		/* if we have no fractional component */
		if exponent > 0 {
			/* scaledValue     = 2 * mantissa*2^exponent */
			bigInt_ShiftLeft(scaledValue, uint32(exponent+1))
			/* scale           = 2 * 1 */
			bigInt_Set_uint32(scale, 2)
			/* scaledMarginLow = 2 * 2^(exponent-1) */
			bigInt_Pow2(scaledMarginLow, uint32(exponent))
		} else {
			/* else we have a fractional exponent */
			/*
			 * In order to track the mantissa data as an integer, we store it as
			 * is with a large scale
			 */

			/* scaledValue     = 2 * mantissa */
			bigInt_ShiftLeft(scaledValue, 1)
			/* scale           = 2 * 2^(-exponent) */
			bigInt_Pow2(scale, uint32(-exponent+1))
			/* scaledMarginLow = 2 * 2^(-1) */
			bigInt_Set_uint32(scaledMarginLow, 1)
		}

		/* the high and low margins are equal */
		scaledMarginHigh = scaledMarginLow
	}

	/*
	 * Compute an estimate for digitExponent that will be correct or undershoot
	 * by one.  This optimization is based on the paper "Printing Floating-Point
	 * Numbers Quickly and Accurately" by Burger and Dybvig
	 * https://citeseerx.ist.psu.edu/viewdoc/download?doi=10.1.1.72.4656
	 * We perform an additional subtraction of 0.69 to increase the frequency of
	 * a failed estimate because that lets us take a faster branch in the code.
	 * 0.69 is chosen because 0.69 + log10(2) is less than one by a reasonable
	 * epsilon that will account for any floating point error.
	 *
	 * We want to set digitExponent to floor(log10(v)) + 1
	 *  v = mantissa*2^exponent
	 *  log2(v) = log2(mantissa) + exponent;
	 *  log10(v) = log2(v) * log10(2)
	 *  floor(log2(v)) = mantissaBit + exponent;
	 *  log10(v) - log10(2) < (mantissaBit + exponent) * log10(2) <= log10(v)
	 *  log10(v) < (mantissaBit + exponent) * log10(2) + log10(2)
	 *                                                 <= log10(v) + log10(2)
	 *  floor(log10(v)) < ceil((mantissaBit + exponent) * log10(2))
	 *                                                 <= floor(log10(v)) + 1
	 *
	 *  Warning: This calculation assumes npy_float64 is an IEEE-binary64
	 *  float. This line may need to be updated if this is not the case.
	 */
	digitExponent = int32(
		math.Ceil(float64(int32(mantissaBit)+exponent)*log10_2 - 0.69))

	/*
	 * if the digit exponent is smaller than the smallest desired digit for
	 * fractional cutoff, pull the digit back into legal range at which point we
	 * will round to the appropriate value.  Note that while our value for
	 * digitExponent is still an estimate, this is safe because it only
	 * increases the number. This will either correct digitExponent to an
	 * accurate value or it will clamp it above the accurate value.
	 */
	if cutoffMax >= 0 && cutoffMode == CutoffModeFractionLength &&
		digitExponent <= -cutoffMax {
		digitExponent = -cutoffMax + 1
	}

	/* Divide value by 10^digitExponent. */
	if digitExponent > 0 {
		/* A positive exponent creates a division so we multiply the scale. */
		bigInt_MultiplyPow10(scale, uint32(digitExponent), temp1)
	} else if digitExponent < 0 {
		/*
		 * A negative exponent creates a multiplication so we multiply up the
		 * scaledValue, scaledMarginLow and scaledMarginHigh.
		 */
		temp, pow10 := temp1, temp2
		bigInt_Pow10(pow10, uint32(-digitExponent), temp)

		bigInt_Multiply(temp, scaledValue, pow10)
		bigInt_Copy(scaledValue, temp)

		bigInt_Multiply(temp, scaledMarginLow, pow10)
		bigInt_Copy(scaledMarginLow, temp)

		if scaledMarginHigh != scaledMarginLow {
			bigInt_Multiply2(scaledMarginHigh, scaledMarginLow)
		}
	}

	/* If (value >= 1), our estimate for digitExponent was too low */
	if bigInt_Compare(scaledValue, scale) >= 0 {
		/*
		 * The exponent estimate was incorrect.
		 * Increment the exponent and don't perform the premultiply needed
		 * for the first loop iteration.
		 */
		digitExponent = digitExponent + 1
	} else {
		/*
		 * The exponent estimate was correct.
		 * Multiply larger by the output base to prepare for the first loop
		 * iteration.
		 */
		bigInt_Multiply10(scaledValue)
		bigInt_Multiply10(scaledMarginLow)
		if scaledMarginHigh != scaledMarginLow {
			bigInt_Multiply2(scaledMarginHigh, scaledMarginLow)
		}
	}

	/*
	 * Compute the cutoffMax exponent (the exponent of the final digit to
	 * print).  Default to the maximum size of the output buffer.
	 */
	cutoffMaxExponent = digitExponent - int32(bufferSize)
	if cutoffMax >= 0 {
		var desiredCutoffExponent int32

		if cutoffMode == CutoffModeTotalLength {
			desiredCutoffExponent = digitExponent - cutoffMax
			if desiredCutoffExponent > cutoffMaxExponent {
				cutoffMaxExponent = desiredCutoffExponent
			}
		} else {
			/* Otherwise it's CutoffMode_FractionLength. Print cutoffMax digits
			 * past the decimal point or until we reach the buffer size
			 */
			desiredCutoffExponent = -cutoffMax
			if desiredCutoffExponent > cutoffMaxExponent {
				cutoffMaxExponent = desiredCutoffExponent
			}
		}
	}
	/* Also compute the cutoffMin exponent. */
	cutoffMinExponent = digitExponent
	if cutoffMin >= 0 {
		var desiredCutoffExponent int32

		if cutoffMode == CutoffModeTotalLength {
			desiredCutoffExponent = digitExponent - cutoffMin
			if desiredCutoffExponent < cutoffMinExponent {
				cutoffMinExponent = desiredCutoffExponent
			}
		} else {
			desiredCutoffExponent = -cutoffMin
			if desiredCutoffExponent < cutoffMinExponent {
				cutoffMinExponent = desiredCutoffExponent
			}
		}
	}

	/* Output the exponent of the first digit we will print */
	*outExponent = digitExponent - 1

	/*
	 * In preparation for calling BigInt_DivideWithRemainder_MaxQuotient9(), we
	 * need to scale up our values such that the highest block of the
	 * denominator is greater than or equal to 8. We also need to guarantee that
	 * the numerator can never have a length greater than the denominator after
	 * each loop iteration.  This requires the highest block of the denominator
	 * to be less than or equal to 429496729 which is the highest number that
	 * can be multiplied by 10 without overflowing to a new block.
	 */
	hiBlock = int32(scale.blocks[scale.length-1])
	if hiBlock < 8 || hiBlock > 429496729 {
		var hiBlockLog2, shift uint32

		/*
		 * Perform a bit shift on all values to get the highest block of the
		 * denominator into the range [8,429496729]. We are more likely to make
		 * accurate quotient estimations in
		 * BigInt_DivideWithRemainder_MaxQuotient9() with higher denominator
		 * values so we shift the denominator to place the highest bit at index
		 * 27 of the highest block.  This is safe because (2^28 - 1) = 268435455
		 * which is less than 429496729. This means that all values with a
		 * highest bit at index 27 are within range.
		 */
		hiBlockLog2 = logBase2_32(uint32(hiBlock))
		shift = (32 + 27 - hiBlockLog2) % 32

		bigInt_ShiftLeft(scale, shift)
		bigInt_ShiftLeft(scaledValue, shift)
		bigInt_ShiftLeft(scaledMarginLow, shift)
		if scaledMarginHigh != scaledMarginLow {
			bigInt_Multiply2(scaledMarginHigh, scaledMarginLow)
		}
	}

	if digitMode == DigitModeUnique {
		/*
		 * For the unique cutoff mode, we will try to print until we have
		 * reached a level of precision that uniquely distinguishes this value
		 * from its neighbors. If we run out of space in the output buffer, we
		 * terminate early.
		 */
		for {
			scaledValueHigh := temp1

			digitExponent = digitExponent - 1

			/* divide out the scale to extract the digit */
			outputDigit = bigInt_DivideWithRemainder_MaxQuotient9(scaledValue, scale)

			/* update the high end of the value */
			bigInt_Add(scaledValueHigh, scaledValue, scaledMarginHigh)

			/*
			 * stop looping if we are far enough away from our neighboring
			 * values (and we have printed at least the requested minimum
			 * digits) or if we have reached the cutoff digit
			 */
			cmp = bigInt_Compare(scaledValue, scaledMarginLow)
			if isEven {
				low = cmp <= 0
			} else {
				low = cmp < 0
			}
			cmp = bigInt_Compare(scaledValueHigh, scale)
			if isEven {
				high = cmp >= 0
			} else {
				high = cmp > 0
			}
			if ((low || high) && digitExponent <= cutoffMinExponent) ||
				digitExponent == cutoffMaxExponent {
				break
			}

			/* store the output digit */
			outBuffer[curDigit] = byte('0' + outputDigit)
			curDigit++

			/* multiply larger by the output base */
			bigInt_Multiply10(scaledValue)
			bigInt_Multiply10(scaledMarginLow)
			if scaledMarginHigh != scaledMarginLow {
				bigInt_Multiply2(scaledMarginHigh, scaledMarginLow)
			}
		}
	} else {
		/*
		 * For exact digit mode, we will try to print until we
		 * have exhausted all precision (i.e. all remaining digits are zeros) or
		 * until we reach the desired cutoff digit.
		 */
		low = false
		high = false

		for {
			digitExponent = digitExponent - 1

			/* divide out the scale to extract the digit */
			outputDigit = bigInt_DivideWithRemainder_MaxQuotient9(scaledValue, scale)

			if scaledValue.length == 0 || digitExponent == cutoffMaxExponent {
				break
			}

			/* store the output digit */
			outBuffer[curDigit] = byte('0' + outputDigit)
			curDigit++

			/* multiply larger by the output base */
			bigInt_Multiply10(scaledValue)
		}
	}

	/* default to rounding down the final digit if value got too close to 0 */
	roundDown = low

	/* if it is legal to round up and down */
	if low == high {
		var compare int32

		/*
		 * round to the closest digit by comparing value with 0.5. To do this we
		 * need to convert the inequality to large integer values.
		 *  compare( value, 0.5 )
		 *  compare( scale * value, scale * 0.5 )
		 *  compare( 2 * scale * value, scale )
		 */
		bigInt_Multiply2_inplace(scaledValue)
		compare = bigInt_Compare(scaledValue, scale)
		roundDown = compare < 0

		/*
		 * if we are directly in the middle, round towards the even digit (i.e.
		 * IEEE rounding rules)
		 */
		if compare == 0 {
			roundDown = (outputDigit & 1) == 0
		}
	}

	/* print the rounded digit */
	if roundDown {
		outBuffer[curDigit] = byte('0' + outputDigit)
		curDigit++
	} else {
		/* handle rounding up */
		if outputDigit == 9 {
			/* find the first non-nine prior digit */
			for {
				/* if we are at the first digit */
				if curDigit == 0 {
					/* output 1 at the next highest exponent */
					outBuffer[curDigit] = '1'
					curDigit++
					*outExponent++
					break
				}

				curDigit--
				if outBuffer[curDigit] != '9' {
					/* increment the digit */
					outBuffer[curDigit]++
					curDigit++
					break
				}
			}
		} else {
			/* values in the range [0,8] can perform a simple round up */
			outBuffer[curDigit] = byte('0' + outputDigit + 1)
			curDigit++
		}
	}

	/* return the number of digits output */
	outputLen = uint32(curDigit)
	return outputLen
}
