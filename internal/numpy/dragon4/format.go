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

/*
 * Outputs the positive number with positional notation: ddddd.dddd
 * The output is always NUL terminated and the output length (not including the
 * NUL) is returned.
 *
 * Arguments:
 *    buffer - buffer to output into
 *    bufferSize - maximum characters that can be printed to buffer
 *    mantissa - value significand
 *    exponent - value exponent in base 2
 *    signbit - value of the sign position. Should be '+', '-' or ''
 *    mantissaBit - index of the highest set mantissa bit
 *    hasUnequalMargins - is the high margin twice as large as the low margin
 *
 * See Dragon4_Options for description of remaining arguments.
 */
func formatPositional(buffer []byte, bufferSize uint32, bigints *[bigint_dragon4_groupsize]bigInt,
	exponent int32, signbit byte, mantissaBit uint32,
	hasUnequalMargins bool, digitMode DigitMode,
	cutoffMode CutoffMode, precision int32,
	minDigits int32, trimMode TrimMode,
	digitsLeft int32, digitsRight int32) (int32, bool) {

	var printExponent int32
	var numDigits, numWholeDigits, hasSign int32
	var addDigits int32

	maxPrintLen := int32(bufferSize) - 1
	pos := int32(0)

	/* track the # of digits past the decimal point that have been printed */
	numFractionDigits := int32(0)
	var desiredFractionalDigits int32

	if signbit == '+' && pos < maxPrintLen {
		buffer[pos] = '+'
		pos++
		hasSign = 1
	} else if signbit == '-' && pos < maxPrintLen {
		buffer[pos] = '-'
		pos++
		hasSign = 1
	}

	numDigits = int32(dragon4Core(bigints, exponent, mantissaBit, hasUnequalMargins,
		digitMode, cutoffMode, precision, minDigits,
		buffer[hasSign:], uint32(maxPrintLen-hasSign),
		&printExponent))

	/* if output has a whole number */
	if printExponent >= 0 {
		/* leave the whole number at the start of the buffer */
		numWholeDigits = printExponent + 1
		if numDigits <= numWholeDigits {
			count := numWholeDigits - numDigits
			pos += numDigits

			if count > maxPrintLen-pos {
				return -1, false
			}

			/* add trailing zeros up to the decimal point */
			numDigits += count
			for ; count > 0; count-- {
				buffer[pos] = '0'
				pos++
			}
		} else if numDigits > numWholeDigits {
			/* insert the decimal point prior to the fraction */
			var maxFractionDigits int32

			numFractionDigits = numDigits - numWholeDigits
			maxFractionDigits = maxPrintLen - numWholeDigits - 1 - pos
			if numFractionDigits > maxFractionDigits {
				numFractionDigits = maxFractionDigits
			}

			copy(buffer[pos+numWholeDigits+1:pos+numWholeDigits+1+numFractionDigits],
				buffer[pos+numWholeDigits:pos+numWholeDigits+numFractionDigits])
			pos += numWholeDigits
			buffer[pos] = '.'
			numDigits = numWholeDigits + 1 + numFractionDigits
			pos += 1 + numFractionDigits
		}
	} else {
		/* shift out the fraction to make room for the leading zeros */
		numFractionZeros := int32(0)
		if pos+2 < maxPrintLen {
			var maxFractionZeros, digitsStartIdx, maxFractionDigits, i int32

			maxFractionZeros = maxPrintLen - 2 - pos
			numFractionZeros = -(printExponent + 1)
			if numFractionZeros > maxFractionZeros {
				numFractionZeros = maxFractionZeros
			}

			digitsStartIdx = 2 + numFractionZeros

			/*
			 * shift the significant digits right such that there is room for
			 * leading zeros
			 */
			numFractionDigits = numDigits
			maxFractionDigits = maxPrintLen - digitsStartIdx - pos
			if numFractionDigits > maxFractionDigits {
				numFractionDigits = maxFractionDigits
			}

			copy(buffer[pos+digitsStartIdx:pos+digitsStartIdx+numFractionDigits],
				buffer[pos:pos+numFractionDigits])

			/* insert the leading zeros */
			for i = 2; i < digitsStartIdx; i++ {
				buffer[pos+i] = '0'
			}

			/* update the counts */
			numFractionDigits += numFractionZeros
			numDigits = numFractionDigits
		}

		/* add the decimal point */
		if pos+1 < maxPrintLen {
			buffer[pos+1] = '.'
		}

		/* add the initial zero */
		if pos < maxPrintLen {
			buffer[pos] = '0'
			numDigits++
		}
		numWholeDigits = 1
		pos += 2 + numFractionDigits
	}

	/* always add decimal point, except for DprZeros mode */
	if trimMode != TrimModeDptZeros && numFractionDigits == 0 &&
		pos < maxPrintLen {
		buffer[pos] = '.'
		pos++
	}

	if digitMode == DigitModeUnique {
		addDigits = minDigits
	} else {
		addDigits = precision
	}
	if addDigits < 0 {
		desiredFractionalDigits = 0
	} else {
		desiredFractionalDigits = addDigits
	}
	if cutoffMode == CutoffModeTotalLength {
		desiredFractionalDigits = addDigits - numWholeDigits
	}

	if trimMode == TrimModeLeaveOneZero {
		/* if we didn't print any fractional digits, add a trailing 0 */
		if numFractionDigits == 0 && pos < maxPrintLen {
			buffer[pos] = '0'
			pos++
			numFractionDigits++
		}
	} else if trimMode == TrimModeNone &&
		desiredFractionalDigits > numFractionDigits &&
		pos < maxPrintLen {
		/* add trailing zeros up to addDigits length */
		/* compute the number of trailing zeros needed */
		count := desiredFractionalDigits - numFractionDigits

		if count > maxPrintLen-pos {
			return -1, false
		}
		numFractionDigits += count

		for ; count > 0; count-- {
			buffer[pos] = '0'
			pos++
		}
	}
	/* else, for trim_mode Zeros or DptZeros, there is nothing more to add */

	/*
	 * when rounding, we may still end up with trailing zeros. Remove them
	 * depending on trim settings.
	 */
	if trimMode != TrimModeNone && numFractionDigits > 0 {
		for buffer[pos-1] == '0' {
			pos--
			numFractionDigits--
		}
		if buffer[pos-1] == '.' {
			/* in TrimMode_LeaveOneZero, add trailing 0 back */
			if trimMode == TrimModeLeaveOneZero {
				buffer[pos] = '0'
				pos++
				numFractionDigits++
			} else if trimMode == TrimModeDptZeros {
				/* in TrimMode_DptZeros, remove trailing decimal point */
				pos--
			}
		}
	}

	/* add any whitespace padding to right side */
	if digitsRight >= numFractionDigits {
		count := digitsRight - numFractionDigits

		/* in trim_mode DptZeros, if right padding, add a space for the . */
		if trimMode == TrimModeDptZeros && numFractionDigits == 0 &&
			pos < maxPrintLen {
			buffer[pos] = ' '
			pos++
		}

		if count > maxPrintLen-pos {
			return -1, false
		}

		for ; count > 0; count-- {
			buffer[pos] = ' '
			pos++
		}
	}
	/* add any whitespace padding to left side */
	if digitsLeft > numWholeDigits+hasSign {
		shift := digitsLeft - (numWholeDigits + hasSign)
		count := pos

		if count > maxPrintLen-shift {
			return -1, false
		}

		if count > 0 {
			copy(buffer[shift:shift+count], buffer[:count])
		}

		pos = shift + count
		for ; shift > 0; shift-- {
			buffer[shift-1] = ' '
		}
	}

	/* terminate the buffer */
	buffer[pos] = 0

	return pos, true
}

