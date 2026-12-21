// Translates lib/dictBuilder/divsufsort.c of zstd 1.6.0 (libdivsufsort-lite):
// divsufsort, the suffix sorting of the legacy dictionary trainer. divbwt and
// its two construct_BWT functions, which zstd does not call, are left out, as
// is the OpenMP code.
//
// orochi: every int pointer of the C code points into the suffix array, so
// here it is an index into SA. The one exception, the two-element PAi of
// sssort, passes its values to ss_compareAt.

// The notice of divsufsort.c:
//
// divsufsort.c for libdivsufsort-lite
// Copyright (c) 2003-2008 Yuta Mori All Rights Reserved.
//
// Permission is hereby granted, free of charge, to any person
// obtaining a copy of this software and associated documentation
// files (the "Software"), to deal in the Software without
// restriction, including without limitation the rights to use,
// copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the
// Software is furnished to do so, subject to the following
// conditions:
//
// The above copyright notice and this permission notice shall be
// included in all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
// EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES
// OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
// NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT
// HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
// WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR
// OTHER DEALINGS IN THE SOFTWARE.

package zstd

import "math/bits"

const (
	ssAlphabetSize           = 256
	ssBucketASize            = ssAlphabetSize
	ssBucketBSize            = ssAlphabetSize * ssAlphabetSize
	ssInsertionsortThreshold = 8
	ssBlocksize              = 1024
	ssMisortStacksize        = 16
	ssSmergeStacksize        = 32
	trInsertionsortThreshold = 8
	trStacksize              = 64
)

// ss_ilg is ss_ilg and tr_ilg: the base-2 logarithm of n, or -1 for 0, which
// C reads from lg_table.
func ss_ilg(n int32) int32 { return int32(bits.Len32(uint32(n))) - 1 }

var sqq_table = [256]int32{
	0, 16, 22, 27, 32, 35, 39, 42, 45, 48, 50, 53, 55, 57, 59, 61,
	64, 65, 67, 69, 71, 73, 75, 76, 78, 80, 81, 83, 84, 86, 87, 89,
	90, 91, 93, 94, 96, 97, 98, 99, 101, 102, 103, 104, 106, 107, 108, 109,
	110, 112, 113, 114, 115, 116, 117, 118, 119, 120, 121, 122, 123, 124, 125, 126,
	128, 128, 129, 130, 131, 132, 133, 134, 135, 136, 137, 138, 139, 140, 141, 142,
	143, 144, 144, 145, 146, 147, 148, 149, 150, 150, 151, 152, 153, 154, 155, 155,
	156, 157, 158, 159, 160, 160, 161, 162, 163, 163, 164, 165, 166, 167, 167, 168,
	169, 170, 170, 171, 172, 173, 173, 174, 175, 176, 176, 177, 178, 178, 179, 180,
	181, 181, 182, 183, 183, 184, 185, 185, 186, 187, 187, 188, 189, 189, 190, 191,
	192, 192, 193, 193, 194, 195, 195, 196, 197, 197, 198, 199, 199, 200, 201, 201,
	202, 203, 203, 204, 204, 205, 206, 206, 207, 208, 208, 209, 209, 210, 211, 211,
	212, 212, 213, 214, 214, 215, 215, 216, 217, 217, 218, 218, 219, 219, 220, 221,
	221, 222, 222, 223, 224, 224, 225, 225, 226, 226, 227, 227, 228, 229, 229, 230,
	230, 231, 231, 232, 232, 233, 234, 234, 235, 235, 236, 236, 237, 237, 238, 238,
	239, 240, 240, 241, 241, 242, 242, 243, 243, 244, 244, 245, 245, 246, 246, 247,
	247, 248, 248, 249, 249, 250, 250, 251, 251, 252, 252, 253, 253, 254, 254, 255,
}

func ss_isqrt(x int32) int32 {
	if x >= ssBlocksize*ssBlocksize {
		return ssBlocksize
	}
	var y int32
	e := ss_ilg(x)
	if e >= 16 {
		y = sqq_table[x>>((e-6)-(e&1))] << ((e >> 1) - 7)
		if e >= 24 {
			y = (y + 1 + x/y) >> 1
		}
		y = (y + 1 + x/y) >> 1
	} else if e >= 8 {
		y = (sqq_table[x>>((e-6)-(e&1))] >> (7 - (e >> 1))) + 1
	} else {
		return sqq_table[x] >> 4
	}
	if x < y*y {
		return y - 1
	}
	return y
}

/*---------------------------------------------------------------------------*/

// ss_compareAt compares the substrings of T from u1 to u1n and from u2 to u2n.
func ss_compareAt(T []byte, u1, u1n, u2, u2n int32) int32 {
	for u1 < u1n && u2 < u2n && T[u1] == T[u2] {
		u1++
		u2++
	}
	if u1 < u1n {
		if u2 < u2n {
			return int32(T[u1]) - int32(T[u2])
		}
		return 1
	}
	if u2 < u2n {
		return -1
	}
	return 0
}

// ss_compare compares two suffixes.
func ss_compare(T []byte, SA []int32, p1, p2, depth int32) int32 {
	return ss_compareAt(T, depth+SA[p1], SA[p1+1]+2, depth+SA[p2], SA[p2+1]+2)
}

// ss_insertionsort is the insertionsort for small size groups.
func ss_insertionsort(T []byte, SA []int32, PA, first, last, depth int32) {
	for i := last - 2; first <= i; i-- {
		t := SA[i]
		j := i + 1
		var r int32
		for {
			r = ss_compare(T, SA, PA+t, PA+SA[j], depth)
			if r <= 0 {
				break
			}
			for {
				SA[j-1] = SA[j]
				j++
				if !(j < last && SA[j] < 0) {
					break
				}
			}
			if last <= j {
				break
			}
		}
		if r == 0 {
			SA[j] = ^SA[j]
		}
		SA[j-1] = t
	}
}

/*---------------------------------------------------------------------------*/

// ss_key is Td[PA[SA[p]]].
func ss_key(Td []byte, SA []int32, PA, p int32) int32 { return int32(Td[SA[PA+SA[p]]]) }

func ss_fixdown(Td []byte, SA []int32, PA, base, i, size int32) {
	v := SA[base+i]
	c := int32(Td[SA[PA+v]])
	for {
		j := 2*i + 1
		if j >= size {
			break
		}
		k := j
		j++
		d := ss_key(Td, SA, PA, base+k)
		if e := ss_key(Td, SA, PA, base+j); d < e {
			k = j
			d = e
		}
		if d <= c {
			break
		}
		SA[base+i] = SA[base+k]
		i = k
	}
	SA[base+i] = v
}

