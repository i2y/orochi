// Go translation of zstd 1.6.0's lib/compress/zstd_compress.c and
// lib/compress/zstd_cwksp.h.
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

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bigarray"
)

// ---- Tuning parameters ----

// HASHLOG3_MAX is the maximum size of the hash table dedicated to find 3-bytes
// matches, in log format, aka 17 => 1 << 17 == 128Ki positions.
// This structure is only used in zstd_opt.
const HASHLOG3_MAX = 17

// ---- Helper functions ----

const MAX_INPUT_SIZE = 0xFF00FF00FF00FF00

// CompressBound is ZSTD_compressBound: the maximum compressed size in worst case
// single-pass scenario.
// Note that the result from this function is only valid for
// the one-pass compression functions.
// When employing the streaming mode,
// if flushes are frequently altering the size of blocks,
// the overhead from block headers can make the compressed data larger
// than the return value of CompressBound.
func CompressBound(srcSize int) int {
	r := srcSize + srcSize>>8
	if srcSize < 128<<10 {
		r += (128<<10 - srcSize) >> 11 // margin, from 64 to 0
	}
	return r
}

// ---- Context memory management ----

// cwksp is what stays of ZSTD_cwksp: the arrays of a context, which the next
// compression uses again if they are large enough.
//
// The tables of the match state (hash tables, chain tables, binary trees) have a
// unique requirement: they don't need their memory to be totally cleared, but
// they do need the memory to have some bound, i.e., a guarantee that all values
// in the memory they've been allocated is less than some maximum value (which is
// the starting value for the indices that they will then use for compression).
// When this guarantee is provided to them, they can use the memory without any
// setup work. When it can't, they have to clear the area. So the tables come
// from one array, of which the first tableValidEnd elements have that
// guarantee.
//
// orochi: C has one block of memory for all the data of the context. Here each
// kind of data has an array of its own. The other arrays need no setup.
type cwksp struct {
	tables        []uint32
	tableEnd      int
	tableValidEnd int
	tablesAreNew  bool // the tables are as make returned them: zeroed

	tagTable      []uint8
	sequences     []seqDef
	literals      []byte
	codes         []uint8
	inBuff        []byte
	outBuff       []byte
	ldmHashTable  []ldmEntry
	ldmBuckets    []uint8
	ldmSequences  []rawSeq
	opt           *optTables
	tmpWorkspace  *tmpWorkspace
	cBlockStates  *[2]compressedBlockState
	oversizedRuns int // workspaceOversizedDuration
}

// reserve_table takes a table of the size elements after the last one.
func (ws *cwksp) reserve_table(size int) []uint32 {
	start := ws.tableEnd
	ws.tableEnd += size
	return ws.tables[start:ws.tableEnd:ws.tableEnd]
}

func (ws *cwksp) mark_tables_dirty() { ws.tableValidEnd = 0 }

// newTables replaces the tables by zeroed ones of the size elements.
func (ws *cwksp) newTables(size int) {
	ws.tables = nil // so that a collection can free them first
	ws.tables = bigarray.Make[uint32](size)
	ws.tablesAreNew = true
}

func (ws *cwksp) mark_tables_clean() { ws.tableValidEnd = max(ws.tableValidEnd, ws.tableEnd) }

// clean_tables zeroes the part of the allocated tables not already marked clean.
func (ws *cwksp) clean_tables() {
	if ws.tableValidEnd < ws.tableEnd {
		clear(ws.tables[ws.tableValidEnd:ws.tableEnd])
	}
	ws.mark_tables_clean()
}

// clear_tables invalidates table allocations.
func (ws *cwksp) clear_tables() { ws.tableEnd = 0 }

// resizeBytes returns a slice of size bytes, which is b if that is long enough.
// The contents are not cleared.
func resizeBytes(b []byte, size int) []byte {
	if cap(b) < size || cap(b) > WORKSPACETOOLARGE_FACTOR*size+1<<16 {
		return bigarray.Make[byte](size)
	}
	return b[:size]
}

// largeGrowth returns the bytes that the tables and buffers of these sizes need
// beside those that are there.
func (ws *cwksp) largeGrowth(tables, tags, inBuff, outBuff, ldmHash int) int {
	size := 0
	if len(ws.tables) < tables {
		size += 4 * tables
	}
	if cap(ws.tagTable) < tags {
		size += tags
	}
	if cap(ws.inBuff) < inBuff {
		size += inBuff
	}
	if cap(ws.outBuff) < outBuff {
		size += outBuff
	}
	if cap(ws.ldmHashTable) < ldmHash {
		size += ldmHash * int(unsafe.Sizeof(ldmEntry{}))
	}
	return size
}

// tmpWorkspace is the workspace of the entropy coders and of the block
// splitter (TMP_WORKSPACE_SIZE bytes in C).
type tmpWorkspace struct {
	count [MaxSeq + 1]uint32
	huf   HUF_compress_tables
	split fpStats
}

// CDict is ZSTD_CDict.
type CDict struct {
	dictContent       []byte
	dictContentType   dictContentType // The dictContentType the CDict was created with
	workspace         cwksp
	matchState        matchState
	cBlockState       compressedBlockState
	dictID            uint32
	compressionLevel  int         // 0 indicates that advanced API was used to select CDict params
	useRowMatchFinder paramSwitch // Indicates whether the CDict was created with params that would use row-based matchfinder. Unless the cdict is reloaded, we will use the same greedy/lazy matchfinder at compression time.
}

// CCtx is ZSTD_CCtx, which is also ZSTD_CStream.
type CCtx struct {
	stage                 compressionStage
	cParamsChanged        bool // == true if cParams(except wlog) or compression level are changed in requestedParams. Triggers transmission of new params to ZSTDMT (if available) then reset to 0.
	requestedParams       cctxParams
	appliedParams         cctxParams
	dictID                uint32
	dictContentSize       int
	blockSizeMax          int
	pledgedSrcSizePlusOne uint64 // this way, 0 (default) == unknown
	consumedSrcSize       uint64
	producedCSize         uint64
	xxhState              XXH64_state

	isFirstBlock bool

	*cctxWork // nil between two frames

	// Whether we are streaming or not
	bufferedPolicy bufferedPolicy

	// streaming
	inToCompress       int
	inBuffPos          int
	inBuffTarget       int
	outBuffContentSize int
	outBuffFlushedSize int
	streamStage        cStreamStage
	frameEnded         bool

	// Stable in/out buffer verification
	expectedInBuffer      InBuffer
	stableIn_notConsumed  int // nb bytes within stable input buffer that are said to be consumed but are not
	expectedOutBufferSize int

	// Dictionary
	localDict  localDict
	cdict      *CDict
	prefixDict prefixDict // single-usage dictionary

	// Multi-threading
	mtctx       *mtCCtx
	guardWorker func(f func())
}

// GuardWorkers makes each worker do its job f in a call of guard, which can recover a
// panic of it, as nobody else can: the job then fails. It is called before the first
// frame.
func (cctx *CCtx) GuardWorkers(guard func(f func())) { cctx.guardWorker = guard }

// cctxWork is the large part of ZSTD_CCtx: the tables, the buffers and what
// goes with them. A context has it only during a frame; see cctxWorkPool.
type cctxWork struct {
	workspace   cwksp
	initialized bool

	seqStore       seqStore    // sequences storage ptrs
	ldmState       ldmState    // long distance matching state
	ldmSequences   []rawSeq    // Storage for the ldm output sequences
	externSeqStore rawSeqStore // Mutable reference to external sequences
	blockState     blockState
	tmpWorkspace   *tmpWorkspace

	inBuff  []byte
	outBuff []byte

	// Workspace for block splitter
	blockSplitCtx blockSplitCtx
}

// CreateCCtx is ZSTD_createCCtx.
func CreateCCtx() *CCtx {
	cctx := &CCtx{}
	cctx.reset(Reset_parameters)
	return cctx
}

// Free is ZSTD_freeCCtx. A context which is not freed is garbage collected; Free
// lets other contexts use the memory of a frame that was not ended.
func (cctx *CCtx) Free() {
	if cctx != nil {
		cctx.reset(Reset_session_and_parameters)
	}
}

// releaseWork hands the tables and buffers of the context back.
func (cctx *CCtx) releaseWork() {
	if w := cctx.cctxWork; w != nil {
		cctx.cctxWork = nil
		w.blockState.matchState.window.forget()
		w.blockState.matchState.dictMatchState = nil
		w.blockState.matchState.ldmSeqStore = nil
		w.ldmState.window.forget()
		w.externSeqStore = rawSeqStore{}
		cctxWorks.put(w)
	}
}

// clearAllDicts clears all of the dictionaries in the CCtx.
func (cctx *CCtx) clearAllDicts() {
	cctx.localDict = localDict{}
	cctx.clearPrefixDict()
	cctx.cdict = nil
}

func (cctx *CCtx) clearPrefixDict() { cctx.prefixDict = prefixDict{} }

// rowMatchFinderSupported returns true if the strategy supports using a row based matchfinder
func rowMatchFinderSupported(strategy Strategy) bool { return strategy >= greedy && strategy <= lazy2 }

// rowMatchFinderUsed returns true if the strategy and useRowMatchFinder mode
// indicate that we will use the row based matchfinder for this compression.
func rowMatchFinderUsed(strategy Strategy, mode paramSwitch) bool {
	return rowMatchFinderSupported(strategy) && mode == ps_enable
}

// resolveRowMatchFinderMode returns row matchfinder usage given an initial mode and cParams
func resolveRowMatchFinderMode(mode paramSwitch, cParams *compressionParameters) paramSwitch {
	const kWindowLogLowerBound = 14
	if mode != ps_auto {
		return mode // if requested enabled, but no SIMD, we still will use row matchfinder
	}
	if rowMatchFinderSupported(cParams.strategy) && cParams.windowLog > kWindowLogLowerBound {
		return ps_enable
	}
	return ps_disable
}

// resolveBlockSplitterMode returns block splitter usage (generally speaking, when using slower/stronger compression modes)
func resolveBlockSplitterMode(mode paramSwitch, cParams *compressionParameters) paramSwitch {
	if mode != ps_auto {
		return mode
	}
	if cParams.strategy >= btopt && cParams.windowLog >= 17 {
		return ps_enable
	}
	return ps_disable
}

// allocateChainTable returns true if the arguments indicate that we should allocate a chainTable
func allocateChainTable(strategy Strategy, useRowMatchFinder paramSwitch, forDDSDict bool) bool {
	// We always should allocate a chaintable if we are allocating a matchstate for a DDS dictionary matchstate.
	// We do not allocate a chaintable if we are using fast, or are using the row-based matchfinder.
	return forDDSDict || (strategy != fast && !rowMatchFinderUsed(strategy, useRowMatchFinder))
}

// resolveEnableLdm returns ps_enable if compression parameters are such that we should
// enable long distance matching (wlog >= 27, strategy >= btopt).
// Returns ps_disable otherwise.
func resolveEnableLdm(mode paramSwitch, cParams *compressionParameters) paramSwitch {
	if mode != ps_auto {
		return mode
	}
	if cParams.strategy >= btopt && cParams.windowLog >= 27 {
		return ps_enable
	}
	return ps_disable
}

// resolveMaxBlockSize resolves maxBlockSize to the default if no value is present.
func resolveMaxBlockSize(maxBlockSize int) int {
	if maxBlockSize == 0 {
		return BLOCKSIZE_MAX
	}
	return maxBlockSize
}

// cDictIndicesAreTagged returns true if compression parameters are such that CDict hashtable and chaintable indices are tagged.
// If so, the tags need to be removed in resetCCtx_byCopyingCDict.
func cDictIndicesAreTagged(cParams *compressionParameters) bool {
	return cParams.strategy == fast || cParams.strategy == dfast
}

func makeCCtxParamsFromCParams(cParams compressionParameters) cctxParams {
	var params cctxParams
	// should not matter, as all cParams are presumed properly defined
	params.init(CLEVEL_DEFAULT)
	params.cParams = cParams

	// Adjust advanced params according to cParams
	params.ldmParams.enableLdm = resolveEnableLdm(params.ldmParams.enableLdm, &cParams)
	if params.ldmParams.enableLdm == ps_enable {
		ldm_adjustParameters(&params.ldmParams, &cParams)
	}
	params.postBlockSplitter = resolveBlockSplitterMode(params.postBlockSplitter, &cParams)
	params.useRowMatchFinder = resolveRowMatchFinderMode(params.useRowMatchFinder, &cParams)
	params.maxBlockSize = resolveMaxBlockSize(params.maxBlockSize)
	return params
}

func (params *cctxParams) init(compressionLevel int) {
	*params = cctxParams{compressionLevel: compressionLevel}
	params.fParams.contentSizeFlag = true
}

const NO_CLEVEL = 0

// init_internal initializes params from zparams and compressionLevel.
// If params are derived from a compression level then compressionLevel is that
// compression level, otherwise NO_CLEVEL.
func (params *cctxParams) init_internal(zparams *parameters, compressionLevel int) {
	*params = cctxParams{
		cParams: zparams.cParams,
		fParams: zparams.fParams,
		// Should not matter, as all cParams are presumed properly defined.
		// But, set it for tracing anyway.
		compressionLevel: compressionLevel,
	}
	params.useRowMatchFinder = resolveRowMatchFinderMode(params.useRowMatchFinder, &zparams.cParams)
	params.postBlockSplitter = resolveBlockSplitterMode(params.postBlockSplitter, &zparams.cParams)
	params.ldmParams.enableLdm = resolveEnableLdm(params.ldmParams.enableLdm, &zparams.cParams)
	params.maxBlockSize = resolveMaxBlockSize(params.maxBlockSize)
}

// The experimental parameters of ZSTD_cParameter.
const (
	c_format                    CParameter = 10
	c_rsyncable                 CParameter = 500
	c_forceMaxWindow            CParameter = 1000
	c_forceAttachDict           CParameter = 1001
	c_literalCompressionMode    CParameter = 1002
	c_srcSizeHint               CParameter = 1004
	c_enableDedicatedDictSearch CParameter = 1005
	c_stableInBuffer            CParameter = 1006
	c_stableOutBuffer           CParameter = 1007
	c_blockDelimiters           CParameter = 1008
	c_validateSequences         CParameter = 1009
	c_splitAfterSequences       CParameter = 1010
	c_useRowMatchFinder         CParameter = 1011
	c_deterministicRefPrefix    CParameter = 1012
	c_prefetchCDictTables       CParameter = 1013
	c_enableSeqProducerFallback CParameter = 1014
	c_maxBlockSize              CParameter = 1015
	c_repcodeResolution         CParameter = 1016
	c_blockSplitterLevel        CParameter = 1017
)

const (
	TARGETCBLOCKSIZE_MIN    = 1340 // suitable to fit into an ethernet / wifi / 4G transport frame
	TARGETCBLOCKSIZE_MAX    = BLOCKSIZE_MAX
	SRCSIZEHINT_MIN         = 0
	SRCSIZEHINT_MAX         = 1<<31 - 1
	BLOCKSPLITTER_LEVEL_MAX = 6
)

// CParamGetBounds is ZSTD_cParam_getBounds.
func CParamGetBounds(param CParameter) (Bounds, error) {
	bounds, err := cParam_getBounds(param)
	return bounds, err.err()
}

func cParam_getBounds(param CParameter) (Bounds, ErrorCode) {
	switch param {
	case C_compressionLevel:
		return Bounds{MinCLevel(), MaxCLevel()}, 0
	case C_windowLog:
		return Bounds{WINDOWLOG_MIN, WINDOWLOG_MAX}, 0
	case C_hashLog:
		return Bounds{HASHLOG_MIN, HASHLOG_MAX}, 0
	case C_chainLog:
		return Bounds{CHAINLOG_MIN, CHAINLOG_MAX}, 0
	case C_searchLog:
		return Bounds{SEARCHLOG_MIN, SEARCHLOG_MAX}, 0
	case C_minMatch:
		return Bounds{MINMATCH_MIN, MINMATCH_MAX}, 0
	case C_targetLength:
		return Bounds{TARGETLENGTH_MIN, TARGETLENGTH_MAX}, 0
	case C_strategy:
		return Bounds{int(STRATEGY_MIN), int(STRATEGY_MAX)}, 0
	case C_contentSizeFlag, C_checksumFlag, C_dictIDFlag:
		return Bounds{0, 1}, 0
	case C_nbWorkers:
		return Bounds{0, ZSTDMT_NBWORKERS_MAX}, 0
	case C_jobSize:
		return Bounds{0, ZSTDMT_JOBSIZE_MAX}, 0
	case C_overlapLog:
		return Bounds{OVERLAPLOG_MIN, OVERLAPLOG_MAX}, 0
	case C_ldmHashLog:
		return Bounds{LDM_HASHLOG_MIN, LDM_HASHLOG_MAX}, 0
	case C_ldmMinMatch:
		return Bounds{LDM_MINMATCH_MIN, LDM_MINMATCH_MAX}, 0
	case C_ldmBucketSizeLog:
		return Bounds{LDM_BUCKETSIZELOG_MIN, LDM_BUCKETSIZELOG_MAX}, 0
	case C_ldmHashRateLog:
		return Bounds{LDM_HASHRATELOG_MIN, LDM_HASHRATELOG_MAX}, 0
	case C_targetCBlockSize:
		return Bounds{TARGETCBLOCKSIZE_MIN, TARGETCBLOCKSIZE_MAX}, 0

	// experimental parameters
	case c_enableDedicatedDictSearch, c_rsyncable, c_forceMaxWindow,
		c_validateSequences, c_deterministicRefPrefix, c_enableSeqProducerFallback:
		return Bounds{0, 1}, 0
	case c_format:
		return Bounds{int(f_zstd1), int(f_zstd1_magicless)}, 0
	case c_forceAttachDict:
		return Bounds{int(dictDefaultAttach), int(dictForceLoad)}, 0
	case C_enableLongDistanceMatching, c_literalCompressionMode, c_splitAfterSequences,
		c_useRowMatchFinder, c_prefetchCDictTables, c_repcodeResolution:
		return Bounds{int(ps_auto), int(ps_disable)}, 0
	case c_srcSizeHint:
		return Bounds{SRCSIZEHINT_MIN, SRCSIZEHINT_MAX}, 0
	case c_stableInBuffer, c_stableOutBuffer:
		return Bounds{int(bm_buffered), int(bm_stable)}, 0
	case c_blockDelimiters: // ZSTD_sf_noBlockDelimiters, ZSTD_sf_explicitBlockDelimiters
		return Bounds{0, 1}, 0
	case c_blockSplitterLevel:
		return Bounds{0, BLOCKSPLITTER_LEVEL_MAX}, 0
	case c_maxBlockSize:
		return Bounds{BLOCKSIZE_MAX_MIN, BLOCKSIZE_MAX}, 0
	}
	return Bounds{}, Error_parameter_unsupported
}

// cParam_withinBounds returns true if value is within cParam bounds.
func cParam_withinBounds(cParam CParameter, value int) bool {
	bounds, err := cParam_getBounds(cParam)
	return err == 0 && value >= bounds.LowerBound && value <= bounds.UpperBound
}

// cParam_clampBounds clamps the value into the bounded range.
func cParam_clampBounds(cParam CParameter, value int) int {
	bounds, _ := cParam_getBounds(cParam)
	return min(max(value, bounds.LowerBound), bounds.UpperBound)
}

func isUpdateAuthorized(param CParameter) bool {
	switch param {
	case C_compressionLevel, C_hashLog, C_chainLog, C_searchLog, C_minMatch,
		C_targetLength, C_strategy, c_blockSplitterLevel:
		return true
	}
	return false
}

// SetParameter is ZSTD_CCtx_setParameter. orochi: it does not return the value
// that is set.
func (cctx *CCtx) SetParameter(param CParameter, value int) error {
	return cctx.setParameter(param, value).err()
}

func (cctx *CCtx) setParameter(param CParameter, value int) ErrorCode {
	if cctx.streamStage != zcss_init {
		if !isUpdateAuthorized(param) {
			return Error_stage_wrong // can only set params in cctx init stage
		}
		cctx.cParamsChanged = true
	}
	return cctx.requestedParams.setParameter(param, value)
}

