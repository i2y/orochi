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

func bitmask_u64(n uint32) uint64 {
	return ^(^uint64(0) << n)
}

func bitmask_u32(n uint32) uint32 {
	return ^(^uint32(0) << n)
}

/*
 *  Get the log base 2 of a 32-bit unsigned integer.
 *  https://graphics.stanford.edu/~seander/bithacks.html#IntegerLogLookup
 */
func logBase2_32(val uint32) uint32 {
	var logTable = [256]uint8{
		0, 0, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 3, 3, 3, 3,
		4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
		5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
		5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
		6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
		6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
		6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
		6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
		7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	}

	var temp uint32

	temp = val >> 24
	if temp != 0 {
		return 24 + uint32(logTable[temp])
	}

	temp = val >> 16
	if temp != 0 {
		return 16 + uint32(logTable[temp])
	}

	temp = val >> 8
	if temp != 0 {
		return 8 + uint32(logTable[temp])
	}

	return uint32(logTable[val])
}

func logBase2_64(val uint64) uint32 {
	var temp uint64

	temp = val >> 32
	if temp != 0 {
		return 32 + logBase2_32(uint32(temp))
	}

	return logBase2_32(uint32(val))
}

/* Present for completeness with the translated BigInt arithmetic; dragon4.c
 * uses it only on the out-of-scope IEEE binary128 long-double paths.
 */
func logBase2_128(hi uint64, lo uint64) uint32 {
	if hi != 0 {
		return 64 + logBase2_64(hi)
	}

	return logBase2_64(lo)
}

/*
 * Maximum number of 32 bit blocks needed in high precision arithmetic to print
 * out 128 bit IEEE floating point values. 1023 chosen to be large enough for
 * 128 bit floats, and BigInt is exactly 4kb (nice for page/cache?)
 */
const c_BigInt_MaxBlocks = 1023

/*
 * This structure stores a high precision unsigned integer. It uses a buffer of
 * 32 bit integer blocks along with a length. The lowest bits of the integer
 * are stored at the start of the buffer and the length is set to the minimum
 * value that contains the integer. Thus, there are never any zero blocks at
 * the end of the buffer.
 */
type bigInt struct {
	length uint32
	blocks [c_BigInt_MaxBlocks]uint32
}

/*
 * Scratch memory for one Dragon4 call. The C implementation stores this in
 * thread-local static memory; this translation allocates it per call so that
 * the package has no shared mutable scratch state.
 *
 * Each call to dragon4 uses 7 BigInts.
 */
const bigint_dragon4_groupsize = 7

type dragon4Scratch struct {
	bigints [bigint_dragon4_groupsize]bigInt
	repr    [16384]byte
}

/* Copy integer */
func bigInt_Copy(dst *bigInt, src *bigInt) {
	length := src.length
	copy(dst.blocks[:length], src.blocks[:length])
	dst.length = length
}

/* Basic type accessors */
func bigInt_Set_uint64(i *bigInt, val uint64) {
	if val > bitmask_u64(32) {
		i.blocks[0] = uint32(val & bitmask_u64(32))
		i.blocks[1] = uint32((val >> 32) & bitmask_u64(32))
		i.length = 2
	} else if val != 0 {
		i.blocks[0] = uint32(val & bitmask_u64(32))
		i.length = 1
	} else {
		i.length = 0
	}
}

/* Present for completeness with the translated BigInt arithmetic; dragon4.c
 * uses it only on the out-of-scope IBM double-double and IEEE binary128
 * long-double paths.
 */
func bigInt_Set_2x_uint64(i *bigInt, hi uint64, lo uint64) {
	if hi > bitmask_u64(32) {
		i.length = 4
	} else if hi != 0 {
		i.length = 3
	} else if lo > bitmask_u64(32) {
		i.length = 2
	} else if lo != 0 {
		i.length = 1
	} else {
		i.length = 0
	}

	/* Note deliberate fallthrough in this switch */
	switch i.length {
	case 4:
		i.blocks[3] = uint32((hi >> 32) & bitmask_u64(32))
		fallthrough
	case 3:
		i.blocks[2] = uint32(hi & bitmask_u64(32))
		fallthrough
	case 2:
		i.blocks[1] = uint32((lo >> 32) & bitmask_u64(32))
		fallthrough
	case 1:
		i.blocks[0] = uint32(lo & bitmask_u64(32))
	}
}

func bigInt_Set_uint32(i *bigInt, val uint32) {
	if val != 0 {
		i.blocks[0] = val
		i.length = 1
	} else {
		i.length = 0
	}
}

/*
 * Returns 1 if the value is zero
 */
func bigInt_IsZero(i *bigInt) bool {
	return i.length == 0
}

/*
 * Returns 1 if the value is even
 */