// ss_heapsort is a simple top-down heapsort.
func ss_heapsort(Td []byte, SA []int32, PA, base, size int32) {
	m := size
	if size%2 == 0 {
		m--
		if ss_key(Td, SA, PA, base+m/2) < ss_key(Td, SA, PA, base+m) {
			SA[base+m], SA[base+m/2] = SA[base+m/2], SA[base+m]
		}
	}
	for i := m/2 - 1; 0 <= i; i-- {
		ss_fixdown(Td, SA, PA, base, i, m)
	}
	if size%2 == 0 {
		SA[base], SA[base+m] = SA[base+m], SA[base]
		ss_fixdown(Td, SA, PA, base, 0, m)
	}
	for i := m - 1; 0 < i; i-- {
		t := SA[base]
		SA[base] = SA[base+i]
		ss_fixdown(Td, SA, PA, base, 0, i)
		SA[base+i] = t
	}
}

/*---------------------------------------------------------------------------*/

// ss_median3 returns the median of three elements.
func ss_median3(Td []byte, SA []int32, PA, v1, v2, v3 int32) int32 {
	if ss_key(Td, SA, PA, v1) > ss_key(Td, SA, PA, v2) {
		v1, v2 = v2, v1
	}
	if ss_key(Td, SA, PA, v2) > ss_key(Td, SA, PA, v3) {
		if ss_key(Td, SA, PA, v1) > ss_key(Td, SA, PA, v3) {
			return v1
		}
		return v3
	}
	return v2
}

// ss_median5 returns the median of five elements.
func ss_median5(Td []byte, SA []int32, PA, v1, v2, v3, v4, v5 int32) int32 {
	if ss_key(Td, SA, PA, v2) > ss_key(Td, SA, PA, v3) {
		v2, v3 = v3, v2
	}
	if ss_key(Td, SA, PA, v4) > ss_key(Td, SA, PA, v5) {
		v4, v5 = v5, v4
	}
	if ss_key(Td, SA, PA, v2) > ss_key(Td, SA, PA, v4) {
		v2, v4 = v4, v2
		v3, v5 = v5, v3
	}
	if ss_key(Td, SA, PA, v1) > ss_key(Td, SA, PA, v3) {
		v1, v3 = v3, v1
	}
	if ss_key(Td, SA, PA, v1) > ss_key(Td, SA, PA, v4) {
		v1, v4 = v4, v1
		v3, v5 = v5, v3
	}
	if ss_key(Td, SA, PA, v3) > ss_key(Td, SA, PA, v4) {
		return v4
	}
	return v3
}

// ss_pivot returns the pivot element.
func ss_pivot(Td []byte, SA []int32, PA, first, last int32) int32 {
	t := last - first
	middle := first + t/2

	if t <= 512 {
		if t <= 32 {
			return ss_median3(Td, SA, PA, first, middle, last-1)
		}
		t >>= 2
		return ss_median5(Td, SA, PA, first, first+t, middle, last-1-t, last-1)
	}
	t >>= 3
	first = ss_median3(Td, SA, PA, first, first+t, first+(t<<1))
	middle = ss_median3(Td, SA, PA, middle-t, middle, middle+t)
	last = ss_median3(Td, SA, PA, last-1-(t<<1), last-1-t, last-1)
	return ss_median3(Td, SA, PA, first, middle, last)
}

/*---------------------------------------------------------------------------*/

// ss_partition is the binary partition for substrings.
func ss_partition(SA []int32, PA, first, last, depth int32) int32 {
	a, b := first-1, last
	for {
		for a++; a < b && SA[PA+SA[a]]+depth >= SA[PA+SA[a]+1]+1; a++ {
			SA[a] = ^SA[a]
		}
		for b--; a < b && SA[PA+SA[b]]+depth < SA[PA+SA[b]+1]+1; b-- {
		}
		if b <= a {
			break
		}
		t := ^SA[b]
		SA[b] = SA[a]
		SA[a] = t
	}
	if first < a {
		SA[first] = ^SA[first]
	}
	return a
}