/*
 * Outputs the positive number with scientific notation: d.dddde[sign]ddd
 * The output is always NUL terminated and the output length (not including the
 * NUL) is returned.
 *
 * Arguments:
 *    buffer - buffer to output into
 *    bufferSize - maximum characters that can be printed to buffer
 *    mantissa - value significand
 *    exponent - value exponent in base 2
 *    signbit - value of the sign position. Should be '+', '-' or ''
 *    mantissaBit - index of the highest set mantissa bit
 *    hasUnequalMargins - is the high margin twice as large as the low margin
 *
 * See Dragon4_Options for description of remaining arguments.
 */
func formatScientific(buffer []byte, bufferSize uint32, bigints *[bigint_dragon4_groupsize]bigInt,
	exponent int32, signbit byte, mantissaBit uint32,
	hasUnequalMargins bool, digitMode DigitMode,
	precision int32, minDigits int32, trimMode TrimMode,
	digitsLeft int32, expDigits int32) int32 {

	var printExponent int32
	var numDigits int32
	pos := int32(0)
	var numFractionDigits int32
	var leftchars int32
	var addDigits int32

	remaining := int32(bufferSize)

	/* add any whitespace padding to left side */
	leftchars = 1
	if signbit == '-' || signbit == '+' {
		leftchars++
	}
	if digitsLeft > leftchars {
		for i := int32(0); i < digitsLeft-leftchars && remaining > 1; i++ {
			buffer[pos] = ' '
			pos++
			remaining--
		}
	}

	if signbit == '+' && remaining > 1 {
		buffer[pos] = '+'
		pos++
		remaining--
	} else if signbit == '-' && remaining > 1 {
		buffer[pos] = '-'
		pos++
		remaining--
	}

	cutoff := int32(-1)
	if precision >= 0 {
		cutoff = precision + 1
	}
	minCutoff := int32(-1)
	if minDigits >= 0 {
		minCutoff = minDigits + 1
	}
	numDigits = int32(dragon4Core(bigints, exponent, mantissaBit, hasUnequalMargins,
		digitMode, CutoffModeTotalLength,
		cutoff, minCutoff,
		buffer[pos:], uint32(remaining), &printExponent))

	/* keep the whole number as the first digit */
	if remaining > 1 {
		pos++
		remaining--
	}

	/* insert the decimal point prior to the fractional number */
	numFractionDigits = numDigits - 1
	if numFractionDigits > 0 && remaining > 1 {
		maxFractionDigits := remaining - 2

		if numFractionDigits > maxFractionDigits {
			numFractionDigits = maxFractionDigits
		}

		copy(buffer[pos+1:pos+1+numFractionDigits], buffer[pos:pos+numFractionDigits])
		buffer[pos] = '.'
		pos += 1 + numFractionDigits
		remaining -= 1 + numFractionDigits
	}

	/* always add decimal point, except for DprZeros mode */
	if trimMode != TrimModeDptZeros && numFractionDigits == 0 &&
		remaining > 1 {
		buffer[pos] = '.'
		pos++
		remaining--
	}

	if digitMode == DigitModeUnique {
		addDigits = minDigits
	} else {
		addDigits = precision
	}
	if addDigits < 0 {
		addDigits = 0
	}
	if trimMode == TrimModeLeaveOneZero {
		/* if we didn't print any fractional digits, add the 0 */
		if numFractionDigits == 0 && remaining > 1 {
			buffer[pos] = '0'
			pos++
			remaining--
			numFractionDigits++
		}
	} else if trimMode == TrimModeNone {
		/* add trailing zeros up to addDigits length */
		if addDigits > numFractionDigits {
			/* compute the number of trailing zeros needed */
			numZeros := addDigits - numFractionDigits

			if numZeros > remaining-1 {
				numZeros = remaining - 1
			}

			end := pos + numZeros
			for pos < end {
				buffer[pos] = '0'
				pos++
				numFractionDigits++
			}
		}
	}
	/* else, for trim_mode Zeros or DptZeros, there is nothing more to add */

	/*
	 * when rounding, we may still end up with trailing zeros. Remove them
	 * depending on trim settings.
	 */
	if trimMode != TrimModeNone && numFractionDigits > 0 {
		pos--
		for buffer[pos] == '0' {
			pos--
			remaining++
			numFractionDigits--
		}
		if trimMode == TrimModeLeaveOneZero && buffer[pos] == '.' {
			pos++
			buffer[pos] = '0'
			remaining--
			numFractionDigits++
		}
		pos++
	}

	/* print the exponent into a local buffer and copy into output buffer */
	if remaining > 1 {
		var exponentBuffer [7]byte
		var digits [5]int32
		var i, expSize, count int32

		if expDigits > 5 {
			expDigits = 5
		}
		if expDigits < 0 {
			expDigits = 2
		}

		exponentBuffer[0] = 'e'
		if printExponent >= 0 {
			exponentBuffer[1] = '+'
		} else {
			exponentBuffer[1] = '-'
			printExponent = -printExponent
		}

		/* get exp digits */
		for i = 0; i < 5; i++ {
			digits[i] = printExponent % 10
			printExponent /= 10
		}
		/* count back over leading zeros */
		for i = 5; i > expDigits && digits[i-1] == 0; i-- {
		}
		expSize = i
		/* write remaining digits to tmp buf */
		for i = expSize; i > 0; i-- {
			exponentBuffer[2+(expSize-i)] = byte('0' + digits[i-1])
		}

		/* copy the exponent buffer into the output */
		count = expSize + 2
		if count > remaining-1 {
			count = remaining - 1
		}
		physicalLimit := int32(len(buffer)) - 1 - pos
		if physicalLimit < 0 {
			physicalLimit = 0
		}
		if count > physicalLimit {
			count = physicalLimit
		}
		copy(buffer[pos:pos+count], exponentBuffer[:count])
		pos += count
		remaining -= count
	}

	buffer[pos] = 0

	return pos
}

