// The size limit of the regex crate. It is a limit on the memory of the
// NFA of regex-automata 0.4.18, so this counts the states that
// src/nfa/thompson/{compiler,builder,literal_trie,map}.rs make of a pattern,
// once for searching forwards and once for searching backwards, and does
// not build them.

package rustregex

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
	"unicode/utf8"
)

const (
	sizeLimit = 10 * (1 << 20)

	stateSize      = 32
	transitionSize = 8
	stateIDSize    = 4
)

var errTooBig = &Error{"Compiled regex exceeds size limit of 10485760 bytes."}

// addSize and mulSize stop at the largest number.
func addSize(a, b uint64) uint64 {
	if s, carry := bits.Add64(a, b, 0); carry == 0 {
		return s
	}
	return math.MaxUint64
}

func mulSize(a, b uint64) uint64 {
	if hi, lo := bits.Mul64(a, b); hi == 0 {
		return lo
	}
	return math.MaxUint64
}

type sizer struct {
	reverse bool
	classes map[*class]uint64
}

// checkSize tells whether the crate would compile h.
func checkSize(h *hir) bool {
	if isAlternationLiterals(h) {
		return true
	}
	for _, reverse := range []bool{false, true} {
		z := sizer{reverse: reverse, classes: map[*class]uint64{}}
		n := z.total(h)
		// The size of a class changes a little with the number of its first
		// state (see forwardClass), so sizes close to the limit are counted
		// state by state.
		const margin = sizeLimit / 10
		if n > sizeLimit+margin || n > sizeLimit-margin && !newCounter(reverse).fits(h) {
			return false
		}
	}
	return true
}

// isAlternationLiterals tells whether h is searched for by Aho-Corasick:
// there is no NFA then.
func isAlternationLiterals(h *hir) bool {
	return h.kind == hirAlternation && len(h.subs) >= 3000 && h.altLiteral && h.looks == 0 && !h.captures
}

func (z *sizer) total(h *hir) uint64 {
	n := addSize(z.size(h), stateSize) // the match
	if !z.reverse {
		n = addSize(n, 2*stateSize) // the implicit group
	}
	if z.reverse && h.suffix.contains(lookEnd) || !z.reverse && h.prefix.contains(lookStart) {
		return addSize(n, stateSize)
	}
	return addSize(n, 3*stateSize+transitionSize+2*stateIDSize)
}

func (z *sizer) size(h *hir) uint64 {
	switch h.kind {
	case hirLiteral:
		return stateSize * uint64(len(h.lit))
	case hirClass:
		return z.class(h.cls)
	case hirCapture:
		n := z.size(h.subs[0])
		if !z.reverse {
			n = addSize(n, 2*stateSize)
		}
		return n
	case hirConcat:
		var n uint64
		for _, sub := range h.subs {
			n = addSize(n, z.size(sub))
		}
		return n
	case hirAlternation:
		if !slices.ContainsFunc(h.subs, func(s *hir) bool { return s.kind != hirLiteral }) {
			return literalTrieSize(h.subs, z.reverse)
		}
		n := uint64(2*stateSize + len(h.subs)*stateIDSize)
		for _, sub := range h.subs {
			n = addSize(n, z.size(sub))
		}
		return n
	case hirRepetition:
		return z.repetition(h)
	}
	return stateSize // empty, or a look-around
}

func (z *sizer) repetition(h *hir) uint64 {
	const union = stateSize + 2*stateIDSize
	sub := z.size(h.subs[0])
	switch {
	case h.min == 0 && h.max == 1:
		return addSize(sub, union+stateSize)
	case h.max == unlimited && h.min == 0:
		if h.subs[0].minLen > 0 {
			return addSize(sub, union)
		}
		return addSize(sub, 2*union+stateSize)
	case h.max == unlimited:
		return addSize(mulSize(sub, h.min), union)
	}
	n := uint64(stateSize)
	if h.min > 0 {
		n = mulSize(sub, h.min)
	}
	if h.min == h.max {
		return n
	}
	return addSize(n, addSize(stateSize, mulSize(addSize(sub, union), h.max-h.min)))
}

func (z *sizer) class(c *class) uint64 {
	if c.isASCII() {
		return 2*stateSize + uint64(len(c.ranges))*transitionSize
	}
	n, ok := z.classes[c]
	if !ok {
		var states uint32
		if z.reverse {
			states, n = reverseClass(c, 0)
		} else {
			states, n = forwardClass(c, 0)
		}
		n += uint64(states) * stateSize
		z.classes[c] = n
	}
	return n
}

type byteRange struct{ lo, hi byte }