// ss_mintrosort is the multikey introsort for medium size groups.
func ss_mintrosort(T []byte, SA []int32, PA, first, last, depth int32) {
	var stack [ssMisortStacksize]struct{ a, b, c, d int32 }
	var a, b, c, d, e, f, s, t, v, x int32
	ssize := 0
	push := func(a, b, c, d int32) {
		stack[ssize].a, stack[ssize].b, stack[ssize].c, stack[ssize].d = a, b, c, d
		ssize++
	}
	limit := ss_ilg(last - first)
	for {
		if last-first <= ssInsertionsortThreshold {
			if 1 < last-first {
				ss_insertionsort(T, SA, PA, first, last, depth)
			}
			if ssize == 0 {
				return
			}
			ssize--
			first, last, depth, limit = stack[ssize].a, stack[ssize].b, stack[ssize].c, stack[ssize].d
			continue
		}

		Td := T[depth:]
		if limit == 0 {
			ss_heapsort(Td, SA, PA, first, last-first)
		}
		limit--
		if limit < 0 {
			v = ss_key(Td, SA, PA, first)
			for a = first + 1; a < last; a++ {
				if x = ss_key(Td, SA, PA, a); x != v {
					if 1 < a-first {
						break
					}
					v = x
					first = a
				}
			}
			// Td[PA[*first] - 1]
			if int32(T[depth+SA[PA+SA[first]]-1]) < v {
				first = ss_partition(SA, PA, first, a, depth)
			}
			if a-first <= last-a {
				if 1 < a-first {
					push(a, last, depth, -1)
					last = a
					depth++
					limit = ss_ilg(a - first)
				} else {
					first = a
					limit = -1
				}
			} else {
				if 1 < last-a {
					push(first, a, depth+1, ss_ilg(a-first))
					first = a
					limit = -1
				} else {
					last = a
					depth++
					limit = ss_ilg(a - first)
				}
			}
			continue
		}

		/* choose pivot */
		a = ss_pivot(Td, SA, PA, first, last)
		v = ss_key(Td, SA, PA, a)
		SA[first], SA[a] = SA[a], SA[first]

		/* partition */
		for b = first + 1; b < last; b++ {
			if x = ss_key(Td, SA, PA, b); x != v {
				break
			}
		}
		a = b
		if a < last && x < v {
			for b++; b < last; b++ {
				if x = ss_key(Td, SA, PA, b); x > v {
					break
				}
				if x == v {
					SA[b], SA[a] = SA[a], SA[b]
					a++
				}
			}
		}
		for c = last - 1; b < c; c-- {
			if x = ss_key(Td, SA, PA, c); x != v {
				break
			}
		}
		d = c
		if b < d && x > v {
			for c--; b < c; c-- {
				if x = ss_key(Td, SA, PA, c); x < v {
					break
				}
				if x == v {
					SA[c], SA[d] = SA[d], SA[c]
					d--
				}
			}
		}
		for b < c {
			SA[b], SA[c] = SA[c], SA[b]
			for b++; b < c; b++ {
				if x = ss_key(Td, SA, PA, b); x > v {
					break
				}
				if x == v {
					SA[b], SA[a] = SA[a], SA[b]
					a++
				}
			}
			for c--; b < c; c-- {
				if x = ss_key(Td, SA, PA, c); x < v {
					break
				}
				if x == v {
					SA[c], SA[d] = SA[d], SA[c]
					d--
				}
			}
		}

		if a <= d {
			c = b - 1

			s, t = a-first, b-a
			if s > t {
				s = t
			}
			for e, f = first, b-s; 0 < s; s, e, f = s-1, e+1, f+1 {
				SA[e], SA[f] = SA[f], SA[e]
			}
			s, t = d-c, last-d-1
			if s > t {
				s = t
			}
			for e, f = b, last-s; 0 < s; s, e, f = s-1, e+1, f+1 {
				SA[e], SA[f] = SA[f], SA[e]
			}

			a, c = first+(b-a), last-(d-c)
			if v <= int32(T[depth+SA[PA+SA[a]]-1]) {
				b = a
			} else {
				b = ss_partition(SA, PA, a, c, depth)
			}

			if a-first <= last-c {
				if last-c <= c-b {
					push(b, c, depth+1, ss_ilg(c-b))
					push(c, last, depth, limit)
					last = a
				} else if a-first <= c-b {
					push(c, last, depth, limit)
					push(b, c, depth+1, ss_ilg(c-b))
					last = a
				} else {
					push(c, last, depth, limit)
					push(first, a, depth, limit)
					first, last = b, c
					depth++
					limit = ss_ilg(c - b)
				}
			} else {
				if a-first <= c-b {
					push(b, c, depth+1, ss_ilg(c-b))
					push(first, a, depth, limit)
					first = c
				} else if last-c <= c-b {
					push(first, a, depth, limit)
					push(b, c, depth+1, ss_ilg(c-b))
					first = c
				} else {
					push(first, a, depth, limit)
					push(c, last, depth, limit)
					first, last = b, c
					depth++
					limit = ss_ilg(c - b)
				}
			}
		} else {
			limit++
			if int32(T[depth+SA[PA+SA[first]]-1]) < v {
				first = ss_partition(SA, PA, first, last, depth)
				limit = ss_ilg(last - first)
			}
			depth++
		}
	}
}

/*---------------------------------------------------------------------------*/

func ss_blockswap(SA []int32, a, b, n int32) {
	for ; 0 < n; n, a, b = n-1, a+1, b+1 {
		SA[a], SA[b] = SA[b], SA[a]
	}
}

func ss_rotate(SA []int32, first, middle, last int32) {
	l := middle - first
	r := last - middle
	for 0 < l && 0 < r {
		if l == r {
			ss_blockswap(SA, first, middle, l)
			break
		}
		if l < r {
			a, b := last-1, middle-1
			t := SA[a]
			for {
				SA[a] = SA[b]
				a--
				SA[b] = SA[a]
				b--
				if b < first {
					SA[a] = t
					last = a
					r -= l + 1
					if r <= l {
						break
					}
					a--
					b = middle - 1
					t = SA[a]
				}
			}
		} else {
			a, b := first, middle
			t := SA[a]
			for {
				SA[a] = SA[b]
				a++
				SA[b] = SA[a]
				b++
				if last <= b {
					SA[a] = t
					first = a + 1
					l -= r + 1
					if l <= r {
						break
					}
					a++
					b = middle
					t = SA[a]
				}
			}
		}
	}
}

/*---------------------------------------------------------------------------*/

// ss_getidx is GETIDX.
func ss_getidx(a int32) int32 {
	if 0 <= a {
		return a
	}
	return ^a
}

func ss_inplacemerge(T []byte, SA []int32, PA, first, middle, last, depth int32) {
	for {
		x := SA[last-1] < 0
		p := PA + ss_getidx(SA[last-1])
		a := first
		r := int32(-1)
		length := middle - first
		half := length >> 1
		for 0 < length {
			b := a + half
			q := ss_compare(T, SA, PA+ss_getidx(SA[b]), p, depth)
			if q < 0 {
				a = b + 1
				half -= (length & 1) ^ 1
			} else {
				r = q
			}
			length = half
			half >>= 1
		}
		if a < middle {
			if r == 0 {
				SA[a] = ^SA[a]
			}
			ss_rotate(SA, a, middle, last)
			last -= middle - a
			middle = a
			if first == middle {
				break
			}
		}
		last--
		if x {
			for last--; SA[last] < 0; last-- {
			}
		}
		if middle == last {
			break
		}
	}
}

/*---------------------------------------------------------------------------*/

// ss_mergeforward is the merge-forward with internal buffer.
func ss_mergeforward(T []byte, SA []int32, PA, first, middle, last, buf, depth int32) {
	bufend := buf + (middle - first) - 1
	ss_blockswap(SA, buf, first, middle-first)

	a, b, c := first, buf, middle
	t := SA[a]
	for {
		r := ss_compare(T, SA, PA+SA[b], PA+SA[c], depth)
		if r == 0 {
			SA[c] = ^SA[c]
		}
		if r <= 0 {
			for {
				SA[a] = SA[b]
				a++
				if bufend <= b {
					SA[bufend] = t
					return
				}
				SA[b] = SA[a]
				b++
				if SA[b] >= 0 {
					break
				}
			}
		}
		if r >= 0 {
			for {
				SA[a] = SA[c]
				a++
				SA[c] = SA[a]
				c++
				if last <= c {
					for b < bufend {
						SA[a] = SA[b]
						a++
						SA[b] = SA[a]
						b++
					}
					SA[a] = SA[b]
					SA[b] = t
					return
				}
				if SA[c] >= 0 {
					break
				}
			}
		}
	}
}

