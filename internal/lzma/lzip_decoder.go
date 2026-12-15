// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/lzip_decoder.c: decodes .lz
// (lzip) files.

package lzma

import "encoding/binary"

// .lz format version 0 lacks the 64-bit Member size field in the footer.
const (
	lzipV0FooterSize  = 12
	lzipV1FooterSize  = 20
	lzipFooterSizeMax = lzipV1FooterSize
)

// lc/lp/pb are hardcoded in the .lz format.
const (
	lzipLC = 3
	lzipLP = 0
	lzipPB = 2
)

const (
	lzipSeqIDString = iota
	lzipSeqVersion
	lzipSeqDictSize
	lzipSeqCoderInit
	lzipSeqLZMAStream
	lzipSeqMemberFooter
)

// The "ID string" or magic bytes are "LZIP" in US-ASCII.
var lzipIDString = [4]byte{0x4C, 0x5A, 0x49, 0x50}

type lzipCoder struct {
	sequence int

	// .lz member format version
	version uint32

	// CRC32 of the uncompressed data in the .lz member
	crc32 uint32

	// Uncompressed size of the .lz member
	uncompressedSize uint64

	// Compressed size of the .lz member
	memberSize uint64

	// Memory usage limit
	memlimit uint64

	// Amount of memory actually needed
	memusage uint64

	// If true, GetCheck is returned after decoding the header fields. As
	// all files use CRC32 this is redundant but it's implemented anyway
	// since the initialization functions supports all other flags in
	// addition to TellAnyCheck.
	tellAnyCheck bool

	// If true, we won't calculate or verify the CRC32 of the uncompressed
	// data.
	ignoreCheck bool

	// If true, we will decode concatenated .lz members and stop if non-.lz
	// data is seen after at least one member has been successfully
	// decoded.
	concatenated bool

	// When decoding concatenated .lz members, this is true as long as we
	// are decoding the first .lz member. This is needed to avoid incorrect
	// FormatError in case there is non-.lz data at the end of the file.
	firstMember bool

	// Reading position in the header and footer fields
	pos int

	// Buffer to hold the .lz footer fields
	buffer [lzipFooterSizeMax]byte

	// Options decoded from the .lz header that needed to initialize the
	// LZMA1 decoder.
	options OptionsLZMA

	// LZMA1 decoder
	lzmaDecoder nextCoder
}

