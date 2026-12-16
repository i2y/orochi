// Translates compress.c of bzip2 1.0.8.

// The notice of compress.c of bzip2 1.0.8:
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

/*--- Bit stream I/O ---*/

func BZ2_bsInitWrite(s *EState) {
	s.bsLive = 0
	s.bsBuff = 0
}

func bsFinishWrite(s *EState) {
	for s.bsLive > 0 {
		s.zbits[s.numZ] = byte(s.bsBuff >> 24)
		s.numZ++
		s.bsBuff <<= 8
		s.bsLive -= 8
	}
}

func bsNEEDW(s *EState) {
	for s.bsLive >= 8 {
		s.zbits[s.numZ] = byte(s.bsBuff >> 24)
		s.numZ++
		s.bsBuff <<= 8
		s.bsLive -= 8
	}
}

func bsW(s *EState, n int32, v uint32) {
	bsNEEDW(s)
	s.bsBuff |= v << (32 - s.bsLive - n)
	s.bsLive += n
}

func bsPutUInt32(s *EState, u uint32) {
	bsW(s, 8, (u>>24)&0xff)
	bsW(s, 8, (u>>16)&0xff)
	bsW(s, 8, (u>>8)&0xff)
	bsW(s, 8, u&0xff)
}

func bsPutUChar(s *EState, c byte) {
	bsW(s, 8, uint32(c))
}

/*--- The back end proper ---*/

func makeMaps_e(s *EState) {
	var i int32
	s.nInUse = 0
	for i = 0; i < 256; i++ {
		if s.inUse[i] {
			s.unseqToSeq[i] = byte(s.nInUse)
			s.nInUse++
		}
	}
}

func generateMTFValues(s *EState) {
	var yy [256]byte
	var i, j int32
	var zPend int32
	var wr int32
	var EOB int32

	ptr := s.ptr
	block := s.block
	mtfv := s.mtfv

	makeMaps_e(s)
	EOB = s.nInUse + 1

	for i = 0; i <= EOB; i++ {
		s.mtfFreq[i] = 0
	}

	wr = 0
	zPend = 0
	for i = 0; i < s.nInUse; i++ {
		yy[i] = byte(i)
	}

	for i = 0; i < s.nblock; i++ {
		var llI byte
		j = int32(ptr[i]) - 1
		if j < 0 {
			j += s.nblock
		}
		llI = s.unseqToSeq[block[j]]

		if yy[0] == llI {
			zPend++
		} else {
			if zPend > 0 {
				zPend--
				for {
					if zPend&1 != 0 {
						mtfv[wr] = BZ_RUNB
						wr++
						s.mtfFreq[BZ_RUNB]++
					} else {
						mtfv[wr] = BZ_RUNA
						wr++
						s.mtfFreq[BZ_RUNA]++
					}
					if zPend < 2 {
						break
					}
					zPend = (zPend - 2) / 2
				}
				zPend = 0
			}
			{
				var rtmp byte
				var pos int32
				var rllI byte
				rtmp = yy[1]
				yy[1] = yy[0]
				pos = 1
				rllI = llI
				for rllI != rtmp {
					var rtmp2 byte
					pos++
					rtmp2 = rtmp
					rtmp = yy[pos]
					yy[pos] = rtmp2
				}
				yy[0] = rtmp
				j = pos
				mtfv[wr] = uint16(j + 1)
				wr++
				s.mtfFreq[j+1]++
			}
		}
	}

	if zPend > 0 {
		zPend--
		for {
			if zPend&1 != 0 {
				mtfv[wr] = BZ_RUNB
				wr++
				s.mtfFreq[BZ_RUNB]++
			} else {
				mtfv[wr] = BZ_RUNA
				wr++
				s.mtfFreq[BZ_RUNA]++
			}
			if zPend < 2 {
				break
			}
			zPend = (zPend - 2) / 2
		}
		zPend = 0
	}

	mtfv[wr] = uint16(EOB)
	wr++
	s.mtfFreq[EOB]++

	s.nMTF = wr
}

const BZ_LESSER_ICOST = 0
const BZ_GREATER_ICOST = 15