// ss_mergebackward is the merge-backward with internal buffer.
func ss_mergebackward(T []byte, SA []int32, PA, first, middle, last, buf, depth int32) {
	bufend := buf + (last - middle) - 1
	ss_blockswap(SA, buf, middle, last-middle)

	x := 0
	p1 := PA + ss_getidx(SA[bufend])
	if SA[bufend] < 0 {
		x |= 1
	}
	p2 := PA + ss_getidx(SA[middle-1])
	if SA[middle-1] < 0 {
		x |= 2
	}
	a, b, c := last-1, bufend, middle-1
	t := SA[a]
	// back is *a-- = *p, *p-- = *a.
	back := func(p *int32) {
		SA[a] = SA[*p]
		a--
		SA[*p] = SA[a]
		*p--
	}
	for {
		r := ss_compare(T, SA, p1, p2, depth)
		if 0 <= r {
			if x&1 != 0 {
				for {
					back(&b)
					if SA[b] >= 0 {
						break
					}
				}
				x ^= 1
			}
			if r == 0 {
				SA[a] = ^SA[b]
			} else {
				SA[a] = SA[b]
			}
			a--
			if b <= buf {
				SA[buf] = t
				break
			}
			SA[b] = SA[a]
			b--
		}
		if r <= 0 {
			if x&2 != 0 {
				for {
					back(&c)
					if SA[c] >= 0 {
						break
					}
				}
				x ^= 2
			}
			back(&c)
			if c < first {
				for buf < b {
					back(&b)
				}
				SA[a] = SA[b]
				SA[b] = t
				break
			}
		}
		if 0 <= r {
			p1 = PA + ss_getidx(SA[b])
			if SA[b] < 0 {
				x |= 1
			}
		}
		if r <= 0 {
			p2 = PA + ss_getidx(SA[c])
			if SA[c] < 0 {
				x |= 2
			}
		}
	}
}

// ss_mergeCheck is MERGE_CHECK.
func ss_mergeCheck(T []byte, SA []int32, PA, a, b, c, depth int32) {
	if c&1 != 0 ||
		(c&2 != 0 && ss_compare(T, SA, PA+ss_getidx(SA[a-1]), PA+SA[a], depth) == 0) {
		SA[a] = ^SA[a]
	}
	if c&4 != 0 && ss_compare(T, SA, PA+ss_getidx(SA[b-1]), PA+SA[b], depth) == 0 {
		SA[b] = ^SA[b]
	}
}

// ss_swapmerge is the D&C based merge.
func ss_swapmerge(T []byte, SA []int32, PA, first, middle, last, buf, bufsize, depth int32) {
	var stack [ssSmergeStacksize]struct{ a, b, c, d int32 }
	ssize := 0
	check := int32(0)
	for {
		if last-middle <= bufsize {
			if first < middle && middle < last {
				ss_mergebackward(T, SA, PA, first, middle, last, buf, depth)
			}
			ss_mergeCheck(T, SA, PA, first, last, check, depth)
			if ssize == 0 {
				return
			}
			ssize--
			first, middle, last, check = stack[ssize].a, stack[ssize].b, stack[ssize].c, stack[ssize].d
			continue
		}

		if middle-first <= bufsize {
			if first < middle {
				ss_mergeforward(T, SA, PA, first, middle, last, buf, depth)
			}
			ss_mergeCheck(T, SA, PA, first, last, check, depth)
			if ssize == 0 {
				return
			}
			ssize--
			first, middle, last, check = stack[ssize].a, stack[ssize].b, stack[ssize].c, stack[ssize].d
			continue
		}

		m := int32(0)
		length := min(middle-first, last-middle)
		half := length >> 1
		for 0 < length {
			if ss_compare(T, SA, PA+ss_getidx(SA[middle+m+half]),
				PA+ss_getidx(SA[middle-m-half-1]), depth) < 0 {
				m += half + 1
				half -= (length & 1) ^ 1
			}
			length = half
			half >>= 1
		}

		if 0 < m {
			lm, rm := middle-m, middle+m
			ss_blockswap(SA, lm, middle, m)
			l, r := middle, middle
			next := int32(0)
			if rm < last {
				if SA[rm] < 0 {
					SA[rm] = ^SA[rm]
					if first < lm {
						for l--; SA[l] < 0; l-- {
						}
						next |= 4
					}
					next |= 1
				} else if first < lm {
					for ; SA[r] < 0; r++ {
					}
					next |= 2
				}
			}

			s := &stack[ssize]
			ssize++
			if l-first <= last-r {
				s.a, s.b, s.c, s.d = r, rm, last, (next&3)|(check&4)
				middle, last = lm, l
				check = (check & 3) | (next & 4)
			} else {
				if next&2 != 0 && r == middle {
					next ^= 6
				}
				s.a, s.b, s.c, s.d = first, lm, l, (check&3)|(next&4)
				first, middle = r, rm
				check = (next & 3) | (check & 4)
			}
		} else {
			if ss_compare(T, SA, PA+ss_getidx(SA[middle-1]), PA+SA[middle], depth) == 0 {
				SA[middle] = ^SA[middle]
			}
			ss_mergeCheck(T, SA, PA, first, last, check, depth)
			if ssize == 0 {
				return
			}
			ssize--
			first, middle, last, check = stack[ssize].a, stack[ssize].b, stack[ssize].c, stack[ssize].d
		}
	}
}

/*---------------------------------------------------------------------------*/

// sssort is the substring sort.
func sssort(T []byte, SA []int32, PA, first, last, buf, bufsize, depth, n int32, lastsuffix bool) {
	if lastsuffix {
		first++
	}

	middle, limit := last, int32(0)
	if bufsize < ssBlocksize && bufsize < last-first {
		if l := ss_isqrt(last - first); bufsize < l {
			limit = min(l, ssBlocksize)
			middle = last - limit
			buf, bufsize = middle, limit
		}
	}
	a, i := first, int32(0)
	for ; ssBlocksize < middle-a; a, i = a+ssBlocksize, i+1 {
		ss_mintrosort(T, SA, PA, a, a+ssBlocksize, depth)
		curbufsize := last - (a + ssBlocksize)
		curbuf := a + ssBlocksize
		if curbufsize <= bufsize {
			curbufsize, curbuf = bufsize, buf
		}
		b, k := a, int32(ssBlocksize)
		for j := i; j&1 != 0; j >>= 1 {
			ss_swapmerge(T, SA, PA, b-k, b, b+k, curbuf, curbufsize, depth)
			b -= k
			k <<= 1
		}
	}
	ss_mintrosort(T, SA, PA, a, middle, depth)
	for k := int32(ssBlocksize); i != 0; k, i = k<<1, i>>1 {
		if i&1 != 0 {
			ss_swapmerge(T, SA, PA, a-k, a, middle, buf, bufsize, depth)
			a -= k
		}
	}
	if limit != 0 {
		ss_mintrosort(T, SA, PA, middle, last, depth)
		ss_inplacemerge(T, SA, PA, first, middle, last, depth)
	}

	if lastsuffix {
		/* Insert last type B* suffix. */
		i := SA[first-1]
		u1, u1n := SA[PA+i], n-2
		a := first
		for ; a < last; a++ {
			if !(SA[a] < 0 ||
				0 < ss_compareAt(T, depth+u1, u1n+2, depth+SA[PA+SA[a]], SA[PA+SA[a]+1]+2)) {
				break
			}
			SA[a-1] = SA[a]
		}
		SA[a-1] = i
	}
}

