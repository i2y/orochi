// Go translation of zstd 1.6.0's lib/compress/zstdmt_compress.c and zstdmt_compress.h.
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
	"sync"
	"unsafe"

	"github.com/i2y/orochi/internal/bigarray"
)

const (
	ZSTDMT_NBWORKERS_MAX = 256
	ZSTDMT_JOBSIZE_MIN   = 512 * KB
	ZSTDMT_JOBLOG_MAX    = 30
	ZSTDMT_JOBSIZE_MAX   = 1024 * MB
)

// maxRoundBuff limits the size of the round buffer.
//
// orochi: C returns the error memory_allocation when malloc fails. The Go
// runtime ends the process when the system refuses the memory, so sizes that no
// machine has are refused here. The largest parameters ask for 260 GB.
const maxRoundBuff = 32 << 30

// ---- Buffer Pool ----

// bufferPool is ZSTDMT_bufferPool.
type bufferPool struct {
	mu           sync.Mutex
	bufferSize   int
	totalBuffers int
	buffers      [][]byte
}

// BUF_POOL_MAX_NB_BUFFERS: buffers in the pool: a set number of buffers is
// needed for the jobs in flight, and some for those that wait to be flushed.
func BUF_POOL_MAX_NB_BUFFERS(nbWorkers int) int { return 2*nbWorkers + 3 }

func (pool *bufferPool) setBufferSize(bSize int) {
	pool.mu.Lock()
	pool.bufferSize = bSize
	pool.mu.Unlock()
}

func (pool *bufferPool) getBuffer() []byte {
	pool.mu.Lock()
	bSize := pool.bufferSize
	if n := len(pool.buffers); n > 0 { // try to use an existing buffer
		buf := pool.buffers[n-1]
		pool.buffers[n-1] = nil
		pool.buffers = pool.buffers[:n-1]
		if len(buf) >= bSize && len(buf)>>3 <= bSize {
			// large enough, but not too much
			pool.mu.Unlock()
			return buf
		}
		// size conditions not respected : scratch this buffer, create new one
	}
	pool.mu.Unlock()
	return byteArrays.get(bSize)
}

// releaseBuffer stores the buffer for later re-use.
func (pool *bufferPool) releaseBuffer(buf []byte) {
	if buf == nil {
		return
	}
	pool.mu.Lock()
	if len(pool.buffers) < pool.totalBuffers {
		pool.buffers = append(pool.buffers, buf) // stored for later use
	}
	pool.mu.Unlock()
}

// recycle hands the buffers back, for other contexts.
func (pool *bufferPool) recycle() {
	for _, buf := range pool.buffers {
		byteArrays.put(buf)
	}
	pool.buffers = nil
}

// ---- Seq Pool ----

// seqPool is ZSTDMT_seqPool.
type seqPool struct {
	mu           sync.Mutex
	nbSeq        int
	totalBuffers int
	buffers      [][]rawSeq
}

func (pool *seqPool) setNbSeq(nbSeq int) {
	pool.mu.Lock()
	pool.nbSeq = nbSeq
	pool.mu.Unlock()
}

func (pool *seqPool) getSeq() rawSeqStore {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.nbSeq == 0 {
		return rawSeqStore{}
	}
	if n := len(pool.buffers); n > 0 {
		seq := pool.buffers[n-1]
		pool.buffers = pool.buffers[:n-1]
		if len(seq) >= pool.nbSeq && len(seq)>>3 <= pool.nbSeq {
			return rawSeqStore{seq: seq}
		}
	}
	if bigarray.Refused(pool.nbSeq * int(unsafe.Sizeof(rawSeq{}))) {
		return rawSeqStore{}
	}
	return rawSeqStore{seq: bigarray.Make[rawSeq](pool.nbSeq)}
}

func (pool *seqPool) releaseSeq(seq rawSeqStore) {
	if seq.seq == nil {
		return
	}
	pool.mu.Lock()
	if len(pool.buffers) < pool.totalBuffers {
		pool.buffers = append(pool.buffers, seq.seq)
	}
	pool.mu.Unlock()
}

// ---- Serial State ----

// serialState is SerialState: what the jobs do one after the other.
type serialState struct {
	// All variables in the struct are protected by mutex.
	mutex     sync.Mutex
	cond      sync.Cond
	params    cctxParams
	ldmState  ldmState
	xxhState  XXH64_state
	nextJobID uint32

	// Protects ldmWindow.
	// Must be acquired after the main mutex when acquiring both.
	ldmWindowMutex sync.Mutex
	ldmWindowCond  sync.Cond // Signaled when ldmWindow is updated
	ldmWindow      window    // A thread-safe copy of ldmState.window
}

func (serial *serialState) init() {
	serial.cond.L = &serial.mutex
	serial.ldmWindowCond.L = &serial.ldmWindowMutex
}

