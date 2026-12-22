// Go translation of zstd 1.6.0's lib/compress/zstd_compress_superblock.c.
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

// compressSubBlock_literal compresses literals section for a sub-block.
// When we have to write the Huffman table we will sometimes choose a header
// size larger than necessary. This is because we have to pick the header size
// before we know the table size + compressed size, so we have a bound on the
// table size. If we guessed incorrectly, we fall back to uncompressed literals.
//
// We write the header when writeEntropy is true, and entropyWritten tells if we
// succeeded in writing it.
//
// hufMetadata.hType has literals block type info.
// If it is set_basic, all sub-blocks literals section will be Raw_Literals_Block.
// If it is set_rle, all sub-blocks literals section will be RLE_Literals_Block.
// If it is set_compressed, first sub-block's literals section will be Compressed_Literals_Block
// and the following sub-blocks' literals sections will be Treeless_Literals_Block.
//
// Returns the compressed size of literals section of a sub-block, or 0 if unable
// to compress, or an error code.
func compressSubBlock_literal(hufTable *HUF_CTable, hufMetadata *hufCTablesMetadata, literals, dst []byte, writeEntropy bool) (size int, entropyWritten bool, err ErrorCode) {
	litSize := len(literals)
	header := 0
	hType := set_repeat
	if writeEntropy {
		header = 200
		hType = hufMetadata.hType
	}
	lhSize := 3 + int(bool2u32(litSize >= 1*KB-header)+bool2u32(litSize >= 16*KB-header))
	singleStream := lhSize == 3
	op := 0
	cLitSize := 0

	if litSize == 0 || hufMetadata.hType == set_basic {
		size, err = noCompressLiterals(dst, literals)
		return size, false, err
	} else if hufMetadata.hType == set_rle {
		if len(dst) < 4 {
			return 0, false, Error_dstSize_tooSmall
		}
		size, err = compressRleLiteralsBlock(dst, literals)
		return size, false, err
	}

	if len(dst) < lhSize {
		return 0, false, Error_dstSize_tooSmall
	}
	op += lhSize
	if writeEntropy && hufMetadata.hType == set_compressed {
		if hufMetadata.hufDesSize > len(dst)-op {
			return 0, false, Error_dstSize_tooSmall
		}
		copy(dst[op:], hufMetadata.hufDesBuffer[:hufMetadata.hufDesSize])
		op += hufMetadata.hufDesSize
		cLitSize += hufMetadata.hufDesSize
	}

	var cSize int
	if singleStream {
		cSize = HUF_compress1X_usingCTable(dst[op:], literals, hufTable)
	} else {
		cSize = HUF_compress4X_usingCTable(dst[op:], literals, hufTable)
	}
	if cSize == 0 {
		return 0, false, 0
	}
	op += cSize
	cLitSize += cSize
	// If we expand and we aren't writing a header then emit uncompressed
	if !writeEntropy && cLitSize >= litSize {
		size, err = noCompressLiterals(dst, literals)
		return size, false, err
	}
	// If we are writing headers then allow expansion that doesn't change our header size.
	if lhSize < 3+int(bool2u32(cLitSize >= 1*KB)+bool2u32(cLitSize >= 16*KB)) {
		size, err = noCompressLiterals(dst, literals)
		return size, false, err
	}

	// Build header
	switch lhSize {
	case 3: // 2 - 2 - 10 - 10
		writeLE24(dst, 0, uint32(hType)+bool2u32(!singleStream)<<2+uint32(litSize)<<4+uint32(cLitSize)<<14)
	case 4: // 2 - 2 - 14 - 14
		writeLE32(dst, 0, uint32(hType)+2<<2+uint32(litSize)<<4+uint32(cLitSize)<<18)
	case 5: // 2 - 2 - 18 - 18
		writeLE32(dst, 0, uint32(hType)+3<<2+uint32(litSize)<<4+uint32(cLitSize)<<22)
		dst[4] = byte(cLitSize >> 10)
	}
	return op, true, 0
}