func bigInt_IsEven(i *bigInt) bool {
	return (i.length == 0) || ((i.blocks[0] % 2) == 0)
}

/*
 * Returns 0 if (lhs = rhs), negative if (lhs < rhs), positive if (lhs > rhs)
 */
func bigInt_Compare(lhs *bigInt, rhs *bigInt) int32 {
	/* A bigger length implies a bigger number. */
	lengthDiff := int32(lhs.length) - int32(rhs.length)
	if lengthDiff != 0 {
		return lengthDiff
	}

	/* Compare blocks one by one from high to low. */
	for i := int32(lhs.length) - 1; i >= 0; i-- {
		if lhs.blocks[i] == rhs.blocks[i] {
			continue
		} else if lhs.blocks[i] > rhs.blocks[i] {
			return 1
		} else {
			return -1
		}
	}

	/* no blocks differed */
	return 0
}

/* result = lhs + rhs */
func bigInt_Add(result *bigInt, lhs *bigInt, rhs *bigInt) {
	/* determine which operand has the smaller length */
	var large, small *bigInt
	var carry uint64

	if lhs.length < rhs.length {
		small = lhs
		large = rhs
	} else {
		small = rhs
		large = lhs
	}

	/* The output will be at least as long as the largest input */
	result.length = large.length

	/* Add each block and add carry the overflow to the next block */
	largeCur := 0
	smallCur := 0
	resultCur := 0
	for smallCur != int(small.length) {
		sum := carry + uint64(large.blocks[largeCur]) + uint64(small.blocks[smallCur])
		carry = sum >> 32
		result.blocks[resultCur] = uint32(sum & bitmask_u64(32))
		largeCur++
		smallCur++
		resultCur++
	}

	/* Add the carry to any blocks that only exist in the large operand */
	for largeCur != int(large.length) {
		sum := carry + uint64(large.blocks[largeCur])
		carry = sum >> 32
		result.blocks[resultCur] = uint32(sum & bitmask_u64(32))
		largeCur++
		resultCur++
	}

	/* If there's still a carry, append a new block */
	if carry != 0 {
		result.blocks[resultCur] = 1
		result.length = large.length + 1
	} else {
		result.length = large.length
	}
}

/*
 * result = lhs * rhs
 */
func bigInt_Multiply(result *bigInt, lhs *bigInt, rhs *bigInt) {
	var large *bigInt
	var small *bigInt

	/* determine which operand has the smaller length */
	if lhs.length < rhs.length {
		small = lhs
		large = rhs
	} else {
		small = rhs
		large = lhs
	}

	/* set the maximum possible result length */
	maxResultLen := large.length + small.length

	/* clear the result data */
	for cur := uint32(0); cur != maxResultLen; cur++ {
		result.blocks[cur] = 0
	}

	/* perform standard long multiplication for each small block */
	resultStart := 0
	for smallCur := 0; smallCur != int(small.length); smallCur, resultStart = smallCur+1, resultStart+1 {
		/*
		 * if non-zero, multiply against all the large blocks and add into the
		 * result
		 */
		multiplier := small.blocks[smallCur]
		if multiplier != 0 {
			largeCur := 0
			resultCur := resultStart
			var carry uint64
			for {
				product := uint64(result.blocks[resultCur]) + uint64(large.blocks[largeCur])*uint64(multiplier) + carry
				carry = product >> 32
				result.blocks[resultCur] = uint32(product & bitmask_u64(32))
				largeCur++
				resultCur++
				if largeCur == int(large.length) {
					break
				}
			}

			result.blocks[resultCur] = uint32(carry & bitmask_u64(32))
		}
	}

	/* check if the terminating block has no set bits */
	if maxResultLen > 0 && result.blocks[maxResultLen-1] == 0 {
		result.length = maxResultLen - 1
	} else {
		result.length = maxResultLen
	}
}

/* result = lhs * rhs */
func bigInt_Multiply_int(result *bigInt, lhs *bigInt, rhs uint32) {
	/* perform long multiplication */
	var carry uint32
	resultCur := 0
	for pLhsCur := 0; pLhsCur != int(lhs.length); pLhsCur, resultCur = pLhsCur+1, resultCur+1 {
		product := uint64(lhs.blocks[pLhsCur])*uint64(rhs) + uint64(carry)
		result.blocks[resultCur] = uint32(product & bitmask_u64(32))
		carry = uint32(product >> 32)
	}

	/* if there is a remaining carry, grow the array */
	if carry != 0 {
		/* grow the array */
		result.blocks[resultCur] = carry
		result.length = lhs.length + 1
	} else {
		result.length = lhs.length
	}
}

