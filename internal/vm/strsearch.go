// Searches in strings of one-byte code units (orochi's own). They find what
// the functions of Objects/stringlib/fastsearch.h (stringlib.go) find, eight
// positions at a time in a 64-bit word: most strings that a program searches
// are too short for the vector code of Go's bytes package to pay off.

package vm

import (
	"bytes"
	"math/bits"
	"runtime"
	"strings"
	"unsafe"
)

const (
	wordOnes  = 0x0101010101010101
	wordHighs = 0x8080808080808080
)

// bigEndian is whether the first byte of a word in memory is its highest one.
// It is a constant: the swaps below are no code where they are not needed.
const bigEndian = runtime.GOARCH == "s390x" || runtime.GOARCH == "ppc64" || runtime.GOARCH == "mips" || runtime.GOARCH == "mips64"

// wordAt returns the eight bytes at offset i of the memory at p, the first of
// them in the lowest bits on every machine. All words of bytes are loaded and
// stored by these four functions.
func wordAt(p unsafe.Pointer, i int) uint64 {
	w := *(*uint64)(unsafe.Add(p, i))
	if bigEndian {
		w = bits.ReverseBytes64(w)
	}
	return w
}

// putWord stores the eight bytes w at offset i of the memory at p.
func putWord(p unsafe.Pointer, i int, w uint64) {
	if bigEndian {
		w = bits.ReverseBytes64(w)
	}
	*(*uint64)(unsafe.Add(p, i)) = w
}

// halfAt returns the four bytes at offset i of the memory at p.
func halfAt(p unsafe.Pointer, i int) uint64 {
	w := *(*uint32)(unsafe.Add(p, i))
	if bigEndian {
		w = bits.ReverseBytes32(w)
	}
	return uint64(w)
}

// putHalf stores the four bytes w at offset i of the memory at p.
func putHalf(p unsafe.Pointer, i int, w uint32) {
	if bigEndian {
		w = bits.ReverseBytes32(w)
	}
	*(*uint32)(unsafe.Add(p, i)) = w
}

// wordZeros returns a word with the high bit of each byte of x that is 0. A
// byte 1 above a byte 0 can have it too: only the lowest one is sure.
func wordZeros(x uint64) uint64 { return (x - wordOnes) &^ x & wordHighs }

// wordZerosExact is wordZeros without the wrong ones.
func wordZerosExact(x uint64) uint64 {
	return ^((x&^wordHighs + ^uint64(wordHighs)) | x) & wordHighs
}

// shortWord returns the n < 8 bytes at p in the low bits of a word.
func shortWord(p unsafe.Pointer, n int) uint64 {
	if n >= 4 {
		// The bytes that both halves hold are the same.
		return halfAt(p, 0) | halfAt(p, n-4)<<(uint(n-4)*8&63)
	}
	var w uint64
	for i := n - 1; i >= 0; i-- {
		w = w<<8 | uint64(*(*uint8)(unsafe.Add(p, i)))
	}
	return w
}

// indexChar returns the index of the first c in s, or -1.
func indexChar(s string, c uint8) int {
	n := len(s)
	if n > 16 {
		return strings.IndexByte(s, c)
	}
	p := unsafe.Pointer(unsafe.StringData(s))
	pattern := uint64(c) * wordOnes
	if n < 8 {
		// The bytes past n are those of the pattern or not: they come last.
		if i := bits.TrailingZeros64(wordZeros(shortWord(p, n)^pattern)) >> 3; i < n {
			return i
		}
		return -1
	}
	if m := wordZeros(wordAt(p, 0) ^ pattern); m != 0 {
		return bits.TrailingZeros64(m) >> 3
	}
	if m := wordZeros(wordAt(p, n-8) ^ pattern); m != 0 {
		return n - 8 + bits.TrailingZeros64(m)>>3
	}
	return -1
}