func (serial *serialState) reset(seqPool *seqPool, params cctxParams, jobSize int, dict []byte, dictContentType dictContentType) ErrorCode {
	// Adjust parameters
	if params.ldmParams.enableLdm == ps_enable {
		ldm_adjustParameters(&params.ldmParams, &params.cParams)
	} else {
		params.ldmParams = ldmParams{}
	}
	serial.nextJobID = 0
	if params.fParams.checksumFlag {
		XXH64_reset(&serial.xxhState, 0)
	}
	if params.ldmParams.enableLdm == ps_enable {
		hashSize := 1 << params.ldmParams.hashLog
		numBuckets := 1 << (params.ldmParams.hashLog - params.ldmParams.bucketSizeLog)
		// Size the seq pool tables
		seqPool.setNbSeq(ldm_getMaxNbSeq(params.ldmParams, jobSize))
		// Reset the window
		ls := &serial.ldmState
		ls.window.init()
		// Resize tables and output space if necessary, and zero the tables.
		if cap(ls.hashTable) < hashSize {
			if bigarray.Refused(hashSize * int(unsafe.Sizeof(ldmEntry{}))) {
				return Error_memory_allocation
			}
			ls.hashTable = bigarray.Make[ldmEntry](hashSize)
		} else {
			ls.hashTable = ls.hashTable[:hashSize]
			clear(ls.hashTable)
		}
		if cap(ls.bucketOffsets) < numBuckets {
			ls.bucketOffsets = make([]uint8, numBuckets)
		} else {
			ls.bucketOffsets = ls.bucketOffsets[:numBuckets]
			clear(ls.bucketOffsets)
		}

		// Update window state and fill hash table with dict
		ls.loadedDictEnd = 0
		if len(dict) > 0 && dictContentType == dct_rawContent {
			ls.window.update(dict, false)
			ldm_fillHashTable(ls, 0, len(dict), &params.ldmParams)
			if !params.forceWindow {
				ls.loadedDictEnd = ls.window.end()
			}
		}

		// Initialize the copy of ldmWindow.
		serial.ldmWindow = ls.window
	}

	serial.params = params
	return 0
}

// genSequences does the serial part of the job jobID, when it is its turn.
func (serial *serialState) genSequences(seqStore *rawSeqStore, src []byte, jobID uint32) {
	// Wait for our turn
	serial.mutex.Lock()
	defer serial.mutex.Unlock() // also after a panic, for ensureFinished
	for serial.nextJobID < jobID {
		serial.cond.Wait()
	}
	// A future job may error and skip our job
	if serial.nextJobID == jobID {
		// It is now our turn, do any processing necessary
		if serial.params.ldmParams.enableLdm == ps_enable {
			ls := &serial.ldmState
			ls.window.update(src, false)
			// We provide a large enough buffer to never fail.
			ldm_generateSequences(ls, seqStore, &serial.params.ldmParams, len(ls.window.prefix)-len(src), len(src))
			// Update ldmWindow to match the ldmState.window and signal the main
			// thread if it is waiting for a buffer.
			serial.ldmWindowMutex.Lock()
			serial.ldmWindow = ls.window
			serial.ldmWindowCond.Signal()
			serial.ldmWindowMutex.Unlock()
		}
		if serial.params.fParams.checksumFlag && len(src) > 0 {
			XXH64_update(&serial.xxhState, src)
		}
	}
	// Now it is the next jobs turn
	serial.nextJobID++
	serial.cond.Broadcast()
}

// ensureFinished lets the next jobs go on if the job jobID failed before its
// serial part.
func (serial *serialState) ensureFinished(jobID uint32) {
	serial.mutex.Lock()
	if serial.nextJobID <= jobID {
		serial.nextJobID = jobID + 1
		serial.cond.Broadcast()

		serial.ldmWindowMutex.Lock()
		serial.ldmWindow.clear()
		serial.ldmWindowCond.Signal()
		serial.ldmWindowMutex.Unlock()
	}
	serial.mutex.Unlock()
}

// ---- Worker thread ----

// jobDescription is ZSTDMT_jobDescription.
//
// orochi: the pools and the serial state are those of the mtCCtx, so the job
// does not refer to them.
type jobDescription struct {
	job_mutex sync.Mutex // Thread-safe - used by mtctx and worker
	job_cond  sync.Cond  // Thread-safe - used by mtctx and worker
	jobData
}

// jobData is the part of a jobDescription that is cleared for the next job.
type jobData struct {
	consumed            int        // SHARED - set0 by mtctx, then modified by worker AND read by mtctx
	cSize               int        // SHARED - set0 by mtctx, then modified by worker AND read by mtctx, then set0 by mtctx
	err                 ErrorCode  // SHARED - like cSize, which is an error code in C when the job fails
	completed           bool       // SHARED - set0 by mtctx, then set1 by worker when it no longer uses the job
	dstBuff             []byte     // set by worker (or mtctx), then read by worker & mtctx, then modified by mtctx => no barrier
	prefix              []byte     // set by mtctx, then read by worker & mtctx => no barrier
	src                 []byte     // set by mtctx, then read by worker & mtctx => no barrier
	jobID               uint32     // set by mtctx, then read by worker => no barrier
	firstJob            bool       // set by mtctx, then read by worker => no barrier
	lastJob             bool       // set by mtctx, then read by worker => no barrier
	params              cctxParams // set by mtctx, then read by worker => no barrier
	cdict               *CDict     // set by mtctx, then read by worker => no barrier
	fullFrameSize       uint64     // set by mtctx, then read by worker => no barrier
	dstFlushed          int        // used only by mtctx
	frameChecksumNeeded bool       // used only by mtctx
}

// compressionJob is a goroutine for each job.
func (mtctx *mtCCtx) compressionJob(job *jobDescription) {
	lastCBlockSize, err := 0, Error_GENERIC // of a job that a panic ends
	work := func() {
		cctx := CreateCCtx()
		rawSeqStore := mtctx.seqPool.getSeq()
		lastCBlockSize, err = mtctx.compressJob(job, cctx, &rawSeqStore)
		// release resources
		mtctx.seqPool.releaseSeq(rawSeqStore)
		cctx.releaseWork()
	}
	if mtctx.guardWorker != nil {
		mtctx.guardWorker(work)
	} else {
		work()
	}
	mtctx.serial.ensureFinished(job.jobID)
	// orochi: the place of the worker is free before the report, so that
	// createCompressionJob finds one as soon as the job is completed.
	mtctx.releaseWorker()
	// report
	job.job_mutex.Lock()
	job.err = err
	job.cSize += lastCBlockSize
	job.consumed = len(job.src)
	job.completed = true // also true for an empty job, unlike consumed == src.size
	job.job_cond.Signal()
	job.job_mutex.Unlock()
}