// setParameter is ZSTD_CCtxParams_setParameter.
func (params *cctxParams) setParameter(param CParameter, value int) ErrorCode {
	switch param {
	case C_compressionLevel:
		value = cParam_clampBounds(param, value)
		if value == 0 {
			value = CLEVEL_DEFAULT // 0 == default
		}
		params.compressionLevel = value
		return 0

	// Content size written in frame header _when known_ (default:1)
	case C_contentSizeFlag:
		params.fParams.contentSizeFlag = value != 0
		return 0
	// A 32-bits content checksum will be calculated and written at end of frame (default:0)
	case C_checksumFlag:
		params.fParams.checksumFlag = value != 0
		return 0
	// When applicable, dictionary's dictID is provided in frame header (default:1)
	case C_dictIDFlag:
		params.fParams.noDictIDFlag = value == 0
		return 0
	case c_forceMaxWindow:
		params.forceWindow = value != 0
		return 0
	case c_enableDedicatedDictSearch:
		params.enableDedicatedDictSearch = value != 0
		return 0

	case C_nbWorkers:
		params.nbWorkers = cParam_clampBounds(param, value)
		return 0
	case C_jobSize:
		// Adjust to the minimum non-default value.
		if value != 0 && value < ZSTDMT_JOBSIZE_MIN {
			value = ZSTDMT_JOBSIZE_MIN
		}
		params.jobSize = cParam_clampBounds(param, value)
		return 0
	case C_overlapLog:
		params.overlapLog = cParam_clampBounds(param, value)
		return 0
	case c_rsyncable:
		params.rsyncable = cParam_clampBounds(C_overlapLog, value)
		return 0

	case C_targetCBlockSize:
		if value != 0 { // 0 ==> default
			value = max(value, TARGETCBLOCKSIZE_MIN)
		}
	}

	// The other parameters must be within their bounds.
	switch param {
	case C_windowLog, C_hashLog, C_chainLog, C_searchLog, C_minMatch, C_strategy,
		C_ldmHashLog, C_ldmMinMatch, C_ldmBucketSizeLog, C_ldmHashRateLog,
		C_targetCBlockSize, c_srcSizeHint, c_maxBlockSize:
		// 0 => use default
		if value != 0 && !cParam_withinBounds(param, value) {
			return Error_parameter_outOfBound
		}
	default:
		if _, err := cParam_getBounds(param); err != 0 {
			return err // unknown parameter
		}
		if !cParam_withinBounds(param, value) {
			return Error_parameter_outOfBound
		}
	}

	switch param {
	case c_format:
		params.format = format(value)
	case C_windowLog:
		params.cParams.windowLog = uint32(value)
	case C_hashLog:
		params.cParams.hashLog = uint32(value)
	case C_chainLog:
		params.cParams.chainLog = uint32(value)
	case C_searchLog:
		params.cParams.searchLog = uint32(value)
	case C_minMatch:
		params.cParams.minMatch = uint32(value)
	case C_targetLength:
		params.cParams.targetLength = uint32(value)
	case C_strategy:
		params.cParams.strategy = Strategy(value)
	case c_forceAttachDict:
		params.attachDictPref = dictAttachPref(value)
	case c_literalCompressionMode:
		params.literalCompressionMode = paramSwitch(value)
	case C_enableLongDistanceMatching:
		params.ldmParams.enableLdm = paramSwitch(value)
	case C_ldmHashLog:
		params.ldmParams.hashLog = uint32(value)
	case C_ldmMinMatch:
		params.ldmParams.minMatchLength = uint32(value)
	case C_ldmBucketSizeLog:
		params.ldmParams.bucketSizeLog = uint32(value)
	case C_ldmHashRateLog:
		params.ldmParams.hashRateLog = uint32(value)
	case C_targetCBlockSize:
		params.targetCBlockSize = value
	case c_srcSizeHint:
		params.srcSizeHint = value
	case c_stableInBuffer:
		params.inBufferMode = bufferMode(value)
	case c_stableOutBuffer:
		params.outBufferMode = bufferMode(value)
	case c_splitAfterSequences:
		params.postBlockSplitter = paramSwitch(value)
	case c_blockSplitterLevel:
		params.preBlockSplitter_level = value
	case c_useRowMatchFinder:
		params.useRowMatchFinder = paramSwitch(value)
	case c_deterministicRefPrefix:
		params.deterministicRefPrefix = value != 0
	case c_maxBlockSize:
		params.maxBlockSize = value
	// orochi: the next five change nothing in what the functions that are
	// translated do. They are kept for GetParameter.
	case c_blockDelimiters:
		params.blockDelimiters = value
	case c_validateSequences:
		params.validateSequences = value
	case c_prefetchCDictTables:
		params.prefetchCDictTables = value
	case c_enableSeqProducerFallback:
		params.enableMatchFinderFallback = value
	case c_repcodeResolution:
		params.searchForExternalRepcodes = value
	}
	return 0
}

// GetParameter returns the requested compression parameter value.
func (cctx *CCtx) GetParameter(param CParameter) (int, error) {
	value, err := cctx.requestedParams.getParameter(param)
	return value, err.err()
}

func (params *cctxParams) getParameter(param CParameter) (int, ErrorCode) {
	switch param {
	case c_format:
		return int(params.format), 0
	case C_compressionLevel:
		return params.compressionLevel, 0
	case C_windowLog:
		return int(params.cParams.windowLog), 0
	case C_hashLog:
		return int(params.cParams.hashLog), 0
	case C_chainLog:
		return int(params.cParams.chainLog), 0
	case C_searchLog:
		return int(params.cParams.searchLog), 0
	case C_minMatch:
		return int(params.cParams.minMatch), 0
	case C_targetLength:
		return int(params.cParams.targetLength), 0
	case C_strategy:
		return int(params.cParams.strategy), 0
	case C_contentSizeFlag:
		return int(bool2u32(params.fParams.contentSizeFlag)), 0
	case C_checksumFlag:
		return int(bool2u32(params.fParams.checksumFlag)), 0
	case C_dictIDFlag:
		return int(bool2u32(!params.fParams.noDictIDFlag)), 0
	case c_forceMaxWindow:
		return int(bool2u32(params.forceWindow)), 0
	case c_forceAttachDict:
		return int(params.attachDictPref), 0
	case c_literalCompressionMode:
		return int(params.literalCompressionMode), 0
	case C_nbWorkers:
		return params.nbWorkers, 0
	case C_jobSize:
		return params.jobSize, 0
	case C_overlapLog:
		return params.overlapLog, 0
	case c_rsyncable:
		return params.rsyncable, 0
	case c_enableDedicatedDictSearch:
		return int(bool2u32(params.enableDedicatedDictSearch)), 0
	case C_enableLongDistanceMatching:
		return int(params.ldmParams.enableLdm), 0
	case C_ldmHashLog:
		return int(params.ldmParams.hashLog), 0
	case C_ldmMinMatch:
		return int(params.ldmParams.minMatchLength), 0
	case C_ldmBucketSizeLog:
		return int(params.ldmParams.bucketSizeLog), 0
	case C_ldmHashRateLog:
		return int(params.ldmParams.hashRateLog), 0
	case C_targetCBlockSize:
		return params.targetCBlockSize, 0
	case c_srcSizeHint:
		return params.srcSizeHint, 0
	case c_stableInBuffer:
		return int(params.inBufferMode), 0
	case c_stableOutBuffer:
		return int(params.outBufferMode), 0
	case c_blockDelimiters:
		return params.blockDelimiters, 0
	case c_validateSequences:
		return params.validateSequences, 0
	case c_splitAfterSequences:
		return int(params.postBlockSplitter), 0
	case c_blockSplitterLevel:
		return params.preBlockSplitter_level, 0
	case c_useRowMatchFinder:
		return int(params.useRowMatchFinder), 0
	case c_deterministicRefPrefix:
		return int(bool2u32(params.deterministicRefPrefix)), 0
	case c_prefetchCDictTables:
		return params.prefetchCDictTables, 0
	case c_enableSeqProducerFallback:
		return params.enableMatchFinderFallback, 0
	case c_maxBlockSize:
		return params.maxBlockSize, 0
	case c_repcodeResolution:
		return params.searchForExternalRepcodes, 0
	}
	return 0, Error_parameter_unsupported
}

// SetPledgedSrcSize is ZSTD_CCtx_setPledgedSrcSize.
func (cctx *CCtx) SetPledgedSrcSize(pledgedSrcSize uint64) error {
	if cctx.streamStage != zcss_init {
		return Error_stage_wrong // Can't set pledgedSrcSize when not in init stage.
	}
	cctx.pledgedSrcSizePlusOne = pledgedSrcSize + 1
	return nil
}

// initLocalDict initializes the local dictionary using requested parameters.
// NOTE: Initialization does not employ the pledged src size,
// because the dictionary may be used for multiple compressions.
func (cctx *CCtx) initLocalDict() ErrorCode {
	dl := &cctx.localDict
	if dl.dict == nil {
		// No local dictionary.
		return 0
	}
	if dl.cdict != nil {
		// Local dictionary already initialized.
		return 0
	}
	cdict, err := createCDict_advanced2_internal(dl.dict, dlm_byRef, dl.dictContentType, &cctx.requestedParams)
	if err != 0 {
		return err
	}
	dl.cdict = cdict
	cctx.cdict = cdict
	return 0
}

func (cctx *CCtx) loadDictionary_advanced(dict []byte, dictLoadMethod dictLoadMethod, dictContentType dictContentType) ErrorCode {
	if cctx.streamStage != zcss_init {
		return Error_stage_wrong // Can't load a dictionary when cctx is not in init stage.
	}
	cctx.clearAllDicts() // erase any previously set dictionary
	if len(dict) == 0 {  // no dictionary
		return 0
	}
	if dictLoadMethod == dlm_byCopy {
		// copy dictionary content inside CCtx to own its lifetime
		dict = append([]byte(nil), dict...)
	}
	cctx.localDict.dict = dict
	cctx.localDict.dictContentType = dictContentType
	return 0
}

// LoadDictionary is ZSTD_CCtx_loadDictionary.
func (cctx *CCtx) LoadDictionary(dict []byte) error {
	return cctx.loadDictionary_advanced(dict, dlm_byCopy, dct_auto).err()
}

// RefCDict is ZSTD_CCtx_refCDict.
func (cctx *CCtx) RefCDict(cdict *CDict) error {
	if cctx.streamStage != zcss_init {
		return Error_stage_wrong // Can't ref a dict when ctx not in init stage.
	}
	// Free the existing local cdict (if any) to save memory.
	cctx.clearAllDicts()
	cctx.cdict = cdict
	return nil
}

// RefPrefix is ZSTD_CCtx_refPrefix.
func (cctx *CCtx) RefPrefix(prefix []byte) error {
	return cctx.refPrefix_advanced(prefix, dct_rawContent).err()
}

func (cctx *CCtx) refPrefix_advanced(prefix []byte, dictContentType dictContentType) ErrorCode {
	if cctx.streamStage != zcss_init {
		return Error_stage_wrong // Can't ref a prefix when ctx not in init stage.
	}
	cctx.clearAllDicts()
	if len(prefix) > 0 {
		cctx.prefixDict.dict = prefix
		cctx.prefixDict.dictContentType = dictContentType
	}
	return 0
}

// Reset is ZSTD_CCtx_reset. It also dumps the dictionary, when it resets the
// parameters.
func (cctx *CCtx) Reset(reset ResetDirective) error { return cctx.reset(reset).err() }

func (cctx *CCtx) reset(reset ResetDirective) ErrorCode {
	if reset == Reset_session_only || reset == Reset_session_and_parameters {
		// jobs of an abandoned frame may still reference the dictionary
		if cctx.mtctx != nil {
			cctx.mtctx.waitForPendingJobs()
		}
		cctx.releaseWork()
		cctx.streamStage = zcss_init
		cctx.pledgedSrcSizePlusOne = 0
		cctx.stableIn_notConsumed = 0 // input pending in the abandoned frame
	}
	if reset == Reset_parameters || reset == Reset_session_and_parameters {
		if cctx.streamStage != zcss_init {
			return Error_stage_wrong // Reset parameters is only possible during init stage.
		}
		cctx.clearAllDicts()
		cctx.requestedParams.init(CLEVEL_DEFAULT)
	}
	return 0
}

// checkCParams controls that CParam values remain within authorized range.
func checkCParams(cParams compressionParameters) ErrorCode {
	if !cParam_withinBounds(C_windowLog, int(cParams.windowLog)) ||
		!cParam_withinBounds(C_chainLog, int(cParams.chainLog)) ||
		!cParam_withinBounds(C_hashLog, int(cParams.hashLog)) ||
		!cParam_withinBounds(C_searchLog, int(cParams.searchLog)) ||
		!cParam_withinBounds(C_minMatch, int(cParams.minMatch)) ||
		!cParam_withinBounds(C_targetLength, int(cParams.targetLength)) ||
		!cParam_withinBounds(C_strategy, int(cParams.strategy)) {
		return Error_parameter_outOfBound
	}
	return 0
}

// cycleLog is ZSTD_cycleLog. Condition for correct operation : hashLog > 1
func cycleLog(hashLog uint32, strat Strategy) uint32 {
	return hashLog - bool2u32(strat >= btlazy2) // btScale
}

// dictAndWindowLog returns an adjusted window log that is large enough to fit the source and the dictionary.
// The zstd format says that the entire dictionary is valid if one byte of the dictionary
// is within the window. So the hashLog and chainLog should be large enough to reference both
// the dictionary and the window. So we must use this adjusted dictAndWindowLog when downsizing
// the hashLog and windowLog.
// NOTE: srcSize must not be CONTENTSIZE_UNKNOWN.
func dictAndWindowLog(windowLog uint32, srcSize, dictSize uint64) uint32 {
	const maxWindowSize = 1 << WINDOWLOG_MAX
	// No dictionary ==> No change
	if dictSize == 0 {
		return windowLog
	}
	windowSize := uint64(1) << windowLog
	dictAndWindowSize := dictSize + windowSize
	// If the window size is already large enough to fit both the source and the dictionary
	// then just use the window size. Otherwise adjust so that it fits the dictionary and
	// the window.
	if windowSize >= dictSize+srcSize {
		return windowLog // Window size large enough already
	}
	if dictAndWindowSize >= maxWindowSize {
		return WINDOWLOG_MAX // Larger than max window log
	}
	return highbit32(uint32(dictAndWindowSize)-1) + 1
}

// adjustCParams_internal optimizes cPar for a specified input (srcSize and dictSize).
// mostly downsize to reduce memory consumption and initialization latency.
// srcSize can be CONTENTSIZE_UNKNOWN when not known.
// mode is the mode for parameter adjustment. See docs for cParamMode.
// note : srcSize==0 means 0!
// condition : cPar is presumed validated (can be checked using checkCParams).
func adjustCParams_internal(cPar compressionParameters, srcSize uint64, dictSize uint64, mode cParamMode, useRowMatchFinder paramSwitch) compressionParameters {
	const minSrcSize = 513 // (1<<9) + 1
	const maxWindowResize = 1 << (WINDOWLOG_MAX - 1)

	switch mode {
	case cpm_unknown, cpm_noAttachDict:
		// If we don't know the source size, don't make any
		// assumptions about it. We will already have selected
		// smaller parameters if a dictionary is in use.
	case cpm_createCDict:
		// Assume a small source size when creating a dictionary
		// with an unknown source size.
		if dictSize != 0 && srcSize == CONTENTSIZE_UNKNOWN {
			srcSize = minSrcSize
		}
	case cpm_attachDict:
		// Dictionary has its own dedicated parameters which have
		// already been selected. We are selecting parameters
		// for only the source.
		dictSize = 0
	}

	// resize windowLog if input is small enough, to use less memory
	if srcSize <= maxWindowResize && dictSize <= maxWindowResize {
		tSize := uint32(srcSize + dictSize)
		const hashSizeMin = 1 << HASHLOG_MIN
		srcLog := uint32(HASHLOG_MIN)
		if tSize >= hashSizeMin {
			srcLog = highbit32(tSize-1) + 1
		}
		if cPar.windowLog > srcLog {
			cPar.windowLog = srcLog
		}
	}
	if srcSize != CONTENTSIZE_UNKNOWN {
		dictAndWindowLog := dictAndWindowLog(cPar.windowLog, srcSize, dictSize)
		cycleLog := cycleLog(cPar.chainLog, cPar.strategy)
		if cPar.hashLog > dictAndWindowLog+1 {
			cPar.hashLog = dictAndWindowLog + 1
		}
		if cycleLog > dictAndWindowLog {
			cPar.chainLog -= cycleLog - dictAndWindowLog
		}
	}

	if cPar.windowLog < WINDOWLOG_ABSOLUTEMIN {
		cPar.windowLog = WINDOWLOG_ABSOLUTEMIN // minimum wlog required for valid frame header
	}

	// We can't use more than 32 bits of hash in total, so that means that we require:
	// (hashLog + 8) <= 32 && (chainLog + 8) <= 32
	if mode == cpm_createCDict && cDictIndicesAreTagged(&cPar) {
		const maxShortCacheHashLog = 32 - SHORT_CACHE_TAG_BITS
		if cPar.hashLog > maxShortCacheHashLog {
			cPar.hashLog = maxShortCacheHashLog
		}
		if cPar.chainLog > maxShortCacheHashLog {
			cPar.chainLog = maxShortCacheHashLog
		}
	}

	// At this point, we aren't 100% sure if we are using the row match finder.
	// Unless it is explicitly disabled, conservatively assume that it is enabled.
	// In this case it will only be disabled for small sources, so shrinking the
	// hash log a little bit shouldn't result in any ratio loss.
	if useRowMatchFinder == ps_auto {
		useRowMatchFinder = ps_enable
	}

	// We can't hash more than 32-bits in total. So that means that we require:
	// (hashLog - rowLog + 8) <= 32
	if rowMatchFinderUsed(cPar.strategy, useRowMatchFinder) {
		// Switch to 32-entry rows if searchLog is 5 (or more)
		rowLog := min(max(4, cPar.searchLog), 6)
		const maxRowHashLog = 32 - ROW_HASH_TAG_BITS
		maxHashLog := maxRowHashLog + rowLog
		if cPar.hashLog > maxHashLog {
			cPar.hashLog = maxHashLog
		}
	}

	return cPar
}

func overrideCParams(cParams, overrides *compressionParameters) {
	if overrides.windowLog != 0 {
		cParams.windowLog = overrides.windowLog
	}
	if overrides.hashLog != 0 {
		cParams.hashLog = overrides.hashLog
	}
	if overrides.chainLog != 0 {
		cParams.chainLog = overrides.chainLog
	}
	if overrides.searchLog != 0 {
		cParams.searchLog = overrides.searchLog
	}
	if overrides.minMatch != 0 {
		cParams.minMatch = overrides.minMatch
	}
	if overrides.targetLength != 0 {
		cParams.targetLength = overrides.targetLength
	}
	if overrides.strategy != 0 {
		cParams.strategy = overrides.strategy
	}
}

// getCParamsFromCCtxParams builds cParams depending on compressionLevel, src
// size hints, LDM and manually set compression parameters.
// Note: srcSizeHint == 0 means 0!
func getCParamsFromCCtxParams(params *cctxParams, srcSizeHint uint64, dictSize int, mode cParamMode) compressionParameters {
	if srcSizeHint == CONTENTSIZE_UNKNOWN && params.srcSizeHint > 0 {
		srcSizeHint = uint64(params.srcSizeHint)
	}
	cParams := getCParams_internal(params.compressionLevel, srcSizeHint, dictSize, mode)
	if params.ldmParams.enableLdm == ps_enable {
		cParams.windowLog = LDM_DEFAULT_WINDOW_LOG
	}
	overrideCParams(&cParams, &params.cParams)
	// srcSizeHint == 0 means 0
	return adjustCParams_internal(cParams, srcSizeHint, uint64(dictSize), mode, params.useRowMatchFinder)
}

// maxNbSeq is ZSTD_maxNbSeq.
func maxNbSeq(blockSize int, minMatch uint32) int {
	if minMatch == 3 {
		return blockSize / 3
	}
	return blockSize / 4
}

func reset_compressedBlockState(bs *compressedBlockState) {
	bs.rep = repStartValue
	bs.entropy.huf.repeatMode = HUF_repeat_none
	bs.entropy.fse.offcode_repeatMode = FSE_repeat_none
	bs.entropy.fse.matchlength_repeatMode = FSE_repeat_none
	bs.entropy.fse.litlength_repeatMode = FSE_repeat_none
}

// invalidateMatchState invalidates all the matches in the match finder tables.
func invalidateMatchState(ms *matchState) {
	ms.window.clear()
	ms.nextToUpdate = ms.window.dictLimit
	ms.loadedDictEnd = 0
	ms.opt.litLengthSum = 0 // force reset of btopt stats
	ms.dictMatchState = nil
}

// compResetPolicy is ZSTD_compResetPolicy_e. It controls, for this matchState
// reset, whether the tables need to be cleared / prepared for the coming
// compression (crp_makeClean), or whether the tables can be left unclean
// (crp_leaveDirty), because we know that a subsequent operation will overwrite
// the table space anyways (e.g., copying the matchState contents in from a CDict).
type compResetPolicy bool

