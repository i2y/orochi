// Go translation of zstd 1.6.0's lib/decompress/zstd_decompress.c: frames and
// streaming decompression.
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
	"math"
	"sync"

	"github.com/i2y/orochi/internal/bigarray"
)

const (
	MAXWINDOWSIZE_DEFAULT = 1<<WINDOWLOG_LIMIT_DEFAULT + 1

	// NO_FORWARD_PROGRESS_MAX is the maximum allowed number of calls to
	// DecompressStream without any forward progress (defined as: no byte read from
	// input, and no byte flushed to output) before triggering an error.
	NO_FORWARD_PROGRESS_MAX = 16

	FRAMEHEADERSIZE_MAX  = 18
	SKIPPABLEHEADERSIZE  = 8
	windowSizeMinDecoder = 1 << WINDOWLOG_ABSOLUTEMIN

	// WORKSPACETOOLARGE_FACTOR defines "workspace is too large" as this number of
	// times larger than needed.
	WORKSPACETOOLARGE_FACTOR = 3
	// When workspace is continuously too large during at least this number of
	// times, context's memory usage is considered wasteful, because it's sized to
	// handle a worst case scenario which rarely happens. In which case, resize it
	// down to free some memory.
	WORKSPACETOOLARGE_MAXDURATION = 128
)

func startingInputLength(f format) int { // ZSTD_FRAMEHEADERSIZE_PREFIX
	if f == f_zstd1 {
		return 5
	}
	return 1
}

func frameHeaderSize_min(f format) int { // ZSTD_FRAMEHEADERSIZE_MIN
	if f == f_zstd1 {
		return 6
	}
	return 2
}

type dStage uint8

const (
	ds_getFrameHeaderSize dStage = iota
	ds_decodeFrameHeader
	ds_decodeBlockHeader
	ds_decompressBlock
	ds_decompressLastBlock
	ds_checkChecksum
	ds_decodeSkippableHeader
	ds_skipFrame
)

type dStreamStage uint8

const (
	dss_init dStreamStage = iota
	dss_loadHeader
	dss_read
	dss_load
	dss_flush
)

type dictUses int8

const (
	use_indefinitely dictUses = -1 // Use the dictionary indefinitely
	dont_use         dictUses = 0  // Do not use the dictionary
	use_once         dictUses = 1  // Use the dictionary once and set to dont_use
)

// DCtx is ZSTD_DCtx, a context for decompression. It may not be used by several
// goroutines at the same time.
type DCtx struct {
	LLTptr      *seqTable
	MLTptr      *seqTable
	OFTptr      *seqTable
	HUFptr      *HUF_DTable
	*dworkspace // nil until the first frame, see decompressBegin

	// The window. orochi: C has pointers to the start and the end of the current
	// segment of the output (prefixStart, previousDstEnd) and to the end of the
	// one before (dictEnd), and virtualStart, where the segment before would start
	// if it was just before the current one. Here the current segment is
	// prefix[prefixStart:previousDstEnd], where prefix is the whole buffer, the
	// one before is ext, and extSize is prefixStart-virtualStart: only the last
	// extSize bytes of ext can be referred to.
	prefix         []byte
	prefixStart    int
	previousDstEnd int
	ext            []byte
	extSize        int
	prefixOwner    *DDict // the dictionary which prefix is, &notADict for the output, nil for NULL
	extOwner       *DDict // the same for ext

	expected         uint // like size_t: a skippable frame may have more bytes than an int holds with 32 bits
	fParams          FrameHeader
	decodedSize      uint64
	bType            blockType // used in decompressContinue, store blockType between block header decoding and block decompression stages
	stage            dStage
	litEntropy       bool
	fseEntropy       bool
	xxhState         XXH64_state
	headerSize       int
	validateChecksum bool // if true, will validate checksum
	rleSize          int

	// parameters
	format              format
	forceIgnoreChecksum bool
	refMultipleDDicts   bool
	stableOutBuffer     bool // outBufferMode == ZSTD_bm_stable
	maxBlockSizeParam   int
	maxWindowSize       uint64

	// dictionary
	ddict       *DDict // single-DDict state; nil while ddictSet exists
	dictID      uint32
	ddictIsCold bool // dictionary is "new" for working context, and presumed "cold" (not in cpu cache)
	dictUses    dictUses
	// ddictSet is ZSTD_DDictHashSet. orochi: a map does what the hash table of C
	// does.
	ddictSet map[uint32]*DDict

	// streaming
	streamStage dStreamStage
	// orochi: C allocates inBuffSize and outBuffSize bytes when it has read the
	// header of a frame. Here inBuff and outBuff grow with what is stored in them,
	// so that a small input with a large window does not take the memory.
	inBuff            []byte
	inBuffSize        int
	inPos             uint
	outBuff           []byte
	outBuffSize       int
	outStart          int
	outEnd            int
	lhSize            int
	hostageByte       bool
	noForwardProgress int
	expectedOutBuffer OutBuffer
	oversizedDuration int
	headerBuffer      [FRAMEHEADERSIZE_MAX]byte

	// literals
	lits              []byte // the literals of the block and WILDCOPY_OVERLENGTH more bytes
	litSize           int
	litBufferLocation litLocation
}

// dworkspace is the memory of a DCtx that is worth to be used again by another
// one. A frame may only read what it has written there itself: litEntropy and
// fseEntropy are false before the tables have a meaning.
type dworkspace struct {
	entropy   entropyDTables
	litBuffer []byte
}

// dworkspacePool has the workspaces that Free gave back.
var dworkspacePool = sync.Pool{New: func() any { return new(dworkspace) }}

func (dctx *DCtx) resetParameters() {
	dctx.format = f_zstd1
	dctx.maxWindowSize = MAXWINDOWSIZE_DEFAULT
	dctx.stableOutBuffer = false
	dctx.forceIgnoreChecksum = false
	dctx.refMultipleDDicts = false
	dctx.maxBlockSizeParam = 0
}

// CreateDCtx is ZSTD_createDCtx.
func CreateDCtx() *DCtx {
	initDefaultDTables()
	dctx := new(DCtx)
	dctx.resetParameters()
	return dctx
}

// Free is ZSTD_freeDCtx. A context which is not freed is garbage collected; Free
// lets other contexts use its memory again.
//
// orochi: a context may be freed twice and used after it: it is like a new one,
// and shares nothing with the contexts that have its memory now.
func (dctx *DCtx) Free() {
	if dctx == nil {
		return
	}
	if dctx.dworkspace != nil {
		dworkspacePool.Put(dctx.dworkspace)
	}
	*dctx = DCtx{}
	dctx.resetParameters()
}