// lastIndexChar returns the index of the last c in s, or -1.
func lastIndexChar(s string, c uint8) int {
	p := unsafe.Pointer(unsafe.StringData(s))
	pattern := uint64(c) * wordOnes
	n := len(s)
	for n >= 8 {
		if m := wordZerosExact(wordAt(p, n-8) ^ pattern); m != 0 {
			return n - 1 - bits.LeadingZeros64(m)>>3
		}
		n -= 8
	}
	for n > 0 {
		n--
		if s[n] == c {
			return n
		}
	}
	return -1
}

// countChar returns the number of c in s.
func countChar(s string, c uint8) int {
	n := len(s)
	if n > 32 {
		return bytes.Count(unsafe.Slice(unsafe.StringData(s), n), []byte{c})
	}
	p := unsafe.Pointer(unsafe.StringData(s))
	pattern := uint64(c) * wordOnes
	count, i := 0, 0
	for ; i+8 <= n; i += 8 {
		count += bits.OnesCount64(wordZerosExact(wordAt(p, i) ^ pattern))
	}
	for ; i < n; i++ {
		if s[i] == c {
			count++
		}
	}
	return count
}

// indexStr returns the index of the first sub in s, or -1. sub is not empty.
//
// A word of s and the one len(sub)-1 bytes after it show eight positions
// where the first and the last character of sub are both right; the rest is
// compared there. Long strings are searched for the first character with
// vector instructions, as long as it is rare, and a needle whose ends are
// found often without the rest is left to CPython's algorithms, whose time
// has a bound.
func indexStr(s, sub string) int {
	m := len(sub)
	if m == 1 {
		return indexChar(s, sub[0])
	}
	w := len(s) - m // the last position
	if w < 0 {
		return -1
	}
	p := unsafe.Pointer(unsafe.StringData(s))
	first, last := uint64(sub[0])*wordOnes, uint64(sub[m-1])*wordOnes
	if w < 7 {
		if len(s) < 8 {
			for i := 0; i <= w; i++ {
				if s[i] == sub[0] && s[i:i+m] == sub {
					return i
				}
			}
			return -1
		}
		// The last eight bytes hold the last characters of all positions.
		x := wordAt(p, 0) ^ first | wordAt(p, len(s)-8)>>(uint(7-w)*8&63) ^ last
		for t := wordZeros(x) & (1<<(uint(w+1)*8&63) - 1); t != 0; t &= t - 1 {
			if i := bits.TrailingZeros64(t) >> 3; s[i:i+m] == sub {
				return i
			}
		}
		return -1
	}
	misses := 0
	for i := 0; ; {
		if w-i >= 256 {
			k := strings.IndexByte(s[i:w+1], sub[0])
			if k < 0 {
				return -1
			}
			i += k
		}
		for end := min(w-7, i+256); ; i += 8 {
			if i > end {
				if i > w {
					return -1
				}
				if i <= w-7 {
					break
				}
				i = w - 7 // the last positions, some of them again
			}
			x := wordAt(p, i) ^ first | wordAt(p, i+m-1) ^ last
			for t := wordZeros(x); t != 0; t &= t - 1 {
				if k := i + bits.TrailingZeros64(t)>>3; s[k:k+m] == sub {
					return k
				}
				misses++
			}
			if misses > 16+i>>3 {
				k := ucslib_fastsearch_units(ucsSlice[uint8](s[i:]), ucsSlice[uint8](sub), -1, FAST_SEARCH)
				if k < 0 {
					return -1
				}
				return i + k
			}
		}
	}
}

// lastIndexStr returns the index of the last sub in s, or -1. sub is not
// empty. See indexStr.
func lastIndexStr(s, sub string) int {
	m := len(sub)
	if m == 1 {
		return lastIndexChar(s, sub[0])
	}
	i := len(s) - m // the last position that is left
	if i < 0 {
		return -1
	}
	p := unsafe.Pointer(unsafe.StringData(s))
	first, last := uint64(sub[0])*wordOnes, uint64(sub[m-1])*wordOnes
	for misses := 0; i >= 7; i -= 8 {
		x := wordAt(p, i-7) ^ first | wordAt(p, i-7+m-1) ^ last
		for t := wordZerosExact(x); t != 0; {
			high := 63 - bits.LeadingZeros64(t)
			if k := i - 7 + high>>3; s[k:k+m] == sub {
				return k
			}
			t &^= 1 << uint(high&63)
			misses++
		}
		if misses > 16+(len(s)-i)>>3 {
			return ucslib_default_rfind(ucsSlice[uint8](s[:i+m]), ucsSlice[uint8](sub), -1, FAST_RSEARCH)
		}
	}
	for ; i >= 0; i-- {
		if s[i] == sub[0] && s[i:i+m] == sub {
			return i
		}
	}
	return -1
}

