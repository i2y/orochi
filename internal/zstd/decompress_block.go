// Go translation of zstd 1.6.0's lib/decompress/zstd_decompress_block.c and the
// tables of zstd_decompress_internal.h: the decompression of one compressed block.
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
	"sync"
)

var LL_base = [MaxLL + 1]uint32{
	0, 1, 2, 3, 4, 5, 6, 7,
	8, 9, 10, 11, 12, 13, 14, 15,
	16, 18, 20, 22, 24, 28, 32, 40,
	48, 64, 0x80, 0x100, 0x200, 0x400, 0x800, 0x1000,
	0x2000, 0x4000, 0x8000, 0x10000,
}

var OF_base = [MaxOff + 1]uint32{
	0, 1, 1, 5, 0xD, 0x1D, 0x3D, 0x7D,
	0xFD, 0x1FD, 0x3FD, 0x7FD, 0xFFD, 0x1FFD, 0x3FFD, 0x7FFD,
	0xFFFD, 0x1FFFD, 0x3FFFD, 0x7FFFD, 0xFFFFD, 0x1FFFFD, 0x3FFFFD, 0x7FFFFD,
	0xFFFFFD, 0x1FFFFFD, 0x3FFFFFD, 0x7FFFFFD, 0xFFFFFFD, 0x1FFFFFFD, 0x3FFFFFFD, 0x7FFFFFFD,
}

var OF_bits = [MaxOff + 1]uint8{
	0, 1, 2, 3, 4, 5, 6, 7,
	8, 9, 10, 11, 12, 13, 14, 15,
	16, 17, 18, 19, 20, 21, 22, 23,
	24, 25, 26, 27, 28, 29, 30, 31,
}

var ML_base = [MaxML + 1]uint32{
	3, 4, 5, 6, 7, 8, 9, 10,
	11, 12, 13, 14, 15, 16, 17, 18,
	19, 20, 21, 22, 23, 24, 25, 26,
	27, 28, 29, 30, 31, 32, 33, 34,
	35, 37, 39, 41, 43, 47, 51, 59,
	67, 83, 99, 0x83, 0x103, 0x203, 0x403, 0x803,
	0x1003, 0x2003, 0x4003, 0x8003, 0x10003,
}

// seqSymbol is ZSTD_seqSymbol, read as a little-endian number: nextState (16
// bits), nbAdditionalBits (8), nbBits (8), baseValue (32).
type seqSymbol uint64

func (d seqSymbol) nextState() uint64        { return uint64(d & 0xFFFF) }
func (d seqSymbol) nbAdditionalBits() uint32 { return uint32(d>>16) & 0xFF }
func (d seqSymbol) nbBits() uint32           { return uint32(d>>24) & 0xFF }
func (d seqSymbol) baseValue() uint64        { return uint64(d >> 32) }

func makeSeqSymbol(nextState uint16, nbAdditionalBits, nbBits uint8, baseValue uint32) seqSymbol {
	return seqSymbol(nextState) | seqSymbol(nbAdditionalBits)<<16 | seqSymbol(nbBits)<<24 | seqSymbol(baseValue)<<32
}

// seqTable is a table of ZSTD_seqSymbol with its header. orochi: the header's
// fastMode is not here, as nothing reads it.
type seqTable struct {
	tableLog uint32
	cells    [1 << MaxFSELog]seqSymbol
}

// entropyDTables is ZSTD_entropyDTables_t without its workspace.
type entropyDTables struct {
	LLTable  seqTable
	OFTable  seqTable
	MLTable  seqTable
	hufTable HUF_DTable
	rep      [REP_NUM]uint32
}

// The tables of the default distributions, which C has as data.
var LL_defaultDTable, OF_defaultDTable, ML_defaultDTable seqTable

var initDefaultDTables = sync.OnceFunc(func() {
	buildFSETable(&LL_defaultDTable, LL_defaultNorm[:], LL_base[:], LL_bits[:], LL_defaultNormLog)
	buildFSETable(&OF_defaultDTable, OF_defaultNorm[:], OF_base[:], OF_bits[:], OF_defaultNormLog)
	buildFSETable(&ML_defaultDTable, ML_defaultNorm[:], ML_base[:], ML_bits[:], ML_defaultNormLog)
})

// LITBUFFEREXTRASIZE is ZSTD_LITBUFFEREXTRASIZE.
//
// orochi: C stores the literals of a block after the block's place in dst, in a
// buffer of this size, or partly in both, and what it can store where decides
// which error a corrupted block gets. Here they are always in DCtx.litBuffer or
// in src; litLocation remembers what C would have done, for sequencesError.
const LITBUFFEREXTRASIZE = 1 << 16

type litLocation uint8

const (
	lit_not_in_dst litLocation = iota // Stored entirely within litExtraBuffer
	lit_in_dst                        // Stored entirely within dst (in memory after current output write)
	lit_split                         // Split between litExtraBuffer and dst
)

func (dctx *DCtx) blockSizeMax() int { return int(dctx.fParams.BlockSizeMax) }