func (dctx *DCtx) clearDict() {
	dctx.ddict = nil
	dctx.dictUses = dont_use
}

// resetSession abandons any active or failed streaming session.
func (dctx *DCtx) resetSession() {
	// A prefix is only used once : if a frame was started, it is abandoned now, so
	// the prefix must not leak into the next frame
	if dctx.streamStage != dss_init && dctx.dictUses == use_once {
		dctx.clearDict()
	}
	dctx.streamStage = dss_init
	dctx.noForwardProgress = 0
}

// getFrameDDict looks up the DDict for a complete, valid Zstandard frame header.
// It returns Error_dictionary_wrong if the set does not contain a requested
// nonzero ID. For ID 0, it returns the registered DDict, or nil to use no
// dictionary.
func (dctx *DCtx) getFrameDDict(dictID uint32) (*DDict, ErrorCode) {
	frameDDict := dctx.ddictSet[dictID]
	if frameDDict == nil && dictID != 0 {
		return nil, Error_dictionary_wrong
	}
	return frameDDict, 0
}

// ---- Frame header decoding ----

// frameHeaderSize returns the size of the frame header; src must be large enough
// to reach the header size fields.
func frameHeaderSize(src []byte, f format) (int, ErrorCode) {
	minInputSize := startingInputLength(f)
	if len(src) < minInputSize {
		return 0, Error_srcSize_wrong
	}
	fhd := src[minInputSize-1]
	dictID := fhd & 3
	singleSegment := fhd>>5&1 != 0
	fcsID := fhd >> 6
	size := minInputSize + did_fieldSize[dictID] + fcs_fieldSize[fcsID]
	if !singleSegment || fcsID == 0 {
		size++
	}
	return size, 0
}

// getFrameHeader_advanced decodes the frame header into zfhPtr, and returns 0. If
// src is too small, it returns the size that it needs.
func getFrameHeader_advanced(zfhPtr *FrameHeader, src []byte, f format) (int, ErrorCode) {
	minInputSize := startingInputLength(f)
	if len(src) < minInputSize {
		if len(src) > 0 && f != f_zstd1_magicless {
			// when receiving less than minInputSize bytes, control these bytes at
			// least correspond to a supported magic number in order to error out
			// early if they don't.
			var hbuf [4]byte
			writeLE32(hbuf[:], 0, MAGICNUMBER)
			copy(hbuf[:], src)
			if readLE32(hbuf[:], 0) != MAGICNUMBER {
				// not a zstd frame : let's check if it's a skippable frame
				writeLE32(hbuf[:], 0, MAGIC_SKIPPABLE_START)
				copy(hbuf[:], src)
				if readLE32(hbuf[:], 0)&MAGIC_SKIPPABLE_MASK != MAGIC_SKIPPABLE_START {
					return 0, Error_prefix_unknown // first bytes don't correspond to any supported magic number
				}
			}
		}
		return minInputSize, 0
	}

	*zfhPtr = FrameHeader{}
	if f != f_zstd1_magicless && readLE32(src, 0) != MAGICNUMBER {
		if !isSkippable(src) {
			return 0, Error_prefix_unknown
		}
		// skippable frame
		if len(src) < SKIPPABLEHEADERSIZE {
			return SKIPPABLEHEADERSIZE, 0 // magic number + frame length
		}
		zfhPtr.FrameType = SkippableFrame
		zfhPtr.DictID = readLE32(src, 0) - MAGIC_SKIPPABLE_START
		zfhPtr.HeaderSize = SKIPPABLEHEADERSIZE
		zfhPtr.FrameContentSize = uint64(readLE32(src, FRAMEIDSIZE))
		return 0, 0
	}

	// ensure there is enough src to fully read/decode frame header
	fhsize, code := frameHeaderSize(src, f)
	if code != 0 {
		return 0, code
	}
	if len(src) < fhsize {
		return fhsize, 0
	}
	zfhPtr.HeaderSize = uint32(fhsize)

	fhdByte := src[minInputSize-1]
	pos := minInputSize
	singleSegment := fhdByte>>5&1 != 0
	fcsID := fhdByte >> 6
	windowSize := uint64(0)
	frameContentSize := CONTENTSIZE_UNKNOWN
	if fhdByte&0x08 != 0 {
		return 0, Error_frameParameter_unsupported // reserved bits, must be zero
	}

	if !singleSegment {
		wlByte := src[pos]
		pos++
		windowLog := uint32(wlByte>>3) + WINDOWLOG_ABSOLUTEMIN
		if windowLog > WINDOWLOG_MAX {
			return 0, Error_frameParameter_windowTooLarge
		}
		windowSize = 1 << windowLog
		windowSize += windowSize >> 3 * uint64(wlByte&7)
	}
	switch fhdByte & 3 {
	case 1:
		zfhPtr.DictID = uint32(src[pos])
		pos++
	case 2:
		zfhPtr.DictID = uint32(readLE16(src, pos))
		pos += 2
	case 3:
		zfhPtr.DictID = readLE32(src, pos)
		pos += 4
	}
	switch fcsID {
	case 0:
		if singleSegment {
			frameContentSize = uint64(src[pos])
		}
	case 1:
		frameContentSize = uint64(readLE16(src, pos)) + 256
	case 2:
		frameContentSize = uint64(readLE32(src, pos))
	case 3:
		frameContentSize = readLE64(src, pos)
	}
	if singleSegment {
		windowSize = frameContentSize
	}

	zfhPtr.FrameType = Frame
	zfhPtr.FrameContentSize = frameContentSize
	zfhPtr.WindowSize = windowSize
	zfhPtr.BlockSizeMax = uint32(min(windowSize, BLOCKSIZE_MAX))
	zfhPtr.ChecksumFlag = fhdByte>>2&1 != 0
	return 0, 0
}

// isSkippable tells if the first 4 bytes of src are the magic number of a
// skippable frame.
func isSkippable(src []byte) bool {
	return readLE32(src, 0)&MAGIC_SKIPPABLE_MASK == MAGIC_SKIPPABLE_START
}

// GetFrameHeader is ZSTD_getFrameHeader: it decodes the frame header at the start
// of src and returns 0. If src is too small, it returns the size that it needs.
func GetFrameHeader(zfhPtr *FrameHeader, src []byte) (int, error) {
	size, code := getFrameHeader_advanced(zfhPtr, src, f_zstd1)
	return size, code.err()
}

