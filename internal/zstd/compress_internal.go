// Go translation of zstd 1.6.0's lib/compress/zstd_compress_internal.h.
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
//
// # The window
//
// In C, a window (ZSTD_window_t) has two pointers, base and dictBase, that may
// point outside of the buffers they belong to: the byte of index i is base[i]
// when i >= dictLimit, and dictBase[i] when lowLimit <= i < dictLimit. Here the
// two segments are slices:
//
//   - prefix is the current segment. Its first byte has the index base, so the
//     index i is prefix[i-base].
//   - ext is the segment before it (extDict). Its first byte has the index
//     dictBase, so the index i is ext[i-dictBase].
//
// base and dictBase are signed: after a correction of the index overflow, the
// first bytes of a long segment have negative indices, which nothing uses.
// nextSrc is the end of prefix, whose index is base+len(prefix).
//
// The block compressors get the start of the block as a position in prefix, and
// all their pointers (ip, anchor, match...) are such positions. The index of
// the position p is p+base; the tables hold indices, as in C.
//
// ZSTD_window_update has to know whether the new input follows the last one in
// memory, and whether it overwrites a part of ext, as it does in the round
// buffers of the streaming modes. Both questions are about two slices of one
// array, and the capacities answer them: see window.update and sameArray.

package zstd

import (
	"encoding/binary"
	"math/bits"
	"unsafe"
)

// ---- Constants ----

const (
	kSearchStrength = 8
	HASH_READ_SIZE  = 8

	// For btlazy2 strategy, index DUBT_UNSORTED_MARK==1 means "unsorted".
	// It could be confused for a real successor at index "1", if sorted as larger than its predecessor.
	// It's not a big deal though : candidate will just be sorted again.
	// Additionally, candidate position 1 will be lost.
	// But candidate 1 cannot hide a large tree of candidates, so it's a minimal loss.
	// The benefit is that DUBT_UNSORTED_MARK cannot be mishandled after table reuse with a different strategy.
	// This constant is required by compressBlock_btlazy2 and reduceTable_internal.
	DUBT_UNSORTED_MARK = 1
)

// ---- Context memory management ----

// compressionStage is ZSTD_compressionStage_e.
type compressionStage uint8

const (
	cs_created compressionStage = iota
	cs_init
	cs_ongoing
	cs_ending
)

// cStreamStage is ZSTD_cStreamStage.
type cStreamStage uint8

const (
	zcss_init cStreamStage = iota
	zcss_load
	zcss_flush
)

// prefixDict is ZSTD_prefixDict.
type prefixDict struct {
	dict            []byte
	dictContentType dictContentType
}

// localDict is ZSTD_localDict.
type localDict struct {
	dict            []byte
	dictContentType dictContentType
	cdict           *CDict
}

// hufCTables is ZSTD_hufCTables_t.
type hufCTables struct {
	CTable     HUF_CTable
	repeatMode HUF_repeat
}

// fseCTables is ZSTD_fseCTables_t.
type fseCTables struct {
	offcodeCTable          FSE_CTable
	matchlengthCTable      FSE_CTable
	litlengthCTable        FSE_CTable
	offcode_repeatMode     FSE_repeat
	matchlength_repeatMode FSE_repeat
	litlength_repeatMode   FSE_repeat
}

// entropyCTables is ZSTD_entropyCTables_t.
type entropyCTables struct {
	huf hufCTables
	fse fseCTables
}

// ---- Sequences ----

// seqDef is SeqDef.
type seqDef struct {
	offBase   uint32 // offBase == Offset + REP_NUM, or repcode 1,2,3
	litLength uint16
	mlBase    uint16 // mlBase == matchLength - MINMATCH
}

// longLengthType is ZSTD_longLengthType_e: whether the store has a single
// "long" litLength or matchLength.
type longLengthType uint8

const (
	llt_none          longLengthType = iota // no longLengthType
	llt_literalLength                       // represents a long literal
	llt_matchLength                         // represents a long match
)

// seqStore is SeqStore_t. The slices start where C's sequencesStart, litStart
// and so on point; nbSeq and litLen are the distances to C's sequences and lit.
type seqStore struct {
	sequencesStart []seqDef
	nbSeq          int
	litStart       []byte
	litLen         int
	llCode         []uint8
	mlCode         []uint8
	ofCode         []uint8
	maxNbSeq       int
	maxNbLit       int

	// longLengthPos and longLengthType to allow us to represent either a single litLength or matchLength
	// in the seqStore that has a value larger than U16 (if it exists). To do so, we increment
	// the existing value of the litLength or matchLength by 0x10000.
	longLengthType longLengthType
	longLengthPos  uint32 // Index of the sequence to apply long length modification to
}

// getSequenceLength returns the lengths of the sequence number i. It handles
// the decoding of long sequences indicated by longLengthPos and longLengthType,
// and adds MINMATCH back to matchLength.
func (ss *seqStore) getSequenceLength(i int) (litLength, matchLength uint32) {
	seq := &ss.sequencesStart[i]
	litLength = uint32(seq.litLength)
	matchLength = uint32(seq.mlBase) + MINMATCH
	if ss.longLengthPos == uint32(i) {
		if ss.longLengthType == llt_literalLength {
			litLength += 0x10000
		}
		if ss.longLengthType == llt_matchLength {
			matchLength += 0x10000
		}
	}
	return litLength, matchLength
}

// ---- Entropy buffer statistics structs and funcs ----

// hufCTablesMetadata is ZSTD_hufCTablesMetadata_t: the literals block type in
// hType, and the huffman tree description in hufDesBuffer.
type hufCTablesMetadata struct {
	hType        symbolEncodingType
	hufDesBuffer [MAX_HUF_HEADER_SIZE]byte
	hufDesSize   int
}

// fseCTablesMetadata is ZSTD_fseCTablesMetadata_t: the symbol compression modes
// in {ll, of, ml}Type, and the fse tables in fseTablesBuffer.
type fseCTablesMetadata struct {
	llType          symbolEncodingType
	ofType          symbolEncodingType
	mlType          symbolEncodingType
	fseTablesBuffer [MAX_FSE_HEADERS_SIZE]byte
	fseTablesSize   int
	lastCountSize   int // This is to account for bug in 1.3.4. More detail in entropyCompressSeqStore_internal
}

