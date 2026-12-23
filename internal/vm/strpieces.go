// The pieces of strings of one-byte code units (orochi's own): slices, and the
// splits of Objects/stringlib/split.h (stringlib.go) for such strings, which
// make the same objects with less work for each piece.

package vm

import (
	"math/bits"
	"slices"
	"strings"
	"unsafe"
)

// newStrPiece returns the str of the characters of data, a copy. ascii is
// whether the string that data comes from is ASCII; if it is not, the piece
// can be.
func newStrPiece(data string, ascii bool) *StrObject {
	n := len(data)
	if n <= 1 {
		if n == 0 {
			return unicode_empty
		}
		return latin1[data[0]]
	}
	if n > strInlineSize {
		ascii = ascii || ucs1lib_find_max_char(ucsSlice[uint8](data)) < 128
		if n > strInlineMost {
			return newStrData(strings.Clone(data), PyUnicode_1BYTE_KIND, ascii)
		}
		s := newStrRoom(n)
		s.ObType = &PyUnicode_Type
		s.hash = -1
		s.kind = PyUnicode_1BYTE_KIND
		s.ascii = ascii
		to := (*byte)(unsafe.Pointer(&s.inlineData[0]))
		s.data = unsafe.String(to, n)
		copy(unsafe.Slice(to, n), data)
		return s
	}
	// Up to three words, the last of which can overlap the one before.
	p := unsafe.Pointer(unsafe.StringData(data))
	s := &StrObject{Object: Object{ObType: &PyUnicode_Type}, hash: -1, kind: PyUnicode_1BYTE_KIND}
	to := unsafe.Pointer(&s.inlineData[0])
	s.data = unsafe.String((*byte)(to), n)
	var all uint64 // the bits of all characters
	if n >= 8 {
		all = wordAt(p, 0)
		putWord(to, 0, all)
		if n > 16 {
			w := wordAt(p, 8)
			putWord(to, 8, w)
			all |= w
		}
		w := wordAt(p, n-8)
		putWord(to, n-8, w)
		all |= w
	} else {
		all = shortWord(p, n)
		putWord(to, 0, all)
	}
	s.ascii = all&wordHighs == 0
	return s
}

// asciiPiece returns the str of the n characters from start on of the ASCII str
// self, a copy: n is from 1 to strInlineSize, and self has them.
func asciiPiece(self *StrObject, start, n int) *StrObject {
	p := unsafe.Add(unsafe.Pointer(unsafe.StringData(self.data)), start)
	if n == 1 {
		return latin1[*(*uint8)(p)]
	}
	s := &StrObject{Object: Object{ObType: &PyUnicode_Type}, hash: -1, kind: PyUnicode_1BYTE_KIND, ascii: true}
	to := unsafe.Pointer(&s.inlineData[0])
	s.data = unsafe.String((*byte)(to), n)
	switch {
	case n > 8:
		if n > 16 {
			putWord(to, 8, wordAt(p, 8))
		}
		w := wordAt(p, n-8)
		putWord(to, 0, wordAt(p, 0))
		putWord(to, n-8, w)
	case start+8 <= len(self.data):
		putWord(to, 0, wordAt(p, 0)&(^uint64(0)>>(uint(8-n)*8&63)))
	default:
		putWord(to, 0, shortWord(p, n))
	}
	return s
}

// dataInside reports whether the characters of s are in its object. Only then
// inlineData holds characters.
func (s *StrObject) dataInside() bool {
	return unsafe.Pointer(unsafe.StringData(s.data)) == unsafe.Pointer(&s.inlineData[0])
}

// strMemory returns the size in bytes of the memory that s keeps for its
// characters: more than they are when s is a part of another str
// (newStrPart), or has room for a concatenation.
func strMemory(s *StrObject) int {
	if s.cat == catShared {
		return int(catBufOf(s).capBytes)
	}
	if s.isPart() {
		return int(s.inlineData[0])
	}
	return len(s.data)
}

// isPart reports whether s has the note of the memory that it keeps.
func (s *StrObject) isPart() bool {
	if s.dataInside() || s.inlineData[0] == 0 {
		return false
	}
	framestressCheckPart(s)
	return true
}

