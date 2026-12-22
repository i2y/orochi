// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lz/lz_decoder.c and lz/lz_decoder.h.
// The byte-by-byte/non-overlapping copy variant is used; it copies exactly
// the same bytes as the SIMD variant and needs no LZ_DICT_EXTRA space.

package lzma

import "github.com/i2y/orochi/internal/bigarray"

const lzDictExtra = 0
const lzDictRepeatMax = 288
const lzDictInitPos = 2 * lzDictRepeatMax

// Decoder windows use uninitialized malloc memory in liblzma: dictionary
// positions are read only after the stream has written them, so a recycled
// buffer does not have to be cleared. It returns nil for memory that the
// limit of the process refuses, where malloc returns NULL.
func lzDictionaryAlloc(size int) []byte {
	if data := recycledArrays.getBytes(size); data != nil {
		return data
	}
	if bigarray.Refused(size) {
		return nil
	}
	return bigarray.Make[byte](size)
}

func lzDictionaryRelease(buf []byte) {
	recycledArrays.putBytes(buf)
}

type dict struct {
	buf        []byte
	pos        int
	full       int
	limit      int
	size       int
	hasWrapped bool
	needReset  bool
}

// lzDictFirstSize is the size of the first array of a larger dictionary.
const lzDictFirstSize = 1 << 20

// grow makes room for limit bytes in d.buf. liblzma allocates the whole
// dictionary at once, up to 4 GiB as the header of the stream says, but the
// system gives the pages only when the decoder writes them. In Go a large
// array can be cleared when it is made, and it counts for the pace of the
// collector, so the array starts small and grows with the data. Up to the
// first wrap only the bytes before d.pos are read, and a wrap needs the
// whole array. It reports false when there is no memory.
func (d *dict) grow(limit int) bool {
	size := max(len(d.buf), lzDictFirstSize)
	for size < limit {
		size *= 2
	}
	buf := lzDictionaryAlloc(min(size, d.size+lzDictExtra))
	if buf == nil {
		return false
	}
	copy(buf, d.buf[:d.pos])
	if d.buf != nil {
		lzDictionaryRelease(d.buf)
	}
	d.buf = buf
	return true
}

type lzOptions struct {
	beforeSize     int
	dictSize       int
	afterSize      int
	matchLenMax    int
	niceLen        int
	matchFinder    MatchFinder
	depth          uint32
	presetDict     []byte
	presetDictSize int
}

type lzDecoder struct {
	coder           any
	code            func(coder any, d *dict, in []byte, inPos *int, inSize int) Ret
	reset           func(coder any, options any)
	setUncompressed func(coder any, uncompressedSize uint64, allowEOPM bool)
	end             func(coder any)
}

type lzCoder struct {
	dict         dict
	lz           lzDecoder
	next         nextCoder
	nextFinished bool
	thisFinished bool
	temp         struct {
		pos    int
		size   int
		buffer [bufferSize]byte
	}
}

func (d *dict) get(distance uint32) byte {
	back := d.pos - int(distance) - 1
	if int(distance) >= d.pos {
		back += d.size - lzDictRepeatMax
	}
	return d.buf[back]
}

func (d *dict) get0() byte                        { return d.buf[d.pos-1] }
func (d *dict) isEmpty() bool                     { return d.full == 0 }
func (d *dict) isDistanceValid(distance int) bool { return d.full > distance }

// repeat repeats len bytes at distance. It returns C dict_repeat's boolean:
// true when bytes remain because the dictionary write limit was reached.
func (d *dict) repeat(distance uint32, length *uint32) bool {
	dictAvail := d.limit - d.pos
	left := uint32(dictAvail)
	if uint32(dictAvail) > *length {
		left = *length
	}
	*length -= left

	back := d.pos - int(distance) - 1
	if int(distance) >= d.pos {
		back += d.size - lzDictRepeatMax
	}

	if int(distance) < int(left) {
		for left > 0 {
			d.buf[d.pos] = d.buf[back]
			d.pos++
			back++
			left--
		}
	} else {
		copy(d.buf[d.pos:d.pos+int(left)], d.buf[back:back+int(left)])
		d.pos += int(left)
	}

	if !d.hasWrapped {
		d.full = d.pos - lzDictInitPos
	}
	return *length != 0
}

func (d *dict) put(b byte) {
	d.buf[d.pos] = b
	d.pos++
	if !d.hasWrapped {
		d.full = d.pos - lzDictInitPos
	}
}

func (d *dict) putSafe(b byte) bool {
	if d.pos == d.limit {
		return true
	}
	d.put(b)
	return false
}

func (d *dict) write(in []byte, inPos *int, inSize int, left *int) {
	if inSize-*inPos > *left {
		inSize = *inPos + *left
	}
	*left -= bufcpy(in, inPos, inSize, d.buf, &d.pos, d.limit)
	if !d.hasWrapped {
		d.full = d.pos - lzDictInitPos
	}
}

func (d *dict) resetNeeded() { d.needReset = true }

