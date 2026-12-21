// The functions of the compressor that are not translated yet.

package zstd

const (
	ZSTDMT_NBWORKERS_MAX = 256
	ZSTDMT_JOBSIZE_MIN   = 512 * KB
	ZSTDMT_JOBSIZE_MAX   = 1024 * MB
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