// entropyCTablesMetadata is ZSTD_entropyCTablesMetadata_t.
type entropyCTablesMetadata struct {
	hufMetadata hufCTablesMetadata
	fseMetadata fseCTablesMetadata
}

// ---- Compression internals structs ----

// match is ZSTD_match_t.
type match struct {
	off uint32 // Offset sumtype code for the match, using storeSeq format
	len uint32 // Raw length of match
}

// rawSeq is rawSeq.
type rawSeq struct {
	offset      uint32 // Offset of sequence
	litLength   uint32 // Length of literals prior to match
	matchLength uint32 // Raw length of match
}

// rawSeqStore is RawSeqStore_t. len(seq) is its capacity.
type rawSeqStore struct {
	seq           []rawSeq // The start of the sequences
	pos           int      // The index in seq where reading stopped. pos <= size.
	posInSequence int      // The position within the sequence at seq[pos] where reading stopped. posInSequence <= seq[pos].litLength + seq[pos].matchLength
	size          int      // The number of sequences. <= capacity.
}

// optimal is ZSTD_optimal_t.
type optimal struct {
	price  int32           // price from beginning of segment to this position
	off    uint32          // offset of previous match
	mlen   uint32          // length of previous match
	litlen uint32          // nb of literals since previous match
	rep    [REP_NUM]uint32 // offset history after previous match
}

// optPrice is ZSTD_OptPrice_e.
type optPrice uint8

const (
	zop_dynamic optPrice = iota
	zop_predef
)

const OPT_SIZE = OPT_NUM + 3

// optTables holds the tables of optState, which C allocates in the workspace.
type optTables struct {
	litFreq         [1 << Litbits]uint32 // table of literals statistics
	litLengthFreq   [MaxLL + 1]uint32    // table of litLength statistics
	matchLengthFreq [MaxML + 1]uint32    // table of matchLength statistics
	offCodeFreq     [MaxOff + 1]uint32   // table of offCode statistics
	matchTable      [OPT_SIZE]match      // list of found matches
	priceTable      [OPT_SIZE]optimal    // All positions tracked by optimal parser
}

// optState is optState_t.
type optState struct {
	*optTables

	litSum                  uint32          // nb of literals
	litLengthSum            uint32          // nb of litLength codes
	matchLengthSum          uint32          // nb of matchLength codes
	offCodeSum              uint32          // nb of offset codes
	litSumBasePrice         uint32          // to compare to log2(litfreq)
	litLengthSumBasePrice   uint32          // to compare to log2(llfreq)
	matchLengthSumBasePrice uint32          // to compare to log2(mlfreq)
	offCodeSumBasePrice     uint32          // to compare to log2(offreq)
	priceType               optPrice        // prices can be determined dynamically, or follow a pre-defined cost structure
	symbolCosts             *entropyCTables // pre-calculated dictionary statistics
	literalCompressionMode  paramSwitch
}

// compressedBlockState is ZSTD_compressedBlockState_t.
type compressedBlockState struct {
	entropy entropyCTables
	rep     [REP_NUM]uint32
}

// window is ZSTD_window_t; see the top of this file.
type window struct {
	prefix   []byte // the current segment; its end is C's nextSrc: next block here to continue on current prefix
	base     int    // the index of prefix[0]
	ext      []byte // the extDict
	dictBase int    // the index of ext[0]

	dictLimit             uint32 // below that point, need extDict
	lowLimit              uint32 // below that point, no more valid data
	nbOverflowCorrections uint32 // Number of times overflow correction has run since init.
}

const WINDOW_START_INDEX = 2

const ROW_HASH_CACHE_SIZE = 8 // Size of prefetching hash cache for row-based matchfinder

// matchState is ZSTD_MatchState_t.
type matchState struct {
	window window // State for window round buffer management

	// index of end of dictionary, within context's referential.
	// When loadedDictEnd != 0, a dictionary is in use, and still valid.
	// This relies on a mechanism to set loadedDictEnd=0 when dictionary is no longer within distance.
	// Such mechanism is provided within window.enforceMaxDist and checkDictValidity.
	// When dict referential is copied into active context (i.e. not attached),
	// loadedDictEnd == dictSize, since referential starts from zero.
	loadedDictEnd uint32
	nextToUpdate  uint32 // index from which to continue table update
	hashLog3      uint32 // dispatch table for matches of len==3 : larger == faster, more memory

	rowHashLog      uint32  // For row-based matchfinder: Hashlog based on nb of rows in the hashTable.
	tagTable        []uint8 // For row-based matchFinder: A row-based table containing the hashes and head index.
	hashSalt        uint64  // For row-based matchFinder: salts the hash for reuse of tag table
	hashSaltEntropy uint32  // For row-based matchFinder: collects entropy for salt generation

	hashTable  []uint32
	hashTable3 []uint32
	chainTable []uint32

	forceNonContiguous bool // Non-zero if we should force non-contiguous load for the next window update.

	dedicatedDictSearch bool // Indicates whether this matchState is using the dedicated dictionary search structure.

	opt            optState // optimal parser state
	dictMatchState *matchState
	cParams        compressionParameters
	ldmSeqStore    *rawSeqStore

	// When false, lazy match finders insert every position.
	// When true, lazy match finders only insert positions they search.
	// This allows them to skip much faster over incompressible data,
	// at a small cost to compression ratio.
	lazySkipping bool
}

// blockState is ZSTD_blockState_t.
type blockState struct {
	prevCBlock *compressedBlockState
	nextCBlock *compressedBlockState
	matchState matchState
}

// ldmEntry is ldmEntry_t.
type ldmEntry struct {
	offset   uint32
	checksum uint32
}

// ldmMatchCandidate is ldmMatchCandidate_t.
type ldmMatchCandidate struct {
	split    int // a position
	hash     uint32
	checksum uint32
	bucket   int // the index of the first entry of the bucket in hashTable
}

