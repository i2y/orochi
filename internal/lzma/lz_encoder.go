// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lz/lz_encoder.c and lz/lz_encoder.h.

package lzma

import (
	"math"
	"math/bits"
	"unsafe"

	"github.com/i2y/orochi/internal/bigarray"
)

const (
	hash2Size = 1 << 10
	hash3Size = 1 << 16

	hash2Mask = hash2Size - 1
	hash3Mask = hash3Size - 1

	fix3HashSize = hash2Size
	fix4HashSize = hash2Size + hash3Size
)

type lzMatch struct {
	len  uint32
	dist uint32
}

type lzEncoder struct {
	coder         any
	code          func(coder any, mf *matchFinder, out []byte, outPos *int, outSize int) Ret
	end           func(coder any)
	optionsUpdate func(coder any, filter *Filter) Ret
	setOutLimit   func(coder any, uncompSize *uint64, outLimit uint64) Ret
}

type matchFinder struct {
	buffer         []byte
	size           uint32
	keepSizeBefore uint32
	keepSizeAfter  uint32
	offset         uint32
	readPos        uint32
	readAhead      uint32
	readLimit      uint32
	writePos       uint32
	pending        uint32

	find func(mf *matchFinder, matches []lzMatch) uint32
	skip func(mf *matchFinder, amount uint32)

	hash        []uint32
	son         []uint32
	cyclicPos   uint32
	cyclicSize  uint32
	hashMask    uint32
	depth       uint32
	niceLen     uint32
	matchLenMax uint32
	action      Action
	hashCount   uint32
	sonsCount   uint32
}

func (mf *matchFinder) ptr() int      { return int(mf.readPos) }
func (mf *matchFinder) avail() uint32 { return mf.writePos - mf.readPos }
func (mf *matchFinder) unencoded() uint32 {
	return mf.writePos - mf.readPos + mf.readAhead
}
func (mf *matchFinder) position() uint32 { return mf.readPos - mf.readAhead }

func mfFind(mf *matchFinder, count *uint32, matches []lzMatch) uint32 {
	c := mf.find(mf, matches)
	lenBest := uint32(0)
	if c > 0 {
		lenBest = matches[c-1].len
		if lenBest == mf.niceLen {
			limit := mf.avail() + 1
			if limit > mf.matchLenMax {
				limit = mf.matchLenMax
			}
			p1 := mf.ptr() - 1
			p2 := p1 - int(matches[c-1].dist) - 1
			lenBest = memcmplen(mf.buffer, p1, p2, lenBest, limit)
		}
	}
	*count = c
	mf.readAhead++
	return lenBest
}

func mfSkip(mf *matchFinder, amount uint32) {
	if amount != 0 {
		mf.skip(mf, amount)
		mf.readAhead += amount
	}
}

func mfRead(mf *matchFinder, out []byte, outPos *int, outSize int, back int, left *uint32) {
	outAvail := outSize - *outPos
	copySize := min(outAvail, int(*left))
	copy(out[*outPos:*outPos+copySize],
		mf.buffer[int(mf.readPos)-back-int(*left):])
	*outPos += copySize
	*left -= uint32(copySize)
}

func memcmplen(buf []byte, p1, p2 int, length, limit uint32) uint32 {
	// lzma_memcmplen's 64-bit little-endian method. The match-finder
	// window keeps LZMA_MEMCMPLEN_EXTRA (eight) bytes after the data,
	// so the word loads may pass limit just as the C loads may. The
	// window is a byte array, so these unaligned word loads neither
	// violate the write barrier nor hide pointers from the GC. Keeping
	// this small enough to inline matters: the binary-tree match finder
	// calls it for every candidate.
	base := unsafe.Pointer(unsafe.SliceData(buf))
	for length < limit {
		x := *(*uint64)(unsafe.Add(base, p1+int(length))) ^ *(*uint64)(unsafe.Add(base, p2+int(length)))
		if x != 0 {
			length += uint32(bits.TrailingZeros64(x) >> 3)
			if length > limit {
				return limit
			}
			return length
		}
		length += 8
	}
	return limit
}

func normalize(mf *matchFinder) {
	subvalue := uint32(math.MaxUint32) - mf.cyclicSize
	for i, v := range mf.hash {
		if v <= subvalue {
			mf.hash[i] = 0
		} else {
			mf.hash[i] = v - subvalue
		}
	}
	for i, v := range mf.son {
		if v <= subvalue {
			mf.son[i] = 0
		} else {
			mf.son[i] = v - subvalue
		}
	}
	mf.offset -= subvalue
}