// getcBlockSize provides the size of the compressed block from its header at the
// start of src.
func getcBlockSize(src []byte, bpPtr *blockProperties) (int, ErrorCode) {
	if len(src) < blockHeaderSize {
		return 0, Error_srcSize_wrong
	}
	cBlockHeader := readLE24(src, 0)
	cSize := cBlockHeader >> 3
	bpPtr.lastBlock = cBlockHeader&1 != 0
	bpPtr.blockType = blockType(cBlockHeader >> 1 & 3)
	bpPtr.origSize = cSize // only useful for RLE
	if bpPtr.blockType == bt_rle {
		return 1, 0
	}
	if bpPtr.blockType == bt_reserved {
		return 0, Error_corruption_detected
	}
	return int(cSize), 0
}

// allocateLiteralsBuffer returns a buffer for the literals, which has
// WILDCOPY_OVERLENGTH more bytes than litSize.
func (dctx *DCtx) allocateLiteralsBuffer(dstCapacity, litSize int, streaming bool) []byte {
	if !streaming && dstCapacity > dctx.blockSizeMax()+WILDCOPY_OVERLENGTH+litSize+WILDCOPY_OVERLENGTH {
		dctx.litBufferLocation = lit_in_dst
	} else if litSize <= LITBUFFEREXTRASIZE {
		dctx.litBufferLocation = lit_not_in_dst
	} else {
		dctx.litBufferLocation = lit_split
	}
	if need := litSize + WILDCOPY_OVERLENGTH; len(dctx.litBuffer) < need {
		dctx.litBuffer = make([]byte, min(max(need, 2*len(dctx.litBuffer), 1<<10), BLOCKSIZE_MAX+WILDCOPY_OVERLENGTH))
	}
	clear(dctx.litBuffer[litSize : litSize+WILDCOPY_OVERLENGTH]) // ZSTD_zeroLiteralsBufferPadding
	return dctx.litBuffer[:litSize+WILDCOPY_OVERLENGTH]
}

// decodeLiteralsBlock returns the number of bytes read from src.
func (dctx *DCtx) decodeLiteralsBlock(src []byte, dstCapacity int, streaming bool) (int, ErrorCode) {
	srcSize := len(src)
	if srcSize < MIN_CBLOCK_SIZE {
		return 0, Error_corruption_detected
	}
	litEncType := symbolEncodingType(src[0] & 3)
	lhlCode := src[0] >> 2 & 3
	blockSizeMax := dctx.blockSizeMax()
	expectedWriteSize := min(blockSizeMax, dstCapacity)
	var lhSize, litSize int

	if litEncType == set_repeat || litEncType == set_compressed {
		if litEncType == set_repeat && !dctx.litEntropy {
			return 0, Error_dictionary_corrupted
		}
		if srcSize < 5 {
			return 0, Error_corruption_detected // srcSize >= MIN_CBLOCK_SIZE == 2; here we need up to 5 for case 3
		}
		var litCSize int
		singleStream := false
		lhc := readLE32(src, 0)
		switch lhlCode {
		default: // 0, 1
			// 2 - 2 - 10 - 10
			singleStream = lhlCode == 0
			lhSize = 3
			litSize = int(lhc >> 4 & 0x3FF)
			litCSize = int(lhc >> 14 & 0x3FF)
		case 2:
			// 2 - 2 - 14 - 14
			lhSize = 4
			litSize = int(lhc >> 4 & 0x3FFF)
			litCSize = int(lhc >> 18)
		case 3:
			// 2 - 2 - 18 - 18
			lhSize = 5
			litSize = int(lhc >> 4 & 0x3FFFF)
			litCSize = int(lhc>>22) + int(src[4])<<10
		}
		if litSize > blockSizeMax {
			return 0, Error_corruption_detected
		}
		if !singleStream && litSize < MIN_LITERALS_FOR_4_STREAMS {
			return 0, Error_literals_headerWrong
		}
		if litCSize+lhSize > srcSize {
			return 0, Error_corruption_detected
		}
		if expectedWriteSize < litSize {
			return 0, Error_dstSize_tooSmall
		}
		litBuffer := dctx.allocateLiteralsBuffer(dstCapacity, litSize, streaming)
		lits, cLits := litBuffer[:litSize], src[lhSize:lhSize+litCSize]

		var hufSuccess ErrorCode
		if litEncType == set_repeat {
			if singleStream {
				hufSuccess = HUF_decompress1X_usingDTable(lits, cLits, dctx.HUFptr)
			} else {
				hufSuccess = HUF_decompress4X_usingDTable(lits, cLits, dctx.HUFptr)
			}
		} else {
			if singleStream {
				hufSuccess = HUF_decompress1X1_DCtx(&dctx.entropy.hufTable, lits, cLits)
			} else {
				hufSuccess = HUF_decompress4X_hufOnly(&dctx.entropy.hufTable, lits, cLits)
			}
		}
		if hufSuccess != 0 {
			return 0, Error_corruption_detected
		}
		dctx.lits = litBuffer
		dctx.litSize = litSize
		dctx.litEntropy = true
		if litEncType == set_compressed {
			dctx.HUFptr = &dctx.entropy.hufTable
		}
		return litCSize + lhSize, 0
	}

	// set_basic and set_rle
	payload := 0 // bytes of the literals which must be there with the header
	if litEncType == set_rle {
		payload = 1
	}
	switch lhlCode {
	default: // 0, 2
		lhSize = 1
		litSize = int(src[0] >> 3)
	case 1:
		lhSize = 2
		if srcSize < 2+payload {
			return 0, Error_corruption_detected
		}
		litSize = int(readLE16(src, 0) >> 4)
	case 3:
		lhSize = 3
		if srcSize < 3+payload {
			return 0, Error_corruption_detected
		}
		litSize = int(readLE24(src, 0) >> 4)
	}
	if litSize > blockSizeMax {
		return 0, Error_corruption_detected
	}
	if expectedWriteSize < litSize {
		return 0, Error_dstSize_tooSmall
	}
	if litEncType == set_rle {
		litBuffer := dctx.allocateLiteralsBuffer(dstCapacity, litSize, streaming)
		setBytes(litBuffer[:litSize], src[lhSize])
		dctx.lits = litBuffer
		dctx.litSize = litSize
		return lhSize + 1, 0
	}
	if lhSize+litSize+WILDCOPY_OVERLENGTH > srcSize { // risk reading beyond src buffer with wildcopy
		if litSize+lhSize > srcSize {
			return 0, Error_corruption_detected
		}
		litBuffer := dctx.allocateLiteralsBuffer(dstCapacity, litSize, streaming)
		copy(litBuffer, src[lhSize:lhSize+litSize])
		dctx.lits = litBuffer
		dctx.litSize = litSize
		return lhSize + litSize, 0
	}
	// direct reference into compressed stream
	dctx.lits = src[lhSize : lhSize+litSize+WILDCOPY_OVERLENGTH]
	dctx.litSize = litSize
	dctx.litBufferLocation = lit_not_in_dst
	return lhSize + litSize, 0
}