const LDM_BATCH_SIZE = 64

// ldmState is ldmState_t.
type ldmState struct {
	window          window // State for the window round buffer management
	hashTable       []ldmEntry
	loadedDictEnd   uint32
	bucketOffsets   []uint8 // Next position in bucket to insert entry
	splitIndices    [LDM_BATCH_SIZE]int
	matchCandidates [LDM_BATCH_SIZE]ldmMatchCandidate
}

// ldmParams is ldmParams_t.
type ldmParams struct {
	enableLdm      paramSwitch // ps_enable to enable LDM. ps_auto by default
	hashLog        uint32      // Log size of hashTable
	bucketSizeLog  uint32      // Log bucket size for collision resolution, at most 8
	minMatchLength uint32      // Minimum match length
	hashRateLog    uint32      // Log number of entries to skip
	windowLog      uint32      // Window log for the LDM
}

// dictAttachPref is ZSTD_dictAttachPref_e.
type dictAttachPref int

const (
	dictDefaultAttach dictAttachPref = 0 // Use the default heuristic.
	dictForceAttach   dictAttachPref = 1 // Never copy the dictionary.
	dictForceCopy     dictAttachPref = 2 // Always copy the dictionary.
	dictForceLoad     dictAttachPref = 3 // Always reload the dictionary
)

// bufferMode is ZSTD_bufferMode_e: whether the input/output buffer is buffered
// or stable.
type bufferMode int

const (
	bm_buffered bufferMode = 0 // Buffer the input/output
	bm_stable   bufferMode = 1 // InBuffer/OutBuffer is stable
)

// cctxParams is ZSTD_CCtx_params_s.
type cctxParams struct {
	format  format
	cParams compressionParameters
	fParams frameParameters

	compressionLevel int
	forceWindow      bool // force back-references to respect limit of 1<<wLog, even for dictionary
	targetCBlockSize int  // Tries to fit compressed block size to be around targetCBlockSize. No target when targetCBlockSize == 0.
	srcSizeHint      int  // User's best guess of source size. Hint is not valid when srcSizeHint == 0.

	attachDictPref         dictAttachPref
	literalCompressionMode paramSwitch

	// Multithreading: used to pass parameters to mtctx
	nbWorkers  int
	jobSize    int
	overlapLog int
	rsyncable  int

	// Long distance matching parameters
	ldmParams ldmParams

	// Dedicated dict search algorithm trigger
	enableDedicatedDictSearch bool

	// Input/output buffer modes
	inBufferMode  bufferMode
	outBufferMode bufferMode

	// Block splitting
	// postBlockSplitter executes split analysis after sequences are produced,
	// it's more accurate but consumes more resources.
	// preBlockSplitter_level splits before knowing sequences,
	// it's more approximative but also cheaper.
	// Valid preBlockSplitter_level values range from 0 to 6 (included).
	// 0 means auto, 1 means do not split,
	// then levels are sorted in increasing cpu budget, from 2 (fastest) to 6 (slowest).
	// Highest preBlockSplitter_level combines well with postBlockSplitter.
	postBlockSplitter      paramSwitch
	preBlockSplitter_level int

	// Adjust the max block size
	maxBlockSize int

	// Param for deciding whether to use row-based matchfinder
	useRowMatchFinder paramSwitch

	// Always load a dictionary in ext-dict mode (not prefix mode)?
	deterministicRefPrefix bool

	// Parameters of the functions that take sequences and of the external
	// sequence producer, and a request to prefetch.
	blockDelimiters           int
	validateSequences         int
	prefetchCDictTables       int
	enableMatchFinderFallback int
	searchForExternalRepcodes int
}

// bufferedPolicy is ZSTD_buffered_policy_e: whether this compression proceeds
// directly from user-provided source buffer to user-provided destination buffer
// (zb_not_buffered), or whether the context needs to buffer the input/output
// (zb_buffered).
type bufferedPolicy uint8

const (
	zb_not_buffered bufferedPolicy = iota
	zb_buffered
)

const MAX_NB_BLOCK_SPLITS = 196

// blockSplitCtx is ZSTD_blockSplitCtx.
type blockSplitCtx struct {
	fullSeqStoreChunk  seqStore
	firstHalfSeqStore  seqStore
	secondHalfSeqStore seqStore
	currSeqStore       seqStore
	nextSeqStore       seqStore
	partitions         [MAX_NB_BLOCK_SPLITS + 1]uint32 // splits, followed by the end of the block
	entropyMetadata    entropyCTablesMetadata
}

// dictTableLoadMethod is ZSTD_dictTableLoadMethod_e.
type dictTableLoadMethod uint8

const (
	dtlm_fast dictTableLoadMethod = iota
	dtlm_full
)

// tableFillPurpose is ZSTD_tableFillPurpose_e.
type tableFillPurpose uint8

const (
	tfp_forCCtx tableFillPurpose = iota
	tfp_forCDict
)

// dictMode is ZSTD_dictMode_e.
type dictMode uint8

const (
	noDict dictMode = iota
	extDict
	dictMatchState
	dedicatedDictSearch
)

// cParamMode is ZSTD_CParamMode_e.
type cParamMode uint8

const (
	// Compression with noDict or extDict.
	// In this mode we use both the srcSize and the dictSize
	// when selecting and adjusting parameters.
	cpm_noAttachDict cParamMode = iota
	// Compression with dictMatchState or dedicatedDictSearch.
	// In this mode we only take the srcSize into account when selecting
	// and adjusting parameters.
	cpm_attachDict
	// Creating a CDict.
	// In this mode we take both the source size and the dictionary size
	// into account when selecting and adjusting the parameters.
	cpm_createCDict
	// getCParams, getParams, adjustParams.
	// We don't know what these parameters are for. We default to the legacy
	// behavior of taking both the source size and the dict size into account
	// when selecting and adjusting parameters.
	cpm_unknown
)

// blockCompressor is ZSTD_BlockCompressor_f: it compresses the srcSize bytes at
// the position src of the prefix of ms, and returns the number of last
// literals, which are not in seqStore.
type blockCompressor func(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, src, srcSize int) int