const (
	crp_makeClean  compResetPolicy = false
	crp_leaveDirty compResetPolicy = true
)

// indexResetPolicy is ZSTD_indexResetPolicy_e. It controls, for this matchState
// reset, whether indexing can continue where it left off (irp_continue), or
// whether it needs to be restarted from zero (irp_reset).
type indexResetPolicy bool

const (
	irp_continue indexResetPolicy = false
	irp_reset    indexResetPolicy = true
)

// resetTarget is ZSTD_resetTarget_e.
type resetTarget bool

const (
	resetTarget_CDict resetTarget = false
	resetTarget_CCtx  resetTarget = true
)

// bitmix mixes bits in a 64 bits in a value, based on XXH3_rrmxmx
func bitmix(val, len uint64) uint64 {
	val ^= rotateRight_U64(val, 49) ^ rotateRight_U64(val, 24)
	val *= 0x9FB21C651E98DF25
	val ^= (val >> 35) + len
	val *= 0x9FB21C651E98DF25
	return val ^ (val >> 28)
}

// advanceHashSalt mixes in the hashSalt and hashSaltEntropy to create a new hashSalt
func advanceHashSalt(ms *matchState) {
	ms.hashSalt = bitmix(ms.hashSalt, 8) ^ bitmix(uint64(ms.hashSaltEntropy), 4)
}

// matchStateTableSizes returns the sizes of the three tables of a match state,
// and hashLog3.
func matchStateTableSizes(cParams *compressionParameters, useRowMatchFinder paramSwitch, dedicatedDictSearch bool, forWho resetTarget) (hSize, chainSize, h3Size int, hashLog3 uint32) {
	// disable chain table allocation for fast or row-based strategies
	if allocateChainTable(cParams.strategy, useRowMatchFinder, dedicatedDictSearch && forWho == resetTarget_CDict) {
		chainSize = 1 << cParams.chainLog
	}
	hSize = 1 << cParams.hashLog
	if forWho == resetTarget_CCtx && cParams.minMatch == 3 {
		hashLog3 = min(HASHLOG3_MAX, cParams.windowLog)
		h3Size = 1 << hashLog3
	}
	return hSize, chainSize, h3Size, hashLog3
}

func reset_matchState(ms *matchState, ws *cwksp, cParams *compressionParameters, useRowMatchFinder paramSwitch, crp compResetPolicy, forceResetIndex indexResetPolicy, forWho resetTarget) {
	hSize, chainSize, h3Size, hashLog3 := matchStateTableSizes(cParams, useRowMatchFinder, ms.dedicatedDictSearch, forWho)

	if forceResetIndex == irp_reset {
		ms.window.init()
		ws.mark_tables_dirty()
		if ws.tablesAreNew {
			// orochi: C clears them, as malloc does not.
			ws.tableValidEnd = len(ws.tables)
			ws.tablesAreNew = false
		}
	}

	ms.hashLog3 = hashLog3
	ms.lazySkipping = false

	invalidateMatchState(ms)

	ws.clear_tables()

	// table Space
	ms.hashTable = ws.reserve_table(hSize)
	ms.chainTable = ws.reserve_table(chainSize)
	ms.hashTable3 = ws.reserve_table(h3Size)

	if crp != crp_leaveDirty {
		// reset tables only
		ws.clean_tables()
	}

	ms.tagTable = nil
	if rowMatchFinderUsed(cParams.strategy, useRowMatchFinder) {
		// Row match finder needs an additional table of hashes ("tags")
		tagTableSize := hSize
		// We want to generate a new salt in case we reset a Cctx, but we always want to use
		// 0 when we reset a Cdict
		if cap(ws.tagTable) < tagTableSize {
			ws.tagTable = bigarray.Make[uint8](tagTableSize)
		}
		ms.tagTable = ws.tagTable[:tagTableSize]
		if forWho == resetTarget_CCtx {
			advanceHashSalt(ms)
		} else {
			// When we are not salting we want to always memset the memory
			clear(ms.tagTable)
			ms.hashSalt = 0
		}
		// Switch to 32-entry rows if searchLog is 5 (or more)
		rowLog := min(max(4, cParams.searchLog), 6)
		ms.rowHashLog = cParams.hashLog - rowLog
	}

	// opt parser space
	if forWho == resetTarget_CCtx && cParams.strategy >= btopt {
		if ws.opt == nil {
			ws.opt = new(optTables)
		}
		ms.opt.optTables = ws.opt
	}

	ms.cParams = *cParams
}

// indexTooCloseToMax is a
// minor optimization : prefer memset() rather than reduceIndex()
// which is measurably slow in some circumstances (reported for Visual Studio).
// Works when re-using a context for a lot of smallish inputs :
// if all inputs are smaller than INDEXOVERFLOW_MARGIN,
// memset() will be triggered before reduceIndex().
func indexTooCloseToMax(w *window) bool {
	const INDEXOVERFLOW_MARGIN = 16 * MB
	return w.end() > 3500*MB-INDEXOVERFLOW_MARGIN
}

// dictTooBig is ZSTD_dictTooBig.
// When dictionaries are larger than CHUNKSIZE_MAX they can't be loaded in
// one go generically. So we ensure that in that case we reset the tables to zero,
// so that we can load as much of the dictionary as possible.
func dictTooBig(loadedDictSize int) bool { return loadedDictSize > CHUNKSIZE_MAX }

// resetCCtx_internal gets the context ready for a frame. loadedDictSize is the
// size of the dictionary to be loaded into the context, if any. If no dictionary
// is used, or the dictionary is being attached / copied, then pass 0.
// note : params are assumed fully validated at this stage.
func (zc *CCtx) resetCCtx_internal(requested *cctxParams, pledgedSrcSize uint64, loadedDictSize int, crp compResetPolicy, zbuff bufferedPolicy) ErrorCode {
	zc.isFirstBlock = true

	// Set applied params early so we can modify them for LDM,
	// and point params at the applied params.
	zc.appliedParams = *requested
	params := &zc.appliedParams

	if params.ldmParams.enableLdm == ps_enable {
		// Adjust long distance matching parameters
		ldm_adjustParameters(&params.ldmParams, &params.cParams)
	}

	windowSize := int(max(1, min(uint64(1)<<params.cParams.windowLog, pledgedSrcSize)))
	blockSize := min(params.maxBlockSize, windowSize)
	nbSeqMax := maxNbSeq(blockSize, params.cParams.minMatch)
	buffOutSize := 0
	if zbuff == zb_buffered && params.outBufferMode == bm_buffered {
		buffOutSize = CompressBound(blockSize) + 1
	}
	buffInSize := 0
	if zbuff == zb_buffered && params.inBufferMode == bm_buffered {
		buffInSize = windowSize + blockSize
	}
	maxNbLdmSeq := ldm_getMaxNbSeq(params.ldmParams, blockSize)

	hSize, chainSize, h3Size, _ := matchStateTableSizes(&params.cParams, params.useRowMatchFinder, false, resetTarget_CCtx)
	neededSpace := hSize + chainSize + h3Size
	if zc.cctxWork == nil {
		zc.cctxWork = cctxWorks.get(neededSpace)
	}
	ws := &zc.workspace
	ms := &zc.blockState.matchState
	tagSpace, ldmSpace := 0, 0
	if rowMatchFinderUsed(params.cParams.strategy, params.useRowMatchFinder) {
		tagSpace = hSize
	}
	if params.ldmParams.enableLdm == ps_enable {
		ldmSpace = 1 << params.ldmParams.hashLog
	}
	if bigarray.Refused(ws.largeGrowth(neededSpace, tagSpace, buffInSize, buffOutSize, ldmSpace)) {
		return Error_memory_allocation
	}
	needsIndexReset := irp_continue
	if indexTooCloseToMax(&ms.window) || dictTooBig(loadedDictSize) || !zc.initialized {
		needsIndexReset = irp_reset
	}

	// Check if workspace is large enough, alloc a new one if needed
	if len(ws.tables) > WORKSPACETOOLARGE_FACTOR*neededSpace {
		ws.oversizedRuns++
	} else {
		ws.oversizedRuns = 0
	}
	if len(ws.tables) < neededSpace || ws.oversizedRuns > WORKSPACETOOLARGE_MAXDURATION {
		needsIndexReset = irp_reset
		ws.newTables(neededSpace)
		ws.tagTable = nil
		ws.oversizedRuns = 0
	}
	if ws.cBlockStates == nil {
		ws.cBlockStates = new([2]compressedBlockState)
		ws.tmpWorkspace = new(tmpWorkspace)
	}
	if zc.blockState.prevCBlock == nil {
		zc.blockState.prevCBlock = &ws.cBlockStates[0]
		zc.blockState.nextCBlock = &ws.cBlockStates[1]
	}
	zc.tmpWorkspace = ws.tmpWorkspace

	// init params
	ms.cParams = params.cParams
	zc.pledgedSrcSizePlusOne = pledgedSrcSize + 1
	zc.consumedSrcSize = 0
	zc.producedCSize = 0
	if pledgedSrcSize == CONTENTSIZE_UNKNOWN {
		params.fParams.contentSizeFlag = false
	}
	zc.blockSizeMax = blockSize

	XXH64_reset(&zc.xxhState, 0)
	zc.stage = cs_init
	zc.dictID = 0
	zc.dictContentSize = 0

	reset_compressedBlockState(zc.blockState.prevCBlock)

	reset_matchState(ms, ws, &params.cParams, params.useRowMatchFinder, crp, needsIndexReset, resetTarget_CCtx)

	if cap(ws.sequences) < nbSeqMax {
		ws.sequences = make([]seqDef, nbSeqMax)
	}
	zc.seqStore.sequencesStart = ws.sequences[:nbSeqMax]

	// ldm hash table
	if params.ldmParams.enableLdm == ps_enable {
		ldmHSize := 1 << params.ldmParams.hashLog
		if cap(ws.ldmHashTable) < ldmHSize {
			ws.ldmHashTable = bigarray.Make[ldmEntry](ldmHSize)
		} else {
			clear(ws.ldmHashTable[:ldmHSize])
		}
		zc.ldmState.hashTable = ws.ldmHashTable[:ldmHSize]
		if cap(ws.ldmSequences) < maxNbLdmSeq {
			ws.ldmSequences = make([]rawSeq, maxNbLdmSeq)
		}
		zc.ldmSequences = ws.ldmSequences[:maxNbLdmSeq]

		zc.ldmState.window.init()
		zc.ldmState.loadedDictEnd = 0

		// ldm bucketOffsets table
		numBuckets := 1 << (params.ldmParams.hashLog - params.ldmParams.bucketSizeLog)
		if cap(ws.ldmBuckets) < numBuckets {
			ws.ldmBuckets = make([]uint8, numBuckets)
		} else {
			clear(ws.ldmBuckets[:numBuckets])
		}
		zc.ldmState.bucketOffsets = ws.ldmBuckets[:numBuckets]
	}

	// buffers

	// storeSeq copies 16 bytes into the literals buffer,
	// so we have to oversize the buffer by WILDCOPY_OVERLENGTH bytes.
	ws.literals = resizeBytes(ws.literals, blockSize+WILDCOPY_OVERLENGTH)
	zc.seqStore.litStart = ws.literals
	zc.seqStore.maxNbLit = blockSize

	zc.bufferedPolicy = zbuff
	ws.inBuff = resizeBytes(ws.inBuff, buffInSize)
	zc.inBuff = ws.inBuff
	ws.outBuff = resizeBytes(ws.outBuff, buffOutSize)
	zc.outBuff = ws.outBuff

	// sequences storage
	zc.referenceExternalSequences(nil)
	zc.seqStore.maxNbSeq = nbSeqMax
	if cap(ws.codes) < 3*nbSeqMax {
		ws.codes = make([]uint8, 3*nbSeqMax)
	}
	zc.seqStore.llCode = ws.codes[0*nbSeqMax : 1*nbSeqMax]
	zc.seqStore.mlCode = ws.codes[1*nbSeqMax : 2*nbSeqMax]
	zc.seqStore.ofCode = ws.codes[2*nbSeqMax : 3*nbSeqMax]

	zc.initialized = true
	return 0
}

// invalidateRepCodes ensures next compression will not use repcodes from
// previous block.
// Note : only works with regular variant;
// do not use with extDict variant !
func (cctx *CCtx) invalidateRepCodes() { cctx.blockState.prevCBlock.rep = [REP_NUM]uint32{} }

// These are the approximate sizes for each strategy past which copying the
// dictionary tables into the working context is faster than using them
// in-place.
var attachDictSizeCutoffs = [STRATEGY_MAX + 1]uint64{
	8 * KB,  // unused
	8 * KB,  // fast
	16 * KB, // dfast
	32 * KB, // greedy
	32 * KB, // lazy
	32 * KB, // lazy2
	32 * KB, // btlazy2
	32 * KB, // btopt
	8 * KB,  // btultra
	8 * KB,  // btultra2
}

func shouldAttachDict(cdict *CDict, params *cctxParams, pledgedSrcSize uint64) bool {
	cutoff := attachDictSizeCutoffs[cdict.matchState.cParams.strategy]
	return cdict.matchState.dedicatedDictSearch ||
		(pledgedSrcSize <= cutoff ||
			pledgedSrcSize == CONTENTSIZE_UNKNOWN ||
			params.attachDictPref == dictForceAttach) &&
			params.attachDictPref != dictForceCopy &&
			!params.forceWindow // dictMatchState isn't correctly handled in enforceMaxDist
}

// checkDictionaryRepCodes checks against the addressable content, which may be
// smaller than the full dictionary when only a suffix is loaded.
func checkDictionaryRepCodes(rep *[REP_NUM]uint32, dictContentSize int) ErrorCode {
	for _, r := range rep {
		if r == 0 || int(r) > dictContentSize {
			return Error_dictionary_corrupted
		}
	}
	return 0
}

func (cctx *CCtx) resetCCtx_byAttachingCDict(cdict *CDict, params cctxParams, pledgedSrcSize uint64, zbuff bufferedPolicy) ErrorCode {
	adjusted_cdict_cParams := cdict.matchState.cParams
	windowLog := params.cParams.windowLog
	// Resize working context table params for input only, since the dict
	// has its own tables.
	// pledgedSrcSize == 0 means 0!
	if cdict.matchState.dedicatedDictSearch {
		dedicatedDictSearch_revertCParams(&adjusted_cdict_cParams)
	}
	params.cParams = adjustCParams_internal(adjusted_cdict_cParams, pledgedSrcSize, uint64(len(cdict.dictContent)), cpm_attachDict, params.useRowMatchFinder)
	params.cParams.windowLog = windowLog
	params.useRowMatchFinder = cdict.useRowMatchFinder // cdict overrides
	if err := cctx.resetCCtx_internal(&params, pledgedSrcSize, 0, crp_makeClean, zbuff); err != 0 {
		return err
	}

	ms := &cctx.blockState.matchState
	cdictEnd := cdict.matchState.window.end()
	cdictLen := cdictEnd - cdict.matchState.window.dictLimit
	if cdictLen != 0 { // don't even attach dictionaries with no contents
		// Enforce the dictMatchState block compressors' repcode bounds
		// before allowing them to search this dictionary.
		if err := checkDictionaryRepCodes(&cdict.cBlockState.rep, int(cdictLen)); err != 0 {
			return err
		}
		ms.dictMatchState = &cdict.matchState

		// prep working match state so dict matches never have negative indices
		// when they are translated to the working context's index space.
		if ms.window.dictLimit < cdictEnd {
			// nextSrc = base + cdictEnd
			ms.window.forget()
			ms.window.base = int(cdictEnd)
			ms.window.clear()
		}
		// loadedDictEnd is expressed within the referential of the active context
		ms.loadedDictEnd = ms.window.dictLimit
	}

	cctx.dictID = cdict.dictID
	cctx.dictContentSize = len(cdict.dictContent)

	// copy block state
	*cctx.blockState.prevCBlock = cdict.cBlockState
	return 0
}

func copyCDictTableIntoCCtx(dst, src []uint32, cParams *compressionParameters) {
	if cDictIndicesAreTagged(cParams) {
		// Remove tags from the CDict table if they are present.
		// See docs on "short cache" in compress_internal.go for context.
		dst = dst[:len(src)]
		for i, taggedIndex := range src {
			dst[i] = taggedIndex >> SHORT_CACHE_TAG_BITS
		}
	} else {
		copy(dst, src)
	}
}

func (cctx *CCtx) resetCCtx_byCopyingCDict(cdict *CDict, params cctxParams, pledgedSrcSize uint64, zbuff bufferedPolicy) ErrorCode {
	cdict_cParams := &cdict.matchState.cParams
	windowLog := params.cParams.windowLog
	// Copy only compression parameters related to tables.
	params.cParams = *cdict_cParams
	params.cParams.windowLog = windowLog
	params.useRowMatchFinder = cdict.useRowMatchFinder
	if err := cctx.resetCCtx_internal(&params, pledgedSrcSize, 0, crp_leaveDirty, zbuff); err != 0 {
		return err
	}

	ms := &cctx.blockState.matchState
	cctx.workspace.mark_tables_dirty()

	// copy tables
	copyCDictTableIntoCCtx(ms.hashTable, cdict.matchState.hashTable, cdict_cParams)
	// Do not copy cdict's chainTable if cctx has parameters such that it would not use chainTable
	if allocateChainTable(cctx.appliedParams.cParams.strategy, cctx.appliedParams.useRowMatchFinder, false) {
		copyCDictTableIntoCCtx(ms.chainTable, cdict.matchState.chainTable, cdict_cParams)
	}
	// copy tag table
	if rowMatchFinderUsed(cdict_cParams.strategy, cdict.useRowMatchFinder) {
		copy(ms.tagTable, cdict.matchState.tagTable)
		ms.hashSalt = cdict.matchState.hashSalt
	}

	// Zero the hashTable3, since the cdict never fills it
	clear(ms.hashTable3)

	cctx.workspace.mark_tables_clean()

	// copy dictionary offsets
	ms.window = cdict.matchState.window
	ms.nextToUpdate = cdict.matchState.nextToUpdate
	ms.loadedDictEnd = cdict.matchState.loadedDictEnd

	cctx.dictID = cdict.dictID
	cctx.dictContentSize = len(cdict.dictContent)

	// copy block state
	*cctx.blockState.prevCBlock = cdict.cBlockState
	return 0
}

// resetCCtx_usingCDict: We have a choice between copying the dictionary context
// into the working context, or referencing the dictionary context from the
// working context in-place. We decide here which strategy to use.
func (cctx *CCtx) resetCCtx_usingCDict(cdict *CDict, params *cctxParams, pledgedSrcSize uint64, zbuff bufferedPolicy) ErrorCode {
	if shouldAttachDict(cdict, params, pledgedSrcSize) {
		return cctx.resetCCtx_byAttachingCDict(cdict, *params, pledgedSrcSize, zbuff)
	}
	return cctx.resetCCtx_byCopyingCDict(cdict, *params, pledgedSrcSize, zbuff)
}

// reduceTable reduces table indexes by reducerValue, or squashes to zero.
func reduceTable(table []uint32, reducerValue uint32) {
	// Protect special index values < WINDOW_START_INDEX.
	reducerThreshold := reducerValue + WINDOW_START_INDEX
	for i, v := range table {
		if v < reducerThreshold {
			table[i] = 0
		} else {
			table[i] = v - reducerValue
		}
	}
}

// reduceTable_btlazy2 preserves "unsorted mark" for btlazy2 strategy.
func reduceTable_btlazy2(table []uint32, reducerValue uint32) {
	reducerThreshold := reducerValue + WINDOW_START_INDEX
	for i, v := range table {
		if v == DUBT_UNSORTED_MARK {
			continue
		}
		if v < reducerThreshold {
			table[i] = 0
		} else {
			table[i] = v - reducerValue
		}
	}
}

// reduceIndex rescales all indexes to avoid future overflow (indexes are U32)
func reduceIndex(ms *matchState, params *cctxParams, reducerValue uint32) {
	reduceTable(ms.hashTable[:1<<params.cParams.hashLog], reducerValue)

	if allocateChainTable(params.cParams.strategy, params.useRowMatchFinder, ms.dedicatedDictSearch) {
		chainTable := ms.chainTable[:1<<params.cParams.chainLog]
		if params.cParams.strategy == btlazy2 {
			reduceTable_btlazy2(chainTable, reducerValue)
		} else {
			reduceTable(chainTable, reducerValue)
		}
	}

	if ms.hashLog3 != 0 {
		reduceTable(ms.hashTable3[:1<<ms.hashLog3], reducerValue)
	}
}

// ---- Block entropic compression ----

