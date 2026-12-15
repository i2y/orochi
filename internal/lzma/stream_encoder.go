// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/stream_encoder.c.

package lzma

const (
	streamEncSeqStreamHeader = iota
	streamEncSeqBlockInit
	streamEncSeqBlockHeader
	streamEncSeqBlockEncode
	streamEncSeqIndexEncode
	streamEncSeqStreamFooter
)

type streamEncoderCoder struct {
	sequence                  int
	blockEncoderIsInitialized bool
	blockEncoder              nextCoder
	blockOptions              Block
	filters                   [FiltersMax + 1]Filter
	indexEncoder              nextCoder
	index                     *index
	bufferPos                 int
	bufferSize                int
	buffer                    [BlockHeaderSizeMax]byte
}

func streamBlockEncoderInit(coder *streamEncoderCoder) Ret {
	coder.blockOptions.CompressedSize = VLIUnknown
	coder.blockOptions.UncompressedSize = VLIUnknown
	if ret := blockHeaderSize(&coder.blockOptions); ret != OK {
		return ret
	}
	return blockEncoderInit(&coder.blockEncoder, &coder.blockOptions)
}

func streamEncode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*streamEncoderCoder)

	for *outPos < outSize {
		switch coder.sequence {
		case streamEncSeqStreamHeader, streamEncSeqBlockHeader, streamEncSeqStreamFooter:
			bufcpy(coder.buffer[:], &coder.bufferPos, coder.bufferSize,
				out, outPos, outSize)
			if coder.bufferPos < coder.bufferSize {
				return OK
			}
			if coder.sequence == streamEncSeqStreamFooter {
				return StreamEnd
			}
			coder.bufferPos = 0
			coder.sequence++

		case streamEncSeqBlockInit:
			if *inPos == inSize {
				if action != Finish {
					if action == Run {
						return OK
					}
					return StreamEnd
				}
				if ret := indexEncoderInit(&coder.indexEncoder, coder.index); ret != OK {
					return ret
				}
				coder.sequence = streamEncSeqIndexEncode
				break
			}

			if !coder.blockEncoderIsInitialized {
				if ret := streamBlockEncoderInit(coder); ret != OK {
					return ret
				}
			}
			coder.blockEncoderIsInitialized = false
			if blockHeaderEncode(&coder.blockOptions, coder.buffer[:]) != OK {
				return ProgError
			}
			coder.bufferSize = int(coder.blockOptions.HeaderSize)
			coder.sequence = streamEncSeqBlockHeader

		case streamEncSeqBlockEncode:
			convert := [...]Action{Run, SyncFlush, Finish, Finish, Finish}
			ret := coder.blockEncoder.code(coder.blockEncoder.coder,
				in, inPos, inSize, out, outPos, outSize, convert[action])
			if ret != StreamEnd || action == SyncFlush {
				return ret
			}
			unpadded := blockUnpaddedSize(&coder.blockOptions)
			if ret := coder.index.append(unpadded, coder.blockOptions.UncompressedSize); ret != OK {
				return ret
			}
			coder.sequence = streamEncSeqBlockInit

		case streamEncSeqIndexEncode:
			ret := coder.indexEncoder.code(coder.indexEncoder.coder,
				nil, nil, 0, out, outPos, outSize, Run)
			if ret != StreamEnd {
				return ret
			}
			streamFlags := StreamFlags{Version: 0, BackwardSize: coder.index.size(), Check: coder.blockOptions.Check}
			if streamFooterEncode(&streamFlags, coder.buffer[:StreamHeaderSize]) != OK {
				return ProgError
			}
			coder.bufferSize = StreamHeaderSize
			coder.sequence = streamEncSeqStreamFooter

		default:
			return ProgError
		}
	}
	return OK
}

func streamEncoderEnd(coderAny any) {
	coder := coderAny.(*streamEncoderCoder)
	coder.blockEncoder.endCoder()
	coder.indexEncoder.endCoder()
}

func streamEncoderUpdate(coderAny any, filters, reversedFilters []Filter) Ret {
	coder := coderAny.(*streamEncoderCoder)
	var temp [FiltersMax + 1]Filter
	copy(temp[:], filters)
	for i := len(filters); i < len(temp); i++ {
		temp[i] = Filter{ID: VLIUnknown}
	}

	var ret Ret
	if coder.sequence <= streamEncSeqBlockInit {
		coder.blockEncoderIsInitialized = false
		oldFilters := coder.blockOptions.Filters
		coder.blockOptions.Filters = temp[:]
		ret = streamBlockEncoderInit(coder)
		coder.blockOptions.Filters = oldFilters
		if ret != OK {
			return ret
		}
		coder.blockEncoderIsInitialized = true
	} else if coder.sequence <= streamEncSeqBlockEncode {
		ret = coder.blockEncoder.update(coder.blockEncoder.coder, filters, reversedFilters)
		if ret != OK {
			return ret
		}
	} else {
		return ProgError
	}
	coder.filters = temp
	coder.blockOptions.Filters = coder.filters[:]
	return OK
}

func streamEncoderInit(next *nextCoder, filters []Filter, check Check) Ret {
	if funcKey(streamEncoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(streamEncoderInit)
	if len(filters) == 0 {
		return ProgError
	}

	coder, _ := next.coder.(*streamEncoderCoder)
	if coder == nil {
		coder = &streamEncoderCoder{}
		next.coder = coder
		next.code = streamEncode
		next.end = streamEncoderEnd
		next.update = streamEncoderUpdate
		coder.filters[0].ID = VLIUnknown
		coder.blockEncoder.reset()
		coder.indexEncoder.reset()
	}
	coder.sequence = streamEncSeqStreamHeader
	coder.blockOptions.Version = 0
	coder.blockOptions.Check = check
	coder.index = &index{}
	streamFlags := StreamFlags{Version: 0, Check: check}
	if ret := streamHeaderEncode(&streamFlags, coder.buffer[:StreamHeaderSize]); ret != OK {
		return ret
	}
	coder.bufferPos = 0
	coder.bufferSize = StreamHeaderSize
	return streamEncoderUpdate(coder, filters, nil)
}

// StreamEncoder is lzma_stream_encoder.
func StreamEncoder(strm *Stream, filters []Filter, check Check) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return streamEncoderInit(next, filters, check)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[SyncFlush] = true
	strm.internal.supportedActions[FullFlush] = true
	strm.internal.supportedActions[FullBarrier] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