var lL_Code = [64]uint8{
	0, 1, 2, 3, 4, 5, 6, 7,
	8, 9, 10, 11, 12, 13, 14, 15,
	16, 16, 17, 17, 18, 18, 19, 19,
	20, 20, 20, 20, 21, 21, 21, 21,
	22, 22, 22, 22, 22, 22, 22, 22,
	23, 23, 23, 23, 23, 23, 23, 23,
	24, 24, 24, 24, 24, 24, 24, 24,
	24, 24, 24, 24, 24, 24, 24, 24,
}

func llCode(litLength uint32) uint32 {
	const LL_deltaCode = 19
	if litLength > 63 {
		return highbit32(litLength) + LL_deltaCode
	}
	return uint32(lL_Code[litLength])
}

var mL_Code = [128]uint8{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
	16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31,
	32, 32, 33, 33, 34, 34, 35, 35, 36, 36, 36, 36, 37, 37, 37, 37,
	38, 38, 38, 38, 38, 38, 38, 38, 39, 39, 39, 39, 39, 39, 39, 39,
	40, 40, 40, 40, 40, 40, 40, 40, 40, 40, 40, 40, 40, 40, 40, 40,
	41, 41, 41, 41, 41, 41, 41, 41, 41, 41, 41, 41, 41, 41, 41, 41,
	42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42,
	42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42, 42,
}

// mlCode is ZSTD_MLcode: mlBase = matchLength - MINMATCH, because it's the
// format it's stored in seqStore.sequencesStart.
func mlCode(mlBase uint32) uint32 {
	const ML_deltaCode = 36
	if mlBase > 127 {
		return highbit32(mlBase) + ML_deltaCode
	}
	return uint32(mL_Code[mlBase])
}

func bool2u32(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// noCompressBlock writes an uncompressed block to dst from given src, and
// returns the size of the block.
func noCompressBlock(dst, src []byte, lastBlock bool) (int, ErrorCode) {
	cBlockHeader24 := bool2u32(lastBlock) + uint32(bt_raw)<<1 + uint32(len(src)<<3)
	if len(src)+blockHeaderSize > len(dst) {
		return 0, Error_dstSize_tooSmall // dst buf too small for uncompressed block
	}
	writeLE24(dst, 0, cBlockHeader24)
	copy(dst[blockHeaderSize:], src)
	return blockHeaderSize + len(src), 0
}

func rleCompressBlock(dst []byte, src byte, srcSize int, lastBlock bool) (int, ErrorCode) {
	cBlockHeader := bool2u32(lastBlock) + uint32(bt_rle)<<1 + uint32(srcSize<<3)
	if len(dst) < 4 {
		return 0, Error_dstSize_tooSmall
	}
	writeLE24(dst, 0, cBlockHeader)
	dst[3] = src
	return 4, 0
}

// minGain is the minimum compression required to generate a compress block or a
// compressed literals section.
// note : use same formula for both situations
func minGain(srcSize int, strat Strategy) int {
	minlog := uint32(6)
	if strat >= btultra {
		minlog = uint32(strat) - 1
	}
	return srcSize>>minlog + 2
}

func literalsCompressionIsDisabled(params *cctxParams) bool {
	switch params.literalCompressionMode {
	case ps_enable:
		return false
	case ps_disable:
		return true
	}
	return params.cParams.strategy == fast && params.cParams.targetLength > 0
}

// offBase is a sum type: a repcode 1, 2 or 3, or an offset + REP_NUM.
const (
	REPCODE1_TO_OFFBASE = 1
	REPCODE2_TO_OFFBASE = 2
	REPCODE3_TO_OFFBASE = 3
)

func OFFSET_TO_OFFBASE(o uint32) uint32  { return o + REP_NUM }
func OFFBASE_IS_OFFSET(o uint32) bool    { return o > REP_NUM }
func OFFBASE_IS_REPCODE(o uint32) bool   { return 1 <= o && o <= REP_NUM }
func OFFBASE_TO_OFFSET(o uint32) uint32  { return o - REP_NUM }
func OFFBASE_TO_REPCODE(o uint32) uint32 { return o }

// storeSeqOnly stores a sequence into the seqStore, without its literals.
// matchLength must be >= MINMATCH.
func (ss *seqStore) storeSeqOnly(litLength int, offBase uint32, matchLength int) {
	n := ss.nbSeq
	seq := &ss.sequencesStart[n]
	// literal Length
	if litLength > 0xFFFF {
		// there can only be a single long length
		ss.longLengthType = llt_literalLength
		ss.longLengthPos = uint32(n)
	}
	seq.litLength = uint16(litLength)

	// match offset
	seq.offBase = offBase

	// match Length
	mlBase := matchLength - MINMATCH
	if mlBase > 0xFFFF {
		// there can only be a single long length
		ss.longLengthType = llt_matchLength
		ss.longLengthPos = uint32(n)
	}
	seq.mlBase = uint16(mlBase)
	ss.nbSeq = n + 1
}

// storeSeq stores a sequence whose literals are the litLength bytes at the
// position literals of src. It may read literals up to the end of src.
func (ss *seqStore) storeSeq(litLength int, src []byte, literals int, offBase uint32, matchLength int) {
	lit := ss.litLen
	if litLength <= 16 && literals+16 <= len(src) && lit+16 <= len(ss.litStart) {
		// Common case: literals are likely short.
		copy16(ss.litStart, lit, src, literals)
	} else {
		copy(ss.litStart[lit:], src[literals:literals+litLength])
	}
	ss.litLen = lit + litLength

	ss.storeSeqOnly(litLength, offBase, matchLength)
}

// updateRep updates in-place rep (array of repeat offsets).
func updateRep(rep *[REP_NUM]uint32, offBase uint32, ll0 uint32) {
	if OFFBASE_IS_OFFSET(offBase) { // full offset
		rep[2] = rep[1]
		rep[1] = rep[0]
		rep[0] = OFFBASE_TO_OFFSET(offBase)
	} else { // repcode
		repCode := OFFBASE_TO_REPCODE(offBase) - 1 + ll0
		if repCode > 0 { // note : if repCode==0, no change
			var currentOffset uint32
			if repCode == REP_NUM {
				currentOffset = rep[0] - 1
			} else {
				currentOffset = rep[repCode]
			}
			if repCode >= 2 {
				rep[2] = rep[1]
			}
			rep[1] = rep[0]
			rep[0] = currentOffset
		}
	}
}

func newRep(rep *[REP_NUM]uint32, offBase uint32, ll0 uint32) [REP_NUM]uint32 {
	newReps := *rep
	updateRep(&newReps, offBase, ll0)
	return newReps
}

// ---- Match length counter ----

// count returns the number of equal bytes at the positions pIn of in and pMatch
// of m, up to the position pInLimit of in.
//
// orochi: the bounds are checked once for all the reads, against the lengths of
// the slices: the buffers are longer than what has been written to them.
func count(in []byte, pIn int, m []byte, pMatch int, pInLimit int) int {
	n := pInLimit - pIn
	if n <= 0 {
		return 0
	}
	a, b := in[pIn:], m[pMatch:]
	a, b = a[:n:len(a)], b[:n:len(b)]
	pa, pb := unsafe.Pointer(&a[0]), unsafe.Pointer(&b[0])
	i := 0
	for ; i < n-7; i += 8 {
		x := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(pa, i))[:])
		y := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(pb, i))[:])
		if x != y {
			return i + bits.TrailingZeros64(x^y)>>3
		}
	}
	for ; i < n; i++ {
		if a[i] != b[i] {
			break
		}
	}
	return i
}

