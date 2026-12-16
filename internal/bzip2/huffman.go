// Translates huffman.c of bzip2 1.0.8.

// The notice of huffman.c of bzip2 1.0.8:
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

func weightOf(zz0 int32) int32 { return int32(uint32(zz0) & 0xffffff00) }
func depthOf(zz1 int32) int32  { return zz1 & 0x000000ff }
func mymax(zz2, zz3 int32) int32 {
	if zz2 > zz3 {
		return zz2
	}
	return zz3
}
func addWeights(zw1, zw2 int32) int32 {
	return (weightOf(zw1) + weightOf(zw2)) |
		(1 + mymax(depthOf(zw1), depthOf(zw2)))
}

func BZ2_hbMakeCodeLengths(len_ []byte, freq []int32, alphaSize, maxLen int32) {
	/* Nodes and heap entries run from 1. Entry 0 of both is a sentinel. */
	var nNodes, nHeap, n1, n2, i, j, k int32
	var tooLong bool

	var heap [BZ_MAX_ALPHA_SIZE + 2]int32
	var weight [BZ_MAX_ALPHA_SIZE * 2]int32
	var parent [BZ_MAX_ALPHA_SIZE * 2]int32

	upheap := func(z int32) {
		zz := z
		tmp := heap[zz]
		for weight[tmp] < weight[heap[zz>>1]] {
			heap[zz] = heap[zz>>1]
			zz >>= 1
		}
		heap[zz] = tmp
	}
	downheap := func(z int32) {
		zz := z
		tmp := heap[zz]
		for {
			yy := zz << 1
			if yy > nHeap {
				break
			}
			if yy < nHeap && weight[heap[yy+1]] < weight[heap[yy]] {
				yy++
			}
			if weight[tmp] < weight[heap[yy]] {
				break
			}
			heap[zz] = heap[yy]
			zz = yy
		}
		heap[zz] = tmp
	}

	for i = 0; i < alphaSize; i++ {
		f := freq[i]
		if f == 0 {
			f = 1
		}
		weight[i+1] = f << 8
	}

	for {
		nNodes = alphaSize
		nHeap = 0

		heap[0] = 0
		weight[0] = 0
		parent[0] = -2

		for i = 1; i <= alphaSize; i++ {
			parent[i] = -1
			nHeap++
			heap[nHeap] = i
			upheap(nHeap)
		}

		assertH(nHeap < (BZ_MAX_ALPHA_SIZE+2), 2001)

		for nHeap > 1 {
			n1 = heap[1]
			heap[1] = heap[nHeap]
			nHeap--
			downheap(1)
			n2 = heap[1]
			heap[1] = heap[nHeap]
			nHeap--
			downheap(1)
			nNodes++
			parent[n1] = nNodes
			parent[n2] = nNodes
			weight[nNodes] = addWeights(weight[n1], weight[n2])
			parent[nNodes] = -1
			nHeap++
			heap[nHeap] = nNodes
			upheap(nHeap)
		}

		assertH(nNodes < (BZ_MAX_ALPHA_SIZE*2), 2002)

		tooLong = false
		for i = 1; i <= alphaSize; i++ {
			j = 0
			k = i
			for parent[k] >= 0 {
				k = parent[k]
				j++
			}
			len_[i-1] = byte(j)
			if j > maxLen {
				tooLong = true
			}
		}

		if !tooLong {
			break
		}

		for i = 1; i <= alphaSize; i++ {
			j = weight[i] >> 8
			j = 1 + (j / 2)
			weight[i] = j << 8
		}
	}
}

func BZ2_hbAssignCodes(code []int32, length []byte, minLen, maxLen, alphaSize int32) {
	var n, vec, i int32

	vec = 0
	for n = minLen; n <= maxLen; n++ {
		for i = 0; i < alphaSize; i++ {
			if int32(length[i]) == n {
				code[i] = vec
				vec++
			}
		}
		vec <<= 1
	}
}

func BZ2_hbCreateDecodeTables(limit, base, perm []int32, length []byte, minLen, maxLen, alphaSize int32) {
	var pp, i, j, vec int32

	pp = 0
	for i = minLen; i <= maxLen; i++ {
		for j = 0; j < alphaSize; j++ {
			if int32(length[j]) == i {
				perm[pp] = j
				pp++
			}
		}
	}

	for i = 0; i < BZ_MAX_CODE_LEN; i++ {
		base[i] = 0
	}
	for i = 0; i < alphaSize; i++ {
		base[length[i]+1]++
	}

	for i = 1; i < BZ_MAX_CODE_LEN; i++ {
		base[i] += base[i-1]
	}

	for i = 0; i < BZ_MAX_CODE_LEN; i++ {
		limit[i] = 0
	}
	vec = 0

	for i = minLen; i <= maxLen; i++ {
		vec += base[i+1] - base[i]
		limit[i] = vec - 1
		vec <<= 1
	}
	for i = minLen + 1; i <= maxLen; i++ {
		base[i] = ((limit[i-1] + 1) << 1) - base[i]
	}
}