// setBytes is memset.
func setBytes(p []byte, b byte) {
	if b == 0 {
		clear(p)
		return
	}
	if len(p) == 0 {
		return
	}
	p[0] = b
	for n := 1; n < len(p); n *= 2 {
		copy(p[n:], p[:n])
	}
}

func buildSeqTable_rle(dt *seqTable, baseValue uint32, nbAddBits uint8) {
	dt.tableLog = 0
	dt.cells[0] = makeSeqSymbol(0, nbAddBits, 0, baseValue)
}

// buildFSETable generates the FSE decoding table for one symbol (ll, ml or off).
// It cannot fail if the input is valid: all inputs are presumed validated at
// this stage. orochi: normalizedCounter has the counters of the symbols up to
// maxSymbolValue.
func buildFSETable(dt *seqTable, normalizedCounter []int16, baseValue []uint32, nbAdditionalBits []uint8, tableLog uint32) {
	var symbolNext [MaxSeq + 1]uint16
	var symbols [1 << MaxFSELog]uint8
	tableSize := uint32(1) << tableLog
	highThreshold := tableSize - 1

	// Init, lay down lowprob symbols
	dt.tableLog = tableLog
	for s, n := range normalizedCounter {
		if n == -1 {
			symbols[highThreshold&(1<<MaxFSELog-1)] = uint8(s)
			highThreshold--
			symbolNext[s] = 1
		} else {
			symbolNext[s] = uint16(n)
		}
	}

	// Spread symbols
	tableMask := tableSize - 1
	step := FSE_TABLESTEP(tableSize)
	position := uint32(0)
	for s, n := range normalizedCounter {
		for i := 0; i < int(n); i++ {
			symbols[position&(1<<MaxFSELog-1)] = uint8(s)
			position = (position + step) & tableMask
			for position > highThreshold { // lowprob area
				position = (position + step) & tableMask
			}
		}
	}

	// Build Decoding table
	cells := dt.cells[:tableSize]
	for u := range cells {
		symbol := symbols[u]
		nextState := uint32(symbolNext[symbol])
		symbolNext[symbol]++
		nbBits := tableLog - highbit32(nextState)
		cells[u] = makeSeqSymbol(uint16(nextState<<nbBits-tableSize), nbAdditionalBits[symbol], uint8(nbBits), baseValue[symbol])
	}
}

// buildSeqTable returns the number of bytes read from src.
func buildSeqTable(DTableSpace *seqTable, DTablePtr **seqTable, encType symbolEncodingType, maxSymbolValue, maxLog uint32, src []byte,
	baseValue []uint32, nbAdditionalBits []uint8, defaultTable *seqTable, flagRepeatTable bool) (int, ErrorCode) {
	switch encType {
	case set_rle:
		if len(src) == 0 {
			return 0, Error_srcSize_wrong
		}
		symbol := src[0]
		if uint32(symbol) > maxSymbolValue {
			return 0, Error_corruption_detected
		}
		buildSeqTable_rle(DTableSpace, baseValue[symbol], nbAdditionalBits[symbol])
		*DTablePtr = DTableSpace
		return 1, 0
	case set_basic:
		*DTablePtr = defaultTable
		return 0, 0
	case set_repeat:
		if !flagRepeatTable {
			return 0, Error_corruption_detected
		}
		return 0, 0
	default: // set_compressed
		var norm [MaxSeq + 1]int16
		maxSV, tableLog, headerSize, code := FSE_readNCount(norm[:], maxSymbolValue, src)
		if code != 0 {
			return 0, Error_corruption_detected
		}
		if tableLog > maxLog {
			return 0, Error_corruption_detected
		}
		buildFSETable(DTableSpace, norm[:maxSV+1], baseValue, nbAdditionalBits, tableLog)
		*DTablePtr = DTableSpace
		return headerSize, 0
	}
}

