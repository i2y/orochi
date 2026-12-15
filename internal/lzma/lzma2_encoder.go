// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lzma/lzma2_encoder.c.

package lzma

import "math"

const (
	lzma2ChunkMax               = 1 << 16
	lzma2UncompressedMax        = 1 << 21
	lzma2HeaderMax              = 6
	lzma2HeaderUncompressedSize = 3
)

const (
	lz2encSeqInit = iota
	lz2encSeqLZMAEncode
	lz2encSeqLZMACopy
	lz2encSeqUncompressedHeader
	lz2encSeqUncompressedCopy
)

type lzma2Encoder struct {
	sequence            int
	lzma                any
	optCur              OptionsLZMA
	needProperties      bool
	needStateReset      bool
	needDictionaryReset bool
	uncompressedSize    uint32
	compressedSize      int
	bufPos              int
	buf                 [lzma2HeaderMax + lzma2ChunkMax]byte
}

func lzma2HeaderLZMA(coder *lzma2Encoder) {
	var pos int
	if coder.needProperties {
		pos = 0
		if coder.needDictionaryReset {
			coder.buf[pos] = 0x80 + 3<<5
		} else {
			coder.buf[pos] = 0x80 + 2<<5
		}
	} else {
		pos = 1
		if coder.needStateReset {
			coder.buf[pos] = 0x80 + 1<<5
		} else {
			coder.buf[pos] = 0x80
		}
	}
	coder.bufPos = pos

	size := coder.uncompressedSize - 1
	coder.buf[pos] += byte(size >> 16)
	pos++
	coder.buf[pos] = byte(size >> 8)
	pos++
	coder.buf[pos] = byte(size)
	pos++

	size2 := uint32(coder.compressedSize - 1)
	coder.buf[pos] = byte(size2 >> 8)
	pos++
	coder.buf[pos] = byte(size2)
	pos++

	if coder.needProperties {
		lzmaLCLPPBEncode(&coder.optCur, &coder.buf[pos])
	}
	coder.needProperties = false
	coder.needStateReset = false
	coder.needDictionaryReset = false
	coder.compressedSize += lzma2HeaderMax
}

func lzma2HeaderUncompressed(coder *lzma2Encoder) {
	if coder.needDictionaryReset {
		coder.buf[0] = 1
	} else {
		coder.buf[0] = 2
	}
	coder.needDictionaryReset = false
	coder.buf[1] = byte((coder.uncompressedSize - 1) >> 8)
	coder.buf[2] = byte(coder.uncompressedSize - 1)
	coder.bufPos = 0
}

func lzma2Encode(coderAny any, mf *matchFinder, out []byte, outPos *int, outSize int) Ret {
	coder := coderAny.(*lzma2Encoder)

	for *outPos < outSize {
		switch coder.sequence {
		case lz2encSeqInit:
			if mf.unencoded() == 0 {
				if mf.action == Finish {
					out[*outPos] = 0
					*outPos++
				}
				if mf.action == Run {
					return OK
				}
				return StreamEnd
			}
			if coder.needStateReset {
				if ret := lzmaEncoderReset(coder.lzma.(*lzma1Encoder), &coder.optCur); ret != OK {
					return ret
				}
			}
			coder.uncompressedSize = 0
			coder.compressedSize = 0
			coder.sequence = lz2encSeqLZMAEncode
			fallthrough

		case lz2encSeqLZMAEncode:
			left := uint32(lzma2UncompressedMax) - coder.uncompressedSize
			var limit uint32
			if left < mf.matchLenMax {
				limit = 0
			} else {
				limit = mf.readPos - mf.readAhead + left - mf.matchLenMax
			}
			readStart := mf.readPos - mf.readAhead
			ret := lzmaEncodeCore(coder.lzma.(*lzma1Encoder), mf,
				coder.buf[lzma2HeaderMax:], &coder.compressedSize, lzma2ChunkMax, limit)
			coder.uncompressedSize += mf.readPos - mf.readAhead - readStart
			if ret != StreamEnd {
				return OK
			}

			if uint32(coder.compressedSize) >= coder.uncompressedSize {
				coder.uncompressedSize += mf.readAhead
				mf.readAhead = 0
				if coder.uncompressedSize > lzma2ChunkMax {
					coder.compressedSize = int(coder.uncompressedSize - lzma2ChunkMax)
					coder.uncompressedSize = lzma2ChunkMax
				} else {
					coder.compressedSize = 0
				}
				lzma2HeaderUncompressed(coder)
				coder.needStateReset = true
				coder.sequence = lz2encSeqUncompressedHeader
				break
			}

			lzma2HeaderLZMA(coder)
			coder.sequence = lz2encSeqLZMACopy
			fallthrough

		case lz2encSeqLZMACopy:
			bufcpy(coder.buf[:], &coder.bufPos, coder.compressedSize,
				out, outPos, outSize)
			if coder.bufPos != coder.compressedSize {
				return OK
			}
			coder.sequence = lz2encSeqInit

		case lz2encSeqUncompressedHeader:
			bufcpy(coder.buf[:], &coder.bufPos, lzma2HeaderUncompressedSize,
				out, outPos, outSize)
			if coder.bufPos != lzma2HeaderUncompressedSize {
				return OK
			}
			coder.sequence = lz2encSeqUncompressedCopy
			fallthrough

		case lz2encSeqUncompressedCopy:
			mfRead(mf, out, outPos, outSize, coder.compressedSize, &coder.uncompressedSize)
			if coder.uncompressedSize != 0 {
				return OK
			}
			if coder.compressedSize > 0 {
				coder.uncompressedSize = uint32(coder.compressedSize)
				coder.compressedSize = 0
				lzma2HeaderUncompressed(coder)
				coder.sequence = lz2encSeqUncompressedHeader
			} else {
				coder.sequence = lz2encSeqInit
			}
		}
	}
	return OK
}