// compressJob compresses the job. It returns the size of what the last call of
// the compressor wrote, which is not yet in job.cSize.
func (mtctx *mtCCtx) compressJob(job *jobDescription, cctx *CCtx, rawSeqStore *rawSeqStore) (lastCBlockSize int, err ErrorCode) {
	jobParams := job.params // do not modify job.params ! copy it, modify the copy

	// resources
	dstBuff := mtctx.bufPool.getBuffer() // streaming job : doesn't provide a dstBuffer
	if dstBuff == nil {
		return 0, Error_memory_allocation
	}
	job.dstBuff = dstBuff // this value can be read in flushProduced, when it copies the whole job
	if jobParams.ldmParams.enableLdm == ps_enable && rawSeqStore.seq == nil {
		return 0, Error_memory_allocation
	}

	// Don't compute the checksum for chunks, since we compute it externally,
	// but write it in the header.
	if job.jobID != 0 {
		jobParams.fParams.checksumFlag = false
	}
	// Don't run LDM for the chunks, since we handle it externally
	jobParams.ldmParams.enableLdm = ps_disable
	// Correct nbWorkers to 0.
	jobParams.nbWorkers = 0

	// init

	// Perform serial step as early as possible
	mtctx.serial.genSequences(rawSeqStore, job.src, job.jobID)

	if job.cdict != nil { // only allowed for first job
		err = cctx.compressBegin_advanced_internal(nil, dct_auto, dtlm_fast, job.cdict, &jobParams, job.fullFrameSize)
	} else {
		pledgedSrcSize := uint64(len(job.src))
		if job.firstJob {
			pledgedSrcSize = job.fullFrameSize
		} else {
			jobParams.deterministicRefPrefix = false
		}
		jobParams.forceWindow = !job.firstJob
		err = cctx.compressBegin_advanced_internal(job.prefix, dct_rawContent, dtlm_fast, nil, &jobParams, pledgedSrcSize)
	}
	if err != 0 {
		return 0, err
	}

	// External Sequences can only be applied after CCtx initialization
	if rawSeqStore.size > 0 {
		cctx.referenceExternalSequences(rawSeqStore.seq[:rawSeqStore.size])
	}

	if !job.firstJob { // flush and overwrite frame header when it's not first job
		if _, err := cctx.compressContinue(dstBuff, nil); err != 0 {
			return 0, err
		}
		cctx.invalidateRepCodes()
	}

	// compress the entire job by smaller chunks, for better granularity
	const chunkSize = 4 * BLOCKSIZE_MAX
	nbChunks := (len(job.src) + (chunkSize - 1)) / chunkSize
	ip := job.src
	op := 0
	for chunkNb := 1; chunkNb < nbChunks; chunkNb++ {
		cSize, err := cctx.compressContinue(dstBuff[op:], ip[:chunkSize])
		if err != 0 {
			return 0, err
		}
		ip = ip[chunkSize:]
		op += cSize
		// stats
		job.job_mutex.Lock()
		job.cSize += cSize
		job.consumed = chunkSize * chunkNb
		job.job_cond.Signal() // warns some more data is ready to be flushed
		job.job_mutex.Unlock()
	}
	// last block
	if nbChunks > 0 || job.lastJob /*must output a "last block" flag*/ {
		if job.lastJob {
			return cctx.compressEnd(dstBuff[op:], ip)
		}
		return cctx.compressContinue(dstBuff[op:], ip)
	}
	return 0, 0
}

// ---- Multi-threaded compression ----

const (
	RSYNC_LENGTH = 32

	// Don't create chunks smaller than the zstd block size.
	// This stops us from regressing compression ratio too much,
	// and ensures our output fits in CompressBound().
	RSYNC_MIN_BLOCK_LOG  = BLOCKSIZELOG_MAX
	RSYNC_MIN_BLOCK_SIZE = 1 << RSYNC_MIN_BLOCK_LOG
)

// mtCCtx is ZSTDMT_CCtx.
//
// orochi: C has a pool of threads (lib/common/pool.c) without a queue. Here each
// job runs in a goroutine of its own, at most nbWorkers at a time. The pool of
// contexts of C (ZSTDMT_CCtxPool) is not needed: cctxWorks has the large part of
// them.
//
// The slices of the round buffer have the capacity up to its end. By that
// window.update sees which of them follow each other, as C does by addresses.
type mtCCtx struct {
	workersMutex sync.Mutex
	workersBusy  int
	workersLimit int
	guardWorker  func(f func()) // CCtx.GuardWorkers, or nil

	jobs              []jobDescription
	bufPool           bufferPool
	seqPool           seqPool
	params            cctxParams
	targetSectionSize int
	targetPrefixSize  int
	jobReady          bool // true => one job is already prepared, but pool has shortage of workers. Don't create a new job.

	inBuff struct {
		prefix []byte // read-only non-owned prefix buffer
		buffer []byte
		filled int
	}

	roundBuff struct {
		// The round input buffer. All jobs get references
		// to pieces of the buffer. tryGetInputRange()
		// handles handing out job input buffers, and makes
		// sure it doesn't overlap with any pieces still in use.
		//
		// orochi: C allocates the capacity at once, a section for each worker
		// and more, of which a short input touches little. Go may have to
		// clear the memory, so buffer grows with the data up to capacity
		// (growRoundBuff).
		buffer   []byte
		capacity int
		// The position of the current inBuff in the round
		// buffer. Updated past the end if the inBuff once
		// the inBuff is sent to the worker thread.
		// pos <= capacity.
		pos int
	}

	serial serialState
	rsync  struct {
		hitMask    uint64
		primePower uint64
	}
	jobIDMask        uint32
	doneJobID        uint32
	nextJobID        uint32
	frameEnded       bool
	allJobsCompleted bool
	frameContentSize uint64
	cdict            *CDict
}