// noteMemory makes the note in s, a new str whose characters are in memory
// bytes that another object made.
func (s *StrObject) noteMemory(memory int) {
	if memory != len(s.data) && !s.dataInside() {
		s.inlineData[0] = uint64(memory)
		framestressCheckPart(s)
	}
}

// copyFits reports whether a copy of n bytes, made to free larger memory, is
// within the memory limit.
func copyFits(n int) bool { return n < memLargeAlloc || !allocTooLarge(n) }

// newStrPart returns the str of the n characters from start on of the ASCII str
// self, more than strInlineSize. It shares the memory of self when it needs at
// least half of what self keeps, and is a copy otherwise: a small part of a
// large text does not keep the text. As the size of the memory goes with each
// part, the parts of parts do not keep more either, and a loop of s = s[1:]
// copies only each time that s has half of the length.
// A copy that the memory limit does not allow is not made: the str shares then.
func newStrPart(self *StrObject, start, n int) *StrObject {
	data := self.data[start : start+n]
	memory := strMemory(self)
	if n < memory/2 && copyFits(n) {
		return newStrPiece(data, true)
	}
	s := newStrData(data, PyUnicode_1BYTE_KIND, true)
	s.noteMemory(memory)
	return s
}

// strPieces collects the pieces of a split in a list, as SPLIT_ADD does.
type strPieces struct {
	ts    *ThreadState
	list  *ListObject
	count int
	data  string
	ascii bool
}

// add appends the str of data[left:right].
func (l *strPieces) add(left, right int) bool {
	if right-left >= memLargeAlloc && largeRefused(l.ts, right-left) {
		return false
	}
	piece := newStrPiece(l.data[left:right], l.ascii).value()
	if l.count < len(l.list.ObItem) && l.count < MAX_PREALLOC {
		l.list.ObItem[l.count] = piece
	} else if PyList_Append(l.ts, l.list.value(), piece) != 0 {
		return false
	}
	l.count++
	return true
}

// addWhole makes self, in which nothing was found, the only item.
func (l *strPieces) addWhole(self *StrObject) {
	l.list.ObItem[0] = self.value()
	l.count = 1
}

// finish returns the list, in the order of the string if it was split from the
// right.
func (l *strPieces) finish(reversed bool) Value {
	l.list.ObItem = l.list.ObItem[:l.count] // FIX_PREALLOC_SIZE
	if reversed {
		slices.Reverse(l.list.ObItem)
	}
	return l.list.value()
}

// strSplitWhitespace is ucslib_split_whitespace of one-byte characters.
func strSplitWhitespace(ts *ThreadState, self *StrObject, maxcount int) Value {
	s := self.data
	l := strPieces{ts: ts, list: PyList_New(PREALLOC_SIZE(maxcount)), data: s, ascii: self.ascii}
	i := 0
	for ; maxcount > 0; maxcount-- {
		for i < len(s) && latin1Tests[s[i]]&AOTIsSpace != 0 {
			i++
		}
		if i == len(s) {
			break
		}
		j := i
		i++
		for i < len(s) && latin1Tests[s[i]]&AOTIsSpace == 0 {
			i++
		}
		if j == 0 && i == len(s) && self.ObType == &PyUnicode_Type {
			l.addWhole(self)
			break
		}
		if !l.add(j, i) {
			return NULL
		}
	}
	// What is left when maxcount was reached, without the space before it.
	for i < len(s) && latin1Tests[s[i]]&AOTIsSpace != 0 {
		i++
	}
	if i < len(s) && !l.add(i, len(s)) {
		return NULL
	}
	return l.finish(false)
}