// count_2segments can count match length with ip & match in 2 different
// segments: ip is a position of in, whose match continues at the position iStart
// of in when it reaches the end mEnd of the segment m.
func count_2segments(in []byte, ip int, m []byte, match int, iEnd, mEnd, iStart int) int {
	vEnd := min(ip+(mEnd-match), iEnd)
	matchLength := count(in, ip, m, match, vEnd)
	if match+matchLength != mEnd {
		return matchLength
	}
	return matchLength + count(in, ip+matchLength, in, iStart, iEnd)
}

// segments is the part of the window that the block compressors with a
// dictionary search: the prefix src, which goes to the end of the block, and
// before it the segment dict, which is the extDict or the content of an attached
// dictionary.
type segments struct {
	src              []byte
	dict             []byte
	prefixStartIndex uint32 // the indices from here on are in src
	base             uint32 // the index of src[0]
	dictBase         uint32 // the index of dict[0]
	prefixStart      int    // the position of prefixStartIndex in src
}

// segment returns the segment that has the index idx, and its position there.
func (s *segments) segment(idx uint32) ([]byte, int) {
	if idx < s.prefixStartIndex {
		return s.dict, int(idx - s.dictBase)
	}
	return s.src, int(idx - s.base)
}

// count returns the length of the match of the position ip of src and the
// position match of one of the segments.
func (s *segments) count(ip int, segment []byte, match int) int {
	return count_2segments(s.src, ip, segment, match, len(s.src), len(segment), s.prefixStart)
}

// extDictSegments returns the segments of a block that ends at iend, for the
// extDict variants. prefixStartIndex is the lowest index of the prefix to use.
func extDictSegments(ms *matchState, iend int, prefixStartIndex uint32) segments {
	base, dictBase := uint32(ms.window.base), uint32(ms.window.dictBase)
	return segments{
		src:              ms.window.prefix[:iend],
		dict:             ms.window.ext[:int(prefixStartIndex-dictBase)],
		prefixStartIndex: prefixStartIndex,
		base:             base,
		dictBase:         dictBase,
		prefixStart:      int(prefixStartIndex - base),
	}
}

// dictMatchStateSegments returns the segments of a block that ends at iend, for
// the dictMatchState variants. The indices of the dictionary are those of the
// active context: indices of the dictionary's own match state plus
// dictIndexDelta.
func dictMatchStateSegments(ms *matchState, iend int, prefixStartIndex uint32) (s segments, dictIndexDelta uint32) {
	base := uint32(ms.window.base)
	dms := &ms.dictMatchState.window
	dictIndexDelta = prefixStartIndex - dms.end()
	return segments{
		src:              ms.window.prefix[:iend],
		dict:             dms.prefix,
		prefixStartIndex: prefixStartIndex,
		base:             base,
		dictBase:         uint32(dms.base) + dictIndexDelta,
		prefixStart:      int(prefixStartIndex - base),
	}, dictIndexDelta
}

// ---- Hashes ----

const (
	prime3bytes uint32 = 506832829
	prime4bytes uint32 = 2654435761
	prime5bytes uint64 = 889523592379
	prime6bytes uint64 = 227718039650203
	prime7bytes uint64 = 58295818150454627
	prime8bytes uint64 = 0xCF1BBCDCB7A56463
)

// The hash functions take the value read at a position, and the logarithm h of
// the size of the table, which is from 1 to 32.

func hash3(u uint32, h uint32) uint32 { return ((u << (32 - 24)) * prime3bytes) >> ((32 - h) & 31) }
func hash4(u uint32, h uint32) uint32 { return (u * prime4bytes) >> ((32 - h) & 31) }
func hash5(u uint64, h uint32) uint32 {
	return uint32(((u << (64 - 40)) * prime5bytes) >> ((64 - h) & 63))
}
func hash6(u uint64, h uint32) uint32 {
	return uint32(((u << (64 - 48)) * prime6bytes) >> ((64 - h) & 63))
}
func hash7(u uint64, h uint32) uint32 {
	return uint32(((u << (64 - 56)) * prime7bytes) >> ((64 - h) & 63))
}
func hash8(u uint64, h uint32) uint32 { return uint32((u * prime8bytes) >> ((64 - h) & 63)) }

