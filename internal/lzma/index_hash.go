// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/index_hash.c. Instead of
// hashing the in-memory representation of lzma_vli pairs, hash a fixed
// little-endian representation. The value is only compared internally, so
// this is observably identical.

package lzma

import (
	"crypto/sha256"
	"encoding/binary"
	"hash"
)

const indexIndicator = 0

func indexSizeUnpadded(count, indexListSize uint64) uint64 {
	return 1 + uint64(vliSize(count)) + indexListSize + 4
}

func indexSize(count, indexListSize uint64) uint64 {
	return vliCeil4(indexSizeUnpadded(count, indexListSize))
}

func indexStreamSize(blocksSize, count, indexListSize uint64) uint64 {
	return StreamHeaderSize + blocksSize + indexSize(count, indexListSize) + StreamHeaderSize
}

type indexHashInfo struct {
	blocksSize       uint64
	uncompressedSize uint64
	count            uint64
	indexListSize    uint64
	sha              hash.Hash
}

func newIndexHashInfo() indexHashInfo {
	return indexHashInfo{sha: sha256.New()}
}

func (info *indexHashInfo) append(unpaddedSize, uncompressedSize uint64) {
	info.blocksSize += vliCeil4(unpaddedSize)
	info.uncompressedSize += uncompressedSize
	info.indexListSize += uint64(vliSize(unpaddedSize)) + uint64(vliSize(uncompressedSize))
	info.count++
	var sizes [16]byte
	binary.LittleEndian.PutUint64(sizes[:8], unpaddedSize)
	binary.LittleEndian.PutUint64(sizes[8:], uncompressedSize)
	info.sha.Write(sizes[:])
}

const (
	ihseqBlock = iota
	ihseqCount
	ihseqUnpadded
	ihseqUncompressed
	ihseqPaddingInit
	ihseqPadding
	ihseqCRC32
)

type indexHash struct {
	sequence         int
	blocks           indexHashInfo
	records          indexHashInfo
	remaining        uint64
	unpaddedSize     uint64
	uncompressedSize uint64
	pos              int
	crc32            uint32
}

func indexHashInit(old *indexHash) *indexHash {
	if old == nil {
		old = &indexHash{}
	}
	*old = indexHash{
		sequence: ihseqBlock,
		blocks:   newIndexHashInfo(),
		records:  newIndexHashInfo(),
	}
	return old
}

func (i *indexHash) size() uint64 {
	return indexSize(i.blocks.count, i.blocks.indexListSize)
}

func (i *indexHash) append(unpaddedSize, uncompressedSize uint64) Ret {
	if i == nil || i.sequence != ihseqBlock ||
		unpaddedSize < unpaddedSizeMin || unpaddedSize > unpaddedSizeMax ||
		uncompressedSize > VLIMax {
		return ProgError
	}
	i.blocks.append(unpaddedSize, uncompressedSize)
	if i.blocks.blocksSize > VLIMax || i.blocks.uncompressedSize > VLIMax ||
		indexSize(i.blocks.count, i.blocks.indexListSize) > BackwardSizeMax ||
		indexStreamSize(i.blocks.blocksSize, i.blocks.count, i.blocks.indexListSize) > VLIMax {
		return DataError
	}
	return OK
}

func (i *indexHash) decode(in []byte, inPos *int, inSize int) Ret {
	if *inPos >= inSize {
		return BufError
	}
	inStart := *inPos
	ret := OK

	for *inPos < inSize {
		switch i.sequence {
		case ihseqBlock:
			if in[*inPos] != indexIndicator {
				*inPos++
				return DataError
			}
			*inPos++
			i.sequence = ihseqCount

		case ihseqCount:
			ret = vliDecode(&i.remaining, &i.pos, in, inPos, inSize)
			if ret != StreamEnd {
				goto out
			}
			if i.remaining != i.blocks.count {
				return DataError
			}
			ret = OK
			i.pos = 0
			if i.remaining == 0 {
				i.sequence = ihseqPaddingInit
			} else {
				i.sequence = ihseqUnpadded
			}

		case ihseqUnpadded, ihseqUncompressed:
			size := &i.unpaddedSize
			if i.sequence == ihseqUncompressed {
				size = &i.uncompressedSize
			}
			ret = vliDecode(size, &i.pos, in, inPos, inSize)
			if ret != StreamEnd {
				goto out
			}
			ret = OK
			i.pos = 0
			if i.sequence == ihseqUnpadded {
				if i.unpaddedSize < unpaddedSizeMin || i.unpaddedSize > unpaddedSizeMax {
					return DataError
				}
				i.sequence = ihseqUncompressed
			} else {
				i.records.append(i.unpaddedSize, i.uncompressedSize)
				if i.blocks.blocksSize < i.records.blocksSize ||
					i.blocks.uncompressedSize < i.records.uncompressedSize ||
					i.blocks.indexListSize < i.records.indexListSize {
					return DataError
				}
				i.remaining--
				if i.remaining == 0 {
					i.sequence = ihseqPaddingInit
				} else {
					i.sequence = ihseqUnpadded
				}
			}

		case ihseqPaddingInit:
			i.pos = int((uint64(4) - indexSizeUnpadded(i.records.count, i.records.indexListSize)) & 3)
			i.sequence = ihseqPadding
			fallthrough

		case ihseqPadding:
			if i.pos > 0 {
				i.pos--
				if in[*inPos] != 0 {
					*inPos++
					return DataError
				}
				*inPos++
				break
			}

			if i.blocks.blocksSize != i.records.blocksSize ||
				i.blocks.uncompressedSize != i.records.uncompressedSize ||
				i.blocks.indexListSize != i.records.indexListSize {
				return DataError
			}
			blocksSum := i.blocks.sha.Sum(nil)
			recordsSum := i.records.sha.Sum(nil)
			for n := range blocksSum {
				if blocksSum[n] != recordsSum[n] {
					return DataError
				}
			}
			i.crc32 = CRC32(in[inStart:*inPos], i.crc32)
			i.sequence = ihseqCRC32
			fallthrough

		case ihseqCRC32:
			for {
				if *inPos == inSize {
					return OK
				}
				if byte(i.crc32>>(uint(i.pos)*8)) != in[*inPos] {
					*inPos++
					return DataError
				}
				*inPos++
				i.pos++
				if i.pos >= 4 {
					break
				}
			}
			return StreamEnd
		default:
			return ProgError
		}
	}

out:
	inUsed := *inPos - inStart
	if inUsed > 0 {
		i.crc32 = CRC32(in[inStart:*inPos], i.crc32)
	}
	return ret
}