// strRSplitWhitespace is ucslib_rsplit_whitespace of one-byte characters.
func strRSplitWhitespace(ts *ThreadState, self *StrObject, maxcount int) Value {
	s := self.data
	l := strPieces{ts: ts, list: PyList_New(PREALLOC_SIZE(maxcount)), data: s, ascii: self.ascii}
	i := len(s) // the end of what is left
	for ; maxcount > 0; maxcount-- {
		for i > 0 && latin1Tests[s[i-1]]&AOTIsSpace != 0 {
			i--
		}
		if i == 0 {
			break
		}
		j := i
		i--
		for i > 0 && latin1Tests[s[i-1]]&AOTIsSpace == 0 {
			i--
		}
		if j == len(s) && i == 0 && self.ObType == &PyUnicode_Type {
			l.addWhole(self)
			break
		}
		if !l.add(i, j) {
			return NULL
		}
	}
	for i > 0 && latin1Tests[s[i-1]]&AOTIsSpace != 0 {
		i--
	}
	if i > 0 && !l.add(0, i) {
		return NULL
	}
	return l.finish(true)
}

// strSplit is ucslib_split of one-byte characters, for a sep that is not empty.
func strSplit(ts *ThreadState, self *StrObject, sep string, maxcount int) Value {
	s := self.data
	l := strPieces{ts: ts, list: PyList_New(PREALLOC_SIZE(maxcount)), data: s, ascii: self.ascii}
	i := 0 // the start of the piece
	if len(sep) == 1 {
		p := unsafe.Pointer(unsafe.StringData(s))
		pattern := uint64(sep[0]) * wordOnes
		for at := 0; at < len(s) && maxcount > 0; at += 8 {
			var found uint64
			if rest := len(s) - at; rest >= 8 {
				found = wordZerosExact(wordAt(p, at) ^ pattern)
			} else {
				found = wordZerosExact(shortWord(unsafe.Add(p, at), rest)^pattern) & (1<<(uint(rest)*8&63) - 1)
			}
			for ; found != 0 && maxcount > 0; found &= found - 1 {
				j := at + bits.TrailingZeros64(found)>>3
				if !l.add(i, j) {
					return NULL
				}
				i = j + 1
				maxcount--
			}
		}
	} else {
		var places [16]int
		m := newStrMatches(s, sep, 0)
		for maxcount > 0 {
			n := m.fill(places[:min(len(places), maxcount)])
			for _, k := range places[:n] {
				if !l.add(i, k) {
					return NULL
				}
				i = k + len(sep)
			}
			if n < len(places) {
				break
			}
			maxcount -= n
		}
	}
	if l.count == 0 && self.ObType == &PyUnicode_Type {
		l.addWhole(self)
	} else if !l.add(i, len(s)) {
		return NULL
	}
	return l.finish(false)
}

// strRSplit is ucslib_rsplit of one-byte characters, for a sep that is not
// empty.
func strRSplit(ts *ThreadState, self *StrObject, sep string, maxcount int) Value {
	s := self.data
	l := strPieces{ts: ts, list: PyList_New(PREALLOC_SIZE(maxcount)), data: s, ascii: self.ascii}
	j := len(s) // the end of the piece
	for ; maxcount > 0; maxcount-- {
		k := lastIndexStr(s[:j], sep)
		if k < 0 {
			break
		}
		if !l.add(k+len(sep), j) {
			return NULL
		}
		j = k
	}
	if l.count == 0 && self.ObType == &PyUnicode_Type {
		l.addWhole(self)
	} else if !l.add(0, j) {
		return NULL
	}
	return l.finish(true)
}

// lineEnd returns the index of the first line break in s from i on, or len(s),
// for one-byte characters. Most lines have no other control characters: eight
// characters without one are passed at once.
func lineEnd(s string, i int) int {
	p := unsafe.Pointer(unsafe.StringData(s))
	for i < len(s) {
		if len(s)-i >= 8 {
			w := wordAt(p, i)
			// The characters below U+0020 and those from U+0080 on.
			if t := ((w - 0x20*wordOnes) | w) & wordHighs; t == 0 {
				i += 8
				continue
			}
		}
		for end := min(i+8, len(s)); i < end; i++ {
			if c := s[i]; c < 0x20 && ascii_linebreak[c] != 0 || c == 0x85 {
				return i
			}
		}
	}
	return i
}