// GetFrameContentSize is ZSTD_getFrameContentSize. The result is
// CONTENTSIZE_UNKNOWN if the size cannot be determined, CONTENTSIZE_ERROR if an
// error occurred (e.g. invalid magic number, src too small).
func GetFrameContentSize(src []byte) uint64 {
	var zfh FrameHeader
	if size, code := getFrameHeader_advanced(&zfh, src, f_zstd1); size != 0 || code != 0 {
		return CONTENTSIZE_ERROR
	}
	if zfh.FrameType == SkippableFrame {
		return 0
	}
	return zfh.FrameContentSize
}

func readSkippableFrameSize(src []byte) (int, ErrorCode) {
	if len(src) < SKIPPABLEHEADERSIZE {
		return 0, Error_srcSize_wrong
	}
	sizeU32 := readLE32(src, FRAMEIDSIZE)
	if sizeU32+SKIPPABLEHEADERSIZE < sizeU32 {
		return 0, Error_frameParameter_unsupported
	}
	if uint64(sizeU32)+SKIPPABLEHEADERSIZE > uint64(len(src)) {
		return 0, Error_srcSize_wrong
	}
	return SKIPPABLEHEADERSIZE + int(sizeU32), 0
}

// decodeFrameHeader decodes the header src, whose size is that of
// frameHeaderSize. The dictionary's decoding state must already be installed.
func (dctx *DCtx) decodeFrameHeader(src []byte) ErrorCode {
	result, code := getFrameHeader_advanced(&dctx.fParams, src, dctx.format)
	if code != 0 {
		return code // invalid header
	}
	if result > 0 {
		return Error_srcSize_wrong // headerSize too small
	}
	if dctx.fParams.DictID != 0 && dctx.dictID != dctx.fParams.DictID {
		return Error_dictionary_wrong
	}
	dctx.validateChecksum = dctx.fParams.ChecksumFlag && !dctx.forceIgnoreChecksum
	if dctx.validateChecksum {
		XXH64_reset(&dctx.xxhState, 0)
	}
	return 0
}

// findFrameCompressedSize_advanced is ZSTD_findFrameSizeInfo with the
// compressedSize as its only result.
func findFrameCompressedSize_advanced(src []byte, f format) (int, ErrorCode) {
	if f == f_zstd1 && len(src) >= SKIPPABLEHEADERSIZE && isSkippable(src) {
		return readSkippableFrameSize(src)
	}

	// Extract Frame Header
	var zfh FrameHeader
	ret, code := getFrameHeader_advanced(&zfh, src, f)
	if code != 0 {
		return 0, code
	}
	if ret > 0 {
		return 0, Error_srcSize_wrong
	}
	ip := int(zfh.HeaderSize)

	// Iterate over each block
	for {
		var bp blockProperties
		cBlockSize, code := getcBlockSize(src[ip:], &bp)
		if code != 0 {
			return 0, code
		}
		if blockHeaderSize+cBlockSize > len(src)-ip {
			return 0, Error_srcSize_wrong
		}
		ip += blockHeaderSize + cBlockSize
		if bp.lastBlock {
			break
		}
	}

	// Final frame content checksum
	if zfh.ChecksumFlag {
		if len(src)-ip < 4 {
			return 0, Error_srcSize_wrong
		}
		ip += 4
	}
	return ip, 0
}

// FindFrameCompressedSize is ZSTD_findFrameCompressedSize: it returns the
// compressed size of the first frame of src, which must be complete.
func FindFrameCompressedSize(src []byte) (int, error) {
	size, code := findFrameCompressedSize_advanced(src, f_zstd1)
	return size, code.err()
}

// ---- Frame decoding ----

// decompressFrame decompresses the frame at the start of src to dst. It returns
// the size of the output and the number of bytes read from src.
func (dctx *DCtx) decompressFrame(dst, src []byte) (dSize, cSize int, code ErrorCode) {
	// check
	if len(src) < frameHeaderSize_min(dctx.format)+blockHeaderSize {
		return 0, 0, Error_srcSize_wrong
	}

	// Frame Header
	headerSize, code := frameHeaderSize(src, dctx.format)
	if code != 0 {
		return 0, 0, code
	}
	if len(src) < headerSize+blockHeaderSize {
		return 0, 0, Error_srcSize_wrong
	}
	if code := dctx.decodeFrameHeader(src[:headerSize]); code != 0 {
		return 0, 0, code
	}
	ip := headerSize
	op := 0

	// Shrink the blockSizeMax if enabled
	if dctx.maxBlockSizeParam != 0 {
		dctx.fParams.BlockSizeMax = min(dctx.fParams.BlockSizeMax, uint32(dctx.maxBlockSizeParam))
	}

	// Loop on each block
	for {
		var bp blockProperties
		cBlockSize, code := getcBlockSize(src[ip:], &bp)
		if code != 0 {
			return 0, 0, code
		}
		ip += blockHeaderSize
		if cBlockSize > len(src)-ip {
			return 0, 0, Error_srcSize_wrong
		}
		cBlock := src[ip : ip+cBlockSize]

		// orochi: C cares about a dst that overlaps src here.
		decodedSize := 0
		switch bp.blockType {
		case bt_compressed:
			decodedSize, code = dctx.decompressBlock_internal(dst, op, len(dst)-op, cBlock, false)
		case bt_raw:
			decodedSize, code = dctx.copyRawBlock(dst, op, len(dst)-op, cBlock)
		default: // bt_rle; getcBlockSize refuses bt_reserved
			decodedSize, code = dctx.setRleBlock(dst, op, len(dst)-op, cBlock[0], int(bp.origSize))
		}
		if code != 0 {
			return 0, 0, code
		}
		if decodedSize > dctx.blockSizeMax() {
			return 0, 0, Error_corruption_detected // Decompressed Block Size Exceeds Maximum
		}
		if dctx.validateChecksum {
			XXH64_update(&dctx.xxhState, dst[op:op+decodedSize])
		}
		op += decodedSize
		ip += cBlockSize
		if bp.lastBlock {
			break
		}
	}

	if dctx.fParams.FrameContentSize != CONTENTSIZE_UNKNOWN && uint64(op) != dctx.fParams.FrameContentSize {
		return 0, 0, Error_corruption_detected
	}
	if dctx.fParams.ChecksumFlag { // Frame content checksum verification
		if len(src)-ip < 4 {
			return 0, 0, Error_checksum_wrong
		}
		if !dctx.forceIgnoreChecksum && readLE32(src, ip) != uint32(XXH64_digest(&dctx.xxhState)) {
			return 0, 0, Error_checksum_wrong
		}
		ip += 4
	}
	return op, ip, 0
}