func createJobsTable(nbJobs int) []jobDescription {
	jobs := make([]jobDescription, 1<<(highbit32(uint32(nbJobs))+1)) // the next power of 2
	for i := range jobs {
		jobs[i].job_cond.L = &jobs[i].job_mutex
	}
	return jobs
}

func createMTCCtx(nbWorkers int) *mtCCtx {
	mtctx := &mtCCtx{allJobsCompleted: true}
	mtctx.serial.init()
	mtctx.resize(nbWorkers)
	return mtctx
}

// resize sets the number of workers.
func (mtctx *mtCCtx) resize(nbWorkers int) {
	mtctx.workersLimit = nbWorkers
	if nbJobs := nbWorkers + 2; nbJobs > len(mtctx.jobs) { // need more job capacity
		mtctx.jobs = createJobsTable(nbJobs)
		mtctx.jobIDMask = uint32(len(mtctx.jobs) - 1)
	}
	mtctx.bufPool.totalBuffers = BUF_POOL_MAX_NB_BUFFERS(nbWorkers)
	mtctx.seqPool.totalBuffers = nbWorkers
	mtctx.params.nbWorkers = nbWorkers
}

// tryAddJob starts the job if there is a free worker (POOL_tryAdd).
func (mtctx *mtCCtx) tryAddJob(job *jobDescription) bool {
	mtctx.workersMutex.Lock()
	defer mtctx.workersMutex.Unlock()
	if mtctx.workersBusy >= mtctx.workersLimit {
		return false
	}
	mtctx.workersBusy++
	go mtctx.compressionJob(job)
	return true
}

func (mtctx *mtCCtx) releaseWorker() {
	mtctx.workersMutex.Lock()
	mtctx.workersBusy--
	mtctx.workersMutex.Unlock()
}

// releaseAllJobResources clears the jobs.
// note : ensure all workers are done first !
func (mtctx *mtCCtx) releaseAllJobResources() {
	for i := range mtctx.jobs {
		job := &mtctx.jobs[i]
		mtctx.bufPool.releaseBuffer(job.dstBuff)
		// Clear the job description, but keep the mutex/cond
		job.jobData = jobData{}
	}
	mtctx.inBuff.buffer = nil
	mtctx.inBuff.filled = 0
	mtctx.jobReady = false // the prepared job was cleared above
	mtctx.allJobsCompleted = true
	mtctx.endFrame()
}

// endFrame drops the references to the data of the caller, and hands the
// buffers back. orochi: C keeps the buffers for the next frame of the context.
func (mtctx *mtCCtx) endFrame() {
	mtctx.inBuff.prefix = nil
	mtctx.cdict = nil
	mtctx.serial.ldmState.window.forget()
	mtctx.serial.ldmWindow = window{}
	mtctx.bufPool.recycle()
	byteArrays.put(mtctx.roundBuff.buffer)
	mtctx.roundBuff.buffer = nil
	mtctx.roundBuff.capacity = 0
}

func (mtctx *mtCCtx) waitForAllJobsCompleted() {
	for ; mtctx.doneJobID < mtctx.nextJobID; mtctx.doneJobID++ {
		job := &mtctx.jobs[mtctx.doneJobID&mtctx.jobIDMask]
		job.job_mutex.Lock()
		for !job.completed {
			job.job_cond.Wait()
		}
		job.job_mutex.Unlock()
	}
}

func (mtctx *mtCCtx) waitForPendingJobs() {
	if !mtctx.allJobsCompleted { // previous compression not correctly finished
		mtctx.waitForAllJobsCompleted()
		mtctx.releaseAllJobResources() // Will set allJobsCompleted to true
	}
}

// updateCParams_whileCompressing updates a selected set of compression
// parameters, remaining compatible with currently active frame.
// New parameters will be applied to next compression job.
func (mtctx *mtCCtx) updateCParams_whileCompressing(params *cctxParams) {
	saved_wlog := mtctx.params.cParams.windowLog // Do not modify windowLog while compressing
	mtctx.params.compressionLevel = params.compressionLevel
	cParams := getCParamsFromCCtxParams(params, CONTENTSIZE_UNKNOWN, 0, cpm_noAttachDict)
	cParams.windowLog = saved_wlog
	mtctx.params.cParams = cParams
}

func (mtctx *mtCCtx) isFrameEnded() bool { return mtctx.frameEnded }

func computeTargetJobLog(params *cctxParams) uint32 {
	var jobLog uint32
	if params.ldmParams.enableLdm == ps_enable {
		// In Long Range Mode, the windowLog is typically oversized.
		// In which case, it's preferable to determine the jobSize
		// based on cycleLog instead.
		jobLog = max(21, cycleLog(params.cParams.chainLog, params.cParams.strategy)+3)
	} else {
		jobLog = max(20, params.cParams.windowLog+2)
	}
	return min(jobLog, ZSTDMT_JOBLOG_MAX)
}

func overlapLog_default(strat Strategy) int {
	switch strat {
	case btultra2:
		return 9
	case btultra, btopt:
		return 8
	case btlazy2, lazy2:
		return 7
	}
	return 6
}

func overlapLog(ovlog int, strat Strategy) int {
	if ovlog == 0 {
		return overlapLog_default(strat)
	}
	return ovlog
}