// decodeSeqHeaders decodes the sequence header from src. It returns the number
// of sequences and the number of bytes read from src.
func (dctx *DCtx) decodeSeqHeaders(src []byte) (nbSeq, size int, code ErrorCode) {
	// check
	if len(src) < MIN_SEQUENCES_SIZE {
		return 0, 0, Error_srcSize_wrong
	}

	// SeqHead
	nbSeq = int(src[0])
	ip := 1
	if nbSeq > 0x7F {
		if nbSeq == 0xFF {
			if ip+2 > len(src) {
				return 0, 0, Error_srcSize_wrong
			}
			nbSeq = int(readLE16(src, ip)) + LONGNBSEQ
			ip += 2
		} else {
			if ip >= len(src) {
				return 0, 0, Error_srcSize_wrong
			}
			nbSeq = (nbSeq-0x80)<<8 + int(src[ip])
			ip++
		}
	}

	if nbSeq == 0 {
		// No sequence : section ends immediately
		if ip != len(src) {
			return 0, 0, Error_corruption_detected // extraneous data present in the Sequences section
		}
		return 0, ip, 0
	}

	// FSE table descriptors
	if ip+1 > len(src) {
		return 0, 0, Error_srcSize_wrong // minimum possible size: 1 byte for symbol encoding types
	}
	if src[ip]&3 != 0 {
		return 0, 0, Error_corruption_detected // The last field, Reserved, must be all-zeroes.
	}
	LLtype := symbolEncodingType(src[ip] >> 6)
	OFtype := symbolEncodingType(src[ip] >> 4 & 3)
	MLtype := symbolEncodingType(src[ip] >> 2 & 3)
	ip++

	// Build DTables
	hSize, code := buildSeqTable(&dctx.entropy.LLTable, &dctx.LLTptr, LLtype, MaxLL, LLFSELog, src[ip:],
		LL_base[:], LL_bits[:], &LL_defaultDTable, dctx.fseEntropy)
	if code != 0 {
		return 0, 0, Error_corruption_detected
	}
	ip += hSize
	hSize, code = buildSeqTable(&dctx.entropy.OFTable, &dctx.OFTptr, OFtype, MaxOff, OffFSELog, src[ip:],
		OF_base[:], OF_bits[:], &OF_defaultDTable, dctx.fseEntropy)
	if code != 0 {
		return 0, 0, Error_corruption_detected
	}
	ip += hSize
	hSize, code = buildSeqTable(&dctx.entropy.MLTable, &dctx.MLTptr, MLtype, MaxML, MLFSELog, src[ip:],
		ML_base[:], ML_bits[:], &ML_defaultDTable, dctx.fseEntropy)
	if code != 0 {
		return 0, 0, Error_corruption_detected
	}
	ip += hSize
	return nbSeq, ip, 0
}

// copy16 copies 16 bytes from src[i:] to dst[o:].
func copy16(dst []byte, o int, src []byte, i int) {
	*(*[16]byte)(dst[o:]) = *(*[16]byte)(src[i:])
}

// copyMatch copies length bytes to b[op:] from offset bytes before, byte by byte
// as far as the result goes. It writes nothing after them.
func copyMatch(b []byte, op, offset, length int) {
	match := op - offset
	end := op + length
	for op < end {
		op += copy(b[op:end], b[match:op])
	}
}

// overlapCopy copies length bytes to b[op:] from offset bytes before, where
// offset < WILDCOPY_VECLEN. Like ZSTD_overlapCopy8 followed by ZSTD_wildcopy, it
// may write up to WILDCOPY_OVERLENGTH bytes too many.
func overlapCopy(b []byte, op, offset, length int) {
	match := op - offset
	end := op + length
	if offset < 8 {
		// Copy 8 bytes and spread the offset to be >= 8.
		s, d := b[match:op+8], b[op:op+8]
		for i := range d {
			d[i] = s[i]
		}
		op += 8
		match = op - (8+offset-1)/offset*offset // the smallest multiple of offset that is >= 8
	}
	for op < end {
		binary.LittleEndian.PutUint64(b[op:], binary.LittleEndian.Uint64(b[match:]))
		op += 8
		match += 8
	}
}

// copyExtMatch does the match of a sequence whose offset goes back before the
// start of the prefix, by back bytes. It returns false if that is before the
// start of the external segment too.
func (dctx *DCtx) copyExtMatch(b []byte, op int, back uint64, length int) bool {
	if back > uint64(dctx.extSize) {
		return false
	}
	ext := dctx.ext
	n := copy(b[op:op+length], ext[len(ext)-int(back):])
	if n < length { // span extDict & currentPrefixSegment
		copyMatch(b, op+n, op+n-dctx.prefixStart, length-n)
	}
	return true
}

