// Translates the compression and decompression stream machinery of bzlib.c
// of bzip2 1.0.8.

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

func prepareNewBlock(s *EState) {
	var i int32
	s.nblock = 0
	s.numZ = 0
	s.stateOutPos = 0
	bzInitialiseCRC(&s.blockCRC)
	for i = 0; i < 256; i++ {
		s.inUse[i] = false
	}
	s.blockNo++
}

func initRL(s *EState) {
	s.stateInCh = 256
	s.stateInLen = 0
}

func isemptyRL(s *EState) bool {
	return !(s.stateInCh < 256 && s.stateInLen > 0)
}

// BZ2_bzCompressInit is BZ2_bzCompressInit.
func BZ2_bzCompressInit(strm *Stream, blockSize100k, verbosity, workFactor int) int {
	if !bzConfigOK() {
		return BZ_CONFIG_ERROR
	}

	if strm == nil ||
		blockSize100k < 1 || blockSize100k > 9 ||
		workFactor < 0 || workFactor > 250 {
		return BZ_PARAM_ERROR
	}

	if workFactor == 0 {
		workFactor = 30
	}

	s := new(EState)
	s.strm = strm

	bufs := getCompBuffers(blockSize100k)
	s.arr1 = bufs.arr1
	s.arr2 = bufs.arr2
	s.ftab = bufs.ftab

	s.blockNo = 0
	s.state = BZ_S_INPUT
	s.mode = BZ_M_RUNNING
	s.combinedCRC = 0
	s.blockSize100k = int32(blockSize100k)
	s.nblockMAX = int32(100000*blockSize100k - 19)
	s.verbosity = int32(verbosity)
	s.workFactor = int32(workFactor)

	s.block = uint32Bytes(s.arr2)
	s.mtfv = uint32Uint16s(s.arr1)
	s.zbits = nil
	s.ptr = s.arr1

	strm.state = s
	strm.TotalInLo32 = 0
	strm.TotalInHi32 = 0
	strm.TotalOutLo32 = 0
	strm.TotalOutHi32 = 0
	initRL(s)
	prepareNewBlock(s)
	return BZ_OK
}

func addPairToBlock(s *EState) {
	var i int32
	ch := byte(s.stateInCh)
	for i = 0; i < s.stateInLen; i++ {
		bzUpdateCRC(&s.blockCRC, ch)
	}
	s.inUse[s.stateInCh] = true
	switch s.stateInLen {
	case 1:
		s.block[s.nblock] = ch
		s.nblock++
	case 2:
		s.block[s.nblock] = ch
		s.nblock++
		s.block[s.nblock] = ch
		s.nblock++
	case 3:
		s.block[s.nblock] = ch
		s.nblock++
		s.block[s.nblock] = ch
		s.nblock++
		s.block[s.nblock] = ch
		s.nblock++
	default:
		s.inUse[s.stateInLen-4] = true
		s.block[s.nblock] = ch
		s.nblock++
		s.block[s.nblock] = ch
		s.nblock++
		s.block[s.nblock] = ch
		s.nblock++
		s.block[s.nblock] = ch
		s.nblock++
		s.block[s.nblock] = byte(s.stateInLen - 4)
		s.nblock++
	}
}

func flushRL(s *EState) {
	if s.stateInCh < 256 {
		addPairToBlock(s)
	}
	initRL(s)
}

func addCharToBlock(s *EState, zchh0 byte) {
	zchh := uint32(zchh0)
	/*-- fast track the common case --*/
	if zchh != s.stateInCh && s.stateInLen == 1 {
		ch := byte(s.stateInCh)
		bzUpdateCRC(&s.blockCRC, ch)
		s.inUse[s.stateInCh] = true
		s.block[s.nblock] = ch
		s.nblock++
		s.stateInCh = zchh
	} else if zchh != s.stateInCh || s.stateInLen == 255 {
		/*-- general, uncommon cases --*/
		if s.stateInCh < 256 {
			addPairToBlock(s)
		}
		s.stateInCh = zchh
		s.stateInLen = 1
	} else {
		s.stateInLen++
	}
}

