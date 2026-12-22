// Go translation of zstd 1.6.0's lib/decompress/huf_decompress.c: huff0 huffman
// decoder, part of Finite State Entropy library
// (https://github.com/Cyan4973/FiniteStateEntropy).
//
// orochi: the C library picks at run time between a fast loop, which decodes the
// four streams together when each is long enough and the table log is 11, and a
// fallback. The fast loop accepts some corrupted streams that the fallback
// rejects, because it does not check that a stream ends exactly at its first
// bit. So both are here, with the conditions of C for a 64-bit little-endian
// system, on every system. In the fallback, C decodes the bulk of the four
// streams together too, only for speed; here it decodes one after the other.
//
// Copyright (c) Meta Platforms, Inc. and affiliates.
// All rights reserved.
//
// This source code is licensed under both the BSD-style license (found in the
// LICENSE file in the root directory of this source tree) and the GPLv2 (found
// in the COPYING file in the root directory of this source tree).
// You may select, at your option, one of the above-listed licenses.
//
// orochi selects the BSD-style license; it is the file LICENSE of this folder.

package zstd

import (
	"encoding/binary"
	"math/bits"
)

const HUF_DECODER_FAST_TABLELOG = 11

func HUF_initFastDStream(src []byte, ip int) uint64 {
	lastByte := src[ip+7]
	bitsConsumed := uint32(0)
	if lastByte != 0 {
		bitsConsumed = 8 - highbit32(uint32(lastByte))
	}
	return (readLE64(src, ip) | 1) << bitsConsumed
}

// HUF_DecompressFastArgs are the input/output arguments to the Huffman fast
// decoding loop.
//
// ip [in/out] - The input positions, must be updated to reflect what is consumed.
// op [in/out] - The output positions, must be updated to reflect what is written.
// bits [in/out] - The bitstream containers, must be updated to reflect the current state.
// iend [in] - The end of each input stream (its first byte). ip[i] may cross
// iend[i], but that indicates corruption.
//
// orochi: ip and iend are indices of src, whose start is C's ilowest, and op is
// an index of dst, whose end is C's oend.
type HUF_DecompressFastArgs struct {
	ip   [4]int
	op   [4]int
	bits [4]uint64
	iend [4]int
}

// HUF_DecompressFastArgs_init initializes args for the fast decoding loop. The
// result is false if the fallback implementation should be used.
func HUF_DecompressFastArgs_init(args *HUF_DecompressFastArgs, dst, src []byte, dtLog uint8) (bool, ErrorCode) {
	dstSize := len(dst)
	srcSize := len(src)
	if dstSize == 0 {
		return false, 0
	}

	// strict minimum : jump table + 1 byte per stream
	if srcSize < 10 {
		return false, Error_corruption_detected
	}

	// Must have at least 8 bytes per stream because we don't handle initializing
	// smaller bit containers. If table log is not correct at this point, fallback
	// to the old decoder.
	if dtLog != HUF_DECODER_FAST_TABLELOG {
		return false, 0
	}

	// Read the jump table.
	length1 := int(readLE16(src, 0))
	length2 := int(readLE16(src, 2))
	length3 := int(readLE16(src, 4))
	length4 := srcSize - (length1 + length2 + length3 + 6)
	args.iend[0] = 6 // jumpTable
	args.iend[1] = args.iend[0] + length1
	args.iend[2] = args.iend[1] + length2
	args.iend[3] = args.iend[2] + length3

	// HUF_initFastDStream() requires this, and this small of an input won't
	// benefit from the fast loop anyways.
	// orochi: a negative length4 is a very large number in C.
	if length1 < 8 || length2 < 8 || length3 < 8 || (length4 >= 0 && length4 < 8) {
		return false, 0
	}
	if length4 < 0 {
		return false, Error_corruption_detected // overflow
	}
	// ip[] contains the position that is currently loaded into bits[].
	args.ip[0] = args.iend[1] - 8
	args.ip[1] = args.iend[2] - 8
	args.ip[2] = args.iend[3] - 8
	args.ip[3] = srcSize - 8

	// op[] contains the output positions.
	segmentSize := (dstSize + 3) / 4
	args.op[0] = 0
	args.op[1] = segmentSize
	args.op[2] = 2 * segmentSize
	args.op[3] = 3 * segmentSize

	// No point to call the fast loop for tiny outputs.
	if args.op[3] >= dstSize {
		return false, 0
	}

	// bits[] is the bit container. It is read from the MSB down to the LSB. It is
	// shifted left as it is read, and zeros are shifted in. After the lowest valid
	// bit a 1 is set, so that CountTrailingZeros(bits[]) can be used to count how
	// many bits we've consumed.
	for i := range args.bits {
		args.bits[i] = HUF_initFastDStream(src, args.ip[i])
	}
	return true, 0
}