// utf8Sequences calls f with each sequence of ranges of bytes that the
// UTF-8 of the characters lo to hi has (regex-syntax: src/utf8.rs).
func utf8Sequences(lo, hi rune, f func([]byteRange)) {
	stack := []runeRange{{lo, hi}}
	for len(stack) > 0 {
		r := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
	inner:
		for {
			if r.lo < 0xe000 && r.hi > 0xd7ff {
				stack = append(stack, runeRange{0xe000, r.hi})
				r.hi = 0xd7ff
				continue
			}
			if r.lo > r.hi {
				break
			}
			for _, limit := range []rune{0x7f, 0x7ff, 0xffff} {
				if r.lo <= limit && limit < r.hi {
					stack = append(stack, runeRange{limit + 1, r.hi})
					r.hi = limit
					continue inner
				}
			}
			if r.hi <= 0x7f {
				f([]byteRange{{byte(r.lo), byte(r.hi)}})
				break
			}
			for i := 1; i < utf8.UTFMax; i++ {
				m := rune(1)<<(6*i) - 1
				if r.lo&^m == r.hi&^m {
					continue
				}
				if r.lo&m != 0 {
					stack = append(stack, runeRange{(r.lo | m) + 1, r.hi})
					r.hi = r.lo | m
					continue inner
				}
				if r.hi&m != m {
					stack = append(stack, runeRange{r.hi &^ m, r.hi})
					r.hi = r.hi&^m - 1
					continue inner
				}
			}
			a, b := string(r.lo), string(r.hi)
			seq := make([]byteRange, len(a))
			for i := range seq {
				seq[i] = byteRange{a[i], b[i]}
			}
			f(seq)
			break
		}
	}
}

const (
	hashInit  = 14695981039346656037
	hashPrime = 1099511628211
)

type transition struct {
	byteRange
	next uint32
}

// forwardClass is Utf8Compiler with its map of 10,000 nodes, in which a
// node takes the place of another with the same hash; the hashes depend on
// the numbers of the states. It returns how many states a class makes if
// its first is number base, and the memory that they need beside their own.
func forwardClass(c *class, base uint32) (states uint32, size uint64) {
	type entry struct {
		key []transition
		id  uint32
	}
	type utf8Node struct {
		trans   []transition
		last    byteRange
		hasLast bool
	}
	target := base
	states = 1
	compiled := map[uint64]entry{}
	uncompiled := []utf8Node{{}}
	compile := func(trans []transition) uint32 {
		h := uint64(hashInit)
		for _, t := range trans {
			h = (h ^ uint64(t.lo)) * hashPrime
			h = (h ^ uint64(t.hi)) * hashPrime
			h = (h ^ uint64(t.next)) * hashPrime
		}
		h %= 10_000
		if e, ok := compiled[h]; ok && slices.Equal(e.key, trans) {
			return e.id
		}
		id := base + states
		states++
		size += uint64(len(trans)) * transitionSize
		compiled[h] = entry{trans, id}
		return id
	}
	freeze := func(n *utf8Node, next uint32) {
		if n.hasLast {
			n.trans = append(n.trans, transition{n.last, next})
			n.hasLast = false
		}
	}
	compileFrom := func(from int) {
		next := target
		for from+1 < len(uncompiled) {
			n := &uncompiled[len(uncompiled)-1]
			freeze(n, next)
			trans := n.trans
			uncompiled = uncompiled[:len(uncompiled)-1]
			next = compile(trans)
		}
		freeze(&uncompiled[len(uncompiled)-1], next)
	}
	for _, r := range c.ranges {
		utf8Sequences(r.lo, r.hi, func(seq []byteRange) {
			n := 0
			for n < len(seq) && n < len(uncompiled) && uncompiled[n].hasLast && uncompiled[n].last == seq[n] {
				n++
			}
			compileFrom(n)
			last := &uncompiled[len(uncompiled)-1]
			last.last, last.hasLast = seq[n], true
			for _, b := range seq[n+1:] {
				uncompiled = append(uncompiled, utf8Node{last: b, hasLast: true})
			}
		})
	}
	compileFrom(0)
	compile(uncompiled[0].trans)
	return states, size
}

// reverseClass is the same for c_unicode_class_reverse_with_suffix, whose
// map holds 1,000 states.
func reverseClass(c *class, base uint32) (states uint32, size uint64) {
	type entry struct {
		key transition
		id  uint32
	}
	states = 2 // the union and the end
	cache := map[uint64]entry{}
	for _, r := range c.ranges {
		utf8Sequences(r.lo, r.hi, func(seq []byteRange) {
			end := base + 1
			for _, b := range seq {
				key := transition{b, end}
				h := uint64(hashInit)
				h = (h ^ uint64(end)) * hashPrime
				h = (h ^ uint64(b.lo)) * hashPrime
				h = (h ^ uint64(b.hi)) * hashPrime
				h %= 1000
				if e, ok := cache[h]; ok && e.key == key {
					end = e.id
					continue
				}
				end = base + states
				states++
				cache[h] = entry{key, end}
			}
			size += stateIDSize
		})
	}
	return states, size
}