// countStr returns the number of sub in s that do not overlap, up to
// maxcount. sub is not empty.
func countStr(s, sub string, maxcount int) int {
	if len(sub) == 1 && maxcount == maxSsize {
		return countChar(s, sub[0])
	}
	var places [32]int
	m, count := newStrMatches(s, sub, 0), 0
	for count < maxcount {
		n := m.fill(places[:min(len(places), maxcount-count)])
		if n == 0 {
			break
		}
		count += n
	}
	return count
}

// strMatches finds the places of sub, which is not empty, in s one after the
// other, as indexStr finds the first one, many of them in one call: what it
// knows of the eight positions it looks at stays from one match to the next.
type strMatches struct {
	s, sub     string
	head, tail uint64 // the first and the last character of sub, eight times
	word, mask uint64 // the first eight characters of sub, and where it has them
	at         int    // the first of the eight positions
	hits       uint64 // the high bits of those that are left and can be a match
	next       int    // the first position that the last match does not cover
}

// newStrMatches returns the search for sub in s from position next on.
func newStrMatches(s, sub string, next int) strMatches {
	n := len(sub)
	m := strMatches{s: s, sub: sub, head: uint64(sub[0]) * wordOnes, tail: uint64(sub[n-1]) * wordOnes, at: next - 8, next: next}
	if n < 8 {
		m.word, m.mask = shortWord(unsafe.Pointer(unsafe.StringData(sub)), n), 1<<(uint(n)*8&63)-1
	} else {
		m.word, m.mask = wordAt(unsafe.Pointer(unsafe.StringData(sub)), 0), ^uint64(0)
	}
	return m
}

// fill writes the next places to places and returns how many there are: fewer
// than places has room for when there are no more.
func (m *strMatches) fill(places []int) int {
	s, sub, n := m.s, m.sub, len(m.sub)
	p, last := unsafe.Pointer(unsafe.StringData(s)), len(s)-n // the last position
	head, tail, word, mask := m.head, m.tail, m.word, m.mask
	at, hits, next := m.at, m.hits, m.next
	got, idle := 0, 0
	for got < len(places) {
		if hits != 0 {
			k := at + bits.TrailingZeros64(hits)>>3
			hits &= hits - 1
			if k < next {
				continue
			}
			if k+8 <= len(s) {
				if wordAt(p, k)&mask != word || n > 8 && s[k+8:k+n] != sub[8:] {
					idle++
					continue
				}
			} else if s[k:k+n] != sub {
				idle++
				continue
			}
			places[got] = k
			got++
			next, idle = k+n, 0
			continue
		}
		// The next eight positions, from where a match can begin.
		if at = max(at+8, next); at > last {
			at = len(s)
			break
		}
		if idle >= 8 {
			// Few matches, or many places that look like one: indexStr is
			// made for both.
			k := indexStr(s[at:], sub)
			if k < 0 {
				at = len(s)
				break
			}
			places[got] = at + k
			got++
			next, idle = at+k+n, 0
			at = next - 8
			continue
		}
		idle++
		if rest := last - at + 1; rest >= 8 {
			hits = wordZeros(wordAt(p, at) ^ head | wordAt(p, at+n-1) ^ tail)
		} else {
			x := shortWord(unsafe.Add(p, at), rest) ^ head | shortWord(unsafe.Add(p, at+n-1), rest) ^ tail
			hits = wordZeros(x) & (1<<(uint(rest)*8&63) - 1)
		}
	}
	m.at, m.hits, m.next = at, hits, next
	return got
}