func HUF_initRemainingDStream(bit *BIT_DStream, args *HUF_DecompressFastArgs, src []byte, stream, segmentEnd int) ErrorCode {
	// Validate that we haven't overwritten.
	if args.op[stream] > segmentEnd {
		return Error_corruption_detected
	}
	// The MSB is the next bit to read, so ip[] may be up to 8 bytes before iend[]
	// when the stream is fully consumed. No loaded word may precede the input.
	if args.ip[stream] < 0 || args.iend[stream]-args.ip[stream] > 8 {
		return Error_corruption_detected
	}

	// Construct the BIT_DStream.
	bit.bitContainer = readLE64(src, args.ip[stream])
	bit.bitsConsumed = countTrailingZeros64(args.bits[stream])
	bit.buf = src
	bit.ptr = args.ip[stream]
	return 0
}

// ---- single-symbol decoding ----

// fillCells sets all cells to D.
func fillCells[T uint16 | uint32](cells []T, D T) {
	n := min(len(cells), 8)
	for i := range cells[:n] {
		cells[i] = D
	}
	for ; n < len(cells); n *= 2 {
		copy(cells[n:], cells[:n])
	}
}

// HUF_readDTableX1 returns the size of the table description at the start of src.
func HUF_readDTableX1(DTable *HUF_DTable, src []byte) (int, ErrorCode) {
	var rankVal [HUF_TABLELOG_MAX + 1]uint32
	var rankStart [16]uint32
	var symbols, huffWeight [HUF_SYMBOLVALUE_MAX + 1]byte

	nbSymbols, tableLog, iSize, code := HUF_readStats(huffWeight[:], &rankVal, src)
	if code != 0 {
		return 0, code
	}

	// Table header
	// orochi: HUF_rescaleStats adds scale to the weights and to their places in
	// rankVal. Here only the loop that fills the table adds it.
	scale := uint32(0)
	if tableLog < HUF_DECODER_FAST_TABLELOG {
		scale = HUF_DECODER_FAST_TABLELOG - tableLog
	}
	DTable.tableType = 0
	DTable.tableLog = uint8(tableLog + scale)

	// Compute symbols and rankStart given rankVal: rankVal already contains the
	// number of values of each weight. symbols contains the symbols ordered by
	// weight. First are the rankVal[0] weight 0 symbols, followed by the rankVal[1]
	// weight 1 symbols, and so on.
	nextRankStart := uint32(0)
	for n := uint32(0); n < tableLog+1; n++ {
		rankStart[n] = nextRankStart
		nextRankStart += rankVal[n]
	}
	for n, w := range huffWeight[:nbSymbols] {
		start := &rankStart[w&15]
		symbols[uint8(*start)] = byte(n)
		*start++
	}

	// fill DTable: all entries of each weight in order. That way length is a
	// constant for each iteration of the outer loop.
	symbol := rankVal[0]
	dt := DTable.x1[:]
	for w := uint32(1); w < tableLog+1; w++ {
		symbolCount := rankVal[w]
		length := 1 << ((w + scale) & 15) >> 1
		nbBits := uint16(tableLog + 1 - w)
		syms := symbols[symbol : symbol+symbolCount]
		switch length {
		case 1:
			cells := dt[:len(syms)]
			for i, c := range syms {
				cells[i] = uint16(c)<<8 | nbBits
			}
			dt = dt[len(syms):]
		case 2:
			for _, c := range syms {
				D, cells := uint16(c)<<8|nbBits, (*[2]uint16)(dt)
				cells[0], cells[1] = D, D
				dt = dt[2:]
			}
		case 4:
			for _, c := range syms {
				D, cells := uint16(c)<<8|nbBits, (*[4]uint16)(dt)
				cells[0], cells[1], cells[2], cells[3] = D, D, D, D
				dt = dt[4:]
			}
		case 8:
			for _, c := range syms {
				D, cells := uint16(c)<<8|nbBits, (*[8]uint16)(dt)
				cells[0], cells[1], cells[2], cells[3] = D, D, D, D
				cells[4], cells[5], cells[6], cells[7] = D, D, D, D
				dt = dt[8:]
			}
		default:
			for _, c := range syms {
				D, cells := uint16(c)<<8|nbBits, (*[16]uint16)(dt)
				cells[0], cells[1], cells[2], cells[3] = D, D, D, D
				cells[4], cells[5], cells[6], cells[7] = D, D, D, D
				cells[8], cells[9], cells[10], cells[11] = D, D, D, D
				cells[12], cells[13], cells[14], cells[15] = D, D, D, D
				for o := 16; o < length; o += 16 {
					*(*[16]uint16)(dt[o:]) = *cells
				}
				dt = dt[length:]
			}
		}
		symbol += symbolCount
	}
	return iSize, 0
}

