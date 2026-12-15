// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lzma/lzma2_decoder.c.

package lzma

const (
	lz2seqControl = iota
	lz2seqUncompressed1
	lz2seqUncompressed2
	lz2seqCompressed0
	lz2seqCompressed1
	lz2seqProperties
	lz2seqLZMA
	lz2seqCopy
)

type lzma2Decoder struct {
	sequence            int
	nextSequence        int
	lzma                lzDecoder
	uncompressedSize    int
	compressedSize      int
	needProperties      bool
	needDictionaryReset bool
	options             OptionsLZMA
}

func lzma2Decode(coderAny any, d *dict, in []byte, inPos *int, inSize int) Ret {
	coder := coderAny.(*lzma2Decoder)

	for *inPos < inSize || coder.sequence == lz2seqLZMA {
		switch coder.sequence {
		case lz2seqControl:
			control := uint32(in[*inPos])
			*inPos++

			if control == 0x00 {
				return StreamEnd
			}
			if control >= 0xe0 || control == 1 {
				coder.needProperties = true
				coder.needDictionaryReset = true
			} else if coder.needDictionaryReset {
				return DataError
			}

			if control >= 0x80 {
				coder.uncompressedSize = int(control&0x1f) << 16
				coder.sequence = lz2seqUncompressed1

				if control >= 0xc0 {
					coder.needProperties = false
					coder.nextSequence = lz2seqProperties
				} else if coder.needProperties {
					return DataError
				} else {
					coder.nextSequence = lz2seqLZMA
					if control >= 0xa0 {
						coder.lzma.reset(coder.lzma.coder, &coder.options)
					}
				}
			} else {
				if control > 2 {
					return DataError
				}
				coder.sequence = lz2seqCompressed0
				coder.nextSequence = lz2seqCopy
			}

			if coder.needDictionaryReset {
				coder.needDictionaryReset = false
				d.resetNeeded()
				return OK
			}

		case lz2seqUncompressed1:
			coder.uncompressedSize += int(in[*inPos]) << 8
			*inPos++
			coder.sequence = lz2seqUncompressed2

		case lz2seqUncompressed2:
			coder.uncompressedSize += int(in[*inPos]) + 1
			*inPos++
			coder.sequence = lz2seqCompressed0
			coder.lzma.setUncompressed(coder.lzma.coder,
				uint64(coder.uncompressedSize), false)

		case lz2seqCompressed0:
			coder.compressedSize = int(in[*inPos]) << 8
			*inPos++
			coder.sequence = lz2seqCompressed1

		case lz2seqCompressed1:
			coder.compressedSize += int(in[*inPos]) + 1
			*inPos++
			coder.sequence = coder.nextSequence

		case lz2seqProperties:
			if lzmaLCLPPBDecode(&coder.options, in[*inPos]) {
				return DataError
			}
			*inPos++
			coder.lzma.reset(coder.lzma.coder, &coder.options)
			coder.sequence = lz2seqLZMA

		case lz2seqLZMA:
			inStart := *inPos
			inLimit := *inPos + min(inSize-*inPos, coder.compressedSize+1)
			ret := coder.lzma.code(coder.lzma.coder, d, in, inPos, inLimit)
			inUsed := *inPos - inStart
			if inUsed > coder.compressedSize {
				return DataError
			}
			coder.compressedSize -= inUsed
			if ret != StreamEnd {
				return ret
			}
			if coder.compressedSize != 0 {
				return DataError
			}
			coder.sequence = lz2seqControl

		case lz2seqCopy:
			d.write(in, inPos, inSize, &coder.compressedSize)
			if coder.compressedSize != 0 {
				return OK
			}
			coder.sequence = lz2seqControl

		default:
			return ProgError
		}
	}
	return OK
}

func lzma2DecoderEnd(coderAny any) {
	coder := coderAny.(*lzma2Decoder)
	if coder.lzma.end != nil {
		coder.lzma.end(coder.lzma.coder)
	}
}

func lzma2DecoderInitLZ(lz *lzDecoder, id uint64, optionsAny any, lzOptions *lzOptions) Ret {
	options := optionsAny.(*OptionsLZMA)
	coder, _ := lz.coder.(*lzma2Decoder)
	if coder == nil {
		coder = &lzma2Decoder{}
		lz.coder = coder
		lz.code = lzma2Decode
		lz.end = lzma2DecoderEnd
	}
	coder.sequence = lz2seqControl
	coder.needProperties = true
	coder.needDictionaryReset = len(options.PresetDict) == 0 || options.PresetDictSize == 0
	return lzmaDecoderCreate(&coder.lzma, options, lzOptions)
}

func lzma2DecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return lzDecoderInit(next, filters, lzma2DecoderInitLZ)
}

func lzma2DecoderMemusage(options any) uint64 {
	// sizeof(lzma_lzma2_coder) is 184 bytes on a 64-bit target.
	return 184 + lzmaDecoderMemusageNoCheck(options)
}

func lzma2PropsDecode(props []byte) (any, Ret) {
	if len(props) != 1 || props[0]&0xc0 != 0 || props[0] > 40 {
		return nil, OptionsError
	}
	opt := &OptionsLZMA{}
	if props[0] == 40 {
		opt.DictSize = ^uint32(0)
	} else {
		opt.DictSize = 2 | uint32(props[0]&1)
		opt.DictSize <<= uint(props[0]/2 + 11)
	}
	return opt, OK
}