// See doc/zstd_compression_format.md for detailed format description

func seqToCodes(ss *seqStore) {
	sequences := ss.sequencesStart[:ss.nbSeq]
	llCodeTable := ss.llCode[:len(sequences)]
	ofCodeTable := ss.ofCode[:len(sequences)]
	mlCodeTable := ss.mlCode[:len(sequences)]
	for u := range sequences {
		seq := &sequences[u]
		llCodeTable[u] = uint8(llCode(uint32(seq.litLength)))
		ofCodeTable[u] = uint8(highbit32(seq.offBase))
		mlCodeTable[u] = uint8(mlCode(uint32(seq.mlBase)))
	}
	if ss.longLengthType == llt_literalLength {
		llCodeTable[ss.longLengthPos] = MaxLL
	}
	if ss.longLengthType == llt_matchLength {
		mlCodeTable[ss.longLengthPos] = MaxML
	}
}

// blockSplitterEnabled returns if block splitting param is being used
// If used, compression will do best effort to split a block in order to improve compression ratio.
// At the time this function is called, the parameter must be finalized.
func blockSplitterEnabled(params *cctxParams) bool { return params.postBlockSplitter == ps_enable }

// symbolEncodingTypeStats is ZSTD_symbolEncodingTypeStats_t: finalized symbol
// encoding types and size of the sequences statistics.
type symbolEncodingTypeStats struct {
	LLtype        symbolEncodingType
	Offtype       symbolEncodingType
	MLtype        symbolEncodingType
	size          int
	lastCountSize int // Accounts for bug in 1.3.4. More detail in entropyCompressSeqStore_internal
}

// buildSequencesStatistics modifies nextEntropy to have the appropriate values
// as a side effect. nbSeq must be greater than 0.
func buildSequencesStatistics(ss *seqStore, prevEntropy, nextEntropy *fseCTables, dst []byte, strategy Strategy, wksp *tmpWorkspace) (stats symbolEncodingTypeStats, err ErrorCode) {
	nbSeq := ss.nbSeq
	op := 0

	// convert length/distances into codes
	seqToCodes(ss)

	// build CTable for Literal Lengths
	{
		count := wksp.count[:MaxLL+1]
		codeTable := ss.llCode[:nbSeq]
		mostFrequent, maxSymbol, _ := HIST_countFast_wksp(count, codeTable, &wksp.huf.hist_wksp) // can't fail
		nextEntropy.litlength_repeatMode = prevEntropy.litlength_repeatMode
		stats.LLtype = selectEncodingType(&nextEntropy.litlength_repeatMode, count, maxSymbol, int(mostFrequent), nbSeq, LLFSELog, &prevEntropy.litlengthCTable, LL_defaultNorm[:], LL_defaultNormLog, defaultAllowed, strategy)
		countSize, err := buildCTable(dst[op:], &nextEntropy.litlengthCTable, LLFSELog, stats.LLtype, count, maxSymbol, codeTable, LL_defaultNorm[:], LL_defaultNormLog, MaxLL, &prevEntropy.litlengthCTable)
		if err != 0 {
			return stats, err
		}
		if stats.LLtype == set_compressed {
			stats.lastCountSize = countSize
		}
		op += countSize
	}
	// build CTable for Offsets
	{
		count := wksp.count[:MaxOff+1]
		codeTable := ss.ofCode[:nbSeq]
		mostFrequent, maxSymbol, _ := HIST_countFast_wksp(count, codeTable, &wksp.huf.hist_wksp) // can't fail
		// We can only use the basic table if max <= DefaultMaxOff, otherwise the offsets are too large
		defaultPolicy := defaultPolicy(maxSymbol <= DefaultMaxOff)
		nextEntropy.offcode_repeatMode = prevEntropy.offcode_repeatMode
		stats.Offtype = selectEncodingType(&nextEntropy.offcode_repeatMode, count, maxSymbol, int(mostFrequent), nbSeq, OffFSELog, &prevEntropy.offcodeCTable, OF_defaultNorm[:], OF_defaultNormLog, defaultPolicy, strategy)
		countSize, err := buildCTable(dst[op:], &nextEntropy.offcodeCTable, OffFSELog, stats.Offtype, count, maxSymbol, codeTable, OF_defaultNorm[:], OF_defaultNormLog, DefaultMaxOff, &prevEntropy.offcodeCTable)
		if err != 0 {
			return stats, err
		}
		if stats.Offtype == set_compressed {
			stats.lastCountSize = countSize
		}
		op += countSize
	}
	// build CTable for MatchLengths
	{
		count := wksp.count[:MaxML+1]
		codeTable := ss.mlCode[:nbSeq]
		mostFrequent, maxSymbol, _ := HIST_countFast_wksp(count, codeTable, &wksp.huf.hist_wksp) // can't fail
		nextEntropy.matchlength_repeatMode = prevEntropy.matchlength_repeatMode
		stats.MLtype = selectEncodingType(&nextEntropy.matchlength_repeatMode, count, maxSymbol, int(mostFrequent), nbSeq, MLFSELog, &prevEntropy.matchlengthCTable, ML_defaultNorm[:], ML_defaultNormLog, defaultAllowed, strategy)
		countSize, err := buildCTable(dst[op:], &nextEntropy.matchlengthCTable, MLFSELog, stats.MLtype, count, maxSymbol, codeTable, ML_defaultNorm[:], ML_defaultNormLog, MaxML, &prevEntropy.matchlengthCTable)
		if err != 0 {
			return stats, err
		}
		if stats.MLtype == set_compressed {
			stats.lastCountSize = countSize
		}
		op += countSize
	}
	stats.size = op
	return stats, 0
}

const SUSPECT_UNCOMPRESSIBLE_LITERAL_RATIO = 20

// entropyCompressSeqStore_internal compresses both literals and sequences.
// Returns compressed size of block, or a zstd error.
func entropyCompressSeqStore_internal(dst, literals []byte, ss *seqStore, prevEntropy, nextEntropy *entropyCTables, params *cctxParams, wksp *tmpWorkspace) (int, ErrorCode) {
	strategy := params.cParams.strategy
	nbSeq := ss.nbSeq

	// Compress literals
	// Base suspicion of uncompressibility on ratio of literals to sequences
	suspectUncompressible := nbSeq == 0 || len(literals)/nbSeq >= SUSPECT_UNCOMPRESSIBLE_LITERAL_RATIO
	op, err := compressLiterals(dst, literals, &wksp.huf, &prevEntropy.huf, &nextEntropy.huf, strategy, literalsCompressionIsDisabled(params), suspectUncompressible)
	if err != 0 {
		return 0, err // compressLiterals failed
	}

	// Sequences Header
	if len(dst)-op < 3 /*max nbSeq Size*/ +1 /*seqHead*/ {
		return 0, Error_dstSize_tooSmall // Can't fit seq hdr in output buf!
	}
	op += writeNbSeq(dst[op:], nbSeq)
	if nbSeq == 0 {
		// Copy the old tables over as if we repeated them
		nextEntropy.fse = prevEntropy.fse
		return op, 0
	}
	seqHead := op
	op++
	// build stats for sequences
	stats, err := buildSequencesStatistics(ss, &prevEntropy.fse, &nextEntropy.fse, dst[op:], strategy, wksp)
	if err != 0 {
		return 0, err // buildSequencesStatistics failed!
	}
	dst[seqHead] = byte(stats.LLtype)<<6 + byte(stats.Offtype)<<4 + byte(stats.MLtype)<<2
	op += stats.size

	bitstreamSize, err := encodeSequences(dst[op:],
		&nextEntropy.fse.matchlengthCTable, ss.mlCode,
		&nextEntropy.fse.offcodeCTable, ss.ofCode,
		&nextEntropy.fse.litlengthCTable, ss.llCode,
		ss.sequencesStart[:nbSeq])
	if err != 0 {
		return 0, err // encodeSequences failed
	}
	op += bitstreamSize
	// zstd versions <= 1.3.4 mistakenly report corruption when
	// FSE_readNCount() receives a buffer < 4 bytes.
	// Fixed by https://github.com/facebook/zstd/pull/1146.
	// This can happen when the last set_compressed table present is 2
	// bytes and the bitstream is only one byte.
	// In this exceedingly rare case, we will simply emit an uncompressed
	// block, since it isn't worth optimizing.
	if stats.lastCountSize != 0 && stats.lastCountSize+bitstreamSize < 4 {
		return 0, 0
	}
	return op, 0
}

// writeNbSeq writes the number of sequences at the start of dst, which has 3
// bytes at least, and returns the size of the field.
func writeNbSeq(dst []byte, nbSeq int) int {
	switch {
	case nbSeq < 128:
		dst[0] = byte(nbSeq)
		return 1
	case nbSeq < LONGNBSEQ:
		dst[0] = byte(nbSeq>>8 + 0x80)
		dst[1] = byte(nbSeq)
		return 2
	default:
		dst[0] = 0xFF
		writeLE16(dst, 1, uint16(nbSeq-LONGNBSEQ))
		return 3
	}
}

// entropyCompressSeqStore returns the size of the compressed block, or 0 if the
// block, which has blockSize bytes, is not compressible.
func entropyCompressSeqStore(ss *seqStore, prevEntropy, nextEntropy *entropyCTables, params *cctxParams, dst []byte, blockSize int, wksp *tmpWorkspace) (int, ErrorCode) {
	cSize, err := entropyCompressSeqStore_internal(dst, ss.litStart[:ss.litLen], ss, prevEntropy, nextEntropy, params, wksp)
	// When srcSize <= dstCapacity, there is enough space to write a raw uncompressed block.
	// Since we ran out of space, block must be not compressible, so fall back to raw uncompressed block.
	if err == Error_dstSize_tooSmall && blockSize <= len(dst) {
		return 0, 0 // block not compressed
	}
	if err != 0 {
		return 0, err // entropyCompressSeqStore_internal failed
	}
	if cSize == 0 {
		return 0, 0
	}

	// Check compressibility
	maxCSize := blockSize - minGain(blockSize, params.cParams.strategy)
	if cSize >= maxCSize {
		return 0, 0 // block not compressed
	}
	// libzstd decoder before  > v1.5.4 is not compatible with compressed blocks of size BLOCKSIZE_MAX exactly.
	// This restriction is indirectly already fulfilled by respecting minGain condition above.
	return cSize, 0
}

var blockCompressors = [4][STRATEGY_MAX + 1]blockCompressor{
	{
		compressBlock_fast, // default for 0
		compressBlock_fast,
		compressBlock_doubleFast,
		compressBlock_greedy,
		compressBlock_lazy,
		compressBlock_lazy2,
		compressBlock_btlazy2,
		compressBlock_btopt,
		compressBlock_btultra,
		compressBlock_btultra2,
	},
	{
		compressBlock_fast_extDict, // default for 0
		compressBlock_fast_extDict,
		compressBlock_doubleFast_extDict,
		compressBlock_greedy_extDict,
		compressBlock_lazy_extDict,
		compressBlock_lazy2_extDict,
		compressBlock_btlazy2_extDict,
		compressBlock_btopt_extDict,
		compressBlock_btultra_extDict,
		compressBlock_btultra_extDict,
	},
	{
		compressBlock_fast_dictMatchState, // default for 0
		compressBlock_fast_dictMatchState,
		compressBlock_doubleFast_dictMatchState,
		compressBlock_greedy_dictMatchState,
		compressBlock_lazy_dictMatchState,
		compressBlock_lazy2_dictMatchState,
		compressBlock_btlazy2_dictMatchState,
		compressBlock_btopt_dictMatchState,
		compressBlock_btultra_dictMatchState,
		compressBlock_btultra_dictMatchState,
	},
	{
		nil, // default for 0
		nil,
		nil,
		compressBlock_greedy_dedicatedDictSearch,
		compressBlock_lazy_dedicatedDictSearch,
		compressBlock_lazy2_dedicatedDictSearch,
		nil,
		nil,
		nil,
		nil,
	},
}

var rowBasedBlockCompressors = [4][3]blockCompressor{
	{
		compressBlock_greedy_row,
		compressBlock_lazy_row,
		compressBlock_lazy2_row,
	},
	{
		compressBlock_greedy_extDict_row,
		compressBlock_lazy_extDict_row,
		compressBlock_lazy2_extDict_row,
	},
	{
		compressBlock_greedy_dictMatchState_row,
		compressBlock_lazy_dictMatchState_row,
		compressBlock_lazy2_dictMatchState_row,
	},
	{
		compressBlock_greedy_dedicatedDictSearch_row,
		compressBlock_lazy_dedicatedDictSearch_row,
		compressBlock_lazy2_dedicatedDictSearch_row,
	},
}

// selectBlockCompressor is also used by long distance matcher.
// assumption : strat is a valid strategy
func selectBlockCompressor(strat Strategy, useRowMatchFinder paramSwitch, mode dictMode) blockCompressor {
	if rowMatchFinderUsed(strat, useRowMatchFinder) {
		return rowBasedBlockCompressors[mode][strat-greedy]
	}
	return blockCompressors[mode][strat]
}

func (ss *seqStore) storeLastLiterals(lastLiterals []byte) {
	copy(ss.litStart[ss.litLen:], lastLiterals)
	ss.litLen += len(lastLiterals)
}

func resetSeqStore(ss *seqStore) {
	ss.litLen = 0
	ss.nbSeq = 0
	ss.longLengthType = llt_none
}

// buildSeqStore finds the sequences of the block of srcSize bytes at the
// position src of the window. It returns false if the block should not be
// compressed (ZSTDbss_noCompress).
func (zc *CCtx) buildSeqStore(src, srcSize int) (bool, ErrorCode) {
	ms := &zc.blockState.matchState
	if srcSize < MIN_CBLOCK_SIZE+blockHeaderSize+1+1 {
		if zc.appliedParams.cParams.strategy >= btopt {
			ldm_skipRawSeqStoreBytes(&zc.externSeqStore, srcSize)
		} else {
			ldm_skipSequences(&zc.externSeqStore, srcSize, zc.appliedParams.cParams.minMatch)
		}
		return false, 0 // don't even attempt compression below a certain srcSize
	}
	resetSeqStore(&zc.seqStore)
	// required for optimal parser to read stats from dictionary
	ms.opt.symbolCosts = &zc.blockState.prevCBlock.entropy
	// tell the optimal parser how we expect to compress literals
	ms.opt.literalCompressionMode = zc.appliedParams.literalCompressionMode

	// limited update after a very long match
	curr := uint32(src + ms.window.base)
	if curr > ms.nextToUpdate+384 {
		ms.nextToUpdate = curr - min(192, curr-ms.nextToUpdate-384)
	}

	// select and store sequences
	dictMode := ms.dictMode()
	rep := &zc.blockState.nextCBlock.rep
	*rep = zc.blockState.prevCBlock.rep
	var lastLLSize int
	if zc.externSeqStore.pos < zc.externSeqStore.size {
		// Updates ldmSeqStore.pos
		lastLLSize = ldm_blockCompress(&zc.externSeqStore, ms, &zc.seqStore, rep, zc.appliedParams.useRowMatchFinder, src, srcSize)
	} else if zc.appliedParams.ldmParams.enableLdm == ps_enable {
		ldmSeqStore := rawSeqStore{seq: zc.ldmSequences}
		// Updates ldmSeqStore.size
		// The two windows end at the same byte.
		ldmSrc := src - len(ms.window.prefix) + len(zc.ldmState.window.prefix)
		if err := ldm_generateSequences(&zc.ldmState, &ldmSeqStore, &zc.appliedParams.ldmParams, ldmSrc, srcSize); err != 0 {
			return false, err
		}
		// Updates ldmSeqStore.pos
		lastLLSize = ldm_blockCompress(&ldmSeqStore, ms, &zc.seqStore, rep, zc.appliedParams.useRowMatchFinder, src, srcSize)
	} else { // not long range mode
		blockCompressor := selectBlockCompressor(zc.appliedParams.cParams.strategy, zc.appliedParams.useRowMatchFinder, dictMode)
		ms.ldmSeqStore = nil
		lastLLSize = blockCompressor(ms, &zc.seqStore, rep, src, srcSize)
	}
	zc.seqStore.storeLastLiterals(ms.window.prefix[src+srcSize-lastLLSize : src+srcSize])
	return true, 0
}

// isRLE tells if the bytes of src, which is not empty, are all the same.
func isRLE(src []byte) bool {
	return len(src) == 1 || count(src, 1, src, 0, len(src)) == len(src)-1
}

// maybeRLE returns true if the given block may be RLE.
// This is just a heuristic based on the compressibility.
// It may return both false positives and false negatives.
func maybeRLE(ss *seqStore) bool { return ss.nbSeq < 4 && ss.litLen < 10 }

func (bs *blockState) confirmRepcodesAndEntropyTables() {
	bs.prevCBlock, bs.nextCBlock = bs.nextCBlock, bs.prevCBlock
}

// writeBlockHeader writes the block header.
func writeBlockHeader(op []byte, cSize, blockSize int, lastBlock bool) {
	if cSize == 1 {
		writeLE24(op, 0, bool2u32(lastBlock)+uint32(bt_rle)<<1+uint32(blockSize<<3))
	} else {
		writeLE24(op, 0, bool2u32(lastBlock)+uint32(bt_compressed)<<1+uint32(cSize<<3))
	}
}

// buildBlockEntropyStats_literals builds entropy for the literals.
// Stores literals block type (raw, rle, compressed, repeat) and
// huffman description table to hufMetadata.
// Returns the size of huffman description table, or an error code.
func buildBlockEntropyStats_literals(src []byte, prevHuf, nextHuf *hufCTables, hufMetadata *hufCTablesMetadata, literalsCompressionIsDisabled bool, wksp *HUF_compress_tables, hufFlags uint32) (int, ErrorCode) {
	const COMPRESS_LITERALS_SIZE_MIN = 63 // heuristic
	huffLog := uint32(LitHufLog)
	repeat := prevHuf.repeatMode

	// Prepare nextEntropy assuming reusing the existing table
	*nextHuf = *prevHuf

	if literalsCompressionIsDisabled {
		hufMetadata.hType = set_basic
		return 0, 0
	}

	// small ? don't even attempt compression (speed opt)
	minLitSize := COMPRESS_LITERALS_SIZE_MIN
	if prevHuf.repeatMode == HUF_repeat_valid {
		minLitSize = 6
	}
	if len(src) <= minLitSize {
		hufMetadata.hType = set_basic
		return 0, 0
	}

	// Scan input and build symbol stats
	count := wksp.count[:]
	largest, maxSymbolValue, err := HIST_count_wksp(count, src, &wksp.hist_wksp)
	if err != 0 {
		return 0, err
	}
	if int(largest) == len(src) {
		// only one literal symbol
		hufMetadata.hType = set_rle
		return 0, 0
	}
	if int(largest) <= len(src)>>7+4 {
		// heuristic: likely not compressible
		hufMetadata.hType = set_basic
		return 0, 0
	}

	// Validate the previous Huffman table
	if repeat == HUF_repeat_check && !HUF_validateCTable(&prevHuf.CTable, count, maxSymbolValue) {
		repeat = HUF_repeat_none
	}

	// Build Huffman Tree
	nextHuf.CTable = HUF_CTable{}
	huffLog = HUF_optimalTableLog(huffLog, len(src), maxSymbolValue, wksp, &nextHuf.CTable, count, hufFlags)
	maxBits, err := HUF_buildCTable_wksp(&nextHuf.CTable, count, maxSymbolValue, huffLog, &wksp.buildCTable_wksp)
	if err != 0 {
		return 0, err
	}
	huffLog = maxBits

	// Build and write the CTable
	newCSize := HUF_estimateCompressedSize(&nextHuf.CTable, count, maxSymbolValue)
	hSize, err := HUF_writeCTable_wksp(hufMetadata.hufDesBuffer[:], &nextHuf.CTable, maxSymbolValue, huffLog, &wksp.writeCTable_wksp)
	if err != 0 {
		hSize = -int(err) // as a size_t of C, which the sums below wrap around
	}
	// Check against repeating the previous CTable
	if repeat != HUF_repeat_none {
		oldCSize := HUF_estimateCompressedSize(&prevHuf.CTable, count, maxSymbolValue)
		if oldCSize < len(src) && (oldCSize <= hSize+newCSize || hSize+12 >= len(src)) {
			*nextHuf = *prevHuf
			hufMetadata.hType = set_repeat
			return 0, 0
		}
	}
	if newCSize+hSize >= len(src) {
		*nextHuf = *prevHuf
		hufMetadata.hType = set_basic
		return 0, 0
	}
	hufMetadata.hType = set_compressed
	nextHuf.repeatMode = HUF_repeat_check
	return hSize, err
}

