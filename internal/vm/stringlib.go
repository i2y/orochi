// Translates the search and split algorithms of Objects/stringlib of
// CPython 3.15.3 as str uses them: fastsearch.h, find.h, count.h, split.h,
// partition.h and replace.h.
//
// orochi: C compiles each header once per string kind (asciilib_,
// ucs1lib_, ucs2lib_ and ucs4lib_ functions, with the macros of
// asciilib.h, ucs1lib.h, ...); here each function is a Go generic over the
// code unit type T, named ucslib_<name>. The asciilib and ucs1lib
// instantiations differ only in STRINGLIB_NEW (_PyUnicode_FromASCII and
// _PyUnicode_FromUCS1), which make the same str of ASCII code units, so
// uint8 serves both. A string is a []T whose length is C's separate
// length argument. The memchr and memrchr shortcuts of find_char and
// rfind_char, which find the same index, are plain loops (indexChar and
// lastIndexChar for one-byte code units).

package vm

import (
	"slices"
	"unsafe"
)

// The modes of FASTSEARCH.
const (
	FAST_COUNT   = 0
	FAST_SEARCH  = 1
	FAST_RSEARCH = 2
)

// STRINGLIB_BLOOM_WIDTH is the width of the bloom masks (LONG_BIT of
// 64-bit builds).
const STRINGLIB_BLOOM_WIDTH = 64

// STRINGLIB_BLOOM_ADD adds ch to the bloom mask *mask.
func STRINGLIB_BLOOM_ADD[T ucs](mask *uint64, ch T) {
	*mask |= 1 << (uint64(ch) & (STRINGLIB_BLOOM_WIDTH - 1))
}

// STRINGLIB_BLOOM reports whether ch may be in the bloom mask mask.
func STRINGLIB_BLOOM[T ucs](mask uint64, ch T) bool {
	return mask&(1<<(uint64(ch)&(STRINGLIB_BLOOM_WIDTH-1))) != 0
}

// ucslib_find_char returns the index of the first ch in s, or -1.
func ucslib_find_char[T ucs](s []T, ch T) int {
	if unsafe.Sizeof(ch) == 1 {
		// STRINGLIB_FAST_MEMCHR
		return indexChar(ucsString(s), uint8(ch))
	}
	n := len(s)
	p := 0
	e := n
	for p < e {
		if s[p] == ch {
			return p
		}
		p++
	}
	return -1
}

// ucslib_rfind_char returns the index of the last ch in s, or -1.
func ucslib_rfind_char[T ucs](s []T, ch T) int {
	if unsafe.Sizeof(ch) == 1 {
		// memrchr
		return lastIndexChar(ucsString(s), uint8(ch))
	}
	n := len(s)
	p := n
	for p > 0 {
		p--
		if s[p] == ch {
			return p
		}
	}
	return -1
}

// ucslib__lex_search returns the start of the lexicographically maximal
// suffix of needle (with the alphabet reversed by invert_alphabet), and
// sets *return_period to the period of that suffix.
func ucslib__lex_search[T ucs](needle []T, return_period *int, invert_alphabet bool) int {
	len_needle := len(needle)
	// Do a lexicographic search. Essentially this:
	//     >>> max(needle[i:] for i in range(len(needle)+1))
	// Also find the period of the right half.
	max_suffix := 0
	candidate := 1
	k := 0
	// The period of the right half.
	period := 1

	for candidate+k < len_needle {
		// each loop increases candidate + k + max_suffix
		a := needle[candidate+k]
		b := needle[max_suffix+k]
		// check if the suffix at candidate is better than max_suffix
		var shorter bool
		if invert_alphabet {
			shorter = b < a
		} else {
			shorter = a < b
		}
		if shorter {
			// Fell short of max_suffix.
			// The next k + 1 characters are non-increasing
			// from candidate, so they won't start a maximal suffix.
			candidate += k + 1
			k = 0
			// We've ruled out any period smaller than what's
			// been scanned since max_suffix.
			period = candidate - max_suffix
		} else if a == b {
			if k+1 != period {
				// Keep scanning the equal strings
				k++
			} else {
				// Matched a whole period.
				// Start matching the next period.
				candidate += period
				k = 0
			}
		} else {
			// Did better than max_suffix, so replace it.
			max_suffix = candidate
			candidate++
			k = 0
			period = 1
		}
	}
	*return_period = period
	return max_suffix
}

