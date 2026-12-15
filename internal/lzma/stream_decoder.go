// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/stream_decoder.c.

package lzma

import "math"

const (
	streamSeqStreamHeader = iota
	streamSeqBlockHeader
	streamSeqBlockInit
	streamSeqBlockRun
	streamSeqIndex
	streamSeqStreamFooter
	streamSeqStreamPadding
)

type streamDecoderCoder struct {
	sequence             int
	blockDecoder         nextCoder
	blockOptions         Block
	blockFilters         [FiltersMax + 1]Filter
	streamFlags          StreamFlags
	indexHash            *indexHash
	memlimit             uint64
	memusage             uint64
	tellNoCheck          bool
	tellUnsupportedCheck bool
	tellAnyCheck         bool
	ignoreCheck          bool
	concatenated         bool
	firstStream          bool
	pos                  int
	buffer               [BlockHeaderSizeMax]byte
}

func (coder *streamDecoderCoder) reset() {
	coder.indexHash = indexHashInit(coder.indexHash)
	coder.sequence = streamSeqStreamHeader
	coder.pos = 0
}

func streamDecode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*streamDecoderCoder)

	for {
		switch coder.sequence {
		case streamSeqStreamHeader:
			bufcpy(in, inPos, inSize, coder.buffer[:], &coder.pos, StreamHeaderSize)
			if coder.pos < StreamHeaderSize {
				return OK
			}
			coder.pos = 0
			ret := streamHeaderDecode(&coder.streamFlags, coder.buffer[:StreamHeaderSize])
			if ret != OK {
				if ret == FormatError && !coder.firstStream {
					return DataError
				}
				return ret
			}
			coder.firstStream = false
			coder.blockOptions.Check = coder.streamFlags.Check
			coder.sequence = streamSeqBlockHeader

			if coder.tellNoCheck && coder.streamFlags.Check == CheckNone {
				return NoCheck
			}
			if coder.tellUnsupportedCheck && !CheckIsSupported(coder.streamFlags.Check) {
				return UnsupportedCheck
			}
			if coder.tellAnyCheck {
				return GetCheck
			}
			fallthrough

		case streamSeqBlockHeader:
			if *inPos >= inSize {
				return OK
			}
			if coder.pos == 0 {
				if in[*inPos] == indexIndicator {
					coder.sequence = streamSeqIndex
					break
				}
				coder.blockOptions.HeaderSize = blockHeaderSizeDecode(in[*inPos])
			}
			bufcpy(in, inPos, inSize, coder.buffer[:], &coder.pos, int(coder.blockOptions.HeaderSize))
			if coder.pos < int(coder.blockOptions.HeaderSize) {
				return OK
			}
			coder.pos = 0
			coder.sequence = streamSeqBlockInit
			fallthrough

		case streamSeqBlockInit:
			coder.blockOptions.Version = 1
			coder.blockOptions.Filters = coder.blockFilters[:]
			for i := range coder.blockFilters {
				coder.blockFilters[i] = Filter{ID: VLIUnknown}
			}

			if ret := blockHeaderDecode(&coder.blockOptions, coder.buffer[:coder.blockOptions.HeaderSize]); ret != OK {
				return ret
			}
			coder.blockOptions.IgnoreCheck = coder.ignoreCheck

			memusage := rawCoderMemusage(coder.blockOptions.Filters, false)
			var ret Ret
			if memusage == math.MaxUint64 {
				ret = OptionsError
			} else {
				coder.memusage = memusage
				if memusage > coder.memlimit {
					ret = MemlimitError
				} else {
					ret = blockDecoderInit(&coder.blockDecoder, &coder.blockOptions)
				}
			}
			coder.blockOptions.Filters = nil
			if ret != OK {
				return ret
			}
			coder.sequence = streamSeqBlockRun
			fallthrough

		case streamSeqBlockRun:
			ret := coder.blockDecoder.code(coder.blockDecoder.coder,
				in, inPos, inSize, out, outPos, outSize, action)
			if ret != StreamEnd {
				return ret
			}
			if ret := coder.indexHash.append(blockUnpaddedSize(&coder.blockOptions),
				coder.blockOptions.UncompressedSize); ret != OK {
				return ret
			}
			coder.sequence = streamSeqBlockHeader

		case streamSeqIndex:
			if *inPos >= inSize {
				return OK
			}
			ret := coder.indexHash.decode(in, inPos, inSize)
			if ret != StreamEnd {
				return ret
			}
			coder.sequence = streamSeqStreamFooter
			fallthrough

		case streamSeqStreamFooter:
			bufcpy(in, inPos, inSize, coder.buffer[:], &coder.pos, StreamHeaderSize)
			if coder.pos < StreamHeaderSize {
				return OK
			}
			coder.pos = 0

			var footerFlags StreamFlags
			ret := streamFooterDecode(&footerFlags, coder.buffer[:StreamHeaderSize])
			if ret != OK {
				if ret == FormatError {
					return DataError
				}
				return ret
			}
			if coder.indexHash.size() != footerFlags.BackwardSize {
				return DataError
			}
			if ret := streamFlagsCompare(&coder.streamFlags, &footerFlags); ret != OK {
				return ret
			}
			if !coder.concatenated {
				return StreamEnd
			}
			coder.sequence = streamSeqStreamPadding
			fallthrough

		case streamSeqStreamPadding:
			for {
				if *inPos >= inSize {
					if action != Finish {
						return OK
					}
					if coder.pos == 0 {
						return StreamEnd
					}
					return DataError
				}
				if in[*inPos] != 0 {
					break
				}
				*inPos++
				coder.pos = (coder.pos + 1) & 3
			}
			if coder.pos != 0 {
				*inPos++
				return DataError
			}
			coder.reset()
		default:
			return ProgError
		}
	}
}