// HUF_decodeStreamX1 fills p.
func HUF_decodeStreamX1(p []byte, bitD *BIT_DStream, dt *[1 << HUF_TABLELOG_MAX]uint16, dtLog uint8) {
	shift := (64 - uint(dtLog)) & 63
	buf := bitD.buf
	bitContainer, bitsConsumed, ptr := bitD.bitContainer, uint(bitD.bitsConsumed), bitD.ptr

	// up to 5 symbols at a time
	if dtLog <= 11 {
		for len(p) >= 5 && ptr >= bitContainerSize {
			ptr -= int(bitsConsumed >> 3)
			bitContainer = binary.LittleEndian.Uint64(buf[ptr:])
			b := bitContainer << (bitsConsumed & 7)
			D0 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
			b <<= D0 & 63
			D1 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
			b <<= D1 & 63
			D2 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
			b <<= D2 & 63
			D3 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
			b <<= D3 & 63
			D4 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
			q := (*[5]byte)(p)
			q[0], q[1], q[2], q[3], q[4] = byte(D0>>8), byte(D1>>8), byte(D2>>8), byte(D3>>8), byte(D4>>8)
			p = p[5:]
			bitsConsumed = bitsConsumed&7 + uint(D0&0xFF) + uint(D1&0xFF) + uint(D2&0xFF) + uint(D3&0xFF) + uint(D4&0xFF)
		}
	}
	for ptr > 0 {
		// BIT_reloadDStream: afterwards there are 57 bits or ptr is 0
		nbBytes := min(int(bitsConsumed>>3), ptr)
		ptr -= nbBytes
		bitsConsumed -= uint(nbBytes) * 8
		bitContainer = binary.LittleEndian.Uint64(buf[ptr:])
		if bitsConsumed > 7 || len(p) < 4 {
			break
		}
		b := bitContainer << (bitsConsumed & 63)
		D0 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
		b <<= D0 & 63
		D1 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
		b <<= D1 & 63
		D2 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
		b <<= D2 & 63
		D3 := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
		q := (*[4]byte)(p)
		q[0], q[1], q[2], q[3] = byte(D0>>8), byte(D1>>8), byte(D2>>8), byte(D3>>8)
		p = p[4:]
		bitsConsumed += uint(D0&0xFF) + uint(D1&0xFF) + uint(D2&0xFF) + uint(D3&0xFF)
	}

	// No more data to retrieve from the bitstream, no need to reload. A corrupted
	// stream may end before p is full: after the fast loop nothing looks for that,
	// so the bits which C takes then matter.
	for i := range p {
		D := dt[bitContainer<<(bitsConsumed&63)>>shift&(1<<HUF_TABLELOG_MAX-1)]
		bitsConsumed += uint(D & 0xFF)
		p[i] = byte(D >> 8)
	}
	bitD.bitContainer, bitD.bitsConsumed, bitD.ptr = bitContainer, uint32(bitsConsumed), ptr
}

func HUF_decompress1X1_usingDTable(dst, cSrc []byte, DTable *HUF_DTable) ErrorCode {
	var bitD BIT_DStream
	if code := BIT_initDStream(&bitD, cSrc); code != 0 {
		return code
	}
	HUF_decodeStreamX1(dst, &bitD, &DTable.x1, DTable.tableLog)
	if !BIT_endOfDStream(&bitD) {
		return Error_corruption_detected
	}
	return 0
}

// HUF_decompress4X_fallback is HUF_decompress4X1_usingDTable_internal_body and
// HUF_decompress4X2_usingDTable_internal_body.
func HUF_decompress4X_fallback(dst, cSrc []byte, DTable *HUF_DTable) ErrorCode {
	dstSize := len(dst)
	cSrcSize := len(cSrc)
	if cSrcSize < 10 {
		return Error_corruption_detected // strict minimum : jump table + 1 byte per stream
	}
	if dstSize < 6 {
		return Error_corruption_detected // stream 4-split doesn't work
	}
	length1 := int(readLE16(cSrc, 0))
	length2 := int(readLE16(cSrc, 2))
	length3 := int(readLE16(cSrc, 4))
	length4 := cSrcSize - (length1 + length2 + length3 + 6)
	segmentSize := (dstSize + 3) / 4
	if length4 < 0 {
		return Error_corruption_detected // overflow
	}
	if 3*segmentSize > dstSize {
		return Error_corruption_detected // overflow
	}
	lengths := [4]int{length1, length2, length3, length4}
	var bitD [4]BIT_DStream
	ip := 6 // jumpTable
	for i, length := range lengths {
		if code := BIT_initDStream(&bitD[i], cSrc[ip:ip+length]); code != 0 {
			return code
		}
		ip += length
	}
	for i := range bitD {
		segment := dst[i*segmentSize:]
		if i < 3 {
			segment = segment[:segmentSize]
		}
		if DTable.tableType == 0 {
			HUF_decodeStreamX1(segment, &bitD[i], &DTable.x1, DTable.tableLog)
		} else {
			HUF_decodeStreamX2(segment, &bitD[i], &DTable.x2, DTable.tableLog)
		}
		if !BIT_endOfDStream(&bitD[i]) {
			return Error_corruption_detected
		}
	}
	return 0
}