/*---------------------------------------------------------------------------*/

// tr_key is ISAd[SA[p]], with ISAd an index into SA.
func tr_key(SA []int32, ISAd, p int32) int32 { return SA[ISAd+SA[p]] }

// tr_insertionsort is the simple insertionsort for small size groups.
func tr_insertionsort(SA []int32, ISAd, first, last int32) {
	for a := first + 1; a < last; a++ {
		t := SA[a]
		b := a - 1
		var r int32
		for {
			r = SA[ISAd+t] - tr_key(SA, ISAd, b)
			if 0 <= r {
				break
			}
			for {
				SA[b+1] = SA[b]
				b--
				if !(first <= b && SA[b] < 0) {
					break
				}
			}
			if b < first {
				break
			}
		}
		if r == 0 {
			SA[b] = ^SA[b]
		}
		SA[b+1] = t
	}
}

func tr_fixdown(SA []int32, ISAd, base, i, size int32) {
	v := SA[base+i]
	c := SA[ISAd+v]
	for {
		j := 2*i + 1
		if j >= size {
			break
		}
		k := j
		j++
		d := tr_key(SA, ISAd, base+k)
		if e := tr_key(SA, ISAd, base+j); d < e {
			k = j
			d = e
		}
		if d <= c {
			break
		}
		SA[base+i] = SA[base+k]
		i = k
	}
	SA[base+i] = v
}

// tr_heapsort is a simple top-down heapsort.
func tr_heapsort(SA []int32, ISAd, base, size int32) {
	m := size
	if size%2 == 0 {
		m--
		if tr_key(SA, ISAd, base+m/2) < tr_key(SA, ISAd, base+m) {
			SA[base+m], SA[base+m/2] = SA[base+m/2], SA[base+m]
		}
	}
	for i := m/2 - 1; 0 <= i; i-- {
		tr_fixdown(SA, ISAd, base, i, m)
	}
	if size%2 == 0 {
		SA[base], SA[base+m] = SA[base+m], SA[base]
		tr_fixdown(SA, ISAd, base, 0, m)
	}
	for i := m - 1; 0 < i; i-- {
		t := SA[base]
		SA[base] = SA[base+i]
		tr_fixdown(SA, ISAd, base, 0, i)
		SA[base+i] = t
	}
}

/*---------------------------------------------------------------------------*/

// tr_median3 returns the median of three elements.
func tr_median3(SA []int32, ISAd, v1, v2, v3 int32) int32 {
	if tr_key(SA, ISAd, v1) > tr_key(SA, ISAd, v2) {
		v1, v2 = v2, v1
	}
	if tr_key(SA, ISAd, v2) > tr_key(SA, ISAd, v3) {
		if tr_key(SA, ISAd, v1) > tr_key(SA, ISAd, v3) {
			return v1
		}
		return v3
	}
	return v2
}

// tr_median5 returns the median of five elements.
func tr_median5(SA []int32, ISAd, v1, v2, v3, v4, v5 int32) int32 {
	if tr_key(SA, ISAd, v2) > tr_key(SA, ISAd, v3) {
		v2, v3 = v3, v2
	}
	if tr_key(SA, ISAd, v4) > tr_key(SA, ISAd, v5) {
		v4, v5 = v5, v4
	}
	if tr_key(SA, ISAd, v2) > tr_key(SA, ISAd, v4) {
		v2, v4 = v4, v2
		v3, v5 = v5, v3
	}
	if tr_key(SA, ISAd, v1) > tr_key(SA, ISAd, v3) {
		v1, v3 = v3, v1
	}
	if tr_key(SA, ISAd, v1) > tr_key(SA, ISAd, v4) {
		v1, v4 = v4, v1
		v3, v5 = v5, v3
	}
	if tr_key(SA, ISAd, v3) > tr_key(SA, ISAd, v4) {
		return v4
	}
	return v3
}

// tr_pivot returns the pivot element.
func tr_pivot(SA []int32, ISAd, first, last int32) int32 {
	t := last - first
	middle := first + t/2

	if t <= 512 {
		if t <= 32 {
			return tr_median3(SA, ISAd, first, middle, last-1)
		}
		t >>= 2
		return tr_median5(SA, ISAd, first, first+t, middle, last-1-t, last-1)
	}
	t >>= 3
	first = tr_median3(SA, ISAd, first, first+t, first+(t<<1))
	middle = tr_median3(SA, ISAd, middle-t, middle, middle+t)
	last = tr_median3(SA, ISAd, last-1-(t<<1), last-1-t, last-1)
	return tr_median3(SA, ISAd, first, middle, last)
}

/*---------------------------------------------------------------------------*/

type trbudget struct {
	chance, remain, incval, count int32
}

func (budget *trbudget) init(chance, incval int32) {
	budget.chance = chance
	budget.remain = incval
	budget.incval = incval
}

func (budget *trbudget) check(size int32) bool {
	if size <= budget.remain {
		budget.remain -= size
		return true
	}
	if budget.chance == 0 {
		budget.count += size
		return false
	}
	budget.remain += budget.incval - size
	budget.chance--
	return true
}

/*---------------------------------------------------------------------------*/

