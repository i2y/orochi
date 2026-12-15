// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/common.c and the stream
// machinery of common/common.h. Go allocation and garbage collection replace
// lzma_alloc, lzma_alloc_zero, lzma_free and the allocator hooks.

package lzma

import "reflect"

const bufferSize = 4096
const memusageBase uint64 = 1 << 15

const supportedFlags = TellNoCheck | TellUnsupportedCheck | TellAnyCheck | IgnoreCheck | Concatenated | FailFast

type initFunction func(next *nextCoder, filters []filterInfo) Ret

type codeFunction func(coder any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret

type endFunction func(coder any)

// filterInfo is lzma_filter_info_s. init is nil at the end of the array.
type filterInfo struct {
	id      uint64
	init    initFunction
	options any
}

type nextCoder struct {
	coder any
	id    uint64
	init  uintptr
	code  codeFunction
	end   endFunction

	getProgress func(coder any) (progressIn, progressOut uint64)
	getCheck    func(coder any) Check
	memconfig   func(coder any, memusage, oldMemlimit *uint64, newMemlimit uint64) Ret
	update      func(coder any, filters, reversedFilters []Filter) Ret
	setOutLimit func(coder any, uncompSize *uint64, outLimit uint64) Ret
}

func funcKey(f any) uintptr {
	v := reflect.ValueOf(f)
	if !v.IsValid() || (v.Kind() == reflect.Func && v.IsNil()) {
		return 0
	}
	return v.Pointer()
}

func (next *nextCoder) reset() {
	*next = nextCoder{id: VLIUnknown}
}

func nextFilterInit(next *nextCoder, filters []filterInfo) Ret {
	if funcKey(filters[0].init) != next.init {
		next.endCoder()
	}
	next.init = funcKey(filters[0].init)
	next.id = filters[0].id
	if filters[0].init == nil {
		return OK
	}
	return filters[0].init(next, filters)
}

func nextFilterUpdate(next *nextCoder, reversedFilters []Filter) Ret {
	if reversedFilters[0].ID != next.id {
		return ProgError
	}
	if reversedFilters[0].ID == VLIUnknown {
		return OK
	}
	return next.update(next.coder, nil, reversedFilters)
}

func (next *nextCoder) endCoder() {
	if next.init != 0 {
		// In C this calls the filter's end function or frees the coder.
		// Running the end function matters only when it recursively ends
		// the rest of the chain; Go's collector handles the memory itself.
		if next.end != nil {
			next.end(next.coder)
		}
		next.reset()
	}
}

func bufcpy(in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int) int {
	copySize := min(inSize-*inPos, outSize-*outPos)
	if copySize > 0 {
		copy(out[*outPos:*outPos+copySize], in[*inPos:*inPos+copySize])
	}
	*inPos += copySize
	*outPos += copySize
	return copySize
}

type internalSequence int

const (
	iseqRun internalSequence = iota
	iseqSyncFlush
	iseqFullFlush
	iseqFinish
	iseqFullBarrier
	iseqEnd
	iseqError
)

type streamInternal struct {
	next             nextCoder
	sequence         internalSequence
	availIn          int
	supportedActions [actionMax + 1]bool
	allowBufError    bool
}

// Stream is lzma_stream. In is next_in plus avail_in, and Out is next_out
// plus avail_out: both are the unconsumed slices. Code reslices them as C
// advances the pointers. This is the same representation as orochi's zlib.
type Stream struct {
	In       []byte
	Out      []byte
	TotalIn  uint64
	TotalOut uint64

	internal *streamInternal
}

func (strm *Stream) strmInit() Ret {
	strm.TotalIn = 0
	strm.TotalOut = 0
	if strm.internal == nil {
		strm.internal = &streamInternal{}
	}
	for i := range strm.internal.supportedActions {
		strm.internal.supportedActions[i] = false
	}
	strm.internal.sequence = iseqRun
	strm.internal.allowBufError = false
	return OK
}

// Code is lzma_code.
func (strm *Stream) Code(action Action) Ret {
	if strm.internal == nil || strm.internal.next.code == nil ||
		int(action) < 0 || int(action) > actionMax ||
		!strm.internal.supportedActions[action] {
		return ProgError
	}

	inSize := len(strm.In)
	switch strm.internal.sequence {
	case iseqRun:
		switch action {
		case Run:
		case SyncFlush:
			strm.internal.sequence = iseqSyncFlush
		case FullFlush:
			strm.internal.sequence = iseqFullFlush
		case Finish:
			strm.internal.sequence = iseqFinish
		case FullBarrier:
			strm.internal.sequence = iseqFullBarrier
		}

	case iseqSyncFlush:
		if action != SyncFlush || strm.internal.availIn != inSize {
			return ProgError
		}
	case iseqFullFlush:
		if action != FullFlush || strm.internal.availIn != inSize {
			return ProgError
		}
	case iseqFinish:
		if action != Finish || strm.internal.availIn != inSize {
			return ProgError
		}
	case iseqFullBarrier:
		if action != FullBarrier || strm.internal.availIn != inSize {
			return ProgError
		}
	case iseqEnd:
		return StreamEnd
	case iseqError:
		fallthrough
	default:
		return ProgError
	}

	inPos, outPos := 0, 0
	ret := strm.internal.next.code(strm.internal.next.coder,
		strm.In, &inPos, inSize,
		strm.Out, &outPos, len(strm.Out), action)

	if inPos > 0 {
		strm.In = strm.In[inPos:]
		strm.TotalIn += uint64(inPos)
	}
	if outPos > 0 {
		strm.Out = strm.Out[outPos:]
		strm.TotalOut += uint64(outPos)
	}
	strm.internal.availIn = len(strm.In)

	switch ret {
	case OK:
		if outPos == 0 && inPos == 0 {
			if strm.internal.allowBufError {
				ret = BufError
			} else {
				strm.internal.allowBufError = true
			}
		} else {
			strm.internal.allowBufError = false
		}

	case timedOut:
		strm.internal.allowBufError = false
		ret = OK

	case SeekNeeded:
		strm.internal.allowBufError = false
		if strm.internal.sequence == iseqFinish {
			strm.internal.sequence = iseqRun
		}

	case StreamEnd:
		if strm.internal.sequence == iseqSyncFlush ||
			strm.internal.sequence == iseqFullFlush ||
			strm.internal.sequence == iseqFullBarrier {
			strm.internal.sequence = iseqRun
		} else {
			strm.internal.sequence = iseqEnd
		}
		fallthrough
	case NoCheck, UnsupportedCheck, GetCheck, MemlimitError:
		strm.internal.allowBufError = false

	default:
		strm.internal.sequence = iseqError
	}

	return ret
}

// End is lzma_end. It is not needed for memory management in Go, but it
// invalidates the stream in the same way.
func (strm *Stream) End() {
	if strm.internal != nil {
		strm.internal.next.endCoder()
		strm.internal = nil
	}
}

// GetCheck is lzma_get_check.
func (strm *Stream) GetCheck() Check {
	if strm.internal == nil || strm.internal.next.getCheck == nil {
		return CheckNone
	}
	return strm.internal.next.getCheck(strm.internal.next.coder)
}

// Memusage is lzma_memusage.
func (strm *Stream) Memusage() uint64 {
	var memusage, oldMemlimit uint64
	if strm == nil || strm.internal == nil || strm.internal.next.memconfig == nil ||
		strm.internal.next.memconfig(strm.internal.next.coder, &memusage, &oldMemlimit, 0) != OK {
		return 0
	}
	return memusage
}

// MemlimitGet is lzma_memlimit_get.
func (strm *Stream) MemlimitGet() uint64 {
	var memusage, oldMemlimit uint64
	if strm == nil || strm.internal == nil || strm.internal.next.memconfig == nil ||
		strm.internal.next.memconfig(strm.internal.next.coder, &memusage, &oldMemlimit, 0) != OK {
		return 0
	}
	return oldMemlimit
}

// MemlimitSet is lzma_memlimit_set.
func (strm *Stream) MemlimitSet(newMemlimit uint64) Ret {
	var memusage, oldMemlimit uint64
	if strm == nil || strm.internal == nil || strm.internal.next.memconfig == nil {
		return ProgError
	}
	if newMemlimit == 0 {
		newMemlimit = 1
	}
	return strm.internal.next.memconfig(strm.internal.next.coder, &memusage, &oldMemlimit, newMemlimit)
}

// GetProgress is lzma_get_progress.
func (strm *Stream) GetProgress() (progressIn, progressOut uint64) {
	if strm.internal != nil && strm.internal.next.getProgress != nil {
		return strm.internal.next.getProgress(strm.internal.next.coder)
	}
	return strm.TotalIn, strm.TotalOut
}

func initNextStream(strm *Stream, f func(*nextCoder) Ret) Ret {
	if ret := strm.strmInit(); ret != OK {
		return ret
	}
	if ret := f(&strm.internal.next); ret != OK {
		strm.End()
		return ret
	}
	return OK
}
