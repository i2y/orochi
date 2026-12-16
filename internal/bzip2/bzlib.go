// Translates bzlib.c, bzlib.h and bzlib_private.h of bzip2 1.0.8.
//
// orochi: bz_stream is Stream. In is next_in/avail_in: the input not
// consumed yet; a call consumes from the front by reslicing In. Out is
// next_out/avail_out: the free output space; a call writes from Out[0]
// and reslices Out past what it wrote. As in orochi's internal/zlib, a
// slice's capacity reaches the end of the buffer it points into, which
// preserves the pointer arithmetic that the C module layer makes with
// next_in. Allocation hooks disappear: Go allocations do not fail as
// malloc does, so the BZ_MEM_ERROR branches remain but are not taken.
// The FILE* convenience API of bzip2 is not translated; orochi's _bz2
// module uses the low-level stream API and the buffer-to-buffer helpers.
// The notice of bzlib.c of bzip2 1.0.8:
// ------------------------------------------------------------------
//    This file is part of bzip2/libbzip2, a program and library for
//    lossless, block-sorting data compression.
//
//    bzip2/libbzip2 version 1.0.8 of 13 July 2019
//    Copyright (C) 1996-2019 Julian Seward <jseward@acm.org>
//
//    Please read the WARNING, DISCLAIMER and PATENTS sections in the
//    README file.
//
//    This program is released under the terms of the license contained
//    in the file LICENSE.
//    ------------------------------------------------------------------

package bzip2

const BZ_VERSION = "1.0.8, 13-Jul-2019"

const (
	BZ_RUN    = 0
	BZ_FLUSH  = 1
	BZ_FINISH = 2
)

const (
	BZ_OK               = 0
	BZ_RUN_OK           = 1
	BZ_FLUSH_OK         = 2
	BZ_FINISH_OK        = 3
	BZ_STREAM_END       = 4
	BZ_SEQUENCE_ERROR   = -1
	BZ_PARAM_ERROR      = -2
	BZ_MEM_ERROR        = -3
	BZ_DATA_ERROR       = -4
	BZ_DATA_ERROR_MAGIC = -5
	BZ_IO_ERROR         = -6
	BZ_UNEXPECTED_EOF   = -7
	BZ_OUTBUFF_FULL     = -8
	BZ_CONFIG_ERROR     = -9
)

const (
	BZ_HDR_B = 0x42 /* 'B' */
	BZ_HDR_Z = 0x5a /* 'Z' */
	BZ_HDR_h = 0x68 /* 'h' */
	BZ_HDR_0 = 0x30 /* '0' */
)

const (
	BZ_MAX_ALPHA_SIZE = 258
	BZ_MAX_CODE_LEN   = 23

	BZ_RUNA = 0
	BZ_RUNB = 1

	BZ_N_GROUPS = 6
	BZ_G_SIZE   = 50

	// fastBits is the width of the fast Huffman decode tables (orochi).
	fastBits   = 10
	BZ_N_ITERS = 4

	BZ_MAX_SELECTORS = 2 + (900000 / BZ_G_SIZE)
)

const (
	BZ_M_IDLE      = 1
	BZ_M_RUNNING   = 2
	BZ_M_FLUSHING  = 3
	BZ_M_FINISHING = 4

	BZ_S_OUTPUT = 1
	BZ_S_INPUT  = 2

	BZ_N_RADIX     = 2
	BZ_N_QSORT     = 12
	BZ_N_SHELL     = 18
	BZ_N_OVERSHOOT = BZ_N_RADIX + BZ_N_QSORT + BZ_N_SHELL + 2
)