func tr_partition(SA []int32, ISAd, first, middle, last, v int32) (pa, pb int32) {
	var a, b, c, d, e, f, s, t, x int32

	for b = middle; b < last; b++ {
		if x = tr_key(SA, ISAd, b); x != v {
			break
		}
	}
	a = b
	if a < last && x < v {
		for b++; b < last; b++ {
			if x = tr_key(SA, ISAd, b); x > v {
				break
			}
			if x == v {
				SA[b], SA[a] = SA[a], SA[b]
				a++
			}
		}
	}
	for c = last - 1; b < c; c-- {
		if x = tr_key(SA, ISAd, c); x != v {
			break
		}
	}
	d = c
	if b < d && x > v {
		for c--; b < c; c-- {
			if x = tr_key(SA, ISAd, c); x < v {
				break
			}
			if x == v {
				SA[c], SA[d] = SA[d], SA[c]
				d--
			}
		}
	}
	for b < c {
		SA[b], SA[c] = SA[c], SA[b]
		for b++; b < c; b++ {
			if x = tr_key(SA, ISAd, b); x > v {
				break
			}
			if x == v {
				SA[b], SA[a] = SA[a], SA[b]
				a++
			}
		}
		for c--; b < c; c-- {
			if x = tr_key(SA, ISAd, c); x < v {
				break
			}
			if x == v {
				SA[c], SA[d] = SA[d], SA[c]
				d--
			}
		}
	}

	if a <= d {
		c = b - 1
		s, t = a-first, b-a
		if s > t {
			s = t
		}
		for e, f = first, b-s; 0 < s; s, e, f = s-1, e+1, f+1 {
			SA[e], SA[f] = SA[f], SA[e]
		}
		s, t = d-c, last-d-1
		if s > t {
			s = t
		}
		for e, f = b, last-s; 0 < s; s, e, f = s-1, e+1, f+1 {
			SA[e], SA[f] = SA[f], SA[e]
		}
		first += b - a
		last -= d - c
	}
	return first, last
}

func tr_copy(SA []int32, ISA, first, a, b, last, depth int32) {
	/* sort suffixes of middle partition
	   by using sorted order of suffixes of left and right partition. */
	v := b - 1
	c, d := first, a-1
	for ; c <= d; c++ {
		if s := SA[c] - depth; 0 <= s && SA[ISA+s] == v {
			d++
			SA[d] = s
			SA[ISA+s] = d
		}
	}
	e := d + 1
	for c, d = last-1, b; e < d; c-- {
		if s := SA[c] - depth; 0 <= s && SA[ISA+s] == v {
			d--
			SA[d] = s
			SA[ISA+s] = d
		}
	}
}

func tr_partialcopy(SA []int32, ISA, first, a, b, last, depth int32) {
	newrank := int32(-1)
	v := b - 1
	lastrank := int32(-1)
	c, d := first, a-1
	for ; c <= d; c++ {
		if s := SA[c] - depth; 0 <= s && SA[ISA+s] == v {
			d++
			SA[d] = s
			rank := SA[ISA+s+depth]
			if lastrank != rank {
				lastrank = rank
				newrank = d
			}
			SA[ISA+s] = newrank
		}
	}

	lastrank = -1
	for e := d; first <= e; e-- {
		rank := SA[ISA+SA[e]]
		if lastrank != rank {
			lastrank = rank
			newrank = e
		}
		if newrank != rank {
			SA[ISA+SA[e]] = newrank
		}
	}

	lastrank = -1
	e := d + 1
	for c, d = last-1, b; e < d; c-- {
		if s := SA[c] - depth; 0 <= s && SA[ISA+s] == v {
			d--
			SA[d] = s
			rank := SA[ISA+s+depth]
			if lastrank != rank {
				lastrank = rank
				newrank = d
			}
			SA[ISA+s] = newrank
		}
	}
}

