// Translates the decompression half of bzlib.c of bzip2 1.0.8.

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

func setLL4(s *DState, i, n int32) {
	if i&0x1 == 0 {
		s.ll4[i>>1] = (s.ll4[i>>1] & 0xf0) | byte(n)
	} else {
		s.ll4[i>>1] = (s.ll4[i>>1] & 0x0f) | byte(n<<4)
	}
}

func getLL4(s *DState, i int32) uint32 {
	return (uint32(s.ll4[i>>1]) >> ((i << 2) & 0x4)) & 0xF
}

func setLL(s *DState, i, n int32) {
	s.ll16[i] = uint16(n & 0x0000ffff)
	setLL4(s, i, n>>16)
}

func getLL(s *DState, i int32) uint32 {
	return uint32(s.ll16[i]) | (getLL4(s, i) << 16)
}

// bzGetFast is BZ_GET_FAST: false where the C macro "return True"s to
// signal corruption.
func bzGetFast(s *DState, cccc *int32) bool {
	if s.tPos >= uint32(100000)*uint32(s.blockSize100k) {
		return false
	}
	s.tPos = s.tt[s.tPos]
	*cccc = int32(byte(s.tPos & 0xff))
	s.tPos >>= 8
	return true
}

func bzGetSmall(s *DState, cccc *int32) bool {
	if s.tPos >= uint32(100000)*uint32(s.blockSize100k) {
		return false
	}
	*cccc = BZ2_indexIntoF(int32(s.tPos), s.cftab[:])
	s.tPos = getLL(s, int32(s.tPos))
	return true
}

// BZ2_indexIntoF is BZ2_indexIntoF.
func BZ2_indexIntoF(indx int32, cftab []int32) int32 {
	var nb, na, mid int32
	nb = 0
	na = 256
	for {
		mid = (nb + na) >> 1
		if indx >= cftab[mid] {
			nb = mid
		} else {
			na = mid
		}
		if na-nb == 1 {
			break
		}
	}
	return nb
}

