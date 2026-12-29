package vm

import (
	"cmp"
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
	"unsafe"
)

// This file has no counterpart in C. A stable sort has one result, however it
// is found, so where a comparison of the keys runs no Python code and cannot
// fail, list.sort need not compare them one pair at a time through a
// function, as C's merge sort in listobject.go does. Here the keys become
// words of 64 bits whose order is that of the keys: ints and floats become
// one word, a str one for every few characters, a tuple those of its items.
// Items that have the same first word are sorted by the second, and so on.
//
// sortByWords gives up, and changes nothing, for keys of other types, of
// mixed types and for NaN: the merge sort compares those, with the errors
// and the calls of __lt__ that they have in CPython.

// sortWord is an item of the sort: a word of its key, and where the item is
// in the list.
type sortWord struct {
	key uint64
	at  uint32
}

// wordSort is the state of one sort.
type wordSort struct {
	words []sortWord
	room  []sortWord // as long as words
	keys  []Value
	steps int // that sort has begun and not ended

	// Memory for short lists.
	small   [2 * wordSortSmall]sortWord
	numbers [4 * wordSortSmall]uint64
}

const (
	// wordSortMin is the length from which sorting by words pays.
	wordSortMin = 16
	// wordSortMax is the length up to which a place fits in a sortWord, and
	// the size of the words in an int.
	wordSortMax = min(math.MaxInt32, math.MaxInt/64)
	// wordSortSmall is the length up to which a sort needs no memory of its
	// own.
	wordSortSmall = 64
	// wordSortInsert is the length up to which insertion sorts.
	wordSortInsert = 20
	// wordSortDepth is the deepest nesting of tuples whose items are sorted
	// by words.
	wordSortDepth = 4
	// wordSortSteps is how many words of a key are looked at. Keys that have so
	// many in common are for the merge sort: each step is a call inside that of
	// the step before, and a pass over all the keys that are left, which takes
	// longer than comparing them when they differ late.
	wordSortSteps = 16
)

// wordPath says which part of the keys a step sorts by: the item number
// items[0] of the key, a tuple, of that the item number items[1], and so on.
type wordPath struct {
	items [wordSortDepth]int
	n     int
}

// sortByWords sorts items, stably and in place, by keys, or by themselves when
// keys is nil. It reports false, and has changed nothing, when their order is
// for the merge sort to find.
func sortByWords(ts *ThreadState, items, keys []Value, reverse bool) bool {
	n := len(items)
	if n < wordSortMin || n > wordSortMax {
		return false
	}
	self := keys == nil
	if self {
		keys = items
	}
	numbers := false
	switch o := keys[0].O; {
	case o == smallIntObject || o == floatObject:
		numbers = true
	case o.ObType == &PyUnicode_Type || o.ObType == &PyTuple_Type:
	default:
		return false
	}
	if !lacksOrder(keys) {
		return false
	}
	s := ts.wordSort
	if s == nil {
		s = new(wordSort)
	}
	ts.wordSort = nil
	s.keys = keys
	ok, done := true, false
	if numbers {
		ok, done = s.sortNumbers(items, self, reverse)
	}
	if ok && !done {
		ok = s.sortKeys(items, reverse)
	}
	s.words, s.room, s.keys, s.steps = nil, nil, nil, 0
	ts.wordSort = s
	return ok
}

// sortKeys sorts items by the keys, of any of the types.
func (s *wordSort) sortKeys(items []Value, reverse bool) bool {
	n := len(items)
	if n <= wordSortSmall {
		s.words, s.room = s.small[:n], s.small[n:]
	} else {
		if allocTooLarge(2 * n * int(unsafe.Sizeof(sortWord{}))) {
			return false // the merge sort needs less memory
		}
		both := make([]sortWord, 2*n)
		s.words, s.room = both[:n], both[n:]
	}
	for i := range s.words {
		s.words[i].at = place(i, n, reverse)
	}
	if !s.sort(0, n, wordPath{}) {
		return false
	}
	old := s.oldItems(items)
	if old == nil {
		return false
	}
	if reverse {
		slices.Reverse(s.words)
	}
	for i := range items {
		items[i] = old[s.words[i].at]
	}
	return true
}

// place returns which of n items is the one number i of those that are to be
// sorted. C reverses the list for a reverse sort, sorts it and reverses the
// result, which keeps equal items in their order.
func place(i, n int, reverse bool) uint32 {
	if reverse {
		i = n - 1 - i
	}
	return uint32(i)
}