// seqDecompressedSize returns the size that the sequences from start to end
// give with litSize literals.
func seqDecompressedSize(ss *seqStore, start, end, litSize int) int {
	matchLengthSum := 0
	for n := start; n < end; n++ {
		_, matchLength := ss.getSequenceLength(n)
		matchLengthSum += int(matchLength)
	}
	return matchLengthSum + litSize
}

// compressSubBlock_sequences compresses sequences section for a sub-block:
// those from start to end. fseMetadata.llType, fseMetadata.ofType, and
// fseMetadata.mlType have symbol compression modes for the super-block.
// The first successfully compressed block will have these in its header.
// entropyWritten is true when we succeed in compressing the sequences.
// The following sub-blocks will always have repeat mode.
//
// Returns the compressed size of sequences section of a sub-block, or 0 if it is
// unable to compress, or an error code.
func compressSubBlock_sequences(fseTables *fseCTables, fseMetadata *fseCTablesMetadata, ss *seqStore, start, end int, dst []byte, writeEntropy bool) (size int, entropyWritten bool, err ErrorCode) {
	nbSeq := end - start

	// Sequences Header
	if len(dst) < 3 /*max nbSeq Size*/ +1 /*seqHead*/ {
		return 0, false, Error_dstSize_tooSmall
	}
	op := writeNbSeq(dst, nbSeq)
	if nbSeq == 0 {
		return op, false, 0
	}

	// seqHead : flags for FSE encoding type
	seqHead := op
	op++

	if writeEntropy {
		if fseMetadata.fseTablesSize > len(dst)-op {
			return 0, false, Error_dstSize_tooSmall
		}
		dst[seqHead] = byte(fseMetadata.llType)<<6 + byte(fseMetadata.ofType)<<4 + byte(fseMetadata.mlType)<<2
		copy(dst[op:], fseMetadata.fseTablesBuffer[:fseMetadata.fseTablesSize])
		op += fseMetadata.fseTablesSize
	} else {
		dst[seqHead] = byte(set_repeat)<<6 + byte(set_repeat)<<4 + byte(set_repeat)<<2
	}

	bitstreamSize, err := encodeSequences(dst[op:],
		&fseTables.matchlengthCTable, ss.mlCode[start:],
		&fseTables.offcodeCTable, ss.ofCode[start:],
		&fseTables.litlengthCTable, ss.llCode[start:],
		ss.sequencesStart[start:end])
	if err != 0 {
		return 0, false, err // encodeSequences failed
	}
	op += bitstreamSize
	// zstd versions <= 1.3.4 mistakenly report corruption when
	// FSE_readNCount() receives a buffer < 4 bytes.
	// Fixed by https://github.com/facebook/zstd/pull/1146.
	// This can happen when the last set_compressed table present is 2
	// bytes and the bitstream is only one byte.
	// In this exceedingly rare case, we will simply emit an uncompressed
	// block, since it isn't worth optimizing.
	if writeEntropy && fseMetadata.lastCountSize != 0 && fseMetadata.lastCountSize+bitstreamSize < 4 {
		return 0, false, 0
	}

	// zstd versions <= 1.4.0 mistakenly report error when
	// sequences section body size is less than 3 bytes.
	// Fixed by https://github.com/facebook/zstd/pull/1664.
	// This can happen when the previous sequences section block is compressed
	// with rle mode and the current block's sequences section is compressed
	// with repeat mode where sequences section body size can be 1 byte.
	if op-seqHead < 4 {
		return 0, false, 0
	}
	return op, true, 0
}