/* result = in * 2 */
func bigInt_Multiply2(result *bigInt, in *bigInt) {
	/* shift all the blocks by one */
	var carry uint32

	resultCur := 0
	for pLhsCur := 0; pLhsCur != int(in.length); pLhsCur, resultCur = pLhsCur+1, resultCur+1 {
		cur := in.blocks[pLhsCur]
		result.blocks[resultCur] = (cur << 1) | carry
		carry = cur >> 31
	}

	if carry != 0 {
		/* grow the array */
		result.blocks[resultCur] = carry
		result.length = in.length + 1
	} else {
		result.length = in.length
	}
}

/* result = result * 2 */
func bigInt_Multiply2_inplace(result *bigInt) {
	/* shift all the blocks by one */
	var carry uint32

	for cur := 0; cur != int(result.length); cur++ {
		tmpcur := result.blocks[cur]
		result.blocks[cur] = (tmpcur << 1) | carry
		carry = tmpcur >> 31
	}

	if carry != 0 {
		/* grow the array */
		result.blocks[result.length] = carry
		result.length++
	}
}

/* result = result * 10 */
func bigInt_Multiply10(result *bigInt) {
	/* multiply all the blocks */
	var carry uint64

	for cur := 0; cur != int(result.length); cur++ {
		product := uint64(result.blocks[cur])*10 + carry
		result.blocks[cur] = uint32(product & bitmask_u64(32))
		carry = product >> 32
	}

	if carry != 0 {
		/* grow the array */
		result.blocks[result.length] = uint32(carry)
		result.length++
	}
}

/* result = 10^exponent */
func bigInt_Pow10(result *bigInt, exponent uint32, temp *bigInt) {
	/* use two temporary values to reduce large integer copy operations */
	curTemp := result
	pNextTemp := temp
	var smallExponent uint32
	var tableIdx uint32

	/*
	 * initialize the result by looking up a 32-bit power of 10 corresponding to
	 * the first 3 bits
	 */
	smallExponent = exponent & bitmask_u32(3)
	bigInt_Set_uint32(curTemp, g_PowerOf10_U32[smallExponent])

	/* remove the low bits that we used for the 32-bit lookup table */
	exponent >>= 3

	/* while there are remaining bits in the exponent to be processed */
	for exponent != 0 {
		/* if the current bit is set, multiply by this power of 10 */
		if exponent&1 != 0 {
			/* multiply into the next temporary */
			bigInt_Multiply(pNextTemp, curTemp, &g_PowerOf10_Big[tableIdx])

			/* swap to the next temporary */
			curTemp, pNextTemp = pNextTemp, curTemp
		}

		/* advance to the next bit */
		tableIdx++
		exponent >>= 1
	}

	/* output the result */
	if curTemp != result {
		bigInt_Copy(result, curTemp)
	}
}

/* in = in * 10^exponent */
func bigInt_MultiplyPow10(in *bigInt, exponent uint32, temp *bigInt) {
	/* use two temporary values to reduce large integer copy operations */
	var curTemp, pNextTemp *bigInt
	var smallExponent uint32
	var tableIdx uint32

	/*
	 * initialize the result by looking up a 32-bit power of 10 corresponding to
	 * the first 3 bits
	 */
	smallExponent = exponent & bitmask_u32(3)
	if smallExponent != 0 {
		bigInt_Multiply_int(temp, in, g_PowerOf10_U32[smallExponent])
		curTemp = temp
		pNextTemp = in
	} else {
		curTemp = in
		pNextTemp = temp
	}

	/* remove the low bits that we used for the 32-bit lookup table */
	exponent >>= 3

	/* while there are remaining bits in the exponent to be processed */
	for exponent != 0 {
		/* if the current bit is set, multiply by this power of 10 */
		if exponent&1 != 0 {
			/* multiply into the next temporary */
			bigInt_Multiply(pNextTemp, curTemp, &g_PowerOf10_Big[tableIdx])

			/* swap to the next temporary */
			curTemp, pNextTemp = pNextTemp, curTemp
		}

		/* advance to the next bit */
		tableIdx++
		exponent >>= 1
	}

	/* output the result */
	if curTemp != in {
		bigInt_Copy(in, curTemp)
	}
}

/* result = 2^exponent */
func bigInt_Pow2(result *bigInt, exponent uint32) {
	blockIdx := exponent / 32

	for i := uint32(0); i <= blockIdx; i++ {
		result.blocks[i] = 0
	}

	result.length = blockIdx + 1

	bitIdx := exponent % 32
	result.blocks[blockIdx] |= uint32(1) << bitIdx
}

