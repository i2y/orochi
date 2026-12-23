// SPDX-License-Identifier: 0BSD
//
// This file is a Go translation of the public types and constants of
// xz 5.8.5's liblzma that orochi's _lzma module uses.

// Package lzma is a faithful translation of the single-threaded parts of
// xz 5.8.5's liblzma. It uses only Go's standard library.
package lzma

import (
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"math"
)

type Ret int

const (
	OK               Ret = 0
	StreamEnd        Ret = 1
	NoCheck          Ret = 2
	UnsupportedCheck Ret = 3
	GetCheck         Ret = 4
	MemError         Ret = 5
	MemlimitError    Ret = 6
	FormatError      Ret = 7
	OptionsError     Ret = 8
	DataError        Ret = 9
	BufError         Ret = 10
	ProgError        Ret = 11
	SeekNeeded       Ret = 12
	retInternal1     Ret = 101
	retInternal2     Ret = 102
	retInternal3     Ret = 103
	retInternal4     Ret = 104
	retInternal5     Ret = 105
	retInternal6     Ret = 106
	retInternal7     Ret = 107
	retInternal8     Ret = 108
	timedOut             = retInternal1
	indexDetected        = retInternal2
)

type Action int

const (
	Run         Action = 0
	SyncFlush   Action = 1
	FullFlush   Action = 2
	Finish      Action = 3
	FullBarrier Action = 4
)

const actionMax = int(FullBarrier)

const (
	TellNoCheck          uint32 = 1 << 0
	TellUnsupportedCheck uint32 = 1 << 1
	TellAnyCheck         uint32 = 1 << 2
	IgnoreCheck          uint32 = 1 << 4
	Concatenated         uint32 = 1 << 5
	FailFast             uint32 = 1 << 6
)

type Check int

const (
	CheckNone   Check = 0
	CheckCRC32  Check = 1
	CheckCRC64  Check = 4
	CheckSHA256 Check = 10
)

const CheckIDMax = 15
const CheckSizeMax = 64

// CheckIsSupported is lzma_check_is_supported. This translation has none,
// CRC32, CRC64 and SHA-256, as a full liblzma build does.
func CheckIsSupported(check Check) bool {
	switch check {
	case CheckNone, CheckCRC32, CheckCRC64, CheckSHA256:
		return true
	}
	return false
}

// CheckSize is lzma_check_size.
func CheckSize(check Check) uint32 {
	if check < 0 || check > CheckIDMax {
		return math.MaxUint32
	}
	return uint32([...]uint8{
		0,
		4, 4, 4,
		8, 8, 8,
		16, 16, 16,
		32, 32, 32,
		64, 64, 64,
	}[check])
}

// CRC32 is lzma_crc32.
func CRC32(buf []byte, crc uint32) uint32 {
	return crc32.Update(crc, crc32.IEEETable, buf)
}

// CRC64 is lzma_crc64.
func CRC64(buf []byte, crc uint64) uint64 {
	// MakeTable makes the tables of ECMA at its first call.
	return crc64.Update(crc, crc64.MakeTable(crc64.ECMA), buf)
}

// checkState is lzma_check_state. The small integer checks keep their
// running values directly; SHA-256 uses crypto/sha256's streaming state.
type checkState struct {
	crc32 uint32
	crc64 uint64
	sha   hash.Hash
	buf   [CheckSizeMax]byte
}

func (c *checkState) init(check Check) {
	*c = checkState{}
	switch check {
	case CheckSHA256:
		c.sha = sha256.New()
	}
}

func (c *checkState) update(check Check, buf []byte) {
	switch check {
	case CheckCRC32:
		c.crc32 = CRC32(buf, c.crc32)
	case CheckCRC64:
		c.crc64 = CRC64(buf, c.crc64)
	case CheckSHA256:
		c.sha.Write(buf)
	}
}

func (c *checkState) finish(check Check) {
	switch check {
	case CheckCRC32:
		binary.LittleEndian.PutUint32(c.buf[:4], c.crc32)
	case CheckCRC64:
		binary.LittleEndian.PutUint64(c.buf[:8], c.crc64)
	case CheckSHA256:
		sum := c.sha.Sum(nil)
		copy(c.buf[:32], sum)
	}
}

