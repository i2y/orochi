// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/auto_decoder.c.

package lzma

const (
	autoSeqInit = iota
	autoSeqCode
	autoSeqFinish
)

type autoCoder struct {
	next     nextCoder
	memlimit uint64
	flags    uint32
	sequence int
}

func autoDecode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*autoCoder)

	switch coder.sequence {
	case autoSeqInit:
		if *inPos >= inSize {
			return OK
		}
		// Update the sequence now, because we want to continue from
		// autoSeqCode even if we return some *Check.
		coder.sequence = autoSeqCode

		// Detect the file format. .xz files start with 0xFD which cannot
		// be the first byte of .lzma (LZMA_Alone) format. The .lz format
		// starts with 0x4C which could be the first byte of a .lzma file
		// but luckily it would mean lc/lp/pb being 4/3/1 which liblzma
		// doesn't support because lc + lp > 4. So using just 0x4C to
		// detect .lz is OK here.
		switch in[*inPos] {
		case 0xFD:
			if ret := streamDecoderInit(&coder.next, coder.memlimit, coder.flags); ret != OK {
				return ret
			}
		case 0x4C:
			if ret := lzipDecoderInit(&coder.next, coder.memlimit, coder.flags); ret != OK {
				return ret
			}
		default:
			if ret := aloneDecoderInit(&coder.next, coder.memlimit, true); ret != OK {
				return ret
			}

			// If the application wants to know about missing integrity
			// check or about the check in general, we need to handle it
			// here, because LZMA_Alone decoder doesn't accept any flags.
			if coder.flags&TellNoCheck != 0 {
				return NoCheck
			}
			if coder.flags&TellAnyCheck != 0 {
				return GetCheck
			}
		}
		fallthrough

	case autoSeqCode:
		ret := coder.next.code(coder.next.coder, in, inPos, inSize,
			out, outPos, outSize, action)
		if ret != StreamEnd || coder.flags&Concatenated == 0 {
			return ret
		}
		coder.sequence = autoSeqFinish
		fallthrough

	case autoSeqFinish:
		if *inPos < inSize {
			return DataError
		}
		if action == Finish {
			return StreamEnd
		}
		return OK
	default:
		return ProgError
	}
}

func autoDecoderEnd(coderAny any) {
	coderAny.(*autoCoder).next.endCoder()
}

func autoDecoderGetCheck(coderAny any) Check {
	coder := coderAny.(*autoCoder)
	if coder.next.getCheck == nil {
		return CheckNone
	}
	return coder.next.getCheck(coder.next.coder)
}

func autoDecoderMemconfig(coderAny any, memusage, oldMemlimit *uint64, newMemlimit uint64) Ret {
	coder := coderAny.(*autoCoder)
	var ret Ret
	if coder.next.memconfig != nil {
		var nextOld uint64
		ret = coder.next.memconfig(coder.next.coder, memusage, &nextOld, newMemlimit)
	} else {
		*memusage = memusageBase
		ret = OK
		if newMemlimit != 0 && newMemlimit < *memusage {
			ret = MemlimitError
		}
	}
	*oldMemlimit = coder.memlimit
	if ret == OK && newMemlimit != 0 {
		coder.memlimit = newMemlimit
	}
	return ret
}

func autoDecoderInit(next *nextCoder, memlimit uint64, flags uint32) Ret {
	if funcKey(autoDecoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(autoDecoderInit)
	if flags&^supportedFlags != 0 {
		return OptionsError
	}

	coder, _ := next.coder.(*autoCoder)
	if coder == nil {
		coder = &autoCoder{}
		next.coder = coder
		next.code = autoDecode
		next.end = autoDecoderEnd
		next.getCheck = autoDecoderGetCheck
		next.memconfig = autoDecoderMemconfig
		coder.next.reset()
	}
	if coder.next.memconfig != nil {
		var memusage, oldMemlimit uint64
		if ret := coder.next.memconfig(coder.next.coder, &memusage, &oldMemlimit, 0); ret != OK {
			return ProgError
		}
		if memusage > memlimit {
			coder.next.endCoder()
		}
	}
	coder.memlimit = max(uint64(1), memlimit)
	coder.flags = flags
	coder.sequence = autoSeqInit
	return OK
}

// AutoDecoder is lzma_auto_decoder.
func AutoDecoder(strm *Stream, memlimit uint64, flags uint32) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return autoDecoderInit(next, memlimit, flags)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