func tr_introsort(SA []int32, ISA, ISAd, first, last int32, budget *trbudget) {
	var stack [trStacksize]struct{ a, b, c, d, e int32 }
	var a, b, c, v, x, next int32
	incr := ISAd - ISA
	ssize := int32(0)
	trlink := int32(-1)
	push := func(a, b, c, d, e int32) {
		s := &stack[ssize]
		s.a, s.b, s.c, s.d, s.e = a, b, c, d, e
		ssize++
	}

	limit := ss_ilg(last - first)
	for {
		if limit < 0 {
			if limit == -1 {
				/* tandem repeat partition */
				a, b = tr_partition(SA, ISAd-incr, first, first, last, last-1)

				/* update ranks */
				if a < last {
					for c, v = first, a-1; c < a; c++ {
						SA[ISA+SA[c]] = v
					}
				}
				if b < last {
					for c, v = a, b-1; c < b; c++ {
						SA[ISA+SA[c]] = v
					}
				}

				/* push */
				if 1 < b-a {
					push(0, a, b, 0, 0)
					push(ISAd-incr, first, last, -2, trlink)
					trlink = ssize - 2
				}
				if a-first <= last-b {
					if 1 < a-first {
						push(ISAd, b, last, ss_ilg(last-b), trlink)
						last = a
						limit = ss_ilg(a - first)
					} else if 1 < last-b {
						first = b
						limit = ss_ilg(last - b)
					} else {
						goto pop
					}
				} else {
					if 1 < last-b {
						push(ISAd, first, a, ss_ilg(a-first), trlink)
						first = b
						limit = ss_ilg(last - b)
					} else if 1 < a-first {
						last = a
						limit = ss_ilg(a - first)
					} else {
						goto pop
					}
				}
			} else if limit == -2 {
				/* tandem repeat copy */
				ssize--
				a, b = stack[ssize].b, stack[ssize].c
				if stack[ssize].d == 0 {
					tr_copy(SA, ISA, first, a, b, last, ISAd-ISA)
				} else {
					if 0 <= trlink {
						stack[trlink].d = -1
					}
					tr_partialcopy(SA, ISA, first, a, b, last, ISAd-ISA)
				}
				goto pop
			} else {
				/* sorted partition */
				if 0 <= SA[first] {
					a = first
					for {
						SA[ISA+SA[a]] = a
						a++
						if !(a < last && 0 <= SA[a]) {
							break
						}
					}
					first = a
				}
				if first < last {
					a = first
					for {
						SA[a] = ^SA[a]
						a++
						if SA[a] >= 0 {
							break
						}
					}
					if SA[ISA+SA[a]] != SA[ISAd+SA[a]] {
						next = ss_ilg(a - first + 1)
					} else {
						next = -1
					}
					a++
					if a < last {
						for b, v = first, a-1; b < a; b++ {
							SA[ISA+SA[b]] = v
						}
					}

					/* push */
					if budget.check(a - first) {
						if a-first <= last-a {
							push(ISAd, a, last, -3, trlink)
							ISAd += incr
							last = a
							limit = next
						} else {
							if 1 < last-a {
								push(ISAd+incr, first, a, next, trlink)
								first = a
								limit = -3
							} else {
								ISAd += incr
								last = a
								limit = next
							}
						}
					} else {
						if 0 <= trlink {
							stack[trlink].d = -1
						}
						if 1 < last-a {
							first = a
							limit = -3
						} else {
							goto pop
						}
					}
				} else {
					goto pop
				}
			}
			continue
		}

		if last-first <= trInsertionsortThreshold {
			tr_insertionsort(SA, ISAd, first, last)
			limit = -3
			continue
		}

		if limit == 0 {
			tr_heapsort(SA, ISAd, first, last-first)
			for a = last - 1; first < a; a = b {
				x = tr_key(SA, ISAd, a)
				for b = a - 1; first <= b && tr_key(SA, ISAd, b) == x; b-- {
					SA[b] = ^SA[b]
				}
			}
			limit = -3
			continue
		}
		limit--

		/* choose pivot */
		a = tr_pivot(SA, ISAd, first, last)
		SA[first], SA[a] = SA[a], SA[first]
		v = tr_key(SA, ISAd, first)

		/* partition */
		a, b = tr_partition(SA, ISAd, first, first+1, last, v)
		if last-first != b-a {
			if SA[ISA+SA[a]] != v {
				next = ss_ilg(b - a)
			} else {
				next = -1
			}

			/* update ranks */
			for c, v = first, a-1; c < a; c++ {
				SA[ISA+SA[c]] = v
			}
			if b < last {
				for c, v = a, b-1; c < b; c++ {
					SA[ISA+SA[c]] = v
				}
			}

			/* push */
			if 1 < b-a && budget.check(b-a) {
				if a-first <= last-b {
					if last-b <= b-a {
						if 1 < a-first {
							push(ISAd+incr, a, b, next, trlink)
							push(ISAd, b, last, limit, trlink)
							last = a
						} else if 1 < last-b {
							push(ISAd+incr, a, b, next, trlink)
							first = b
						} else {
							ISAd += incr
							first, last, limit = a, b, next
						}
					} else if a-first <= b-a {
						if 1 < a-first {
							push(ISAd, b, last, limit, trlink)
							push(ISAd+incr, a, b, next, trlink)
							last = a
						} else {
							push(ISAd, b, last, limit, trlink)
							ISAd += incr
							first, last, limit = a, b, next
						}
					} else {
						push(ISAd, b, last, limit, trlink)
						push(ISAd, first, a, limit, trlink)
						ISAd += incr
						first, last, limit = a, b, next
					}
				} else {
					if a-first <= b-a {
						if 1 < last-b {
							push(ISAd+incr, a, b, next, trlink)
							push(ISAd, first, a, limit, trlink)
							first = b
						} else if 1 < a-first {
							push(ISAd+incr, a, b, next, trlink)
							last = a
						} else {
							ISAd += incr
							first, last, limit = a, b, next
						}
					} else if last-b <= b-a {
						if 1 < last-b {
							push(ISAd, first, a, limit, trlink)
							push(ISAd+incr, a, b, next, trlink)
							first = b
						} else {
							push(ISAd, first, a, limit, trlink)
							ISAd += incr
							first, last, limit = a, b, next
						}
					} else {
						push(ISAd, first, a, limit, trlink)
						push(ISAd, b, last, limit, trlink)
						ISAd += incr
						first, last, limit = a, b, next
					}
				}
			} else {
				if 1 < b-a && 0 <= trlink {
					stack[trlink].d = -1
				}
				if a-first <= last-b {
					if 1 < a-first {
						push(ISAd, b, last, limit, trlink)
						last = a
					} else if 1 < last-b {
						first = b
					} else {
						goto pop
					}
				} else {
					if 1 < last-b {
						push(ISAd, first, a, limit, trlink)
						first = b
					} else if 1 < a-first {
						last = a
					} else {
						goto pop
					}
				}
			}
		} else {
			if budget.check(last - first) {
				limit = ss_ilg(last - first)
				ISAd += incr
			} else {
				if 0 <= trlink {
					stack[trlink].d = -1
				}
				goto pop
			}
		}
		continue

	pop: /* STACK_POP5(ISAd, first, last, limit, trlink) */
		if ssize == 0 {
			return
		}
		ssize--
		s := &stack[ssize]
		ISAd, first, last, limit, trlink = s.a, s.b, s.c, s.d, s.e
	}
}

/*---------------------------------------------------------------------------*/

// trsort is the tandem repeat sort.
func trsort(SA []int32, ISA, n, depth int32) {
	var budget trbudget
	budget.init(ss_ilg(n)*2/3, n)
	for ISAd := ISA + depth; -n < SA[0]; ISAd += ISAd - ISA {
		first := int32(0)
		skip := int32(0)
		unsorted := int32(0)
		for {
			if t := SA[first]; t < 0 {
				first -= t
				skip += t
			} else {
				if skip != 0 {
					SA[first+skip] = skip
					skip = 0
				}
				last := SA[ISA+t] + 1
				if 1 < last-first {
					budget.count = 0
					tr_introsort(SA, ISA, ISAd, first, last, &budget)
					if budget.count != 0 {
						unsorted += budget.count
					} else {
						skip = first - last
					}
				} else if last-first == 1 {
					skip = -1
				}
				first = last
			}
			if first >= n {
				break
			}
		}
		if skip != 0 {
			SA[first+skip] = skip
		}
		if unsorted == 0 {
			break
		}
	}
}

/*---------------------------------------------------------------------------*/

// bucketB is the index of BUCKET_B(c0, c1), and bucketBstar that of
// BUCKET_BSTAR(c0, c1).
func bucketB(c0, c1 int32) int32     { return c1<<8 | c0 }
func bucketBstar(c0, c1 int32) int32 { return c0<<8 | c1 }

