// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma simple/simple_coder.c,
// simple/simple_encoder.c and simple/simple_decoder.c. The instruction-format
// converters themselves are in simple_*.go files.

package lzma

import "encoding/binary"

type simpleFilterFunc func(simple any, nowPos uint32, isEncoder bool, buffer []byte) int

type simpleCoder struct {
	next          nextCoder
	endWasReached bool
	isEncoder     bool
	filter        simpleFilterFunc
	simple        any
	nowPos        uint32
	allocated     int
	pos           int
	filtered      int
	size          int
	buffer        []byte
}

func (coder *simpleCoder) copyOrCode(in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	if coder.next.code == nil {
		bufcpy(in, inPos, inSize, out, outPos, outSize)
		if coder.isEncoder && action == Finish && *inPos == inSize {
			coder.endWasReached = true
		}
	} else {
		ret := coder.next.code(coder.next.coder, in, inPos, inSize, out, outPos, outSize, action)
		if ret == StreamEnd {
			coder.endWasReached = true
		} else if ret != OK {
			return ret
		}
	}
	return OK
}

func (coder *simpleCoder) callFilter(buffer []byte) int {
	filtered := coder.filter(coder.simple, coder.nowPos, coder.isEncoder, buffer)
	coder.nowPos += uint32(filtered)
	return filtered
}

func simpleCode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*simpleCoder)

	if action == SyncFlush {
		return OptionsError
	}

	if coder.pos < coder.filtered {
		bufcpy(coder.buffer, &coder.pos, coder.filtered, out, outPos, outSize)
		if coder.pos < coder.filtered {
			return OK
		}
		if coder.endWasReached {
			return StreamEnd
		}
	}

	coder.filtered = 0

	outAvail := outSize - *outPos
	bufAvail := coder.size - coder.pos
	if outAvail > bufAvail || bufAvail == 0 {
		outStart := *outPos
		if bufAvail > 0 {
			copy(out[*outPos:*outPos+bufAvail], coder.buffer[coder.pos:coder.pos+bufAvail])
		}
		*outPos += bufAvail

		ret := coder.copyOrCode(in, inPos, inSize, out, outPos, outSize, action)
		if ret != OK {
			return ret
		}

		size := *outPos - outStart
		filtered := 0
		if size != 0 {
			filtered = coder.callFilter(out[outStart:*outPos])
		}
		unfiltered := size - filtered

		coder.pos = 0
		coder.size = unfiltered

		if coder.endWasReached {
			coder.size = 0
		} else if unfiltered > 0 {
			*outPos -= unfiltered
			copy(coder.buffer, out[*outPos:*outPos+unfiltered])
		}
	} else if coder.pos > 0 {
		copy(coder.buffer, coder.buffer[coder.pos:coder.pos+bufAvail])
		coder.size -= coder.pos
		coder.pos = 0
	}

	if coder.size > 0 {
		ret := coder.copyOrCode(in, inPos, inSize,
			coder.buffer, &coder.size, coder.allocated, action)
		if ret != OK {
			return ret
		}

		coder.filtered = coder.callFilter(coder.buffer[:coder.size])
		if coder.endWasReached {
			coder.filtered = coder.size
		}
		bufcpy(coder.buffer, &coder.pos, coder.filtered, out, outPos, outSize)
	}

	if coder.endWasReached && coder.pos == coder.size {
		return StreamEnd
	}
	return OK
}

func simpleCoderEnd(coderAny any) {
	coder := coderAny.(*simpleCoder)
	coder.next.endCoder()
}

func simpleCoderUpdate(coderAny any, filters, reversedFilters []Filter) Ret {
	coder := coderAny.(*simpleCoder)
	return nextFilterUpdate(&coder.next, reversedFilters[1:])
}

func simpleCoderInit(next *nextCoder, filters []filterInfo, filter simpleFilterFunc,
	newSimple func() any, unfilteredMax int, alignment uint32, isEncoder bool) Ret {
	coder, _ := next.coder.(*simpleCoder)
	if coder == nil {
		coder = &simpleCoder{}
		if newSimple != nil {
			coder.simple = newSimple()
		}
		next.coder = coder
		next.code = simpleCode
		next.end = simpleCoderEnd
		next.update = simpleCoderUpdate
		coder.next.reset()
		coder.filter = filter
		coder.allocated = 2 * unfilteredMax
		coder.buffer = make([]byte, coder.allocated)
	}

	if filters[0].options != nil {
		simple := filters[0].options.(*OptionsSimple)
		coder.nowPos = simple.StartOffset
		if coder.nowPos&(alignment-1) != 0 {
			return OptionsError
		}
	} else {
		coder.nowPos = 0
	}

	coder.isEncoder = isEncoder
	coder.endWasReached = false
	coder.pos = 0
	coder.filtered = 0
	coder.size = 0

	return nextFilterInit(&coder.next, filters[1:])
}

func simplePropsSize(options any) (uint32, Ret) {
	opt, _ := options.(*OptionsSimple)
	if opt == nil || opt.StartOffset == 0 {
		return 0, OK
	}
	return 4, OK
}

func simplePropsEncode(options any, out []byte) Ret {
	opt, _ := options.(*OptionsSimple)
	if opt == nil || opt.StartOffset == 0 {
		return OK
	}
	binary.LittleEndian.PutUint32(out, opt.StartOffset)
	return OK
}

func simplePropsDecode(props []byte) (any, Ret) {
	if len(props) == 0 {
		return nil, OK
	}
	if len(props) != 4 {
		return nil, OptionsError
	}
	start := binary.LittleEndian.Uint32(props)
	if start == 0 {
		return nil, OK
	}
	return &OptionsSimple{StartOffset: start}, OK
}