// mlsHash holds what the hash of mls bytes needs, for mls from 4 to 8: the hash
// of the 8 bytes u is (u<<shift)*prime >> (64-hBits). orochi: C has a template
// for each value of mls. The hash of 4 bytes, which C computes with 32 bits, is
// the same with 64: (u<<32)*prime4bytes>>32 is (u*prime4bytes) mod 2^32.
type mlsHash struct {
	prime uint64
	shift uint8
	rsh   uint8 // 64 - hBits
}

func newMlsHash(hBits, mls uint32) mlsHash {
	h := mlsHash{rsh: uint8(64 - hBits)}
	switch mls {
	default: // 4
		h.prime, h.shift = uint64(prime4bytes), 64-32
	case 5:
		h.prime, h.shift = prime5bytes, 64-40
	case 6:
		h.prime, h.shift = prime6bytes, 64-48
	case 7:
		h.prime, h.shift = prime7bytes, 64-56
	case 8:
		h.prime, h.shift = prime8bytes, 0
	}
	return h
}

func (h mlsHash) hash(u uint64) uint32 {
	return uint32((u << (h.shift & 63)) * h.prime >> (h.rsh & 63))
}

// hashPtr hashes the mls bytes at the position p of b, of which 8 can be read.
func hashPtr(b []byte, p int, hBits, mls uint32) uint32 {
	switch mls {
	default:
		return hash4(readLE32(b, p), hBits)
	case 5:
		return hash5(readLE64(b, p), hBits)
	case 6:
		return hash6(readLE64(b, p), hBits)
	case 7:
		return hash7(readLE64(b, p), hBits)
	case 8:
		return hash8(readLE64(b, p), hBits)
	}
}

// ipow returns base^exponent.
func ipow(base, exponent uint64) uint64 {
	power := uint64(1)
	for exponent != 0 {
		if exponent&1 != 0 {
			power *= base
		}
		exponent >>= 1
		base *= base
	}
	return power
}

const ROLL_HASH_CHAR_OFFSET = 10

// rollingHash_append adds the buffer to the hash value.
func rollingHash_append(hash uint64, buf []byte) uint64 {
	for _, b := range buf {
		hash *= prime8bytes
		hash += uint64(b) + ROLL_HASH_CHAR_OFFSET
	}
	return hash
}

// rollingHash_compute computes the rolling hash value of the buffer.
func rollingHash_compute(buf []byte) uint64 { return rollingHash_append(0, buf) }

// rollingHash_primePower computes the primePower to be passed to
// rollingHash_rotate for a hash over a window of length bytes.
func rollingHash_primePower(length uint32) uint64 { return ipow(prime8bytes, uint64(length-1)) }

// rollingHash_rotate rotates the rolling hash by one byte.
func rollingHash_rotate(hash uint64, toRemove, toAdd byte, primePower uint64) uint64 {
	hash -= (uint64(toRemove) + ROLL_HASH_CHAR_OFFSET) * primePower
	hash *= prime8bytes
	hash += uint64(toAdd) + ROLL_HASH_CHAR_OFFSET
	return hash
}

// ---- Round buffer management ----

// Max current value allowed: we want to ensure that adding the maximum job size
// (512 MB) doesn't overflow U32 index capacity (4 GB). orochi: a variable, so
// that tests can lower it.
var CURRENT_MAX uint32 = 3500 * MB

// Maximum chunk size before overflow correction needs to be called again.
const CHUNKSIZE_MAX = (1<<32 - 1) - // Maximum ending current index
	3500*MB // Maximum beginning lowLimit

// end returns the index of C's nextSrc.
func (w *window) end() uint32 { return uint32(w.base + len(w.prefix)) }

// clear clears the window containing the history by simply setting it to empty.
func (w *window) clear() {
	end := w.end()
	w.lowLimit = end
	w.dictLimit = end
}

func (w *window) isEmpty() bool {
	return w.dictLimit == WINDOW_START_INDEX &&
		w.lowLimit == WINDOW_START_INDEX &&
		w.end() == WINDOW_START_INDEX
}

// hasExtDict returns true if the window has a non-empty extDict.
func (w *window) hasExtDict() bool { return w.lowLimit < w.dictLimit }

// dictMode inspects the provided matchState and figures out what dictMode should
// be passed to the compressor.
func (ms *matchState) dictMode() dictMode {
	switch {
	case ms.window.hasExtDict():
		return extDict
	case ms.dictMatchState == nil:
		return noDict
	case ms.dictMatchState.dedicatedDictSearch:
		return dedicatedDictSearch
	}
	return dictMatchState
}

// windowOverflowCorrectFrequently is ZSTD_WINDOW_OVERFLOW_CORRECT_FREQUENTLY:
// true tells zstd to run the overflow correction code much more frequently. This
// is very inefficient, and only used for tests.
var windowOverflowCorrectFrequently = false

// canOverflowCorrect returns true if the indices are large enough for overflow
// correction to work correctly without impacting compression ratio. curr is the
// index of the source.
func (w *window) canOverflowCorrect(cycleLog, maxDist, loadedDictEnd, curr uint32) bool {
	cycleSize := uint32(1) << cycleLog
	minIndexToOverflowCorrect := cycleSize + max(maxDist, cycleSize) + WINDOW_START_INDEX

	// Adjust the min index to backoff the overflow correction frequency,
	// so we don't waste too much CPU in overflow correction. If this
	// computation overflows we don't really care, we just need to make
	// sure it is at least minIndexToOverflowCorrect.
	adjustment := w.nbOverflowCorrections + 1
	adjustedIndex := max(minIndexToOverflowCorrect*adjustment, minIndexToOverflowCorrect)
	indexLargeEnough := curr > adjustedIndex

	// Only overflow correct early if the dictionary is invalidated already,
	// so we don't hurt compression ratio.
	dictionaryInvalidated := curr > maxDist+loadedDictEnd

	return indexLargeEnough && dictionaryInvalidated
}

// needOverflowCorrection returns true if the indices are getting too large and
// need overflow protection. curr and currEnd are the indices of the start and of
// the end of the source.
func (w *window) needOverflowCorrection(cycleLog, maxDist, loadedDictEnd, curr, currEnd uint32) bool {
	if windowOverflowCorrectFrequently {
		if w.canOverflowCorrect(cycleLog, maxDist, loadedDictEnd, curr) {
			return true
		}
	}
	return currEnd > CURRENT_MAX
}