// sort_typeBstar sorts suffixes of type B*.
func sort_typeBstar(T []byte, SA []int32, bA *[ssBucketASize]int32, bB *[ssBucketBSize]int32, n int32) int32 {
	var i, j, k, t, c1 int32

	/* Count the number of occurrences of the first one or two characters of each
	   type A, B and B* suffix. Moreover, store the beginning position of all
	   type B* suffixes into the array SA. */
	m := n
	c0 := int32(T[n-1])
	for i = n - 1; 0 <= i; {
		/* type A suffix. */
		for {
			c1 = c0
			bA[c1]++
			i--
			if i < 0 {
				break
			}
			if c0 = int32(T[i]); c0 < c1 {
				break
			}
		}
		if 0 <= i {
			/* type B* suffix. */
			bB[bucketBstar(c0, c1)]++
			m--
			SA[m] = i
			/* type B suffix. */
			i--
			for c1 = c0; 0 <= i; i, c1 = i-1, c0 {
				if c0 = int32(T[i]); c0 > c1 {
					break
				}
				bB[bucketB(c0, c1)]++
			}
		}
	}
	m = n - m
	/*
	   note:
	     A type B* suffix is lexicographically smaller than a type B suffix that
	     begins with the same first two characters.
	*/

	/* Calculate the index of start/end point of each bucket. */
	for c0, i, j = 0, 0, 0; c0 < ssAlphabetSize; c0++ {
		t = i + bA[c0]
		bA[c0] = i + j /* start point */
		i = t + bB[bucketB(c0, c0)]
		for c1 = c0 + 1; c1 < ssAlphabetSize; c1++ {
			j += bB[bucketBstar(c0, c1)]
			bB[bucketBstar(c0, c1)] = j /* end point */
			i += bB[bucketB(c0, c1)]
		}
	}

	if 0 < m {
		/* Sort the type B* suffixes by their first two characters. */
		PAb := n - m
		ISAb := m
		for i = m - 2; 0 <= i; i-- {
			t = SA[PAb+i]
			b := bucketBstar(int32(T[t]), int32(T[t+1]))
			bB[b]--
			SA[bB[b]] = i
		}
		t = SA[PAb+m-1]
		b := bucketBstar(int32(T[t]), int32(T[t+1]))
		bB[b]--
		SA[bB[b]] = m - 1

		/* Sort the type B* substrings using sssort. */
		buf, bufsize := m, n-2*m
		for c0, j = ssAlphabetSize-2, m; 0 < j; c0-- {
			for c1 = ssAlphabetSize - 1; c0 < c1; j, c1 = i, c1-1 {
				i = bB[bucketBstar(c0, c1)]
				if 1 < j-i {
					sssort(T, SA, PAb, i, j, buf, bufsize, 2, n, SA[i] == m-1)
				}
			}
		}

		/* Compute ranks of type B* substrings. */
		for i = m - 1; 0 <= i; i-- {
			if 0 <= SA[i] {
				j = i
				for {
					SA[ISAb+SA[i]] = i
					i--
					if !(0 <= i && 0 <= SA[i]) {
						break
					}
				}
				SA[i+1] = i - j
				if i <= 0 {
					break
				}
			}
			j = i
			for {
				SA[i] = ^SA[i]
				SA[ISAb+SA[i]] = j
				i--
				if SA[i] >= 0 {
					break
				}
			}
			SA[ISAb+SA[i]] = j
		}

		/* Construct the inverse suffix array of type B* suffixes using trsort. */
		trsort(SA, ISAb, m, 1)

		/* Set the sorted order of type B* suffixes. */
		c0 = int32(T[n-1])
		for i, j = n-1, m; 0 <= i; {
			i--
			for c1 = c0; 0 <= i; i, c1 = i-1, c0 {
				if c0 = int32(T[i]); c0 < c1 {
					break
				}
			}
			if 0 <= i {
				t = i
				i--
				for c1 = c0; 0 <= i; i, c1 = i-1, c0 {
					if c0 = int32(T[i]); c0 > c1 {
						break
					}
				}
				j--
				if t == 0 || 1 < t-i {
					SA[SA[ISAb+j]] = t
				} else {
					SA[SA[ISAb+j]] = ^t
				}
			}
		}

		/* Calculate the index of start/end point of each bucket. */
		bB[bucketB(ssAlphabetSize-1, ssAlphabetSize-1)] = n /* end point */
		for c0, k = ssAlphabetSize-2, m-1; 0 <= c0; c0-- {
			i = bA[c0+1] - 1
			for c1 = ssAlphabetSize - 1; c0 < c1; c1-- {
				t = i - bB[bucketB(c0, c1)]
				bB[bucketB(c0, c1)] = i /* end point */

				/* Move all type B* suffixes to the correct position. */
				i = t
				for j = bB[bucketBstar(c0, c1)]; j <= k; i, k = i-1, k-1 {
					SA[i] = SA[k]
				}
			}
			bB[bucketBstar(c0, c0+1)] = i - bB[bucketB(c0, c0)] + 1 /* start point */
			bB[bucketB(c0, c0)] = i                                 /* end point */
		}
	}

	return m
}

// construct_SA constructs the suffix array by using the sorted order of type
// B* suffixes.
func construct_SA(T []byte, SA []int32, bA *[ssBucketASize]int32, bB *[ssBucketBSize]int32, n, m int32) {
	var k int32

	if 0 < m {
		/* Construct the sorted order of type B suffixes by using
		   the sorted order of type B* suffixes. */
		for c1 := int32(ssAlphabetSize - 2); 0 <= c1; c1-- {
			/* Scan the suffix array from right to left. */
			c2 := int32(-1)
			i := bB[bucketBstar(c1, c1+1)]
			for j := bA[c1+1] - 1; i <= j; j-- {
				s := SA[j]
				SA[j] = ^s
				if 0 < s {
					s--
					c0 := int32(T[s])
					if 0 < s && int32(T[s-1]) > c0 {
						s = ^s
					}
					if c0 != c2 {
						if 0 <= c2 {
							bB[bucketB(c2, c1)] = k
						}
						c2 = c0
						k = bB[bucketB(c2, c1)]
					}
					SA[k] = s
					k--
				}
			}
		}
	}

	/* Construct the suffix array by using
	   the sorted order of type B suffixes. */
	c2 := int32(T[n-1])
	k = bA[c2]
	if int32(T[n-2]) < c2 {
		SA[k] = ^(n - 1)
	} else {
		SA[k] = n - 1
	}
	k++
	/* Scan the suffix array from left to right. */
	for i := int32(0); i < n; i++ {
		s := SA[i]
		if 0 < s {
			s--
			c0 := int32(T[s])
			if s == 0 || int32(T[s-1]) < c0 {
				s = ^s
			}
			if c0 != c2 {
				bA[c2] = k
				c2 = c0
				k = bA[c2]
			}
			SA[k] = s
			k++
		} else {
			SA[i] = ^s
		}
	}
}

/*---------------------------------------------------------------------------*/

// divsufsort constructs the suffix array of T in SA, which holds len(T)
// elements. It returns 0 if no error occurred, -1 otherwise.
func divsufsort(T []byte, SA []int32) int {
	/* Check arguments. */
	if len(SA) < len(T) || len(T) > 1<<31-1 {
		return -1
	}
	n := int32(len(T))
	switch n {
	case 0:
		return 0
	case 1:
		SA[0] = 0
		return 0
	case 2:
		if T[0] < T[1] {
			SA[0], SA[1] = 0, 1
		} else {
			SA[1], SA[0] = 0, 1
		}
		return 0
	}

	bucketA := new([ssBucketASize]int32)
	bucketB := new([ssBucketBSize]int32)

	/* Suffixsort. */
	m := sort_typeBstar(T, SA[:n], bucketA, bucketB, n)
	construct_SA(T, SA[:n], bucketA, bucketB, n, m)
	return 0
}
