// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma simple/ia64.c and simple/arm64.c.

package lzma

import "encoding/binary"

func ia64Code(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	var branchTable = [32]uint32{
		0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0,
		4, 4, 6, 6, 0, 0, 7, 7,
		4, 4, 0, 0, 4, 4, 0, 0,
	}
	size := len(buffer) &^ 15
	i := 0
	for i = 0; i < size; i += 16 {
		instrTemplate := uint32(buffer[i] & 0x1f)
		mask := branchTable[instrTemplate]
		bitPos := uint32(5)

		for slot := uint32(0); slot < 3; slot, bitPos = slot+1, bitPos+41 {
			if ((mask >> slot) & 1) == 0 {
				continue
			}

			bytePos := int(bitPos >> 3)
			bitRes := bitPos & 0x7
			var instruction uint64
			for j := uint32(0); j < 6; j++ {
				instruction += uint64(buffer[i+int(j)+bytePos]) << (8 * j)
			}

			instNorm := instruction >> bitRes
			if ((instNorm>>37)&0xf) == 0x5 && ((instNorm>>9)&0x7) == 0 {
				src := uint32((instNorm >> 13) & 0xfffff)
				src |= uint32((instNorm>>36)&1) << 20
				src <<= 4

				var dest uint32
				if isEncoder {
					dest = nowPos + uint32(i) + src
				} else {
					dest = src - (nowPos + uint32(i))
				}
				dest >>= 4

				instNorm &^= uint64(0x8fffff) << 13
				instNorm |= uint64(dest&0xfffff) << 13
				instNorm |= uint64(dest&0x100000) << (36 - 20)

				instruction &= (uint64(1) << bitRes) - 1
				instruction |= instNorm << bitRes

				for j := uint32(0); j < 6; j++ {
					buffer[i+int(j)+bytePos] = byte(instruction >> (8 * j))
				}
			}
		}
	}
	return i
}

func simpleIA64EncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, ia64Code, nil, 16, 16, true)
}
func simpleIA64DecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, ia64Code, nil, 16, 16, false)
}

func arm64Code(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	size := len(buffer) &^ 3
	i := 0
	for i = 0; i < size; i += 4 {
		pc := nowPos + uint32(i)
		instr := binary.LittleEndian.Uint32(buffer[i:])

		if (instr >> 26) == 0x25 {
			src := instr
			instr = 0x94000000
			pc >>= 2
			if !isEncoder {
				pc = 0 - pc
			}
			instr |= (src + pc) & 0x03ffffff
			binary.LittleEndian.PutUint32(buffer[i:], instr)
		} else if instr&0x9f000000 == 0x90000000 {
			src := ((instr >> 29) & 3) | ((instr >> 3) & 0x001ffffc)
			if (src+0x00020000)&0x001c0000 != 0 {
				continue
			}
			instr &= 0x9000001f
			pc >>= 12
			if !isEncoder {
				pc = 0 - pc
			}
			dest := src + pc
			instr |= (dest & 3) << 29
			instr |= (dest & 0x0003fffc) << 3
			instr |= (0 - (dest & 0x00020000)) & 0x00e00000
			binary.LittleEndian.PutUint32(buffer[i:], instr)
		}
	}
	return i
}

func simpleARM64EncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, arm64Code, nil, 4, 4, true)
}
func simpleARM64DecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, arm64Code, nil, 4, 4, false)
}