// buildDummySequencesStatistics returns stats with all encoding types as
// set_basic, and updates nextEntropy to the appropriate repeatMode.
func buildDummySequencesStatistics(nextEntropy *fseCTables) symbolEncodingTypeStats {
	nextEntropy.litlength_repeatMode = FSE_repeat_none
	nextEntropy.offcode_repeatMode = FSE_repeat_none
	nextEntropy.matchlength_repeatMode = FSE_repeat_none
	return symbolEncodingTypeStats{LLtype: set_basic, Offtype: set_basic, MLtype: set_basic}
}

// buildBlockEntropyStats_sequences builds entropy for the sequences.
// Stores symbol compression modes and fse table to fseMetadata.
// Returns the size of fse tables or error code.
func buildBlockEntropyStats_sequences(ss *seqStore, prevEntropy, nextEntropy *fseCTables, params *cctxParams, fseMetadata *fseCTablesMetadata, wksp *tmpWorkspace) (int, ErrorCode) {
	var stats symbolEncodingTypeStats
	if ss.nbSeq != 0 {
		var err ErrorCode
		stats, err = buildSequencesStatistics(ss, prevEntropy, nextEntropy, fseMetadata.fseTablesBuffer[:], params.cParams.strategy, wksp)
		if err != 0 {
			return 0, err
		}
	} else {
		stats = buildDummySequencesStatistics(nextEntropy)
	}
	fseMetadata.llType = stats.LLtype
	fseMetadata.ofType = stats.Offtype
	fseMetadata.mlType = stats.MLtype
	fseMetadata.lastCountSize = stats.lastCountSize
	return stats.size, 0
}

// buildBlockEntropyStats builds entropy for the block.
// Note : also employed in superblock
func buildBlockEntropyStats(ss *seqStore, prevEntropy, nextEntropy *entropyCTables, params *cctxParams, entropyMetadata *entropyCTablesMetadata, wksp *tmpWorkspace) (err ErrorCode) {
	hufFlags := uint32(0)
	if params.cParams.strategy >= HUF_OPTIMAL_DEPTH_THRESHOLD {
		hufFlags = HUF_flags_optimalDepth
	}
	entropyMetadata.hufMetadata.hufDesSize, err = buildBlockEntropyStats_literals(ss.litStart[:ss.litLen], &prevEntropy.huf, &nextEntropy.huf, &entropyMetadata.hufMetadata, literalsCompressionIsDisabled(params), &wksp.huf, hufFlags)
	if err != 0 {
		return err
	}
	entropyMetadata.fseMetadata.fseTablesSize, err = buildBlockEntropyStats_sequences(ss, &prevEntropy.fse, &nextEntropy.fse, params, &entropyMetadata.fseMetadata, wksp)
	return err
}

// estimateBlockSize_literal returns the size estimate for the literals section
// (header + content) of a block.
func estimateBlockSize_literal(literals []byte, huf *hufCTables, hufMetadata *hufCTablesMetadata, wksp *HUF_compress_tables, writeEntropy bool) int {
	litSize := len(literals)
	literalSectionHeaderSize := 3 + int(bool2u32(litSize >= 1*KB)+bool2u32(litSize >= 16*KB))
	singleStream := litSize < 256

	switch hufMetadata.hType {
	case set_basic:
		return litSize
	case set_rle:
		return 1
	}
	// set_compressed, set_repeat
	count := wksp.count[:]
	_, maxSymbolValue, err := HIST_count_wksp(count, literals, &wksp.hist_wksp)
	if err != 0 {
		return litSize
	}
	cLitSizeEstimate := HUF_estimateCompressedSize(&huf.CTable, count, maxSymbolValue)
	if writeEntropy {
		cLitSizeEstimate += hufMetadata.hufDesSize
	}
	if !singleStream {
		cLitSizeEstimate += 6 // multi-stream huffman uses 6-byte jump table
	}
	return cLitSizeEstimate + literalSectionHeaderSize
}

// estimateBlockSize_symbolType returns the size estimate for the FSE-compressed
// symbols (of, ml, ll) of a block. additionalBits is nil for offsets.
func estimateBlockSize_symbolType(encodingType symbolEncodingType, codeTable []uint8, maxCode uint32, fseCTable *FSE_CTable, additionalBits []uint8, defaultNorm []int16, defaultNormLog uint32, wksp *tmpWorkspace) int {
	var cSymbolTypeSizeEstimateInBits uint64
	count := wksp.count[:maxCode+1]
	_, maxSymbol, _ := HIST_countFast_wksp(count, codeTable, &wksp.huf.hist_wksp) // can't fail
	switch encodingType {
	case set_basic:
		// We selected this encoding type, so it must be valid.
		cSymbolTypeSizeEstimateInBits = crossEntropyCost(defaultNorm, defaultNormLog, count, maxSymbol)
	case set_rle:
		cSymbolTypeSizeEstimateInBits = 0
	case set_compressed, set_repeat:
		cSymbolTypeSizeEstimateInBits = fseBitCost(fseCTable, count, maxSymbol)
	}
	if cSymbolTypeSizeEstimateInBits == errorCost {
		return len(codeTable) * 10
	}
	// orochi: C adds the bits of each code of the table; the counts give the
	// same sum.
	for code, n := range count[:maxSymbol+1] {
		if additionalBits != nil {
			cSymbolTypeSizeEstimateInBits += uint64(n) * uint64(additionalBits[code])
		} else {
			cSymbolTypeSizeEstimateInBits += uint64(n) * uint64(code) // for offset, offset code is also the number of additional bits
		}
	}
	return int(cSymbolTypeSizeEstimateInBits >> 3)
}

// estimateBlockSize_sequences returns the size estimate for the sequences
// section (header + content) of a block.
func estimateBlockSize_sequences(ofCodeTable, llCodeTable, mlCodeTable []uint8, fseTables *fseCTables, fseMetadata *fseCTablesMetadata, wksp *tmpWorkspace, writeEntropy bool) int {
	nbSeq := len(ofCodeTable)
	sequencesSectionHeaderSize := 1 /* seqHead */ + 1 /* min seqSize size */ + int(bool2u32(nbSeq >= 128)+bool2u32(nbSeq >= LONGNBSEQ))
	cSeqSizeEstimate := estimateBlockSize_symbolType(fseMetadata.ofType, ofCodeTable, MaxOff,
		&fseTables.offcodeCTable, nil,
		OF_defaultNorm[:], OF_defaultNormLog, wksp)
	cSeqSizeEstimate += estimateBlockSize_symbolType(fseMetadata.llType, llCodeTable, MaxLL,
		&fseTables.litlengthCTable, LL_bits[:],
		LL_defaultNorm[:], LL_defaultNormLog, wksp)
	cSeqSizeEstimate += estimateBlockSize_symbolType(fseMetadata.mlType, mlCodeTable, MaxML,
		&fseTables.matchlengthCTable, ML_bits[:],
		ML_defaultNorm[:], ML_defaultNormLog, wksp)
	if writeEntropy {
		cSeqSizeEstimate += fseMetadata.fseTablesSize
	}
	return cSeqSizeEstimate + sequencesSectionHeaderSize
}

// estimateBlockSize returns the size estimate for a given stream of literals,
// of, ll, ml.
func estimateBlockSize(literals []byte, ofCodeTable, llCodeTable, mlCodeTable []uint8, entropy *entropyCTables, entropyMetadata *entropyCTablesMetadata, wksp *tmpWorkspace, writeLitEntropy, writeSeqEntropy bool) int {
	literalsSize := estimateBlockSize_literal(literals, &entropy.huf, &entropyMetadata.hufMetadata, &wksp.huf, writeLitEntropy)
	seqSize := estimateBlockSize_sequences(ofCodeTable, llCodeTable, mlCodeTable, &entropy.fse, &entropyMetadata.fseMetadata, wksp, writeSeqEntropy)
	return seqSize + literalsSize + blockHeaderSize
}

// buildEntropyStatisticsAndEstimateSubBlockSize builds entropy statistics and
// uses them for blocksize estimation. It returns the estimated compressed size
// of the seqStore, or a zstd error.
func (zc *CCtx) buildEntropyStatisticsAndEstimateSubBlockSize(ss *seqStore) (int, ErrorCode) {
	entropyMetadata := &zc.blockSplitCtx.entropyMetadata
	if err := buildBlockEntropyStats(ss, &zc.blockState.prevCBlock.entropy, &zc.blockState.nextCBlock.entropy, &zc.appliedParams, entropyMetadata, zc.tmpWorkspace); err != 0 {
		return 0, err
	}
	return estimateBlockSize(ss.litStart[:ss.litLen],
		ss.ofCode[:ss.nbSeq], ss.llCode[:ss.nbSeq], ss.mlCode[:ss.nbSeq],
		&zc.blockState.nextCBlock.entropy,
		entropyMetadata,
		zc.tmpWorkspace,
		entropyMetadata.hufMetadata.hType == set_compressed, true), 0
}

// countLiteralsBytes returns literals bytes represented in a seqStore.
func (ss *seqStore) countLiteralsBytes() int {
	literalsBytes := 0
	for i := range ss.sequencesStart[:ss.nbSeq] {
		literalsBytes += int(ss.sequencesStart[i].litLength)
	}
	if ss.longLengthType == llt_literalLength && int(ss.longLengthPos) < ss.nbSeq {
		literalsBytes += 0x10000
	}
	return literalsBytes
}

// countMatchBytes returns match bytes represented in a seqStore.
func (ss *seqStore) countMatchBytes() int {
	matchBytes := 0
	for i := range ss.sequencesStart[:ss.nbSeq] {
		matchBytes += int(ss.sequencesStart[i].mlBase) + MINMATCH
	}
	if ss.longLengthType == llt_matchLength && int(ss.longLengthPos) < ss.nbSeq {
		matchBytes += 0x10000
	}
	return matchBytes
}

// deriveSeqStoreChunk derives the seqStore that is a chunk of the
// originalSeqStore from [startIdx, endIdx).
// Stores the result in resultSeqStore.
func deriveSeqStoreChunk(resultSeqStore, originalSeqStore *seqStore, startIdx, endIdx int) {
	*resultSeqStore = *originalSeqStore
	if startIdx > 0 {
		resultSeqStore.nbSeq = startIdx
		literalsBytes := resultSeqStore.countLiteralsBytes()
		resultSeqStore.litStart = originalSeqStore.litStart[literalsBytes:]
		resultSeqStore.litLen -= literalsBytes
	}

	// Move longLengthPos into the correct position if necessary
	if originalSeqStore.longLengthType != llt_none {
		if int(originalSeqStore.longLengthPos) < startIdx || int(originalSeqStore.longLengthPos) >= endIdx {
			resultSeqStore.longLengthType = llt_none
		} else {
			resultSeqStore.longLengthPos -= uint32(startIdx)
		}
	}
	resultSeqStore.sequencesStart = originalSeqStore.sequencesStart[startIdx:]
	resultSeqStore.nbSeq = endIdx - startIdx
	if endIdx != originalSeqStore.nbSeq {
		// Otherwise, this accounts for possible last literals if the derived chunk reaches the end of the block
		resultSeqStore.litLen = resultSeqStore.countLiteralsBytes()
	}
	resultSeqStore.llCode = originalSeqStore.llCode[startIdx:]
	resultSeqStore.mlCode = originalSeqStore.mlCode[startIdx:]
	resultSeqStore.ofCode = originalSeqStore.ofCode[startIdx:]
}

// resolveRepcodeToRawOffset returns the raw offset represented by the
// combination of offBase, ll0, and repcode history.
// offBase must represent a repcode in the numeric representation of storeSeq.
func resolveRepcodeToRawOffset(rep *[REP_NUM]uint32, offBase, ll0 uint32) uint32 {
	adjustedRepCode := OFFBASE_TO_REPCODE(offBase) - 1 + ll0 // [ 0 - 3 ]
	if adjustedRepCode == REP_NUM {
		// litlength == 0 and offCode == 2 implies selection of first repcode - 1
		// This is only valid if it results in a valid offset value, aka > 0.
		// Note : it may happen that rep[0]==1 in exceptional circumstances.
		// In which case this function will return 0, which is an invalid offset.
		// It's not an issue though, since this value will be
		// compared and discarded within resolveOffCodes.
		return rep[0] - 1
	}
	return rep[adjustedRepCode]
}

// resolveOffCodes reconciles any possible divergences in offset history that may arise
// due to emission of RLE/raw blocks that disturb the offset history,
// and replaces any repcodes within the seqStore that may be invalid.
//
// dRepcodes are updated as would be on the decompression side.
// cRepcodes are updated exactly in accordance with the seqStore.
//
// Note : this function assumes seq.offBase respects the following numbering scheme :
//
//	0 : invalid
//	1-3 : repcode 1-3
//	4+ : real_offset+3
func (ss *seqStore) resolveOffCodes(dRepcodes, cRepcodes *[REP_NUM]uint32) {
	longLitLenIdx := ss.nbSeq
	if ss.longLengthType == llt_literalLength {
		longLitLenIdx = int(ss.longLengthPos)
	}
	for idx := range ss.sequencesStart[:ss.nbSeq] {
		seq := &ss.sequencesStart[idx]
		ll0 := bool2u32(seq.litLength == 0 && idx != longLitLenIdx)
		offBase := seq.offBase
		if OFFBASE_IS_REPCODE(offBase) {
			dRawOffset := resolveRepcodeToRawOffset(dRepcodes, offBase, ll0)
			cRawOffset := resolveRepcodeToRawOffset(cRepcodes, offBase, ll0)
			// Adjust simulated decompression repcode history if we come across a mismatch. Replace
			// the repcode with the offset it actually references, determined by the compression
			// repcode history.
			if dRawOffset != cRawOffset {
				seq.offBase = OFFSET_TO_OFFBASE(cRawOffset)
			}
		}
		// Compression repcode history is always updated with values directly from the unmodified seqStore.
		// Decompression repcode history may use modified seq.offset value taken from compression repcode history.
		updateRep(dRepcodes, seq.offBase, ll0)
		updateRep(cRepcodes, offBase, ll0)
	}
}

// This is an estimated upper bound for the length of an rle block.
// This isn't the actual upper bound.
// Finding the real threshold needs further investigation.
const rleMaxLength = 25

// setOffcodeRepeatCheck: we check that dictionaries have offset codes available for the first
// block. After the first block, the offcode table might not have large
// enough codes to represent the offsets in the data.
func (zc *CCtx) setOffcodeRepeatCheck() {
	fse := &zc.blockState.prevCBlock.entropy.fse
	if fse.offcode_repeatMode == FSE_repeat_valid {
		fse.offcode_repeatMode = FSE_repeat_check
	}
}

// compressSeqStore_singleBlock compresses a seqStore into a block with a block
// header, into the buffer dst. src holds the bytes of the block.
//
// Returns the total size of that block (including header) or a zstd error code.
func (zc *CCtx) compressSeqStore_singleBlock(ss *seqStore, dRep, cRep *[REP_NUM]uint32, dst, src []byte, lastBlock, isPartition bool) (cSize int, err ErrorCode) {
	// In case of an RLE or raw block, the simulated decompression repcode history must be reset
	dRepOriginal := *dRep
	if isPartition {
		ss.resolveOffCodes(dRep, cRep)
	}

	if len(dst) < blockHeaderSize {
		return 0, Error_dstSize_tooSmall // Block header doesn't fit
	}
	cSeqsSize, err := entropyCompressSeqStore(ss, &zc.blockState.prevCBlock.entropy, &zc.blockState.nextCBlock.entropy, &zc.appliedParams, dst[blockHeaderSize:], len(src), zc.tmpWorkspace)
	if err != 0 {
		return 0, err // entropyCompressSeqStore failed!
	}

	if !zc.isFirstBlock && cSeqsSize < rleMaxLength && isRLE(src) {
		// We don't want to emit our first block as a RLE even if it qualifies because
		// doing so will cause the decoder (cli only) to throw a "should consume all input error."
		// This is only an issue for zstd <= v1.4.3
		cSeqsSize = 1
	}

	switch cSeqsSize {
	case 0:
		cSize, err = noCompressBlock(dst, src, lastBlock)
		if err != 0 {
			return 0, err // Nocompress block failed
		}
		*dRep = dRepOriginal // reset simulated decompression repcode history
	case 1:
		cSize, err = rleCompressBlock(dst, src[0], len(src), lastBlock)
		if err != 0 {
			return 0, err // RLE compress block failed
		}
		*dRep = dRepOriginal // reset simulated decompression repcode history
	default:
		zc.blockState.confirmRepcodesAndEntropyTables()
		writeBlockHeader(dst, cSeqsSize, len(src), lastBlock)
		cSize = blockHeaderSize + cSeqsSize
	}

	zc.setOffcodeRepeatCheck()
	return cSize, 0
}

// seqStoreSplits keeps track of where we are in our recursive calls.
type seqStoreSplits struct {
	splitLocations *[MAX_NB_BLOCK_SPLITS + 1]uint32 // Array of split indices
	idx            int                              // The current index within splitLocations being worked on
}

const MIN_SEQUENCES_BLOCK_SPLITTING = 300

// deriveBlockSplitsHelper is the helper function to perform the recursive search for block splits.
// Estimates the cost of seqStore prior to split, and estimates the cost of splitting the sequences in half.
// If advantageous to split, then we recurse down the two sub-blocks.
// If not, or if an error occurred in estimation, then we do not recurse.
//
// Note: The recursion depth is capped by a heuristic minimum number of sequences,
// defined by MIN_SEQUENCES_BLOCK_SPLITTING.
// In theory, this means the absolute largest recursion depth is 10 == log2(maxNbSeqInBlock/MIN_SEQUENCES_BLOCK_SPLITTING).
// In practice, recursion depth usually doesn't go beyond 4.
//
// Furthermore, the number of splits is capped by MAX_NB_BLOCK_SPLITS.
// A 128 KiB block containing many 3-byte matches can have enough sequences
// for more splits than this limit allows.
func (zc *CCtx) deriveBlockSplitsHelper(splits *seqStoreSplits, startIdx, endIdx int, origSeqStore *seqStore) {
	fullSeqStoreChunk := &zc.blockSplitCtx.fullSeqStoreChunk
	firstHalfSeqStore := &zc.blockSplitCtx.firstHalfSeqStore
	secondHalfSeqStore := &zc.blockSplitCtx.secondHalfSeqStore
	midIdx := (startIdx + endIdx) / 2

	if endIdx-startIdx < MIN_SEQUENCES_BLOCK_SPLITTING || splits.idx >= MAX_NB_BLOCK_SPLITS {
		return // Too few sequences
	}
	deriveSeqStoreChunk(fullSeqStoreChunk, origSeqStore, startIdx, endIdx)
	deriveSeqStoreChunk(firstHalfSeqStore, origSeqStore, startIdx, midIdx)
	deriveSeqStoreChunk(secondHalfSeqStore, origSeqStore, midIdx, endIdx)
	estimatedOriginalSize, err1 := zc.buildEntropyStatisticsAndEstimateSubBlockSize(fullSeqStoreChunk)
	estimatedFirstHalfSize, err2 := zc.buildEntropyStatisticsAndEstimateSubBlockSize(firstHalfSeqStore)
	estimatedSecondHalfSize, err3 := zc.buildEntropyStatisticsAndEstimateSubBlockSize(secondHalfSeqStore)
	if err1 != 0 || err2 != 0 || err3 != 0 {
		return
	}
	if estimatedFirstHalfSize+estimatedSecondHalfSize < estimatedOriginalSize {
		zc.deriveBlockSplitsHelper(splits, startIdx, midIdx, origSeqStore)
		if splits.idx >= MAX_NB_BLOCK_SPLITS {
			return
		}
		splits.splitLocations[splits.idx] = uint32(midIdx)
		splits.idx++
		zc.deriveBlockSplitsHelper(splits, midIdx, endIdx, origSeqStore)
	}
}

// deriveBlockSplits is the base recursive function.
// Populates a table with intra-block partition indices that can improve compression ratio.
//
// Returns the number of splits made (which equals the size of the partition table - 1).
func (zc *CCtx) deriveBlockSplits(partitions *[MAX_NB_BLOCK_SPLITS + 1]uint32, nbSeq int) int {
	if nbSeq <= 4 {
		// Refuse to try and split anything with less than 4 sequences
		return 0
	}
	splits := seqStoreSplits{splitLocations: partitions}
	zc.deriveBlockSplitsHelper(&splits, 0, nbSeq, &zc.seqStore)
	splits.splitLocations[splits.idx] = uint32(nbSeq)
	return splits.idx
}