func computeOverlapSize(params *cctxParams) int {
	overlapRLog := 9 - overlapLog(params.overlapLog, params.cParams.strategy)
	ovLog := 0
	if overlapRLog < 8 {
		ovLog = int(params.cParams.windowLog) - overlapRLog
	}
	if params.ldmParams.enableLdm == ps_enable {
		// In Long Range Mode, the windowLog is typically oversized.
		// In which case, it's preferable to determine the jobSize
		// based on chainLog instead.
		// Then, ovLog becomes a fraction of the jobSize, rather than windowSize
		ovLog = int(min(params.cParams.windowLog, computeTargetJobLog(params)-2)) - overlapRLog
	}
	if ovLog == 0 {
		return 0
	}
	return 1 << ovLog
}

// ---- Streaming API ----

func (mtctx *mtCCtx) initCStream_internal(dict []byte, dictContentType dictContentType, cdict *CDict, params cctxParams, pledgedSrcSize uint64) ErrorCode {
	// params supposed partially fully validated at this point

	// init
	mtctx.waitForPendingJobs() // before resizing the pools they use
	if params.nbWorkers != mtctx.params.nbWorkers {
		mtctx.resize(params.nbWorkers)
	}

	if params.jobSize != 0 && params.jobSize < ZSTDMT_JOBSIZE_MIN {
		params.jobSize = ZSTDMT_JOBSIZE_MIN
	}
	params.jobSize = min(params.jobSize, ZSTDMT_JOBSIZE_MAX)

	mtctx.params = params
	mtctx.frameContentSize = pledgedSrcSize
	mtctx.targetPrefixSize = computeOverlapSize(&params)
	mtctx.targetSectionSize = params.jobSize
	if mtctx.targetSectionSize == 0 {
		mtctx.targetSectionSize = 1 << computeTargetJobLog(&params)
	}

	if params.rsyncable != 0 {
		// Aim for the targetsectionSize as the average job size.
		jobSizeKB := uint32(mtctx.targetSectionSize >> 10)
		rsyncBits := highbit32(jobSizeKB) + 10
		// We refuse to create jobs < RSYNC_MIN_BLOCK_SIZE bytes, so make sure our
		// expected job size is at least 4x larger.
		mtctx.rsync.hitMask = 1<<rsyncBits - 1
		mtctx.rsync.primePower = rollingHash_primePower(RSYNC_LENGTH)
	}
	mtctx.targetSectionSize = max(mtctx.targetSectionSize, mtctx.targetPrefixSize) // job size must be >= overlap size
	mtctx.bufPool.setBufferSize(CompressBound(mtctx.targetSectionSize))
	{
		// If ldm is enabled we need windowSize space.
		windowSize := 0
		if params.ldmParams.enableLdm == ps_enable {
			windowSize = 1 << params.cParams.windowLog
		}
		// Two buffers of slack, plus extra space for the overlap
		// This is the minimum slack that LDM works with. One extra because
		// flush might waste up to targetSectionSize-1 bytes. Another extra
		// for the overlap (if > 0), then one to fill which doesn't overlap
		// with the LDM window.
		nbSlackBuffers := 2
		if mtctx.targetPrefixSize > 0 {
			nbSlackBuffers++
		}
		slackSize := mtctx.targetSectionSize * nbSlackBuffers
		// Compute the total size, and always have enough slack
		sectionsSize := mtctx.targetSectionSize * max(params.nbWorkers, 1)
		capacity := max(windowSize, sectionsSize) + slackSize
		if capacity > maxRoundBuff {
			return Error_memory_allocation
		}
		if mtctx.roundBuff.capacity < capacity {
			mtctx.roundBuff.buffer = nil // so that a collection can free it first
			mtctx.roundBuff.capacity = 0
			if bigarray.Refused(capacity) {
				return Error_memory_allocation
			}
			mtctx.roundBuff.capacity = capacity
		}
	}
	mtctx.roundBuff.pos = 0
	mtctx.inBuff.buffer = nil
	mtctx.inBuff.filled = 0
	mtctx.inBuff.prefix = nil
	mtctx.doneJobID = 0
	mtctx.nextJobID = 0
	mtctx.frameEnded = false
	mtctx.allJobsCompleted = false

	// update dictionary
	mtctx.cdict = cdict
	if len(dict) != 0 {
		if dictContentType == dct_rawContent {
			mtctx.inBuff.prefix = dict
		} else {
			// note : a loadPrefix becomes an internal CDict
			mtctx.cdict = createCDict_advanced(dict, dlm_byRef, dictContentType, params.cParams)
			if mtctx.cdict == nil {
				return Error_memory_allocation
			}
		}
	}

	return mtctx.serial.reset(&mtctx.seqPool, params, mtctx.targetSectionSize, dict, dictContentType)
}

// writeLastEmptyBlock writes a single empty block with an end-of-frame to finish
// a frame. Job must be created from streaming variant.
// This function is always successful if expected conditions are fulfilled.
func (mtctx *mtCCtx) writeLastEmptyBlock(job *jobDescription) {
	job.completed = true // written here, never posted to a worker
	job.dstBuff = mtctx.bufPool.getBuffer()
	job.src = nil
	if job.dstBuff == nil {
		job.err = Error_memory_allocation
		return
	}
	job.cSize, job.err = writeLastEmptyBlock(job.dstBuff)
}