func sendMTFValues(s *EState) {
	var v, t, i, j, gs, ge, totc, bt, bc, iter int32
	var nSelectors, alphaSize, minLen, maxLen, selCtr int32
	var nGroups, nBytes int32

	var cost [BZ_N_GROUPS]uint16
	var fave [BZ_N_GROUPS]int32

	mtfv := s.mtfv

	alphaSize = s.nInUse + 2
	for t = 0; t < BZ_N_GROUPS; t++ {
		for v = 0; v < alphaSize; v++ {
			s.len[t][v] = BZ_GREATER_ICOST
		}
	}

	/*--- Decide how many coding tables to use ---*/
	assertH(s.nMTF > 0, 3001)
	if s.nMTF < 200 {
		nGroups = 2
	} else if s.nMTF < 600 {
		nGroups = 3
	} else if s.nMTF < 1200 {
		nGroups = 4
	} else if s.nMTF < 2400 {
		nGroups = 5
	} else {
		nGroups = 6
	}

	/*--- Generate an initial set of coding tables ---*/
	{
		var nPart, remF, tFreq, aFreq int32

		nPart = nGroups
		remF = s.nMTF
		gs = 0
		for nPart > 0 {
			tFreq = remF / nPart
			ge = gs - 1
			aFreq = 0
			for aFreq < tFreq && ge < alphaSize-1 {
				ge++
				aFreq += s.mtfFreq[ge]
			}

			if ge > gs &&
				nPart != nGroups && nPart != 1 &&
				((nGroups-nPart)%2 == 1) {
				aFreq -= s.mtfFreq[ge]
				ge--
			}

			for v = 0; v < alphaSize; v++ {
				if v >= gs && v <= ge {
					s.len[nPart-1][v] = BZ_LESSER_ICOST
				} else {
					s.len[nPart-1][v] = BZ_GREATER_ICOST
				}
			}

			nPart--
			gs = ge + 1
			remF -= aFreq
		}
	}

	/*--- Iterate up to BZ_N_ITERS times to improve the tables. ---*/
	for iter = 0; iter < BZ_N_ITERS; iter++ {
		for t = 0; t < nGroups; t++ {
			fave[t] = 0
		}

		for t = 0; t < nGroups; t++ {
			for v = 0; v < alphaSize; v++ {
				s.rfreq[t][v] = 0
			}
		}

		/* Set up the auxiliary length table for the common case. */
		if nGroups == 6 {
			for v = 0; v < alphaSize; v++ {
				s.lenPack[v][0] = uint32(s.len[1][v])<<16 | uint32(s.len[0][v])
				s.lenPack[v][1] = uint32(s.len[3][v])<<16 | uint32(s.len[2][v])
				s.lenPack[v][2] = uint32(s.len[5][v])<<16 | uint32(s.len[4][v])
			}
		}

		nSelectors = 0
		totc = 0
		gs = 0
		for {
			/*--- Set group start & end marks. --*/
			if gs >= s.nMTF {
				break
			}
			ge = gs + BZ_G_SIZE - 1
			if ge >= s.nMTF {
				ge = s.nMTF - 1
			}

			/* Calculate the cost of this group as coded by each table. */
			for t = 0; t < nGroups; t++ {
				cost[t] = 0
			}

			if nGroups == 6 && 50 == ge-gs+1 {
				/* Fast track the common case. */
				var cost01, cost23, cost45 uint32
				cost01, cost23, cost45 = 0, 0, 0
				for nn := int32(0); nn < 50; nn++ {
					icv := mtfv[gs+nn]
					cost01 += s.lenPack[icv][0]
					cost23 += s.lenPack[icv][1]
					cost45 += s.lenPack[icv][2]
				}

				cost[0] = uint16(cost01 & 0xffff)
				cost[1] = uint16(cost01 >> 16)
				cost[2] = uint16(cost23 & 0xffff)
				cost[3] = uint16(cost23 >> 16)
				cost[4] = uint16(cost45 & 0xffff)
				cost[5] = uint16(cost45 >> 16)
			} else {
				/* Slow version which correctly handles all situations. */
				for i = gs; i <= ge; i++ {
					icv := mtfv[i]
					for t = 0; t < nGroups; t++ {
						cost[t] += uint16(s.len[t][icv])
					}
				}
			}

			/* Find the coding table which is best for this group. */
			bc = 999999999
			bt = -1
			for t = 0; t < nGroups; t++ {
				if int32(cost[t]) < bc {
					bc = int32(cost[t])
					bt = t
				}
			}
			totc += bc
			fave[bt]++
			s.selector[nSelectors] = byte(bt)
			nSelectors++

			/* Increment the symbol frequencies for the selected table. */
			for i = gs; i <= ge; i++ {
				s.rfreq[bt][mtfv[i]]++
			}

			gs = ge + 1
		}

		/* Recompute the tables based on the accumulated frequencies. */
		for t = 0; t < nGroups; t++ {
			BZ2_hbMakeCodeLengths(s.len[t][:], s.rfreq[t][:], alphaSize, 17)
		}
	}

	assertH(nGroups < 8, 3002)
	assertH(nSelectors < 32768 && nSelectors <= BZ_MAX_SELECTORS, 3003)

	/*--- Compute MTF values for the selectors. ---*/
	{
		var pos [BZ_N_GROUPS]byte
		var llI, tmp2, tmp byte
		for i = 0; i < nGroups; i++ {
			pos[i] = byte(i)
		}
		for i = 0; i < nSelectors; i++ {
			llI = s.selector[i]
			j = 0
			tmp = pos[j]
			for llI != tmp {
				j++
				tmp2 = tmp
				tmp = pos[j]
				pos[j] = tmp2
			}
			pos[0] = tmp
			s.selectorMtf[i] = byte(j)
		}
	}

	/*--- Assign actual codes for the tables. --*/
	for t = 0; t < nGroups; t++ {
		minLen = 32
		maxLen = 0
		for i = 0; i < alphaSize; i++ {
			if int32(s.len[t][i]) > maxLen {
				maxLen = int32(s.len[t][i])
			}
			if int32(s.len[t][i]) < minLen {
				minLen = int32(s.len[t][i])
			}
		}
		assertH(!(maxLen > 17), 3004)
		assertH(!(minLen < 1), 3005)
		BZ2_hbAssignCodes(s.code[t][:], s.len[t][:], minLen, maxLen, alphaSize)
	}

	/*--- Transmit the mapping table. ---*/
	{
		var inUse16 [16]bool
		for i = 0; i < 16; i++ {
			inUse16[i] = false
			for j = 0; j < 16; j++ {
				if s.inUse[i*16+j] {
					inUse16[i] = true
				}
			}
		}

		nBytes = s.numZ
		for i = 0; i < 16; i++ {
			if inUse16[i] {
				bsW(s, 1, 1)
			} else {
				bsW(s, 1, 0)
			}
		}

		for i = 0; i < 16; i++ {
			if inUse16[i] {
				for j = 0; j < 16; j++ {
					if s.inUse[i*16+j] {
						bsW(s, 1, 1)
					} else {
						bsW(s, 1, 0)
					}
				}
			}
		}
		_ = nBytes
	}

	/*--- Now the selectors. ---*/
	nBytes = s.numZ
	bsW(s, 3, uint32(nGroups))
	bsW(s, 15, uint32(nSelectors))
	for i = 0; i < nSelectors; i++ {
		for j = 0; j < int32(s.selectorMtf[i]); j++ {
			bsW(s, 1, 1)
		}
		bsW(s, 1, 0)
	}
	_ = nBytes

	/*--- Now the coding tables. ---*/
	nBytes = s.numZ

	for t = 0; t < nGroups; t++ {
		curr := int32(s.len[t][0])
		bsW(s, 5, uint32(curr))
		for i = 0; i < alphaSize; i++ {
			for curr < int32(s.len[t][i]) {
				bsW(s, 2, 2)
				curr++ /* 10 */
			}
			for curr > int32(s.len[t][i]) {
				bsW(s, 2, 3)
				curr-- /* 11 */
			}
			bsW(s, 1, 0)
		}
	}
	_ = nBytes

	/*--- And finally, the block data proper ---*/
	nBytes = s.numZ
	selCtr = 0
	gs = 0
	for {
		if gs >= s.nMTF {
			break
		}
		ge = gs + BZ_G_SIZE - 1
		if ge >= s.nMTF {
			ge = s.nMTF - 1
		}
		assertH(int32(s.selector[selCtr]) < nGroups, 3006)

		sel := s.selector[selCtr]
		for i = gs; i <= ge; i++ {
			sym := mtfv[i]
			bsW(s,
				int32(s.len[sel][sym]),
				uint32(s.code[sel][sym]))
		}

		gs = ge + 1
		selCtr++
	}
	assertH(selCtr == nSelectors, 3007)
	_ = nBytes
}

