// Translates decompress.c of bzip2 1.0.8.
//
// orochi: the C original is a resumable function built from switch cases,
// gotos and macros. Go does not allow jumping into a block, so the machine
// is written flat: every re-entry point of the C switch is a top-level
// label here, all locals are hoisted exactly as in C, and the loops that
// contain a re-entry point are unrolled into gotos. Code between two
// re-entry points keeps C's structure. Bit input is the self-contained
// getBits loop of C's GET_BITS: it is atomic with respect to suspension
// because the partial bit buffer already lives in DState.
// The notice of decompress.c of bzip2 1.0.8:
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

func makeMapsD(s *DState) {
	var i int32
	s.nInUse = 0
	for i = 0; i < 256; i++ {
		if s.inUse[i] {
			s.seqToUnseq[s.nInUse] = byte(i)
			s.nInUse++
		}
	}
}

// fastTabDisabled leaves every fast table empty, so that the decoder takes
// the bit-by-bit path of C everywhere. Tests set it to compare the two paths
// (orochi); nothing else does.
var fastTabDisabled bool

// buildFastTab fills s.fasttab[g] from the canonical decode tables of
// group g (orochi). A table entry is indexed by the next fastBits bits of
// input, most significant first. The scan replicates the acceptance rule
// of the bit-by-bit decoder: a length-len code is accepted exactly when
// its len-bit value v is at most limit[len] while its len-1 prefix is
// beyond limit[len-1], that is v in [2*(limit[len-1]+1), limit[len]] (with
// [0, limit[minLen]] for minLen). Entries outside every such interval, or
// whose perm index the bit-by-bit decoder would reject, stay zero and
// take the slow path, so corrupt streams error exactly as in C.
func buildFastTab(s *DState, g int32) {
	tab := s.fasttab[g][:]
	for i := range tab {
		tab[i] = 0
	}
	if fastTabDisabled {
		return
	}
	limit := s.limit[g][:]
	base := s.base[g][:]
	perm := s.perm[g][:]
	minLen := s.minLens[g]
	maxLen := s.maxLens[g]
	if maxLen > fastBits {
		maxLen = fastBits
	}
	for len_ := minLen; len_ <= maxLen; len_++ {
		var lo int32
		if len_ == minLen {
			lo = 0
		} else {
			lo = 2 * (limit[len_-1] + 1)
		}
		hi := limit[len_]
		if hi >= 1<<len_ {
			hi = 1<<len_ - 1
		}
		shift := uint(fastBits - len_)
		for v := lo; v <= hi; v++ {
			pi := v - base[len_]
			if pi < 0 || pi >= BZ_MAX_ALPHA_SIZE {
				continue
			}
			e := uint32(len_)<<9 | uint32(perm[pi])
			first := v << shift
			span := int32(1) << shift
			for x := first; x < first+span; x++ {
				tab[x] = e
			}
		}
	}
}

// getBits is C's GET_BITS without the label plumbing: true and the value
// when nnn bits were assembled, false when input ran out (the partial bits
// remain in s.bsBuff/s.bsLive).
func (s *DState) getBits(nnn int32) (int32, bool) {
	for {
		if s.bsLive >= nnn {
			v := (s.bsBuff >> (s.bsLive - nnn)) & ((uint32(1) << nnn) - 1)
			s.bsLive -= nnn
			return int32(v), true
		}
		if len(s.strm.In) == 0 {
			return 0, false
		}
		s.bsBuff = (s.bsBuff << 8) | uint32(s.strm.In[0])
		s.bsLive += 8
		s.strm.readByte()
	}
}

// fastBitWindow returns the next fastBits input bits, most significant
// first, using the buffered bits and then bytes of strm.In without consuming
// anything. Bits past the end of the input are zero; avail is the number of
// window bits (capped at fastBits) that are real input. Because the bit-by-bit
// decoder pulls a whole byte whenever it needs one bit of it, avail counts
// whole examined bytes.
func (s *DState) fastBitWindow() (uint32, int32) {
	live := s.bsLive
	in := s.strm.In
	if live < fastBits && len(in) >= 2 {
		// hot path: concatenate two lookahead bytes and take the bits
		// needed to complete the window. Reading them consumes nothing.
		n := fastBits - live
		idx := (s.bsBuff & ((uint32(1) << live) - 1)) << n
		idx |= (uint32(in[0])<<8 | uint32(in[1])) >> (16 - n)
		return idx, fastBits
	}
	return s.fastBitWindowCold()
}