// ucslib__factorize returns the cut of the critical factorization of
// needle and sets *return_period to the period of its right half.
func ucslib__factorize[T ucs](needle []T, return_period *int) int {
	// Do a "critical factorization", making it so that:
	// >>> needle = (left := needle[:cut]) + (right := needle[cut:])
	// where the "local period" of the cut is maximal.
	//
	// The local period of the cut is the minimal length of a string w
	// such that (left endswith w or w endswith left)
	// and (right startswith w or w startswith right).
	//
	// The Critical Factorization Theorem says that this maximal local
	// period is the global period of the string.
	//
	// Crochemore and Perrin (1991) show that this cut can be computed
	// as the later of two cuts: one that gives a lexicographically
	// maximal right half, and one that gives the same with the
	// with respect to a reversed alphabet-ordering.
	//
	// This is what we want to happen:
	//     >>> x = "GCAGAGAG"
	//     >>> cut, period = factorize(x)
	//     >>> x[:cut], (right := x[cut:])
	//     ('GC', 'AGAGAG')
	//     >>> period  # right half period
	//     2
	//     >>> right[period:] == right[:-period]
	//     True
	//
	// This is how the local period lines up in the above example:
	//          GC | AGAGAG
	//     AGAGAGC = AGAGAGC
	// The length of this minimal repetition is 7, which is indeed the
	// period of the original string.

	var cut1, period1, cut2, period2, cut, period int
	cut1 = ucslib__lex_search(needle, &period1, false)
	cut2 = ucslib__lex_search(needle, &period2, true)

	// Take the later cut.
	if cut1 > cut2 {
		period = period1
		cut = cut1
	} else {
		period = period2
		cut = cut2
	}

	*return_period = period
	return cut
}

const (
	MAX_SHIFT       = 255 // UINT8_MAX
	TABLE_SIZE_BITS = 6
	TABLE_SIZE      = 1 << TABLE_SIZE_BITS
	TABLE_MASK      = TABLE_SIZE - 1
)

// ucslib_prework is the preprocessed needle of the Two-Way algorithm
// (STRINGLIB(prework)).
type ucslib_prework[T ucs] struct {
	needle      []T
	len_needle  int
	cut         int
	period      int
	gap         int
	is_periodic bool
	table       [TABLE_SIZE]uint8
}

// ucslib__preprocess preprocesses needle into p.
func ucslib__preprocess[T ucs](needle []T, p *ucslib_prework[T]) {
	len_needle := len(needle)
	p.needle = needle
	p.len_needle = len_needle
	p.cut = ucslib__factorize(needle, &p.period)
	p.is_periodic = slices.Equal(needle[:p.cut], needle[p.period:p.period+p.cut])
	if !p.is_periodic {
		// A lower bound on the period
		p.period = max(p.cut, len_needle-p.cut) + 1
	}
	// The gap between the last character and the previous
	// occurrence of an equivalent character (modulo TABLE_SIZE)
	p.gap = len_needle
	last := needle[len_needle-1] & TABLE_MASK
	for i := len_needle - 2; i >= 0; i-- {
		x := needle[i] & TABLE_MASK
		if x == last {
			p.gap = len_needle - 1 - i
			break
		}
	}
	// Fill up a compressed Boyer-Moore "Bad Character" table
	not_found_shift := min(len_needle, MAX_SHIFT)
	for i := 0; i < TABLE_SIZE; i++ {
		p.table[i] = uint8(not_found_shift)
	}
	for i := len_needle - not_found_shift; i < len_needle; i++ {
		shift := uint8(len_needle - 1 - i)
		p.table[needle[i]&TABLE_MASK] = shift
	}
}

// ucslib__two_way returns the index of the first needle of p in haystack,
// or -1: Crochemore and Perrin's (1991) Two-Way algorithm.
// See http://www-igm.univ-mlv.fr/~lecroq/string/node26.html#SECTION00260
func ucslib__two_way[T ucs](haystack []T, p *ucslib_prework[T]) int {
	len_haystack := len(haystack)
	len_needle := p.len_needle
	cut := p.cut
	period := p.period
	needle := p.needle
	// orochi: window_last and window are indexes into haystack.
	window_last := len_needle - 1
	haystack_end := len_haystack
	table := &p.table
	var window int

	gap := p.gap
	gap_jump_end := min(len_needle, cut+gap)
	if p.is_periodic {
		memory := 0
	periodicwindowloop:
		for window_last < haystack_end {
			for {
				shift := int(table[haystack[window_last]&TABLE_MASK])
				window_last += shift
				if shift == 0 {
					break
				}
				if window_last >= haystack_end {
					return -1
				}
			}
		no_shift:
			window = window_last - len_needle + 1
			i := max(cut, memory)
			for ; i < len_needle; i++ {
				if needle[i] != haystack[window+i] {
					if i < gap_jump_end {
						// Early right half mismatch: jump by gap.
						window_last += gap
					} else {
						// Late right half mismatch: jump by n (>gap)
						window_last += i - cut + 1
					}
					memory = 0
					continue periodicwindowloop
				}
			}
			for i = memory; i < cut; i++ {
				if needle[i] != haystack[window+i] {
					// Left half does not match.
					window_last += period
					memory = len_needle - period
					if window_last >= haystack_end {
						return -1
					}
					shift := int(table[haystack[window_last]&TABLE_MASK])
					if shift != 0 {
						// A mismatch has been identified to the right
						// of where i will next start, so we can jump
						// at least as far as if the mismatch occurred
						// on the first comparison.
						mem_jump := max(cut, memory) - cut + 1
						memory = 0
						window_last += max(shift, mem_jump)
						continue periodicwindowloop
					}
					goto no_shift
				}
			}
			// Found a match!
			return window
		}
	} else {
		period = max(gap, period)
	windowloop:
		for window_last < haystack_end {
			for {
				shift := int(table[haystack[window_last]&TABLE_MASK])
				window_last += shift
				if shift == 0 {
					break
				}
				if window_last >= haystack_end {
					return -1
				}
			}
			window = window_last - len_needle + 1
			i := cut
			for ; i < len_needle; i++ {
				if needle[i] != haystack[window+i] {
					if i < gap_jump_end {
						// Early right half mismatch: jump by gap.
						window_last += gap
					} else {
						// Late right half mismatch: jump by n (>gap)
						window_last += i - cut + 1
					}
					continue windowloop
				}
			}
			for i := 0; i < cut; i++ {
				if needle[i] != haystack[window+i] {
					// Left half does not match.
					window_last += period
					continue windowloop
				}
			}
			// Found a match!
			return window
		}
	}
	// Not found. Returning -1.
	return -1
}