// copyRawBlock copies src to b[op:]. orochi: a block that is larger than
// blockSizeMax is not copied, as the caller refuses it.
func (dctx *DCtx) copyRawBlock(b []byte, op, dstCapacity int, src []byte) (int, ErrorCode) {
	if len(src) > dstCapacity {
		return 0, Error_dstSize_tooSmall
	}
	if len(src) <= dctx.blockSizeMax() {
		copy(b[op:], src)
	}
	return len(src), 0
}

// setRleBlock fills regenSize bytes of b[op:] with c, with the same exception as
// copyRawBlock.
func (dctx *DCtx) setRleBlock(b []byte, op, dstCapacity int, c byte, regenSize int) (int, ErrorCode) {
	if regenSize > dstCapacity {
		return 0, Error_dstSize_tooSmall
	}
	if regenSize <= dctx.blockSizeMax() {
		setBytes(b[op:op+regenSize], c)
	}
	return regenSize, 0
}

// decompressMultiFrame decompresses the frames of src to dst.
func (dctx *DCtx) decompressMultiFrame(dst, src []byte, ddict *DDict, useDDictSet bool) (int, ErrorCode) {
	defer dctx.forgetOutput()
	op := 0
	moreThan1Frame := false

	for len(src) >= startingInputLength(dctx.format) {
		frameDDict := ddict

		if dctx.format == f_zstd1 && isSkippable(src) {
			// skippable frame detected : skip it
			skippableSize, code := readSkippableFrameSize(src)
			if code != 0 {
				return 0, code
			}
			src = src[skippableSize:]
			continue // check next frame
		}

		if useDDictSet {
			var zfh FrameHeader
			// Invalid/incomplete headers must not change dictionary selection.
			// decompressFrame will report the header error.
			if hSize, code := getFrameHeader_advanced(&zfh, src, dctx.format); hSize == 0 && code == 0 && zfh.FrameType == Frame {
				if frameDDict, code = dctx.getFrameDDict(zfh.DictID); code != 0 {
					return 0, code
				}
			}
		}
		dctx.decompressBegin_usingDDict(frameDDict)
		dctx.checkContinuity(dst[op:], 0, len(dst)-op)

		dSize, cSize, code := dctx.decompressFrame(dst[op:], src)
		if code == Error_prefix_unknown && moreThan1Frame {
			// At least one frame successfully completed, but following bytes are
			// garbage: it's more likely to be a srcSize error, specifying more input
			// bytes than size of frame(s).
			return 0, Error_srcSize_wrong
		}
		if code != 0 {
			return 0, code
		}
		op += dSize
		src = src[cSize:]
		moreThan1Frame = true
	}

	if len(src) != 0 {
		return 0, Error_srcSize_wrong // input not entirely consumed
	}
	return op, 0
}

// forgetOutput drops the references to the caller's output buffer. orochi: C
// keeps pointers that it does not follow again; here they would keep memory
// alive. What decides about ddictIsCold stays.
func (dctx *DCtx) forgetOutput() {
	dctx.prefix = nil
	dctx.prefixStart = 0
	dctx.previousDstEnd = 0
	dctx.ext = nil
	dctx.extSize = 0
}

// getDDict is ZSTD_getDDict.
func (dctx *DCtx) getDDict() *DDict {
	switch dctx.dictUses {
	case dont_use:
		dctx.clearDict()
		return nil
	case use_once:
		dctx.dictUses = dont_use
	}
	return dctx.ddict
}

// Decompress is ZSTD_decompressDCtx: it decompresses the frames of src, which
// must be complete, to dst and returns the size of the output.
func (dctx *DCtx) Decompress(dst, src []byte) (int, error) {
	// Reset first: this may discard a prefix abandoned by an unfinished stream,
	// which must happen before the dictionary is resolved.
	dctx.resetSession()
	var n int
	var code ErrorCode
	if dctx.refMultipleDDicts && dctx.ddictSet != nil {
		n, code = dctx.decompressMultiFrame(dst, src, nil, true)
	} else {
		n, code = dctx.decompressMultiFrame(dst, src, dctx.getDDict(), false)
	}
	return n, code.err()
}

// ---- Bufferless and synchronous streaming decompression ----

// nextSrcSizeToDecompressWithInputSize is similar to dctx.expected, but when a
// block input can be streamed, we allow taking a partial block as the input.
// Currently only raw uncompressed blocks can be streamed.
func (dctx *DCtx) nextSrcSizeToDecompressWithInputSize(inputSize int) uint {
	if !(dctx.stage == ds_decompressBlock || dctx.stage == ds_decompressLastBlock) {
		return dctx.expected
	}
	if dctx.bType != bt_raw {
		return dctx.expected
	}
	return max(1, min(uint(inputSize), dctx.expected))
}

func (dctx *DCtx) isSkipFrame() bool { return dctx.stage == ds_skipFrame }

