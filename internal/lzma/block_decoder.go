// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/block_decoder.c.

package lzma

const (
	blockSeqCode = iota
	blockSeqPadding
	blockSeqCheck
)

type blockCoder struct {
	sequence          int
	next              nextCoder
	block             *Block
	compressedSize    uint64
	uncompressedSize  uint64
	compressedLimit   uint64
	uncompressedLimit uint64
	checkPos          int
	check             checkState
	ignoreCheck       bool
}

func isSizeValid(size, reference uint64) bool {
	return reference == VLIUnknown || reference == size
}

func limitInt(available int, remaining uint64) int {
	if uint64(available) < remaining {
		return available
	}
	return int(remaining)
}

func blockDecode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*blockCoder)

	switch coder.sequence {
	case blockSeqCode:
		inStart := *inPos
		outStart := *outPos

		inStop := *inPos + limitInt(inSize-*inPos, coder.compressedLimit-coder.compressedSize)
		outStop := *outPos + limitInt(outSize-*outPos, coder.uncompressedLimit-coder.uncompressedSize)

		ret := coder.next.code(coder.next.coder, in, inPos, inStop,
			out, outPos, outStop, action)

		inUsed := *inPos - inStart
		outUsed := *outPos - outStart
		coder.compressedSize += uint64(inUsed)
		coder.uncompressedSize += uint64(outUsed)

		if ret == OK {
			compDone := coder.compressedSize == coder.block.CompressedSize
			uncompDone := coder.uncompressedSize == coder.block.UncompressedSize
			if compDone && uncompDone {
				return DataError
			}
			if compDone && *outPos < outSize {
				return DataError
			}
			if uncompDone && *inPos < inSize {
				return DataError
			}
		}

		if !coder.ignoreCheck && outUsed > 0 {
			coder.check.update(coder.block.Check, out[outStart:*outPos])
		}

		if ret != StreamEnd {
			return ret
		}

		if !isSizeValid(coder.compressedSize, coder.block.CompressedSize) ||
			!isSizeValid(coder.uncompressedSize, coder.block.UncompressedSize) {
			return DataError
		}
		coder.block.CompressedSize = coder.compressedSize
		coder.block.UncompressedSize = coder.uncompressedSize
		coder.sequence = blockSeqPadding
		fallthrough

	case blockSeqPadding:
		for coder.compressedSize&3 != 0 {
			if *inPos >= inSize {
				return OK
			}
			coder.compressedSize++
			if in[*inPos] != 0 {
				*inPos++
				return DataError
			}
			*inPos++
		}

		if coder.block.Check == CheckNone {
			return StreamEnd
		}
		if !coder.ignoreCheck {
			coder.check.finish(coder.block.Check)
		}
		coder.sequence = blockSeqCheck
		fallthrough

	case blockSeqCheck:
		checkSize := int(CheckSize(coder.block.Check))
		bufcpy(in, inPos, inSize, coder.block.RawCheck[:], &coder.checkPos, checkSize)
		if coder.checkPos < checkSize {
			return OK
		}
		if !coder.ignoreCheck && CheckIsSupported(coder.block.Check) {
			for i := 0; i < checkSize; i++ {
				if coder.block.RawCheck[i] != coder.check.buf[i] {
					return DataError
				}
			}
		}
		return StreamEnd
	}
	return ProgError
}

func blockCoderEnd(coderAny any) {
	coder := coderAny.(*blockCoder)
	coder.next.endCoder()
}

func blockDecoderInit(next *nextCoder, block *Block) Ret {
	if funcKey(blockDecoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(blockDecoderInit)

	if blockUnpaddedSize(block) == 0 || !vliIsValid(block.UncompressedSize) {
		return ProgError
	}

	coder, _ := next.coder.(*blockCoder)
	if coder == nil {
		coder = &blockCoder{}
		next.coder = coder
		next.code = blockDecode
		next.end = blockCoderEnd
		coder.next.reset()
	}

	coder.sequence = blockSeqCode
	coder.block = block
	coder.compressedSize = 0
	coder.uncompressedSize = 0
	if block.CompressedSize == VLIUnknown {
		coder.compressedLimit = (VLIMax &^ 3) - uint64(block.HeaderSize) - uint64(CheckSize(block.Check))
	} else {
		coder.compressedLimit = block.CompressedSize
	}
	if block.UncompressedSize == VLIUnknown {
		coder.uncompressedLimit = VLIMax
	} else {
		coder.uncompressedLimit = block.UncompressedSize
	}
	coder.checkPos = 0
	coder.check.init(block.Check)
	coder.ignoreCheck = block.Version >= 1 && block.IgnoreCheck

	return rawCoderInit(&coder.next, block.Filters, false)
}

// BlockDecoder is lzma_block_decoder.
func BlockDecoder(strm *Stream, block *Block) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return blockDecoderInit(next, block)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
