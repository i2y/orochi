// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/vli_encoder.c,
// common/vli_decoder.c, common/vli_size.c, common/stream_flags_common.c,
// common/stream_flags_encoder.c and common/stream_flags_decoder.c.

package lzma

import "encoding/binary"

func vliEncode(vli uint64, vliPos *int, out []byte, outPos *int, outSize int) Ret {
	vliPosInternal := 0
	single := vliPos == nil
	if single {
		vliPos = &vliPosInternal
		if *outPos >= outSize {
			return ProgError
		}
	} else if *outPos >= outSize {
		return BufError
	}

	if *vliPos >= VLIBytesMax || vli > VLIMax {
		return ProgError
	}
	vli >>= uint(*vliPos) * 7

	for vli >= 0x80 {
		*vliPos++
		out[*outPos] = byte(vli) | 0x80
		vli >>= 7
		*outPos++
		if *outPos == outSize {
			if single {
				return ProgError
			}
			return OK
		}
	}

	out[*outPos] = byte(vli)
	*outPos++
	*vliPos++
	if single {
		return OK
	}
	return StreamEnd
}

func vliDecode(vli *uint64, vliPos *int, in []byte, inPos *int, inSize int) Ret {
	vliPosInternal := 0
	single := vliPos == nil
	if single {
		vliPos = &vliPosInternal
		*vli = 0
		if *inPos >= inSize {
			return DataError
		}
	} else {
		if *vliPos == 0 {
			*vli = 0
		}
		if *vliPos >= VLIBytesMax || (*vli>>(uint(*vliPos)*7)) != 0 {
			return ProgError
		}
		if *inPos >= inSize {
			return BufError
		}
	}

	for {
		b := in[*inPos]
		*inPos++
		*vli += uint64(b&0x7f) << (uint(*vliPos) * 7)
		*vliPos++

		if b&0x80 == 0 {
			if b == 0x00 && *vliPos > 1 {
				return DataError
			}
			if single {
				return OK
			}
			return StreamEnd
		}

		if *vliPos == VLIBytesMax {
			return DataError
		}
		if *inPos >= inSize {
			break
		}
	}

	if single {
		return DataError
	}
	return OK
}

func vliSize(vli uint64) uint32 {
	if vli > VLIMax {
		return 0
	}
	i := uint32(0)
	for {
		vli >>= 7
		i++
		if vli == 0 {
			return i
		}
	}
}

const (
	StreamHeaderSize = 12
	streamFlagsSize  = 2
	BackwardSizeMin  = 4
	BackwardSizeMax  = uint64(1) << 34
)

var headerMagic = [6]byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}
var footerMagic = [2]byte{0x59, 0x5a}

type StreamFlags struct {
	Version      uint32
	BackwardSize uint64
	Check        Check
}

func isBackwardSizeValid(options *StreamFlags) bool {
	return options.BackwardSize >= BackwardSizeMin &&
		options.BackwardSize <= BackwardSizeMax &&
		options.BackwardSize&3 == 0
}

func streamFlagsCompare(a, b *StreamFlags) Ret {
	if a.Version != 0 || b.Version != 0 {
		return OptionsError
	}
	if a.Check < 0 || a.Check > CheckIDMax || b.Check < 0 || b.Check > CheckIDMax {
		return ProgError
	}
	if a.Check != b.Check {
		return DataError
	}
	if a.BackwardSize != VLIUnknown && b.BackwardSize != VLIUnknown {
		if !isBackwardSizeValid(a) || !isBackwardSizeValid(b) {
			return ProgError
		}
		if a.BackwardSize != b.BackwardSize {
			return DataError
		}
	}
	return OK
}

func streamFlagsEncode(options *StreamFlags, out []byte) bool {
	if options.Check < 0 || options.Check > CheckIDMax {
		return true
	}
	out[0] = 0
	out[1] = byte(options.Check)
	return false
}

func streamHeaderEncode(options *StreamFlags, out []byte) Ret {
	if options.Version != 0 {
		return OptionsError
	}
	copy(out, headerMagic[:])
	if streamFlagsEncode(options, out[len(headerMagic):]) {
		return ProgError
	}
	crc := CRC32(out[len(headerMagic):len(headerMagic)+streamFlagsSize], 0)
	binary.LittleEndian.PutUint32(out[len(headerMagic)+streamFlagsSize:], crc)
	return OK
}

func streamFooterEncode(options *StreamFlags, out []byte) Ret {
	if options.Version != 0 {
		return OptionsError
	}
	if !isBackwardSizeValid(options) {
		return ProgError
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(options.BackwardSize/4-1))
	if streamFlagsEncode(options, out[8:]) {
		return ProgError
	}
	crc := CRC32(out[4:4+4+streamFlagsSize], 0)
	binary.LittleEndian.PutUint32(out, crc)
	copy(out[10:], footerMagic[:])
	return OK
}

func streamFlagsDecode(options *StreamFlags, in []byte) bool {
	if in[0] != 0 || in[1]&0xf0 != 0 {
		return true
	}
	options.Version = 0
	options.Check = Check(in[1] & 0x0f)
	return false
}

func streamHeaderDecode(options *StreamFlags, in []byte) Ret {
	for i := range headerMagic {
		if in[i] != headerMagic[i] {
			return FormatError
		}
	}
	crc := CRC32(in[len(headerMagic):len(headerMagic)+streamFlagsSize], 0)
	if crc != binary.LittleEndian.Uint32(in[len(headerMagic)+streamFlagsSize:]) {
		return DataError
	}
	if streamFlagsDecode(options, in[len(headerMagic):]) {
		return OptionsError
	}
	options.BackwardSize = VLIUnknown
	return OK
}

func streamFooterDecode(options *StreamFlags, in []byte) Ret {
	if in[10] != footerMagic[0] || in[11] != footerMagic[1] {
		return FormatError
	}
	crc := CRC32(in[4:4+4+streamFlagsSize], 0)
	if crc != binary.LittleEndian.Uint32(in) {
		return DataError
	}
	if streamFlagsDecode(options, in[8:]) {
		return OptionsError
	}
	options.BackwardSize = uint64(binary.LittleEndian.Uint32(in[4:]))
	options.BackwardSize = (options.BackwardSize + 1) * 4
	return OK
}