// ucslib__two_way_find returns the index of the first needle in haystack,
// or -1.
func ucslib__two_way_find[T ucs](haystack []T, needle []T) int {
	var p ucslib_prework[T]
	ucslib__preprocess(needle, &p)
	return ucslib__two_way(haystack, &p)
}

// ucslib__two_way_count returns the number of needles in haystack, up to
// maxcount.
func ucslib__two_way_count[T ucs](haystack []T, needle []T, maxcount int) int {
	len_haystack := len(haystack)
	len_needle := len(needle)
	var p ucslib_prework[T]
	ucslib__preprocess(needle, &p)
	index, count := 0, 0
	for {
		result := ucslib__two_way(haystack[index:len_haystack], &p)
		if result == -1 {
			return count
		}
		count++
		if count == maxcount {
			return maxcount
		}
		index += result + len_needle
	}
}

// ucslib_default_find is the search of FASTSEARCH for short strings: the
// index of the first p in s (FAST_SEARCH), or the number of p in s up to
// maxcount (FAST_COUNT).
func ucslib_default_find[T ucs](s []T, p []T, maxcount int, mode int) int {
	n, m := len(s), len(p)
	w := n - m
	mlast := m - 1
	count := 0
	gap := mlast
	last := p[mlast]
	ss := s[mlast:]

	var mask uint64
	for i := 0; i < mlast; i++ {
		STRINGLIB_BLOOM_ADD(&mask, p[i])
		if p[i] == last {
			gap = mlast - i - 1
		}
	}
	STRINGLIB_BLOOM_ADD(&mask, last)

	for i := 0; i <= w; i++ {
		if ss[i] == last {
			// candidate match
			j := 0
			for ; j < mlast; j++ {
				if s[i+j] != p[j] {
					break
				}
			}
			if j == mlast {
				// got a match!
				if mode != FAST_COUNT {
					return i
				}
				count++
				if count == maxcount {
					return maxcount
				}
				i = i + mlast
				continue
			}
			// miss: check if next character is part of pattern
			if i+1 <= w && !STRINGLIB_BLOOM(mask, ss[i+1]) {
				i = i + m
			} else {
				i = i + gap
			}
		} else {
			// skip: check if next character is part of pattern
			if i+1 <= w && !STRINGLIB_BLOOM(mask, ss[i+1]) {
				i = i + m
			}
		}
	}
	if mode == FAST_COUNT {
		return count
	}
	return -1
}

// ucslib_adaptive_find is ucslib_default_find that switches to the Two-Way
// algorithm when it has matched many characters without a match.
func ucslib_adaptive_find[T ucs](s []T, p []T, maxcount int, mode int) int {
	n, m := len(s), len(p)
	w := n - m
	mlast := m - 1
	count := 0
	gap := mlast
	hits := 0
	var res int
	last := p[mlast]
	ss := s[mlast:]

	var mask uint64
	for i := 0; i < mlast; i++ {
		STRINGLIB_BLOOM_ADD(&mask, p[i])
		if p[i] == last {
			gap = mlast - i - 1
		}
	}
	STRINGLIB_BLOOM_ADD(&mask, last)

	for i := 0; i <= w; i++ {
		if ss[i] == last {
			// candidate match
			j := 0
			for ; j < mlast; j++ {
				if s[i+j] != p[j] {
					break
				}
			}
			if j == mlast {
				// got a match!
				if mode != FAST_COUNT {
					return i
				}
				count++
				if count == maxcount {
					return maxcount
				}
				i = i + mlast
				continue
			}
			hits += j + 1
			if hits > m/4 && w-i > 2000 {
				if mode == FAST_SEARCH {
					res = ucslib__two_way_find(s[i:n], p)
					if res == -1 {
						return -1
					}
					return res + i
				}
				res = ucslib__two_way_count(s[i:n], p, maxcount-count)
				return res + count
			}
			// miss: check if next character is part of pattern
			if i+1 <= w && !STRINGLIB_BLOOM(mask, ss[i+1]) {
				i = i + m
			} else {
				i = i + gap
			}
		} else {
			// skip: check if next character is part of pattern
			if i+1 <= w && !STRINGLIB_BLOOM(mask, ss[i+1]) {
				i = i + m
			}
		}
	}
	if mode == FAST_COUNT {
		return count
	}
	return -1
}

