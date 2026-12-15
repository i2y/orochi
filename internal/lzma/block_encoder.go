// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/block_encoder.c.

package lzma

const (
	blockEncSeqCode = iota
	blockEncSeqPadding
	blockEncSeqCheck
)

type blockEncoderCoder struct {
	next             nextCoder
	block            *Block
	sequence         int
	compressedSize   uint64
	uncompressedSize uint64
	pos              int
	check            checkState
}

func blockEncode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*blockEncoderCoder)
	if VLIMax-coder.uncompressedSize < uint64(inSize-*inPos) {
		return DataError
	}

	switch coder.sequence {
	case blockEncSeqCode:
		inStart := *inPos
		outStart := *outPos
		ret := coder.next.code(coder.next.coder, in, inPos, inSize,
			out, outPos, outSize, action)
		inUsed := *inPos - inStart
		outUsed := *outPos - outStart
		if compressedSizeMax-coder.compressedSize < uint64(outUsed) {
			return DataError
		}
		coder.compressedSize += uint64(outUsed)
		coder.uncompressedSize += uint64(inUsed)
		if inUsed > 0 {
			coder.check.update(coder.block.Check, in[inStart:*inPos])
		}
		if ret != StreamEnd || action == SyncFlush {
			return ret
		}
		coder.block.CompressedSize = coder.compressedSize
		coder.block.UncompressedSize = coder.uncompressedSize
		coder.sequence = blockEncSeqPadding
		fallthrough

	case blockEncSeqPadding:
		for coder.compressedSize&3 != 0 {
			if *outPos >= outSize {
				return OK
			}
			out[*outPos] = 0
			*outPos++
			coder.compressedSize++
		}
		if coder.block.Check == CheckNone {
			return StreamEnd
		}
		coder.check.finish(coder.block.Check)
		coder.sequence = blockEncSeqCheck
		fallthrough

	case blockEncSeqCheck:
		checkSize := int(CheckSize(coder.block.Check))
		bufcpy(coder.check.buf[:], &coder.pos, checkSize, out, outPos, outSize)
		if coder.pos < checkSize {
			return OK
		}
		copy(coder.block.RawCheck[:], coder.check.buf[:checkSize])
		return StreamEnd
	}
	return ProgError
}

func blockEncoderEnd(coderAny any) { coderAny.(*blockEncoderCoder).next.endCoder() }

func blockEncoderUpdate(coderAny any, filters, reversedFilters []Filter) Ret {
	coder := coderAny.(*blockEncoderCoder)
	if coder.sequence != blockEncSeqCode {
		return ProgError
	}
	return nextFilterUpdate(&coder.next, reversedFilters)
}

func blockEncoderInit(next *nextCoder, block *Block) Ret {
	if funcKey(blockEncoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(blockEncoderInit)
	if block == nil {
		return ProgError
	}
	if block.Version > 1 {
		return OptionsError
	}
	if block.Check < 0 || block.Check > CheckIDMax {
		return ProgError
	}
	if !CheckIsSupported(block.Check) {
		return UnsupportedCheck
	}

	coder, _ := next.coder.(*blockEncoderCoder)
	if coder == nil {
		coder = &blockEncoderCoder{}
		next.coder = coder
		next.code = blockEncode
		next.end = blockEncoderEnd
		next.update = blockEncoderUpdate
		coder.next.reset()
	}
	coder.sequence = blockEncSeqCode
	coder.block = block
	coder.compressedSize = 0
	coder.uncompressedSize = 0
	coder.pos = 0
	coder.check.init(block.Check)
	return rawCoderInit(&coder.next, block.Filters, true)
}

// BlockEncoder is lzma_block_encoder.
func BlockEncoder(strm *Stream, block *Block) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return blockEncoderInit(next, block)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[SyncFlush] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