// literalTrieSize is the size of an alternation of literals.
func literalTrieSize(lits []*hir, reverse bool) uint64 {
	type trieState struct {
		bytes  []byte // of the transitions
		next   []int32
		chunks []int // ends of the chunks between matches
	}
	trie := []trieState{{}}
	for _, l := range lits {
		s := int32(0)
		for i := range len(l.lit) {
			b := l.lit[i]
			if reverse {
				b = l.lit[len(l.lit)-1-i]
			}
			st := &trie[s]
			start := 0
			if n := len(st.chunks); n > 0 {
				start = st.chunks[n-1]
			}
			i, found := slices.BinarySearchFunc(st.bytes[start:], b, cmp.Compare[byte])
			i += start
			if !found {
				st.bytes = slices.Insert(st.bytes, i, b)
				st.next = slices.Insert(st.next, i, int32(len(trie)))
				s = int32(len(trie))
				trie = append(trie, trieState{})
				continue
			}
			s = st.next[i]
		}
		if st := &trie[s]; len(st.bytes) > 0 || len(st.chunks) == 0 {
			st.chunks = append(st.chunks, len(st.bytes))
		}
	}
	size := uint64(stateSize)
	for i, st := range trie {
		if i > 0 && len(st.bytes) == 0 {
			continue
		}
		size += stateSize + uint64(len(st.chunks))*stateIDSize
		start := 0
		for _, end := range append(st.chunks, len(st.bytes)) {
			if n := end - start; n > 0 {
				size += stateSize + stateIDSize
				if n > 1 {
					size += uint64(n) * transitionSize
				}
			}
			start = end
		}
	}
	return size
}

// counter counts the states in the order in which the crate makes them, as
// far as the limit.
type counter struct {
	reverse bool
	states  uint32
	extra   uint64
	trie    map[*hir]uint64
}

func newCounter(reverse bool) *counter {
	return &counter{reverse: reverse, trie: map[*hir]uint64{}}
}

func (z *counter) add(states uint32, extra uint64) bool {
	z.states += states
	z.extra += extra
	return uint64(z.states)*stateSize+z.extra <= sizeLimit
}

func (z *counter) fits(h *hir) bool {
	z.add(1, 0)
	if z.reverse && !h.suffix.contains(lookEnd) || !z.reverse && !h.prefix.contains(lookStart) {
		z.add(2, transitionSize+2*stateIDSize)
	}
	if !z.reverse {
		z.add(1, 0)
	}
	if !z.count(h) {
		return false
	}
	if !z.reverse {
		z.add(1, 0)
	}
	return z.add(1, 0)
}

// count adds the states of h and tells whether they fit.
func (z *counter) count(h *hir) bool {
	const union = 2 * stateIDSize
	switch h.kind {
	case hirLiteral:
		return z.add(uint32(min(len(h.lit), sizeLimit)), 0)
	case hirClass:
		if h.cls.isASCII() {
			return z.add(2, uint64(len(h.cls.ranges))*transitionSize)
		}
		if z.reverse {
			return z.add(reverseClass(h.cls, z.states))
		}
		return z.add(forwardClass(h.cls, z.states))
	case hirCapture:
		if z.reverse {
			return z.count(h.subs[0])
		}
		return z.add(1, 0) && z.count(h.subs[0]) && z.add(1, 0)
	case hirConcat:
		for i := range h.subs {
			if z.reverse {
				i = len(h.subs) - 1 - i
			}
			if !z.count(h.subs[i]) {
				return false
			}
		}
		return true
	case hirAlternation:
		if !slices.ContainsFunc(h.subs, func(s *hir) bool { return s.kind != hirLiteral }) {
			n, ok := z.trie[h]
			if !ok {
				n = literalTrieSize(h.subs, z.reverse)
				z.trie[h] = n
			}
			return z.add(uint32(n/stateSize), n%stateSize)
		}
		for i, sub := range h.subs {
			if i == 2 {
				z.add(2, 0)
			}
			if !z.count(sub) {
				return false
			}
		}
		if len(h.subs) == 2 {
			z.add(2, 0)
		}
		return z.add(0, uint64(len(h.subs))*stateIDSize)
	case hirRepetition:
		sub := h.subs[0]
		exactly := func(n uint64) bool {
			for range n {
				if !z.count(sub) {
					return false
				}
			}
			return n > 0 || z.add(1, 0)
		}
		switch {
		case h.min == 0 && h.max == 1:
			return z.add(1, union) && z.count(sub) && z.add(1, 0)
		case h.max == unlimited && h.min == 0:
			if sub.minLen > 0 {
				return z.add(1, union) && z.count(sub)
			}
			return z.count(sub) && z.add(3, 2*union)
		case h.max == unlimited:
			return exactly(h.min) && z.add(1, union)
		}
		if !exactly(h.min) || h.min == h.max {
			return h.min == h.max && z.add(0, 0)
		}
		z.add(1, 0)
		for range h.max - h.min {
			if !z.add(1, union) || !z.count(sub) {
				return false
			}
		}
		return true
	}
	return z.add(1, 0)
}