// decompressSequences does the sequences and the last literals of a block, whose
// output goes to b[op:] and may not go over b[oend]. It returns the end of the
// output, or false if the block is corrupted: then sequencesError tells the
// error, and nothing in dctx has changed.
//
// b must be the buffer of the current prefix. After the output it may write up
// to WILDCOPY_OVERLENGTH bytes too many, inside b.
//
// orochi: C has this function in three variants: ZSTD_decompressSequences_body,
// ZSTD_decompressSequences_bodySplitLitBuffer and
// ZSTD_decompressSequencesLong_body. All that differs for a valid block is where
// the literals are and when the memory is prefetched.
func (dctx *DCtx) decompressSequences(b []byte, op, oend int, seqSrc []byte, nbSeq int) (int, bool) {
	lits, litSize, litPtr := dctx.lits, dctx.litSize, 0

	// Regen sequences
	if nbSeq != 0 {
		var bitD BIT_DStream
		if BIT_initDStream(&bitD, seqSrc) != 0 {
			return 0, false
		}
		LLT, OFT, MLT := &dctx.LLTptr.cells, &dctx.OFTptr.cells, &dctx.MLTptr.cells
		stateLL := initFseState(&bitD, dctx.LLTptr)
		stateOffb := initFseState(&bitD, dctx.OFTptr)
		stateML := initFseState(&bitD, dctx.MLTptr)
		rep0, rep1, rep2 := uint64(dctx.entropy.rep[0]), uint64(dctx.entropy.rep[1]), uint64(dctx.entropy.rep[2])
		bitContainer, bitsConsumed, ptr := bitD.bitContainer, uint64(bitD.bitsConsumed), bitD.ptr
		if ptr < 0 {
			return 0, false
		}
		prefixStart := dctx.prefixStart
		oend_w := min(oend, len(b)-WILDCOPY_OVERLENGTH) // up to here, copies may write too much

		for {
			// ZSTD_decodeSequence. orochi: a value of n bits is read as w>>1>>(63-n),
			// which is 0 for n == 0.
			llD, mlD, ofD := LLT[stateLL&(1<<MaxFSELog-1)], MLT[stateML&(1<<MaxFSELog-1)], OFT[stateOffb&(1<<MaxFSELog-1)]
			llBits, mlBits, ofBits := uint64(llD>>16&0xFF), uint64(mlD>>16&0xFF), uint64(ofD>>16&0xFF)
			w := bitContainer << (bitsConsumed & 63)

			var offset uint64
			if ofBits > 1 {
				offset = uint64(ofD>>32) + w>>((64-ofBits)&63)
				w <<= ofBits & 63
				rep2 = rep1
				rep1 = rep0
				rep0 = offset
			} else {
				ll0 := uint64(0)
				if llD>>32 == 0 {
					ll0 = 1
				}
				if ofBits == 0 {
					if ll0 != 0 {
						rep0, rep1 = rep1, rep0
					}
					offset = rep0
				} else {
					offset = uint64(ofD>>32) + ll0 + w>>63
					w <<= 1
					var temp uint64
					switch offset {
					case 1:
						temp = rep1
					case 3:
						temp = rep0 - 1
					default:
						temp = rep2
					}
					if temp == 0 {
						return 0, false // 0 is not valid: input corrupted
					}
					if offset != 1 {
						rep2 = rep1
					}
					rep1 = rep0
					rep0 = temp
					offset = temp
				}
			}

			matchLength := int(uint64(mlD>>32) + w>>1>>((63-mlBits)&63))
			w <<= mlBits & 63
			bitsConsumed += ofBits + mlBits

			if ofBits+mlBits+llBits >= 57-(LLFSELog+MLFSELog+OffFSELog) {
				if bitsConsumed > 64 {
					return 0, false
				}
				if ptr >= bitContainerSize {
					ptr -= int(bitsConsumed >> 3)
					bitsConsumed &= 7
					bitContainer = binary.LittleEndian.Uint64(seqSrc[ptr:])
				} else if ptr > 0 {
					nbBytes := min(int(bitsConsumed>>3), ptr)
					ptr -= nbBytes
					bitsConsumed -= uint64(nbBytes) * 8
					bitContainer = binary.LittleEndian.Uint64(seqSrc[ptr:])
				}
				w = bitContainer << (bitsConsumed & 63)
			}

			litLength := int(uint64(llD>>32) + w>>1>>((63-llBits)&63))
			w <<= llBits & 63
			bitsConsumed += llBits

			nbSeq--
			if nbSeq != 0 { // Don't update FSE state for last sequence.
				llnbBits, mlnbBits, ofnbBits := uint64(llD>>24&0xFF), uint64(mlD>>24&0xFF), uint64(ofD>>24&0xFF)
				stateLL = uint64(llD&0xFFFF) + w>>1>>((63-llnbBits)&63)
				w <<= llnbBits & 63
				stateML = uint64(mlD&0xFFFF) + w>>1>>((63-mlnbBits)&63)
				w <<= mlnbBits & 63
				stateOffb = uint64(ofD&0xFFFF) + w>>1>>((63-ofnbBits)&63)
				bitsConsumed += llnbBits + mlnbBits + ofnbBits
				if bitsConsumed > 64 {
					return 0, false
				}
				if ptr >= bitContainerSize {
					ptr -= int(bitsConsumed >> 3)
					bitsConsumed &= 7
					bitContainer = binary.LittleEndian.Uint64(seqSrc[ptr:])
				} else if ptr > 0 {
					nbBytes := min(int(bitsConsumed>>3), ptr)
					ptr -= nbBytes
					bitsConsumed -= uint64(nbBytes) * 8
					bitContainer = binary.LittleEndian.Uint64(seqSrc[ptr:])
				}
			}

			// ZSTD_execSequence
			oLitEnd := op + litLength
			oMatchEnd := oLitEnd + matchLength
			iLitEnd := litPtr + litLength
			if iLitEnd > litSize {
				return 0, false // try to read beyond literal buffer
			}
			if oMatchEnd > oend_w { // ZSTD_execSequenceEnd
				if oMatchEnd > oend {
					return 0, false // last match must fit within dstBuffer
				}
				copy(b[op:oLitEnd], lits[litPtr:iLitEnd])
				litPtr = iLitEnd
				if prefixSize := uint64(oLitEnd - prefixStart); offset > prefixSize {
					if !dctx.copyExtMatch(b, oLitEnd, offset-prefixSize, matchLength) {
						return 0, false
					}
				} else {
					copyMatch(b, oLitEnd, int(offset), matchLength)
				}
			} else {
				// Copy Literals
				copy16(b, op, lits, litPtr)
				if litLength > 16 {
					copy(b[op+16:oLitEnd], lits[litPtr+16:iLitEnd])
				}
				litPtr = iLitEnd

				// Copy Match
				if prefixSize := uint64(oLitEnd - prefixStart); offset > prefixSize {
					// offset beyond prefix -> go into extDict
					if !dctx.copyExtMatch(b, oLitEnd, offset-prefixSize, matchLength) {
						return 0, false
					}
				} else if match := oLitEnd - int(offset); offset >= WILDCOPY_VECLEN {
					copy16(b, oLitEnd, b, match)
					if matchLength > 16 {
						if matchLength > 64 && int(offset) >= matchLength {
							copy(b[oLitEnd+16:oMatchEnd], b[match+16:])
						} else {
							for o := oLitEnd + 16; o < oMatchEnd; o += 16 {
								copy16(b, o, b, o-int(offset))
							}
						}
					}
				} else {
					overlapCopy(b, oLitEnd, int(offset), matchLength)
				}
			}
			op = oMatchEnd

			if nbSeq == 0 {
				break
			}
		}

		// check if reached exact end
		if ptr != 0 || bitsConsumed != 64 {
			return 0, false
		}
		// save reps for next block
		if litSize-litPtr <= oend-op {
			dctx.entropy.rep = [REP_NUM]uint32{uint32(rep0), uint32(rep1), uint32(rep2)}
		}
	}

	// last literal segment
	if litSize-litPtr > oend-op {
		return 0, false
	}
	return op + copy(b[op:], lits[litPtr:litSize]), true
}