// compressSubBlock compresses a single sub-block: the sequences from start to
// end with the literals.
// Returns the compressed size of the sub-block, or 0 if it failed to compress.
func compressSubBlock(entropy *entropyCTables, entropyMetadata *entropyCTablesMetadata, ss *seqStore, start, end int, literals, dst []byte, writeLitEntropy, writeSeqEntropy, lastBlock bool) (size int, litEntropyWritten, seqEntropyWritten bool, err ErrorCode) {
	if len(dst) < blockHeaderSize {
		return 0, false, false, Error_dstSize_tooSmall
	}
	op := blockHeaderSize
	cLitSize, litEntropyWritten, err := compressSubBlock_literal(&entropy.huf.CTable, &entropyMetadata.hufMetadata, literals, dst[op:], writeLitEntropy)
	if err != 0 || cLitSize == 0 {
		return 0, litEntropyWritten, false, err
	}
	op += cLitSize
	cSeqSize, seqEntropyWritten, err := compressSubBlock_sequences(&entropy.fse, &entropyMetadata.fseMetadata, ss, start, end, dst[op:], writeSeqEntropy)
	if err != 0 || cSeqSize == 0 {
		return 0, litEntropyWritten, seqEntropyWritten, err
	}
	op += cSeqSize
	// Write block header
	cSize := op - blockHeaderSize
	writeLE24(dst, 0, bool2u32(lastBlock)+uint32(bt_compressed)<<1+uint32(cSize)<<3)
	return op, litEntropyWritten, seqEntropyWritten, 0
}

func estimateSubBlockSize_literal(literals []byte, huf *hufCTables, hufMetadata *hufCTablesMetadata, wksp *HUF_compress_tables, writeEntropy bool) int {
	const literalSectionHeaderSize = 3 // Use hard coded size of 3 bytes

	switch hufMetadata.hType {
	case set_basic:
		return len(literals)
	case set_rle:
		return 1
	}
	// set_compressed, set_repeat
	count := wksp.count[:]
	_, maxSymbolValue, err := HIST_count_wksp(count, literals, &wksp.hist_wksp)
	if err != 0 {
		return len(literals)
	}
	cLitSizeEstimate := HUF_estimateCompressedSize(&huf.CTable, count, maxSymbolValue)
	if writeEntropy {
		cLitSizeEstimate += hufMetadata.hufDesSize
	}
	return cLitSizeEstimate + literalSectionHeaderSize
}

func estimateSubBlockSize_sequences(ss *seqStore, fseTables *fseCTables, fseMetadata *fseCTablesMetadata, wksp *tmpWorkspace, writeEntropy bool) int {
	const sequencesSectionHeaderSize = 3 // Use hard coded size of 3 bytes
	nbSeq := ss.nbSeq
	if nbSeq == 0 {
		return sequencesSectionHeaderSize
	}
	cSeqSizeEstimate := estimateBlockSize_symbolType(fseMetadata.ofType, ss.ofCode[:nbSeq], MaxOff,
		&fseTables.offcodeCTable, nil,
		OF_defaultNorm[:], OF_defaultNormLog, wksp)
	cSeqSizeEstimate += estimateBlockSize_symbolType(fseMetadata.llType, ss.llCode[:nbSeq], MaxLL,
		&fseTables.litlengthCTable, LL_bits[:],
		LL_defaultNorm[:], LL_defaultNormLog, wksp)
	cSeqSizeEstimate += estimateBlockSize_symbolType(fseMetadata.mlType, ss.mlCode[:nbSeq], MaxML,
		&fseTables.matchlengthCTable, ML_bits[:],
		ML_defaultNorm[:], ML_defaultNormLog, wksp)
	if writeEntropy {
		cSeqSizeEstimate += fseMetadata.fseTablesSize
	}
	return cSeqSizeEstimate + sequencesSectionHeaderSize
}

func needSequenceEntropyTables(fseMetadata *fseCTablesMetadata) bool {
	for _, t := range [...]symbolEncodingType{fseMetadata.llType, fseMetadata.mlType, fseMetadata.ofType} {
		if t == set_compressed || t == set_rle {
			return true
		}
	}
	return false
}