// decompressContinue takes the next part of the frame from src, whose size must
// be exactly what nextSrcSizeToDecompressWithInputSize tells. The output goes to
// b[op:], where C has a room of dstCapacity bytes; its size is returned.
//
// orochi: the stages before ds_decodeBlockHeader and ds_decodeSkippableHeader are
// not here, because DecompressStream decodes the headers of frames.
func (dctx *DCtx) decompressContinue(b []byte, op, dstCapacity int, src []byte) (int, ErrorCode) {
	// Sanity check
	if uint(len(src)) != dctx.nextSrcSizeToDecompressWithInputSize(len(src)) && dctx.stage != ds_skipFrame {
		return 0, Error_srcSize_wrong
	}
	dctx.checkContinuity(b, op, dstCapacity)

	switch dctx.stage {
	case ds_decodeBlockHeader:
		var bp blockProperties
		cBlockSize, code := getcBlockSize(src, &bp)
		if code != 0 {
			return 0, code
		}
		if cBlockSize > dctx.blockSizeMax() {
			return 0, Error_corruption_detected // Block Size Exceeds Maximum
		}
		dctx.expected = uint(cBlockSize)
		dctx.bType = bp.blockType
		dctx.rleSize = int(bp.origSize)
		if cBlockSize != 0 {
			dctx.stage = ds_decompressBlock
			if bp.lastBlock {
				dctx.stage = ds_decompressLastBlock
			}
			return 0, 0
		}
		if bp.blockType != bt_raw {
			return 0, Error_corruption_detected // Only raw blocks can have an empty payload
		}
		// empty block
		return 0, dctx.endOfBlock(bp.lastBlock)

	case ds_decompressLastBlock, ds_decompressBlock:
		var rSize int
		var code ErrorCode
		switch dctx.bType {
		case bt_compressed:
			rSize, code = dctx.decompressBlock_internal(b, op, dstCapacity, src, true)
			dctx.expected = 0 // Streaming not supported
		case bt_raw:
			rSize, code = dctx.copyRawBlock(b, op, dstCapacity, src)
			dctx.expected -= uint(rSize)
		default: // bt_rle
			rSize, code = dctx.setRleBlock(b, op, dstCapacity, src[0], dctx.rleSize)
			dctx.expected = 0 // Streaming not supported
		}
		if code != 0 {
			return 0, code
		}
		if rSize > dctx.blockSizeMax() {
			return 0, Error_corruption_detected // Decompressed Block Size Exceeds Maximum
		}
		dctx.decodedSize += uint64(rSize)
		if dctx.validateChecksum {
			XXH64_update(&dctx.xxhState, b[op:op+rSize])
		}
		if rSize != 0 {
			dctx.previousDstEnd = op + rSize
		}

		// Stay on the same stage until we are finished streaming the block.
		if dctx.expected > 0 {
			return rSize, 0
		}
		return rSize, dctx.endOfBlock(dctx.stage == ds_decompressLastBlock)

	case ds_checkChecksum:
		if dctx.validateChecksum && readLE32(src, 0) != uint32(XXH64_digest(&dctx.xxhState)) {
			return 0, Error_checksum_wrong
		}
		dctx.expected = 0
		dctx.stage = ds_getFrameHeaderSize
		return 0, 0

	case ds_skipFrame:
		dctx.expected = 0
		dctx.stage = ds_getFrameHeaderSize
		return 0, 0

	default:
		return 0, Error_GENERIC // impossible to reach
	}
}

// endOfBlock sets the stage that follows a block.
func (dctx *DCtx) endOfBlock(lastBlock bool) ErrorCode {
	if !lastBlock {
		dctx.expected = blockHeaderSize
		dctx.stage = ds_decodeBlockHeader
		return 0
	}
	// end of frame
	if dctx.fParams.FrameContentSize != CONTENTSIZE_UNKNOWN && dctx.decodedSize != dctx.fParams.FrameContentSize {
		return Error_corruption_detected
	}
	if dctx.fParams.ChecksumFlag { // another round for frame checksum
		dctx.expected = 4
		dctx.stage = ds_checkChecksum
	} else {
		dctx.expected = 0 // ends here
		dctx.stage = ds_getFrameHeaderSize
	}
	return 0
}

func (dctx *DCtx) decompressBegin() {
	dctx.expected = uint(startingInputLength(dctx.format))
	dctx.stage = ds_getFrameHeaderSize
	dctx.decodedSize = 0
	dctx.forgetOutput()
	dctx.prefixOwner = nil
	dctx.extOwner = nil
	dctx.litEntropy = false
	dctx.fseEntropy = false
	dctx.dictID = 0
	dctx.bType = bt_reserved
	if dctx.dworkspace == nil {
		dctx.dworkspace = dworkspacePool.Get().(*dworkspace)
	}
	dctx.entropy.rep = repStartValue // initial repcodes
	dctx.LLTptr = &dctx.entropy.LLTable
	dctx.MLTptr = &dctx.entropy.MLTable
	dctx.OFTptr = &dctx.entropy.OFTable
	dctx.HUFptr = &dctx.entropy.hufTable
}

func (dctx *DCtx) decompressBegin_usingDDict(ddict *DDict) {
	if ddict != nil {
		dctx.ddictIsCold = dctx.extOwner != ddict.owner()
	}
	dctx.decompressBegin()
	if ddict != nil { // nil ddict is equivalent to no dictionary
		dctx.copyDDictParameters(ddict)
	}
}

// GetDictID_fromDict is ZSTD_getDictID_fromDict: it provides the dictID stored
// within dict. If it is 0, the dictionary is not conformant with the Zstandard
// specification. It can still be loaded, but as a content-only dictionary.
func GetDictID_fromDict(dict []byte) uint32 {
	if len(dict) < 8 || readLE32(dict, 0) != MAGIC_DICTIONARY {
		return 0
	}
	return readLE32(dict, FRAMEIDSIZE)
}

// GetDictID_fromFrame is ZSTD_getDictID_fromFrame: it provides the dictID
// required to decompress the frame stored within src, 0 if it could not be
// decoded.
func GetDictID_fromFrame(src []byte) uint32 {
	var zfp FrameHeader
	if _, code := getFrameHeader_advanced(&zfp, src, f_zstd1); code != 0 {
		return 0
	}
	return zfp.DictID
}

// ---- Streaming decompression ----

// DStreamInSize is ZSTD_DStreamInSize.
func DStreamInSize() int { return BLOCKSIZE_MAX + blockHeaderSize }

// DStreamOutSize is ZSTD_DStreamOutSize.
func DStreamOutSize() int { return BLOCKSIZE_MAX }

func (dctx *DCtx) loadDictionary_advanced(dict []byte, loadMethod dictLoadMethod, contentType dictContentType) ErrorCode {
	if dctx.streamStage != dss_init {
		return Error_stage_wrong
	}
	dctx.clearDict()
	dctx.ddictSet = nil
	if len(dict) != 0 {
		ddict, code := createDDict_advanced(dict, loadMethod, contentType)
		if code != 0 {
			return code
		}
		dctx.ddict = ddict
		dctx.dictUses = use_indefinitely
	}
	return 0
}

// LoadDictionary is ZSTD_DCtx_loadDictionary: it copies dict and uses it for all
// future frames.
func (dctx *DCtx) LoadDictionary(dict []byte) error {
	return dctx.loadDictionary_advanced(dict, dlm_byCopy, dct_auto).err()
}

// RefPrefix is ZSTD_DCtx_refPrefix: it references prefix, a raw content
// dictionary, for the next frame only. The caller may not change prefix until
// that frame is decompressed.
func (dctx *DCtx) RefPrefix(prefix []byte) error {
	if code := dctx.loadDictionary_advanced(prefix, dlm_byRef, dct_rawContent); code != 0 {
		return code
	}
	dctx.dictUses = use_once
	return nil
}