// HUF_decompress4X1_fast_loop is HUF_decompress4X1_usingDTable_internal_fast_c_loop.
func HUF_decompress4X1_fast_loop(args *HUF_DecompressFastArgs, dst, src []byte, dtable *[1 << HUF_TABLELOG_MAX]uint16) {
	bits0, bits1, bits2, bits3 := args.bits[0], args.bits[1], args.bits[2], args.bits[3]
	ip0, ip1, ip2, ip3 := args.ip[0], args.ip[1], args.ip[2], args.ip[3]
	op0, op1, op2, op3 := args.op[0], args.op[1], args.op[2], args.op[3]

	for {
		// Each iteration produces 5 output symbols per stream
		oiters := (len(dst) - op3) / 5
		// Each iteration consumes up to 11 bits * 5 = 55 bits < 7 bytes per stream.
		iiters := ip0 / 7
		// We can safely run iters iterations before running bounds checks
		symbols := min(oiters, iiters) * 5

		// Exit fast decoding loop once we reach the end.
		if symbols == 0 {
			break
		}

		// Exit the decoding loop if any input pointer has crossed the previous one.
		// This indicates corruption, and a precondition to our loop is that
		// ip[i] >= ip[0].
		if ip1 < ip0 || ip2 < ip1 || ip3 < ip2 {
			break
		}

		dst0 := dst[op0 : op0+symbols]
		dst1 := dst[op1 : op1+symbols]
		dst2 := dst[op2 : op2+symbols]
		dst3 := dst[op3 : op3+symbols]
		dst1 = dst1[:len(dst0)]
		dst2 = dst2[:len(dst0)]
		dst3 = dst3[:len(dst0)]
		for k := 0; k <= len(dst0)-5; k += 5 {
			// Decode 5 symbols in each of the 4 streams
			e0 := dtable[bits0>>53]
			e1 := dtable[bits1>>53]
			e2 := dtable[bits2>>53]
			e3 := dtable[bits3>>53]
			bits0 <<= e0 & 0x3F
			bits1 <<= e1 & 0x3F
			bits2 <<= e2 & 0x3F
			bits3 <<= e3 & 0x3F
			dst0[k] = byte(e0 >> 8)
			dst1[k] = byte(e1 >> 8)
			dst2[k] = byte(e2 >> 8)
			dst3[k] = byte(e3 >> 8)

			e0 = dtable[bits0>>53]
			e1 = dtable[bits1>>53]
			e2 = dtable[bits2>>53]
			e3 = dtable[bits3>>53]
			bits0 <<= e0 & 0x3F
			bits1 <<= e1 & 0x3F
			bits2 <<= e2 & 0x3F
			bits3 <<= e3 & 0x3F
			dst0[k+1] = byte(e0 >> 8)
			dst1[k+1] = byte(e1 >> 8)
			dst2[k+1] = byte(e2 >> 8)
			dst3[k+1] = byte(e3 >> 8)

			e0 = dtable[bits0>>53]
			e1 = dtable[bits1>>53]
			e2 = dtable[bits2>>53]
			e3 = dtable[bits3>>53]
			bits0 <<= e0 & 0x3F
			bits1 <<= e1 & 0x3F
			bits2 <<= e2 & 0x3F
			bits3 <<= e3 & 0x3F
			dst0[k+2] = byte(e0 >> 8)
			dst1[k+2] = byte(e1 >> 8)
			dst2[k+2] = byte(e2 >> 8)
			dst3[k+2] = byte(e3 >> 8)

			e0 = dtable[bits0>>53]
			e1 = dtable[bits1>>53]
			e2 = dtable[bits2>>53]
			e3 = dtable[bits3>>53]
			bits0 <<= e0 & 0x3F
			bits1 <<= e1 & 0x3F
			bits2 <<= e2 & 0x3F
			bits3 <<= e3 & 0x3F
			dst0[k+3] = byte(e0 >> 8)
			dst1[k+3] = byte(e1 >> 8)
			dst2[k+3] = byte(e2 >> 8)
			dst3[k+3] = byte(e3 >> 8)

			e0 = dtable[bits0>>53]
			e1 = dtable[bits1>>53]
			e2 = dtable[bits2>>53]
			e3 = dtable[bits3>>53]
			bits0 <<= e0 & 0x3F
			bits1 <<= e1 & 0x3F
			bits2 <<= e2 & 0x3F
			bits3 <<= e3 & 0x3F
			dst0[k+4] = byte(e0 >> 8)
			dst1[k+4] = byte(e1 >> 8)
			dst2[k+4] = byte(e2 >> 8)
			dst3[k+4] = byte(e3 >> 8)

			// Reload each of the 4 the bitstreams
			ctz := bits.TrailingZeros64(bits0)
			ip0 -= ctz >> 3
			bits0 = (binary.LittleEndian.Uint64(src[ip0:]) | 1) << (ctz & 7)
			ctz = bits.TrailingZeros64(bits1)
			ip1 -= ctz >> 3
			bits1 = (binary.LittleEndian.Uint64(src[ip1:]) | 1) << (ctz & 7)
			ctz = bits.TrailingZeros64(bits2)
			ip2 -= ctz >> 3
			bits2 = (binary.LittleEndian.Uint64(src[ip2:]) | 1) << (ctz & 7)
			ctz = bits.TrailingZeros64(bits3)
			ip3 -= ctz >> 3
			bits3 = (binary.LittleEndian.Uint64(src[ip3:]) | 1) << (ctz & 7)
		}
		op0 += symbols
		op1 += symbols
		op2 += symbols
		op3 += symbols
	}

	// Save the final values of each of the state variables back to args.
	args.bits = [4]uint64{bits0, bits1, bits2, bits3}
	args.ip = [4]int{ip0, ip1, ip2, ip3}
	args.op = [4]int{op0, op1, op2, op3}
}