func initFseState(bitD *BIT_DStream, dt *seqTable) uint64 {
	state := BIT_readBits(bitD, dt.tableLog)
	BIT_reloadDStream(bitD)
	return state
}

// ---- the error of a corrupted block ----

type seq_t struct {
	litLength   uint64
	matchLength uint64
	offset      uint64
}

type seqState_t struct {
	DStream    BIT_DStream
	stateLL    uint64
	stateOffb  uint64
	stateML    uint64
	prevOffset [REP_NUM]uint64
}

// decodeSequence is ZSTD_decodeSequence.
func decodeSequence(seqState *seqState_t, dctx *DCtx, isLastSeq bool) seq_t {
	llDInfo := dctx.LLTptr.cells[seqState.stateLL&(1<<MaxFSELog-1)]
	mlDInfo := dctx.MLTptr.cells[seqState.stateML&(1<<MaxFSELog-1)]
	ofDInfo := dctx.OFTptr.cells[seqState.stateOffb&(1<<MaxFSELog-1)]
	seq := seq_t{litLength: llDInfo.baseValue(), matchLength: mlDInfo.baseValue()}
	ofBase := ofDInfo.baseValue()
	llBits, mlBits, ofBits := llDInfo.nbAdditionalBits(), mlDInfo.nbAdditionalBits(), ofDInfo.nbAdditionalBits()
	totalBits := llBits + mlBits + ofBits
	prevOffset := &seqState.prevOffset

	// sequence
	if ofBits > 1 {
		seq.offset = ofBase + BIT_readBitsFast(&seqState.DStream, ofBits)
		*prevOffset = [REP_NUM]uint64{seq.offset, prevOffset[0], prevOffset[1]}
	} else {
		ll0 := uint64(0)
		if llDInfo.baseValue() == 0 {
			ll0 = 1
		}
		if ofBits == 0 {
			seq.offset = prevOffset[ll0]
			prevOffset[1] = prevOffset[1-ll0]
			prevOffset[0] = seq.offset
		} else {
			offset := ofBase + ll0 + BIT_readBitsFast(&seqState.DStream, 1)
			var temp uint64
			if offset == 3 {
				temp = prevOffset[0] - 1
			} else {
				temp = prevOffset[offset]
			}
			if temp == 0 {
				temp-- // 0 is not valid: input corrupted => force offset to -1 => corruption detected at execSequence
			}
			if offset != 1 {
				prevOffset[2] = prevOffset[1]
			}
			prevOffset[1] = prevOffset[0]
			prevOffset[0] = temp
			seq.offset = temp
		}
	}

	if mlBits > 0 {
		seq.matchLength += BIT_readBitsFast(&seqState.DStream, mlBits)
	}
	if totalBits >= 57-(LLFSELog+MLFSELog+OffFSELog) {
		BIT_reloadDStream(&seqState.DStream)
	}
	if llBits > 0 {
		seq.litLength += BIT_readBitsFast(&seqState.DStream, llBits)
	}

	if !isLastSeq {
		// Don't update FSE state for last sequence.
		seqState.stateLL = llDInfo.nextState() + BIT_readBits(&seqState.DStream, llDInfo.nbBits())
		seqState.stateML = mlDInfo.nextState() + BIT_readBits(&seqState.DStream, mlDInfo.nbBits())
		seqState.stateOffb = ofDInfo.nextState() + BIT_readBits(&seqState.DStream, ofDInfo.nbBits())
		BIT_reloadDStream(&seqState.DStream)
	}
	return seq
}