func movePos(mf *matchFinder) {
	mf.cyclicPos++
	if mf.cyclicPos == mf.cyclicSize {
		mf.cyclicPos = 0
	}
	mf.readPos++
	if mf.readPos+mf.offset == math.MaxUint32 {
		normalize(mf)
	}
}

func movePending(mf *matchFinder) {
	mf.readPos++
	mf.pending++
}

// Encoder windows and binary-tree arrays are recycled for the same reason
// as decoder windows: their initial bytes are never read before the match
// finder has initialized the positions they describe. The hash is different:
// zero is its empty mark, so reused hashes are still cleared, exactly as
// liblzma memzeroes them. The three functions return nil for memory that the
// limit of the process refuses, where malloc returns NULL.
func lzEncoderBufferAlloc(size int) []byte {
	if data := recycledArrays.getBytes(size); data != nil {
		return data
	}
	if bigarray.Refused(size) {
		return nil
	}
	return bigarray.Make[byte](size)
}

// mfFirstSize is the size of the first window and the first count of sons
// of an encoder that has room for more.
const mfFirstSize = 1 << 16

// growWindow makes room in the window for end bytes, at most mf.size, and
// for the lzExtraSize bytes after them. liblzma allocates the whole window,
// the hash and the sons when the encoder is made, 674 MiB for preset 9, but
// the system gives the pages only when the encoder writes them. In Go a
// large array can be cleared when it is made, and it counts for the pace of
// the collector, so the window and the sons start small and grow with the
// data, and the hash is made with the first data (startHash). The three
// functions report false when there is no memory.
func growWindow(mf *matchFinder, end int) bool {
	if end+lzExtraSize <= len(mf.buffer) {
		return true
	}
	size := max(len(mf.buffer), mfFirstSize)
	for size < end+lzExtraSize {
		size *= 2
	}
	buffer := lzEncoderBufferAlloc(min(size, int(mf.size)+lzExtraSize))
	if buffer == nil {
		return false
	}
	if mf.buffer != nil {
		copy(buffer, mf.buffer[:mf.writePos])
		recycledArrays.putBytes(mf.buffer)
	}
	mf.buffer = buffer
	return true
}

// growSons makes room for the sons of every position before mf.writePos. Up
// to the first wrap of mf.cyclicPos only the sons of the positions before
// it are read.
func growSons(mf *matchFinder) bool {
	end := min(mf.cyclicPos+mf.writePos-(mf.readPos-mf.pending)+1, mf.cyclicSize)
	perPos := int(mf.sonsCount / mf.cyclicSize)
	if int(end)*perPos <= len(mf.son) {
		return true
	}
	size := max(len(mf.son), mfFirstSize)
	for size < int(end)*perPos {
		size *= 2
	}
	son := lzEncoderSonAlloc(min(size, int(mf.sonsCount)))
	if son == nil {
		return false
	}
	if mf.son != nil {
		copy(son, mf.son)
		recycledArrays.putUint32s(mf.son)
	}
	mf.son = son
	return true
}

// startHash makes the hash, empty.
func startHash(mf *matchFinder) bool {
	if len(mf.hash) == int(mf.hashCount) {
		return true
	}
	var reused bool
	if mf.hash, reused = lzEncoderHashAlloc(int(mf.hashCount)); reused {
		clear(mf.hash)
	}
	return mf.hash != nil
}

func lzEncoderHashAlloc(size int) ([]uint32, bool) {
	if data := recycledArrays.getUint32s(size); data != nil {
		return data, true
	}
	if bigarray.Refused(4 * size) {
		return nil, false
	}
	return bigarray.Make[uint32](size), false
}

func lzEncoderSonAlloc(size int) []uint32 {
	if data := recycledArrays.getUint32s(size); data != nil {
		return data
	}
	if bigarray.Refused(4 * size) {
		return nil
	}
	return bigarray.Make[uint32](size)
}

type lzEncoderCoder struct {
	lz   lzEncoder
	mf   matchFinder
	next nextCoder
}

func moveWindow(mf *matchFinder) {
	moveOffset := (mf.readPos - mf.keepSizeBefore) &^ 15
	moveSize := mf.writePos - moveOffset
	copy(mf.buffer[:moveSize], mf.buffer[moveOffset:int(moveOffset+moveSize)])
	mf.offset += moveOffset
	mf.readPos -= moveOffset
	mf.readLimit -= moveOffset
	mf.writePos -= moveOffset
}