// HUF_decompress4X_fast is HUF_decompress4X1_usingDTable_internal_fast and
// HUF_decompress4X2_usingDTable_internal_fast. The result is false if the
// fallback implementation should be used.
func HUF_decompress4X_fast(dst, cSrc []byte, DTable *HUF_DTable) (bool, ErrorCode) {
	var args HUF_DecompressFastArgs
	if ok, code := HUF_DecompressFastArgs_init(&args, dst, cSrc, DTable.tableLog); !ok {
		return false, code
	}
	if DTable.tableType == 0 {
		HUF_decompress4X1_fast_loop(&args, dst, cSrc, &DTable.x1)
	} else {
		HUF_decompress4X2_fast_loop(&args, dst, cSrc, &DTable.x2)
	}

	// finish bit streams one by one.
	segmentSize := (len(dst) + 3) / 4
	segmentEnd := 0
	for i := range 4 {
		segmentEnd = min(segmentEnd+segmentSize, len(dst))
		var bit BIT_DStream
		if code := HUF_initRemainingDStream(&bit, &args, cSrc, i, segmentEnd); code != 0 {
			return true, code
		}
		// orochi: C checks that the expected length was produced, which these
		// functions always do.
		if DTable.tableType == 0 {
			HUF_decodeStreamX1(dst[args.op[i]:segmentEnd], &bit, &DTable.x1, HUF_DECODER_FAST_TABLELOG)
		} else {
			HUF_decodeStreamX2(dst[args.op[i]:segmentEnd], &bit, &DTable.x2, HUF_DECODER_FAST_TABLELOG)
		}
	}
	return true, 0
}

// ---- double-symbols decoding ----

// HUF_buildDEltX2U32 constructs a HUF_DEltX2 in a U32.
func HUF_buildDEltX2U32(symbol, nbBits, baseSeq uint32, level int) uint32 {
	seq := symbol
	if level != 1 {
		seq = baseSeq + symbol<<8
	}
	return seq + nbBits<<16 + uint32(level)<<24
}

// HUF_fillDTableX2ForWeight fills the start of DTableRank with symbols, which are
// each nbBits long.
func HUF_fillDTableX2ForWeight(DTableRank []uint32, symbols []byte, nbBits, tableLog, baseSeq uint32, level int) {
	length := 1 << ((tableLog - nbBits) & 0x1F)
	switch length {
	case 1:
		DTableRank = DTableRank[:len(symbols)]
		for i, symbol := range symbols {
			DTableRank[i] = HUF_buildDEltX2U32(uint32(symbol), nbBits, baseSeq, level)
		}
	default:
		for _, symbol := range symbols {
			DElt := HUF_buildDEltX2U32(uint32(symbol), nbBits, baseSeq, level)
			fillCells(DTableRank[:length], DElt)
			DTableRank = DTableRank[length:]
		}
	}
}

type HUF_rankValCol [HUF_TABLELOG_MAX + 1]uint32

func HUF_fillDTableX2Level2(DTable []uint32, targetLog, consumedBits uint32, rankVal *HUF_rankValCol, minWeight, maxWeight1 int,
	sortedSymbols []byte, rankStart *[HUF_TABLELOG_MAX + 3]uint32, nbBitsBaseline, baseSeq uint32) {
	// Fill skipped values (all positions up to rankVal[minWeight]). These are
	// positions only get a single symbol because the combined weight is too large.
	if minWeight > 1 {
		DElt := HUF_buildDEltX2U32(baseSeq, consumedBits, 0, 1)
		fillCells(DTable[:rankVal[minWeight]], DElt)
	}

	// Fill each of the second level symbols by weight.
	for w := minWeight; w < maxWeight1; w++ {
		nbBits := nbBitsBaseline - uint32(w)
		totalBits := nbBits + consumedBits
		HUF_fillDTableX2ForWeight(DTable[rankVal[w]:], sortedSymbols[rankStart[w]:rankStart[w+1]], totalBits, targetLog, baseSeq, 2)
	}
}

func HUF_fillDTableX2(DTable []uint32, targetLog uint32, sortedList []byte, rankStart *[HUF_TABLELOG_MAX + 3]uint32,
	rankValOrigin *[HUF_TABLELOG_MAX]HUF_rankValCol, maxWeight, nbBitsBaseline uint32) {
	rankVal := &rankValOrigin[0]
	scaleLog := int(nbBitsBaseline) - int(targetLog) // note : targetLog >= srcLog, hence scaleLog <= 1
	minBits := nbBitsBaseline - maxWeight
	wEnd := int(maxWeight) + 1

	// Fill DTable in order of weight.
	for w := 1; w < wEnd; w++ {
		symbols := sortedList[rankStart[w]:rankStart[w+1]]
		nbBits := nbBitsBaseline - uint32(w)

		if targetLog-nbBits >= minBits {
			// Enough room for a second symbol.
			start := int(rankVal[w])
			length := 1 << ((targetLog - nbBits) & 0x1F)
			minWeight := max(int(nbBits)+scaleLog, 1)
			// Fill the DTable for every symbol of weight w. These symbols get at
			// least 1 second symbol.
			for _, symbol := range symbols {
				HUF_fillDTableX2Level2(DTable[start:start+length], targetLog, nbBits, &rankValOrigin[nbBits], minWeight, wEnd,
					sortedList, rankStart, nbBitsBaseline, uint32(symbol))
				start += length
			}
		} else {
			// Only a single symbol.
			HUF_fillDTableX2ForWeight(DTable[rankVal[w]:], symbols, nbBits, targetLog, 0, 1)
		}
	}
}

