// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma simple/x86.c, simple/powerpc.c,
// simple/arm.c, simple/armthumb.c and simple/sparc.c.

package lzma

import "encoding/binary"

type simpleX86 struct {
	prevMask uint32
}

func x86TestMSByte(b uint32) bool { return (b+1)&0xfe == 0 }

func x86Code(simpleAny any, nowPos uint32, isEncoder bool, buffer []byte) int {
	size := len(buffer)
	if size <= 4 {
		return 0
	}
	size -= 4
	nowPos += 5

	simple := simpleAny.(*simpleX86)
	prevMask := simple.prevMask
	prevPos := 0
	i := 0
	for i = 0; i < size; i++ {
		if buffer[i]&0xfe != 0xe8 {
			continue
		}

		dist := i - prevPos
		if dist > 3 {
			prevMask = 0
		} else {
			prevMask >>= dist
		}
		prevPos = i

		if x86TestMSByte(uint32(buffer[i+4])) && (prevMask == 0 ||
			(prevMask <= 4 && prevMask != 3 &&
				!x86TestMSByte(uint32(buffer[i+1+int(prevMask>>1)])))) {
			src := binary.LittleEndian.Uint32(buffer[i+1:])
			pc := nowPos + uint32(i)
			if !isEncoder {
				pc = 0 - pc
			}
			dest := src + pc

			if prevMask != 0 {
				j := (prevMask & 6) << 2
				if x86TestMSByte(dest >> j) {
					dest ^= (uint32(0x100) << j) - 1
					dest += pc
				}
			}

			dest &= 0x01ffffff
			dest |= 0 - (dest & 0x01000000)
			binary.LittleEndian.PutUint32(buffer[i+1:], dest)
			i += 4
		} else {
			prevMask |= 1 << 3
		}
	}

	dist := i - prevPos
	if dist > 3 {
		simple.prevMask = 0
	} else {
		simple.prevMask = prevMask >> dist
	}
	return i
}

func x86CoderInit(next *nextCoder, filters []filterInfo, isEncoder bool) Ret {
	ret := simpleCoderInit(next, filters, x86Code,
		func() any { return &simpleX86{} }, 5, 1, isEncoder)
	if ret == OK {
		coder := next.coder.(*simpleCoder)
		coder.simple.(*simpleX86).prevMask = 0
	}
	return ret
}

func simpleX86EncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return x86CoderInit(next, filters, true)
}
func simpleX86DecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return x86CoderInit(next, filters, false)
}

func powerpcCode(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	size := len(buffer) &^ 3
	i := 0
	for i = 0; i < size; i += 4 {
		if buffer[i]>>2 == 0x12 && buffer[i+3]&3 == 1 {
			src := ((uint32(buffer[i]) & 3) << 24) |
				(uint32(buffer[i+1]) << 16) |
				(uint32(buffer[i+2]) << 8) |
				(uint32(buffer[i+3]) &^ 3)
			var dest uint32
			if isEncoder {
				dest = nowPos + uint32(i) + src
			} else {
				dest = src - (nowPos + uint32(i))
			}
			buffer[i] = 0x48 | byte((dest>>24)&0x03)
			buffer[i+1] = byte(dest >> 16)
			buffer[i+2] = byte(dest >> 8)
			buffer[i+3] &= 0x03
			buffer[i+3] |= byte(dest)
		}
	}
	return i
}

func simplePowerPCEncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, powerpcCode, nil, 4, 4, true)
}
func simplePowerPCDecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, powerpcCode, nil, 4, 4, false)
}

func armCode(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	size := len(buffer) &^ 3
	i := 0
	for i = 0; i < size; i += 4 {
		if buffer[i+3] == 0xeb {
			src := (uint32(buffer[i+2]) << 16) |
				(uint32(buffer[i+1]) << 8) | uint32(buffer[i])
			src <<= 2
			var dest uint32
			if isEncoder {
				dest = nowPos + uint32(i) + 8 + src
			} else {
				dest = src - (nowPos + uint32(i) + 8)
			}
			dest >>= 2
			buffer[i+2] = byte(dest >> 16)
			buffer[i+1] = byte(dest >> 8)
			buffer[i] = byte(dest)
		}
	}
	return i
}

func simpleARMEncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, armCode, nil, 4, 4, true)
}
func simpleARMDecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, armCode, nil, 4, 4, false)
}

func armThumbCode(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	if len(buffer) < 4 {
		return 0
	}
	size := len(buffer) - 4
	i := 0
	for i = 0; i <= size; i += 2 {
		if buffer[i+1]&0xf8 == 0xf0 && buffer[i+3]&0xf8 == 0xf8 {
			src := ((uint32(buffer[i+1]) & 7) << 19) |
				(uint32(buffer[i]) << 11) |
				((uint32(buffer[i+3]) & 7) << 8) |
				uint32(buffer[i+2])
			src <<= 1
			var dest uint32
			if isEncoder {
				dest = nowPos + uint32(i) + 4 + src
			} else {
				dest = src - (nowPos + uint32(i) + 4)
			}
			dest >>= 1
			buffer[i+1] = 0xf0 | byte((dest>>19)&0x7)
			buffer[i] = byte(dest >> 11)
			buffer[i+3] = 0xf8 | byte((dest>>8)&0x7)
			buffer[i+2] = byte(dest)
			i += 2
		}
	}
	return i
}

func simpleARMThumbEncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, armThumbCode, nil, 4, 2, true)
}
func simpleARMThumbDecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, armThumbCode, nil, 4, 2, false)
}

func sparcCode(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	size := len(buffer) &^ 3
	i := 0
	for i = 0; i < size; i += 4 {
		if (buffer[i] == 0x40 && buffer[i+1]&0xc0 == 0x00) ||
			(buffer[i] == 0x7f && buffer[i+1]&0xc0 == 0xc0) {
			src := (uint32(buffer[i]) << 24) | (uint32(buffer[i+1]) << 16) |
				(uint32(buffer[i+2]) << 8) | uint32(buffer[i+3])
			src <<= 2
			var dest uint32
			if isEncoder {
				dest = nowPos + uint32(i) + src
			} else {
				dest = src - (nowPos + uint32(i))
			}
			dest >>= 2
			dest = (((0 - ((dest >> 22) & 1)) << 22) & 0x3fffffff) |
				(dest & 0x3fffff) | 0x40000000
			buffer[i] = byte(dest >> 24)
			buffer[i+1] = byte(dest >> 16)
			buffer[i+2] = byte(dest >> 8)
			buffer[i+3] = byte(dest)
		}
	}
	return i
}

func simpleSPARCEncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, sparcCode, nil, 4, 4, true)
}
func simpleSPARCDecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, sparcCode, nil, 4, 4, false)
}