/*
 * Print special case values for infinities and NaNs.
 * The output string is always NUL terminated and the string length (not
 * including the NUL) is returned.
 */
func printInfNan(buffer []byte, bufferSize uint32, mantissa uint64,
	mantissaHexWidth uint32, signbit byte) uint32 {
	maxPrintLen := bufferSize - 1
	pos := uint32(0)

	/* Check for infinity */
	if mantissa == 0 {
		var printLen uint32

		/* only print sign for inf values (though nan can have a sign set) */
		if signbit == '+' {
			if pos < maxPrintLen-1 {
				buffer[pos] = '+'
				pos++
			}
		} else if signbit == '-' {
			if pos < maxPrintLen-1 {
				buffer[pos] = '-'
				pos++
			}
		}

		/* copy and make sure the buffer is terminated */
		if 3 < maxPrintLen-pos {
			printLen = 3
		} else {
			printLen = maxPrintLen - pos
		}
		copy(buffer[pos:pos+printLen], "inf")
		buffer[pos+printLen] = 0
		return pos + printLen
	} else {
		/* copy and make sure the buffer is terminated */
		var printLen uint32
		if 3 < maxPrintLen-pos {
			printLen = 3
		} else {
			printLen = maxPrintLen - pos
		}
		copy(buffer[pos:pos+printLen], "nan")
		buffer[pos+printLen] = 0

		/*
		 *  For numpy we ignore unusual mantissa values for nan, but keep this
		 *  code in case we change our mind later.
		 *
		 * // append HEX value
		 * if (maxPrintLen > 3) {
		 *     printLen += PrintHex(buffer+3, bufferSize-3, mantissa,
		 *                          mantissaHexWidth);
		 * }
		 */

		_ = mantissaHexWidth
		return pos + printLen
	}
}

/*
 * Helper function that takes Dragon4 parameters and options and
 * calls Dragon4.
 */
func formatFloatbits(buffer []byte, bufferSize uint32, bigints *[bigint_dragon4_groupsize]bigInt,
	exponent int32, signbit byte, mantissaBit uint32,
	hasUnequalMargins bool, opt *Options) (int32, bool) {
	/* format the value */
	if opt.Scientific {
		return formatScientific(buffer, bufferSize, bigints, exponent,
			signbit, mantissaBit, hasUnequalMargins,
			opt.DigitMode, opt.Precision,
			opt.MinDigits, opt.TrimMode,
			opt.DigitsLeft, opt.ExpDigits), true
	} else {
		return formatPositional(buffer, bufferSize, bigints, exponent,
			signbit, mantissaBit, hasUnequalMargins,
			opt.DigitMode, opt.CutoffMode,
			opt.Precision, opt.MinDigits, opt.TrimMode,
			opt.DigitsLeft, opt.DigitsRight)
	}
}