func BZ2_compressBlock(s *EState, isLastBlock bool) {
	if s.nblock > 0 {
		bzFinaliseCRC(&s.blockCRC)
		s.combinedCRC = (s.combinedCRC << 1) | (s.combinedCRC >> 31)
		s.combinedCRC ^= s.blockCRC
		if s.blockNo > 1 {
			s.numZ = 0
		}

		BZ2_blockSort(s)
	}

	s.zbits = s.block[s.nblock:]

	/*-- If this is the first block, create the stream header. --*/
	if s.blockNo == 1 {
		BZ2_bsInitWrite(s)
		bsPutUChar(s, BZ_HDR_B)
		bsPutUChar(s, BZ_HDR_Z)
		bsPutUChar(s, BZ_HDR_h)
		bsPutUChar(s, byte(BZ_HDR_0+s.blockSize100k))
	}

	if s.nblock > 0 {
		bsPutUChar(s, 0x31)
		bsPutUChar(s, 0x41)
		bsPutUChar(s, 0x59)
		bsPutUChar(s, 0x26)
		bsPutUChar(s, 0x53)
		bsPutUChar(s, 0x59)

		/*-- Now the block's CRC, so it is in a known place. --*/
		bsPutUInt32(s, s.blockCRC)

		/*-- A single bit indicating (non-)randomisation: always no. --*/
		bsW(s, 1, 0)

		bsW(s, 24, uint32(s.origPtr))
		generateMTFValues(s)
		sendMTFValues(s)
	}

	/*-- If this is the last block, add the stream trailer. --*/
	if isLastBlock {
		bsPutUChar(s, 0x17)
		bsPutUChar(s, 0x72)
		bsPutUChar(s, 0x45)
		bsPutUChar(s, 0x38)
		bsPutUChar(s, 0x50)
		bsPutUChar(s, 0x90)
		bsPutUInt32(s, s.combinedCRC)
		bsFinishWrite(s)
	}
}