func (mtctx *mtCCtx) createCompressionJob(srcSize int, endOp EndDirective) {
	endFrame := endOp == E_end

	if mtctx.nextJobID > mtctx.doneJobID+mtctx.jobIDMask {
		return // will not create new job : table is full
	}
	job := &mtctx.jobs[mtctx.nextJobID&mtctx.jobIDMask]

	if !mtctx.jobReady {
		src := mtctx.inBuff.buffer
		job.src = nil
		if srcSize > 0 {
			job.src = src[:srcSize]
		}
		job.prefix = mtctx.inBuff.prefix
		job.consumed = 0
		job.cSize = 0
		job.err = 0
		job.completed = false
		job.params = mtctx.params
		job.cdict = nil
		if mtctx.nextJobID == 0 {
			job.cdict = mtctx.cdict
		}
		job.fullFrameSize = mtctx.frameContentSize
		job.dstBuff = nil
		job.jobID = mtctx.nextJobID
		job.firstJob = mtctx.nextJobID == 0
		job.lastJob = endFrame
		job.frameChecksumNeeded = mtctx.params.fParams.checksumFlag && endFrame && mtctx.nextJobID > 0
		job.dstFlushed = 0

		// Update the round buffer pos and clear the input buffer to be reset
		mtctx.roundBuff.pos += srcSize
		mtctx.inBuff.buffer = nil
		mtctx.inBuff.filled = 0
		// Set the prefix for next job
		mtctx.inBuff.prefix = nil
		if !endFrame {
			newPrefixSize := min(srcSize, mtctx.targetPrefixSize)
			if newPrefixSize > 0 {
				mtctx.inBuff.prefix = src[srcSize-newPrefixSize : srcSize]
			}
		} else { // endFrame => no need for another input buffer
			mtctx.frameEnded = true
			if mtctx.nextJobID == 0 {
				// single job exception : checksum is already calculated directly within worker thread
				mtctx.params.fParams.checksumFlag = false
			}
		}

		if srcSize == 0 && mtctx.nextJobID > 0 /*single job must also write frame header*/ {
			// creating a last empty block to end frame
			// endOp == E_end: only possible case : need to end the frame with an empty last block
			mtctx.writeLastEmptyBlock(job)
			mtctx.nextJobID++
			return
		}
	}

	if mtctx.tryAddJob(job) {
		mtctx.nextJobID++
		mtctx.jobReady = false
	} else { // no worker available for job
		mtctx.jobReady = true
	}
}

// flushProduced flushes whatever data has been produced but not yet flushed in
// current job, and moves to next job if current one is fully flushed.
// output.Pos will be updated with amount of data flushed.
// If blockToFlush, the function will block and wait if there is no data available to flush.
// Returns the amount of data remaining within internal buffer, 0 if no more, 1 if unknown but > 0, or an error code
func (mtctx *mtCCtx) flushProduced(output *OutBuffer, blockToFlush bool, end EndDirective) (int, ErrorCode) {
	job := &mtctx.jobs[mtctx.doneJobID&mtctx.jobIDMask]

	job.job_mutex.Lock()
	if blockToFlush && mtctx.doneJobID < mtctx.nextJobID {
		for job.dstFlushed == job.cSize && job.err == 0 { // nothing to flush
			if job.completed {
				// job is completely consumed => don't wait for cond, there will be none
				//
				// orochi: C looks at consumed == src.size, which is true at once for an
				// empty job, and then comes back in a loop until that job is done.
				break
			}
			job.job_cond.Wait() // block when nothing to flush but some to come
		}
	}

	// try to flush something
	cSize := job.cSize          // shared
	err := job.err              // shared
	srcConsumed := job.consumed // shared
	srcSize := len(job.src)     // read-only, could be done after mutex lock
	job.job_mutex.Unlock()
	if err != 0 {
		mtctx.waitForAllJobsCompleted()
		mtctx.releaseAllJobResources()
		return 0, err
	}
	// add frame checksum if necessary (can only happen once)
	if srcConsumed == srcSize && // job completed -> worker no longer active
		job.frameChecksumNeeded {
		checksum := uint32(XXH64_digest(&mtctx.serial.xxhState))
		writeLE32(job.dstBuff, job.cSize, checksum)
		cSize += 4
		job.cSize += 4 // can write this shared value, as worker is no longer active
		job.frameChecksumNeeded = false
	}

	if cSize > 0 { // compression is ongoing or completed
		n := copy(output.Dst[output.Pos:], job.dstBuff[job.dstFlushed:cSize])
		output.Pos += n
		job.dstFlushed += n // can write : this value is only used by mtctx

		if srcConsumed == srcSize && // job is completed
			job.dstFlushed == cSize { // output buffer fully flushed => free this job position
			mtctx.bufPool.releaseBuffer(job.dstBuff)
			job.dstBuff = nil
			job.cSize = 0 // ensure this job slot is considered "not started" in future check
			mtctx.doneJobID++
		}
	}

	// return value : how many bytes left in buffer ; fake it to 1 when unknown but >0
	//
	// orochi: C compares with dstFlushed again after cSize of the job was set to
	// 0, but keeps the local cSize, so this is the same.
	if cSize > job.dstFlushed {
		return cSize - job.dstFlushed, 0
	}
	if srcSize > srcConsumed {
		return 1, 0 // current job not completely compressed
	}
	if mtctx.doneJobID < mtctx.nextJobID {
		return 1, 0 // some more jobs ongoing
	}
	if mtctx.jobReady {
		return 1, 0 // one job is ready to push, just not yet in the list
	}
	if mtctx.inBuff.filled > 0 {
		return 1, 0 // input is not empty, and still needs to be converted into a job
	}
	mtctx.allJobsCompleted = mtctx.frameEnded // all jobs are entirely flushed => if this one is last one, frame is completed
	if mtctx.allJobsCompleted {
		mtctx.releaseAllJobResources() // orochi: see endFrame
	}
	if end == E_end {
		return int(bool2u32(!mtctx.frameEnded)), 0 // for E_end, question becomes : is frame completed ? instead of : are internal buffers fully flushed ?
	}
	return 0, 0 // internal buffers fully flushed
}