// correctOverflow reduces the indices to protect from index overflow. curr is
// the index of the source. It returns the correction made to the indices, which
// must be applied to every stored index.
//
// The least significant cycleLog bits of the indices must remain the same,
// which may be 0. Every index up to maxDist in the past must be valid.
func (w *window) correctOverflow(cycleLog, maxDist, curr uint32) uint32 {
	// preemptive overflow correction:
	// 1. correction is large enough:
	//    lowLimit > (3<<29) ==> current > 3<<29 + 1<<windowLog
	//    1<<windowLog <= newCurrent < 1<<chainLog + 1<<windowLog
	//
	//    current - newCurrent
	//    > (3<<29 + 1<<windowLog) - (1<<windowLog + 1<<chainLog)
	//    > (3<<29) - (1<<chainLog)
	//    > (3<<29) - (1<<30)             (NOTE: chainLog <= 30)
	//    > 1<<29
	//
	// 2. (ip+CHUNKSIZE_MAX - cctx->base) doesn't overflow:
	//    After correction, current is less than (1<<chainLog + 1<<windowLog).
	// 3. (cctx->lowLimit + 1<<windowLog) < 1<<32:
	//    windowLog <= 31 ==> 3<<29 + 1<<windowLog < 7<<29 < 1<<32.
	cycleSize := uint32(1) << cycleLog
	cycleMask := cycleSize - 1
	currentCycle := curr & cycleMask
	// Ensure newCurrent - maxDist >= WINDOW_START_INDEX.
	currentCycleCorrection := uint32(0)
	if currentCycle < WINDOW_START_INDEX {
		currentCycleCorrection = max(cycleSize, WINDOW_START_INDEX)
	}
	newCurrent := currentCycle + currentCycleCorrection + max(maxDist, cycleSize)
	correction := curr - newCurrent

	w.base -= int(correction)
	w.dictBase -= int(correction)
	if w.lowLimit < correction+WINDOW_START_INDEX {
		w.lowLimit = WINDOW_START_INDEX
	} else {
		w.lowLimit -= correction
	}
	if w.dictLimit < correction+WINDOW_START_INDEX {
		w.dictLimit = WINDOW_START_INDEX
	} else {
		w.dictLimit -= correction
	}

	w.nbOverflowCorrections++
	return correction
}

// enforceMaxDist updates lowLimit so that:
//
//	blockEndIdx - lowLimit == maxDist + loadedDictEnd
//
// It ensures index is valid as long as index >= lowLimit.
// This must be called before a block compression call.
//
// loadedDictEnd is only defined if a dictionary is in use for current compression.
// As the name implies, loadedDictEnd represents the index at end of dictionary.
// The value lies within context's referential, it can be directly compared to blockEndIdx.
//
// If loadedDictEndPtr is nil, no dictionary is in use, and we use loadedDictEnd == 0.
// If loadedDictEndPtr is not nil, we set it to zero after updating lowLimit.
// This is because dictionaries are allowed to be referenced fully
// as long as the last byte of the dictionary is in the window.
// Once input has progressed beyond window size, dictionary cannot be referenced anymore.
//
// In normal dict mode, the dictionary lies between lowLimit and dictLimit.
// In dictMatchState mode, lowLimit and dictLimit are the same,
// and the dictionary is below them.
// forceWindow and dictMatchState are therefore incompatible.
func (w *window) enforceMaxDist(blockEndIdx, maxDist uint32, loadedDictEndPtr *uint32, dictMatchStatePtr **matchState) {
	loadedDictEnd := uint32(0)
	if loadedDictEndPtr != nil {
		loadedDictEnd = *loadedDictEndPtr
	}
	// - When there is no dictionary : loadedDictEnd == 0.
	//   In which case, the test (blockEndIdx > maxDist) is merely to avoid
	//   overflowing next operation newLowLimit = blockEndIdx - maxDist.
	// - When there is a standard dictionary :
	//   Index referential is copied from the dictionary,
	//   which means it starts from 0.
	//   In which case, loadedDictEnd == dictSize,
	//   and it makes sense to compare blockEndIdx > maxDist + dictSize
	//   since blockEndIdx also starts from zero.
	// - When there is an attached dictionary :
	//   loadedDictEnd is expressed within the referential of the context,
	//   so it can be directly compared against blockEndIdx.
	if blockEndIdx > maxDist+loadedDictEnd {
		newLowLimit := blockEndIdx - maxDist
		if w.lowLimit < newLowLimit {
			w.lowLimit = newLowLimit
		}
		if w.dictLimit < w.lowLimit {
			w.dictLimit = w.lowLimit
		}
		// On reaching window size, dictionaries are invalidated
		if loadedDictEndPtr != nil {
			*loadedDictEndPtr = 0
		}
		if dictMatchStatePtr != nil {
			*dictMatchStatePtr = nil
		}
	}
}

// checkDictValidity is similar to enforceMaxDist, but only invalidates
// dictionary when input progresses beyond window size.
func (w *window) checkDictValidity(blockEndIdx, maxDist uint32, loadedDictEndPtr *uint32, dictMatchStatePtr **matchState) {
	loadedDictEnd := *loadedDictEndPtr
	if blockEndIdx > loadedDictEnd+maxDist || loadedDictEnd != w.dictLimit {
		// On reaching window size, dictionaries are invalidated.
		// For simplification, if window size is reached anywhere within next block,
		// the dictionary is invalidated for the full block.
		//
		// We also have to invalidate the dictionary if window.update has detected
		// non-contiguous segments, which means that loadedDictEnd != window.dictLimit.
		// loadedDictEnd may be 0, if forceWindow is true, but in that case we never use
		// dictMatchState, so setting it to nil is not a problem.
		*loadedDictEndPtr = 0
		*dictMatchStatePtr = nil
	}
}