func fillWindow(coder *lzEncoderCoder, in []byte, inPos *int, inSize int, action Action) Ret {
	mf := &coder.mf
	if mf.readPos >= mf.size-mf.keepSizeAfter {
		moveWindow(mf)
	}
	writePos := int(mf.writePos)
	var ret Ret
	if !startHash(mf) {
		return MemError
	}
	if coder.next.code == nil {
		if !growWindow(mf, min(int(mf.size), writePos+inSize-*inPos)) {
			return MemError
		}
		bufcpy(in, inPos, inSize, mf.buffer, &writePos, int(mf.size))
		if action != Run && *inPos == inSize {
			ret = StreamEnd
		} else {
			ret = OK
		}
	} else {
		// A filter can hold some bytes back, and gives them later.
		if !growWindow(mf, min(int(mf.size), writePos+inSize-*inPos+bufferSize)) {
			return MemError
		}
		ret = coder.next.code(coder.next.coder, in, inPos, inSize,
			mf.buffer, &writePos, min(int(mf.size), len(mf.buffer)-lzExtraSize), action)
	}
	mf.writePos = uint32(writePos)
	if !growSons(mf) {
		return MemError
	}
	for i := writePos; i < writePos+lzExtraSize && i < len(mf.buffer); i++ {
		mf.buffer[i] = 0
	}

	if ret == StreamEnd {
		ret = OK
		mf.action = action
		mf.readLimit = mf.writePos
	} else if mf.writePos > mf.keepSizeAfter {
		mf.readLimit = mf.writePos - mf.keepSizeAfter
	}

	if mf.pending > 0 && mf.readPos < mf.readLimit {
		pending := mf.pending
		mf.pending = 0
		mf.readPos -= pending
		mf.skip(mf, pending)
	}
	return ret
}

func lzEncode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*lzEncoderCoder)
	for *outPos < outSize && (*inPos < inSize || action != Run) {
		if coder.mf.action == Run && coder.mf.readPos >= coder.mf.readLimit {
			if ret := fillWindow(coder, in, inPos, inSize, action); ret != OK {
				return ret
			}
		}
		ret := coder.lz.code(coder.lz.coder, &coder.mf, out, outPos, outSize)
		if ret != OK {
			coder.mf.action = Run
			return ret
		}
	}
	return OK
}

const lzExtraSize = 8

func isEncDictSizeValid(size uint32) bool {
	return size >= DictSizeMin && size <= (uint32(1)<<30)+(uint32(1)<<29)
}

func mfHashBytes(matchFinderID MatchFinder) uint32 { return uint32(matchFinderID) & 0x0f }

func lzEncoderPrepare(mf *matchFinder, lzOptions *lzOptions) bool {
	if !isEncDictSizeValid(uint32(lzOptions.dictSize)) || uint32(lzOptions.niceLen) > uint32(lzOptions.matchLenMax) {
		return true
	}
	mf.keepSizeBefore = uint32(lzOptions.beforeSize + lzOptions.dictSize)
	mf.keepSizeAfter = uint32(lzOptions.afterSize + lzOptions.matchLenMax)

	reserve := uint32(lzOptions.dictSize / 2)
	if reserve > 1<<30 {
		reserve /= 2
	}
	reserve += uint32((lzOptions.beforeSize+lzOptions.matchLenMax+lzOptions.afterSize)/2) + (1 << 19)
	mf.size = mf.keepSizeBefore + reserve + mf.keepSizeAfter
	mf.matchLenMax = uint32(lzOptions.matchLenMax)
	mf.niceLen = uint32(lzOptions.niceLen)
	mf.cyclicSize = uint32(lzOptions.dictSize + 1)

	switch lzOptions.matchFinder {
	case MFHC3:
		mf.find = mfHC3Find
		mf.skip = mfHC3Skip
	case MFHC4:
		mf.find = mfHC4Find
		mf.skip = mfHC4Skip
	case MFBT2:
		mf.find = mfBT2Find
		mf.skip = mfBT2Skip
	case MFBT3:
		mf.find = mfBT3Find
		mf.skip = mfBT3Skip
	case MFBT4:
		mf.find = mfBT4Find
		mf.skip = mfBT4Skip
	default:
		return true
	}

	hashBytes := mfHashBytes(lzOptions.matchFinder)
	isBT := uint32(lzOptions.matchFinder)&0x10 != 0
	var hs uint32
	if hashBytes == 2 {
		hs = 0xffff
	} else {
		hs = uint32(lzOptions.dictSize) - 1
		hs |= hs >> 1
		hs |= hs >> 2
		hs |= hs >> 4
		hs |= hs >> 8
		hs >>= 1
		hs |= 0xffff
		if hs > 1<<24 {
			if hashBytes == 3 {
				hs = (1 << 24) - 1
			} else {
				hs >>= 1
			}
		}
	}
	mf.hashMask = hs
	hs++
	if hashBytes > 2 {
		hs += hash2Size
	}
	if hashBytes > 3 {
		hs += hash3Size
	}
	mf.hashCount = hs
	mf.sonsCount = mf.cyclicSize
	if isBT {
		mf.sonsCount *= 2
	}
	mf.depth = lzOptions.depth
	if mf.depth == 0 {
		if isBT {
			mf.depth = 16 + mf.niceLen/2
		} else {
			mf.depth = 4 + mf.niceLen/4
		}
	}
	return false
}