// fastBitWindowCold is the slow input-edge path of fastBitWindow: almost
// no input remains in this call, or more than fastBits bits are already
// buffered (not reached between complete Huffman codes, but harmless).
func (s *DState) fastBitWindowCold() (uint32, int32) {
	live := s.bsLive
	if live >= fastBits {
		return (s.bsBuff >> (live - fastBits)) & (1<<fastBits - 1), fastBits
	}
	idx := (s.bsBuff & ((uint32(1) << live) - 1)) << (fastBits - live)
	avail := live
	need := fastBits - live
	in := s.strm.In
	for need > 0 && len(in) > 0 {
		b := uint32(in[0])
		in = in[1:]
		if need >= 8 {
			idx |= b << (need - 8)
			need -= 8
		} else {
			idx |= b >> (8 - need)
			need = 0
		}
		avail += 8
	}
	if avail > fastBits {
		avail = fastBits
	}
	return idx, avail
}

// consumeBits consumes nnn bits exactly as the sequence of GET_BITS calls of
// the bit-by-bit decoder would: whole input bytes enter the bit buffer only
// when the bits consumed so far require them. The caller must already know
// that nnn bits are present; fastBitWindow's avail establishes that.
func (s *DState) consumeBits(nnn int32) {
	for s.bsLive < nnn {
		s.bsBuff = (s.bsBuff << 8) | uint32(s.strm.In[0])
		s.bsLive += 8
		s.strm.readByte()
	}
	s.bsLive -= nnn
}