// ucslib_default_rfind returns the index of the last p in s, or -1.
func ucslib_default_rfind[T ucs](s []T, p []T, maxcount int, mode int) int {
	n, m := len(s), len(p)
	// create compressed boyer-moore delta 1 table
	var mask uint64
	mlast := m - 1
	skip := m - 1
	w := n - m

	// process pattern[0] outside the loop
	STRINGLIB_BLOOM_ADD(&mask, p[0])
	// process pattern[:0:-1]
	for i := mlast; i > 0; i-- {
		STRINGLIB_BLOOM_ADD(&mask, p[i])
		if p[i] == p[0] {
			skip = i - 1
		}
	}

	for i := w; i >= 0; i-- {
		if s[i] == p[0] {
			// candidate match
			j := mlast
			for ; j > 0; j-- {
				if s[i+j] != p[j] {
					break
				}
			}
			if j == 0 {
				// got a match!
				return i
			}
			// miss: check if previous character is part of pattern
			if i > 0 && !STRINGLIB_BLOOM(mask, s[i-1]) {
				i = i - m
			} else {
				i = i - skip
			}
		} else {
			// skip: check if previous character is part of pattern
			if i > 0 && !STRINGLIB_BLOOM(mask, s[i-1]) {
				i = i - m
			}
		}
	}
	return -1
}

// ucslib_count_char returns the number of p0 in s, up to maxcount.
func ucslib_count_char[T ucs](s []T, p0 T, maxcount int) int {
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == p0 {
			count++
			if count == maxcount {
				return maxcount
			}
		}
	}
	return count
}

// ucslib_count_char_no_maxcount returns the number of p0 in s.
// A specialized function of count_char that does not cut off at a maximum.
// As a result, the compiler is able to vectorize the loop.
func ucslib_count_char_no_maxcount[T ucs](s []T, p0 T) int {
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == p0 {
			count++
		}
	}
	return count
}

// ucslib_fastsearch is FASTSEARCH: with FAST_SEARCH the index of the first
// p in s, with FAST_RSEARCH that of the last, or -1; with FAST_COUNT the
// number of p in s up to maxcount, or -1 when p cannot be in s. orochi:
// one-byte code units have searches of their own (strsearch.go).
func ucslib_fastsearch[T ucs](s []T, p []T, maxcount int, mode int) int {
	var t T
	if unsafe.Sizeof(t) == 1 && len(p) > 0 {
		switch mode {
		case FAST_SEARCH:
			return indexStr(ucsString(s), ucsString(p))
		case FAST_RSEARCH:
			return lastIndexStr(ucsString(s), ucsString(p))
		}
		if len(s) < len(p) || maxcount == 0 {
			return -1
		}
		return countStr(ucsString(s), ucsString(p), maxcount)
	}
	return ucslib_fastsearch_units(s, p, maxcount, mode)
}

// ucslib_fastsearch_units is the FASTSEARCH of C, for all code units.
func ucslib_fastsearch_units[T ucs](s []T, p []T, maxcount int, mode int) int {
	n, m := len(s), len(p)
	if n < m || (mode == FAST_COUNT && maxcount == 0) {
		return -1
	}

	// look for special cases
	if m <= 1 {
		if m <= 0 {
			return -1
		}
		// use special case for 1-character strings
		if mode == FAST_SEARCH {
			return ucslib_find_char(s, p[0])
		} else if mode == FAST_RSEARCH {
			return ucslib_rfind_char(s, p[0])
		} else {
			if maxcount == maxSsize {
				return ucslib_count_char_no_maxcount(s, p[0])
			}
			return ucslib_count_char(s, p[0], maxcount)
		}
	}

	if mode != FAST_RSEARCH {
		if n < 2500 || (m < 100 && n < 30000) || m < 6 {
			return ucslib_default_find(s, p, maxcount, mode)
		} else if (m>>2)*3 < (n >> 2) {
			// 33% threshold, but don't overflow.
			// For larger problems where the needle isn't a huge
			// percentage of the size of the haystack, the relatively
			// expensive O(m) startup cost of the two-way algorithm
			// will surely pay off.
			if mode == FAST_SEARCH {
				return ucslib__two_way_find(s, p)
			}
			return ucslib__two_way_count(s, p, maxcount)
		} else {
			// To ensure that we have good worst-case behavior,
			// here's an adaptive version of the algorithm, where if
			// we match O(m) characters without any matches of the
			// entire needle, then we predict that the startup cost of
			// the two-way algorithm will probably be worth it.
			return ucslib_adaptive_find(s, p, maxcount, mode)
		}
	}
	// FAST_RSEARCH
	return ucslib_default_rfind(s, p, maxcount, mode)
}