// HUF_readDTableX2 returns the size of the table description at the start of src.
func HUF_readDTableX2(DTable *HUF_DTable, src []byte) (int, ErrorCode) {
	var rankVal [HUF_TABLELOG_MAX]HUF_rankValCol
	var rankStats [HUF_TABLELOG_MAX + 1]uint32
	var rankStart0 [HUF_TABLELOG_MAX + 3]uint32
	var sortedSymbol, weightList [HUF_SYMBOLVALUE_MAX + 1]byte
	rankStart := rankStart0[1:]

	nbSymbols, tableLog, iSize, code := HUF_readStats(weightList[:], &rankStats, src)
	if code != 0 {
		return 0, code
	}

	maxTableLog := uint32(HUF_TABLELOG_MAX)
	if tableLog <= HUF_DECODER_FAST_TABLELOG {
		maxTableLog = HUF_DECODER_FAST_TABLELOG
	}

	// find maxWeight
	maxW := tableLog
	for rankStats[maxW] == 0 { // necessarily finds a solution before 0
		maxW--
	}

	// Get start index of each weight
	nextRankStart := uint32(0)
	for w := uint32(1); w < maxW+1; w++ {
		rankStart[w] = nextRankStart
		nextRankStart += rankStats[w]
	}
	rankStart[0] = nextRankStart // put all 0w symbols at the end of sorted list
	rankStart[maxW+1] = nextRankStart

	// sort symbols by weight
	for s, w := range weightList[:nbSymbols] {
		sortedSymbol[uint8(rankStart[w])] = byte(s)
		rankStart[w]++
	}
	rankStart[0] = 0 // forget 0w symbols; this is beginning of weight(1)

	// Build rankVal
	rankVal0 := &rankVal[0]
	rescale := int(maxTableLog-tableLog) - 1 // tableLog <= maxTableLog
	nextRankVal := uint32(0)
	for w := 1; w < int(maxW)+1; w++ {
		rankVal0[w] = nextRankVal
		nextRankVal += rankStats[w] << (w + rescale)
	}
	minBits := tableLog + 1 - maxW
	for consumed := minBits; consumed < maxTableLog-minBits+1; consumed++ {
		rankValPtr := &rankVal[consumed]
		for w := uint32(1); w < maxW+1; w++ {
			rankValPtr[w] = rankVal0[w] >> consumed
		}
	}

	HUF_fillDTableX2(DTable.x2[:], maxTableLog, sortedSymbol[:], &rankStart0, &rankVal, maxW, tableLog+1)

	DTable.tableLog = uint8(maxTableLog)
	DTable.tableType = 1
	return iSize, 0
}

func HUF_decodeSymbolX2(p []byte, bitD *BIT_DStream, dt *[1 << HUF_TABLELOG_MAX]uint32, dtLog uint8) int {
	DElt := dt[BIT_lookBitsFast(bitD, uint32(dtLog))&(1<<HUF_TABLELOG_MAX-1)]
	binary.LittleEndian.PutUint16(p, uint16(DElt))
	bitD.bitsConsumed += DElt >> 16 & 0xFF
	return int(DElt >> 24)
}

func HUF_decodeLastSymbolX2(p []byte, bitD *BIT_DStream, dt *[1 << HUF_TABLELOG_MAX]uint32, dtLog uint8) {
	DElt := dt[BIT_lookBitsFast(bitD, uint32(dtLog))&(1<<HUF_TABLELOG_MAX-1)]
	p[0] = byte(DElt)
	nbBits := DElt >> 16 & 0xFF
	if DElt>>24 == 1 {
		bitD.bitsConsumed += nbBits
	} else if bitD.bitsConsumed < 64 {
		// ugly hack; works only because it's the last symbol. Note : can't easily
		// extract nbBits from just this symbol
		bitD.bitsConsumed = min(bitD.bitsConsumed+nbBits, 64)
	}
}

