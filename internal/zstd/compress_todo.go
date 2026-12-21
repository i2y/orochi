// The functions of the compressor that are not translated yet.

package zstd

const (
	ZSTDMT_NBWORKERS_MAX   = 256
	ZSTDMT_JOBSIZE_MIN     = 512 * KB
	ZSTDMT_JOBSIZE_MAX     = 1024 * MB
	LAZY_DDSS_BUCKET_LOG   = 2
	ROW_HASH_TAG_BITS      = 8
	LDM_DEFAULT_WINDOW_LOG = WINDOWLOG_LIMIT_DEFAULT
)

func allocTables(n int) []uint32 { return make([]uint32, n) }
func freeTables([]uint32)        {}
func allocBytes(n int) []byte    { return make([]byte, n) }

type mtCCtx struct{}

func createMTCCtx(int) *mtCCtx                             { panic("mt") }
func (*mtCCtx) waitForPendingJobs()                        {}
func (*mtCCtx) isFrameEnded() bool                         { panic("mt") }
func (*mtCCtx) updateCParams_whileCompressing(*cctxParams) {}
func (*mtCCtx) initCStream_internal([]byte, dictContentType, *CDict, cctxParams, uint64) ErrorCode {
	panic("mt")
}
func (*mtCCtx) compressStream_generic(*OutBuffer, *InBuffer, EndDirective) (int, ErrorCode) {
	panic("mt")
}

func (*CCtx) compressBlock_targetCBlockSize([]byte, int, int, bool) (int, ErrorCode) { panic("super") }

func ldm_adjustParameters(*ldmParams, *compressionParameters) {}
func ldm_getMaxNbSeq(ldmParams, int) int                      { return 0 }
func ldm_skipRawSeqStoreBytes(*rawSeqStore, int)              {}
func ldm_skipSequences(*rawSeqStore, int, uint32)             {}
func ldm_fillHashTable(*ldmState, int, int, *ldmParams)       { panic("ldm") }
func ldm_generateSequences(*ldmState, *rawSeqStore, *ldmParams, int, int) ErrorCode {
	panic("ldm")
}
func ldm_blockCompress(*rawSeqStore, *matchState, *seqStore, *[REP_NUM]uint32, paramSwitch, int, int) int {
	panic("ldm")
}

func fillDoubleHashTable(*matchState, int, dictTableLoadMethod, tableFillPurpose) { panic("dfast") }
func dedicatedDictSearch_lazy_loadDictionary(*matchState, int)                    { panic("lazy") }
func row_update(*matchState, int)                                                 { panic("lazy") }
func insertAndFindFirstIndex(*matchState, int)                                    { panic("lazy") }
func updateTree(*matchState, int, int)                                            { panic("opt") }
func compressBlock_btlazy2(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btlazy2")
}
func compressBlock_btlazy2_dictMatchState(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btlazy2_dictMatchState")
}
func compressBlock_btlazy2_extDict(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btlazy2_extDict")
}
func compressBlock_btopt(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btopt")
}
func compressBlock_btopt_dictMatchState(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btopt_dictMatchState")
}
func compressBlock_btopt_extDict(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btopt_extDict")
}
func compressBlock_btultra(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btultra")
}
func compressBlock_btultra_dictMatchState(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btultra_dictMatchState")
}
func compressBlock_btultra_extDict(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btultra_extDict")
}
func compressBlock_btultra2(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_btultra2")
}
func compressBlock_doubleFast(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_doubleFast")
}
func compressBlock_doubleFast_dictMatchState(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_doubleFast_dictMatchState")
}
func compressBlock_doubleFast_extDict(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_doubleFast_extDict")
}
func compressBlock_greedy(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy")
}
func compressBlock_greedy_dedicatedDictSearch(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy_dedicatedDictSearch")
}
func compressBlock_greedy_dedicatedDictSearch_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy_dedicatedDictSearch_row")
}
func compressBlock_greedy_dictMatchState(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy_dictMatchState")
}
func compressBlock_greedy_dictMatchState_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy_dictMatchState_row")
}
func compressBlock_greedy_extDict(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy_extDict")
}
func compressBlock_greedy_extDict_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy_extDict_row")
}
func compressBlock_greedy_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_greedy_row")
}
func compressBlock_lazy(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy")
}
func compressBlock_lazy_dedicatedDictSearch(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy_dedicatedDictSearch")
}
func compressBlock_lazy_dedicatedDictSearch_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy_dedicatedDictSearch_row")
}
func compressBlock_lazy_dictMatchState(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy_dictMatchState")
}
func compressBlock_lazy_dictMatchState_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy_dictMatchState_row")
}
func compressBlock_lazy_extDict(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy_extDict")
}
func compressBlock_lazy_extDict_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy_extDict_row")
}
func compressBlock_lazy_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy_row")
}
func compressBlock_lazy2(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2")
}
func compressBlock_lazy2_dedicatedDictSearch(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2_dedicatedDictSearch")
}
func compressBlock_lazy2_dedicatedDictSearch_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2_dedicatedDictSearch_row")
}
func compressBlock_lazy2_dictMatchState(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2_dictMatchState")
}
func compressBlock_lazy2_dictMatchState_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2_dictMatchState_row")
}
func compressBlock_lazy2_extDict(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2_extDict")
}
func compressBlock_lazy2_extDict_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2_extDict_row")
}
func compressBlock_lazy2_row(*matchState, *seqStore, *[REP_NUM]uint32, int, int) int {
	panic("compressBlock_lazy2_row")
}
