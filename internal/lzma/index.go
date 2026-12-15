// SPDX-License-Identifier: 0BSD
//
// Minimal lzma_index implementation used by the translated stream encoder,
// plus a Go translation of xz 5.8.5's liblzma common/index_encoder.c.

package lzma

type indexRecord struct {
	unpaddedSize     uint64
	uncompressedSize uint64
}

type index struct {
	records          []indexRecord
	uncompressedSize uint64
	indexListSize    uint64
}

func (i *index) blockCount() uint64 { return uint64(len(i.records)) }

func (i *index) paddingSize() int {
	return int((uint64(4) - indexSizeUnpadded(i.blockCount(), i.indexListSize)) & 3)
}

func (i *index) size() uint64 { return indexSize(i.blockCount(), i.indexListSize) }

func (i *index) append(unpaddedSize, uncompressedSize uint64) Ret {
	if i == nil || unpaddedSize < unpaddedSizeMin || unpaddedSize > unpaddedSizeMax || uncompressedSize > VLIMax {
		return ProgError
	}
	if i.uncompressedSize+uncompressedSize > VLIMax {
		return DataError
	}
	add := uint64(vliSize(unpaddedSize)) + uint64(vliSize(uncompressedSize))
	if indexSize(i.blockCount()+1, i.indexListSize+add) > BackwardSizeMax {
		return DataError
	}
	i.records = append(i.records, indexRecord{unpaddedSize, uncompressedSize})
	i.uncompressedSize += uncompressedSize
	i.indexListSize += add
	return OK
}

const (
	iseqIndicator = iota
	iseqCount
	iseqUnpadded
	iseqUncompressed
	iseqNext
	iseqPadding
	iseqCRC32
)

type indexEncoderCoder struct {
	index       *index
	sequence    int
	recordIndex int
	vliPos      int
	paddingPos  int
	crcPos      int
	crc32       uint32
}

func indexEncode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*indexEncoderCoder)
	outStart := *outPos
	ret := OK

	for *outPos < outSize {
		switch coder.sequence {
		case iseqIndicator:
			out[*outPos] = indexIndicator
			*outPos++
			coder.sequence = iseqCount

		case iseqCount:
			ret = vliEncode(coder.index.blockCount(), &coder.vliPos, out, outPos, outSize)
			if ret != StreamEnd {
				goto out
			}
			ret = OK
			coder.vliPos = 0
			coder.sequence = iseqNext

		case iseqNext:
			if coder.recordIndex < len(coder.index.records) {
				coder.sequence = iseqUnpadded
			} else {
				coder.paddingPos = coder.index.paddingSize()
				coder.sequence = iseqPadding
			}

		case iseqUnpadded, iseqUncompressed:
			rec := coder.index.records[coder.recordIndex]
			size := rec.unpaddedSize
			if coder.sequence == iseqUncompressed {
				size = rec.uncompressedSize
			}
			ret = vliEncode(size, &coder.vliPos, out, outPos, outSize)
			if ret != StreamEnd {
				goto out
			}
			ret = OK
			coder.vliPos = 0
			if coder.sequence == iseqUnpadded {
				coder.sequence = iseqUncompressed
			} else {
				coder.recordIndex++
				coder.sequence = iseqNext
			}

		case iseqPadding:
			if coder.paddingPos > 0 {
				coder.paddingPos--
				out[*outPos] = 0
				*outPos++
				break
			}
			coder.crc32 = CRC32(out[outStart:*outPos], coder.crc32)
			coder.sequence = iseqCRC32
			fallthrough

		case iseqCRC32:
			for {
				if *outPos == outSize {
					return OK
				}
				out[*outPos] = byte(coder.crc32 >> (uint(coder.crcPos) * 8))
				*outPos++
				coder.crcPos++
				if coder.crcPos >= 4 {
					return StreamEnd
				}
			}
		default:
			return ProgError
		}
	}

out:
	outUsed := *outPos - outStart
	if outUsed > 0 {
		coder.crc32 = CRC32(out[outStart:*outPos], coder.crc32)
	}
	return ret
}

func indexEncoderInit(next *nextCoder, idx *index) Ret {
	if funcKey(indexEncoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(indexEncoderInit)
	if idx == nil {
		return ProgError
	}
	coder, _ := next.coder.(*indexEncoderCoder)
	if coder == nil {
		coder = &indexEncoderCoder{}
		next.coder = coder
		next.code = indexEncode
	}
	*coder = indexEncoderCoder{index: idx, sequence: iseqIndicator}
	return OK
}