// --- find.h -----------------------------------------------------------------

// ucslib_find returns offset plus the index of the first sub in str, or
// -1.
func ucslib_find[T ucs](str []T, sub []T, offset int) int {
	if len(sub) == 0 {
		return offset
	}
	pos := ucslib_fastsearch(str, sub, -1, FAST_SEARCH)
	if pos >= 0 {
		pos += offset
	}
	return pos
}

// ucslib_rfind returns offset plus the index of the last sub in str, or
// -1.
func ucslib_rfind[T ucs](str []T, sub []T, offset int) int {
	if len(sub) == 0 {
		return len(str) + offset
	}
	pos := ucslib_fastsearch(str, sub, -1, FAST_RSEARCH)
	if pos >= 0 {
		pos += offset
	}
	return pos
}

// ucslib_find_slice returns the index of the first sub in str[start:end],
// or -1.
func ucslib_find_slice[T ucs](str []T, sub []T, start, end int) int {
	return ucslib_find(str[start:end], sub, start)
}

// ucslib_rfind_slice returns the index of the last sub in str[start:end],
// or -1.
func ucslib_rfind_slice[T ucs](str []T, sub []T, start, end int) int {
	return ucslib_rfind(str[start:end], sub, start)
}

// --- count.h ----------------------------------------------------------------

// ucslib_count returns the number of sub in str, up to maxcount. orochi:
// C's str_len < 0 (start > len(str)) is the caller's: a []T has none.
func ucslib_count[T ucs](str []T, sub []T, maxcount int) int {
	str_len := len(str)
	if len(sub) == 0 {
		if str_len < maxcount {
			return str_len + 1
		}
		return maxcount
	}
	count := ucslib_fastsearch(str, sub, maxcount, FAST_COUNT)
	if count < 0 {
		return 0 // no match
	}
	return count
}

// --- split.h ----------------------------------------------------------------

// Overallocate the initial list to reduce the number of reallocs for small
// split sizes. Eg, "A A A A A A A A A A".split() (10 elements) has three
// resizes, to sizes 4, 8, then 16. Most observed string splits are for
// human text (roughly 11 words per line) and field delimited data (usually
// 1-10 fields). For large strings the split algorithms are bandwidth
// limited so increasing the preallocation likely will not improve things.
const MAX_PREALLOC = 12

// PREALLOC_SIZE is the preallocated length of the list of a split: 5
// splits gives 6 elements.
func PREALLOC_SIZE(maxsplit int) int {
	if maxsplit >= MAX_PREALLOC {
		return MAX_PREALLOC
	}
	return maxsplit + 1
}

// SPLIT_APPEND appends the str of data[left:right] to list. It returns -1
// with an exception set on error.
func SPLIT_APPEND[T ucs](ts *ThreadState, list *ListObject, data []T, left, right int) int {
	sub := STRINGLIB_NEW(data[left:right]).value()
	if PyList_Append(ts, list.value(), sub) != 0 {
		return -1
	}
	return 0
}

// SPLIT_ADD stores the str of data[left:right] as item *count of list,
// whose first PREALLOC_SIZE items were allocated as NULL, appending it once
// they are used up, and counts it. It returns -1 with an exception set on
// error.
func SPLIT_ADD[T ucs](ts *ThreadState, list *ListObject, data []T, left, right int, count *int) int {
	sub := STRINGLIB_NEW(data[left:right]).value()
	if *count < MAX_PREALLOC {
		PyList_SET_ITEM(list, *count, sub)
	} else {
		if PyList_Append(ts, list.value(), sub) != 0 {
			return -1
		}
	}
	*count++
	return 0
}

// FIX_PREALLOC_SIZE sets the size of list to count. Always force the list
// to the expected size.
func FIX_PREALLOC_SIZE(list *ListObject, count int) {
	list.ObItem = list.ObItem[:count] // Py_SET_SIZE(list, count)
}

// STRINGLIB_ISSPACE is Py_UNICODE_ISSPACE for a code unit.
func STRINGLIB_ISSPACE[T ucs](ch T) bool { return Py_UNICODE_ISSPACE(rune(ch)) }

// STRINGLIB_ISLINEBREAK is BLOOM_LINEBREAK for a code unit.
func STRINGLIB_ISLINEBREAK[T ucs](ch T) bool { return BLOOM_LINEBREAK(rune(ch)) }

// STRINGLIB_CHECK_EXACT is PyUnicode_CheckExact.
func STRINGLIB_CHECK_EXACT(v Value) bool { return PyUnicode_CheckExact(v) }