// compressBlock_splitBlock_internal attempts to split a given block into
// multiple blocks to improve compression ratio.
//
// Returns combined size of all blocks (which includes headers), or a zstd error code.
func (zc *CCtx) compressBlock_splitBlock_internal(dst, src []byte, lastBlock bool, nbSeq int) (int, ErrorCode) {
	cSize := 0
	srcBytesTotal := 0
	partitions := &zc.blockSplitCtx.partitions // includes the final block boundary
	nextSeqStore := &zc.blockSplitCtx.nextSeqStore
	currSeqStore := &zc.blockSplitCtx.currSeqStore
	numSplits := zc.deriveBlockSplits(partitions, nbSeq)

	// If a block is split and some partitions are emitted as RLE/uncompressed, then repcode history
	// may become invalid. In order to reconcile potentially invalid repcodes, we keep track of two
	// separate repcode histories that simulate repcode history on compression and decompression side,
	// and use the histories to determine whether we must replace a particular repcode with its raw offset.
	//
	// 1) cRep gets updated for each partition, regardless of whether the block was emitted as uncompressed
	//    or RLE. This allows us to retrieve the offset value that an invalid repcode references within
	//    a nocompress/RLE block.
	// 2) dRep gets updated only for compressed partitions, and when a repcode gets replaced, will use
	//    the replacement offset value rather than the original repcode to update the repcode history.
	//    dRep also will be the final repcode history sent to the next block.
	//
	// See resolveOffCodes for more details.
	dRep := zc.blockState.prevCBlock.rep
	cRep := zc.blockState.prevCBlock.rep
	*nextSeqStore = seqStore{}

	if numSplits == 0 {
		return zc.compressSeqStore_singleBlock(&zc.seqStore, &dRep, &cRep, dst, src, lastBlock, false)
	}

	deriveSeqStoreChunk(currSeqStore, &zc.seqStore, 0, int(partitions[0]))
	ip := 0
	for i := 0; i <= numSplits; i++ {
		lastPartition := i == numSplits
		lastBlockEntireSrc := false

		srcBytes := currSeqStore.countLiteralsBytes() + currSeqStore.countMatchBytes()
		srcBytesTotal += srcBytes
		if lastPartition {
			// This is the final partition, need to account for possible last literals
			srcBytes += len(src) - srcBytesTotal
			lastBlockEntireSrc = lastBlock
		} else {
			deriveSeqStoreChunk(nextSeqStore, &zc.seqStore, int(partitions[i]), int(partitions[i+1]))
		}

		cSizeChunk, err := zc.compressSeqStore_singleBlock(currSeqStore, &dRep, &cRep, dst[cSize:], src[ip:ip+srcBytes], lastBlockEntireSrc, true)
		if err != 0 {
			return 0, err // Compressing chunk failed!
		}

		ip += srcBytes
		cSize += cSizeChunk
		*currSeqStore = *nextSeqStore
	}
	// cRep and dRep may have diverged during the compression.
	// If so, we use the dRep repcodes for the next block.
	zc.blockState.prevCBlock.rep = dRep
	return cSize, 0
}

func (zc *CCtx) compressBlock_splitBlock(dst []byte, src, srcSize int, lastBlock bool) (int, ErrorCode) {
	compress, err := zc.buildSeqStore(src, srcSize)
	if err != 0 {
		return 0, err // buildSeqStore failed
	}
	srcBytes := zc.blockState.matchState.window.prefix[src : src+srcSize]
	if !compress {
		zc.setOffcodeRepeatCheck()
		return noCompressBlock(dst, srcBytes, lastBlock)
	}
	return zc.compressBlock_splitBlock_internal(dst, srcBytes, lastBlock, zc.seqStore.nbSeq)
}

// compressBlock_internal compresses a block, without a block header. It returns
// 0 if the block is not compressible, and 1 if it is a run of one byte.
func (zc *CCtx) compressBlock_internal(dst []byte, src, srcSize int, frame bool) (int, ErrorCode) {
	cSize := 0
	compress, err := zc.buildSeqStore(src, srcSize)
	if err != 0 {
		return 0, err // buildSeqStore failed
	}
	if compress {
		// encode sequences and literals
		cSize, err = entropyCompressSeqStore(&zc.seqStore, &zc.blockState.prevCBlock.entropy, &zc.blockState.nextCBlock.entropy, &zc.appliedParams, dst, srcSize, zc.tmpWorkspace)

		srcBytes := zc.blockState.matchState.window.prefix[src : src+srcSize]
		if frame &&
			// We don't want to emit our first block as a RLE even if it qualifies because
			// doing so will cause the decoder (cli only) to throw a "should consume all input error."
			// This is only an issue for zstd <= v1.4.3
			!zc.isFirstBlock &&
			err == 0 && cSize < rleMaxLength &&
			isRLE(srcBytes) {
			cSize = 1
			dst[0] = srcBytes[0]
		}
	}

	if err == 0 && cSize > 1 {
		zc.blockState.confirmRepcodesAndEntropyTables()
	}
	zc.setOffcodeRepeatCheck()
	return cSize, err
}

// compressBlock_targetCBlockSize compresses the block of srcSize bytes at the
// position src of the window into sub-blocks.
func (zc *CCtx) compressBlock_targetCBlockSize(dst []byte, src, srcSize int, lastBlock bool) (int, ErrorCode) {
	compress, err := zc.buildSeqStore(src, srcSize)
	if err != 0 {
		return 0, err // buildSeqStore failed
	}
	cSize, err := zc.compressBlock_targetCBlockSize_body(dst, zc.blockState.matchState.window.prefix[src:src+srcSize], compress, lastBlock)
	if err != 0 {
		return 0, err
	}
	zc.setOffcodeRepeatCheck()
	return cSize, 0
}

func (zc *CCtx) compressBlock_targetCBlockSize_body(dst, src []byte, compress, lastBlock bool) (int, ErrorCode) {
	if compress {
		if
		// We don't want to emit our first block as a RLE even if it qualifies because
		// doing so will cause the decoder (cli only) to throw a "should consume all input error."
		// This is only an issue for zstd <= v1.4.3
		!zc.isFirstBlock && maybeRLE(&zc.seqStore) && isRLE(src) {
			return rleCompressBlock(dst, src[0], len(src), lastBlock)
		}
		// Attempt superblock compression.
		//
		// Note that compressed size of compressSuperBlock() is not bound by the
		// standard CompressBound(). This is a problem, because even if we have
		// space now, taking an extra byte now could cause us to run out of space later
		// and violate CompressBound().
		//
		// Define blockBound(blockSize) = blockSize + blockHeaderSize.
		//
		// In order to respect CompressBound() we must attempt to emit a raw
		// uncompressed block in these cases:
		//   * cSize == 0: Return code for an uncompressed block.
		//   * err == Error_dstSize_tooSmall: We may have expanded beyond blockBound(len(src)).
		//     noCompressBlock() will return dstSize_tooSmall if we are really out of
		//     output space.
		//   * cSize >= blockBound(len(src)): We have expanded the block too much so
		//     emit an uncompressed block.
		cSize, err := zc.compressSuperBlock(dst, src, lastBlock)
		if err != Error_dstSize_tooSmall {
			if err != 0 {
				return 0, err // compressSuperBlock failed
			}
			maxCSize := len(src) - minGain(len(src), zc.appliedParams.cParams.strategy)
			if cSize != 0 && cSize < maxCSize+blockHeaderSize {
				zc.blockState.confirmRepcodesAndEntropyTables()
				return cSize, 0
			}
		}
	}

	// Superblock compression failed, attempt to emit a single no compress block.
	// The decoder will be able to stream this block since it is uncompressed.
	return noCompressBlock(dst, src, lastBlock)
}

func (ms *matchState) overflowCorrectIfNeeded(ws *cwksp, params *cctxParams, ip, iend int) {
	cycleLog := cycleLog(params.cParams.chainLog, params.cParams.strategy)
	maxDist := uint32(1) << params.cParams.windowLog
	curr := uint32(ip + ms.window.base)
	currEnd := uint32(iend + ms.window.base)
	if ms.window.needOverflowCorrection(cycleLog, maxDist, ms.loadedDictEnd, curr, currEnd) {
		correction := ms.window.correctOverflow(cycleLog, maxDist, curr)
		ws.mark_tables_dirty()
		reduceIndex(ms, params, correction)
		ws.mark_tables_clean()
		if ms.nextToUpdate < correction {
			ms.nextToUpdate = 0
		} else {
			ms.nextToUpdate -= correction
		}
		// invalidate dictionaries on overflow correction
		ms.loadedDictEnd = 0
		ms.dictMatchState = nil
	}
}

// split level based on compression strategy, from fast to btultra2
var splitLevels = [STRATEGY_MAX + 1]int{0, 0, 1, 2, 2, 3, 3, 4, 4, 4}

func (cctx *CCtx) optimalBlockSize(src []byte, blockSizeMax, splitLevel int, strat Strategy, savings int64) int {
	// note: conservatively only split full blocks (128 KB) currently.
	// While it's possible to go lower, let's keep it simple for a first implementation.
	// Besides, benefits of splitting are reduced when blocks are already small.
	if len(src) < 128*KB || blockSizeMax < 128*KB {
		return min(len(src), blockSizeMax)
	}
	// do not split incompressible data though:
	// require verified savings to allow pre-splitting.
	// Note: as a consequence, the first full block is not split.
	if savings < 3 {
		return 128 * KB
	}
	// apply splitLevel, or use default value (which depends on strat).
	// note that splitting heuristic is still conditioned by savings >= 3,
	// so the first block will not reach this code path
	if splitLevel == 1 {
		return 128 * KB
	}
	if splitLevel == 0 {
		splitLevel = splitLevels[strat]
	} else {
		splitLevel -= 2
	}
	return splitBlock(src[:blockSizeMax], splitLevel, &cctx.tmpWorkspace.split)
}

// compress_frameChunk compresses a chunk of data into one or multiple blocks:
// the bytes from the position ip to the end of the window.
// All blocks will be terminated, all input will be consumed.
// Function will issue an error if there is not enough dstCapacity to hold the compressed content.
// Frame is supposed already started (header already produced)
func (cctx *CCtx) compress_frameChunk(dst []byte, ip int, lastFrameChunk bool) (int, ErrorCode) {
	ms := &cctx.blockState.matchState
	src := ms.window.prefix
	blockSizeMax := cctx.blockSizeMax
	op := 0
	maxDist := uint32(1) << cctx.appliedParams.cParams.windowLog
	savings := int64(cctx.consumedSrcSize) - int64(cctx.producedCSize)

	if cctx.appliedParams.fParams.checksumFlag {
		XXH64_update(&cctx.xxhState, src[ip:])
	}

	for ip < len(src) {
		blockSize := cctx.optimalBlockSize(src[ip:], blockSizeMax, cctx.appliedParams.preBlockSplitter_level, cctx.appliedParams.cParams.strategy, savings)
		lastBlock := lastFrameChunk && ip+blockSize == len(src)

		if len(dst)-op < blockHeaderSize+MIN_CBLOCK_SIZE+1 {
			return 0, Error_dstSize_tooSmall // not enough space to store compressed block
		}

		ms.overflowCorrectIfNeeded(&cctx.workspace, &cctx.appliedParams, ip, ip+blockSize)
		ms.window.checkDictValidity(uint32(ip+blockSize+ms.window.base), maxDist, &ms.loadedDictEnd, &ms.dictMatchState)
		ms.window.enforceMaxDist(uint32(ip+ms.window.base), maxDist, &ms.loadedDictEnd, &ms.dictMatchState)

		// Ensure hash/chain table insertion resumes no sooner than lowlimit
		if ms.nextToUpdate < ms.window.lowLimit {
			ms.nextToUpdate = ms.window.lowLimit
		}

		var cSize int
		var err ErrorCode
		if cctx.appliedParams.targetCBlockSize != 0 {
			cSize, err = cctx.compressBlock_targetCBlockSize(dst[op:], ip, blockSize, lastBlock)
			if err != 0 {
				return 0, err
			}
		} else if blockSplitterEnabled(&cctx.appliedParams) {
			cSize, err = cctx.compressBlock_splitBlock(dst[op:], ip, blockSize, lastBlock)
			if err != 0 {
				return 0, err
			}
		} else {
			cSize, err = cctx.compressBlock_internal(dst[op+blockHeaderSize:], ip, blockSize, true)
			if err != 0 {
				return 0, err
			}
			if cSize == 0 { // block is not compressible
				cSize, err = noCompressBlock(dst[op:], src[ip:ip+blockSize], lastBlock)
				if err != 0 {
					return 0, err
				}
			} else {
				writeBlockHeader(dst[op:], cSize, blockSize, lastBlock)
				cSize += blockHeaderSize
			}
		}

		// savings is employed to ensure that splitting doesn't worsen expansion of incompressible data.
		// Without splitting, the maximum expansion is 3 bytes per full block.
		// An adversarial input could attempt to fudge the split detector,
		// and make it split incompressible data, resulting in more block headers.
		// Note that, since COMPRESSBOUND() assumes a worst case scenario of 1KB per block,
		// and the splitter never creates blocks that small (current lower limit is 8 KB),
		// there is already no risk to expand beyond COMPRESSBOUND() limit.
		// But if the goal is to not expand by more than 3-bytes per 128 KB full block,
		// then yes, it becomes possible to make the block splitter oversplit incompressible data.
		// Using savings, we enforce an even more conservative condition,
		// requiring the presence of enough savings (at least 3 bytes) to authorize splitting,
		// otherwise only full blocks are used.
		// But being conservative is fine,
		// since splitting barely compressible blocks is not fruitful anyway
		savings += int64(blockSize) - int64(cSize)

		ip += blockSize
		op += cSize
		cctx.isFirstBlock = false
	}

	if lastFrameChunk && op > 0 {
		cctx.stage = cs_ending
	}
	return op, 0
}

// frameHeaderSizeMax is ZSTD_FRAMEHEADERSIZE_MAX.
const frameHeaderSizeMax = 18

func writeFrameHeader(dst []byte, params *cctxParams, pledgedSrcSize uint64, dictID uint32) (int, ErrorCode) {
	dictIDSizeCode := bool2u32(dictID > 0) + bool2u32(dictID >= 256) + bool2u32(dictID >= 65536) // 0-3
	if params.fParams.noDictIDFlag {
		dictIDSizeCode = 0
	}
	windowSize := uint32(1) << params.cParams.windowLog
	singleSegment := params.fParams.contentSizeFlag && uint64(windowSize) >= pledgedSrcSize
	windowLogByte := byte((params.cParams.windowLog - WINDOWLOG_ABSOLUTEMIN) << 3)
	fcsCode := uint32(0) // 0-3
	if params.fParams.contentSizeFlag {
		fcsCode = bool2u32(pledgedSrcSize >= 256) + bool2u32(pledgedSrcSize >= 65536+256) + bool2u32(pledgedSrcSize >= 0xFFFFFFFF)
	}
	frameHeaderDescriptionByte := byte(dictIDSizeCode + bool2u32(params.fParams.checksumFlag)<<2 + bool2u32(singleSegment)<<5 + fcsCode<<6)
	pos := 0

	if len(dst) < frameHeaderSizeMax {
		return 0, Error_dstSize_tooSmall // dst buf is too small to fit worst-case frame header size.
	}
	if params.format == f_zstd1 {
		writeLE32(dst, 0, MAGICNUMBER)
		pos = 4
	}
	dst[pos] = frameHeaderDescriptionByte
	pos++
	if !singleSegment {
		dst[pos] = windowLogByte
		pos++
	}
	switch dictIDSizeCode {
	case 1:
		dst[pos] = byte(dictID)
		pos++
	case 2:
		writeLE16(dst, pos, uint16(dictID))
		pos += 2
	case 3:
		writeLE32(dst, pos, dictID)
		pos += 4
	}
	switch fcsCode {
	case 0:
		if singleSegment {
			dst[pos] = byte(pledgedSrcSize)
			pos++
		}
	case 1:
		writeLE16(dst, pos, uint16(pledgedSrcSize-256))
		pos += 2
	case 2:
		writeLE32(dst, pos, uint32(pledgedSrcSize))
		pos += 4
	case 3:
		writeLE64(dst, pos, pledgedSrcSize)
		pos += 8
	}
	return pos, 0
}

// writeLastEmptyBlock outputs an empty Block with end-of-frame mark to complete
// a frame.
func writeLastEmptyBlock(dst []byte) (int, ErrorCode) {
	if len(dst) < blockHeaderSize {
		return 0, Error_dstSize_tooSmall // dst buf is too small to write frame trailer empty block.
	}
	writeLE24(dst, 0, 1 /*lastBlock*/ +uint32(bt_raw)<<1) // 0 size
	return blockHeaderSize, 0
}

func (cctx *CCtx) referenceExternalSequences(seq []rawSeq) {
	cctx.externSeqStore = rawSeqStore{seq: seq, size: len(seq)}
}

func (cctx *CCtx) compressContinue_internal(dst, src []byte, frame, lastFrameChunk bool) (int, ErrorCode) {
	fhSize := 0

	if cctx.stage == cs_created || cctx.cctxWork == nil {
		return 0, Error_stage_wrong // missing init (compressBegin)
	}
	ms := &cctx.blockState.matchState

	if frame && cctx.stage == cs_init {
		var err ErrorCode
		fhSize, err = writeFrameHeader(dst, &cctx.appliedParams, cctx.pledgedSrcSizePlusOne-1, cctx.dictID)
		if err != 0 {
			return 0, err // writeFrameHeader failed
		}
		dst = dst[fhSize:]
		cctx.stage = cs_ongoing
	}

	if len(src) == 0 {
		return fhSize, 0 // do not generate an empty block if no input
	}

	if !ms.window.update(src, ms.forceNonContiguous) {
		ms.forceNonContiguous = false
		ms.nextToUpdate = ms.window.dictLimit
	}
	if cctx.appliedParams.ldmParams.enableLdm == ps_enable {
		cctx.ldmState.window.update(src, false)
	}
	ip := len(ms.window.prefix) - len(src)

	var cSize int
	var err ErrorCode
	if frame {
		cSize, err = cctx.compress_frameChunk(dst, ip, lastFrameChunk)
	} else {
		// overflow check and correction for block mode
		ms.overflowCorrectIfNeeded(&cctx.workspace, &cctx.appliedParams, ip, ip+len(src))
		cSize, err = cctx.compressBlock_internal(dst, ip, len(src), false)
	}
	if err != 0 {
		return 0, err
	}
	cctx.consumedSrcSize += uint64(len(src))
	cctx.producedCSize += uint64(cSize + fhSize)
	if cctx.pledgedSrcSizePlusOne != 0 { // control src size
		if cctx.consumedSrcSize+1 > cctx.pledgedSrcSizePlusOne {
			return 0, Error_srcSize_wrong // pledgedSrcSize is less than realSrcSize
		}
	}
	return cSize + fhSize, 0
}

// compressContinue is ZSTD_compressContinue_public.
func (cctx *CCtx) compressContinue(dst, src []byte) (int, ErrorCode) {
	return cctx.compressContinue_internal(dst, src, true, false)
}

// compressBlock is ZSTD_compressBlock_deprecated.
func (cctx *CCtx) compressBlock(dst, src []byte) (int, ErrorCode) {
	blockSizeMax := min(cctx.appliedParams.maxBlockSize, 1<<cctx.appliedParams.cParams.windowLog)
	if len(src) > blockSizeMax {
		return 0, Error_srcSize_wrong // input is larger than a block
	}
	return cctx.compressContinue_internal(dst, src, false, false)
}

