// Go translation of the shared declarations of zstd 1.6.0's lib/zstd.h: the
// types, enums and constants that both the compressor and the decompressor use.
//
// Copyright (c) Meta Platforms, Inc. and affiliates.
// All rights reserved.
//
// This source code is licensed under both the BSD-style license (found in the
// LICENSE file in the root directory of this source tree) and the GPLv2 (found
// in the COPYING file in the root directory of this source tree).
// You may select, at your option, one of the above-listed licenses.
//
// orochi selects the BSD-style license; it is the file LICENSE of this folder.

package zstd

const (
	VERSION_MAJOR   = 1
	VERSION_MINOR   = 6
	VERSION_RELEASE = 0
	VERSION_NUMBER  = VERSION_MAJOR*100*100 + VERSION_MINOR*100 + VERSION_RELEASE
	VERSION_STRING  = "1.6.0"
)

// VersionNumber is ZSTD_versionNumber.
func VersionNumber() int { return VERSION_NUMBER }

// VersionString is ZSTD_versionString.
func VersionString() string { return VERSION_STRING }

const CLEVEL_DEFAULT = 3

const (
	MAGICNUMBER           uint32 = 0xFD2FB528
	MAGIC_DICTIONARY      uint32 = 0xEC30A437
	MAGIC_SKIPPABLE_START uint32 = 0x184D2A50 // 16 values, to 0x184D2A5F
	MAGIC_SKIPPABLE_MASK  uint32 = 0xFFFFFFF0
)

const (
	BLOCKSIZELOG_MAX = 17
	BLOCKSIZE_MAX    = 1 << BLOCKSIZELOG_MAX
)

const (
	CONTENTSIZE_UNKNOWN uint64 = 1<<64 - 1
	CONTENTSIZE_ERROR   uint64 = 1<<64 - 2
)

// The limits of the parameters. orochi: they are those of a 64-bit system.
const (
	WINDOWLOG_MAX           = 31
	WINDOWLOG_MIN           = 10
	HASHLOG_MAX             = 30
	HASHLOG_MIN             = 6
	CHAINLOG_MAX            = 30
	CHAINLOG_MIN            = HASHLOG_MIN
	SEARCHLOG_MAX           = WINDOWLOG_MAX - 1
	SEARCHLOG_MIN           = 1
	MINMATCH_MAX            = 7
	MINMATCH_MIN            = 3
	TARGETLENGTH_MAX        = BLOCKSIZE_MAX
	TARGETLENGTH_MIN        = 0
	STRATEGY_MIN            = fast
	STRATEGY_MAX            = btultra2
	BLOCKSIZE_MAX_MIN       = 1 << 10
	OVERLAPLOG_MIN          = 0
	OVERLAPLOG_MAX          = 9
	WINDOWLOG_LIMIT_DEFAULT = 27
	LDM_HASHLOG_MIN         = HASHLOG_MIN
	LDM_HASHLOG_MAX         = HASHLOG_MAX
	LDM_MINMATCH_MIN        = 4
	LDM_MINMATCH_MAX        = 4096
	LDM_BUCKETSIZELOG_MIN   = 1
	LDM_BUCKETSIZELOG_MAX   = 8
	LDM_HASHRATELOG_MIN     = 0
	LDM_HASHRATELOG_MAX     = WINDOWLOG_MAX - HASHLOG_MIN
)

// Strategy is ZSTD_strategy, from the fastest to the strongest.
type Strategy int

const (
	fast     Strategy = 1
	dfast    Strategy = 2
	greedy   Strategy = 3
	lazy     Strategy = 4
	lazy2    Strategy = 5
	btlazy2  Strategy = 6
	btopt    Strategy = 7
	btultra  Strategy = 8
	btultra2 Strategy = 9
)

// CParameter is ZSTD_cParameter.
type CParameter int