// lacksOrder reports whether the keys go up and down as those in no order do.
// It compares some neighbours. The merge sort finds the runs of keys that are
// in order already, and has little to do then.
func lacksOrder(keys []Value) bool {
	const samples = 16
	up, down, last := 0, 0, len(keys)-1
	for i := range samples {
		j := i * last / samples
		c, ok := compareKeys(keys[j], keys[j+1], 0)
		if !ok {
			return false
		}
		if c < 0 {
			up++
		} else if c > 0 {
			down++
		}
	}
	return up > 1 && down > 1
}

// compareKeys compares keys that sortByWords sorts. ok is false for others.
func compareKeys(a, b Value, depth int) (c int, ok bool) {
	switch {
	case a.O == smallIntObject:
		return cmp.Compare(int64(a.N), int64(b.N)), b.O == smallIntObject
	case a.O == floatObject:
		x, y := math.Float64frombits(a.N), math.Float64frombits(b.N)
		return cmp.Compare(x, y), b.O == floatObject && x == x && y == y
	case a.O.ObType != b.O.ObType:
		return 0, false
	case a.O.ObType == &PyUnicode_Type:
		return unicode_compare(asStr(a), asStr(b)), true
	case a.O.ObType == &PyTuple_Type && depth < wordSortDepth:
		x, y := asTuple(a).ObItem, asTuple(b).ObItem
		for i := range min(len(x), len(y)) {
			if c, ok := compareKeys(x[i], y[i], depth+1); c != 0 || !ok {
				return c, ok
			}
		}
		return cmp.Compare(len(x), len(y)), true
	}
	return 0, false
}

// floatWord returns a word whose order is that of the float with the bits n.
// -0.0 has that of 0.0, which it is equal to.
func floatWord(n uint64) uint64 {
	k := math.Float64bits(math.Float64frombits(n) + 0)
	return k ^ (uint64(int64(k)>>63) | 1<<63)
}

// sortNumbers sorts items by keys that are all ints or all floats, with words
// that hold nothing else, or the place of the item too. done is false when
// these do not do, and nothing has changed.
func (s *wordSort) sortNumbers(items []Value, self, reverse bool) (ok, done bool) {
	keys, n := s.keys, len(s.keys)
	var words, room []uint64
	if n <= len(s.numbers)/2 {
		words, room = s.numbers[:n], s.numbers[n:]
	} else {
		if allocTooLarge(2 * n * 8) {
			return false, false
		}
		both := make([]uint64, 2*n)
		words, room = both[:n], both[n:]
	}
	kind := keys[0].O
	zeros := false // -0.0, whose word is that of 0.0
	if kind == smallIntObject {
		for i := range words {
			v := keys[i]
			if v.O != kind {
				return false, false
			}
			words[i] = v.N ^ 1<<63
		}
	} else {
		for i := range words {
			v := keys[i]
			if x := math.Float64frombits(v.N); v.O != kind || x != x {
				return false, false
			}
			zeros = zeros || v.N == 1<<63
			words[i] = floatWord(v.N)
		}
	}
	low, high := words[0], words[0]
	for _, k := range words {
		low, high = min(low, k), max(high, k)
	}
	width := uint(bits.Len64(high - low))
	if self && !zeros {
		for i := range words {
			words[i] -= low
		}
		sortNumberWords(words, room, 0, width)
		for i := range items {
			k := words[place(i, n, reverse)] + low
			if kind == smallIntObject {
				k ^= 1 << 63
			} else {
				k ^= ^uint64(int64(k)>>63) | 1<<63
			}
			items[i].N = k
		}
		return true, true
	}
	places := uint(bits.Len(uint(n - 1)))
	if width+places > 64 {
		return true, false
	}
	if reverse {
		slices.Reverse(words)
	}
	for i := range words {
		words[i] = (words[i]-low)<<places | uint64(i)
	}
	sortNumberWords(words, room, places, width)
	old := s.oldItems(items)
	if old == nil {
		return false, false
	}
	if reverse {
		slices.Reverse(words)
	}
	for i := range items {
		items[i] = old[place(int(words[i]&(1<<places-1)), n, reverse)]
	}
	return true, true
}

// oldItems returns a copy of items, from which they go to their places: in the
// array of the keys, which nothing needs any more, when these are others. It
// returns nil when the memory limit refuses it.
func (s *wordSort) oldItems(items []Value) []Value {
	if &s.keys[0] == &items[0] {
		if allocTooLarge(len(items) * sizeofValue) {
			return nil
		}
		return slices.Clone(items)
	}
	copy(s.keys, items)
	return s.keys
}