/*
 * This function will divide two large numbers under the assumption that the
 * result is within the range [0,10) and the input numbers have been shifted
 * to satisfy:
 * - The highest block of the divisor is greater than or equal to 8 such that
 *   there is enough precision to make an accurate first guess at the quotient.
 * - The highest block of the divisor is less than the maximum value on an
 *   unsigned 32-bit integer such that we can safely increment without overflow.
 * - The dividend does not contain more blocks than the divisor such that we
 *   can estimate the quotient by dividing the equivalently placed high blocks.
 *
 * quotient  = floor(dividend / divisor)
 * remainder = dividend - quotient*divisor
 *
 * dividend is updated to be the remainder and the quotient is returned.
 */
func bigInt_DivideWithRemainder_MaxQuotient9(dividend *bigInt, divisor *bigInt) uint32 {
	/*
	 * If the dividend is smaller than the divisor, the quotient is zero and the
	 * divisor is already the remainder.
	 */
	length := divisor.length
	if dividend.length < divisor.length {
		return 0
	}

	divisorLen := length
	finalDivisorBlock := int(divisorLen) - 1
	finalDividendBlock := int(length) - 1

	/*
	 * Compute an estimated quotient based on the high block value. This will
	 * either match the actual quotient or undershoot by one.
	 */
	quotient := dividend.blocks[finalDividendBlock] / (divisor.blocks[finalDivisorBlock] + 1)

	/* Divide out the estimated quotient */
	if quotient != 0 {
		/* dividend = dividend - divisor*quotient */
		divisorCur := 0
		dividendCur := 0

		var borrow uint64
		var carry uint64
		for {
			product := uint64(divisor.blocks[divisorCur])*uint64(quotient) + carry
			carry = product >> 32

			difference := uint64(dividend.blocks[dividendCur]) - (product & bitmask_u64(32)) - borrow
			borrow = (difference >> 32) & 1

			dividend.blocks[dividendCur] = uint32(difference & bitmask_u64(32))

			divisorCur++
			dividendCur++
			if divisorCur > finalDivisorBlock {
				break
			}
		}

		/* remove all leading zero blocks from dividend */
		for length > 0 && dividend.blocks[length-1] == 0 {
			length--
		}

		dividend.length = length
	}

	/*
	 * If the dividend is still larger than the divisor, we overshot our
	 * estimate quotient. To correct, we increment the quotient and subtract one
	 * more divisor from the dividend.
	 */
	if bigInt_Compare(dividend, divisor) >= 0 {
		/* dividend = dividend - divisor */
		divisorCur := 0
		dividendCur := 0
		var borrow uint64

		quotient++

		for {
			difference := uint64(dividend.blocks[dividendCur]) - uint64(divisor.blocks[divisorCur]) - borrow
			borrow = (difference >> 32) & 1

			dividend.blocks[dividendCur] = uint32(difference & bitmask_u64(32))

			divisorCur++
			dividendCur++
			if divisorCur > finalDivisorBlock {
				break
			}
		}

		/* remove all leading zero blocks from dividend */
		for length > 0 && dividend.blocks[length-1] == 0 {
			length--
		}

		dividend.length = length
	}

	return quotient
}

/* result = result << shift */
func bigInt_ShiftLeft(result *bigInt, shift uint32) {
	shiftBlocks := shift / 32
	shiftBits := shift % 32

	/* process blocks high to low so that we can safely process in place */
	inLength := int32(result.length)

	/* check if the shift is block aligned */
	if shiftBits == 0 {
		/* copy blocks from high to low */
		for inCur, outCur := int(result.length), int(result.length)+int(shiftBlocks); inCur >= 0; inCur, outCur = inCur-1, outCur-1 {
			result.blocks[outCur] = result.blocks[inCur]
		}

		/* zero the remaining low blocks */
		for i := uint32(0); i < shiftBlocks; i++ {
			result.blocks[i] = 0
		}

		result.length += shiftBlocks
	} else {
		/* else we need to shift partial blocks */
		inBlockIdx := inLength - 1
		outBlockIdx := uint32(int32(shiftBlocks) + inLength)

		/* output the initial blocks */
		lowBitsShift := 32 - shiftBits
		var highBits uint32
		block := result.blocks[inBlockIdx]
		lowBits := block >> lowBitsShift

		/* set the length to hold the shifted blocks */
		result.length = outBlockIdx + 1

		for inBlockIdx > 0 {
			result.blocks[outBlockIdx] = highBits | lowBits
			highBits = block << shiftBits

			inBlockIdx--
			outBlockIdx--

			block = result.blocks[inBlockIdx]
			lowBits = block >> lowBitsShift
		}

		/* output the final blocks */
		result.blocks[outBlockIdx] = highBits | lowBits
		result.blocks[outBlockIdx-1] = block << shiftBits

		/* zero the remaining low blocks */
		for i := uint32(0); i < shiftBlocks; i++ {
			result.blocks[i] = 0
		}

		/* check if the terminating block has no set bits */
		if result.blocks[result.length-1] == 0 {
			result.length--
		}
	}
}