// loadDictionaryContent puts src into the window and the tables of ms, and of
// ls if it is not nil.
func loadDictionaryContent(ms *matchState, ls *ldmState, ws *cwksp, params *cctxParams, src []byte, dtlm dictTableLoadMethod, tfp tableFillPurpose) ErrorCode {
	loadLdmDict := params.ldmParams.enableLdm == ps_enable && ls != nil

	{ // Ensure large dictionaries can't cause index overflow

		// Allow the dictionary to set indices up to exactly CURRENT_MAX.
		// Dictionaries right at the edge will immediately trigger overflow
		// correction, but I don't want to insert extra constraints here.
		maxDictSize := CURRENT_MAX - WINDOW_START_INDEX

		if cDictIndicesAreTagged(&params.cParams) && tfp == tfp_forCDict {
			// Some dictionary matchfinders in zstd use "short cache",
			// which treats the lower SHORT_CACHE_TAG_BITS of each
			// CDict hashtable entry as a tag rather than as part of an index.
			// When short cache is used, we need to truncate the dictionary
			// so that its indices don't overlap with the tag.
			const shortCacheMaxDictSize = 1<<(32-SHORT_CACHE_TAG_BITS) - WINDOW_START_INDEX
			maxDictSize = min(maxDictSize, shortCacheMaxDictSize)
		}

		// If the dictionary is too large, only load the suffix of the dictionary.
		if len(src) > int(maxDictSize) {
			src = src[len(src)-int(maxDictSize):]
		}
	}

	ms.window.update(src, false)

	if loadLdmDict { // Load the entire dict into LDM matchfinders.
		ls.window.update(src, false)
		ls.loadedDictEnd = ls.window.end()
		if params.forceWindow {
			ls.loadedDictEnd = 0
		}
		ldm_fillHashTable(ls, len(ls.window.prefix)-len(src), len(ls.window.prefix), &params.ldmParams)
	}

	// If the dict is larger than we can reasonably index in our tables, only load the suffix.
	maxDictSize := 1 << min(max(params.cParams.hashLog+3, params.cParams.chainLog+1), 31)
	if len(src) > maxDictSize {
		src = src[len(src)-maxDictSize:]
	}

	iend := len(ms.window.prefix)
	ip := iend - len(src)
	ms.nextToUpdate = uint32(ip + ms.window.base)
	ms.loadedDictEnd = ms.window.end()
	if params.forceWindow {
		ms.loadedDictEnd = 0
	}
	ms.forceNonContiguous = params.deterministicRefPrefix

	if len(src) <= HASH_READ_SIZE {
		return 0
	}

	ms.overflowCorrectIfNeeded(ws, params, ip, iend)

	switch params.cParams.strategy {
	case fast:
		fillHashTable(ms, iend, dtlm, tfp)
	case dfast:
		fillDoubleHashTable(ms, iend, dtlm, tfp)
	case greedy, lazy, lazy2:
		if ms.dedicatedDictSearch {
			dedicatedDictSearch_lazy_loadDictionary(ms, iend-HASH_READ_SIZE)
		} else if params.useRowMatchFinder == ps_enable {
			clear(ms.tagTable)
			row_update(ms, iend-HASH_READ_SIZE)
		} else {
			insertAndFindFirstIndex(ms, iend-HASH_READ_SIZE)
		}
	case btlazy2, // we want the dictionary table fully sorted
		btopt, btultra, btultra2:
		updateTree(ms, iend-HASH_READ_SIZE, iend)
	}

	ms.nextToUpdate = ms.window.end()
	return 0
}

// dictNCountRepeat: Dictionaries that assign zero probability to symbols that show up causes problems
// when FSE encoding. Mark dictionaries with zero probability symbols as FSE_repeat_check
// and only dictionaries with 100% valid symbols can be assumed valid.
func dictNCountRepeat(normalizedCounter []int16, dictMaxSymbolValue, maxSymbolValue uint32) FSE_repeat {
	if dictMaxSymbolValue < maxSymbolValue {
		return FSE_repeat_check
	}
	for _, n := range normalizedCounter[:maxSymbolValue+1] {
		if n == 0 {
			return FSE_repeat_check
		}
	}
	return FSE_repeat_valid
}

// loadCEntropy loads the entropy tables of a zstd dictionary, of 8 bytes at
// least, and returns the size of its header.
func loadCEntropy(bs *compressedBlockState, dict []byte) (int, ErrorCode) {
	dictPtr := 8 // skip magic num and dict ID
	bs.entropy.huf.repeatMode = HUF_repeat_check

	{
		hufHeaderSize, maxSymbolValue, hasZeroWeights, err := HUF_readCTable(&bs.entropy.huf.CTable, 255, dict[dictPtr:])
		// We only set the loaded table as valid if it contains all non-zero
		// weights. Otherwise, we set it to check
		if err == 0 && !hasZeroWeights && maxSymbolValue == 255 {
			bs.entropy.huf.repeatMode = HUF_repeat_valid
		}
		if err != 0 {
			return 0, Error_dictionary_corrupted
		}
		dictPtr += hufHeaderSize
	}

	var offcodeNCount [MaxOff + 1]int16
	offcodeMaxValue, offcodeLog, offcodeHeaderSize, err := FSE_readNCount(offcodeNCount[:], MaxOff, dict[dictPtr:])
	if err != 0 || offcodeLog > OffFSELog {
		return 0, Error_dictionary_corrupted
	}
	// fill all offset symbols to avoid garbage at end of table
	if FSE_buildCTable_wksp(&bs.entropy.fse.offcodeCTable, offcodeNCount[:], MaxOff, offcodeLog) != 0 {
		return 0, Error_dictionary_corrupted
	}
	// Defer checking offcodeMaxValue because we need to know the size of the dictionary content
	dictPtr += offcodeHeaderSize

	{
		var matchlengthNCount [MaxML + 1]int16
		matchlengthMaxValue, matchlengthLog, matchlengthHeaderSize, err := FSE_readNCount(matchlengthNCount[:], MaxML, dict[dictPtr:])
		if err != 0 || matchlengthLog > MLFSELog {
			return 0, Error_dictionary_corrupted
		}
		// The optimal parser reads every symbol's cost, including absent ones.
		// FSE_readNCount zero-fills the omitted normalized counts.
		if FSE_buildCTable_wksp(&bs.entropy.fse.matchlengthCTable, matchlengthNCount[:], MaxML, matchlengthLog) != 0 {
			return 0, Error_dictionary_corrupted
		}
		bs.entropy.fse.matchlength_repeatMode = dictNCountRepeat(matchlengthNCount[:], matchlengthMaxValue, MaxML)
		dictPtr += matchlengthHeaderSize
	}

	{
		var litlengthNCount [MaxLL + 1]int16
		litlengthMaxValue, litlengthLog, litlengthHeaderSize, err := FSE_readNCount(litlengthNCount[:], MaxLL, dict[dictPtr:])
		if err != 0 || litlengthLog > LLFSELog {
			return 0, Error_dictionary_corrupted
		}
		// As above, initialize costs for the full symbol range.
		if FSE_buildCTable_wksp(&bs.entropy.fse.litlengthCTable, litlengthNCount[:], MaxLL, litlengthLog) != 0 {
			return 0, Error_dictionary_corrupted
		}
		bs.entropy.fse.litlength_repeatMode = dictNCountRepeat(litlengthNCount[:], litlengthMaxValue, MaxLL)
		dictPtr += litlengthHeaderSize
	}

	if dictPtr+12 > len(dict) {
		return 0, Error_dictionary_corrupted
	}
	bs.rep[0] = readLE32(dict, dictPtr+0)
	bs.rep[1] = readLE32(dict, dictPtr+4)
	bs.rep[2] = readLE32(dict, dictPtr+8)
	dictPtr += 12

	dictContentSize := len(dict) - dictPtr
	offcodeMax := uint32(MaxOff)
	if dictContentSize <= (1<<32-1)-128*KB {
		maxOffset := uint32(dictContentSize) + 128*KB // The maximum offset that must be supported
		offcodeMax = highbit32(maxOffset)             // Calculate minimum offset code required to represent maxOffset
	}
	// All offset values <= dictContentSize + 128 KB must be representable for a valid table
	bs.entropy.fse.offcode_repeatMode = dictNCountRepeat(offcodeNCount[:], offcodeMaxValue, min(offcodeMax, MaxOff))

	// The format permits nonzero repcodes up to the full content size.
	if err := checkDictionaryRepCodes(&bs.rep, dictContentSize); err != 0 {
		return 0, err
	}
	return dictPtr, 0
}

// loadZstdDictionary loads a dictionary in the zstd format, and returns its ID.
// See https://github.com/facebook/zstd/blob/release/doc/zstd_compression_format.md#dictionary-format
//
// assumptions : magic number supposed already checked, len(dict) >= 8
func loadZstdDictionary(bs *compressedBlockState, ms *matchState, ws *cwksp, params *cctxParams, dict []byte, dtlm dictTableLoadMethod, tfp tableFillPurpose) (uint32, ErrorCode) {
	dictID := uint32(0)
	if !params.fParams.noDictIDFlag {
		dictID = readLE32(dict, 4) // skip magic number
	}
	eSize, err := loadCEntropy(bs, dict)
	if err != 0 {
		return 0, err // loadCEntropy failed
	}

	if err := loadDictionaryContent(ms, nil, ws, params, dict[eSize:], dtlm, tfp); err != 0 {
		return 0, err
	}
	if tfp == tfp_forCDict {
		// The matchfinder may retain only a suffix of a large dictionary.
		// In particular, short-cache CDicts retain at most (1 << 24) - 2
		// bytes. Recheck the repcodes against the actual window so that
		// dictMatchState searches cannot underflow their match indices.
		loadedDictSize := ms.window.end() - ms.window.lowLimit
		if err := checkDictionaryRepCodes(&bs.rep, int(loadedDictSize)); err != 0 {
			return 0, err
		}
	}
	return dictID, 0
}

// compress_insertDictionary returns the dictionary's ID, or 0 if there is none.
func compress_insertDictionary(bs *compressedBlockState, ms *matchState, ls *ldmState, ws *cwksp, params *cctxParams, dict []byte, dictContentType dictContentType, dtlm dictTableLoadMethod, tfp tableFillPurpose) (uint32, ErrorCode) {
	if len(dict) < 8 {
		if dictContentType == dct_fullDict {
			return 0, Error_dictionary_wrong
		}
		return 0, 0
	}

	reset_compressedBlockState(bs)

	// dict restricted modes
	if dictContentType == dct_rawContent {
		return 0, loadDictionaryContent(ms, ls, ws, params, dict, dtlm, tfp)
	}

	if readLE32(dict, 0) != MAGIC_DICTIONARY {
		if dictContentType == dct_auto {
			return 0, loadDictionaryContent(ms, ls, ws, params, dict, dtlm, tfp)
		}
		return 0, Error_dictionary_wrong
	}

	// dict as full zstd dictionary
	return loadZstdDictionary(bs, ms, ws, params, dict, dtlm, tfp)
}

const (
	USE_CDICT_PARAMS_SRCSIZE_CUTOFF      = 128 * KB
	USE_CDICT_PARAMS_DICTSIZE_MULTIPLIER = 6
)

// useCDictParams tells if a source of the pledged size is compressed with the
// parameters of the cdict.
func useCDictParams(cdict *CDict, pledgedSrcSize uint64) bool {
	return pledgedSrcSize < USE_CDICT_PARAMS_SRCSIZE_CUTOFF ||
		pledgedSrcSize < uint64(len(cdict.dictContent))*USE_CDICT_PARAMS_DICTSIZE_MULTIPLIER ||
		pledgedSrcSize == CONTENTSIZE_UNKNOWN ||
		cdict.compressionLevel == 0
}

// compressBegin_internal starts a frame.
// Assumption : either dict OR cdict (or none) is non-nil, never both
func (cctx *CCtx) compressBegin_internal(dict []byte, dictContentType dictContentType, dtlm dictTableLoadMethod, cdict *CDict, params *cctxParams, pledgedSrcSize uint64, zbuff bufferedPolicy) ErrorCode {
	if cdict != nil {
		dict = cdict.dictContent
		dictContentType = cdict.dictContentType
		if len(dict) > 0 && useCDictParams(cdict, pledgedSrcSize) && params.attachDictPref != dictForceLoad {
			return cctx.resetCCtx_usingCDict(cdict, params, pledgedSrcSize, zbuff)
		}
	}

	if err := cctx.resetCCtx_internal(params, pledgedSrcSize, len(dict), crp_makeClean, zbuff); err != 0 {
		return err
	}
	dictID, err := compress_insertDictionary(cctx.blockState.prevCBlock, &cctx.blockState.matchState, &cctx.ldmState, &cctx.workspace, &cctx.appliedParams, dict, dictContentType, dtlm, tfp_forCCtx)
	if err != 0 {
		return err // compress_insertDictionary failed
	}
	cctx.dictID = dictID
	cctx.dictContentSize = len(dict)
	return 0
}

func (cctx *CCtx) compressBegin_advanced_internal(dict []byte, dictContentType dictContentType, dtlm dictTableLoadMethod, cdict *CDict, params *cctxParams, pledgedSrcSize uint64) ErrorCode {
	// compression parameters verification and optimization
	if err := checkCParams(params.cParams); err != 0 {
		return err
	}
	return cctx.compressBegin_internal(dict, dictContentType, dtlm, cdict, params, pledgedSrcSize, zb_not_buffered)
}

// writeEpilogue ends a frame.
// Returns the nb of bytes written into dst (or an error code)
func (cctx *CCtx) writeEpilogue(dst []byte) (int, ErrorCode) {
	op := 0
	if cctx.stage == cs_created {
		return 0, Error_stage_wrong // init missing
	}

	// special case : empty frame
	if cctx.stage == cs_init {
		fhSize, err := writeFrameHeader(dst, &cctx.appliedParams, 0, 0)
		if err != 0 {
			return 0, err // writeFrameHeader failed
		}
		op += fhSize
		cctx.stage = cs_ongoing
	}

	if cctx.stage != cs_ending {
		// write one last empty block, make it the "last" block
		n, err := writeLastEmptyBlock(dst[op:])
		if err != 0 {
			return 0, err // no room for epilogue
		}
		op += n
	}

	if cctx.appliedParams.fParams.checksumFlag {
		checksum := uint32(XXH64_digest(&cctx.xxhState))
		if len(dst)-op < 4 {
			return 0, Error_dstSize_tooSmall // no room for checksum
		}
		writeLE32(dst, op, checksum)
		op += 4
	}

	cctx.stage = cs_created // return to "created but no init" status
	return op, 0
}

// compressEnd is ZSTD_compressEnd_public.
func (cctx *CCtx) compressEnd(dst, src []byte) (int, ErrorCode) {
	cSize, err := cctx.compressContinue_internal(dst, src, true, true)
	if err != 0 {
		return 0, err // compressContinue_internal failed
	}
	endResult, err := cctx.writeEpilogue(dst[cSize:])
	if err != 0 {
		return 0, err // writeEpilogue failed
	}
	if cctx.pledgedSrcSizePlusOne != 0 { // control src size
		if cctx.pledgedSrcSizePlusOne != cctx.consumedSrcSize+1 {
			return 0, Error_srcSize_wrong // pledgedSrcSize is not realSrcSize
		}
	}
	return cSize + endResult, 0
}

// ---- Dictionary API ----

func (cdict *CDict) init_internal(dict []byte, dictLoadMethod dictLoadMethod, dictContentType dictContentType, params cctxParams) ErrorCode {
	cdict.matchState.cParams = params.cParams
	cdict.matchState.dedicatedDictSearch = params.enableDedicatedDictSearch
	if dictLoadMethod == dlm_byRef {
		cdict.dictContent = dict
	} else {
		cdict.dictContent = append([]byte(nil), dict...)
	}
	cdict.dictContentType = dictContentType

	// Reset the state to no dictionary
	reset_compressedBlockState(&cdict.cBlockState)
	hSize, chainSize, h3Size, _ := matchStateTableSizes(&params.cParams, params.useRowMatchFinder, params.enableDedicatedDictSearch, resetTarget_CDict)
	if bigarray.Refused(4 * (hSize + chainSize + h3Size)) {
		return Error_memory_allocation
	}
	cdict.workspace.newTables(hSize + chainSize + h3Size)
	reset_matchState(&cdict.matchState, &cdict.workspace, &params.cParams, params.useRowMatchFinder, crp_makeClean, irp_reset, resetTarget_CDict)
	// (Maybe) load the dictionary
	// Skips loading the dictionary if it is < 8 bytes.
	params.compressionLevel = CLEVEL_DEFAULT
	params.fParams.contentSizeFlag = true
	dictID, err := compress_insertDictionary(&cdict.cBlockState, &cdict.matchState, nil, &cdict.workspace, &params, cdict.dictContent, dictContentType, dtlm_full, tfp_forCDict)
	if err != 0 {
		return err // compress_insertDictionary failed
	}
	cdict.dictID = dictID
	return 0
}

func createCDict_advanced(dict []byte, dictLoadMethod dictLoadMethod, dictContentType dictContentType, cParams compressionParameters) *CDict {
	var params cctxParams
	params.init(0)
	params.cParams = cParams
	return createCDict_advanced2(dict, dictLoadMethod, dictContentType, &params)
}

func createCDict_advanced2_internal(dict []byte, dictLoadMethod dictLoadMethod, dictContentType dictContentType, originalCctxParams *cctxParams) (*CDict, ErrorCode) {
	cctxParams := *originalCctxParams
	var cParams compressionParameters
	if cctxParams.enableDedicatedDictSearch {
		cParams = dedicatedDictSearch_getCParams(cctxParams.compressionLevel, len(dict))
		overrideCParams(&cParams, &cctxParams.cParams)
	} else {
		cParams = getCParamsFromCCtxParams(&cctxParams, CONTENTSIZE_UNKNOWN, len(dict), cpm_createCDict)
	}

	if !dedicatedDictSearch_isSupported(&cParams) {
		// Fall back to non-DDSS params
		cctxParams.enableDedicatedDictSearch = false
		cParams = getCParamsFromCCtxParams(&cctxParams, CONTENTSIZE_UNKNOWN, len(dict), cpm_createCDict)
	}

	cctxParams.cParams = cParams
	cctxParams.useRowMatchFinder = resolveRowMatchFinderMode(cctxParams.useRowMatchFinder, &cParams)

	cdict := &CDict{
		compressionLevel:  NO_CLEVEL, // signals advanced API usage
		useRowMatchFinder: cctxParams.useRowMatchFinder,
	}
	if err := cdict.init_internal(dict, dictLoadMethod, dictContentType, cctxParams); err != 0 {
		return nil, err
	}
	return cdict, 0
}

func createCDict_advanced2(dict []byte, dictLoadMethod dictLoadMethod, dictContentType dictContentType, originalCctxParams *cctxParams) *CDict {
	cdict, _ := createCDict_advanced2_internal(dict, dictLoadMethod, dictContentType, originalCctxParams)
	return cdict
}

// CreateCDict is ZSTD_createCDict: it returns nil if the dictionary is not
// valid.
func CreateCDict(dict []byte, compressionLevel int) *CDict {
	cParams := getCParams_internal(compressionLevel, CONTENTSIZE_UNKNOWN, len(dict), cpm_createCDict)
	cdict := createCDict_advanced(dict, dlm_byCopy, dct_auto, cParams)
	if cdict != nil {
		cdict.compressionLevel = compressionLevel
		if compressionLevel == 0 {
			cdict.compressionLevel = CLEVEL_DEFAULT
		}
	}
	return cdict
}

// GetDictID is ZSTD_getDictID_fromCDict: the dictID of the dictionary loaded
// into cdict. If it is 0, the dictionary is not conformant to Zstandard
// specification, or empty.
// Non-conformant dictionaries can still be loaded, but as content-only dictionaries.
func (cdict *CDict) GetDictID() uint32 { return cdict.dictID }

func (cctx *CCtx) compressBegin_usingCDict_internal(cdict *CDict, fParams frameParameters, pledgedSrcSize uint64) ErrorCode {
	if cdict == nil {
		return Error_dictionary_wrong
	}

	// Initialize the cctxParams from the cdict
	params := parameters{fParams: fParams}
	if useCDictParams(cdict, pledgedSrcSize) {
		params.cParams = cdict.matchState.cParams
	} else {
		params.cParams = getCParams(cdict.compressionLevel, pledgedSrcSize, len(cdict.dictContent))
	}
	var cctxParams cctxParams
	cctxParams.init_internal(&params, cdict.compressionLevel)
	// Increase window log to fit the entire dictionary and source if the
	// source size is known. Limit the increase to 19, which is the
	// window log for compression level 1 with the largest source size.
	if pledgedSrcSize != CONTENTSIZE_UNKNOWN {
		limitedSrcSize := uint32(min(pledgedSrcSize, 1<<19))
		limitedSrcLog := uint32(1)
		if limitedSrcSize > 1 {
			limitedSrcLog = highbit32(limitedSrcSize-1) + 1
		}
		cctxParams.cParams.windowLog = max(cctxParams.cParams.windowLog, limitedSrcLog)
	}
	return cctx.compressBegin_internal(nil, dct_auto, dtlm_fast, cdict, &cctxParams, pledgedSrcSize, zb_not_buffered)
}

// compressBegin_usingCDict is ZSTD_compressBegin_usingCDict_deprecated.
func (cctx *CCtx) compressBegin_usingCDict(cdict *CDict) ErrorCode {
	return cctx.compressBegin_usingCDict_internal(cdict, frameParameters{}, CONTENTSIZE_UNKNOWN)
}