const (
	VLIMax     uint64 = math.MaxUint64 / 2
	VLIUnknown uint64 = math.MaxUint64
)

const VLIBytesMax = 9

const (
	FiltersMax = 4

	FilterReservedStart uint64 = 1 << 62

	FilterLZMA1    uint64 = 0x4000000000000001
	FilterLZMA1EXT uint64 = 0x4000000000000002
	FilterLZMA2    uint64 = 0x21
	FilterDelta    uint64 = 0x03
	FilterX86      uint64 = 0x04
	FilterPowerPC  uint64 = 0x05
	FilterIA64     uint64 = 0x06
	FilterARM      uint64 = 0x07
	FilterARMThumb uint64 = 0x08
	FilterSPARC    uint64 = 0x09
	FilterARM64    uint64 = 0x0A
	FilterRISCV    uint64 = 0x0B
)

type MatchFinder int

const (
	MFHC3 MatchFinder = 0x03
	MFHC4 MatchFinder = 0x04
	MFBT2 MatchFinder = 0x12
	MFBT3 MatchFinder = 0x13
	MFBT4 MatchFinder = 0x14
)

type Mode int

const (
	ModeFast   Mode = 1
	ModeNormal Mode = 2
)

const (
	DictSizeMin     uint32 = 4096
	DictSizeDefault uint32 = 1 << 23

	LCLPMin              = 0
	LCLPMax              = 4
	LCDefault            = 3
	LPDefault            = 0
	PBMin                = 0
	PBMax                = 4
	PBDefault            = 2
	PresetExtreme uint32 = 1 << 31
)

// OptionsLZMA is lzma_options_lzma. The LZMA1EXT fields are translated even
// though _lzma does not expose LZMA1EXT.
type OptionsLZMA struct {
	DictSize       uint32
	PresetDict     []byte
	PresetDictSize uint32
	LC             uint32
	LP             uint32
	PB             uint32
	Mode           Mode
	NiceLen        uint32
	MF             MatchFinder
	Depth          uint32
	ExtFlags       uint32
	ExtSizeLow     uint32
	ExtSizeHigh    uint32
}

func (o *OptionsLZMA) clone() *OptionsLZMA {
	if o == nil {
		return nil
	}
	n := *o
	if o.PresetDict != nil {
		n.PresetDict = append([]byte(nil), o.PresetDict...)
	}
	return &n
}

const (
	DeltaTypeByte = 0
	DeltaDistMin  = 1
	DeltaDistMax  = 256
)

// OptionsDelta is lzma_options_delta.
type OptionsDelta struct {
	Type int
	Dist uint32
}

func (o *OptionsDelta) clone() *OptionsDelta {
	if o == nil {
		return nil
	}
	n := *o
	return &n
}

// OptionsSimple is lzma_options_bcj.
type OptionsSimple struct {
	StartOffset uint32
}

func (o *OptionsSimple) clone() *OptionsSimple {
	if o == nil {
		return nil
	}
	n := *o
	return &n
}

// Filter is lzma_filter. Options is nil or one of *OptionsLZMA,
// *OptionsDelta and *OptionsSimple.
type Filter struct {
	ID      uint64
	Options any
}

func cloneOptions(options any) any {
	switch o := options.(type) {
	case *OptionsLZMA:
		return o.clone()
	case *OptionsDelta:
		return o.clone()
	case *OptionsSimple:
		return o.clone()
	case nil:
		return nil
	default:
		// liblzma copies unknown filter options only when the pointer is
		// NULL. In this Go API an unknown non-nil representation cannot be
		// copied safely, so filter validation rejects it first.
		return options
	}
}

func cloneFilters(src []Filter) []Filter {
	dst := make([]Filter, len(src))
	for i := range src {
		dst[i].ID = src[i].ID
		dst[i].Options = cloneOptions(src[i].Options)
	}
	return dst
}