func (w *window) init() {
	*w = window{
		base:      WINDOW_START_INDEX, // start from >0, so that 1st position is valid
		dictBase:  WINDOW_START_INDEX,
		dictLimit: WINDOW_START_INDEX, // it ensures first and later CCtx usages compress the same
		lowLimit:  WINDOW_START_INDEX,
	}
}

// follows tells if the first byte of b, which is not empty, comes right after
// the last one of a in memory, in one array that a can be extended in.
func follows(a, b []byte) bool {
	n := len(a)
	return n < cap(a) && &a[: n+1 : n+1][n] == &b[0] && len(b) <= cap(a)-n
}

// sameArray tells if a and b are parts of one array, to the end of which their
// capacities go. If they are, a[0] is cap(b)-cap(a) bytes after b[0].
func sameArray(a, b []byte) bool {
	return cap(a) != 0 && cap(b) != 0 && &a[:cap(a)][cap(a)-1] == &b[:cap(b)][cap(b)-1]
}

// update updates the window by appending src to the window.
// If it is not contiguous, the current prefix becomes the extDict, and we
// forget about the extDict. Handles overlap of the prefix and extDict.
// Returns true if the segment is contiguous.
//
// orochi: the overlap is found if ext and src go to the end of the capacity of
// one array, as slices of the round buffers do.
func (w *window) update(src []byte, forceNonContiguous bool) bool {
	contiguous := true
	if len(src) == 0 {
		return contiguous
	}
	// Check if blocks follow each other
	if forceNonContiguous || !follows(w.prefix, src) {
		// not contiguous
		distanceFromBase := w.base + len(w.prefix)
		w.lowLimit = w.dictLimit
		w.dictLimit = uint32(distanceFromBase)
		w.ext = w.prefix
		w.dictBase = w.base
		w.prefix = src
		w.base = distanceFromBase
		if w.dictLimit-w.lowLimit < HASH_READ_SIZE {
			w.lowLimit = w.dictLimit // too small extDict
		}
		contiguous = false
	} else {
		w.prefix = w.prefix[:len(w.prefix)+len(src)]
	}
	// if input and dictionary overlap : reduce dictionary (area presumed modified by input)
	if sameArray(src, w.ext) {
		srcIdx := w.dictBase + cap(w.ext) - cap(src)
		highInputIdx := srcIdx + len(src)
		if highInputIdx > int(w.lowLimit) && srcIdx < int(w.dictLimit) {
			w.lowLimit = uint32(min(highInputIdx, int(w.dictLimit)))
		}
	}
	return contiguous
}

// forget drops the references to the buffers of the caller. The next input is
// then not contiguous, and the indices go on.
func (w *window) forget() {
	w.base += len(w.prefix)
	w.prefix = nil
	w.ext = nil
}

// getLowestMatchIndex returns the lowest allowed match index. It may either be
// in the ext-dict or the prefix.
func getLowestMatchIndex(ms *matchState, curr, windowLog uint32) uint32 {
	maxDistance := uint32(1) << (windowLog & 31)
	lowestValid := ms.window.lowLimit
	// When using a dictionary the entire dictionary is valid if a single byte of the dictionary
	// is within the window. We invalidate the dictionary (and set loadedDictEnd to 0) when it isn't
	// valid for the entire block. So this check is sufficient to find the lowest valid match index.
	if ms.loadedDictEnd == 0 && curr-lowestValid > maxDistance {
		return curr - maxDistance
	}
	return lowestValid
}

// getLowestPrefixIndex returns the lowest allowed match index in the prefix.
func getLowestPrefixIndex(ms *matchState, curr, windowLog uint32) uint32 {
	maxDistance := uint32(1) << (windowLog & 31)
	lowestValid := ms.window.dictLimit
	// When computing the lowest prefix index we need to take the dictionary into account to handle
	// the edge case where the dictionary and the source are contiguous in memory.
	if ms.loadedDictEnd == 0 && curr-lowestValid > maxDistance {
		return curr - maxDistance
	}
	return lowestValid
}

// index_overlap_check is the index safety check:
// intentional underflow : ensure repIndex isn't overlapping dict + prefix
// It returns true if values are not overlapping.
func index_overlap_check(prefixLowestIndex, repIndex uint32) bool {
	return (prefixLowestIndex-1)-repIndex >= 3
}

// ---- Short Cache ----
//
// Normally, zstd matchfinders follow this flow:
//     1. Compute hash at ip
//     2. Load index from hashTable[hash]
//     3. Check if *ip == *(base + index)
// In dictionary compression, loading *(base + index) is often an L2 or even L3 miss.
//
// Short cache is an optimization which allows us to avoid step 3 most of the time
// when the data doesn't actually match. With short cache, the flow becomes:
//     1. Compute (hash, currentTag) at ip. currentTag is an 8-bit independent hash at ip.
//     2. Load (index, matchTag) from hashTable[hash]. See writeTaggedIndex to understand how this works.
//     3. Only if currentTag == matchTag, check *ip == *(base + index). Otherwise, continue.
//
// Currently, short cache is only implemented in CDict hashtables. Thus, its use is limited to
// dictMatchState matchfinders.

const (
	SHORT_CACHE_TAG_BITS = 8
	SHORT_CACHE_TAG_MASK = 1<<SHORT_CACHE_TAG_BITS - 1
)

// writeTaggedIndex is the helper function for fillHashTable and
// fillDoubleHashTable. It unpacks hashAndTag into (hash, tag), then packs
// (index, tag) into hashTable[hash].
func writeTaggedIndex(hashTable []uint32, hashAndTag, index uint32) {
	hash := hashAndTag >> SHORT_CACHE_TAG_BITS
	tag := hashAndTag & SHORT_CACHE_TAG_MASK
	hashTable[hash] = index<<SHORT_CACHE_TAG_BITS | tag
}

// comparePackedTags is the helper function for short cache matchfinders. It
// unpacks tag1 and tag2 from lower bits of packedTag1 and packedTag2, then
// checks if the tags match.
func comparePackedTags(packedTag1, packedTag2 uint32) bool {
	return packedTag1&SHORT_CACHE_TAG_MASK == packedTag2&SHORT_CACHE_TAG_MASK
}
