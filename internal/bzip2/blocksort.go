// Translates blocksort.c of bzip2 1.0.8.

// The notice of blocksort.c of bzip2 1.0.8:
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

/*--- Fallback O(N log(N)^2) sorting algorithm, for repetitive blocks ---*/

func fallbackSimpleSort(fmap, eclass []uint32, lo, hi int32) {
	var i, j, tmp int32
	var ecTmp uint32

	if lo == hi {
		return
	}

	if hi-lo > 3 {
		for i = hi - 4; i >= lo; i-- {
			tmp = int32(fmap[i])
			ecTmp = eclass[tmp]
			for j = i + 4; j <= hi && ecTmp > eclass[fmap[j]]; j += 4 {
				fmap[j-4] = fmap[j]
			}
			fmap[j-4] = uint32(tmp)
		}
	}

	for i = hi - 1; i >= lo; i-- {
		tmp = int32(fmap[i])
		ecTmp = eclass[tmp]
		for j = i + 1; j <= hi && ecTmp > eclass[fmap[j]]; j++ {
			fmap[j-1] = fmap[j]
		}
		fmap[j-1] = uint32(tmp)
	}
}

func fvswap(fmap []uint32, zzp1, zzp2, zzn int32) {
	yyp1 := zzp1
	yyp2 := zzp2
	yyn := zzn
	for yyn > 0 {
		fmap[yyp1], fmap[yyp2] = fmap[yyp2], fmap[yyp1]
		yyp1++
		yyp2++
		yyn--
	}
}