// RefDDict is ZSTD_DCtx_refDDict: it references ddict, which may be nil, for all
// future frames.
func (dctx *DCtx) RefDDict(ddict *DDict) error {
	if dctx.streamStage != dss_init {
		return Error_stage_wrong
	}
	dctx.clearDict()
	if ddict == nil {
		dctx.ddictSet = nil
	} else if dctx.refMultipleDDicts {
		if dctx.ddictSet == nil {
			dctx.ddictSet = make(map[uint32]*DDict)
		}
		dctx.ddictSet[ddict.dictID] = ddict
	} else {
		dctx.ddict = ddict
		dctx.dictUses = use_indefinitely
	}
	return nil
}

// DParamGetBounds is ZSTD_dParam_getBounds.
func DParamGetBounds(dParam DParameter) (Bounds, error) {
	switch dParam {
	case D_windowLogMax:
		return Bounds{WINDOWLOG_ABSOLUTEMIN, WINDOWLOG_MAX}, nil
	case D_format, D_stableOutBuffer, D_forceIgnoreChecksum, D_refMultipleDDicts, D_disableHuffmanAssembly:
		return Bounds{0, 1}, nil
	case D_maxBlockSize:
		return Bounds{BLOCKSIZE_MAX_MIN, BLOCKSIZE_MAX}, nil
	}
	return Bounds{}, Error_parameter_unsupported
}

// SetParameter is ZSTD_DCtx_setParameter.
func (dctx *DCtx) SetParameter(dParam DParameter, value int) error {
	if dctx.streamStage != dss_init {
		return Error_stage_wrong
	}
	bounds, err := DParamGetBounds(dParam)
	if err != nil {
		return err
	}
	if value == 0 && dParam == D_windowLogMax {
		value = WINDOWLOG_LIMIT_DEFAULT
	}
	if (value < bounds.LowerBound || value > bounds.UpperBound) && !(value == 0 && dParam == D_maxBlockSize) {
		return Error_parameter_outOfBound
	}
	switch dParam {
	case D_windowLogMax:
		dctx.maxWindowSize = 1 << value
	case D_format:
		dctx.format = format(value)
	case D_stableOutBuffer:
		dctx.stableOutBuffer = value != 0
	case D_forceIgnoreChecksum:
		dctx.forceIgnoreChecksum = value != 0
	case D_refMultipleDDicts:
		if value == 0 {
			// No dictionary from the set is inherited by single-DDict mode.
			dctx.ddictSet = nil
		}
		dctx.refMultipleDDicts = value != 0
	case D_disableHuffmanAssembly:
		// orochi: the assembly gives the same results, and is not here.
	case D_maxBlockSize:
		dctx.maxBlockSizeParam = value
	}
	return nil
}

// Reset is ZSTD_DCtx_reset.
func (dctx *DCtx) Reset(reset ResetDirective) error {
	if reset == Reset_session_only || reset == Reset_session_and_parameters {
		dctx.resetSession()
	}
	if reset == Reset_parameters || reset == Reset_session_and_parameters {
		if dctx.streamStage != dss_init {
			return Error_stage_wrong
		}
		dctx.clearDict()
		dctx.ddictSet = nil
		dctx.resetParameters()
	}
	return nil
}

func decodingBufferSize(windowSize, frameContentSize uint64, blockSizeMax int) uint64 {
	blockSize := min(windowSize, BLOCKSIZE_MAX, uint64(blockSizeMax))
	// We need blockSize + WILDCOPY_OVERLENGTH worth of buffer so that if a block
	// ends at windowSize + WILDCOPY_OVERLENGTH + 1 bytes, we can start writing the
	// block at the beginning of the output buffer, and maintain a full window.
	//
	// We need another blockSize worth of buffer so that we can store split literals
	// at the end of the block without overwriting the extDict window.
	neededRBSize := windowSize + blockSize*2 + WILDCOPY_OVERLENGTH*2
	return min(frameContentSize, neededRBSize)
}

func (dctx *DCtx) updateOversizedDuration(neededInBuffSize, neededOutBuffSize int) {
	if uint64(dctx.inBuffSize)+uint64(dctx.outBuffSize) >= (uint64(neededInBuffSize)+uint64(neededOutBuffSize))*WORKSPACETOOLARGE_FACTOR {
		dctx.oversizedDuration++
	} else {
		dctx.oversizedDuration = 0
	}
}

// checkOutBuffer checks that the output buffer hasn't changed if stableOutBuffer
// is used.
func (dctx *DCtx) checkOutBuffer(output *OutBuffer) ErrorCode {
	// Any buffer is allowed in dss_init, this must be the same for every other call
	// until the context is reset.
	if !dctx.stableOutBuffer || dctx.streamStage == dss_init {
		return 0
	}
	// The buffer must match our expectation exactly.
	expect := &dctx.expectedOutBuffer
	if expect.Pos == output.Pos && len(expect.Dst) == len(output.Dst) &&
		(len(expect.Dst) == 0 || &expect.Dst[0] == &output.Dst[0]) {
		return 0
	}
	return Error_dstBuffer_wrong
}

// growOutBuff makes outBuff large enough for what the next call of
// decompressContinue with srcSize bytes puts at outStart.
func (dctx *DCtx) growOutBuff(srcSize int) ErrorCode {
	dSize := 0
	if dctx.stage == ds_decompressBlock || dctx.stage == ds_decompressLastBlock {
		switch dctx.bType {
		case bt_raw:
			dSize = srcSize
		case bt_rle:
			dSize = dctx.rleSize
		default:
			dSize = dctx.blockSizeMax()
		}
	}
	need := dctx.outStart + min(dSize, dctx.outBuffSize-dctx.outStart, dctx.blockSizeMax()) + WILDCOPY_OVERLENGTH
	if len(dctx.outBuff) >= need {
		return 0
	}
	size := max(need, min(2*len(dctx.outBuff), dctx.outBuffSize+WILDCOPY_OVERLENGTH))
	if bigarray.Refused(size) {
		return Error_memory_allocation
	}
	outBuff := bigarray.Make[byte](size)
	copy(outBuff, dctx.outBuff[:dctx.outStart])
	if sameBuffer(dctx.prefix, dctx.outBuff) {
		dctx.prefix = outBuff
	}
	// orochi: an ext that is a part of the old outBuff stays there. Nothing
	// writes to it any more.
	dctx.outBuff = outBuff
	return 0
}

