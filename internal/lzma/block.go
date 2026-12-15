// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/block_util.c,
// common/block_header_decoder.c, common/filter_flags_encoder.c and
// common/filter_flags_decoder.c.

package lzma

import "encoding/binary"

const (
	BlockHeaderSizeMin = 8
	BlockHeaderSizeMax = 1024
	unpaddedSizeMin    = 5
	unpaddedSizeMax    = VLIMax &^ 3
)

type Block struct {
	Version          uint32
	HeaderSize       uint32
	Check            Check
	CompressedSize   uint64
	UncompressedSize uint64
	Filters          []Filter
	RawCheck         [CheckSizeMax]byte
	IgnoreCheck      bool
}

func vliIsValid(v uint64) bool { return v <= VLIMax || v == VLIUnknown }
func vliCeil4(v uint64) uint64 { return (v + 3) &^ 3 }

func blockUnpaddedSize(block *Block) uint64 {
	if block == nil || block.Version > 1 ||
		block.HeaderSize < BlockHeaderSizeMin || block.HeaderSize > BlockHeaderSizeMax ||
		block.HeaderSize&3 != 0 || !vliIsValid(block.CompressedSize) ||
		block.CompressedSize == 0 || block.Check < 0 || block.Check > CheckIDMax {
		return 0
	}
	if block.CompressedSize == VLIUnknown {
		return VLIUnknown
	}
	unpadded := block.CompressedSize + uint64(block.HeaderSize) + uint64(CheckSize(block.Check))
	if unpadded > unpaddedSizeMax {
		return 0
	}
	return unpadded
}

func blockTotalSize(block *Block) uint64 {
	unpadded := blockUnpaddedSize(block)
	if unpadded != VLIUnknown {
		unpadded = vliCeil4(unpadded)
	}
	return unpadded
}

func blockCompressedSize(block *Block, unpaddedSize uint64) Ret {
	if blockUnpaddedSize(block) == 0 {
		return ProgError
	}
	containerSize := uint64(block.HeaderSize) + uint64(CheckSize(block.Check))
	if unpaddedSize <= containerSize {
		return DataError
	}
	compressedSize := unpaddedSize - containerSize
	if block.CompressedSize != VLIUnknown && block.CompressedSize != compressedSize {
		return DataError
	}
	block.CompressedSize = compressedSize
	return OK
}

func blockHeaderSizeDecode(b byte) uint32 { return (uint32(b) + 1) * 4 }

func filterFlagsSize(filter *Filter) (uint32, Ret) {
	if filter.ID >= FilterReservedStart {
		return 0, ProgError
	}
	size, ret := PropertiesSize(filter)
	if ret != OK {
		return 0, ret
	}
	size += vliSize(filter.ID) + vliSize(uint64(size))
	return size, OK
}

func filterFlagsEncode(filter *Filter, out []byte, outPos *int, outSize int) Ret {
	if filter.ID >= FilterReservedStart {
		return ProgError
	}
	if ret := vliEncode(filter.ID, nil, out, outPos, outSize); ret != OK {
		return ret
	}
	propsSize, ret := PropertiesSize(filter)
	if ret != OK {
		return ret
	}
	if ret := vliEncode(uint64(propsSize), nil, out, outPos, outSize); ret != OK {
		return ret
	}
	if outSize-*outPos < int(propsSize) {
		return ProgError
	}
	if ret := PropertiesEncode(filter, out[*outPos:]); ret != OK {
		return ret
	}
	*outPos += int(propsSize)
	return OK
}

func filterFlagsDecode(filter *Filter, in []byte, inPos *int, inSize int) Ret {
	filter.Options = nil
	if ret := vliDecode(&filter.ID, nil, in, inPos, inSize); ret != OK {
		return ret
	}
	if filter.ID >= FilterReservedStart {
		return DataError
	}
	var propsSize uint64
	if ret := vliDecode(&propsSize, nil, in, inPos, inSize); ret != OK {
		return ret
	}
	if uint64(inSize-*inPos) < propsSize {
		return DataError
	}
	options, ret := PropertiesDecode(filter.ID, in[*inPos:*inPos+int(propsSize)])
	*inPos += int(propsSize)
	filter.Options = options
	return ret
}