// ucslib_split_whitespace is str_obj.split(None, maxcount) of the code
// units str of str_obj.
func ucslib_split_whitespace[T ucs](ts *ThreadState, str_obj Value, str []T, maxcount int) Value {
	str_len := len(str)
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i, j := 0, 0
	for ; maxcount > 0; maxcount-- {
		for i < str_len && STRINGLIB_ISSPACE(str[i]) {
			i++
		}
		if i == str_len {
			break
		}
		j = i
		i++
		for i < str_len && !STRINGLIB_ISSPACE(str[i]) {
			i++
		}
		if j == 0 && i == str_len && STRINGLIB_CHECK_EXACT(str_obj) {
			/* No whitespace in str_obj, so just use it as list[0] */
			PyList_SET_ITEM(list, 0, str_obj)
			count++
			break
		}
		if SPLIT_ADD(ts, list, str, j, i, &count) < 0 {
			return NULL
		}
	}

	if i < str_len {
		/* Only occurs when maxcount was reached */
		/* Skip any remaining whitespace and copy to end of string */
		for i < str_len && STRINGLIB_ISSPACE(str[i]) {
			i++
		}
		if i != str_len {
			if SPLIT_ADD(ts, list, str, i, str_len, &count) < 0 {
				return NULL
			}
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	return list.value()
}

// ucslib_split_char is str_obj.split(ch, maxcount) of the code units str
// of str_obj.
func ucslib_split_char[T ucs](ts *ThreadState, str_obj Value, str []T, ch T, maxcount int) Value {
	str_len := len(str)
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i, j := 0, 0
	for j < str_len && maxcount > 0 {
		maxcount--
		for ; j < str_len; j++ {
			/* I found that using memchr makes no difference */
			if str[j] == ch {
				if SPLIT_ADD(ts, list, str, i, j, &count) < 0 {
					return NULL
				}
				j = j + 1
				i = j
				break
			}
		}
	}
	if count == 0 && STRINGLIB_CHECK_EXACT(str_obj) {
		/* ch not in str_obj, so just use str_obj as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else if i <= str_len {
		if SPLIT_ADD(ts, list, str, i, str_len, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	return list.value()
}

// ucslib_split is str_obj.split(sep, maxcount) of the code units str of
// str_obj and sep, or NULL with ValueError for an empty sep.
func ucslib_split[T ucs](ts *ThreadState, str_obj Value, str []T, sep []T, maxcount int) Value {
	str_len, sep_len := len(str), len(sep)
	count := 0

	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	} else if sep_len == 1 {
		return ucslib_split_char(ts, str_obj, str, sep[0], maxcount)
	}

	list := PyList_New(PREALLOC_SIZE(maxcount))

	i, j := 0, 0
	for ; maxcount > 0; maxcount-- {
		pos := ucslib_fastsearch(str[i:str_len], sep, -1, FAST_SEARCH)
		if pos < 0 {
			break
		}
		j = i + pos
		if SPLIT_ADD(ts, list, str, i, j, &count) < 0 {
			return NULL
		}
		i = j + sep_len
	}
	if count == 0 && STRINGLIB_CHECK_EXACT(str_obj) {
		/* No match in str_obj, so just use it as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else {
		if SPLIT_ADD(ts, list, str, i, str_len, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	return list.value()
}

// ucslib_rsplit_whitespace is str_obj.rsplit(None, maxcount) of the code
// units str of str_obj.
func ucslib_rsplit_whitespace[T ucs](ts *ThreadState, str_obj Value, str []T, maxcount int) Value {
	str_len := len(str)
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i := str_len - 1
	j := i
	for ; maxcount > 0; maxcount-- {
		for i >= 0 && STRINGLIB_ISSPACE(str[i]) {
			i--
		}
		if i < 0 {
			break
		}
		j = i
		i--
		for i >= 0 && !STRINGLIB_ISSPACE(str[i]) {
			i--
		}
		if j == str_len-1 && i < 0 && STRINGLIB_CHECK_EXACT(str_obj) {
			/* No whitespace in str_obj, so just use it as list[0] */
			PyList_SET_ITEM(list, 0, str_obj)
			count++
			break
		}
		if SPLIT_ADD(ts, list, str, i+1, j+1, &count) < 0 {
			return NULL
		}
	}

	if i >= 0 {
		/* Only occurs when maxcount was reached */
		/* Skip any remaining whitespace and copy to beginning of string */
		for i >= 0 && STRINGLIB_ISSPACE(str[i]) {
			i--
		}
		if i >= 0 {
			if SPLIT_ADD(ts, list, str, 0, i+1, &count) < 0 {
				return NULL
			}
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	if PyList_Reverse(ts, list.value()) < 0 {
		return NULL
	}
	return list.value()
}

// ucslib_rsplit_char is str_obj.rsplit(ch, maxcount) of the code units str
// of str_obj.
func ucslib_rsplit_char[T ucs](ts *ThreadState, str_obj Value, str []T, ch T, maxcount int) Value {
	str_len := len(str)
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i := str_len - 1
	j := i
	for i >= 0 && maxcount > 0 {
		maxcount--
		for ; i >= 0; i-- {
			if str[i] == ch {
				if SPLIT_ADD(ts, list, str, i+1, j+1, &count) < 0 {
					return NULL
				}
				i = i - 1
				j = i
				break
			}
		}
	}
	if count == 0 && STRINGLIB_CHECK_EXACT(str_obj) {
		/* ch not in str_obj, so just use str_obj as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else if j >= -1 {
		if SPLIT_ADD(ts, list, str, 0, j+1, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	if PyList_Reverse(ts, list.value()) < 0 {
		return NULL
	}
	return list.value()
}

// ucslib_rsplit is str_obj.rsplit(sep, maxcount) of the code units str of
// str_obj and sep, or NULL with ValueError for an empty sep.
func ucslib_rsplit[T ucs](ts *ThreadState, str_obj Value, str []T, sep []T, maxcount int) Value {
	str_len, sep_len := len(str), len(sep)
	count := 0

	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	} else if sep_len == 1 {
		return ucslib_rsplit_char(ts, str_obj, str, sep[0], maxcount)
	}

	list := PyList_New(PREALLOC_SIZE(maxcount))

	j := str_len
	for ; maxcount > 0; maxcount-- {
		pos := ucslib_fastsearch(str[:j], sep, -1, FAST_RSEARCH)
		if pos < 0 {
			break
		}
		if SPLIT_ADD(ts, list, str, pos+sep_len, j, &count) < 0 {
			return NULL
		}
		j = pos
	}
	if count == 0 && STRINGLIB_CHECK_EXACT(str_obj) {
		/* No match in str_obj, so just use it as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else {
		if SPLIT_ADD(ts, list, str, 0, j, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	if PyList_Reverse(ts, list.value()) < 0 {
		return NULL
	}
	return list.value()
}

// ucslib_splitlines is str_obj.splitlines(keepends) of the code units str
// of str_obj.
func ucslib_splitlines[T ucs](ts *ThreadState, str_obj Value, str []T, keepends bool) Value {
	/* This does not use the preallocated list because splitlines is
	   usually run with hundreds of newlines.  The overhead of
	   switching between PyList_SET_ITEM and append causes about a
	   2-3% slowdown for that common case.  A smarter implementation
	   could move the if check out, so the SET_ITEMs are done first
	   and the appends only done when the prealloc buffer is full.
	   That's too much work for little gain.*/
	str_len := len(str)
	list := PyList_New(0)

	for i, j := 0, 0; i < str_len; {
		/* Find a line and append it */
		for i < str_len && !STRINGLIB_ISLINEBREAK(str[i]) {
			i++
		}

		/* Skip the line break reading CRLF as one line break */
		eol := i
		if i < str_len {
			if str[i] == '\r' && i+1 < str_len && str[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			if keepends {
				eol = i
			}
		}
		if j == 0 && eol == str_len && STRINGLIB_CHECK_EXACT(str_obj) {
			/* No linebreak in str_obj, so just use it as list[0] */
			if PyList_Append(ts, list.value(), str_obj) != 0 {
				return NULL
			}
			break
		}
		if SPLIT_APPEND(ts, list, str, j, eol) < 0 {
			return NULL
		}
		j = i
	}
	return list.value()
}

// --- partition.h ------------------------------------------------------------

// ucslib_partition is str_obj.partition(sep_obj) of their code units str
// and sep.
func ucslib_partition[T ucs](ts *ThreadState, str_obj Value, str []T, sep_obj Value, sep []T) Value {
	str_len, sep_len := len(str), len(sep)
	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	}

	out := PyTuple_New(3)

	pos := ucslib_fastsearch(str, sep, -1, FAST_SEARCH)

	if pos < 0 {
		out.ObItem[0] = str_obj
		empty := unicode_empty.value() // STRINGLIB_GET_EMPTY()
		out.ObItem[1] = empty
		out.ObItem[2] = empty
		return valueOf(out)
	}

	out.ObItem[0] = STRINGLIB_NEW(str[:pos]).value()
	out.ObItem[1] = sep_obj
	pos += sep_len
	out.ObItem[2] = STRINGLIB_NEW(str[pos:str_len]).value()
	return valueOf(out)
}

// ucslib_rpartition is str_obj.rpartition(sep_obj) of their code units str
// and sep.
func ucslib_rpartition[T ucs](ts *ThreadState, str_obj Value, str []T, sep_obj Value, sep []T) Value {
	str_len, sep_len := len(str), len(sep)
	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	}

	out := PyTuple_New(3)

	pos := ucslib_fastsearch(str, sep, -1, FAST_RSEARCH)

	if pos < 0 {
		empty := unicode_empty.value() // STRINGLIB_GET_EMPTY()
		out.ObItem[0] = empty
		out.ObItem[1] = empty
		out.ObItem[2] = str_obj
		return valueOf(out)
	}

	out.ObItem[0] = STRINGLIB_NEW(str[:pos]).value()
	out.ObItem[1] = sep_obj
	pos += sep_len
	out.ObItem[2] = STRINGLIB_NEW(str[pos:str_len]).value()
	return valueOf(out)
}

// --- replace.h --------------------------------------------------------------

// ucslib_replace_1char_inplace replaces u1 with u2 in s, up to maxcount
// times, starting with s[0], which is u1.
func ucslib_replace_1char_inplace[T ucs](s []T, u1, u2 rune, maxcount int) {
	// orochi: s and end are indexes into s.
	end := len(s)
	i := 0
	s[i] = T(u2)
	for {
		maxcount--
		if maxcount == 0 {
			return
		}
		i++
		if i == end {
			return
		}
		// Find the next character to be replaced.
		// If it occurs often, it is faster to scan for it using an inline
		// loop. If it occurs seldom, it is faster to scan for it using a
		// function call; the overhead of the function call is amortized
		// across the many characters that call covers. We start with an
		// inline loop and use a heuristic to determine whether to fall back
		// to a function call.
		if rune(s[i]) != u1 {
			attempts := 10
			// search u1 in a dummy loop
			for {
				i++
				if i == end {
					return
				}
				if rune(s[i]) == u1 {
					break
				}
				attempts--
				if attempts == 0 {
					// if u1 was not found for attempts iterations,
					// use FASTSEARCH() or memchr()
					ch1 := T(u1)
					i++
					k := ucslib_find_char(s[i:end], ch1)
					if k < 0 {
						return
					}
					i += k
					// restart the dummy loop
					break
				}
			}
		}
		s[i] = T(u2)
	}
}

// --- repr.h -----------------------------------------------------------------

// ucslib_repr writes repr(unicode) with the quote quote to odata, which
// holds its code units.
func ucslib_repr[T ucs](unicode *StrObject, quote rune, odata []T) {
	isize := PyUnicode_GET_LENGTH(unicode)
	idata := unicode.data
	ikind := PyUnicode_KIND(unicode)
	// orochi: o indexes odata (C's odata++).
	o := 0
	put := func(ch rune) {
		odata[o] = T(ch)
		o++
	}

	put(quote)
	for i := 0; i < isize; i++ {
		ch := PyUnicode_READ(ikind, idata, i)

		// Escape quotes and backslashes
		if (ch == quote) || (ch == '\\') {
			put('\\')
			put(ch)
			continue
		}

		// Map special whitespace to '\t', \n', '\r'
		if ch == '\t' {
			put('\\')
			put('t')
		} else if ch == '\n' {
			put('\\')
			put('n')
		} else if ch == '\r' {
			put('\\')
			put('r')
		} else if ch < ' ' || ch == 0x7F {
			// Map non-printable US ASCII to '\xhh'
			put('\\')
			put('x')
			put(rune(Py_hexdigits[(ch>>4)&0x000F]))
			put(rune(Py_hexdigits[ch&0x000F]))
		} else if ch < 0x7F {
			// Copy ASCII characters as-is
			put(ch)
		} else {
			// Non-ASCII characters

			// Map Unicode whitespace and control characters
			// (categories Z* and C* except ASCII space)
			if !Py_UNICODE_ISPRINTABLE(ch) {
				put('\\')
				// Map 8-bit characters to '\xhh'
				if ch <= 0xff {
					put('x')
					put(rune(Py_hexdigits[(ch>>4)&0x000F]))
					put(rune(Py_hexdigits[ch&0x000F]))
				} else if ch <= 0xffff {
					// Map 16-bit characters to '\uxxxx'
					put('u')
					put(rune(Py_hexdigits[(ch>>12)&0xF]))
					put(rune(Py_hexdigits[(ch>>8)&0xF]))
					put(rune(Py_hexdigits[(ch>>4)&0xF]))
					put(rune(Py_hexdigits[ch&0xF]))
				} else {
					// Map 21-bit characters to '\U00xxxxxx'
					put('U')
					put(rune(Py_hexdigits[(ch>>28)&0xF]))
					put(rune(Py_hexdigits[(ch>>24)&0xF]))
					put(rune(Py_hexdigits[(ch>>20)&0xF]))
					put(rune(Py_hexdigits[(ch>>16)&0xF]))
					put(rune(Py_hexdigits[(ch>>12)&0xF]))
					put(rune(Py_hexdigits[(ch>>8)&0xF]))
					put(rune(Py_hexdigits[(ch>>4)&0xF]))
					put(rune(Py_hexdigits[ch&0xF]))
				}
			} else {
				// Copy characters as-is
				put(ch)
			}
		}
	}
	odata[o] = T(quote)
}