// strSplitlines is ucslib_splitlines of one-byte characters.
func strSplitlines(ts *ThreadState, self *StrObject, keepends bool) Value {
	s := self.data
	list := PyList_New(0)
	for i, j := 0, 0; i < len(s); j = i {
		i = lineEnd(s, i)
		eol := i
		if i < len(s) {
			if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			i++
			if keepends {
				eol = i
			}
		}
		var line *StrObject
		if j == 0 && eol == len(s) && self.ObType == &PyUnicode_Type {
			line = self
		} else if eol-j >= memLargeAlloc && largeRefused(ts, eol-j) {
			return NULL
		} else {
			line = newStrPiece(s[j:eol], self.ascii)
		}
		if PyList_Append(ts, list.value(), line.value()) != 0 {
			return NULL
		}
	}
	return list.value()
}

// putStr copies s, which is not empty, to offset at of the memory at to, and
// returns the offset after it. Most pieces are short: two words that can
// overlap are less work than a call of memmove.
func putStr(to unsafe.Pointer, at int, s string) int {
	n := len(s)
	from := unsafe.Pointer(unsafe.StringData(s))
	switch {
	case n > 16:
		copy(unsafe.Slice((*byte)(unsafe.Add(to, at)), n), s)
	case n >= 8:
		w := wordAt(from, n-8)
		putWord(to, at, wordAt(from, 0))
		putWord(to, at+n-8, w)
	case n >= 4:
		w := halfAt(from, n-4)
		putHalf(to, at, uint32(halfAt(from, 0)))
		putHalf(to, at+n-4, uint32(w))
	default:
		for i := range n {
			*(*byte)(unsafe.Add(to, at+i)) = s[i]
		}
	}
	return at + n
}

// strJoin is the join of items, two or more or one of a subclass, with sep (nil
// for one item), when all are strs and the result is not large. It returns nil
// for everything else and all errors: _PyUnicode_JoinArray goes on.
func strJoin(sep *StrObject, items []Value) *StrObject {
	between, kind, ascii, mixed := "", uint8(PyUnicode_1BYTE_KIND), true, false
	n := 0 // characters
	if len(items) > 1 && len(sep.data) != 0 {
		between, kind, ascii = sep.data, sep.kind, sep.ascii
		n = PyUnicode_GET_LENGTH(sep) * (len(items) - 1)
	}
	for i := range items {
		if !PyUnicode_Check(items[i]) {
			return nil
		}
		s := asStr(items[i])
		if s.kind != kind {
			mixed = true
			kind = max(kind, s.kind)
		}
		ascii = ascii && s.ascii
		if n += PyUnicode_GET_LENGTH(s); n >= memLargeAlloc/4 {
			return nil // the checks of PyUnicode_New
		}
	}
	if n == 0 || n >= memLargeAlloc/4 {
		return nil
	}
	res := newStrAlloc(n, int(kind), ascii)
	to, at := unsafe.Pointer(unsafe.StringData(res.data)), 0
	if mixed {
		for i := range items {
			if i > 0 && between != "" {
				at = putStrWide(res, at, sep)
			}
			at = putStrWide(res, at, asStr(items[i]))
		}
		return res
	}
	for i := range items {
		if i > 0 && between != "" {
			at = putStr(to, at, between)
		}
		if s := asStr(items[i]).data; s != "" {
			at = putStr(to, at, s)
		}
	}
	return res
}

// putStrWide copies the characters of s to offset at of the characters of res,
// whose kind is that of s or wider, and returns the offset after them.
func putStrWide(res *StrObject, at int, s *StrObject) int {
	n := PyUnicode_GET_LENGTH(s)
	if n == 0 {
		return at
	}
	if s.kind == res.kind {
		putStr(unsafe.Pointer(unsafe.StringData(res.data)), at*int(s.kind), s.data)
	} else {
		_PyUnicode_FastCopyCharacters(res, at, s, 0, n)
	}
	return at + n
}

// widenUnits copies the code units from to to, which has as many.
func widenUnits[To, From ucs](to []To, from []From) {
	to = to[:len(from)]
	for i, c := range from {
		to[i] = To(c)
	}
}