// value returns the part of the key of the item number at that path names.
func (s *wordSort) value(at uint32, path *wordPath) Value {
	v := s.keys[at]
	for _, i := range path.items[:path.n] {
		v = asTuple(v).ObItem[i]
	}
	return v
}

// sort sorts words[lo:hi], whose keys are equal in all that comes before path,
// by path and what comes after it.
func (s *wordSort) sort(lo, hi int, path wordPath) bool {
	if s.steps++; s.steps > wordSortSteps {
		return false
	}
	defer func() { s.steps-- }()
	words := s.words[lo:hi]
	switch o := s.value(words[0].at, &path).O; {
	case o == smallIntObject:
		for i := range words {
			v := s.value(words[i].at, &path)
			if v.O != smallIntObject {
				return false
			}
			words[i].key = v.N ^ 1<<63
		}
	case o == floatObject:
		for i := range words {
			v := s.value(words[i].at, &path)
			if v.O != floatObject {
				return false
			}
			if x := math.Float64frombits(v.N); x != x {
				return false
			}
			words[i].key = floatWord(v.N)
		}
	case o.ObType == &PyUnicode_Type:
		wide := PyUnicode_1BYTE_KIND
		for i := range words {
			o := s.value(words[i].at, &path).O
			if o.ObType != &PyUnicode_Type {
				return false
			}
			wide = max(wide, PyUnicode_KIND(cast[StrObject](o)))
		}
		return s.sortStrs(lo, hi, path, 0, wide)
	case o.ObType == &PyTuple_Type:
		for i := range words {
			if s.value(words[i].at, &path).O.ObType != &PyTuple_Type {
				return false
			}
		}
		if path.n == wordSortDepth {
			return false
		}
		path.items[path.n] = 0
		path.n++
		return s.sortItems(lo, hi, path)
	default:
		return false
	}
	s.sortWords(lo, hi)
	return s.eachEqual(lo, hi, func(lo, hi int) bool { return s.sortNext(lo, hi, path) })
}

// eachEqual calls next with each run of more than one equal word.
func (s *wordSort) eachEqual(lo, hi int, next func(lo, hi int) bool) bool {
	for lo < hi {
		i, key := lo+1, s.words[lo].key
		for i < hi && s.words[i].key == key {
			i++
		}
		if i-lo > 1 && !next(lo, i) {
			return false
		}
		lo = i
	}
	return true
}

// sortNext sorts words[lo:hi], whose keys are equal up to path and in it, by
// what comes after path.
func (s *wordSort) sortNext(lo, hi int, path wordPath) bool {
	if path.n == 0 {
		return true
	}
	path.items[path.n-1]++
	return s.sortItems(lo, hi, path)
}

// sortItems sorts words[lo:hi] by the item of a tuple that path names, which
// a tuple may lack: then it comes before those that have it.
func (s *wordSort) sortItems(lo, hi int, path wordPath) bool {
	tuple, item := path, path.items[path.n-1]
	tuple.n--
	words, short := s.words[lo:hi], 0
	for i := range words {
		if len(asTuple(s.value(words[i].at, &tuple)).ObItem) == item {
			short++
		}
	}
	switch short {
	case 0:
		return s.sort(lo, hi, path)
	case hi - lo:
		return s.sortNext(lo, hi, tuple)
	}
	for i := range words {
		words[i].key = uint64(b2i(len(asTuple(s.value(words[i].at, &tuple)).ObItem) != item))
	}
	s.sortWords(lo, hi)
	return (short < 2 || s.sortNext(lo, lo+short, tuple)) && (hi-lo-short < 2 || s.sort(lo+short, hi, path))
}

