// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma simple/riscv.c.

package lzma

import "encoding/binary"

func notAUIPCPair(auipc, inst2 uint32) bool {
	return (((auipc << 8) ^ (inst2 - 3)) & 0xf8003) != 0
}

func notSpecialAUIPC(auipc, inst2RS1 uint32) bool {
	return ((auipc - 0x3117) << 18) >= (inst2RS1 & 0x1d)
}

func riscvEncode(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	if len(buffer) < 8 {
		return 0
	}
	size := len(buffer) - 8
	i := 0
	for i = 0; i <= size; i += 2 {
		inst := uint32(buffer[i])

		if inst == 0xef {
			// JAL
			b1 := uint32(buffer[i+1])
			if b1&0x0d != 0 {
				continue
			}
			b2 := uint32(buffer[i+2])
			b3 := uint32(buffer[i+3])
			pc := nowPos + uint32(i)

			addr := ((b1 & 0xf0) << 8) |
				((b2 & 0x0f) << 16) |
				((b2 & 0x10) << 7) |
				((b2 & 0xe0) >> 4) |
				((b3 & 0x7f) << 4) |
				((b3 & 0x80) << 13)
			addr += pc

			buffer[i+1] = byte((b1 & 0x0f) | ((addr >> 13) & 0xf0))
			buffer[i+2] = byte(addr >> 9)
			buffer[i+3] = byte(addr >> 1)
			i += 4 - 2
		} else if inst&0x7f == 0x17 {
			// AUIPC
			inst |= uint32(buffer[i+1]) << 8
			inst |= uint32(buffer[i+2]) << 16
			inst |= uint32(buffer[i+3]) << 24

			if inst&0xe80 != 0 {
				inst2 := binary.LittleEndian.Uint32(buffer[i+4:])
				if notAUIPCPair(inst, inst2) {
					i += 6 - 2
					continue
				}

				addr := inst & 0xfffff000
				addr += (inst2 >> 20) - ((inst2 >> 19) & 0x1000)
				addr += nowPos + uint32(i)

				inst = 0x17 | (2 << 7) | (inst2 << 12)
				binary.LittleEndian.PutUint32(buffer[i:], inst)
				binary.BigEndian.PutUint32(buffer[i+4:], addr)
			} else {
				fakeRS1 := inst >> 27
				if notSpecialAUIPC(inst, fakeRS1) {
					i += 4 - 2
					continue
				}

				fakeAddr := binary.LittleEndian.Uint32(buffer[i+4:])
				fakeInst2 := (inst >> 12) | (fakeAddr << 20)
				inst = 0x17 | (fakeRS1 << 7) | (fakeAddr & 0xfffff000)
				binary.LittleEndian.PutUint32(buffer[i:], inst)
				binary.LittleEndian.PutUint32(buffer[i+4:], fakeInst2)
			}
			i += 8 - 2
		}
	}
	return i
}

func simpleRISCVEncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, riscvEncode, nil, 8, 2, true)
}

func riscvDecode(simple any, nowPos uint32, isEncoder bool, buffer []byte) int {
	if len(buffer) < 8 {
		return 0
	}
	size := len(buffer) - 8
	i := 0
	for i = 0; i <= size; i += 2 {
		inst := uint32(buffer[i])

		if inst == 0xef {
			// JAL
			b1 := uint32(buffer[i+1])
			if b1&0x0d != 0 {
				continue
			}
			b2 := uint32(buffer[i+2])
			b3 := uint32(buffer[i+3])
			pc := nowPos + uint32(i)

			addr := ((b1 & 0xf0) << 13) | (b2 << 9) | (b3 << 1)
			addr -= pc

			buffer[i+1] = byte((b1 & 0x0f) | ((addr >> 8) & 0xf0))
			buffer[i+2] = byte(((addr >> 16) & 0x0f) |
				((addr >> 7) & 0x10) | ((addr << 4) & 0xe0))
			buffer[i+3] = byte(((addr >> 4) & 0x7f) | ((addr >> 13) & 0x80))
			i += 4 - 2
		} else if inst&0x7f == 0x17 {
			// AUIPC
			var inst2 uint32
			inst |= uint32(buffer[i+1]) << 8
			inst |= uint32(buffer[i+2]) << 16
			inst |= uint32(buffer[i+3]) << 24

			if inst&0xe80 != 0 {
				inst2 = binary.LittleEndian.Uint32(buffer[i+4:])
				if notAUIPCPair(inst, inst2) {
					i += 6 - 2
					continue
				}

				addr := inst & 0xfffff000
				addr += inst2 >> 20
				inst = 0x17 | (2 << 7) | (inst2 << 12)
				inst2 = addr
			} else {
				inst2RS1 := inst >> 27
				if notSpecialAUIPC(inst, inst2RS1) {
					i += 4 - 2
					continue
				}

				addr := binary.BigEndian.Uint32(buffer[i+4:])
				addr -= nowPos + uint32(i)
				inst2 = (inst >> 12) | (addr << 20)
				inst = 0x17 | (inst2RS1 << 7) | ((addr + 0x800) & 0xfffff000)
			}

			binary.LittleEndian.PutUint32(buffer[i:], inst)
			binary.LittleEndian.PutUint32(buffer[i+4:], inst2)
			i += 8 - 2
		}
	}
	return i
}

func simpleRISCVDecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return simpleCoderInit(next, filters, riscvDecode, nil, 8, 2, false)
}