func copyInputUntilStop(s *EState) bool {
	progressIn := false

	if s.mode == BZ_M_RUNNING {
		/*-- fast track the common case --*/
		for {
			/*-- block full? --*/
			if s.nblock >= s.nblockMAX {
				break
			}
			/*-- no input? --*/
			if len(s.strm.In) == 0 {
				break
			}
			progressIn = true
			addCharToBlock(s, s.strm.In[0])
			s.strm.readByte()
		}
	} else {
		/*-- general, uncommon case --*/
		for {
			/*-- block full? --*/
			if s.nblock >= s.nblockMAX {
				break
			}
			/*-- no input? --*/
			if len(s.strm.In) == 0 {
				break
			}
			/*-- flush/finish end? --*/
			if s.availInExpect == 0 {
				break
			}
			progressIn = true
			addCharToBlock(s, s.strm.In[0])
			s.strm.readByte()
			s.availInExpect--
		}
	}
	return progressIn
}

func copyOutputUntilStop(s *EState) bool {
	progressOut := false

	for {
		/*-- no output space? --*/
		if len(s.strm.Out) == 0 {
			break
		}

		/*-- block done? --*/
		if s.stateOutPos >= s.numZ {
			break
		}

		progressOut = true
		s.strm.writeByte(s.zbits[s.stateOutPos])
		s.stateOutPos++
	}

	return progressOut
}

func handleCompress(strm *Stream) bool {
	progressIn := false
	progressOut := false
	s := strm.state.(*EState)

	for {
		if s.state == BZ_S_OUTPUT {
			progressOut = copyOutputUntilStop(s) || progressOut
			if s.stateOutPos < s.numZ {
				break
			}
			if s.mode == BZ_M_FINISHING &&
				s.availInExpect == 0 &&
				isemptyRL(s) {
				break
			}
			prepareNewBlock(s)
			s.state = BZ_S_INPUT
			if s.mode == BZ_M_FLUSHING &&
				s.availInExpect == 0 &&
				isemptyRL(s) {
				break
			}
		}

		if s.state == BZ_S_INPUT {
			progressIn = copyInputUntilStop(s) || progressIn
			if s.mode != BZ_M_RUNNING && s.availInExpect == 0 {
				flushRL(s)
				BZ2_compressBlock(s, s.mode == BZ_M_FINISHING)
				s.state = BZ_S_OUTPUT
			} else if s.nblock >= s.nblockMAX {
				BZ2_compressBlock(s, false)
				s.state = BZ_S_OUTPUT
			} else if len(s.strm.In) == 0 {
				break
			}
		}
	}

	return progressIn || progressOut
}

// BZ2_bzCompress is BZ2_bzCompress.
func BZ2_bzCompress(strm *Stream, action int) int {
	var progress bool
	if strm == nil {
		return BZ_PARAM_ERROR
	}
	if strm.state == nil {
		return BZ_PARAM_ERROR
	}
	s := strm.state.(*EState)
	if s.strm != strm {
		return BZ_PARAM_ERROR
	}

preswitch:
	switch s.mode {
	case BZ_M_IDLE:
		return BZ_SEQUENCE_ERROR

	case BZ_M_RUNNING:
		if action == BZ_RUN {
			progress = handleCompress(strm)
			if progress {
				return BZ_RUN_OK
			}
			return BZ_PARAM_ERROR
		} else if action == BZ_FLUSH {
			s.availInExpect = uint32(len(strm.In))
			s.mode = BZ_M_FLUSHING
			goto preswitch
		} else if action == BZ_FINISH {
			s.availInExpect = uint32(len(strm.In))
			s.mode = BZ_M_FINISHING
			goto preswitch
		} else {
			return BZ_PARAM_ERROR
		}

	case BZ_M_FLUSHING:
		if action != BZ_FLUSH {
			return BZ_SEQUENCE_ERROR
		}
		if s.availInExpect != uint32(len(strm.In)) {
			return BZ_SEQUENCE_ERROR
		}
		progress = handleCompress(strm)
		if s.availInExpect > 0 || !isemptyRL(s) ||
			s.stateOutPos < s.numZ {
			return BZ_FLUSH_OK
		}
		s.mode = BZ_M_RUNNING
		return BZ_RUN_OK

	case BZ_M_FINISHING:
		if action != BZ_FINISH {
			return BZ_SEQUENCE_ERROR
		}
		if s.availInExpect != uint32(len(strm.In)) {
			return BZ_SEQUENCE_ERROR
		}
		progress = handleCompress(strm)
		if !progress {
			return BZ_SEQUENCE_ERROR
		}
		if s.availInExpect > 0 || !isemptyRL(s) ||
			s.stateOutPos < s.numZ {
			return BZ_FINISH_OK
		}
		s.mode = BZ_M_IDLE
		return BZ_STREAM_END
	}
	return BZ_OK /*--not reached--*/
}