func lzipDecode(coderAny any, in []byte, inPos *int, inSize int, out []byte, outPos *int, outSize int, action Action) Ret {
	coder := coderAny.(*lzipCoder)

	for {
		switch coder.sequence {
		case lzipSeqIDString:
			for coder.pos < len(lzipIDString) {
				if *inPos >= inSize {
					// If we are on the 2nd+ concatenated member and the
					// input ends before we can read the magic bytes, we
					// discard the bytes that were already read (up to 3)
					// and finish. See the reasoning below.
					if !coder.firstMember && action == Finish {
						return StreamEnd
					}
					return OK
				}

				if in[*inPos] != lzipIDString[coder.pos] {
					// The .lz format allows putting non-.lz data at the
					// end of the file. If we have seen at least one valid
					// .lz member already, then we won't consume the byte
					// at *inPos and will return StreamEnd. This way apps
					// can easily locate and read the non-.lz data after
					// the .lz member(s).
					//
					// NOTE: If the first 1-3 bytes of the non-.lz data
					// match the .lz ID string then the first 1-3 bytes of
					// the junk will get ignored by us. If apps want to
					// properly locate the trailing data they must ensure
					// that the first byte of their custom data isn't the
					// same as the first byte of .lz ID string. With the
					// liblzma API we cannot rewind the input position
					// across calls to lzma_code().
					if !coder.firstMember {
						return StreamEnd
					}
					return FormatError
				}

				*inPos++
				coder.pos++
			}

			coder.pos = 0

			coder.crc32 = 0
			coder.uncompressedSize = 0
			coder.memberSize = uint64(len(lzipIDString))

			coder.sequence = lzipSeqVersion
			fallthrough

		case lzipSeqVersion:
			if *inPos >= inSize {
				return OK
			}

			coder.version = uint32(in[*inPos])
			*inPos++

			// We support version 0 and unextended version 1.
			if coder.version > 1 {
				return OptionsError
			}

			coder.memberSize++
			coder.sequence = lzipSeqDictSize

			// .lz versions 0 and 1 use CRC32 as the integrity check so if
			// the application wanted to know that (TellAnyCheck) we can
			// tell it now.
			if coder.tellAnyCheck {
				return GetCheck
			}
			fallthrough

		case lzipSeqDictSize:
			if *inPos >= inSize {
				return OK
			}

			ds := uint32(in[*inPos])
			*inPos++
			coder.memberSize++

			// The five lowest bits are for the base-2 logarithm of the
			// dictionary size and the highest three bits are the
			// fractional part (0/16 to 7/16) that will be subtracted to
			// get the final value.
			//
			// For example, with 0xB5:
			//     b2log = 21
			//     fracnum = 5
			//     dict_size = 2^21 - 2^21 * 5 / 16 = 1408 KiB
			b2log := ds & 0x1F
			fracnum := ds >> 5

			// The format versions 0 and 1 allow dictionary size in the
			// range [4 KiB, 512 MiB].
			if b2log < 12 || b2log > 29 || (b2log == 12 && fracnum > 0) {
				return DataError
			}

			//   2^[b2log] - 2^[b2log] * [fracnum] / 16
			// = 2^[b2log] - [fracnum] * 2^([b2log] - 4)
			coder.options.DictSize = uint32(1)<<b2log - fracnum<<(b2log-4)

			coder.options.PresetDict = nil
			coder.options.LC = lzipLC
			coder.options.LP = lzipLP
			coder.options.PB = lzipPB

			// Calculate the memory usage.
			coder.memusage = lzmaDecoderMemusageNoCheck(&coder.options) + memusageBase

			// Initialization is a separate step because if we return
			// MemlimitError we need to be able to restart after the
			// memlimit has been increased.
			coder.sequence = lzipSeqCoderInit
			fallthrough

		case lzipSeqCoderInit:
			if coder.memusage > coder.memlimit {
				return MemlimitError
			}

			filters := []filterInfo{
				{id: FilterLZMA1, init: lzmaDecoderInit, options: &coder.options},
				{id: VLIUnknown},
			}

			if ret := nextFilterInit(&coder.lzmaDecoder, filters); ret != OK {
				coder.lzmaDecoder.endCoder()
				return ret
			}

			coder.crc32 = 0
			coder.sequence = lzipSeqLZMAStream
			fallthrough

		case lzipSeqLZMAStream:
			inStart := *inPos
			outStart := *outPos

			ret := coder.lzmaDecoder.code(coder.lzmaDecoder.coder,
				in, inPos, inSize, out, outPos, outSize, action)

			outUsed := *outPos - outStart

			coder.memberSize += uint64(*inPos - inStart)
			coder.uncompressedSize += uint64(outUsed)

			// Don't update the CRC32 if the integrity check will be
			// ignored or if there was no new output.
			if !coder.ignoreCheck && outUsed > 0 {
				coder.crc32 = CRC32(out[outStart:*outPos], coder.crc32)
			}

			if ret != StreamEnd {
				return ret
			}

			coder.sequence = lzipSeqMemberFooter
			fallthrough

		case lzipSeqMemberFooter:
			// The footer of .lz version 0 lacks the Member size field.
			// This is the only difference between version 0 and
			// unextended version 1 formats.
			footerSize := lzipV1FooterSize
			if coder.version == 0 {
				footerSize = lzipV0FooterSize
			}

			// Copy the CRC32, Data size, and Member size fields to the
			// internal buffer.
			bufcpy(in, inPos, inSize, coder.buffer[:], &coder.pos, footerSize)

			// Return if we didn't get the whole footer yet.
			if coder.pos < footerSize {
				return OK
			}

			coder.pos = 0
			coder.memberSize += uint64(footerSize)

			// Check that the footer fields match the observed data.
			if !coder.ignoreCheck && coder.crc32 != binary.LittleEndian.Uint32(coder.buffer[0:]) {
				return DataError
			}

			if coder.uncompressedSize != binary.LittleEndian.Uint64(coder.buffer[4:]) {
				return DataError
			}

			if coder.version > 0 {
				// .lz version 0 has no Member size field.
				if coder.memberSize != binary.LittleEndian.Uint64(coder.buffer[12:]) {
					return DataError
				}
			}

			// Decoding is finished if we weren't requested to decode more
			// than one .lz member.
			if !coder.concatenated {
				return StreamEnd
			}

			coder.firstMember = false
			coder.sequence = lzipSeqIDString

		default:
			return ProgError
		}
	}
}

func lzipDecoderEnd(coderAny any) {
	coderAny.(*lzipCoder).lzmaDecoder.endCoder()
}

func lzipDecoderGetCheck(coderAny any) Check {
	return CheckCRC32
}

func lzipDecoderMemconfig(coderAny any, memusage, oldMemlimit *uint64, newMemlimit uint64) Ret {
	coder := coderAny.(*lzipCoder)

	*memusage = coder.memusage
	*oldMemlimit = coder.memlimit

	if newMemlimit != 0 {
		if newMemlimit < coder.memusage {
			return MemlimitError
		}
		coder.memlimit = newMemlimit
	}
	return OK
}

func lzipDecoderInit(next *nextCoder, memlimit uint64, flags uint32) Ret {
	if funcKey(lzipDecoderInit) != next.init {
		next.endCoder()
	}
	next.init = funcKey(lzipDecoderInit)

	if flags&^supportedFlags != 0 {
		return OptionsError
	}

	coder, _ := next.coder.(*lzipCoder)
	if coder == nil {
		coder = &lzipCoder{memusage: memusageBase}
		next.coder = coder
		next.code = lzipDecode
		next.end = lzipDecoderEnd
		next.getCheck = lzipDecoderGetCheck
		next.memconfig = lzipDecoderMemconfig
		coder.lzmaDecoder.reset()
	}

	// On reinitialization, free the cached memory if its memory usage
	// exceeds the new memlimit.
	if coder.memusage > memlimit {
		coder.lzmaDecoder.endCoder()
		coder.memusage = memusageBase
	}

	coder.sequence = lzipSeqIDString
	coder.memlimit = max(uint64(1), memlimit)
	coder.tellAnyCheck = flags&TellAnyCheck != 0
	coder.ignoreCheck = flags&IgnoreCheck != 0
	coder.concatenated = flags&Concatenated != 0
	coder.firstMember = true
	coder.pos = 0
	return OK
}

// LzipDecoder is lzma_lzip_decoder.
func LzipDecoder(strm *Stream, memlimit uint64, flags uint32) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return lzipDecoderInit(next, memlimit, flags)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}