func lzDecoderReset(coder *lzCoder) {
	coder.dict.pos = lzDictInitPos
	coder.dict.full = 0
	coder.dict.buf[lzDictInitPos-1] = 0
	coder.dict.hasWrapped = false
	coder.dict.needReset = false
}

func decodeLZBuffer(coder *lzCoder, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int) Ret {
	for {
		if coder.dict.pos == coder.dict.size {
			coder.dict.pos = lzDictRepeatMax
			coder.dict.hasWrapped = true
			copy(coder.dict.buf[:lzDictRepeatMax],
				coder.dict.buf[coder.dict.size-lzDictRepeatMax:coder.dict.size])
		}

		dictStart := coder.dict.pos
		coder.dict.limit = coder.dict.pos + min(outSize-*outPos, coder.dict.size-coder.dict.pos)
		if coder.dict.limit > len(coder.dict.buf) && !coder.dict.grow(coder.dict.limit) {
			return MemError
		}
		ret := coder.lz.code(coder.lz.coder, &coder.dict, in, inPos, inSize)

		copySize := coder.dict.pos - dictStart
		if copySize > 0 {
			copy(out[*outPos:*outPos+copySize], coder.dict.buf[dictStart:dictStart+copySize])
		}
		*outPos += copySize

		if coder.dict.needReset {
			lzDecoderReset(coder)
			if ret != OK || *outPos == outSize {
				return ret
			}
		} else {
			if ret != OK || *outPos == outSize || coder.dict.pos < coder.dict.size {
				return ret
			}
		}
	}
}

func lzDecode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*lzCoder)
	if coder.next.code == nil {
		return decodeLZBuffer(coder, in, inPos, inSize, out, outPos, outSize)
	}

	for *outPos < outSize {
		if !coder.nextFinished && coder.temp.pos == coder.temp.size {
			coder.temp.pos = 0
			coder.temp.size = 0
			ret := coder.next.code(coder.next.coder, in, inPos, inSize,
				coder.temp.buffer[:], &coder.temp.size, bufferSize, action)
			if ret == StreamEnd {
				coder.nextFinished = true
			} else if ret != OK || coder.temp.size == 0 {
				return ret
			}
		}

		if coder.thisFinished {
			if coder.temp.size != 0 {
				return DataError
			}
			if coder.nextFinished {
				return StreamEnd
			}
			return OK
		}

		ret := decodeLZBuffer(coder, coder.temp.buffer[:], &coder.temp.pos, coder.temp.size,
			out, outPos, outSize)
		if ret == StreamEnd {
			coder.thisFinished = true
		} else if ret != OK {
			return ret
		} else if coder.nextFinished && *outPos < outSize {
			return DataError
		}
	}
	return OK
}

func lzCoderEnd(coderAny any) {
	coder := coderAny.(*lzCoder)
	coder.next.endCoder()
	if coder.lz.end != nil {
		coder.lz.end(coder.lz.coder)
	}
	if coder.dict.buf != nil {
		lzDictionaryRelease(coder.dict.buf)
		coder.dict.buf = nil
		coder.dict.size = 0
	}
}

func lzDecoderInit(next *nextCoder, filters []filterInfo,
	lzInit func(lz *lzDecoder, id uint64, options any, optionsOut *lzOptions) Ret) Ret {
	coder, _ := next.coder.(*lzCoder)
	if coder == nil {
		coder = &lzCoder{}
		next.coder = coder
		next.code = lzDecode
		next.end = lzCoderEnd
		coder.next.reset()
	}

	var options lzOptions
	if ret := lzInit(&coder.lz, filters[0].id, filters[0].options, &options); ret != OK {
		return ret
	}

	if options.dictSize < 4096 {
		options.dictSize = 4096
	}
	options.dictSize = (options.dictSize + 15) &^ 15
	allocSize := options.dictSize + 2*lzDictRepeatMax

	if coder.dict.size != allocSize {
		coder.dict.size = allocSize
		coder.dict.buf = lzDictionaryAlloc(min(allocSize+lzDictExtra, lzDictFirstSize))
		if coder.dict.buf == nil {
			coder.dict.size = 0
			return MemError
		}
	}

	lzDecoderReset(coder)

	if len(options.presetDict) > 0 && options.presetDictSize > 0 {
		copySize := min(int(options.presetDictSize), options.dictSize)
		if lzDictInitPos+copySize > len(coder.dict.buf) && !coder.dict.grow(lzDictInitPos+copySize) {
			return MemError
		}
		offset := int(options.presetDictSize) - copySize
		copy(coder.dict.buf[coder.dict.pos:coder.dict.pos+copySize],
			options.presetDict[offset:offset+copySize])
		coder.dict.pos += copySize
		coder.dict.full = copySize
	}

	coder.nextFinished = false
	coder.thisFinished = false
	coder.temp.pos = 0
	coder.temp.size = 0

	return nextFilterInit(&coder.next, filters[1:])
}

func lzDecoderMemusage(dictionarySize int) uint64 {
	// sizeof(lzma_coder) is 4288 bytes in liblzma on a 64-bit target:
	// most of it is the 4096-byte temporary buffer between filters.
	return 4288 + uint64(dictionarySize) + 2*lzDictRepeatMax + lzDictExtra
}