// decompressContinueStream calls decompressContinue with the right parameters for
// DecompressStream and updates the stage and the output buffer state.
func (dctx *DCtx) decompressContinueStream(output *OutBuffer, op *int, src []byte) ErrorCode {
	isSkipFrame := dctx.isSkipFrame()
	if !dctx.stableOutBuffer {
		dstSize := 0
		if !isSkipFrame {
			dstSize = dctx.outBuffSize - dctx.outStart
			if code := dctx.growOutBuff(len(src)); code != 0 {
				return code
			}
		}
		decodedSize, code := dctx.decompressContinue(dctx.outBuff, dctx.outStart, dstSize, src)
		if code != 0 {
			return code
		}
		if decodedSize == 0 && !isSkipFrame {
			dctx.streamStage = dss_read
		} else {
			dctx.outEnd = dctx.outStart + decodedSize
			dctx.streamStage = dss_flush
		}
		return 0
	}
	// Write directly into the output buffer
	dstSize := 0
	if !isSkipFrame {
		dstSize = len(output.Dst) - *op
	}
	decodedSize, code := dctx.decompressContinue(output.Dst, *op, dstSize, src)
	if code != 0 {
		return code
	}
	*op += decodedSize
	// Flushing is not needed.
	dctx.streamStage = dss_read
	return 0
}

// loadHeader is the stage zdss_loadHeader once the header is complete: it
// installs the dictionary and adapts the buffers. istart is the start of the
// input of this call, headerFromThisCall tells if the frame starts there. It
// returns true if it decompressed the whole frame in one step.
func (dctx *DCtx) loadHeader(output *OutBuffer, op, ip *int, src []byte, headerFromThisCall bool) (bool, ErrorCode) {
	// Select only after a complete ordinary frame header is available, before any
	// dictionary-backed decoding state is installed.
	var frameDDict *DDict
	useDDictSet := dctx.refMultipleDDicts && dctx.ddictSet != nil
	if useDDictSet && dctx.fParams.FrameType == Frame {
		var code ErrorCode
		if frameDDict, code = dctx.getFrameDDict(dctx.fParams.DictID); code != 0 {
			return false, code
		}
	}
	getDDict := func() *DDict {
		if useDDictSet {
			return frameDDict
		}
		return dctx.getDDict()
	}

	contentSizeKnown := dctx.fParams.FrameContentSize != CONTENTSIZE_UNKNOWN && dctx.fParams.FrameType != SkippableFrame
	outputFits := uint64(len(output.Dst)-*op) >= dctx.fParams.FrameContentSize

	// A split header needs buffered decoding even if the rest of the frame is
	// contiguous in this input.
	if headerFromThisCall && contentSizeKnown && outputFits {
		if cSize, code := findFrameCompressedSize_advanced(src, dctx.format); code == 0 {
			// shortcut : using single-pass mode
			decompressedSize, code := dctx.decompressMultiFrame(output.Dst[*op:], src[:cSize], getDDict(), false)
			if code != 0 {
				return false, code
			}
			*ip += cSize - dctx.lhSize
			*op += decompressedSize
			dctx.expected = 0
			dctx.streamStage = dss_init
			return true, 0
		}
	}

	// Check output buffer is large enough for ZSTD_bm_stable.
	if dctx.stableOutBuffer && contentSizeKnown && !outputFits {
		return false, Error_dstSize_tooSmall
	}

	// Consume header
	dctx.decompressBegin_usingDDict(getDDict())

	if dctx.format == f_zstd1 && isSkippable(dctx.headerBuffer[:]) { // skippable frame
		dctx.expected = uint(readLE32(dctx.headerBuffer[:], FRAMEIDSIZE))
		dctx.stage = ds_skipFrame
	} else {
		if code := dctx.decodeFrameHeader(dctx.headerBuffer[:dctx.lhSize]); code != 0 {
			return false, code
		}
		dctx.expected = blockHeaderSize
		dctx.stage = ds_decodeBlockHeader
	}

	// control buffer memory usage
	dctx.fParams.WindowSize = max(dctx.fParams.WindowSize, windowSizeMinDecoder)
	if dctx.fParams.WindowSize > dctx.maxWindowSize {
		return false, Error_frameParameter_windowTooLarge
	}
	if dctx.maxBlockSizeParam != 0 {
		dctx.fParams.BlockSizeMax = min(dctx.fParams.BlockSizeMax, uint32(dctx.maxBlockSizeParam))
	}

	// Adapt buffer sizes to frame header instructions
	neededInBuffSize := max(dctx.blockSizeMax(), 4 /* frame checksum */)
	neededOutBuffSize := 0
	if !dctx.stableOutBuffer {
		size := decodingBufferSize(dctx.fParams.WindowSize, dctx.fParams.FrameContentSize, dctx.blockSizeMax())
		if size > math.MaxInt-WILDCOPY_OVERLENGTH {
			return false, Error_frameParameter_windowTooLarge
		}
		neededOutBuffSize = int(size)
	}
	dctx.updateOversizedDuration(neededInBuffSize, neededOutBuffSize)

	tooSmall := dctx.inBuffSize < neededInBuffSize || dctx.outBuffSize < neededOutBuffSize
	tooLarge := dctx.oversizedDuration >= WORKSPACETOOLARGE_MAXDURATION
	if tooSmall || tooLarge {
		dctx.inBuff = nil
		dctx.outBuff = nil
		dctx.inBuffSize = neededInBuffSize
		dctx.outBuffSize = neededOutBuffSize
	}
	dctx.streamStage = dss_read
	return false, 0
}

// DecompressStream is ZSTD_decompressStream. It returns 0 when a frame is
// completely decoded and fully flushed, otherwise a hint of the size of the next
// input, which is > 0.
func (dctx *DCtx) DecompressStream(output *OutBuffer, input *InBuffer) (int, error) {
	hint, code := dctx.decompressStream(output, input)
	return hint, code.err()
}