func BZ2_decompress(s *DState) int32 {
	var uc byte
	var retVal int32
	var minLen, maxLen int32
	strm := s.strm

	/* stuff that needs to be saved/restored */
	var i int32
	var j int32
	var t int32
	var alphaSize int32
	var nGroups int32
	var nSelectors int32
	var EOB int32
	var groupNo int32
	var groupPos int32
	var nextSym int32
	var nblockMAX int32
	var nblock int32
	var es int32
	var N int32
	var curr int32
	var zt int32
	var zn int32
	var zvec int32
	var zj int32
	var gSel int32
	var gMinlen int32
	var gLimit []int32
	var gBase []int32
	var gPerm []int32

	var tmpbits int32
	var ok bool
	var pos [BZ_N_GROUPS]byte
	var tmp, v byte

	_ = strm

	if s.state == BZ_X_MAGIC_1 {
		/*initialise the save area*/
		s.saveI = 0
		s.saveJ = 0
		s.saveT = 0
		s.saveAlphaSize = 0
		s.saveNGroups = 0
		s.saveNSelectors = 0
		s.saveEOB = 0
		s.saveGroupNo = 0
		s.saveGroupPos = 0
		s.saveNextSym = 0
		s.saveNblockMAX = 0
		s.saveNblock = 0
		s.saveEs = 0
		s.saveN = 0
		s.saveCurr = 0
		s.saveZt = 0
		s.saveZn = 0
		s.saveZvec = 0
		s.saveZj = 0
		s.saveGSel = 0
		s.saveGMinlen = 0
		s.saveGLimit = nil
		s.saveGBase = nil
		s.saveGPerm = nil
	}

	/*restore from the save area*/
	i = s.saveI
	j = s.saveJ
	t = s.saveT
	alphaSize = s.saveAlphaSize
	nGroups = s.saveNGroups
	nSelectors = s.saveNSelectors
	EOB = s.saveEOB
	groupNo = s.saveGroupNo
	groupPos = s.saveGroupPos
	nextSym = s.saveNextSym
	nblockMAX = s.saveNblockMAX
	nblock = s.saveNblock
	es = s.saveEs
	N = s.saveN
	curr = s.saveCurr
	zt = s.saveZt
	zn = s.saveZn
	zvec = s.saveZvec
	zj = s.saveZj
	gSel = s.saveGSel
	gMinlen = s.saveGMinlen
	gLimit = s.saveGLimit
	gBase = s.saveGBase
	gPerm = s.saveGPerm

	retVal = BZ_OK

	switch s.state {
	case BZ_X_MAGIC_1:
		goto stMagic1
	case BZ_X_MAGIC_2:
		goto stMagic2
	case BZ_X_MAGIC_3:
		goto stMagic3
	case BZ_X_MAGIC_4:
		goto stMagic4
	case BZ_X_BLKHDR_1:
		goto stBlkHdr1
	case BZ_X_BLKHDR_2:
		goto stBlkHdr2
	case BZ_X_BLKHDR_3:
		goto stBlkHdr3
	case BZ_X_BLKHDR_4:
		goto stBlkHdr4
	case BZ_X_BLKHDR_5:
		goto stBlkHdr5
	case BZ_X_BLKHDR_6:
		goto stBlkHdr6
	case BZ_X_BCRC_1:
		goto stBCRC1
	case BZ_X_BCRC_2:
		goto stBCRC2
	case BZ_X_BCRC_3:
		goto stBCRC3
	case BZ_X_BCRC_4:
		goto stBCRC4
	case BZ_X_RANDBIT:
		goto stRandBit
	case BZ_X_ORIGPTR_1:
		goto stOrigPtr1
	case BZ_X_ORIGPTR_2:
		goto stOrigPtr2
	case BZ_X_ORIGPTR_3:
		goto stOrigPtr3
	case BZ_X_MAPPING_1:
		goto stMapping1
	case BZ_X_MAPPING_2:
		goto stMapping2
	case BZ_X_SELECTOR_1:
		goto stSelector1
	case BZ_X_SELECTOR_2:
		goto stSelector2
	case BZ_X_SELECTOR_3:
		goto stSelector3
	case BZ_X_CODING_1:
		goto stCoding1
	case BZ_X_CODING_2:
		goto stCoding2
	case BZ_X_CODING_3:
		goto stCoding3
	case BZ_X_MTF_1:
		goto stMTF1
	case BZ_X_MTF_2:
		goto stMTF2
	case BZ_X_MTF_3:
		goto stMTF3
	case BZ_X_MTF_4:
		goto stMTF4
	case BZ_X_MTF_5:
		goto stMTF5
	case BZ_X_MTF_6:
		goto stMTF6
	case BZ_X_ENDHDR_2:
		goto stEndHdr2
	case BZ_X_ENDHDR_3:
		goto stEndHdr3
	case BZ_X_ENDHDR_4:
		goto stEndHdr4
	case BZ_X_ENDHDR_5:
		goto stEndHdr5
	case BZ_X_ENDHDR_6:
		goto stEndHdr6
	case BZ_X_CCRC_1:
		goto stCCRC1
	case BZ_X_CCRC_2:
		goto stCCRC2
	case BZ_X_CCRC_3:
		goto stCCRC3
	case BZ_X_CCRC_4:
		goto stCCRC4
	default:
		assertH(false, 4001)
	}

stMagic1:
	s.state = BZ_X_MAGIC_1
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != BZ_HDR_B {
		retVal = BZ_DATA_ERROR_MAGIC
		goto saveStateAndReturn
	}

stMagic2:
	s.state = BZ_X_MAGIC_2
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != BZ_HDR_Z {
		retVal = BZ_DATA_ERROR_MAGIC
		goto saveStateAndReturn
	}

stMagic3:
	s.state = BZ_X_MAGIC_3
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != BZ_HDR_h {
		retVal = BZ_DATA_ERROR_MAGIC
		goto saveStateAndReturn
	}

stMagic4:
	s.state = BZ_X_MAGIC_4
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	s.blockSize100k = tmpbits
	if s.blockSize100k < (BZ_HDR_0+1) ||
		s.blockSize100k > (BZ_HDR_0+9) {
		retVal = BZ_DATA_ERROR_MAGIC
		goto saveStateAndReturn
	}
	s.blockSize100k -= BZ_HDR_0

	if s.smallDecompress {
		s.ll16 = make([]uint16, s.blockSize100k*100000)
		s.ll4 = make([]byte, (1+s.blockSize100k*100000)>>1)
		if s.ll16 == nil || s.ll4 == nil {
			retVal = BZ_MEM_ERROR
			goto saveStateAndReturn
		}
	} else {
		s.tt = getTT(s.blockSize100k)
		if s.tt == nil {
			retVal = BZ_MEM_ERROR
			goto saveStateAndReturn
		}
	}

stBlkHdr1:
	s.state = BZ_X_BLKHDR_1
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)

	if uc == 0x17 {
		goto endhdr2
	}
	if uc != 0x31 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stBlkHdr2:
	s.state = BZ_X_BLKHDR_2
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x41 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stBlkHdr3:
	s.state = BZ_X_BLKHDR_3
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x59 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stBlkHdr4:
	s.state = BZ_X_BLKHDR_4
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x26 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stBlkHdr5:
	s.state = BZ_X_BLKHDR_5
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x53 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stBlkHdr6:
	s.state = BZ_X_BLKHDR_6
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x59 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

	s.currBlockNo++

	s.storedBlockCRC = 0

