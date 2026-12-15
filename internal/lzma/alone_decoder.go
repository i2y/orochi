// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/alone_decoder.c.

package lzma

const (
	aloneSeqProperties = iota
	aloneSeqDictionarySize
	aloneSeqUncompressedSize
	aloneSeqCoderInit
	aloneSeqCode
)

type aloneCoder struct {
	next             nextCoder
	sequence         int
	picky            bool
	pos              int
	uncompressedSize uint64
	memlimit         uint64
	memusage         uint64
	options          OptionsLZMA
}

func aloneDecode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*aloneCoder)

	for *outPos < outSize && (coder.sequence == aloneSeqCode || *inPos < inSize) {
		switch coder.sequence {
		case aloneSeqProperties:
			if lzmaLCLPPBDecode(&coder.options, in[*inPos]) {
				return FormatError
			}
			coder.sequence = aloneSeqDictionarySize
			*inPos++

		case aloneSeqDictionarySize:
			coder.options.DictSize |= uint32(in[*inPos]) << (uint(coder.pos) * 8)
			coder.pos++
			if coder.pos == 4 {
				if coder.picky && coder.options.DictSize != ^uint32(0) {
					d := coder.options.DictSize - 1
					d |= d >> 2
					d |= d >> 3
					d |= d >> 4
					d |= d >> 8
					d |= d >> 16
					d++
					if d != coder.options.DictSize {
						return FormatError
					}
				}
				coder.pos = 0
				coder.sequence = aloneSeqUncompressedSize
			}
			*inPos++

		case aloneSeqUncompressedSize:
			coder.uncompressedSize |= uint64(in[*inPos]) << (uint(coder.pos) * 8)
			*inPos++
			coder.pos++
			if coder.pos < 8 {
				break
			}
			if coder.picky && coder.uncompressedSize != VLIUnknown &&
				coder.uncompressedSize >= uint64(1)<<38 {
				return FormatError
			}
			coder.options.ExtFlags = 1 // LZMA_LZMA1EXT_ALLOW_EOPM
			coder.options.ExtSizeLow = uint32(coder.uncompressedSize)
			coder.options.ExtSizeHigh = uint32(coder.uncompressedSize >> 32)
			coder.memusage = lzmaDecoderMemusageNoCheck(&coder.options) + memusageBase
			coder.pos = 0
			coder.sequence = aloneSeqCoderInit
			fallthrough

		case aloneSeqCoderInit:
			if coder.memusage > coder.memlimit {
				return MemlimitError
			}
			filters := []filterInfo{
				{id: FilterLZMA1EXT, init: lzmaDecoderInit, options: &coder.options},
				{id: VLIUnknown},
			}
			ret := nextFilterInit(&coder.next, filters)
			if ret != OK {
				coder.next.endCoder()
				return ret
			}
			coder.sequence = aloneSeqCode

		case aloneSeqCode:
			return coder.next.code(coder.next.coder, in, inPos, inSize,
				out, outPos, outSize, action)
		default:
			return ProgError
		}
	}
	return OK
}

func aloneDecoderEnd(coderAny any) {
	coderAny.(*aloneCoder).next.endCoder()
}

func aloneDecoderMemconfig(coderAny any, memusage, oldMemlimit *uint64, newMemlimit uint64) Ret {
	coder := coderAny.(*aloneCoder)
	*memusage = coder.memusage
	*oldMemlimit = coder.memlimit
	if newMemlimit != 0 {
		if newMemlimit < coder.memusage {
			return MemlimitError
		}
		coder.memlimit = newMemlimit
	}
	return OK
}

func aloneDecoderInit(next *nextCoder, memlimit uint64, picky bool) Ret {
	if funcKey(aloneDecoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(aloneDecoderInit)

	coder, _ := next.coder.(*aloneCoder)
	if coder == nil {
		coder = &aloneCoder{memusage: memusageBase}
		next.coder = coder
		next.code = aloneDecode
		next.end = aloneDecoderEnd
		next.memconfig = aloneDecoderMemconfig
		coder.next.reset()
	}
	if coder.memusage > memlimit {
		coder.next.endCoder()
		coder.memusage = memusageBase
	}
	coder.sequence = aloneSeqProperties
	coder.picky = picky
	coder.pos = 0
	coder.options.DictSize = 0
	coder.options.PresetDict = nil
	coder.options.PresetDictSize = 0
	coder.uncompressedSize = 0
	coder.memlimit = max(uint64(1), memlimit)
	return OK
}

// AloneDecoder is lzma_alone_decoder.
func AloneDecoder(strm *Stream, memlimit uint64) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return aloneDecoderInit(next, memlimit, false)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