const (
	BZ_X_IDLE   = 1
	BZ_X_OUTPUT = 2

	BZ_X_MAGIC_1    = 10
	BZ_X_MAGIC_2    = 11
	BZ_X_MAGIC_3    = 12
	BZ_X_MAGIC_4    = 13
	BZ_X_BLKHDR_1   = 14
	BZ_X_BLKHDR_2   = 15
	BZ_X_BLKHDR_3   = 16
	BZ_X_BLKHDR_4   = 17
	BZ_X_BLKHDR_5   = 18
	BZ_X_BLKHDR_6   = 19
	BZ_X_BCRC_1     = 20
	BZ_X_BCRC_2     = 21
	BZ_X_BCRC_3     = 22
	BZ_X_BCRC_4     = 23
	BZ_X_RANDBIT    = 24
	BZ_X_ORIGPTR_1  = 25
	BZ_X_ORIGPTR_2  = 26
	BZ_X_ORIGPTR_3  = 27
	BZ_X_MAPPING_1  = 28
	BZ_X_MAPPING_2  = 29
	BZ_X_SELECTOR_1 = 30
	BZ_X_SELECTOR_2 = 31
	BZ_X_SELECTOR_3 = 32
	BZ_X_CODING_1   = 33
	BZ_X_CODING_2   = 34
	BZ_X_CODING_3   = 35
	BZ_X_MTF_1      = 36
	BZ_X_MTF_2      = 37
	BZ_X_MTF_3      = 38
	BZ_X_MTF_4      = 39
	BZ_X_MTF_5      = 40
	BZ_X_MTF_6      = 41
	BZ_X_ENDHDR_2   = 42
	BZ_X_ENDHDR_3   = 43
	BZ_X_ENDHDR_4   = 44
	BZ_X_ENDHDR_5   = 45
	BZ_X_ENDHDR_6   = 46
	BZ_X_CCRC_1     = 47
	BZ_X_CCRC_2     = 48
	BZ_X_CCRC_3     = 49
	BZ_X_CCRC_4     = 50
)

const (
	MTFA_SIZE = 4096
	MTFL_SIZE = 16
)

// Stream is bz_stream. TotalInLo32/TotalInHi32 and TotalOutLo32/TotalOutHi32
// are total_in_lo32/total_in_hi32 and total_out_lo32/total_out_hi32.
type Stream struct {
	In  []byte
	Out []byte

	TotalInLo32  uint32
	TotalInHi32  uint32
	TotalOutLo32 uint32
	TotalOutHi32 uint32

	state any
}

func (strm *Stream) readByte() byte {
	b := strm.In[0]
	strm.In = strm.In[1:]
	strm.TotalInLo32++
	if strm.TotalInLo32 == 0 {
		strm.TotalInHi32++
	}
	return b
}

func (strm *Stream) writeByte(b byte) {
	strm.Out[0] = b
	strm.Out = strm.Out[1:]
	strm.TotalOutLo32++
	if strm.TotalOutLo32 == 0 {
		strm.TotalOutHi32++
	}
}

// EState is bzlib_private.h's compression-side EState.
type EState struct {
	strm *Stream

	mode  int32
	state int32

	availInExpect uint32

	arr1 []uint32
	arr2 []uint32
	ftab []uint32

	origPtr int32

	ptr   []uint32
	block []byte
	mtfv  []uint16
	zbits []byte

	workFactor int32

	stateInCh  uint32
	stateInLen int32
	rNToGo     int32
	rTPos      int32

	nblock      int32
	nblockMAX   int32
	numZ        int32
	stateOutPos int32

	nInUse     int32
	inUse      [256]bool
	unseqToSeq [256]byte

	bsBuff uint32
	bsLive int32

	blockCRC    uint32
	combinedCRC uint32

	verbosity     int32
	blockNo       int32
	blockSize100k int32

	nMTF        int32
	mtfFreq     [BZ_MAX_ALPHA_SIZE]int32
	selector    [BZ_MAX_SELECTORS]byte
	selectorMtf [BZ_MAX_SELECTORS]byte

	len     [BZ_N_GROUPS][BZ_MAX_ALPHA_SIZE]byte
	code    [BZ_N_GROUPS][BZ_MAX_ALPHA_SIZE]int32
	rfreq   [BZ_N_GROUPS][BZ_MAX_ALPHA_SIZE]int32
	lenPack [BZ_MAX_ALPHA_SIZE][4]uint32
}