// sortStrs sorts words[lo:hi] by the characters from the one number off of the
// strs that path names. A word holds a few characters, as many as fit, and how
// many of these the str has, one more when it goes on: so "a" comes before
// "a\0", and strs with equal words are equal when they do not go on.
func (s *wordSort) sortStrs(lo, hi int, path wordPath, off int, kind int) bool {
	if s.steps++; s.steps > wordSortSteps {
		return false
	}
	defer func() { s.steps-- }()
	words := s.words[lo:hi]
	per, width, count := 7, uint(8), uint64(0xff)
	switch kind {
	case PyUnicode_2BYTE_KIND:
		per, width, count = 3, 20, 7
	case PyUnicode_4BYTE_KIND:
		per, width, count = 2, 21, 7
	}
	first := asStr(s.value(words[0].at, &path))
	if last := asStr(s.value(words[len(words)-1].at, &path)); samePrefix(first, last, off, off+per) == off+per {
		// What all have in common needs no words.
		same := PyUnicode_GET_LENGTH(first)
		for i := range words {
			if same = samePrefix(first, asStr(s.value(words[i].at, &path)), off, same); same < off+per {
				same = off
				break
			}
		}
		off = same
	}
	if kind == PyUnicode_1BYTE_KIND {
		for i := range words {
			data := asStr(s.value(words[i].at, &path)).data
			words[i].key = latinWord(data, off)
		}
	} else {
		for i := range words {
			str := asStr(s.value(words[i].at, &path))
			var k uint64
			n := PyUnicode_GET_LENGTH(str) - off
			for j := range per {
				k <<= width
				if j < n {
					k |= uint64(PyUnicode_READ_CHAR(str, off+j))
				}
			}
			words[i].key = k<<3 | uint64(min(n, per+1))
		}
	}
	s.sortWords(lo, hi)
	return s.eachEqual(lo, hi, func(lo, hi int) bool {
		if int(s.words[lo].key&count) > per {
			return s.sortStrs(lo, hi, path, off+per, kind)
		}
		return s.sortNext(lo, hi, path)
	})
}

// latinWord returns the word of data[off:]: seven characters and their number,
// eight when data goes on.
func latinWord(data string, off int) uint64 {
	n := len(data) - off
	if n >= 8 {
		return binary.BigEndian.Uint64(unsafe.Slice(unsafe.StringData(data[off:]), 8))&^0xff | 8
	}
	var k uint64
	for i := range n {
		k |= uint64(data[off+i]) << (56 - 8*uint(i))
	}
	return k | uint64(n)
}

// samePrefix returns how many characters, up to end, a and b have in common,
// when they have the first off in common.
func samePrefix(a, b *StrObject, off, end int) int {
	end = min(end, PyUnicode_GET_LENGTH(a), PyUnicode_GET_LENGTH(b))
	if PyUnicode_KIND(a) == PyUnicode_1BYTE_KIND && PyUnicode_KIND(b) == PyUnicode_1BYTE_KIND {
		x, y := a.data[:end], b.data[:end]
		for off+8 <= end {
			d := binary.LittleEndian.Uint64(unsafe.Slice(unsafe.StringData(x[off:]), 8)) ^ binary.LittleEndian.Uint64(unsafe.Slice(unsafe.StringData(y[off:]), 8))
			if d != 0 {
				return off + bits.TrailingZeros64(d)/8
			}
			off += 8
		}
		for off < end && x[off] == y[off] {
			off++
		}
		return off
	}
	for off < end && PyUnicode_READ_CHAR(a, off) == PyUnicode_READ_CHAR(b, off) {
		off++
	}
	return off
}

// radixPasses returns how a radix sort of n words by width bits goes: the bits
// of a digit and the number of passes, which is 0 when merging is faster.
func radixPasses(n int, width uint) (digit, passes uint) {
	digit = 8
	if n >= 4096 {
		digit = 11
	}
	passes = (width + digit - 1) / digit
	if n < 1024 && uint(n)*uint(bits.Len(uint(n))) < passes*(uint(n)+128) {
		return 0, 0
	}
	return (width + passes - 1) / passes, passes
}

// radixCounts counts the words with each value of each digit.
type radixCounts struct {
	counts [8][1 << 8]uint32
	long   []uint32 // for digits of more than 8 bits
}

func (c *radixCounts) pass(p, digit uint) []uint32 {
	if digit <= 8 {
		return c.counts[p&7][:1<<digit]
	}
	return c.long[p<<digit:][:1<<digit]
}

// starts makes the counts of a digit the places where its values start.
func starts(counts []uint32) {
	sum := uint32(0)
	for i, n := range counts {
		counts[i] = sum
		sum += n
	}
}