func lzEncoderInitMF(mf *matchFinder, lzOptions *lzOptions) bool {
	if len(mf.buffer) > int(mf.size)+lzExtraSize {
		mf.buffer = nil
	}
	mf.offset = mf.cyclicSize
	mf.readPos = 0
	mf.readAhead = 0
	mf.readLimit = 0
	mf.writePos = 0
	mf.pending = 0
	if len(mf.hash) == int(mf.hashCount) {
		clear(mf.hash)
	} else {
		mf.hash = nil
	}
	if len(mf.son) > int(mf.sonsCount) {
		mf.son = nil
	}
	mf.cyclicPos = 0
	if len(lzOptions.presetDict) != 0 && lzOptions.presetDictSize > 0 {
		size := min(int(lzOptions.presetDictSize), int(mf.size))
		if !startHash(mf) || !growWindow(mf, size) {
			return true
		}
		mf.writePos = uint32(size)
		if !growSons(mf) {
			return true
		}
		copy(mf.buffer, lzOptions.presetDict[len(lzOptions.presetDict)-size:])
		mf.action = SyncFlush
		mf.skip(mf, mf.writePos)
	}
	mf.action = Run
	return false
}

func lzEncoderMemusage(lzOptions *lzOptions) uint64 {
	var mf matchFinder
	if lzEncoderPrepare(&mf, lzOptions) {
		return math.MaxUint64
	}
	return uint64(mf.hashCount+mf.sonsCount)*4 + uint64(mf.size) + 4096
}

func lzEncoderEnd(coderAny any) {
	coder := coderAny.(*lzEncoderCoder)
	coder.next.endCoder()
	if coder.lz.end != nil {
		coder.lz.end(coder.lz.coder)
	}
	if coder.mf.buffer != nil {
		recycledArrays.putBytes(coder.mf.buffer)
		coder.mf.buffer = nil
	}
	if coder.mf.hash != nil {
		recycledArrays.putUint32s(coder.mf.hash)
		coder.mf.hash = nil
	}
	if coder.mf.son != nil {
		recycledArrays.putUint32s(coder.mf.son)
		coder.mf.son = nil
	}
}

func lzEncoderUpdate(coderAny any, filters, reversedFilters []Filter) Ret {
	coder := coderAny.(*lzEncoderCoder)
	if coder.lz.optionsUpdate == nil {
		return ProgError
	}
	if ret := coder.lz.optionsUpdate(coder.lz.coder, &reversedFilters[0]); ret != OK {
		return ret
	}
	return nextFilterUpdate(&coder.next, reversedFilters[1:])
}

func lzEncoderSetOutLimit(coderAny any, uncompSize *uint64, outLimit uint64) Ret {
	coder := coderAny.(*lzEncoderCoder)
	if coder.next.code == nil && coder.lz.setOutLimit != nil {
		return coder.lz.setOutLimit(coder.lz.coder, uncompSize, outLimit)
	}
	return OptionsError
}

func lzEncoderInit(next *nextCoder, filters []filterInfo, lzInit func(lz *lzEncoder, id uint64, options any, lzOptions *lzOptions) Ret) Ret {
	coder, _ := next.coder.(*lzEncoderCoder)
	if coder == nil {
		coder = &lzEncoderCoder{}
		next.coder = coder
		next.code = lzEncode
		next.end = lzEncoderEnd
		next.update = lzEncoderUpdate
		next.setOutLimit = lzEncoderSetOutLimit
		coder.next.reset()
	}
	var lzOptions lzOptions
	if ret := lzInit(&coder.lz, filters[0].id, filters[0].options, &lzOptions); ret != OK {
		return ret
	}
	if lzEncoderPrepare(&coder.mf, &lzOptions) {
		return OptionsError
	}
	if lzEncoderInitMF(&coder.mf, &lzOptions) {
		return MemError
	}
	return nextFilterInit(&coder.next, filters[1:])
}

func MFIsSupported(mf MatchFinder) bool {
	switch mf {
	case MFHC3, MFHC4, MFBT2, MFBT3, MFBT4:
		return true
	}
	return false
}