func (dctx *DCtx) decompressStream(output *OutBuffer, input *InBuffer) (int, ErrorCode) {
	// orochi: a negative position is too large, as C has no sign for it.
	if uint(input.Pos) > uint(len(input.Src)) {
		return 0, Error_srcSize_wrong
	}
	if uint(output.Pos) > uint(len(output.Dst)) {
		return 0, Error_dstSize_tooSmall
	}
	src := input.Src
	istart, iend := input.Pos, len(src)
	ip := istart
	ostart, oend := output.Pos, len(output.Dst)
	op := ostart
	if code := dctx.checkOutBuffer(output); code != 0 {
		return 0, code
	}

	for someMoreWork := true; someMoreWork; {
		stage := dctx.streamStage
		if stage == dss_init { // transparent reset
			stage = dss_loadHeader
			dctx.streamStage = dss_loadHeader
			dctx.lhSize = 0
			dctx.inPos = 0
			dctx.outStart = 0
			dctx.outEnd = 0
			dctx.hostageByte = false
			dctx.expectOutBuffer(output)
		}

		if stage == dss_loadHeader {
			// Equality means no header bytes came from an earlier call.
			headerFromThisCall := ip-istart == dctx.lhSize
			hSize, code := getFrameHeader_advanced(&dctx.fParams, dctx.headerBuffer[:dctx.lhSize], dctx.format)
			if code != 0 {
				return 0, code
			}
			if hSize != 0 { // need more input
				toLoad := hSize - dctx.lhSize // if hSize!=0, hSize > dctx.lhSize
				if toLoad > iend-ip {         // not enough input to load full header
					dctx.lhSize += copy(dctx.headerBuffer[dctx.lhSize:], src[ip:])
					input.Pos = iend
					// check first few bytes
					if _, code := getFrameHeader_advanced(&dctx.fParams, dctx.headerBuffer[:dctx.lhSize], dctx.format); code != 0 {
						return 0, code
					}
					// return hint input size: remaining header bytes + next block header
					return max(frameHeaderSize_min(dctx.format), hSize) - dctx.lhSize + blockHeaderSize, 0
				}
				copy(dctx.headerBuffer[dctx.lhSize:], src[ip:ip+toLoad])
				dctx.lhSize = hSize
				ip += toLoad
				continue
			}
			done, code := dctx.loadHeader(output, &op, &ip, src[istart:], headerFromThisCall)
			if code != 0 {
				return 0, code
			}
			if done {
				break
			}
			stage = dss_read
		}

		if stage == dss_read {
			neededInSize := dctx.nextSrcSizeToDecompressWithInputSize(iend - ip)
			if neededInSize == 0 { // end of frame
				dctx.streamStage = dss_init
				break
			}
			if uint(iend-ip) >= neededInSize { // decode directly from src
				block := src[ip : ip+int(neededInSize)]
				if code := dctx.decompressContinueStream(output, &op, block); code != 0 {
					return 0, code
				}
				ip += len(block)
				// Function modifies the stage so we must continue
				continue
			}
			if ip == iend { // no more input
				break
			}
			dctx.streamStage = dss_load
			stage = dss_load
		}

		if stage == dss_load {
			neededInSize := dctx.expected
			toLoad := neededInSize - dctx.inPos
			// At this point we shouldn't be decompressing a block that we can stream.
			loadedSize := min(toLoad, uint(iend-ip))
			loadedSrc := src[ip : ip+int(loadedSize)]
			isSkipFrame := dctx.isSkipFrame()
			if !isSkipFrame {
				if toLoad > uint(dctx.inBuffSize)-dctx.inPos {
					return 0, Error_corruption_detected // should never happen
				}
				if uint(len(dctx.inBuff)) < neededInSize {
					inBuff := make([]byte, min(max(int(neededInSize), 64), dctx.inBuffSize))
					copy(inBuff, dctx.inBuff[:min(dctx.inPos, uint(len(dctx.inBuff)))])
					dctx.inBuff = inBuff
				}
				copy(dctx.inBuff[dctx.inPos:], loadedSrc)
			}
			ip += len(loadedSrc)
			dctx.inPos += loadedSize
			if loadedSize < toLoad { // not enough input, wait for more
				break
			}

			// decode loaded input
			dctx.inPos = 0 // input is consumed
			var loaded []byte
			if !isSkipFrame {
				loaded = dctx.inBuff[:neededInSize]
			}
			if code := dctx.decompressContinueStream(output, &op, loaded); code != 0 {
				return 0, code
			}
			// Function modifies the stage so we must continue
			continue
		}

		// dss_flush
		toFlushSize := dctx.outEnd - dctx.outStart
		flushedSize := copy(output.Dst[op:], dctx.outBuff[dctx.outStart:dctx.outEnd])
		op += flushedSize
		dctx.outStart += flushedSize
		if flushedSize != toFlushSize { // cannot complete flush
			break
		}
		// flush completed
		dctx.streamStage = dss_read
		if uint64(dctx.outBuffSize) < dctx.fParams.FrameContentSize && dctx.outStart+dctx.blockSizeMax() > dctx.outBuffSize {
			// restart filling outBuff from beginning
			dctx.outStart = 0
			dctx.outEnd = 0
		}
	}

	// result
	input.Pos = ip
	output.Pos = op

	// Update the expected output buffer for ZSTD_bm_stable.
	dctx.expectOutBuffer(output)

	if ip == istart && op == ostart { // no forward progress
		dctx.noForwardProgress++
		if dctx.noForwardProgress >= NO_FORWARD_PROGRESS_MAX {
			if op == oend {
				return 0, Error_noForwardProgress_destFull
			}
			return 0, Error_noForwardProgress_inputEmpty
		}
	} else {
		dctx.noForwardProgress = 0
	}

	nextSrcSizeHint := dctx.expected
	if nextSrcSizeHint == 0 { // frame fully decoded
		if dctx.outEnd == dctx.outStart { // output fully flushed
			if dctx.hostageByte {
				if input.Pos >= iend {
					// can't release hostage (not present)
					dctx.streamStage = dss_read
					return 1, 0
				}
				input.Pos++ // release hostage
			}
			return 0, 0
		}
		if !dctx.hostageByte { // output not fully flushed; keep last byte as hostage; will be released when all output is flushed
			input.Pos-- // note : pos > 0, otherwise, impossible to finish reading last block
			dctx.hostageByte = true
		}
		return 1, 0
	}
	if dctx.stage == ds_decompressBlock {
		nextSrcSizeHint += blockHeaderSize // preload header of next block
	}
	// orochi: without the part already loaded. A 32-bit int does not hold every
	// size of a skippable frame.
	return int(min(nextSrcSizeHint-dctx.inPos, math.MaxInt)), 0
}

// expectOutBuffer remembers output for checkOutBuffer.
func (dctx *DCtx) expectOutBuffer(output *OutBuffer) {
	if dctx.stableOutBuffer {
		dctx.expectedOutBuffer = *output
	} else {
		dctx.expectedOutBuffer = OutBuffer{}
	}
}