stBCRC1:
	s.state = BZ_X_BCRC_1
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedBlockCRC = (s.storedBlockCRC << 8) | uint32(uc)

stBCRC2:
	s.state = BZ_X_BCRC_2
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedBlockCRC = (s.storedBlockCRC << 8) | uint32(uc)

stBCRC3:
	s.state = BZ_X_BCRC_3
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedBlockCRC = (s.storedBlockCRC << 8) | uint32(uc)

stBCRC4:
	s.state = BZ_X_BCRC_4
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedBlockCRC = (s.storedBlockCRC << 8) | uint32(uc)

stRandBit:
	s.state = BZ_X_RANDBIT
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	s.blockRandomised = tmpbits != 0

	s.origPtr = 0

stOrigPtr1:
	s.state = BZ_X_ORIGPTR_1
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.origPtr = (s.origPtr << 8) | int32(uc)

stOrigPtr2:
	s.state = BZ_X_ORIGPTR_2
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.origPtr = (s.origPtr << 8) | int32(uc)

stOrigPtr3:
	s.state = BZ_X_ORIGPTR_3
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.origPtr = (s.origPtr << 8) | int32(uc)

	if s.origPtr < 0 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	if s.origPtr > 10+100000*s.blockSize100k {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

	/*--- Receive the mapping table ---*/
	i = 0
stMapping1:
	s.state = BZ_X_MAPPING_1
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc == 1 {
		s.inUse16[i] = true
	} else {
		s.inUse16[i] = false
	}
	i++
	if i < 16 {
		goto stMapping1
	}

	for i = 0; i < 256; i++ {
		s.inUse[i] = false
	}

	i = 0
mapping2Outer:
	if i >= 16 {
		goto mapping2Done
	}
	if !s.inUse16[i] {
		goto mapping2NextI
	}
	j = 0
stMapping2:
	s.state = BZ_X_MAPPING_2
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc == 1 {
		s.inUse[i*16+j] = true
	}
	j++
	if j < 16 {
		goto stMapping2
	}

mapping2NextI:
	i++
	goto mapping2Outer

mapping2Done:
	makeMapsD(s)
	if s.nInUse == 0 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	alphaSize = s.nInUse + 2

	/*--- Now the selectors ---*/
stSelector1:
	s.state = BZ_X_SELECTOR_1
	tmpbits, ok = s.getBits(3)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	nGroups = tmpbits
	if nGroups < 2 || nGroups > BZ_N_GROUPS {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stSelector2:
	s.state = BZ_X_SELECTOR_2
	tmpbits, ok = s.getBits(15)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	nSelectors = tmpbits
	if nSelectors < 1 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

	i = 0
selector3Outer:
	if i >= nSelectors {
		goto selector3Done
	}
	j = 0
stSelector3:
	s.state = BZ_X_SELECTOR_3
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc == 0 {
		goto selector3EndWhile
	}
	j++
	if j >= nGroups {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	goto stSelector3

selector3EndWhile:
	if i < BZ_MAX_SELECTORS {
		s.selectorMtf[i] = byte(j)
	}
	i++
	goto selector3Outer

selector3Done:
	if nSelectors > BZ_MAX_SELECTORS {
		nSelectors = BZ_MAX_SELECTORS
	}

	/*--- Undo the MTF values for the selectors. ---*/
	for v = 0; v < byte(nGroups); v++ {
		pos[v] = v
	}

	for i = 0; i < nSelectors; i++ {
		v = s.selectorMtf[i]
		tmp = pos[v]
		for v > 0 {
			pos[v] = pos[v-1]
			v--
		}
		pos[0] = tmp
		s.selector[i] = tmp
	}

	/*--- Now the coding tables ---*/
	t = 0

codingTLoop:
	if t >= nGroups {
		goto codingDone
	}

stCoding1:
	s.state = BZ_X_CODING_1
	tmpbits, ok = s.getBits(5)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	curr = tmpbits

	i = 0
codingILoop:
	if i >= alphaSize {
		goto codingIDone
	}

codingWhile:
	if curr < 1 || curr > 20 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stCoding2:
	s.state = BZ_X_CODING_2
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc == 0 {
		goto codingBreak
	}

stCoding3:
	s.state = BZ_X_CODING_3
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc == 0 {
		curr++
	} else {
		curr--
	}
	goto codingWhile

codingBreak:
	s.len[t][i] = byte(curr)
	i++
	goto codingILoop

codingIDone:
	t++
	goto codingTLoop

codingDone:

	/*--- Create the Huffman decoding tables ---*/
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
		BZ2_hbCreateDecodeTables(
			s.limit[t][:],
			s.base[t][:],
			s.perm[t][:],
			s.len[t][:],
			minLen, maxLen, alphaSize,
		)
		s.minLens[t] = minLen
		s.maxLens[t] = maxLen
	}
	for t = 0; t < BZ_N_GROUPS; t++ {
		s.fastbuilt[t] = false
	}

	/*--- Now the MTF values ---*/

	EOB = s.nInUse + 1
	nblockMAX = 100000 * s.blockSize100k
	groupNo = -1
	groupPos = 0

	for i = 0; i <= 255; i++ {
		s.unzftab[i] = 0
	}

	/*-- MTF init --*/
	{
		var ii, jj, kk int32
		kk = MTFA_SIZE - 1
		for ii = 256/MTFL_SIZE - 1; ii >= 0; ii-- {
			for jj = MTFL_SIZE - 1; jj >= 0; jj-- {
				s.mtfa[kk] = byte(ii*MTFL_SIZE + jj)
				kk--
			}
			s.mtfbase[ii] = kk + 1
		}
	}
	/*-- end MTF init --*/

	nblock = 0

	/* GET_MTF_VAL(BZ_X_MTF_1, BZ_X_MTF_2, nextSym) */
	if groupPos == 0 {
		groupNo++
		if groupNo >= nSelectors {
			retVal = BZ_DATA_ERROR
			goto saveStateAndReturn
		}
		groupPos = BZ_G_SIZE
		gSel = int32(s.selector[groupNo])
		gMinlen = s.minLens[gSel]
		gLimit = s.limit[gSel][:]
		gPerm = s.perm[gSel][:]
		gBase = s.base[gSel][:]
		if !s.fastbuilt[gSel] {
			buildFastTab(s, gSel)
			s.fastbuilt[gSel] = true
		}
	}
	groupPos--

	zn = gMinlen

	/* orochi: fast table-driven decode; consumes exactly the bits of one
	   canonical Huffman code or nothing at all. Falls through to the
	   bit-by-bit path whenever the table cannot decide. */
	{
		fastidx, fastavail := s.fastBitWindow()
		if e := s.fasttab[gSel][fastidx]; e != 0 {
			ln := int32(e >> 9)
			if ln <= fastavail {
				s.consumeBits(ln)
				nextSym = int32(e & 511)
				goto mtf12FastDone
			}
		}
	}

stMTF1:
	s.state = BZ_X_MTF_1
	tmpbits, ok = s.getBits(zn)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	zvec = tmpbits

mtf12Loop:
	if zn > 20 { /* the longest code */
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	if zvec <= gLimit[zn] {
		goto mtf12Done
	}
	zn++

stMTF2:
	s.state = BZ_X_MTF_2
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	zj = tmpbits
	zvec = (zvec << 1) | zj
	goto mtf12Loop

mtf12Done:
	if zvec-gBase[zn] < 0 || zvec-gBase[zn] >= BZ_MAX_ALPHA_SIZE {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	nextSym = gPerm[zvec-gBase[zn]]
mtf12FastDone:

mtfMainLoop:
	if nextSym == EOB {
		goto mtfMainDone
	}

	if nextSym == BZ_RUNA || nextSym == BZ_RUNB {
		goto mtfRunStart
	}
	goto mtfSingleStart

mtfRunStart:
	es = -1
	N = 1

mtfRunLoop:
	/* Check that N doesn't get too big, so that es doesn't
	   go negative.  The maximum value that can be
	   RUNA/RUNB encoded is equal to the block size (post
	   the initial RLE), viz, 900k, so bounding N at 2
	   million should guard against overflow without
	   rejecting any legitimate inputs. */
	if N >= 2*1024*1024 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	if nextSym == BZ_RUNA {
		es = es + (0+1)*N
	} else if nextSym == BZ_RUNB {
		es = es + (1+1)*N
	}
	N = N * 2

	/* GET_MTF_VAL(BZ_X_MTF_3, BZ_X_MTF_4, nextSym) */
	if groupPos == 0 {
		groupNo++
		if groupNo >= nSelectors {
			retVal = BZ_DATA_ERROR
			goto saveStateAndReturn
		}
		groupPos = BZ_G_SIZE
		gSel = int32(s.selector[groupNo])
		gMinlen = s.minLens[gSel]
		gLimit = s.limit[gSel][:]
		gPerm = s.perm[gSel][:]
		gBase = s.base[gSel][:]
		if !s.fastbuilt[gSel] {
			buildFastTab(s, gSel)
			s.fastbuilt[gSel] = true
		}
	}
	groupPos--

	zn = gMinlen

	/* orochi: fast table-driven decode; consumes exactly the bits of one
	   canonical Huffman code or nothing at all. Falls through to the
	   bit-by-bit path whenever the table cannot decide. */
	{
		fastidx, fastavail := s.fastBitWindow()
		if e := s.fasttab[gSel][fastidx]; e != 0 {
			ln := int32(e >> 9)
			if ln <= fastavail {
				s.consumeBits(ln)
				nextSym = int32(e & 511)
				goto mtf34FastDone
			}
		}
	}

stMTF3:
	s.state = BZ_X_MTF_3
	tmpbits, ok = s.getBits(zn)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	zvec = tmpbits

mtf34Loop:
	if zn > 20 { /* the longest code */
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	if zvec <= gLimit[zn] {
		goto mtf34Done
	}
	zn++

stMTF4:
	s.state = BZ_X_MTF_4
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	zj = tmpbits
	zvec = (zvec << 1) | zj
	goto mtf34Loop

mtf34Done:
	if zvec-gBase[zn] < 0 || zvec-gBase[zn] >= BZ_MAX_ALPHA_SIZE {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	nextSym = gPerm[zvec-gBase[zn]]
mtf34FastDone:

	if nextSym == BZ_RUNA || nextSym == BZ_RUNB {
		goto mtfRunLoop
	}

	es++
	uc = s.seqToUnseq[s.mtfa[s.mtfbase[0]]]
	s.unzftab[uc] += es

	if s.smallDecompress {
		for es > 0 {
			if nblock >= nblockMAX {
				retVal = BZ_DATA_ERROR
				goto saveStateAndReturn
			}
			s.ll16[nblock] = uint16(uc)
			nblock++
			es--
		}
	} else {
		/* orochi: the run is written in one counted loop instead of per
		   element; the bytes written and the point at which corrupt
		   input errors out are exactly C's. */
		if es > 0 {
			if nblock+es > nblockMAX {
				/* write what fits, then error exactly as C */
				for nblock < nblockMAX {
					s.tt[nblock] = uint32(uc)
					nblock++
				}
				retVal = BZ_DATA_ERROR
				goto saveStateAndReturn
			}
			fill := s.tt[nblock : nblock+es]
			v := uint32(uc)
			for k := range fill {
				fill[k] = v
			}
			nblock += es
		}
	}

	goto mtfMainLoop

mtfSingleStart:
	if nblock >= nblockMAX {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

	/*-- uc = MTF ( nextSym-1 ) --*/
	{
		var ii, jj, kk, pp, lno, off int32
		var nn uint32
		nn = uint32(nextSym - 1)

		if nn < MTFL_SIZE {
			/* avoid general-case expense */
			pp = s.mtfbase[0]
			uc = s.mtfa[pp+int32(nn)]
			for nn > 3 {
				z := pp + int32(nn)
				s.mtfa[z] = s.mtfa[z-1]
				s.mtfa[z-1] = s.mtfa[z-2]
				s.mtfa[z-2] = s.mtfa[z-3]
				s.mtfa[z-3] = s.mtfa[z-4]
				nn -= 4
			}
			for nn > 0 {
				s.mtfa[pp+int32(nn)] = s.mtfa[pp+int32(nn)-1]
				nn--
			}
			s.mtfa[pp] = uc
		} else {
			/* general case */
			lno = int32(nn) / MTFL_SIZE
			off = int32(nn) % MTFL_SIZE
			pp = s.mtfbase[lno] + off
			uc = s.mtfa[pp]
			for pp > s.mtfbase[lno] {
				s.mtfa[pp] = s.mtfa[pp-1]
				pp--
			}
			s.mtfbase[lno]++
			for lno > 0 {
				s.mtfbase[lno]--
				s.mtfa[s.mtfbase[lno]] =
					s.mtfa[s.mtfbase[lno-1]+MTFL_SIZE-1]
				lno--
			}
			s.mtfbase[0]--
			s.mtfa[s.mtfbase[0]] = uc
			if s.mtfbase[0] == 0 {
				kk = MTFA_SIZE - 1
				for ii = 256/MTFL_SIZE - 1; ii >= 0; ii-- {
					for jj = MTFL_SIZE - 1; jj >= 0; jj-- {
						s.mtfa[kk] = s.mtfa[s.mtfbase[ii]+jj]
						kk--
					}
					s.mtfbase[ii] = kk + 1
				}
			}
		}
		_, _, _ = ii, jj, kk
	}
	/*-- end uc = MTF ( nextSym-1 ) --*/

	s.unzftab[s.seqToUnseq[uc]]++
	if s.smallDecompress {
		s.ll16[nblock] = uint16(s.seqToUnseq[uc])
	} else {
		s.tt[nblock] = uint32(s.seqToUnseq[uc])
	}
	nblock++

	/* GET_MTF_VAL(BZ_X_MTF_5, BZ_X_MTF_6, nextSym) */
	if groupPos == 0 {
		groupNo++
		if groupNo >= nSelectors {
			retVal = BZ_DATA_ERROR
			goto saveStateAndReturn
		}
		groupPos = BZ_G_SIZE
		gSel = int32(s.selector[groupNo])
		gMinlen = s.minLens[gSel]
		gLimit = s.limit[gSel][:]
		gPerm = s.perm[gSel][:]
		gBase = s.base[gSel][:]
		if !s.fastbuilt[gSel] {
			buildFastTab(s, gSel)
			s.fastbuilt[gSel] = true
		}
	}
	groupPos--

	zn = gMinlen

	/* orochi: fast table-driven decode; consumes exactly the bits of one
	   canonical Huffman code or nothing at all. Falls through to the
	   bit-by-bit path whenever the table cannot decide. */
	{
		fastidx, fastavail := s.fastBitWindow()
		if e := s.fasttab[gSel][fastidx]; e != 0 {
			ln := int32(e >> 9)
			if ln <= fastavail {
				s.consumeBits(ln)
				nextSym = int32(e & 511)
				goto mtf56FastDone
			}
		}
	}

stMTF5:
	s.state = BZ_X_MTF_5
	tmpbits, ok = s.getBits(zn)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	zvec = tmpbits

mtf56Loop:
	if zn > 20 { /* the longest code */
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	if zvec <= gLimit[zn] {
		goto mtf56Done
	}
	zn++

stMTF6:
	s.state = BZ_X_MTF_6
	tmpbits, ok = s.getBits(1)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	zj = tmpbits
	zvec = (zvec << 1) | zj
	goto mtf56Loop

mtf56Done:
	if zvec-gBase[zn] < 0 || zvec-gBase[zn] >= BZ_MAX_ALPHA_SIZE {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}
	nextSym = gPerm[zvec-gBase[zn]]
mtf56FastDone:
	goto mtfMainLoop

mtfMainDone:

	/* Now we know what nblock is, we can do a better sanity
	   check on s->origPtr.
	*/
	if s.origPtr < 0 || s.origPtr >= nblock {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

	/*-- Set up cftab to facilitate generation of T^(-1) --*/
	/* Check: unzftab entries in range. */
	for i = 0; i <= 255; i++ {
		if s.unzftab[i] < 0 || s.unzftab[i] > nblock {
			retVal = BZ_DATA_ERROR
			goto saveStateAndReturn
		}
	}
	/* Actually generate cftab. */
	s.cftab[0] = 0
	for i = 1; i <= 256; i++ {
		s.cftab[i] = s.unzftab[i-1]
	}
	for i = 1; i <= 256; i++ {
		s.cftab[i] += s.cftab[i-1]
	}
	/* Check: cftab entries in range. */
	for i = 0; i <= 256; i++ {
		if s.cftab[i] < 0 || s.cftab[i] > nblock {
			/* s->cftab[i] can legitimately be == nblock */
			retVal = BZ_DATA_ERROR
			goto saveStateAndReturn
		}
	}
	/* Check: cftab entries non-descending. */
	for i = 1; i <= 256; i++ {
		if s.cftab[i-1] > s.cftab[i] {
			retVal = BZ_DATA_ERROR
			goto saveStateAndReturn
		}
	}

	s.stateOutLen = 0
	s.stateOutCh = 0
	bzInitialiseCRC(&s.calculatedBlockCRC)
	s.state = BZ_X_OUTPUT

	if s.smallDecompress {

		/*-- Make a copy of cftab, used in generation of T --*/
		for i = 0; i <= 256; i++ {
			s.cftabCopy[i] = s.cftab[i]
		}

		/*-- compute the T vector --*/
		for i = 0; i < nblock; i++ {
			uc = byte(s.ll16[i])
			setLL(s, i, s.cftabCopy[uc])
			s.cftabCopy[uc]++
		}

		/*-- Compute T^(-1) by pointer reversal on T --*/
		i = s.origPtr
		j = int32(getLL(s, i))
		for {
			tmp32 := int32(getLL(s, j))
			setLL(s, j, i)
			i = j
			j = tmp32
			if i == s.origPtr {
				break
			}
		}

		s.tPos = uint32(s.origPtr)
		s.nblockUsed = 0
		if s.blockRandomised {
			bzRandInitMask(s)
			if !bzGetSmall(s, &s.k0) {
				retVal = BZ_DATA_ERROR
				goto saveStateAndReturn
			}
			s.nblockUsed++
			bzRandUpdMaskD(s)
			s.k0 ^= bzRandMaskD(s)
		} else {
			if !bzGetSmall(s, &s.k0) {
				retVal = BZ_DATA_ERROR
				goto saveStateAndReturn
			}
			s.nblockUsed++
		}

	} else {

		/*-- compute the T^(-1) vector --*/
		/* orochi: keep the counting cursors and the T vector in local
		   storage through the pass (orochi); the values written are
		   exactly C's, and s.cftab is restored before the block can
		   suspend. */
		tt := s.tt
		cftab := s.cftab
		for ii, x := range tt[:int(nblock)] {
			uc = byte(x)
			pos := cftab[uc]
			tt[pos] |= uint32(ii) << 8
			cftab[uc] = pos + 1
		}
		s.cftab = cftab

		s.tPos = s.tt[s.origPtr] >> 8
		s.nblockUsed = 0
		if s.blockRandomised {
			bzRandInitMask(s)
			if !bzGetFast(s, &s.k0) {
				retVal = BZ_DATA_ERROR
				goto saveStateAndReturn
			}
			s.nblockUsed++
			bzRandUpdMaskD(s)
			s.k0 ^= bzRandMaskD(s)
		} else {
			if !bzGetFast(s, &s.k0) {
				retVal = BZ_DATA_ERROR
				goto saveStateAndReturn
			}
			s.nblockUsed++
		}
	}

	retVal = BZ_OK
	goto saveStateAndReturn

endhdr2:

stEndHdr2:
	s.state = BZ_X_ENDHDR_2
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x72 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stEndHdr3:
	s.state = BZ_X_ENDHDR_3
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x45 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stEndHdr4:
	s.state = BZ_X_ENDHDR_4
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x38 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stEndHdr5:
	s.state = BZ_X_ENDHDR_5
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x50 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

stEndHdr6:
	s.state = BZ_X_ENDHDR_6
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	if uc != 0x90 {
		retVal = BZ_DATA_ERROR
		goto saveStateAndReturn
	}

	s.storedCombinedCRC = 0

stCCRC1:
	s.state = BZ_X_CCRC_1
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedCombinedCRC = (s.storedCombinedCRC << 8) | uint32(uc)

stCCRC2:
	s.state = BZ_X_CCRC_2
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedCombinedCRC = (s.storedCombinedCRC << 8) | uint32(uc)

stCCRC3:
	s.state = BZ_X_CCRC_3
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedCombinedCRC = (s.storedCombinedCRC << 8) | uint32(uc)

stCCRC4:
	s.state = BZ_X_CCRC_4
	tmpbits, ok = s.getBits(8)
	if !ok {
		retVal = BZ_OK
		goto saveStateAndReturn
	}
	uc = byte(tmpbits)
	s.storedCombinedCRC = (s.storedCombinedCRC << 8) | uint32(uc)

	s.state = BZ_X_IDLE
	retVal = BZ_STREAM_END
	goto saveStateAndReturn

saveStateAndReturn:

	s.saveI = i
	s.saveJ = j
	s.saveT = t
	s.saveAlphaSize = alphaSize
	s.saveNGroups = nGroups
	s.saveNSelectors = nSelectors
	s.saveEOB = EOB
	s.saveGroupNo = groupNo
	s.saveGroupPos = groupPos
	s.saveNextSym = nextSym
	s.saveNblockMAX = nblockMAX
	s.saveNblock = nblock
	s.saveEs = es
	s.saveN = N
	s.saveCurr = curr
	s.saveZt = zt
	s.saveZn = zn
	s.saveZvec = zvec
	s.saveZj = zj
	s.saveGSel = gSel
	s.saveGMinlen = gMinlen
	s.saveGLimit = gLimit
	s.saveGBase = gBase
	s.saveGPerm = gPerm

	return retVal
}