func lzma2EncoderEnd(coderAny any) {}

func lzma2EncoderOptionsUpdate(coderAny any, filter *Filter) Ret {
	coder := coderAny.(*lzma2Encoder)
	if filter.Options == nil || coder.sequence != lz2encSeqInit {
		return ProgError
	}
	opt, ok := filter.Options.(*OptionsLZMA)
	if !ok || opt == nil {
		return ProgError
	}
	if coder.optCur.LC != opt.LC || coder.optCur.LP != opt.LP || coder.optCur.PB != opt.PB {
		if opt.LC > LCLPMax || opt.LP > LCLPMax || opt.LC+opt.LP > LCLPMax || opt.PB > PBMax {
			return OptionsError
		}
		coder.optCur.LC = opt.LC
		coder.optCur.LP = opt.LP
		coder.optCur.PB = opt.PB
		coder.needProperties = true
		coder.needStateReset = true
	}
	return OK
}

func lzma2EncoderInitLZ(lz *lzEncoder, id uint64, optionsAny any, lzOptions *lzOptions) Ret {
	options, ok := optionsAny.(*OptionsLZMA)
	if !ok || options == nil {
		return ProgError
	}
	coder, _ := lz.coder.(*lzma2Encoder)
	if coder == nil {
		coder = &lzma2Encoder{}
		lz.coder = coder
		lz.code = lzma2Encode
		lz.end = lzma2EncoderEnd
		lz.optionsUpdate = lzma2EncoderOptionsUpdate
	}
	coder.optCur = *options
	coder.sequence = lz2encSeqInit
	coder.needProperties = true
	coder.needStateReset = false
	coder.needDictionaryReset = coder.optCur.PresetDict == nil || coder.optCur.PresetDictSize == 0
	if ret := lzmaEncoderCreate(&coder.lzma, FilterLZMA2, &coder.optCur, lzOptions); ret != OK {
		return ret
	}
	if lzOptions.beforeSize+lzOptions.dictSize < lzma2ChunkMax+lzOptions.afterSize {
		lzOptions.beforeSize = lzma2ChunkMax + lzOptions.afterSize - lzOptions.dictSize
	}
	return OK
}

func lzma2EncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return lzEncoderInit(next, filters, lzma2EncoderInitLZ)
}

func lzma2EncoderMemusage(options any) uint64 {
	usage := lzmaEncoderMemusage(options)
	if usage == math.MaxUint64 {
		return math.MaxUint64
	}
	return 80<<10 + usage
}

func lzma2PropsEncode(optionsAny any, out []byte) Ret {
	options, ok := optionsAny.(*OptionsLZMA)
	if !ok || options == nil {
		return ProgError
	}
	d := max(options.DictSize, DictSizeMin)
	d--
	d |= d >> 2
	d |= d >> 3
	d |= d >> 4
	d |= d >> 8
	d |= d >> 16
	if d == math.MaxUint32 {
		out[0] = 40
	} else {
		out[0] = byte(getDistSlot(d+1) - 24)
	}
	return OK
}

func lzma2BlockSize(optionsAny any) uint64 {
	options, ok := optionsAny.(*OptionsLZMA)
	if !ok || !isEncDictSizeValid(options.DictSize) {
		return math.MaxUint64
	}
	return max(uint64(options.DictSize)*3, uint64(1)<<20)
}