// getInputDataInUse returns the oldest input-ring range used by a job that is
// not yet complete. Protecting this range prevents ring reuse from reaching the
// job's source.
func (mtctx *mtCCtx) getInputDataInUse() []byte {
	// no need to check during first round
	nbJobs1stRoundMin := mtctx.roundBuff.capacity / mtctx.targetSectionSize
	if int(mtctx.nextJobID) < nbJobs1stRoundMin {
		return nil
	}

	for jobID := mtctx.doneJobID; jobID < mtctx.nextJobID; jobID++ {
		job := &mtctx.jobs[jobID&mtctx.jobIDMask]
		job.job_mutex.Lock()
		consumed := job.consumed
		job.job_mutex.Unlock()

		if consumed < len(job.src) {
			// The first job's prefix may be an external raw dictionary, which does
			// not protect its source in the ring. Later prefixes are in the ring,
			// immediately before the source, so protecting them also protects it.
			if job.firstJob || len(job.prefix) == 0 {
				return job.src
			}
			return job.prefix
		}
	}
	return nil
}

// isOverlapped returns true iff buffer and range overlap.
func isOverlapped(buffer, rang []byte) bool {
	return len(buffer) > 0 && len(rang) > 0 &&
		uintptr(unsafe.Pointer(&buffer[0])) <= uintptr(unsafe.Pointer(&rang[len(rang)-1])) &&
		uintptr(unsafe.Pointer(&rang[0])) <= uintptr(unsafe.Pointer(&buffer[len(buffer)-1]))
}

func doesOverlapWindow(buffer []byte, w *window) bool {
	var extDict, prefix []byte
	if w.hasExtDict() {
		extDict = w.ext[int(w.lowLimit)-w.dictBase : int(w.dictLimit)-w.dictBase]
	}
	if w.end() > w.dictLimit {
		prefix = w.prefix[int(w.dictLimit)-w.base:]
	}
	return isOverlapped(buffer, extDict) || isOverlapped(buffer, prefix)
}

func (mtctx *mtCCtx) waitForLdmComplete(buffer []byte) {
	if mtctx.params.ldmParams.enableLdm == ps_enable {
		serial := &mtctx.serial
		serial.ldmWindowMutex.Lock()
		defer serial.ldmWindowMutex.Unlock()
		for doesOverlapWindow(buffer, &serial.ldmWindow) {
			serial.ldmWindowCond.Wait()
		}
	}
}

// growRoundBuff makes the buffer of roundBuff at least size bytes long. The
// jobs go on with their pieces of the old one. The prefix of the next section
// moves to the same position of the new one, where the section follows it.
func (mtctx *mtCCtx) growRoundBuff(size int) {
	roundBuff := &mtctx.roundBuff
	size = min(max(size, 2*len(roundBuff.buffer)), roundBuff.capacity)
	if mtctx.params.ldmParams.enableLdm == ps_enable {
		size = roundBuff.capacity // the long distance matcher needs its window in one piece
	}
	buffer := byteArrays.take(size)
	if buffer == nil {
		buffer = bigarray.Make[byte](size)
	}
	if pos := roundBuff.pos; pos > 0 { // else the prefix is a dictionary, outside the buffer
		prefix := buffer[pos-len(mtctx.inBuff.prefix) : pos]
		copy(prefix, mtctx.inBuff.prefix)
		mtctx.inBuff.prefix = prefix
	}
	roundBuff.buffer = buffer
}

// tryGetInputRange attempts to set the inBuff to the next section to fill.
// If any part of the new section is still in use we give up.
// Returns true if the buffer is filled.
func (mtctx *mtCCtx) tryGetInputRange() bool {
	inUse := mtctx.getInputDataInUse()
	roundBuff := &mtctx.roundBuff
	spaceLeft := roundBuff.capacity - roundBuff.pos
	spaceNeeded := mtctx.targetSectionSize

	if spaceLeft < spaceNeeded {
		// invalidateRepCodes() doesn't work for extDict variants.
		// Simply copy the prefix to the beginning in that case.
		prefixSize := len(mtctx.inBuff.prefix)
		start := roundBuff.buffer[:prefixSize]
		if isOverlapped(start, inUse) {
			return false // Waiting for buffer...
		}
		mtctx.waitForLdmComplete(start)
		copy(start, mtctx.inBuff.prefix)
		mtctx.inBuff.prefix = start
		roundBuff.pos = prefixSize
	}
	if roundBuff.pos+spaceNeeded > len(roundBuff.buffer) {
		mtctx.growRoundBuff(roundBuff.pos + spaceNeeded)
	}
	buffer := roundBuff.buffer[roundBuff.pos : roundBuff.pos+spaceNeeded]

	if isOverlapped(buffer, inUse) {
		return false // Waiting for buffer...
	}

	mtctx.waitForLdmComplete(buffer)

	mtctx.inBuff.buffer = buffer
	mtctx.inBuff.filled = 0
	return true
}