func streamDecoderEnd(coderAny any) {
	coder := coderAny.(*streamDecoderCoder)
	coder.blockDecoder.endCoder()
}

func streamDecoderGetCheck(coderAny any) Check {
	return coderAny.(*streamDecoderCoder).streamFlags.Check
}

func streamDecoderMemconfig(coderAny any, memusage, oldMemlimit *uint64, newMemlimit uint64) Ret {
	coder := coderAny.(*streamDecoderCoder)
	*memusage = coder.memusage
	*oldMemlimit = coder.memlimit
	if newMemlimit != 0 {
		if newMemlimit < *memusage {
			return MemlimitError
		}
		coder.memlimit = newMemlimit
	}
	return OK
}

func streamDecoderInit(next *nextCoder, memlimit uint64, flags uint32) Ret {
	if funcKey(streamDecoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(streamDecoderInit)
	if flags&^supportedFlags != 0 {
		return OptionsError
	}

	coder, _ := next.coder.(*streamDecoderCoder)
	if coder == nil {
		coder = &streamDecoderCoder{memusage: memusageBase}
		next.coder = coder
		next.code = streamDecode
		next.end = streamDecoderEnd
		next.getCheck = streamDecoderGetCheck
		next.memconfig = streamDecoderMemconfig
		coder.blockDecoder.reset()
	}

	if coder.memusage > memlimit {
		coder.blockDecoder.endCoder()
		coder.memusage = memusageBase
	}
	coder.memlimit = max(uint64(1), memlimit)
	coder.tellNoCheck = flags&TellNoCheck != 0
	coder.tellUnsupportedCheck = flags&TellUnsupportedCheck != 0
	coder.tellAnyCheck = flags&TellAnyCheck != 0
	coder.ignoreCheck = flags&IgnoreCheck != 0
	coder.concatenated = flags&Concatenated != 0
	coder.firstStream = true
	coder.reset()
	return OK
}

// StreamDecoder is lzma_stream_decoder.
func StreamDecoder(strm *Stream, memlimit uint64, flags uint32) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return streamDecoderInit(next, memlimit, flags)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