// sequencesError returns what C returns for a block that decompressSequences
// refused: the error, or a size that is larger than the largest block, which the
// caller refuses.
//
// orochi: a corrupted block often has several errors. Which one C finds first
// depends on the variant of its decoder and on the place of the literals, see
// litLocation. This function goes through the sequences again with the checks of
// C in the order of C, without copying anything.
func (dctx *DCtx) sequencesError(op, dstCapacity int, seqSrc []byte, nbSeq int, usePrefetchDecoder bool) (int, ErrorCode) {
	// Positions of the output count from the start of the block, positions of the
	// literals from the first literal.
	history := uint64(op - dctx.prefixStart + dctx.extSize)
	blockSizeMax := dctx.blockSizeMax()
	oend := uint64(dstCapacity)
	if dctx.litBufferLocation == lit_in_dst {
		oend = uint64(blockSizeMax + WILDCOPY_OVERLENGTH)
	}
	litSize := uint64(dctx.litSize)
	split := dctx.litBufferLocation == lit_split
	litEnd := litSize // C's litBufferEnd
	if split {
		litEnd -= LITBUFFEREXTRASIZE
	}
	expectedWriteSize := uint64(min(blockSizeMax, dstCapacity))
	var out, litPtr uint64

	execSequence := func(seq seq_t) ErrorCode {
		if split && litPtr+seq.litLength > litEnd {
			// lit buffer is reaching split point, empty out the first buffer and
			// transition to litExtraBuffer
			leftoverLit := litEnd - litPtr
			if leftoverLit > oend-out {
				return Error_dstSize_tooSmall // remaining lit must fit within dstBuffer
			}
			seq.litLength -= leftoverLit
			out += leftoverLit
			litPtr = litEnd
			litEnd = litSize
			split = false
		}
		sequenceLength := seq.litLength + seq.matchLength
		if sequenceLength > oend-out {
			return Error_dstSize_tooSmall // last match must fit within dstBuffer
		}
		if seq.litLength > litEnd-litPtr {
			return Error_corruption_detected // try to read beyond literal buffer
		}
		litPtr += seq.litLength
		// In dst, the literals before litEnd end WILDCOPY_OVERLENGTH bytes before
		// expectedWriteSize.
		if split && out+sequenceLength+WILDCOPY_OVERLENGTH+(litEnd-litPtr) > expectedWriteSize {
			return Error_dstSize_tooSmall // output should not catch up to and overwrite literal buffer
		}
		if seq.offset > out+seq.litLength+history {
			return Error_corruption_detected
		}
		out += sequenceLength
		return 0
	}

	if nbSeq != 0 {
		var seqState seqState_t
		for i, rep := range dctx.entropy.rep {
			seqState.prevOffset[i] = uint64(rep)
		}
		if BIT_initDStream(&seqState.DStream, seqSrc) != 0 {
			return 0, Error_corruption_detected
		}
		seqState.stateLL = initFseState(&seqState.DStream, dctx.LLTptr)
		seqState.stateOffb = initFseState(&seqState.DStream, dctx.OFTptr)
		seqState.stateML = initFseState(&seqState.DStream, dctx.MLTptr)

		// ZSTD_decompressSequencesLong_body decodes the sequences some steps before
		// it executes them, the others do not.
		const STORED_SEQS = 8
		advance := 0
		if usePrefetchDecoder {
			advance = min(nbSeq, STORED_SEQS)
		}
		var sequences [STORED_SEQS]seq_t
		for seqNb := range nbSeq {
			sequence := decodeSequence(&seqState, dctx, seqNb == nbSeq-1)
			if advance == 0 {
				if code := execSequence(sequence); code != 0 {
					return 0, code
				}
				continue
			}
			if seqNb >= advance {
				if code := execSequence(sequences[seqNb%STORED_SEQS]); code != 0 {
					return 0, code
				}
			}
			sequences[seqNb%STORED_SEQS] = sequence
		}
		if !BIT_endOfDStream(&seqState.DStream) {
			return 0, Error_corruption_detected
		}
		// finish queue
		for seqNb := nbSeq - advance; seqNb < nbSeq; seqNb++ {
			if code := execSequence(sequences[seqNb%STORED_SEQS]); code != 0 {
				return 0, code
			}
		}
	}

	// last literal segment
	if litSize-litPtr > oend-out {
		return 0, Error_dstSize_tooSmall
	}
	return int(out + litSize - litPtr), 0
}