/*
Return true iff data corruption is discovered.

	Returns false if there is no problem.
*/
func unRLEObufToOutputFAST(s *DState) bool {
	var k1 int32

	if s.blockRandomised {

		for {
			/* try to finish existing run */
			for {
				if len(s.strm.Out) == 0 {
					return false
				}
				if s.stateOutLen == 0 {
					break
				}
				bzUpdateCRC(&s.calculatedBlockCRC, s.stateOutCh)
				s.stateOutLen--
				s.strm.writeByte(s.stateOutCh)
			}

			/* can a new run be started? */
			if s.nblockUsed == s.saveNblock+1 {
				return false
			}

			/* Only caused by corrupt data stream? */
			if s.nblockUsed > s.saveNblock+1 {
				return true
			}

			s.stateOutLen = 1
			s.stateOutCh = byte(s.k0)
			if !bzGetFast(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			s.stateOutLen = 2
			if !bzGetFast(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			s.stateOutLen = 3
			if !bzGetFast(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			if !bzGetFast(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			s.stateOutLen = k1 + 4
			if !bzGetFast(s, &s.k0) {
				return true
			}
			bzRandUpdMaskD(s)
			s.k0 ^= bzRandMaskD(s)
			s.nblockUsed++
		}

	} else {

		/* restore */
		cCalculatedBlockCRC := s.calculatedBlockCRC
		cStateOutCh := s.stateOutCh
		cStateOutLen := s.stateOutLen
		cNblockUsed := s.nblockUsed
		cK0 := s.k0
		cTT := s.tt
		cTPos := s.tPos
		csOut := s.strm.Out
		/* end restore */

		/* orochi: the output position is an index into csOut instead of
		   C's walking pointer (and of the earlier port's reslicing),
		   and the CRC of the bytes written here is not updated per
		   byte but computed in one pass over the written region when
		   the function returns (crc32Fast processes eight bytes at a
		   time; CRC composition is associative, so the value is
		   exactly C's). */
		oi := 0
		outLen := len(csOut)
		crcStart := cCalculatedBlockCRC

		sSaveNblockPP := s.saveNblock + 1

		var k1c int32
		var cTPosI int

		for {
			/* try to finish existing run */
			/* orochi: C labels s_state_out_len_eq_one inside the
			   "if (c_state_out_len > 0)" block and jumps into it. Go
			   forbids jumping into a block, so the label sits at loop
			   body level here and the zero-length case jumps over it,
			   which is the same control flow. The bytes of a run are
			   written in one counted loop instead of per byte: exactly
			   the bytes and the suspension behavior of C's loop. */
			if cStateOutLen <= 0 {
				goto afterEqOne
			}
			for {
				if oi >= outLen {
					goto returnNotr
				}
				if cStateOutLen == 1 {
					break
				}
				m := int(cStateOutLen) - 1
				if m > outLen-oi {
					m = outLen - oi
				}
				{
					ch := cStateOutCh
					out := csOut[oi : oi+m : oi+m]
					for k := range out {
						out[k] = ch
					}
				}
				cStateOutLen -= int32(m)
				oi += m
			}

		sStateOutLenEqOne:
			if oi >= outLen {
				cStateOutLen = 1
				goto returnNotr
			}
			csOut[oi] = cStateOutCh
			oi++

		afterEqOne:
			/* Only caused by corrupt data stream? */
			if cNblockUsed > sSaveNblockPP {
				return true
			}

			/* can a new run be started? */
			if cNblockUsed == sSaveNblockPP {
				cStateOutLen = 0
				goto returnNotr
			}
			cStateOutCh = byte(cK0)
			/* BZ_GET_FAST_C(k1) */
			cTPosI = int(cTPos)
			if cTPosI < 0 || cTPosI >= len(cTT) {
				return true
			}
			cTPos = cTT[cTPosI]
			k1c = int32(cTPos & 0xff)
			cTPos >>= 8
			cNblockUsed++
			if k1c != cK0 {
				cK0 = k1c
				goto sStateOutLenEqOne
			}
			if cNblockUsed == sSaveNblockPP {
				goto sStateOutLenEqOne
			}

			cStateOutLen = 2
			cTPosI = int(cTPos)
			if cTPosI < 0 || cTPosI >= len(cTT) {
				return true
			}
			cTPos = cTT[cTPosI]
			k1c = int32(cTPos & 0xff)
			cTPos >>= 8
			cNblockUsed++
			if cNblockUsed == sSaveNblockPP {
				continue
			}
			if k1c != cK0 {
				cK0 = k1c
				continue
			}

			cStateOutLen = 3
			cTPosI = int(cTPos)
			if cTPosI < 0 || cTPosI >= len(cTT) {
				return true
			}
			cTPos = cTT[cTPosI]
			k1c = int32(cTPos & 0xff)
			cTPos >>= 8
			cNblockUsed++
			if cNblockUsed == sSaveNblockPP {
				continue
			}
			if k1c != cK0 {
				cK0 = k1c
				continue
			}

			cTPosI = int(cTPos)
			if cTPosI < 0 || cTPosI >= len(cTT) {
				return true
			}
			cTPos = cTT[cTPosI]
			k1c = int32(cTPos & 0xff)
			cTPos >>= 8
			cNblockUsed++
			cStateOutLen = k1c + 4
			cTPosI = int(cTPos)
			if cTPosI < 0 || cTPosI >= len(cTT) {
				return true
			}
			cTPos = cTT[cTPosI]
			cK0 = int32(cTPos & 0xff)
			cTPos >>= 8
			cNblockUsed++
		}

	returnNotr:
		totalOutLo32Old := s.strm.TotalOutLo32
		s.strm.TotalOutLo32 += uint32(oi)
		if s.strm.TotalOutLo32 < totalOutLo32Old {
			s.strm.TotalOutHi32++
		}
		cCalculatedBlockCRC = crc32Fast(crcStart, csOut[:oi])

		/* save */
		s.calculatedBlockCRC = cCalculatedBlockCRC
		s.stateOutCh = cStateOutCh
		s.stateOutLen = cStateOutLen
		s.nblockUsed = cNblockUsed
		s.k0 = cK0
		s.tt = cTT
		s.tPos = cTPos
		s.strm.Out = csOut[oi:]
		/* end save */
	}
	return false
}

/*
Return true iff data corruption is discovered.

	Returns false if there is no problem.
*/
func unRLEObufToOutputSMALL(s *DState) bool {
	var k1 int32

	if s.blockRandomised {

		for {
			/* try to finish existing run */
			for {
				if len(s.strm.Out) == 0 {
					return false
				}
				if s.stateOutLen == 0 {
					break
				}
				bzUpdateCRC(&s.calculatedBlockCRC, s.stateOutCh)
				s.stateOutLen--
				s.strm.writeByte(s.stateOutCh)
			}

			/* can a new run be started? */
			if s.nblockUsed == s.saveNblock+1 {
				return false
			}

			/* Only caused by corrupt data stream? */
			if s.nblockUsed > s.saveNblock+1 {
				return true
			}

			s.stateOutLen = 1
			s.stateOutCh = byte(s.k0)
			if !bzGetSmall(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			s.stateOutLen = 2
			if !bzGetSmall(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			s.stateOutLen = 3
			if !bzGetSmall(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			if !bzGetSmall(s, &k1) {
				return true
			}
			bzRandUpdMaskD(s)
			k1 ^= bzRandMaskD(s)
			s.nblockUsed++
			s.stateOutLen = k1 + 4
			if !bzGetSmall(s, &s.k0) {
				return true
			}
			bzRandUpdMaskD(s)
			s.k0 ^= bzRandMaskD(s)
			s.nblockUsed++
		}

	} else {

		for {
			/* try to finish existing run */
			for {
				if len(s.strm.Out) == 0 {
					return false
				}
				if s.stateOutLen == 0 {
					break
				}
				bzUpdateCRC(&s.calculatedBlockCRC, s.stateOutCh)
				s.stateOutLen--
				s.strm.writeByte(s.stateOutCh)
			}

			/* can a new run be started? */
			if s.nblockUsed == s.saveNblock+1 {
				return false
			}

			/* Only caused by corrupt data stream? */
			if s.nblockUsed > s.saveNblock+1 {
				return true
			}

			s.stateOutLen = 1
			s.stateOutCh = byte(s.k0)
			if !bzGetSmall(s, &k1) {
				return true
			}
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			s.stateOutLen = 2
			if !bzGetSmall(s, &k1) {
				return true
			}
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			s.stateOutLen = 3
			if !bzGetSmall(s, &k1) {
				return true
			}
			s.nblockUsed++
			if s.nblockUsed == s.saveNblock+1 {
				continue
			}
			if k1 != s.k0 {
				s.k0 = k1
				continue
			}

			if !bzGetSmall(s, &k1) {
				return true
			}
			s.nblockUsed++
			s.stateOutLen = k1 + 4
			if !bzGetSmall(s, &s.k0) {
				return true
			}
			s.nblockUsed++
		}
	}
}

// BZ2_bzDecompressInit is BZ2_bzDecompressInit.
func BZ2_bzDecompressInit(strm *Stream, verbosity, small int) int {
	if !bzConfigOK() {
		return BZ_CONFIG_ERROR
	}

	if strm == nil {
		return BZ_PARAM_ERROR
	}
	if small != 0 && small != 1 {
		return BZ_PARAM_ERROR
	}
	if verbosity < 0 || verbosity > 4 {
		return BZ_PARAM_ERROR
	}

	s := new(DState)
	s.strm = strm
	strm.state = s
	s.state = BZ_X_MAGIC_1
	s.bsLive = 0
	s.bsBuff = 0
	s.calculatedCombinedCRC = 0
	strm.TotalInLo32 = 0
	strm.TotalInHi32 = 0
	strm.TotalOutLo32 = 0
	strm.TotalOutHi32 = 0
	s.smallDecompress = small != 0
	s.ll4 = nil
	s.ll16 = nil
	s.tt = nil
	s.currBlockNo = 0
	s.verbosity = int32(verbosity)

	return BZ_OK
}

// BZ2_bzDecompress is BZ2_bzDecompress.
func BZ2_bzDecompress(strm *Stream) int {
	var corrupt bool
	if strm == nil {
		return BZ_PARAM_ERROR
	}
	if strm.state == nil {
		return BZ_PARAM_ERROR
	}
	s := strm.state.(*DState)
	if s.strm != strm {
		return BZ_PARAM_ERROR
	}

	for {
		if s.state == BZ_X_IDLE {
			return BZ_SEQUENCE_ERROR
		}
		if s.state == BZ_X_OUTPUT {
			if s.smallDecompress {
				corrupt = unRLEObufToOutputSMALL(s)
			} else {
				corrupt = unRLEObufToOutputFAST(s)
			}
			if corrupt {
				return BZ_DATA_ERROR
			}
			if s.nblockUsed == s.saveNblock+1 && s.stateOutLen == 0 {
				bzFinaliseCRC(&s.calculatedBlockCRC)
				if s.calculatedBlockCRC != s.storedBlockCRC {
					return BZ_DATA_ERROR
				}
				s.calculatedCombinedCRC =
					(s.calculatedCombinedCRC << 1) |
						(s.calculatedCombinedCRC >> 31)
				s.calculatedCombinedCRC ^= s.calculatedBlockCRC
				s.state = BZ_X_BLKHDR_1
			} else {
				return BZ_OK
			}
		}
		if s.state >= BZ_X_MAGIC_1 {
			r := int(BZ2_decompress(s))
			if r == BZ_STREAM_END {
				if s.calculatedCombinedCRC != s.storedCombinedCRC {
					return BZ_DATA_ERROR
				}
				return r
			}
			if s.state != BZ_X_OUTPUT {
				return r
			}
		}
	}
}

// BZ2_bzDecompressEnd is BZ2_bzDecompressEnd. As with compression, Go's
// collector reclaims the state; validation and detaching match C.
func BZ2_bzDecompressEnd(strm *Stream) int {
	if strm == nil {
		return BZ_PARAM_ERROR
	}
	if strm.state == nil {
		return BZ_PARAM_ERROR
	}
	s := strm.state.(*DState)
	if s.strm != strm {
		return BZ_PARAM_ERROR
	}

	// orochi: tt goes back to the pool (see pool.go); the stream must not
	// be used again, as in C where it is freed.
	if s.tt != nil {
		putTT(s.blockSize100k, s.tt)
		s.tt = nil
	}
	strm.state = nil

	return BZ_OK
}
