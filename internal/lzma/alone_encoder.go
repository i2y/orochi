// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/alone_encoder.c.

package lzma

import "encoding/binary"

const aloneHeaderSize = 1 + 4 + 8

const (
	aloneEncSeqHeader = iota
	aloneEncSeqCode
)

type aloneEncoderCoder struct {
	next      nextCoder
	sequence  int
	headerPos int
	header    [aloneHeaderSize]byte
}

func aloneEncode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*aloneEncoderCoder)
	for *outPos < outSize {
		switch coder.sequence {
		case aloneEncSeqHeader:
			bufcpy(coder.header[:], &coder.headerPos, aloneHeaderSize,
				out, outPos, outSize)
			if coder.headerPos < aloneHeaderSize {
				return OK
			}
			coder.sequence = aloneEncSeqCode
		case aloneEncSeqCode:
			return coder.next.code(coder.next.coder, in, inPos, inSize,
				out, outPos, outSize, action)
		default:
			return ProgError
		}
	}
	return OK
}

func aloneEncoderEnd(coderAny any) { coderAny.(*aloneEncoderCoder).next.endCoder() }

func aloneEncoderInit(next *nextCoder, options *OptionsLZMA) Ret {
	if funcKey(aloneEncoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(aloneEncoderInit)
	coder, _ := next.coder.(*aloneEncoderCoder)
	if coder == nil {
		coder = &aloneEncoderCoder{}
		next.coder = coder
		next.code = aloneEncode
		next.end = aloneEncoderEnd
		coder.next.reset()
	}
	coder.sequence = aloneEncSeqHeader
	coder.headerPos = 0
	if lzmaLCLPPBEncode(options, &coder.header[0]) {
		return OptionsError
	}
	if options.DictSize < DictSizeMin {
		return OptionsError
	}
	d := options.DictSize - 1
	d |= d >> 2
	d |= d >> 3
	d |= d >> 4
	d |= d >> 8
	d |= d >> 16
	if d != ^uint32(0) {
		d++
	}
	binary.LittleEndian.PutUint32(coder.header[1:], d)
	for i := 5; i < 13; i++ {
		coder.header[i] = 0xff
	}
	filters := []filterInfo{
		{id: FilterLZMA1, init: lzmaEncoderInit, options: options},
		{id: VLIUnknown},
	}
	return nextFilterInit(&coder.next, filters)
}

// AloneEncoder is lzma_alone_encoder.
func AloneEncoder(strm *Stream, options *OptionsLZMA) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return aloneEncoderInit(next, options)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