const (
	C_compressionLevel           CParameter = 100
	C_windowLog                  CParameter = 101
	C_hashLog                    CParameter = 102
	C_chainLog                   CParameter = 103
	C_searchLog                  CParameter = 104
	C_minMatch                   CParameter = 105
	C_targetLength               CParameter = 106
	C_strategy                   CParameter = 107
	C_targetCBlockSize           CParameter = 130
	C_enableLongDistanceMatching CParameter = 160
	C_ldmHashLog                 CParameter = 161
	C_ldmMinMatch                CParameter = 162
	C_ldmBucketSizeLog           CParameter = 163
	C_ldmHashRateLog             CParameter = 164
	C_contentSizeFlag            CParameter = 200
	C_checksumFlag               CParameter = 201
	C_dictIDFlag                 CParameter = 202
	C_nbWorkers                  CParameter = 400
	C_jobSize                    CParameter = 401
	C_overlapLog                 CParameter = 402
)

// DParameter is ZSTD_dParameter.
type DParameter int

// orochi: the parameters after the first one are experimental in C and have no
// name in Python, but the options of the _zstd module can give their numbers.
const (
	D_windowLogMax           DParameter = 100
	D_format                 DParameter = 1000
	D_stableOutBuffer        DParameter = 1001
	D_forceIgnoreChecksum    DParameter = 1002
	D_refMultipleDDicts      DParameter = 1003
	D_disableHuffmanAssembly DParameter = 1004
	D_maxBlockSize           DParameter = 1005
)

// Bounds is ZSTD_bounds without its error field, which is a value of its own
// in Go.
type Bounds struct {
	LowerBound int
	UpperBound int
}

// ResetDirective is ZSTD_ResetDirective.
type ResetDirective int

const (
	Reset_session_only           ResetDirective = 1
	Reset_parameters             ResetDirective = 2
	Reset_session_and_parameters ResetDirective = 3
)

// EndDirective is ZSTD_EndDirective.
type EndDirective int

const (
	E_continue EndDirective = 0
	E_flush    EndDirective = 1
	E_end      EndDirective = 2
)

// InBuffer is ZSTD_inBuffer: Src has the length of the C field size.
type InBuffer struct {
	Src []byte
	Pos int
}

// OutBuffer is ZSTD_outBuffer: Dst has the length of the C field size.
type OutBuffer struct {
	Dst []byte
	Pos int
}

// dictContentType is ZSTD_dictContentType_e.
type dictContentType int

const (
	dct_auto       dictContentType = 0
	dct_rawContent dictContentType = 1
	dct_fullDict   dictContentType = 2
)

// dictLoadMethod is ZSTD_dictLoadMethod_e.
type dictLoadMethod int

const (
	dlm_byCopy dictLoadMethod = 0
	dlm_byRef  dictLoadMethod = 1
)

// format is ZSTD_format_e.
type format int

const (
	f_zstd1           format = 0
	f_zstd1_magicless format = 1
)

// paramSwitch is ZSTD_ParamSwitch_e.
type paramSwitch int

const (
	ps_auto    paramSwitch = 0
	ps_enable  paramSwitch = 1
	ps_disable paramSwitch = 2
)

// compressionParameters is ZSTD_compressionParameters.
type compressionParameters struct {
	windowLog    uint32
	chainLog     uint32
	hashLog      uint32
	searchLog    uint32
	minMatch     uint32
	targetLength uint32
	strategy     Strategy
}

// frameParameters is ZSTD_frameParameters.
type frameParameters struct {
	contentSizeFlag bool
	checksumFlag    bool
	noDictIDFlag    bool
}

// parameters is ZSTD_parameters.
type parameters struct {
	cParams compressionParameters
	fParams frameParameters
}

// FrameType is ZSTD_FrameType_e.
type FrameType int

const (
	Frame          FrameType = 0
	SkippableFrame FrameType = 1
)

// FrameHeader is ZSTD_FrameHeader.
type FrameHeader struct {
	FrameContentSize uint64
	WindowSize       uint64
	BlockSizeMax     uint32
	FrameType        FrameType
	HeaderSize       uint32
	DictID           uint32
	ChecksumFlag     bool
}