// strReplace is replace of one-byte characters: self with up to maxcount (more
// than 0) old, which is not empty, replaced by new. i is the index of the first
// old in self, or below 0. done is false when the result would be too long:
// replace goes on.
func strReplace(ts *ThreadState, self, old, new *StrObject, maxcount, i int) (res *StrObject, done bool) {
	s, from, to := self.data, old.data, new.data
	if i < 0 {
		return asStr(unicode_result_unchanged(self.value())), true
	}
	// Without the only characters that are not ASCII the result can be.
	mayshrink := !self.ascii && !old.ascii && new.ascii
	maxchar := max(PyUnicode_MAX_CHAR_VALUE(self), PyUnicode_MAX_CHAR_VALUE(new))
	if len(from) == 1 && len(to) == 1 && maxcount >= len(s) {
		if res = PyUnicode_New(ts, len(s), maxchar); res == nil {
			return nil, true
		}
		replaceChar(unsafe.Pointer(unsafe.StringData(res.data)), s, from[0], to[0])
	} else {
		// When there are more places than room for them, the second pass
		// finds them again.
		var places [16]int
		places[0] = i
		n := 1
		if len(s) <= 64 {
			// Few matches: a strMatches is not worth its beginning.
			for i += len(from); n < min(len(places), maxcount); n++ {
				k := indexStr(s[i:], from)
				if k < 0 {
					break
				}
				places[n] = i + k
				i += k + len(from)
			}
		}
		if n < maxcount && (n == len(places) || len(s) > 64) {
			m := newStrMatches(s, from, places[n-1]+len(from))
			n += m.fill(places[n:min(len(places), maxcount)])
			var others [16]int
			for more := n; more == len(places) && n < maxcount; n += more {
				more = m.fill(others[:min(len(others), maxcount-n)])
			}
		}
		if len(to) > len(from) && len(to)-len(from) > (maxSsize-len(s))/n {
			return nil, false // the general way raises the error
		}
		size := len(s) + n*(len(to)-len(from))
		if size == 0 {
			return unicode_empty, true
		}
		if res = PyUnicode_New(ts, size, maxchar); res == nil {
			return nil, true
		}
		data, at, start := unsafe.Pointer(unsafe.StringData(res.data)), 0, 0
		for {
			for _, i := range places[:min(n, len(places))] {
				if i > start {
					at = putStr(data, at, s[start:i])
				}
				if to != "" {
					at = putStr(data, at, to)
				}
				start = i + len(from)
			}
			if n -= len(places); n <= 0 {
				break
			}
			// start is where the search went on.
			m := newStrMatches(s, from, start)
			m.fill(places[:min(n, len(places))])
		}
		if start < len(s) {
			putStr(data, at, s[start:])
		}
	}
	if mayshrink {
		unicode_adjust_maxchar(ts, &res)
	}
	return res, true
}

// replaceChar writes the characters of s to out, which has room for them and for
// eight at least, with to for each from.
func replaceChar(out unsafe.Pointer, s string, from, to byte) {
	in := unsafe.Pointer(unsafe.StringData(s))
	pattern, change := uint64(from)*wordOnes, uint64(from^to)*wordOnes
	if len(s) < 8 {
		// Both kinds of objects have room for a word.
		w := shortWord(in, len(s))
		hits := wordZerosExact(w^pattern) & (1<<(uint(len(s))*8&63) - 1)
		putWord(out, 0, w^(hits>>7*0xff)&change)
		return
	}
	for i := 0; i < len(s); i += 8 {
		i = min(i, len(s)-8) // the last eight, some of them again
		w := wordAt(in, i)
		putWord(out, i, w^(wordZerosExact(w^pattern)>>7*0xff)&change)
	}
}

// strChars writes the characters of s to items, which is as long. It returns
// how many it wrote: fewer than all with SystemError set, when the next one is
// no character (see unicode_char).
func strChars(ts *ThreadState, s *StrObject, items []Value) int {
	if s.kind == PyUnicode_1BYTE_KIND {
		data := s.data[:len(items)]
		for i := range items {
			items[i] = latin1[data[i]].value()
		}
		return len(items)
	}
	for i := range items {
		char := unicode_char(ts, PyUnicode_READ_CHAR(s, i))
		if char == nil {
			return i
		}
		items[i] = char.value()
	}
	return len(items)
}