// compress_usingCDict is ZSTD_compress_usingCDict: compression using a digested
// Dictionary.
// Note that compression parameters are decided at CDict creation time
// while frame parameters are hardcoded
func (cctx *CCtx) compress_usingCDict(dst, src []byte, cdict *CDict) (int, ErrorCode) {
	fParams := frameParameters{contentSizeFlag: true}
	if err := cctx.compressBegin_usingCDict_internal(cdict, fParams, uint64(len(src))); err != 0 {
		return 0, err // will check if cdict != nil
	}
	n, err := cctx.compressEnd(dst, src)
	cctx.releaseWork()
	return n, err
}

// ---- Streaming ----

// CStreamInSize is ZSTD_CStreamInSize.
func CStreamInSize() int { return BLOCKSIZE_MAX }

// CStreamOutSize is ZSTD_CStreamOutSize.
func CStreamOutSize() int {
	return CompressBound(BLOCKSIZE_MAX) + blockHeaderSize + 4 // 32-bits hash
}

func getCParamMode(cdict *CDict, params *cctxParams, pledgedSrcSize uint64) cParamMode {
	if cdict != nil && shouldAttachDict(cdict, params, pledgedSrcSize) {
		return cpm_attachDict
	}
	return cpm_noAttachDict
}

func (cctx *CCtx) nextInputSizeHint() int {
	if cctx.appliedParams.inBufferMode == bm_stable {
		return cctx.blockSizeMax - cctx.stableIn_notConsumed
	}
	hintInSize := cctx.inBuffTarget - cctx.inBuffPos
	if hintInSize == 0 {
		hintInSize = cctx.blockSizeMax
	}
	return hintInSize
}

// compressStream_generic is the internal function for all compressStream
// variants. Returns a hint size for next input to complete ongoing block
func (zcs *CCtx) compressStream_generic(output *OutBuffer, input *InBuffer, flushMode EndDirective) (int, ErrorCode) {
	src := input.Src
	dst := output.Dst
	if zcs.appliedParams.inBufferMode == bm_stable {
		input.Pos -= zcs.stableIn_notConsumed
		zcs.stableIn_notConsumed = 0
	}
	ip := input.Pos
	op := output.Pos
	inputBuffered := zcs.appliedParams.inBufferMode == bm_buffered
	outputStable := zcs.appliedParams.outBufferMode == bm_stable

loop:
	for {
		switch zcs.streamStage {
		case zcss_init:
			return 0, Error_init_missing

		case zcss_load:
			if flushMode == E_end &&
				(len(dst)-op >= CompressBound(len(src)-ip) || // Enough output space
					outputStable) && // OR we are allowed to return dstSizeTooSmall
				zcs.inBuffPos == 0 {
				// shortcut to compression pass directly into output buffer
				cSize, err := zcs.compressEnd(dst[op:], src[ip:])
				if err != 0 {
					return 0, err // compressEnd failed
				}
				ip = len(src)
				op += cSize
				zcs.frameEnded = true
				zcs.reset(Reset_session_only)
				break loop
			}
			// complete loading into inBuffer in buffered mode
			if inputBuffered {
				loaded := limitCopy(zcs.inBuff[zcs.inBuffPos:zcs.inBuffTarget], src[ip:])
				zcs.inBuffPos += loaded
				ip += loaded
				if flushMode == E_continue && zcs.inBuffPos < zcs.inBuffTarget {
					// not enough input to fill full block : stop here
					break loop
				}
				if flushMode == E_flush && zcs.inBuffPos == zcs.inToCompress {
					// empty
					break loop
				}
			} else {
				if flushMode == E_continue && len(src)-ip < zcs.blockSizeMax {
					// can't compress a full block : stop here
					zcs.stableIn_notConsumed = len(src) - ip
					ip = len(src) // pretend to have consumed input
					break loop
				}
				if flushMode == E_flush && ip == len(src) {
					// empty
					break loop
				}
			}
			// compress current block (note : this stage cannot be stopped in the middle)
			var iSrc []byte
			var lastBlock bool
			if inputBuffered {
				iSrc = zcs.inBuff[zcs.inToCompress:zcs.inBuffPos]
				lastBlock = flushMode == E_end && ip == len(src)
			} else {
				iSize := min(len(src)-ip, zcs.blockSizeMax)
				iSrc = src[ip : ip+iSize]
				lastBlock = flushMode == E_end && ip+iSize == len(src)
			}
			// compress into output buffer, to skip flush stage
			direct := len(dst)-op >= CompressBound(len(iSrc)) || outputStable
			cDst := zcs.outBuff
			if direct {
				cDst = dst[op:]
			}
			var cSize int
			var err ErrorCode
			if lastBlock {
				cSize, err = zcs.compressEnd(cDst, iSrc)
			} else {
				cSize, err = zcs.compressContinue(cDst, iSrc)
			}
			if inputBuffered {
				if err != 0 {
					return 0, err
				}
				zcs.frameEnded = lastBlock
				// prepare next block
				zcs.inBuffTarget = zcs.inBuffPos + zcs.blockSizeMax
				if zcs.inBuffTarget > len(zcs.inBuff) {
					zcs.inBuffPos, zcs.inBuffTarget = 0, zcs.blockSizeMax
				}
				zcs.inToCompress = zcs.inBuffPos
			} else {
				// Consume the input prior to error checking to mirror buffered mode.
				ip += len(iSrc)
				if err != 0 {
					return 0, err
				}
				zcs.frameEnded = lastBlock
			}
			if direct { // no need to flush
				op += cSize
				if zcs.frameEnded {
					// Frame completed directly in outBuffer
					zcs.reset(Reset_session_only)
					break loop
				}
				continue
			}
			zcs.outBuffContentSize = cSize
			zcs.outBuffFlushedSize = 0
			zcs.streamStage = zcss_flush // pass-through to flush stage
		}

		// zcss_flush
		toFlush := zcs.outBuffContentSize - zcs.outBuffFlushedSize
		flushed := limitCopy(dst[op:], zcs.outBuff[zcs.outBuffFlushedSize:zcs.outBuffContentSize])
		op += flushed
		zcs.outBuffFlushedSize += flushed
		if toFlush != flushed {
			// flush not fully completed, presumably because dst is too small
			break
		}
		zcs.outBuffContentSize, zcs.outBuffFlushedSize = 0, 0
		if zcs.frameEnded {
			// Frame completed on flush
			zcs.reset(Reset_session_only)
			break
		}
		zcs.streamStage = zcss_load
	}

	input.Pos = ip
	output.Pos = op
	if zcs.frameEnded {
		return 0, 0
	}
	return zcs.nextInputSizeHint(), 0
}

// setBufferExpectations sets the expected input/output buffer after a
// compression call.
// This is validated at the start of the next compression call.
func (cctx *CCtx) setBufferExpectations(output *OutBuffer, input *InBuffer) {
	if cctx.appliedParams.inBufferMode == bm_stable {
		cctx.expectedInBuffer = *input
	}
	if cctx.appliedParams.outBufferMode == bm_stable {
		cctx.expectedOutBufferSize = len(output.Dst) - output.Pos
	}
}

// checkBufferStability validates that the input/output buffers match the
// expectations set by setBufferExpectations.
func (cctx *CCtx) checkBufferStability(output *OutBuffer, input *InBuffer) ErrorCode {
	if cctx.appliedParams.inBufferMode == bm_stable {
		expect := &cctx.expectedInBuffer
		if unsafe.SliceData(expect.Src) != unsafe.SliceData(input.Src) || expect.Pos != input.Pos {
			return Error_stabilityCondition_notRespected // c_stableInBuffer enabled but input differs!
		}
	}
	if cctx.appliedParams.outBufferMode == bm_stable {
		if cctx.expectedOutBufferSize != len(output.Dst)-output.Pos {
			return Error_stabilityCondition_notRespected // c_stableOutBuffer enabled but output size differs!
		}
	}
	return 0
}

// init_compressStream2 starts a frame. If endOp == E_end, inSize becomes
// pledgedSrcSize. Otherwise, it's ignored.
func (cctx *CCtx) init_compressStream2(endOp EndDirective, inSize int) ErrorCode {
	params := cctx.requestedParams
	prefixDict := cctx.prefixDict
	if err := cctx.initLocalDict(); err != 0 { // Init the local dict if present.
		return err
	}
	cctx.clearPrefixDict() // single usage
	if cctx.cdict != nil && cctx.localDict.cdict == nil {
		// Let the cdict's compression level take priority over the requested params.
		// But do not take the cdict's compression level if the "cdict" is actually a localDict
		// generated from initLocalDict.
		params.compressionLevel = cctx.cdict.compressionLevel
	}
	if endOp == E_end {
		cctx.pledgedSrcSizePlusOne = uint64(inSize) + 1 // auto-determine pledgedSrcSize
	}
	pledgedSrcSize := cctx.pledgedSrcSizePlusOne - 1

	dictSize := 0
	if len(prefixDict.dict) != 0 {
		dictSize = len(prefixDict.dict)
	} else if cctx.cdict != nil {
		dictSize = len(cctx.cdict.dictContent)
	}
	mode := getCParamMode(cctx.cdict, &params, pledgedSrcSize)
	params.cParams = getCParamsFromCCtxParams(&params, pledgedSrcSize, dictSize, mode)

	params.postBlockSplitter = resolveBlockSplitterMode(params.postBlockSplitter, &params.cParams)
	params.ldmParams.enableLdm = resolveEnableLdm(params.ldmParams.enableLdm, &params.cParams)
	params.useRowMatchFinder = resolveRowMatchFinderMode(params.useRowMatchFinder, &params.cParams)
	params.maxBlockSize = resolveMaxBlockSize(params.maxBlockSize)

	if pledgedSrcSize <= ZSTDMT_JOBSIZE_MIN {
		params.nbWorkers = 0 // do not invoke multi-threading when src size is too small
	}
	if params.nbWorkers > 0 {
		// mt context creation
		if cctx.mtctx == nil {
			cctx.mtctx = createMTCCtx(params.nbWorkers)
			cctx.mtctx.guardWorker = cctx.guardWorker
		}
		// mt compression
		if err := cctx.mtctx.initCStream_internal(prefixDict.dict, prefixDict.dictContentType, cctx.cdict, params, pledgedSrcSize); err != 0 {
			return err
		}
		cctx.dictID = 0
		cctx.dictContentSize = len(prefixDict.dict)
		if cctx.cdict != nil {
			cctx.dictID = cctx.cdict.dictID
			cctx.dictContentSize = len(cctx.cdict.dictContent)
		}
		cctx.consumedSrcSize = 0
		cctx.producedCSize = 0
		cctx.streamStage = zcss_load
		cctx.appliedParams = params
		return 0
	}

	if err := cctx.compressBegin_internal(prefixDict.dict, prefixDict.dictContentType, dtlm_fast, cctx.cdict, &params, pledgedSrcSize, zb_buffered); err != 0 {
		return err
	}
	cctx.inToCompress = 0
	cctx.inBuffPos = 0
	cctx.inBuffTarget = 0
	if cctx.appliedParams.inBufferMode == bm_buffered {
		// for small input: avoid automatic flush on reaching end of block, since
		// it would require to add a 3-bytes null block to end frame
		cctx.inBuffTarget = cctx.blockSizeMax + int(bool2u32(uint64(cctx.blockSizeMax) == pledgedSrcSize))
	}
	cctx.outBuffContentSize, cctx.outBuffFlushedSize = 0, 0
	cctx.streamStage = zcss_load
	cctx.frameEnded = false
	return 0
}

// CompressStream2 is ZSTD_compressStream2. It returns a minimum amount of data
// remaining to be flushed from internal buffers.
func (cctx *CCtx) CompressStream2(output *OutBuffer, input *InBuffer, endOp EndDirective) (uint64, error) {
	remaining, err := cctx.compressStream2(output, input, endOp)
	return uint64(remaining), err.err()
}

func (cctx *CCtx) compressStream2(output *OutBuffer, input *InBuffer, endOp EndDirective) (int, ErrorCode) {
	// check conditions
	if output.Pos > len(output.Dst) {
		return 0, Error_dstSize_tooSmall // invalid output buffer
	}
	if input.Pos > len(input.Src) {
		return 0, Error_srcSize_wrong // invalid input buffer
	}
	if endOp < E_continue || endOp > E_end {
		return 0, Error_parameter_outOfBound // invalid endDirective
	}

	// transparent initialization stage
	if cctx.streamStage == zcss_init {
		inputSize := len(input.Src) - input.Pos // no obligation to start from pos==0
		totalInputSize := inputSize + cctx.stableIn_notConsumed
		if cctx.stableIn_notConsumed != 0 { // not the first time
			// check stable source guarantees, including when this call starts compression
			if cctx.requestedParams.inBufferMode != bm_stable || // disabled while input is pending
				unsafe.SliceData(input.Src) != unsafe.SliceData(cctx.expectedInBuffer.Src) || // wrong src pointer
				input.Pos != len(cctx.expectedInBuffer.Src) { // externally modified pos
				return 0, Error_stabilityCondition_notRespected
			}
		}
		if cctx.requestedParams.inBufferMode == bm_stable && // input is presumed stable, across invocations
			endOp == E_continue && // no flush requested, more input to come
			totalInputSize < BLOCKSIZE_MAX { // not even reached one block yet
			// pretend input was consumed, to give a sense forward progress
			input.Pos = len(input.Src)
			// save stable inBuffer, for later control, and flush/end
			cctx.expectedInBuffer = *input
			// but actually input wasn't consumed, so keep track of position from where compression shall resume
			cctx.stableIn_notConsumed += inputSize
			// don't initialize yet, wait for the first block of flush() order, for better parameters adaptation
			if cctx.requestedParams.format == f_zstd1 { // at least some header to produce
				return 6, 0
			}
			return 2, 0
		}
		if err := cctx.init_compressStream2(endOp, totalInputSize); err != 0 {
			return 0, err // compressStream2 initialization failed
		}
		cctx.setBufferExpectations(output, input) // Set initial buffer expectations now that we've initialized
	}
	// end of transparent initialization stage

	if err := cctx.checkBufferStability(output, input); err != 0 {
		return 0, err // invalid buffers
	}
	// compression stage
	if cctx.appliedParams.nbWorkers > 0 {
		return cctx.compressStream2_mt(output, input, endOp)
	}
	if _, err := cctx.compressStream_generic(output, input, endOp); err != 0 {
		return 0, err
	}
	cctx.setBufferExpectations(output, input)
	return cctx.outBuffContentSize - cctx.outBuffFlushedSize, 0 // remaining to flush
}

func (cctx *CCtx) compressStream2_mt(output *OutBuffer, input *InBuffer, endOp EndDirective) (flushMin int, err ErrorCode) {
	// control src size before handing input to workers :
	// once a job is posted, its output can no longer be withheld.
	// Once the frame is ended, remaining input belongs to the next frame.
	if cctx.pledgedSrcSizePlusOne != 0 && !cctx.mtctx.isFrameEnded() {
		srcSizeIfAllConsumed := cctx.consumedSrcSize + uint64(cctx.stableIn_notConsumed) + uint64(len(input.Src)-input.Pos)
		if srcSizeIfAllConsumed+1 > cctx.pledgedSrcSizePlusOne ||
			endOp == E_end && srcSizeIfAllConsumed+1 != cctx.pledgedSrcSizePlusOne {
			return 0, Error_srcSize_wrong
		}
	}
	if cctx.cParamsChanged {
		cctx.mtctx.updateCParams_whileCompressing(&cctx.requestedParams)
		cctx.cParamsChanged = false
	}
	if cctx.stableIn_notConsumed != 0 {
		// some early data was skipped - make it available for consumption
		input.Pos -= cctx.stableIn_notConsumed
		cctx.stableIn_notConsumed = 0
	}
	for {
		ipos := input.Pos
		opos := output.Pos
		flushMin, err = cctx.mtctx.compressStream_generic(output, input, endOp)
		cctx.consumedSrcSize += uint64(input.Pos - ipos)
		cctx.producedCSize += uint64(output.Pos - opos)
		if err != 0 || endOp == E_end && flushMin == 0 { // compression completed
			cctx.reset(Reset_session_only)
		}
		if err != 0 {
			return 0, err // compressStream_generic failed
		}

		if endOp == E_continue {
			// We only require some progress with E_continue, not maximal progress.
			// We're done if we've consumed or produced any bytes, or either buffer is
			// full.
			if input.Pos != ipos || output.Pos != opos || input.Pos == len(input.Src) || output.Pos == len(output.Dst) {
				break
			}
		} else {
			// We require maximal progress. We're done when the flush is complete or the
			// output buffer is full.
			if flushMin == 0 || output.Pos == len(output.Dst) {
				break
			}
		}
	}
	// Either we don't require maximum forward progress, we've finished the
	// flush, or we are out of output space.
	cctx.setBufferExpectations(output, input)
	return flushMin, 0
}

// ---- Pre-defined compression levels ----

// MaxCLevel is ZSTD_maxCLevel.
func MaxCLevel() int { return MAX_CLEVEL }

// MinCLevel is ZSTD_minCLevel.
func MinCLevel() int { return -TARGETLENGTH_MAX }

// DefaultCLevel is ZSTD_defaultCLevel.
func DefaultCLevel() int { return CLEVEL_DEFAULT }

func dedicatedDictSearch_getCParams(compressionLevel int, dictSize int) compressionParameters {
	cParams := getCParams_internal(compressionLevel, 0, dictSize, cpm_createCDict)
	switch cParams.strategy {
	case greedy, lazy, lazy2:
		cParams.hashLog += LAZY_DDSS_BUCKET_LOG
	}
	return cParams
}

func dedicatedDictSearch_isSupported(cParams *compressionParameters) bool {
	return cParams.strategy >= greedy &&
		cParams.strategy <= lazy2 &&
		cParams.hashLog > cParams.chainLog &&
		cParams.chainLog <= 24
}

// dedicatedDictSearch_revertCParams reverses the adjustment applied to cparams
// when enabling dedicated dict search. This is used to recover the params set to
// be used in the working context. (Otherwise, those tables would also grow.)
func dedicatedDictSearch_revertCParams(cParams *compressionParameters) {
	switch cParams.strategy {
	case greedy, lazy, lazy2:
		cParams.hashLog -= LAZY_DDSS_BUCKET_LOG
		if cParams.hashLog < HASHLOG_MIN {
			cParams.hashLog = HASHLOG_MIN
		}
	}
}

func getCParamRowSize(srcSizeHint uint64, dictSize int, mode cParamMode) uint64 {
	if mode == cpm_attachDict {
		dictSize = 0
	}
	unknown := srcSizeHint == CONTENTSIZE_UNKNOWN
	if unknown && dictSize == 0 {
		return CONTENTSIZE_UNKNOWN
	}
	addedSize := uint64(0)
	if unknown && dictSize > 0 {
		addedSize = 500
	}
	return srcSizeHint + uint64(dictSize) + addedSize
}

// getCParams_internal returns the compressionParameters structure for a selected
// compression level, srcSize and dictSize.
// Note: srcSizeHint 0 means 0, use CONTENTSIZE_UNKNOWN for unknown.
//
//	Use dictSize == 0 for unknown or unused.
//
// Note: mode controls how we treat the dictSize. See docs for cParamMode.
func getCParams_internal(compressionLevel int, srcSizeHint uint64, dictSize int, mode cParamMode) compressionParameters {
	rSize := getCParamRowSize(srcSizeHint, dictSize, mode)
	tableID := bool2u32(rSize <= 256*KB) + bool2u32(rSize <= 128*KB) + bool2u32(rSize <= 16*KB)

	// row
	row := compressionLevel
	switch {
	case compressionLevel == 0:
		row = CLEVEL_DEFAULT // 0 == default
	case compressionLevel < 0:
		row = 0 // entry 0 is baseline for fast mode
	case compressionLevel > MAX_CLEVEL:
		row = MAX_CLEVEL
	}

	cp := defaultCParameters[tableID][row]
	// acceleration factor
	if compressionLevel < 0 {
		cp.targetLength = uint32(-max(MinCLevel(), compressionLevel))
	}
	// refine parameters based on srcSize & dictSize
	return adjustCParams_internal(cp, srcSizeHint, uint64(dictSize), mode, ps_auto)
}

// getCParams is ZSTD_getCParams. Size values are optional, provide 0 if not
// known or unused.
func getCParams(compressionLevel int, srcSizeHint uint64, dictSize int) compressionParameters {
	if srcSizeHint == 0 {
		srcSizeHint = CONTENTSIZE_UNKNOWN
	}
	return getCParams_internal(compressionLevel, srcSizeHint, dictSize, cpm_unknown)
}

// getParams is ZSTD_getParams: same idea as getCParams.
// Fields of frameParameters are set to default values
func getParams(compressionLevel int, srcSizeHint uint64, dictSize int) parameters {
	return parameters{
		cParams: getCParams(compressionLevel, srcSizeHint, dictSize),
		fParams: frameParameters{contentSizeFlag: true},
	}
}