func blockHeaderDecode(block *Block, in []byte) Ret {
	if block == nil || block.Filters == nil || in == nil {
		return ProgError
	}
	for i := range block.Filters {
		block.Filters[i].ID = VLIUnknown
		block.Filters[i].Options = nil
	}
	if block.Version > 1 {
		block.Version = 1
	}
	block.IgnoreCheck = false

	if blockHeaderSizeDecode(in[0]) != block.HeaderSize || block.Check < 0 || block.Check > CheckIDMax {
		return ProgError
	}
	inSize := int(block.HeaderSize) - 4
	if CRC32(in[:inSize], 0) != binary.LittleEndian.Uint32(in[inSize:]) {
		return DataError
	}
	if in[1]&0x3c != 0 {
		return OptionsError
	}
	inPos := 2

	if in[1]&0x40 != 0 {
		if ret := vliDecode(&block.CompressedSize, nil, in, &inPos, inSize); ret != OK {
			return ret
		}
		if blockUnpaddedSize(block) == 0 {
			return DataError
		}
	} else {
		block.CompressedSize = VLIUnknown
	}

	if in[1]&0x80 != 0 {
		if ret := vliDecode(&block.UncompressedSize, nil, in, &inPos, inSize); ret != OK {
			return ret
		}
	} else {
		block.UncompressedSize = VLIUnknown
	}

	filterCount := int(in[1]&3) + 1
	for i := 0; i < filterCount; i++ {
		if ret := filterFlagsDecode(&block.Filters[i], in, &inPos, inSize); ret != OK {
			return ret
		}
	}

	for inPos < inSize {
		if in[inPos] != 0 {
			return OptionsError
		}
		inPos++
	}
	return OK
}

const compressedSizeMax = (VLIMax - BlockHeaderSizeMax - CheckSizeMax) &^ 3

func blockHeaderSize(block *Block) Ret {
	if block.Version > 1 {
		return OptionsError
	}
	size := uint32(1 + 1 + 4)
	if block.CompressedSize != VLIUnknown {
		add := vliSize(block.CompressedSize)
		if add == 0 || block.CompressedSize == 0 {
			return ProgError
		}
		size += add
	}
	if block.UncompressedSize != VLIUnknown {
		add := vliSize(block.UncompressedSize)
		if add == 0 {
			return ProgError
		}
		size += add
	}
	if len(block.Filters) == 0 || block.Filters[0].ID == VLIUnknown {
		return ProgError
	}
	for i := 0; i < len(block.Filters) && block.Filters[i].ID != VLIUnknown; i++ {
		if i == FiltersMax {
			return ProgError
		}
		add, ret := filterFlagsSize(&block.Filters[i])
		if ret != OK {
			return ret
		}
		size += add
	}
	block.HeaderSize = (size + 3) &^ 3
	return OK
}

func blockHeaderEncode(block *Block, out []byte) Ret {
	if blockUnpaddedSize(block) == 0 || !vliIsValid(block.UncompressedSize) {
		return ProgError
	}
	outSize := int(block.HeaderSize) - 4
	out[0] = byte(outSize / 4)
	out[1] = 0
	outPos := 2
	if block.CompressedSize != VLIUnknown {
		if ret := vliEncode(block.CompressedSize, nil, out, &outPos, outSize); ret != OK {
			return ret
		}
		out[1] |= 0x40
	}
	if block.UncompressedSize != VLIUnknown {
		if ret := vliEncode(block.UncompressedSize, nil, out, &outPos, outSize); ret != OK {
			return ret
		}
		out[1] |= 0x80
	}
	if len(block.Filters) == 0 || block.Filters[0].ID == VLIUnknown {
		return ProgError
	}
	filterCount := 0
	for {
		if filterCount == FiltersMax {
			return ProgError
		}
		if ret := filterFlagsEncode(&block.Filters[filterCount], out, &outPos, outSize); ret != OK {
			return ret
		}
		filterCount++
		if filterCount >= len(block.Filters) || block.Filters[filterCount].ID == VLIUnknown {
			break
		}
	}
	out[1] |= byte(filterCount - 1)
	for i := outPos; i < outSize; i++ {
		out[i] = 0
	}
	binary.LittleEndian.PutUint32(out[outSize:], CRC32(out[:outSize], 0))
	return OK
}