// HUF_decodeStreamX2 fills p. When the bitstream has not enough bits, the rest of
// p has no meaning.
func HUF_decodeStreamX2(p []byte, bitD *BIT_DStream, dt *[1 << HUF_TABLELOG_MAX]uint32, dtLog uint8) {
	// up to 8 symbols at a time
	if len(p) >= bitContainerSize {
		if dtLog <= 11 {
			// up to 10 symbols at a time
			for BIT_reloadDStream(bitD) == BIT_DStream_unfinished && len(p) >= 10 {
				bitsConsumed := bitD.bitsConsumed & 63
				b := bitD.bitContainer << bitsConsumed
				shift := (64 - uint(dtLog)) & 63
				n := 0
				for range 5 {
					DElt := dt[b>>shift&(1<<HUF_TABLELOG_MAX-1)]
					binary.LittleEndian.PutUint16(p[n:], uint16(DElt))
					b <<= DElt >> 16 & 63
					bitsConsumed += DElt >> 16 & 0xFF
					n += int(DElt >> 24)
				}
				bitD.bitsConsumed = bitsConsumed
				p = p[n:]
			}
		} else {
			// up to 8 symbols at a time
			for BIT_reloadDStream(bitD) == BIT_DStream_unfinished && len(p) >= 8 {
				p = p[HUF_decodeSymbolX2(p, bitD, dt, dtLog):]
				p = p[HUF_decodeSymbolX2(p, bitD, dt, dtLog):]
				p = p[HUF_decodeSymbolX2(p, bitD, dt, dtLog):]
				p = p[HUF_decodeSymbolX2(p, bitD, dt, dtLog):]
			}
		}
	} else {
		BIT_reloadDStream(bitD)
	}

	// closer to end : up to 2 symbols at a time
	if len(p) >= 2 {
		for BIT_reloadDStream(bitD) == BIT_DStream_unfinished && len(p) >= 2 {
			p = p[HUF_decodeSymbolX2(p, bitD, dt, dtLog):]
		}
		for len(p) >= 2 {
			p = p[HUF_decodeSymbolX2(p, bitD, dt, dtLog):] // no need to reload : reached the end of DStream
		}
	}

	if len(p) > 0 {
		HUF_decodeLastSymbolX2(p, bitD, dt, dtLog)
	}
}

func HUF_decompress1X2_usingDTable(dst, cSrc []byte, DTable *HUF_DTable) ErrorCode {
	var bitD BIT_DStream
	if code := BIT_initDStream(&bitD, cSrc); code != 0 {
		return code
	}
	HUF_decodeStreamX2(dst, &bitD, &DTable.x2, DTable.tableLog)
	if !BIT_endOfDStream(&bitD) {
		return Error_corruption_detected
	}
	return 0
}

// HUF_decompress4X2_fast_loop is HUF_decompress4X2_usingDTable_internal_fast_c_loop.
func HUF_decompress4X2_fast_loop(args *HUF_DecompressFastArgs, dst, src []byte, dtable *[1 << HUF_TABLELOG_MAX]uint32) {
	bits0, bits1, bits2, bits3 := args.bits[0], args.bits[1], args.bits[2], args.bits[3]
	ip0, ip1, ip2, ip3 := args.ip[0], args.ip[1], args.ip[2], args.ip[3]
	op0, op1, op2, op3 := args.op[0], args.op[1], args.op[2], args.op[3]
	oend0, oend1, oend2, oend3 := op1, op2, op3, len(dst)

	for {
		// Each loop does 5 table lookups for each of the 4 streams. Each table lookup
		// consumes up to 11 bits of input, and produces up to 2 bytes of output.

		// We can consume up to 7 bytes of input per iteration per stream. We also
		// know that each input pointer is >= ip[0]. So we can run iters loops before
		// running out of input.
		iters := ip0 / 7
		// Each iteration can produce up to 10 bytes of output per stream. Each output
		// stream my advance at different rates. So take the minimum number of safe
		// iterations among all the output streams.
		iters = min(iters, (oend0-op0)/10, (oend1-op1)/10, (oend2-op2)/10, (oend3-op3)/10)

		// Each iteration produces at least 5 output symbols. So until op[3] crosses
		// olimit, we know we haven't executed iters iterations yet.
		olimit := op3 + iters*5

		// Exit the fast decoding loop once we reach the end.
		if op3 == olimit {
			break
		}

		// Exit the decoding loop if any input pointer has crossed the previous one.
		// This indicates corruption, and a precondition to our loop is that
		// ip[i] >= ip[0].
		if ip1 < ip0 || ip2 < ip1 || ip3 < ip2 {
			break
		}

		for {
			// Decode 5 symbols from each of the 4 streams.
			for range 5 {
				e0 := dtable[bits0>>53]
				e1 := dtable[bits1>>53]
				e2 := dtable[bits2>>53]
				e3 := dtable[bits3>>53]
				binary.LittleEndian.PutUint16(dst[op0:], uint16(e0))
				binary.LittleEndian.PutUint16(dst[op1:], uint16(e1))
				binary.LittleEndian.PutUint16(dst[op2:], uint16(e2))
				binary.LittleEndian.PutUint16(dst[op3:], uint16(e3))
				bits0 <<= e0 >> 16 & 0x3F
				bits1 <<= e1 >> 16 & 0x3F
				bits2 <<= e2 >> 16 & 0x3F
				bits3 <<= e3 >> 16 & 0x3F
				op0 += int(e0 >> 24)
				op1 += int(e1 >> 24)
				op2 += int(e2 >> 24)
				op3 += int(e3 >> 24)
			}

			// Reload each of the 4 the bitstreams
			ctz := bits.TrailingZeros64(bits0)
			ip0 -= ctz >> 3
			bits0 = (binary.LittleEndian.Uint64(src[ip0:]) | 1) << (ctz & 7)
			ctz = bits.TrailingZeros64(bits1)
			ip1 -= ctz >> 3
			bits1 = (binary.LittleEndian.Uint64(src[ip1:]) | 1) << (ctz & 7)
			ctz = bits.TrailingZeros64(bits2)
			ip2 -= ctz >> 3
			bits2 = (binary.LittleEndian.Uint64(src[ip2:]) | 1) << (ctz & 7)
			ctz = bits.TrailingZeros64(bits3)
			ip3 -= ctz >> 3
			bits3 = (binary.LittleEndian.Uint64(src[ip3:]) | 1) << (ctz & 7)
			if op3 >= olimit {
				break
			}
		}
	}

	// Save the final values of each of the state variables back to args.
	args.bits = [4]uint64{bits0, bits1, bits2, bits3}
	args.ip = [4]int{ip0, ip1, ip2, ip3}
	args.op = [4]int{op0, op1, op2, op3}
}