// DState is bzlib_private.h's decompression-side DState.
type DState struct {
	strm *Stream

	state int32

	stateOutCh      byte
	stateOutLen     int32
	blockRandomised bool
	rNToGo          int32
	rTPos           int32

	bsBuff uint32
	bsLive int32

	blockSize100k   int32
	smallDecompress bool
	currBlockNo     int32
	verbosity       int32

	origPtr    int32
	tPos       uint32
	k0         int32
	unzftab    [256]int32
	nblockUsed int32
	cftab      [257]int32
	cftabCopy  [257]int32

	tt   []uint32
	ll16 []uint16
	ll4  []byte

	storedBlockCRC        uint32
	storedCombinedCRC     uint32
	calculatedBlockCRC    uint32
	calculatedCombinedCRC uint32

	nInUse     int32
	inUse      [256]bool
	inUse16    [16]bool
	seqToUnseq [256]byte

	mtfa        [MTFA_SIZE]byte
	mtfbase     [256 / MTFL_SIZE]int32
	selector    [BZ_MAX_SELECTORS]byte
	selectorMtf [BZ_MAX_SELECTORS]byte
	len         [BZ_N_GROUPS][BZ_MAX_ALPHA_SIZE]byte

	limit   [BZ_N_GROUPS][BZ_MAX_ALPHA_SIZE]int32
	base    [BZ_N_GROUPS][BZ_MAX_ALPHA_SIZE]int32
	perm    [BZ_N_GROUPS][BZ_MAX_ALPHA_SIZE]int32
	minLens [BZ_N_GROUPS]int32
	maxLens [BZ_N_GROUPS]int32

	// orochi: fast single-level Huffman decode tables, built lazily per
	// group per block. Entry 0 means the bit pattern is not a code of at
	// most fastBits bits (the decoder then takes the exact bit-by-bit
	// path); a nonzero entry is (code length)<<9|symbol. This is an
	// accelerator only: the symbols decoded and the bits consumed are
	// exactly those of the canonical decoder.
	fasttab   [BZ_N_GROUPS][1 << fastBits]uint32
	fastbuilt [BZ_N_GROUPS]bool

	saveI          int32
	saveJ          int32
	saveT          int32
	saveAlphaSize  int32
	saveNGroups    int32
	saveNSelectors int32
	saveEOB        int32
	saveGroupNo    int32
	saveGroupPos   int32
	saveNextSym    int32
	saveNblockMAX  int32
	saveNblock     int32
	saveEs         int32
	saveN          int32
	saveCurr       int32
	saveZt         int32
	saveZn         int32
	saveZvec       int32
	saveZj         int32
	saveGSel       int32
	saveGMinlen    int32
	saveGLimit     []int32
	saveGBase      []int32
	saveGPerm      []int32
}

func bzConfigOK() bool { return true }

func bzInternalError(errcode int) {
	panic("bzip2 internal error")
}

func assertH(cond bool, errcode int) {
	if !cond {
		bzInternalError(errcode)
	}
}

func bzInitialiseCRC(crc *uint32) { *crc = 0xffffffff }
func bzFinaliseCRC(crc *uint32)   { *crc = ^*crc }
func bzUpdateCRC(crc *uint32, cha byte) {
	*crc = (*crc << 8) ^ BZ2_crc32Table[(*crc>>24)^uint32(cha)]
}

func bzRandInitMask(s *DState) {
	s.rNToGo = 0
	s.rTPos = 0
}

func bzRandMaskD(s *DState) int32 {
	if s.rNToGo == 1 {
		return 1
	}
	return 0
}

func bzRandUpdMaskD(s *DState) {
	if s.rNToGo == 0 {
		s.rNToGo = BZ2_rNums[s.rTPos]
		s.rTPos++
		if s.rTPos == 512 {
			s.rTPos = 0
		}
	}
	s.rNToGo--
}

// BZ2_bzlibVersion is BZ2_bzlibVersion().
func BZ2_bzlibVersion() string { return BZ_VERSION }