// BZ2_bzCompressEnd is BZ2_bzCompressEnd. Go's collector frees the state;
// the function keeps C's validation and detaches it from the stream.
func BZ2_bzCompressEnd(strm *Stream) int {
	if strm == nil {
		return BZ_PARAM_ERROR
	}
	if strm.state == nil {
		return BZ_PARAM_ERROR
	}
	s := strm.state.(*EState)
	if s.strm != strm {
		return BZ_PARAM_ERROR
	}
	// orochi: the arrays go back to the pool (see pool.go); the stream
	// must not be used again, as in C where they are freed.
	putCompBuffers(int(s.blockSize100k), &compBuffers{arr1: s.arr1, arr2: s.arr2, ftab: s.ftab})
	s.arr1, s.arr2, s.ftab = nil, nil, nil
	s.ptr, s.block, s.mtfv, s.zbits = nil, nil, nil, nil
	strm.state = nil
	return BZ_OK
}

// BZ2_bzBuffToBuffCompress is BZ2_bzBuffToBuffCompress. destLen carries
// the output buffer size in and the compressed size out, as in C.
func BZ2_bzBuffToBuffCompress(dest []byte, destLen *uint32, source []byte, sourceLen uint32, blockSize100k, verbosity, workFactor int) int {
	var strm Stream
	var ret int

	if dest == nil || destLen == nil ||
		source == nil ||
		blockSize100k < 1 || blockSize100k > 9 ||
		verbosity < 0 || verbosity > 4 ||
		workFactor < 0 || workFactor > 250 {
		return BZ_PARAM_ERROR
	}

	if workFactor == 0 {
		workFactor = 30
	}
	ret = BZ2_bzCompressInit(&strm, blockSize100k,
		verbosity, workFactor)
	if ret != BZ_OK {
		return ret
	}

	strm.In = source[:sourceLen]
	strm.Out = dest[:*destLen]

	ret = BZ2_bzCompress(&strm, BZ_FINISH)
	if ret == BZ_FINISH_OK {
		goto outputOverflow
	}
	if ret != BZ_STREAM_END {
		goto errhandler
	}

	/* normal termination */
	*destLen -= uint32(len(strm.Out))
	BZ2_bzCompressEnd(&strm)
	return BZ_OK

outputOverflow:
	BZ2_bzCompressEnd(&strm)
	return BZ_OUTBUFF_FULL

errhandler:
	BZ2_bzCompressEnd(&strm)
	return ret
}

// BZ2_bzBuffToBuffDecompress is BZ2_bzBuffToBuffDecompress.
func BZ2_bzBuffToBuffDecompress(dest []byte, destLen *uint32, source []byte, sourceLen uint32, small, verbosity int) int {
	var strm Stream
	var ret int

	if dest == nil || destLen == nil ||
		source == nil ||
		(small != 0 && small != 1) ||
		verbosity < 0 || verbosity > 4 {
		return BZ_PARAM_ERROR
	}

	ret = BZ2_bzDecompressInit(&strm, verbosity, small)
	if ret != BZ_OK {
		return ret
	}

	strm.In = source[:sourceLen]
	strm.Out = dest[:*destLen]

	ret = BZ2_bzDecompress(&strm)
	if ret == BZ_OK {
		goto outputOverflowOrEof
	}
	if ret != BZ_STREAM_END {
		goto errhandler
	}

	/* normal termination */
	*destLen -= uint32(len(strm.Out))
	BZ2_bzDecompressEnd(&strm)
	return BZ_OK

outputOverflowOrEof:
	if len(strm.Out) > 0 {
		BZ2_bzDecompressEnd(&strm)
		return BZ_UNEXPECTED_EOF
	} else {
		BZ2_bzDecompressEnd(&strm)
		return BZ_OUTBUFF_FULL
	}

errhandler:
	BZ2_bzDecompressEnd(&strm)
	return ret
}
