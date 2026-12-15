// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma delta/delta_common.c,
// delta/delta_encoder.c and delta/delta_decoder.c.

package lzma

import "math"

type deltaCoder struct {
	next     nextCoder
	distance int
	pos      uint32
	history  [DeltaDistMax]byte
}

func deltaCoderEnd(coder any) {
	c := coder.(*deltaCoder)
	c.next.endCoder()
}

func deltaCoderInit(next *nextCoder, filters []filterInfo) Ret {
	coder, _ := next.coder.(*deltaCoder)
	if coder == nil {
		coder = &deltaCoder{}
		next.coder = coder
		next.end = deltaCoderEnd
		coder.next.reset()
	}

	if deltaCoderMemusage(filters[0].options) == math.MaxUint64 {
		return OptionsError
	}
	opt := filters[0].options.(*OptionsDelta)
	coder.distance = int(opt.Dist)
	coder.pos = 0
	for i := range coder.history {
		coder.history[i] = 0
	}
	return nextFilterInit(&coder.next, filters[1:])
}

func deltaCoderMemusage(options any) uint64 {
	opt, ok := options.(*OptionsDelta)
	if !ok || opt == nil || opt.Type != DeltaTypeByte ||
		opt.Dist < DeltaDistMin || opt.Dist > DeltaDistMax {
		return math.MaxUint64
	}
	// sizeof(lzma_delta_coder), close enough on the platforms orochi
	// targets; memusage values are required to match liblzma's estimates.
	return 352
}

func (coder *deltaCoder) copyAndEncode(in, out []byte, size int) {
	distance := uint32(coder.distance)
	for i := 0; i < size; i++ {
		tmp := coder.history[(distance+coder.pos)&0xff]
		pos := coder.pos
		coder.pos--
		coder.history[pos&0xff] = in[i]
		out[i] = in[i] - tmp
	}
}

func (coder *deltaCoder) encodeInPlace(buffer []byte) {
	distance := uint32(coder.distance)
	for i := range buffer {
		tmp := coder.history[(distance+coder.pos)&0xff]
		pos := coder.pos
		coder.pos--
		coder.history[pos&0xff] = buffer[i]
		buffer[i] -= tmp
	}
}

func deltaEncode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*deltaCoder)
	var ret Ret
	if coder.next.code == nil {
		size := min(inSize-*inPos, outSize-*outPos)
		if size > 0 {
			coder.copyAndEncode(in[*inPos:*inPos+size], out[*outPos:*outPos+size], size)
		}
		*inPos += size
		*outPos += size
		if action != Run && *inPos == inSize {
			ret = StreamEnd
		} else {
			ret = OK
		}
	} else {
		outStart := *outPos
		ret = coder.next.code(coder.next.coder, in, inPos, inSize, out, outPos, outSize, action)
		size := *outPos - outStart
		if size > 0 {
			coder.encodeInPlace(out[outStart:*outPos])
		}
	}
	return ret
}

func deltaEncoderUpdate(coderAny any, filters, reversedFilters []Filter) Ret {
	coder := coderAny.(*deltaCoder)
	return nextFilterUpdate(&coder.next, reversedFilters[1:])
}

func deltaEncoderInit(next *nextCoder, filters []filterInfo) Ret {
	next.code = deltaEncode
	next.update = deltaEncoderUpdate
	return deltaCoderInit(next, filters)
}

func deltaPropsEncode(options any, out []byte) Ret {
	if deltaCoderMemusage(options) == math.MaxUint64 {
		return ProgError
	}
	opt := options.(*OptionsDelta)
	out[0] = byte(opt.Dist - DeltaDistMin)
	return OK
}

func (coder *deltaCoder) decodeBuffer(buffer []byte) {
	distance := uint32(coder.distance)
	for i := range buffer {
		buffer[i] += coder.history[(distance+coder.pos)&0xff]
		pos := coder.pos
		coder.pos--
		coder.history[pos&0xff] = buffer[i]
	}
}

func deltaDecode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*deltaCoder)
	outStart := *outPos
	ret := coder.next.code(coder.next.coder, in, inPos, inSize, out, outPos, outSize, action)
	if size := *outPos - outStart; size > 0 {
		coder.decodeBuffer(out[outStart:*outPos])
	}
	return ret
}

func deltaDecoderInit(next *nextCoder, filters []filterInfo) Ret {
	next.code = deltaDecode
	return deltaCoderInit(next, filters)
}

func deltaPropsDecode(props []byte) (any, Ret) {
	if len(props) != 1 {
		return nil, OptionsError
	}
	return &OptionsDelta{Type: DeltaTypeByte, Dist: uint32(props[0]) + 1}, OK
}