// ---- Universal decompression selectors ----

type algo_time struct {
	tableTime     uint32
	decode256Time uint32
}

var algoTime = [16] /* Quantization */ [2] /* single, double */ algo_time{
	{{0, 0}, {1, 1}},           // Q==0 : impossible
	{{0, 0}, {1, 1}},           // Q==1 : impossible
	{{150, 216}, {381, 119}},   // Q == 2 : 12-18%
	{{170, 205}, {514, 112}},   // Q == 3 : 18-25%
	{{177, 199}, {539, 110}},   // Q == 4 : 25-32%
	{{197, 194}, {644, 107}},   // Q == 5 : 32-38%
	{{221, 192}, {735, 107}},   // Q == 6 : 38-44%
	{{256, 189}, {881, 106}},   // Q == 7 : 44-50%
	{{359, 188}, {1167, 109}},  // Q == 8 : 50-56%
	{{582, 187}, {1570, 114}},  // Q == 9 : 56-62%
	{{688, 187}, {1712, 122}},  // Q ==10 : 62-69%
	{{825, 186}, {1965, 136}},  // Q ==11 : 69-75%
	{{976, 185}, {2131, 150}},  // Q ==12 : 75-81%
	{{1180, 186}, {2070, 175}}, // Q ==13 : 81-87%
	{{1377, 185}, {1731, 202}}, // Q ==14 : 87-93%
	{{1412, 185}, {1695, 202}}, // Q ==15 : 93-99%
}

// HUF_selectDecoder tells which decoder is likely to decode faster, based on a
// set of pre-computed metrics: false for X1, true for X2.
// Assumption : 0 < dstSize <= 128 KB
func HUF_selectDecoder(dstSize, cSrcSize int) bool {
	// decoder timing evaluation
	Q := 15
	if cSrcSize < dstSize {
		Q = cSrcSize * 16 / dstSize
	}
	D256 := uint32(dstSize >> 8)
	DTime0 := algoTime[Q][0].tableTime + algoTime[Q][0].decode256Time*D256
	DTime1 := algoTime[Q][1].tableTime + algoTime[Q][1].decode256Time*D256
	DTime1 += DTime1 >> 5 // small advantage to algorithm using less memory, to reduce cache eviction
	return DTime1 < DTime0
}

func HUF_decompress1X_usingDTable(dst, cSrc []byte, DTable *HUF_DTable) ErrorCode {
	if DTable.tableType != 0 {
		return HUF_decompress1X2_usingDTable(dst, cSrc, DTable)
	}
	return HUF_decompress1X1_usingDTable(dst, cSrc, DTable)
}

// HUF_decompress1X1_DCtx reads the table at the start of cSrc into DTable, then
// decodes one stream.
func HUF_decompress1X1_DCtx(DTable *HUF_DTable, dst, cSrc []byte) ErrorCode {
	hSize, code := HUF_readDTableX1(DTable, cSrc)
	if code != 0 {
		return code
	}
	if hSize >= len(cSrc) {
		return Error_srcSize_wrong
	}
	return HUF_decompress1X1_usingDTable(dst, cSrc[hSize:], DTable)
}

func HUF_decompress4X_usingDTable(dst, cSrc []byte, DTable *HUF_DTable) ErrorCode {
	if done, code := HUF_decompress4X_fast(dst, cSrc, DTable); done || code != 0 {
		return code
	}
	return HUF_decompress4X_fallback(dst, cSrc, DTable)
}

// HUF_decompress4X_hufOnly reads the table at the start of cSrc into DTable, then
// decodes four streams.
func HUF_decompress4X_hufOnly(DTable *HUF_DTable, dst, cSrc []byte) ErrorCode {
	// validation checks
	if len(dst) == 0 {
		return Error_dstSize_tooSmall
	}
	if len(cSrc) == 0 {
		return Error_corruption_detected
	}
	var hSize int
	var code ErrorCode
	if HUF_selectDecoder(len(dst), len(cSrc)) {
		hSize, code = HUF_readDTableX2(DTable, cSrc)
	} else {
		hSize, code = HUF_readDTableX1(DTable, cSrc)
	}
	if code != 0 {
		return code
	}
	if hSize >= len(cSrc) {
		return Error_srcSize_wrong
	}
	return HUF_decompress4X_usingDTable(dst, cSrc[hSize:], DTable)
}