// countLiterals counts the literals of the sequences from start to end.
func countLiterals(ss *seqStore, start, end int) int {
	total := 0
	for n := start; n < end; n++ {
		litLength, _ := ss.getSequenceLength(n)
		total += int(litLength)
	}
	return total
}

const BYTESCALE = 256

func sizeBlockSequences(sp []seqDef, targetBudget, avgLitCost, avgSeqCost int, firstSubBlock bool) int {
	budget := 0
	// entropy headers
	if firstSubBlock {
		budget += 120 * BYTESCALE // generous estimate
	}

	// first sequence => at least one sequence
	budget += int(sp[0].litLength)*avgLitCost + avgSeqCost
	if budget > targetBudget {
		return 1
	}
	inSize := int(sp[0].litLength) + int(sp[0].mlBase) + MINMATCH

	// loop over sequences
	n := 1
	for ; n < len(sp); n++ {
		budget += int(sp[n].litLength)*avgLitCost + avgSeqCost
		inSize += int(sp[n].litLength) + int(sp[n].mlBase) + MINMATCH
		// stop when sub-block budget is reached
		if budget > targetBudget &&
			// though continue to expand until the sub-block is deemed compressible
			budget < inSize*BYTESCALE {
			break
		}
	}
	return n
}

// compressSubBlock_multi breaks super-block into multiple sub-blocks and
// compresses them. Entropy will be written into the first block.
// The following blocks use repeat_mode to compress.
// Sub-blocks are all compressed, except the last one when beneficial.
// Returns the compressed size of the super block (which features multiple ZSTD
// blocks), or 0 if it failed to compress.
func compressSubBlock_multi(ss *seqStore, prevCBlock, nextCBlock *compressedBlockState, entropyMetadata *entropyCTablesMetadata, params *cctxParams, dst, src []byte, lastBlock bool, wksp *tmpWorkspace) (int, ErrorCode) {
	nbSeqs := ss.nbSeq
	sp := 0 // tracks progresses within ss.sequencesStart
	literals := ss.litStart[:ss.litLen]
	lp := 0
	ip := 0
	op := 0
	targetCBlockSize := max(TARGETCBLOCKSIZE_MIN, params.targetCBlockSize) // enforce minimum size, to reduce undesirable side effects
	writeLitEntropy := entropyMetadata.hufMetadata.hType == set_compressed
	writeSeqEntropy := true

	// let's start by a general estimation for the full block
	if nbSeqs > 0 {
		estLitSize := estimateSubBlockSize_literal(literals, &nextCBlock.entropy.huf, &entropyMetadata.hufMetadata, &wksp.huf, writeLitEntropy)
		estBlockSize := estimateSubBlockSize_sequences(ss, &nextCBlock.entropy.fse, &entropyMetadata.fseMetadata, wksp, writeSeqEntropy)
		estBlockSize += estLitSize + blockHeaderSize
		// quick estimation
		avgLitCost := BYTESCALE
		if len(literals) != 0 {
			avgLitCost = estLitSize * BYTESCALE / len(literals)
		}
		avgSeqCost := (estBlockSize - estLitSize) * BYTESCALE / nbSeqs
		nbSubBlocks := max((estBlockSize+targetCBlockSize/2)/targetCBlockSize, 1)
		avgBlockBudget := estBlockSize * BYTESCALE / nbSubBlocks
		// simplification: if estimates states that the full superblock doesn't compress, just bail out immediately
		// this will result in the production of a single uncompressed block covering src.
		if estBlockSize > len(src) {
			return 0, 0
		}

		// compress and write sub-blocks
		for n := range nbSubBlocks - 1 {
			// determine nb of sequences for current sub-block + nbLiterals from next sequence
			// orochi: C adds blockBudgetSupp to the budget, which is always 0.
			seqCount := sizeBlockSequences(ss.sequencesStart[sp:nbSeqs], avgBlockBudget, avgLitCost, avgSeqCost, n == 0)
			// if reached last sequence : break to last sub-block (simplification)
			if sp+seqCount == nbSeqs {
				break
			}
			// compress sub-block
			litSize := countLiterals(ss, sp, sp+seqCount)
			decompressedSize := seqDecompressedSize(ss, sp, sp+seqCount, litSize)
			cSize, litEntropyWritten, seqEntropyWritten, err := compressSubBlock(&nextCBlock.entropy, entropyMetadata, ss, sp, sp+seqCount, literals[lp:lp+litSize], dst[op:], writeLitEntropy, writeSeqEntropy, false)
			if err != 0 {
				return 0, err // compressSubBlock failed
			}

			// check compressibility, update state components
			if cSize > 0 && cSize < decompressedSize {
				ip += decompressedSize
				lp += litSize
				op += cSize
				// Entropy only needs to be written once
				if litEntropyWritten {
					writeLitEntropy = false
				}
				if seqEntropyWritten {
					writeSeqEntropy = false
				}
				sp += seqCount
			}
			// otherwise : do not compress yet, coalesce current sub-block with following one
		}
	}

	// write last block
	{
		litSize := len(literals) - lp
		decompressedSize := seqDecompressedSize(ss, sp, nbSeqs, litSize)
		cSize, litEntropyWritten, seqEntropyWritten, err := compressSubBlock(&nextCBlock.entropy, entropyMetadata, ss, sp, nbSeqs, literals[lp:], dst[op:], writeLitEntropy, writeSeqEntropy, lastBlock)
		if err != 0 {
			return 0, err // compressSubBlock failed
		}

		// update pointers, the nb of literals borrowed from next sequence must be preserved
		if cSize > 0 && cSize < decompressedSize {
			ip += decompressedSize
			op += cSize
			// Entropy only needs to be written once
			if litEntropyWritten {
				writeLitEntropy = false
			}
			if seqEntropyWritten {
				writeSeqEntropy = false
			}
			sp = nbSeqs
		}
	}

	if writeLitEntropy {
		// Literal entropy tables were never written
		nextCBlock.entropy.huf = prevCBlock.entropy.huf
	}
	if writeSeqEntropy && needSequenceEntropyTables(&entropyMetadata.fseMetadata) {
		// If we haven't written our entropy tables, then we've violated our contract and
		// must emit an uncompressed block.
		return 0, 0
	}

	if ip < len(src) {
		// some data left : last part of the block sent uncompressed
		cSize, err := noCompressBlock(dst[op:], src[ip:], lastBlock)
		if err != 0 {
			return 0, err // noCompressBlock failed
		}
		op += cSize
		// We have to regenerate the repcodes because we've skipped some sequences
		if sp < nbSeqs {
			rep := prevCBlock.rep
			for seq := range sp {
				litLength, _ := ss.getSequenceLength(seq)
				updateRep(&rep, ss.sequencesStart[seq].offBase, bool2u32(litLength == 0))
			}
			nextCBlock.rep = rep
		}
	}
	return op, 0
}

// compressSuperBlock is used to compress a super block when targetCBlockSize is
// being used. The given block will be compressed into multiple sub blocks that
// are around targetCBlockSize.
func (zc *CCtx) compressSuperBlock(dst, src []byte, lastBlock bool) (int, ErrorCode) {
	entropyMetadata := &zc.blockSplitCtx.entropyMetadata
	err := buildBlockEntropyStats(&zc.seqStore, &zc.blockState.prevCBlock.entropy, &zc.blockState.nextCBlock.entropy, &zc.appliedParams, entropyMetadata, zc.tmpWorkspace)
	if err != 0 {
		return 0, err
	}
	return compressSubBlock_multi(&zc.seqStore, zc.blockState.prevCBlock, zc.blockState.nextCBlock, entropyMetadata, &zc.appliedParams, dst, src, lastBlock, zc.tmpWorkspace)
}