// sortWords sorts words[lo:hi] by their keys, stably.
func (s *wordSort) sortWords(lo, hi int) {
	words := s.words[lo:hi]
	n := len(words)
	if n <= wordSortInsert {
		insertWords(words)
		return
	}
	low, high, last, sorted := words[0].key, words[0].key, uint64(0), true
	for i := range words {
		k := words[i].key
		low, high = min(low, k), max(high, k)
		sorted = sorted && last <= k
		last = k
	}
	if sorted {
		return
	}
	room := s.room[:n]
	if n >= 256 && sortFewWords(words, room) {
		return
	}
	digit, passes := radixPasses(n, uint(bits.Len64(high-low)))
	if passes == 0 {
		mergeWords(words, room)
		return
	}
	var c radixCounts
	if digit > 8 {
		c.long = make([]uint32, passes<<digit)
	}
	from, to, mask := words, room, uint64(1)<<digit-1
	for p := range passes {
		counts, shift := c.pass(p, digit), p*digit
		for i := range from {
			counts[(from[i].key-low)>>shift&mask]++
		}
		starts(counts)
		for i := range from {
			d := (from[i].key - low) >> shift & mask
			to[counts[d]] = from[i]
			counts[d]++
		}
		from, to = to, from
	}
	if passes&1 != 0 {
		copy(words, from)
	}
}

// sortFewWords sorts words, stably, if few of them are different, as those of
// categories, and reports whether it did.
func sortFewWords(words, room []sortWord) bool {
	const most = 64 // different words
	var table [4 * most]struct {
		key   uint64
		count uint32
	}
	var slots [most]uint8
	different := 0
	slot := func(key uint64) int {
		return int(key * 0x9E3779B97F4A7C15 >> (64 - 8))
	}
	for i := range words {
		key := words[i].key
		j := slot(key)
		for table[j&0xff].key != key || table[j&0xff].count == 0 {
			if table[j&0xff].count == 0 {
				if different == most {
					return false
				}
				table[j&0xff].key = key
				slots[different] = uint8(j)
				different++
				break
			}
			j++
		}
		table[j&0xff].count++
	}
	order := slots[:different]
	slices.SortFunc(order, func(a, b uint8) int { return cmp.Compare(table[a].key, table[b].key) })
	sum := uint32(0)
	for _, j := range order {
		n := table[j].count
		table[j].count = sum
		sum += n
	}
	for i := range words {
		key := words[i].key
		j := slot(key)
		for table[j&0xff].key != key {
			j++
		}
		room[table[j&0xff].count] = words[i]
		table[j&0xff].count++
	}
	copy(words, room)
	return true
}

// sortNumberWords sorts words by width bits that start at the bit number
// shift, with room for as many words. Words that are equal in these come in the
// order of the bits below, as they do before.
func sortNumberWords(words, room []uint64, shift, width uint) {
	n := len(words)
	if n <= wordSortInsert {
		for i := 1; i < n; i++ {
			w, j := words[i], i
			for ; j > 0 && words[j-1] > w; j-- {
				words[j] = words[j-1]
			}
			words[j] = w
		}
		return
	}
	digit, passes := radixPasses(n, width)
	if passes == 0 {
		slices.Sort(words)
		return
	}
	room = room[:n]
	var c radixCounts
	if digit > 8 {
		c.long = make([]uint32, passes<<digit)
	}
	from, to, mask := words, room, uint64(1)<<digit-1
	for p := range passes {
		counts, shift := c.pass(p, digit), shift+p*digit
		for _, k := range from {
			counts[k>>shift&mask]++
		}
		starts(counts)
		for _, k := range from {
			d := k >> shift & mask
			to[counts[d]] = k
			counts[d]++
		}
		from, to = to, from
	}
	if passes&1 != 0 {
		copy(words, from)
	}
}

// insertWords sorts words, stably, by insertion.
func insertWords(words []sortWord) {
	for i := 1; i < len(words); i++ {
		w, j := words[i], i
		for ; j > 0 && words[j-1].key > w.key; j-- {
			words[j] = words[j-1]
		}
		words[j] = w
	}
}

// mergeWords sorts words, stably, with room for as many.
func mergeWords(words, room []sortWord) {
	n := len(words)
	const run = 12
	for lo := 0; lo < n; lo += run {
		insertWords(words[lo:min(lo+run, n)])
	}
	from, to := words, room
	for size := run; size < n; size *= 2 {
		for lo := 0; lo < n; lo += 2 * size {
			mid, hi := min(lo+size, n), min(lo+2*size, n)
			a, b, out := from[lo:mid], from[mid:hi], to[lo:hi]
			i, j := 0, 0
			for k := range out {
				if j >= len(b) || i < len(a) && a[i].key <= b[j].key {
					out[k] = a[i]
					i++
				} else {
					out[k] = b[j]
					j++
				}
			}
		}
		from, to = to, from
	}
	if &from[0] != &words[0] {
		copy(words, from)
	}
}