// longOffsetShare is the longOffsetShare of ZSTD_getOffsetInfo: the "share" of
// long offsets (arbitrarily defined as > (1<<23)) compared to a maximum possible
// of (1<<OffFSELog).
func longOffsetShare(offTable *seqTable) uint32 {
	share := uint32(0)
	for _, cell := range offTable.cells[:1<<offTable.tableLog] {
		if cell.nbAdditionalBits() > 22 {
			share++
		}
	}
	return share << (OffFSELog - offTable.tableLog) // scale to OffFSELog
}

// decompressBlock_internal decompresses the compressed block src to b[op:], where
// C has a room of dstCapacity bytes. It returns the size of the output.
//
// orochi: b is the buffer of the current prefix. It may end before
// op+dstCapacity, but it has room for the largest block and
// WILDCOPY_OVERLENGTH more bytes then.
func (dctx *DCtx) decompressBlock_internal(b []byte, op, dstCapacity int, src []byte, streaming bool) (int, ErrorCode) {
	defer func() { dctx.lits = nil }() // it may refer to src
	// Note : the wording of the specification allows compressed block to be sized
	// exactly blockSizeMax. This generally does not happen, as it makes little
	// sense, since an uncompressed block would feature same size and have no
	// decompression cost.
	blockSizeMax := dctx.blockSizeMax()
	if len(src) > blockSizeMax {
		return 0, Error_srcSize_wrong
	}

	// Decode literals section
	litCSize, code := dctx.decodeLiteralsBlock(src, dstCapacity, streaming)
	if code != 0 {
		return 0, code
	}
	src = src[litCSize:]

	// Build Decoding Tables
	nbSeq, seqHSize, code := dctx.decodeSeqHeaders(src)
	if code != 0 {
		return 0, code
	}
	src = src[seqHSize:]
	if dstCapacity == 0 && nbSeq > 0 {
		return 0, Error_dstSize_tooSmall
	}

	ddictIsCold := dctx.ddictIsCold
	dctx.ddictIsCold = false
	if nbSeq > 0 {
		dctx.fseEntropy = true
	}
	size := min(dstCapacity, blockSizeMax)
	if oend, ok := dctx.decompressSequences(b, op, op+size, src, nbSeq); ok {
		return oend - op, 0
	}

	usePrefetchDecoder := ddictIsCold
	if totalHistorySize := op + size - dctx.prefixStart + dctx.extSize; !usePrefetchDecoder && totalHistorySize > 1<<24 && nbSeq > 8 {
		usePrefetchDecoder = longOffsetShare(dctx.OFTptr) >= 7
	}
	n, code := dctx.sequencesError(op, dstCapacity, src, nbSeq, usePrefetchDecoder)
	if code == 0 && n <= size {
		// orochi: this would mean that the two functions disagree.
		code = Error_GENERIC
	}
	return n, code
}

// checkContinuity starts a new segment if the output that goes to b[op:] does not
// follow the previous one; the previous segment is the external one then.
func (dctx *DCtx) checkContinuity(b []byte, op, dstSize int) {
	if dstSize <= 0 {
		return
	}
	if op != dctx.previousDstEnd || !sameBuffer(b, dctx.prefix) { // not contiguous
		dctx.ext = dctx.prefix[dctx.prefixStart:dctx.previousDstEnd]
		dctx.extSize = len(dctx.ext)
		dctx.extOwner = dctx.prefixOwner
		dctx.prefix = b
		dctx.prefixStart = op
		dctx.previousDstEnd = op
		dctx.prefixOwner = &notADict
	}
	// The external dictionary and current prefix share the frame window. As the
	// prefix grows after a wrap, retaining a full external window could let
	// corrupt offsets alias the destination and expose stale literals.
	// decodedSize > 0 ensures the frame header has initialized windowSize. Only
	// kicks in after decoding windowSize bytes because the entire dictionary is
	// valid as long as a single byte of the dictionary is in the window.
	if dctx.decodedSize > 0 && dctx.decodedSize >= dctx.fParams.WindowSize {
		prefixSize := uint64(dctx.previousDstEnd - dctx.prefixStart)
		maxExtDictSize := uint64(0)
		if prefixSize < dctx.fParams.WindowSize {
			maxExtDictSize = dctx.fParams.WindowSize - prefixSize
		}
		dctx.extSize = int(min(uint64(dctx.extSize), maxExtDictSize))
	}
}

// sameBuffer tells if a and b start at the same byte.
func sameBuffer(a, b []byte) bool {
	return len(a) > 0 && len(b) > 0 && &a[0] == &b[0]
}