func fmin(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

const FALLBACK_QSORT_SMALL_THRESH = 10
const FALLBACK_QSORT_STACK_SIZE = 100

func fallbackQSort3(fmap, eclass []uint32, loSt, hiSt int32) {
	var unLo, unHi, ltLo, gtHi, n, m int32
	var sp, lo, hi int32
	var med, r, r3 uint32
	var stackLo [FALLBACK_QSORT_STACK_SIZE]int32
	var stackHi [FALLBACK_QSORT_STACK_SIZE]int32

	fpush := func(lz, hz int32) {
		stackLo[sp] = lz
		stackHi[sp] = hz
		sp++
	}
	fpop := func(lz, hz *int32) {
		sp--
		*lz = stackLo[sp]
		*hz = stackHi[sp]
	}

	r = 0
	sp = 0
	fpush(loSt, hiSt)

	for sp > 0 {
		assertH(sp < FALLBACK_QSORT_STACK_SIZE-1, 1004)

		fpop(&lo, &hi)
		if hi-lo < FALLBACK_QSORT_SMALL_THRESH {
			fallbackSimpleSort(fmap, eclass, lo, hi)
			continue
		}

		/* Random partitioning. */
		r = ((r * 7621) + 1) % 32768
		r3 = r % 3
		if r3 == 0 {
			med = eclass[fmap[lo]]
		} else if r3 == 1 {
			med = eclass[fmap[(lo+hi)>>1]]
		} else {
			med = eclass[fmap[hi]]
		}

		unLo, ltLo = lo, lo
		unHi, gtHi = hi, hi

		for {
			for {
				if unLo > unHi {
					break
				}
				n = int32(eclass[fmap[unLo]]) - int32(med)
				if n == 0 {
					fmap[unLo], fmap[ltLo] = fmap[ltLo], fmap[unLo]
					ltLo++
					unLo++
					continue
				}
				if n > 0 {
					break
				}
				unLo++
			}
			for {
				if unLo > unHi {
					break
				}
				n = int32(eclass[fmap[unHi]]) - int32(med)
				if n == 0 {
					fmap[unHi], fmap[gtHi] = fmap[gtHi], fmap[unHi]
					gtHi--
					unHi--
					continue
				}
				if n < 0 {
					break
				}
				unHi--
			}
			if unLo > unHi {
				break
			}
			fmap[unLo], fmap[unHi] = fmap[unHi], fmap[unLo]
			unLo++
			unHi--
		}

		if gtHi < ltLo {
			continue
		}

		n = fmin(ltLo-lo, unLo-ltLo)
		fvswap(fmap, lo, unLo-n, n)
		m = fmin(hi-gtHi, gtHi-unHi)
		fvswap(fmap, unLo, hi-m+1, m)

		n = lo + unLo - ltLo - 1
		m = hi - (gtHi - unHi) + 1

		if n-lo > hi-m {
			fpush(lo, n)
			fpush(m, hi)
		} else {
			fpush(m, hi)
			fpush(lo, n)
		}
	}
}

/*
Pre:

	  nblock > 0
	  eclass exists for [0 .. nblock-1]
	  ((UChar*)eclass) [0 .. nblock-1] holds block
	  ptr exists for [0 .. nblock-1]

	Post:
	  ((UChar*)eclass) [0 .. nblock-1] holds block
	  All other areas of eclass destroyed
	  fmap [0 .. nblock-1] holds sorted order
	  bhtab [ 0 .. 2+(nblock/32) ] destroyed
*/
func fallbackSort(fmap, eclass, bhtab []uint32, nblock, verb int32) {
	var ftab [257]int32
	var ftabCopy [256]int32
	var H, i, j, k, l, r, cc, cc1 int32
	var nNotDone int32
	var nBhtab int32
	eclass8 := uint32Bytes(eclass)

	setBH := func(zz int32) { bhtab[zz>>5] |= uint32(1) << (zz & 31) }
	clearBH := func(zz int32) { bhtab[zz>>5] &^= uint32(1) << (zz & 31) }
	issetBH := func(zz int32) bool { return bhtab[zz>>5]&(uint32(1)<<(zz&31)) != 0 }
	wordBH := func(zz int32) uint32 { return bhtab[zz>>5] }
	unalignedBH := func(zz int32) bool { return zz&0x01f != 0 }

	/* Initial 1-char radix sort to generate initial fmap and initial BH bits. */
	for i = 0; i < 257; i++ {
		ftab[i] = 0
	}
	for i = 0; i < nblock; i++ {
		ftab[eclass8[i]]++
	}
	for i = 0; i < 256; i++ {
		ftabCopy[i] = ftab[i]
	}
	for i = 1; i < 257; i++ {
		ftab[i] += ftab[i-1]
	}

	for i = 0; i < nblock; i++ {
		j = int32(eclass8[i])
		k = ftab[j] - 1
		ftab[j] = k
		fmap[k] = uint32(i)
	}

	nBhtab = 2 + (nblock / 32)
	for i = 0; i < nBhtab; i++ {
		bhtab[i] = 0
	}
	for i = 0; i < 256; i++ {
		setBH(ftab[i])
	}

	/* Set sentinel bits for block-end detection. */
	for i = 0; i < 32; i++ {
		setBH(nblock + 2*i)
		clearBH(nblock + 2*i + 1)
	}

	/* The log(N) loop. */
	H = 1
	for {
		j = 0
		for i = 0; i < nblock; i++ {
			if issetBH(i) {
				j = i
			}
			k = int32(fmap[i]) - H
			if k < 0 {
				k += nblock
			}
			eclass[k] = uint32(j)
		}

		nNotDone = 0
		r = -1
		for {
			/* Find the next non-singleton bucket. */
			k = r + 1
			for issetBH(k) && unalignedBH(k) {
				k++
			}
			if issetBH(k) {
				for wordBH(k) == 0xffffffff {
					k += 32
				}
				for issetBH(k) {
					k++
				}
			}
			l = k - 1
			if l >= nblock {
				break
			}
			for !issetBH(k) && unalignedBH(k) {
				k++
			}
			if !issetBH(k) {
				for wordBH(k) == 0x00000000 {
					k += 32
				}
				for !issetBH(k) {
					k++
				}
			}
			r = k - 1
			if r >= nblock {
				break
			}

			/* Now [l, r] bracket the current bucket. */
			if r > l {
				nNotDone += r - l + 1
				fallbackQSort3(fmap, eclass, l, r)

				/* Scan bucket and generate header bits. */
				cc = -1
				for i = l; i <= r; i++ {
					cc1 = int32(eclass[fmap[i]])
					if cc != cc1 {
						setBH(i)
						cc = cc1
					}
				}
			}
		}

		H *= 2
		if H > nblock || nNotDone == 0 {
			break
		}
	}

	/* Reconstruct the original block in eclass8 [0 .. nblock-1]. */
	j = 0
	for i = 0; i < nblock; i++ {
		for ftabCopy[j] == 0 {
			j++
		}
		ftabCopy[j]--
		eclass8[fmap[i]] = byte(j)
	}
	assertH(j < 256, 1005)
}

/*--- The main, O(N^2 log(N)) sorting algorithm ---*/

func mainGtU(i1, i2 uint32, block []byte, quadrant []uint16, nblock uint32, budget *int32) bool {
	var k int32
	var c1, c2 byte
	var s1, s2 uint16

	/* 1 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 2 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 3 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 4 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 5 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 6 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 7 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 8 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 9 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 10 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 11 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++
	/* 12 */
	c1 = block[i1]
	c2 = block[i2]
	if c1 != c2 {
		return c1 > c2
	}
	i1++
	i2++

	k = int32(nblock) + 8

	for {
		/* 1 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++
		/* 2 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++
		/* 3 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++
		/* 4 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++
		/* 5 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++
		/* 6 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++
		/* 7 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++
		/* 8 */
		c1 = block[i1]
		c2 = block[i2]
		if c1 != c2 {
			return c1 > c2
		}
		s1 = quadrant[i1]
		s2 = quadrant[i2]
		if s1 != s2 {
			return s1 > s2
		}
		i1++
		i2++

		if i1 >= nblock {
			i1 -= nblock
		}
		if i2 >= nblock {
			i2 -= nblock
		}

		k -= 8
		*budget--
		if k < 0 {
			break
		}
	}

	return false
}

/* Knuth's increments. */
var incs = [14]int32{1, 4, 13, 40, 121, 364, 1093, 3280,
	9841, 29524, 88573, 265720,
	797161, 2391484}

func mainSimpleSort(ptr []uint32, block []byte, quadrant []uint16, nblock int32, lo, hi, d int32, budget *int32) {
	var i, j, h, bigN, hp int32
	var v uint32

	bigN = hi - lo + 1
	if bigN < 2 {
		return
	}

	hp = 0
	for incs[hp] < bigN {
		hp++
	}
	hp--

	for ; hp >= 0; hp-- {
		h = incs[hp]

		i = lo + h
		for {
			/* copy 1 */
			if i > hi {
				break
			}
			v = ptr[i]
			j = i
			for mainGtU(ptr[j-h]+uint32(d), v+uint32(d), block, quadrant, uint32(nblock), budget) {
				ptr[j] = ptr[j-h]
				j = j - h
				if j <= lo+h-1 {
					break
				}
			}
			ptr[j] = v
			i++

			/* copy 2 */
			if i > hi {
				break
			}
			v = ptr[i]
			j = i
			for mainGtU(ptr[j-h]+uint32(d), v+uint32(d), block, quadrant, uint32(nblock), budget) {
				ptr[j] = ptr[j-h]
				j = j - h
				if j <= lo+h-1 {
					break
				}
			}
			ptr[j] = v
			i++

			/* copy 3 */
			if i > hi {
				break
			}
			v = ptr[i]
			j = i
			for mainGtU(ptr[j-h]+uint32(d), v+uint32(d), block, quadrant, uint32(nblock), budget) {
				ptr[j] = ptr[j-h]
				j = j - h
				if j <= lo+h-1 {
					break
				}
			}
			ptr[j] = v
			i++

			if *budget < 0 {
				return
			}
		}
	}
}

func mvswap(ptr []uint32, zzp1, zzp2, zzn int32) {
	yyp1 := zzp1
	yyp2 := zzp2
	yyn := zzn
	for yyn > 0 {
		ptr[yyp1], ptr[yyp2] = ptr[yyp2], ptr[yyp1]
		yyp1++
		yyp2++
		yyn--
	}
}

func mmed3(a, b, c byte) byte {
	var t byte
	if a > b {
		t = a
		a = b
		b = t
	}
	if b > c {
		b = c
		if a > b {
			b = a
		}
	}
	return b
}

func mmin(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

const MAIN_QSORT_SMALL_THRESH = 20
const MAIN_QSORT_DEPTH_THRESH = BZ_N_RADIX + BZ_N_QSORT
const MAIN_QSORT_STACK_SIZE = 100

func mainQSort3(ptr []uint32, block []byte, quadrant []uint16, nblock int32, loSt, hiSt, dSt int32, budget *int32) {
	var unLo, unHi, ltLo, gtHi, n, m int32
	var med int32
	var sp, lo, hi, d int32

	var stackLo [MAIN_QSORT_STACK_SIZE]int32
	var stackHi [MAIN_QSORT_STACK_SIZE]int32
	var stackD [MAIN_QSORT_STACK_SIZE]int32

	var nextLo [3]int32
	var nextHi [3]int32
	var nextD [3]int32

	mpush := func(lz, hz, dz int32) {
		stackLo[sp] = lz
		stackHi[sp] = hz
		stackD[sp] = dz
		sp++
	}
	mpop := func(lz, hz, dz *int32) {
		sp--
		*lz = stackLo[sp]
		*hz = stackHi[sp]
		*dz = stackD[sp]
	}
	mnextsize := func(az int32) int32 { return nextHi[az] - nextLo[az] }
	mnextswap := func(az, bz int32) {
		nextLo[az], nextLo[bz] = nextLo[bz], nextLo[az]
		nextHi[az], nextHi[bz] = nextHi[bz], nextHi[az]
		nextD[az], nextD[bz] = nextD[bz], nextD[az]
	}

	sp = 0
	mpush(loSt, hiSt, dSt)

	for sp > 0 {
		assertH(sp < MAIN_QSORT_STACK_SIZE-2, 1001)

		mpop(&lo, &hi, &d)
		if hi-lo < MAIN_QSORT_SMALL_THRESH || d > MAIN_QSORT_DEPTH_THRESH {
			mainSimpleSort(ptr, block, quadrant, nblock, lo, hi, d, budget)
			if *budget < 0 {
				return
			}
			continue
		}

		med = int32(mmed3(block[ptr[lo]+uint32(d)],
			block[ptr[hi]+uint32(d)],
			block[ptr[(lo+hi)>>1]+uint32(d)]))

		unLo, ltLo = lo, lo
		unHi, gtHi = hi, hi

		for {
			for {
				if unLo > unHi {
					break
				}
				n = int32(block[ptr[unLo]+uint32(d)]) - med
				if n == 0 {
					ptr[unLo], ptr[ltLo] = ptr[ltLo], ptr[unLo]
					ltLo++
					unLo++
					continue
				}
				if n > 0 {
					break
				}
				unLo++
			}
			for {
				if unLo > unHi {
					break
				}
				n = int32(block[ptr[unHi]+uint32(d)]) - med
				if n == 0 {
					ptr[unHi], ptr[gtHi] = ptr[gtHi], ptr[unHi]
					gtHi--
					unHi--
					continue
				}
				if n < 0 {
					break
				}
				unHi--
			}
			if unLo > unHi {
				break
			}
			ptr[unLo], ptr[unHi] = ptr[unHi], ptr[unLo]
			unLo++
			unHi--
		}

		if gtHi < ltLo {
			mpush(lo, hi, d+1)
			continue
		}

		n = mmin(ltLo-lo, unLo-ltLo)
		mvswap(ptr, lo, unLo-n, n)
		m = mmin(hi-gtHi, gtHi-unHi)
		mvswap(ptr, unLo, hi-m+1, m)

		n = lo + unLo - ltLo - 1
		m = hi - (gtHi - unHi) + 1

		nextLo[0] = lo
		nextHi[0] = n
		nextD[0] = d
		nextLo[1] = m
		nextHi[1] = hi
		nextD[1] = d
		nextLo[2] = n + 1
		nextHi[2] = m - 1
		nextD[2] = d + 1

		if mnextsize(0) < mnextsize(1) {
			mnextswap(0, 1)
		}
		if mnextsize(1) < mnextsize(2) {
			mnextswap(1, 2)
		}
		if mnextsize(0) < mnextsize(1) {
			mnextswap(0, 1)
		}

		mpush(nextLo[0], nextHi[0], nextD[0])
		mpush(nextLo[1], nextHi[1], nextD[1])
		mpush(nextLo[2], nextHi[2], nextD[2])
	}
}

const SETMASK = 1 << 21
const CLEARMASK = ^uint32(SETMASK)

func bigFreq(ftab []uint32, b int32) uint32 {
	return ftab[(b+1)<<8] - ftab[b<<8]
}

/*
Pre:

	  nblock > N_OVERSHOOT
	  block32 exists for [0 .. nblock-1 +N_OVERSHOOT]
	  ((UChar*)block32) [0 .. nblock-1] holds block
	  ptr exists for [0 .. nblock-1]

	Post:
	  ((UChar*)block32) [0 .. nblock-1] holds block
	  All other areas of block32 destroyed
	  ftab [0 .. 65536 ] destroyed
	  ptr [0 .. nblock-1] holds sorted order
	  if (*budget < 0), sorting was abandoned
*/
func mainSort(ptr []uint32, block []byte, quadrant []uint16, ftab []uint32, nblock, verb int32, budget *int32) {
	var i, j, k, ss, sb int32
	var runningOrder [256]int32
	var bigDone [256]bool
	var copyStart [256]int32
	var copyEnd [256]int32
	var c1 byte
	var numQSorted int32
	var s uint16

	/* Set up the 2-byte frequency table. */
	for i = 65536; i >= 0; i-- {
		ftab[i] = 0
	}

	j = int32(block[0]) << 8
	i = nblock - 1
	for ; i >= 3; i -= 4 {
		quadrant[i] = 0
		j = (j >> 8) | (int32(block[i]) << 8)
		ftab[j]++
		quadrant[i-1] = 0
		j = (j >> 8) | (int32(block[i-1]) << 8)
		ftab[j]++
		quadrant[i-2] = 0
		j = (j >> 8) | (int32(block[i-2]) << 8)
		ftab[j]++
		quadrant[i-3] = 0
		j = (j >> 8) | (int32(block[i-3]) << 8)
		ftab[j]++
	}
	for ; i >= 0; i-- {
		quadrant[i] = 0
		j = (j >> 8) | (int32(block[i]) << 8)
		ftab[j]++
	}

	/* (emphasises close relationship of block & quadrant) */
	for i = 0; i < BZ_N_OVERSHOOT; i++ {
		block[nblock+i] = block[i]
		quadrant[nblock+i] = 0
	}

	/* Complete the initial radix sort. */
	for i = 1; i <= 65536; i++ {
		ftab[i] += ftab[i-1]
	}

	s = uint16(block[0]) << 8
	i = nblock - 1
	for ; i >= 3; i -= 4 {
		s = (s >> 8) | (uint16(block[i]) << 8)
		j = int32(ftab[s]) - 1
		ftab[s] = uint32(j)
		ptr[j] = uint32(i)
		s = (s >> 8) | (uint16(block[i-1]) << 8)
		j = int32(ftab[s]) - 1
		ftab[s] = uint32(j)
		ptr[j] = uint32(i - 1)
		s = (s >> 8) | (uint16(block[i-2]) << 8)
		j = int32(ftab[s]) - 1
		ftab[s] = uint32(j)
		ptr[j] = uint32(i - 2)
		s = (s >> 8) | (uint16(block[i-3]) << 8)
		j = int32(ftab[s]) - 1
		ftab[s] = uint32(j)
		ptr[j] = uint32(i - 3)
	}
	for ; i >= 0; i-- {
		s = (s >> 8) | (uint16(block[i]) << 8)
		j = int32(ftab[s]) - 1
		ftab[s] = uint32(j)
		ptr[j] = uint32(i)
	}

	/* Calculate the running order, from smallest to largest big bucket. */
	for i = 0; i <= 255; i++ {
		bigDone[i] = false
		runningOrder[i] = i
	}

	{
		var vv int32
		h := int32(1)
		for h = 3*h + 1; h <= 256; h = 3*h + 1 {
		}
		for {
			h = h / 3
			for i = h; i <= 255; i++ {
				vv = runningOrder[i]
				j = i
				for bigFreq(ftab, runningOrder[j-h]) > bigFreq(ftab, vv) {
					runningOrder[j] = runningOrder[j-h]
					j = j - h
					if j <= h-1 {
						goto zero
					}
				}
			zero:
				runningOrder[j] = vv
			}
			if h == 1 {
				break
			}
		}
	}

	/* The main sorting loop. */
	numQSorted = 0

	for i = 0; i <= 255; i++ {
		/* Process big buckets, starting with the least full. */
		ss = runningOrder[i]

		/* Step 1: complete the big bucket [ss]. */
		for j = 0; j <= 255; j++ {
			if j != ss {
				sb = (ss << 8) + j
				if ftab[sb]&SETMASK == 0 {
					lo := int32(ftab[sb] & CLEARMASK)
					hi := int32(ftab[sb+1]&CLEARMASK) - 1
					if hi > lo {
						mainQSort3(ptr, block, quadrant, nblock,
							lo, hi, BZ_N_RADIX, budget)
						numQSorted += hi - lo + 1
						if *budget < 0 {
							return
						}
					}
				}
				ftab[sb] |= SETMASK
			}
		}

		assertH(!bigDone[ss], 1006)

		/* Step 2: scan this big bucket [ss]. */
		{
			for j = 0; j <= 255; j++ {
				copyStart[j] = int32(ftab[(j<<8)+ss] & CLEARMASK)
				copyEnd[j] = int32(ftab[(j<<8)+ss+1]&CLEARMASK) - 1
			}
			for j = int32(ftab[ss<<8] & CLEARMASK); j < copyStart[ss]; j++ {
				k = int32(ptr[j]) - 1
				if k < 0 {
					k += nblock
				}
				c1 = block[k]
				if !bigDone[c1] {
					ptr[copyStart[c1]] = uint32(k)
					copyStart[c1]++
				}
			}
			for j = int32(ftab[(ss+1)<<8]&CLEARMASK) - 1; j > copyEnd[ss]; j-- {
				k = int32(ptr[j]) - 1
				if k < 0 {
					k += nblock
				}
				c1 = block[k]
				if !bigDone[c1] {
					ptr[copyEnd[c1]] = uint32(k)
					copyEnd[c1]--
				}
			}
		}

		assertH((copyStart[ss]-1 == copyEnd[ss]) ||
			(copyStart[ss] == 0 && copyEnd[ss] == nblock-1), 1007)

		for j = 0; j <= 255; j++ {
			ftab[(j<<8)+ss] |= SETMASK
		}

		/* Step 3: the [ss] big bucket is now done. */
		bigDone[ss] = true

		if i < 255 {
			bbStart := int32(ftab[ss<<8] & CLEARMASK)
			bbSize := int32(ftab[(ss+1)<<8]&CLEARMASK) - bbStart
			shifts := int32(0)

			for (bbSize >> shifts) > 65534 {
				shifts++
			}

			for j = bbSize - 1; j >= 0; j-- {
				a2update := ptr[bbStart+j]
				qVal := uint16(j >> shifts)
				quadrant[a2update] = qVal
				if a2update < BZ_N_OVERSHOOT {
					quadrant[a2update+uint32(nblock)] = qVal
				}
			}
			assertH(((bbSize-1)>>shifts) <= 65535, 1002)
		}
	}
}

/*
Pre:

	  nblock > 0
	  arr2 exists for [0 .. nblock-1 +N_OVERSHOOT]
	  ((UChar*)arr2)  [0 .. nblock-1] holds block
	  arr1 exists for [0 .. nblock-1]

	Post:
	  ((UChar*)arr2) [0 .. nblock-1] holds block
	  All other areas of block destroyed
	  ftab [ 0 .. 65536 ] destroyed
	  arr1 [0 .. nblock-1] holds sorted order
*/
func BZ2_blockSort(s *EState) {
	ptr := s.ptr
	block := s.block
	ftab := s.ftab
	nblock := s.nblock
	verb := s.verbosity
	wfact := s.workFactor
	var quadrant []uint16
	var budget int32
	var budgetInit int32
	var i int32

	if nblock < 10000 {
		fallbackSort(s.arr1, s.arr2, ftab, nblock, verb)
	} else {
		/* Calculate the location for quadrant, with the alignment of C. */
		i = nblock + BZ_N_OVERSHOOT
		if i&1 != 0 {
			i++
		}
		quadrant = uint16sAtBytes(block, int(i), int(nblock)+BZ_N_OVERSHOOT)

		if wfact < 1 {
			wfact = 1
		}
		if wfact > 100 {
			wfact = 100
		}
		budgetInit = nblock * ((wfact - 1) / 3)
		budget = budgetInit

		mainSort(ptr, block, quadrant, ftab, nblock, verb, &budget)
		if budget < 0 {
			fallbackSort(s.arr1, s.arr2, ftab, nblock, verb)
		}
	}

	s.origPtr = -1
	for i = 0; i < s.nblock; i++ {
		if ptr[i] == 0 {
			s.origPtr = i
			break
		}
	}

	assertH(s.origPtr != -1, 1003)
}