// findSynchronizationPoint searches through the input for a synchronization
// point. If one is found, we will instruct the caller to flush, and return the
// number of bytes to load. Otherwise, we will load as many bytes as possible and
// instruct the caller to continue as normal.
func (mtctx *mtCCtx) findSynchronizationPoint(input *InBuffer) (toLoad int, flush bool) {
	in := input.Src[input.Pos:]
	filled := mtctx.inBuff.filled
	primePower := mtctx.rsync.primePower
	hitMask := mtctx.rsync.hitMask

	toLoad = min(len(in), mtctx.targetSectionSize-filled)
	if mtctx.params.rsyncable == 0 {
		return toLoad, false // Rsync is disabled.
	}
	if filled+len(in) < RSYNC_MIN_BLOCK_SIZE {
		// We don't emit synchronization points if it would produce too small blocks.
		// We don't have enough input to find a synchronization point, so don't look.
		return toLoad, false
	}
	if filled+toLoad < RSYNC_LENGTH {
		// Not enough to compute the hash.
		// We will miss any synchronization points in this RSYNC_LENGTH byte
		// window. However, since it depends only in the internal buffers, if the
		// state is already synchronized, we will remain synchronized.
		// Additionally, the probability that we miss a synchronization point is
		// low: RSYNC_LENGTH / targetSectionSize.
		return toLoad, false
	}
	// Initialize the loop variables.
	var pos int
	var prev []byte
	var hash uint64
	if filled < RSYNC_MIN_BLOCK_SIZE {
		// We don't need to scan the first RSYNC_MIN_BLOCK_SIZE positions
		// because they can't possibly be a sync point. So we can start
		// part way through the input buffer.
		pos = RSYNC_MIN_BLOCK_SIZE - filled
		if pos >= RSYNC_LENGTH {
			prev = in[pos-RSYNC_LENGTH:]
			hash = rollingHash_compute(prev[:RSYNC_LENGTH])
		} else {
			prev = mtctx.inBuff.buffer[filled-RSYNC_LENGTH:]
			hash = rollingHash_compute(prev[pos:RSYNC_LENGTH])
			hash = rollingHash_append(hash, in[:pos])
		}
	} else {
		// We have enough bytes buffered to initialize the hash,
		// and have processed enough bytes to find a sync point.
		// Start scanning at the beginning of the input.
		prev = mtctx.inBuff.buffer[filled-RSYNC_LENGTH:]
		hash = rollingHash_compute(prev[:RSYNC_LENGTH])
		if hash&hitMask == hitMask {
			// We're already at a sync point so don't load any more until
			// we're able to flush this sync point.
			// This likely happened because the job table was full so we
			// couldn't add our job.
			return 0, true
		}
	}
	// Starting with the hash of the previous RSYNC_LENGTH bytes, roll
	// through the input. If we hit a synchronization point, then cut the
	// job off, and tell the compressor to flush the job. Otherwise, load
	// all the bytes and continue as normal.
	// If we go too long without a synchronization point (targetSectionSize)
	// then a block will be emitted anyways, but this is okay, since if we
	// are already synchronized we will remain synchronized.
	for ; pos < toLoad; pos++ {
		var toRemove byte
		if pos < RSYNC_LENGTH {
			toRemove = prev[pos]
		} else {
			toRemove = in[pos-RSYNC_LENGTH]
		}
		hash = rollingHash_rotate(hash, toRemove, in[pos], primePower)
		if hash&hitMask == hitMask {
			return pos + 1, true
		}
	}
	return toLoad, false
}

// compressStream_generic is internal use only - exposed to be invoked from
// compress.go.
// assumption : output and input are valid (pos <= size)
// Returns the minimum amount of data remaining to flush, 0 if none
func (mtctx *mtCCtx) compressStream_generic(output *OutBuffer, input *InBuffer, endOp EndDirective) (int, ErrorCode) {
	forwardInputProgress := false

	if mtctx.frameEnded && endOp == E_continue {
		// current frame being ended. Only flush/end are allowed
		return 0, Error_stage_wrong
	}

	// fill input buffer.
	// Once the last job of the frame is created, remaining input belongs to the next frame :
	// it is left untouched, like the single-thread path does. No job can follow the last one :
	// it could wait forever at the serial gate, behind an empty last job written inline.
	if !mtctx.jobReady && !mtctx.frameEnded && len(input.Src) > input.Pos { // support nil input
		if mtctx.inBuff.buffer == nil {
			// It is only possible for this operation to fail if there are
			// still compression jobs ongoing.
			mtctx.tryGetInputRange()
		}
		if mtctx.inBuff.buffer != nil {
			toLoad, flush := mtctx.findSynchronizationPoint(input)
			if flush && endOp == E_continue {
				endOp = E_flush
			}
			copy(mtctx.inBuff.buffer[mtctx.inBuff.filled:], input.Src[input.Pos:input.Pos+toLoad])
			input.Pos += toLoad
			mtctx.inBuff.filled += toLoad
			forwardInputProgress = toLoad > 0
		}
	}
	if input.Pos < len(input.Src) && endOp == E_end {
		// Can't end yet because the input is not fully consumed.
		// We are in one of these cases:
		// - mtctx.inBuff is nil & empty: we couldn't get an input buffer so don't create a new job.
		// - We filled the input buffer: flush this job but don't end the frame.
		// - We hit a synchronization point: flush this job but don't end the frame.
		endOp = E_flush
	}

	if mtctx.jobReady ||
		mtctx.inBuff.filled >= mtctx.targetSectionSize || // filled enough : let's compress
		endOp != E_continue && mtctx.inBuff.filled > 0 || // something to flush : let's go
		endOp == E_end && !mtctx.frameEnded { // must finish the frame with a zero-size block
		mtctx.createCompressionJob(mtctx.inBuff.filled, endOp)
	}

	// check for potential compressed data ready to be flushed
	remainingToFlush, err := mtctx.flushProduced(output, !forwardInputProgress, endOp) // block if there was no forward input progress
	if err != 0 {
		return 0, err
	}
	if input.Pos < len(input.Src) && !mtctx.frameEnded {
		return max(remainingToFlush, 1), 0 // input not consumed : do not end flush yet
	}
	return remainingToFlush, 0
}
