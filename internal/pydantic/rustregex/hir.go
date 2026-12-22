// Translated from regex-syntax 0.8.11: src/hir/interval.rs and
// src/hir/mod.rs. What depends on the original's structure is kept, because
// the size limit of Compile counts the states that it leads to.

package rustregex

import (
	"math"
	"math/bits"
	"slices"
	"unicode/utf8"
)

type runeRange struct{ lo, hi rune }

// class is a set of characters: sorted ranges that neither overlap nor
// touch. bytes marks a class of the mode without Unicode, whose largest
// element is 0xff (such a class is an error unless it ends as ASCII).
// Ranges are never changed in place: several classes can share them.
type class struct {
	ranges []runeRange
	folded bool
	bytes  bool
}

func (c *class) isASCII() bool {
	return len(c.ranges) == 0 || c.ranges[len(c.ranges)-1].hi <= 0x7f
}

func (c *class) maxRune() rune {
	if c.bytes {
		return 0xff
	}
	return utf8.MaxRune
}

func isCanonical(rs []runeRange) bool {
	for i := 1; i < len(rs); i++ {
		if rs[i].lo <= rs[i-1].hi+1 {
			return false
		}
	}
	return true
}

// canonicalize sorts and joins the ranges, which must belong to c alone.
func (c *class) canonicalize() {
	rs := c.ranges
	if isCanonical(rs) {
		return
	}
	slices.SortFunc(rs, func(a, b runeRange) int {
		if a.lo != b.lo {
			return int(a.lo - b.lo)
		}
		return int(a.hi - b.hi)
	})
	n := 0
	for _, r := range rs[1:] {
		if r.lo <= rs[n].hi+1 {
			rs[n].hi = max(rs[n].hi, r.hi)
		} else {
			n++
			rs[n] = r
		}
	}
	c.ranges = rs[:n+1]
}

// caseFold adds the characters that simple case folding takes for the same
// as one of c: the whole of Unicode's or, in a class of bytes, ASCII's.
func (c *class) caseFold() {
	if c.folded {
		return
	}
	rs := slices.Clone(c.ranges)
	for _, r := range c.ranges {
		if c.bytes {
			if lo, hi := max(r.lo, 'a'), min(r.hi, 'z'); lo <= hi {
				rs = append(rs, runeRange{lo - 32, hi - 32})
			}
			if lo, hi := max(r.lo, 'A'), min(r.hi, 'Z'); lo <= hi {
				rs = append(rs, runeRange{lo + 32, hi + 32})
			}
			continue
		}
		for _, f := range foldingsIn(r.lo, r.hi) {
			for _, t := range f.to[:f.n] {
				rs = append(rs, runeRange{t, t})
			}
		}
	}
	c.ranges = rs
	c.canonicalize()
	c.folded = true
}

func (c *class) union(o *class) {
	if len(o.ranges) == 0 || slices.Equal(c.ranges, o.ranges) {
		return
	}
	if len(c.ranges) == 0 {
		c.ranges = o.ranges
	} else {
		c.ranges = append(slices.Clip(c.ranges), o.ranges...)
		c.canonicalize()
	}
	c.folded = c.folded && o.folded
}

func (c *class) intersect(o *class) {
	if len(c.ranges) == 0 {
		return
	}
	if len(o.ranges) == 0 {
		c.ranges = nil
		c.folded = true
		return
	}
	var rs []runeRange
	for i, j := 0, 0; i < len(c.ranges) && j < len(o.ranges); {
		a, b := c.ranges[i], o.ranges[j]
		if lo, hi := max(a.lo, b.lo), min(a.hi, b.hi); lo <= hi {
			rs = append(rs, runeRange{lo, hi})
		}
		if a.hi < b.hi {
			i++
		} else {
			j++
		}
	}
	c.ranges = rs
	c.folded = c.folded && o.folded
}

func (c *class) difference(o *class) {
	if len(c.ranges) == 0 || len(o.ranges) == 0 {
		return
	}
	var rs []runeRange
	j := 0
	for _, r := range c.ranges {
		for j < len(o.ranges) && o.ranges[j].hi < r.lo {
			j++
		}
		// The last of these can also reach into the next range of c.
		for k := j; k < len(o.ranges) && o.ranges[k].lo <= r.hi && r.lo <= r.hi; k++ {
			if o.ranges[k].lo > r.lo {
				rs = append(rs, runeRange{r.lo, decrementRune(o.ranges[k].lo)})
			}
			if o.ranges[k].hi >= r.hi {
				r.lo = r.hi + 1
				break
			}
			r.lo = incrementRune(o.ranges[k].hi)
		}
		if r.lo <= r.hi {
			rs = append(rs, r)
		}
	}
	c.ranges = rs
	c.folded = c.folded && o.folded
}

func (c *class) symmetricDifference(o *class) {
	both := *c
	both.intersect(o)
	c.union(o)
	c.difference(&both)
}

func incrementRune(r rune) rune {
	if r == 0xd7ff {
		return 0xe000
	}
	return r + 1
}

func decrementRune(r rune) rune {
	if r == 0xe000 {
		return 0xd7ff
	}
	return r - 1
}

// negate leaves out no surrogates: a range can span them, as in the
// original, but none begins or ends in them.
func (c *class) negate() {
	if len(c.ranges) == 0 {
		c.ranges = []runeRange{{0, c.maxRune()}}
		c.folded = true
		return
	}
	rs := make([]runeRange, 0, len(c.ranges)+1)
	if lo := c.ranges[0].lo; lo > 0 {
		rs = append(rs, runeRange{0, decrementRune(lo)})
	}
	for i := 1; i < len(c.ranges); i++ {
		lo, hi := incrementRune(c.ranges[i-1].hi), decrementRune(c.ranges[i].lo)
		// Two ranges with only the surrogates between them: the original
		// turns the empty range around.
		rs = append(rs, runeRange{min(lo, hi), max(lo, hi)})
	}
	if hi := c.ranges[len(c.ranges)-1].hi; hi < c.maxRune() {
		rs = append(rs, runeRange{incrementRune(hi), c.maxRune()})
	}
	c.ranges = rs
}

type lookKind uint8

const (
	lookStart lookKind = iota
	lookEnd
	lookStartLF
	lookEndLF
	lookStartCRLF
	lookEndCRLF
	lookWordASCII
	lookWordASCIINegate
	lookWordUnicode
	lookWordUnicodeNegate
	lookWordStartASCII
	lookWordEndASCII
	lookWordStartUnicode
	lookWordEndUnicode
	lookWordStartHalfASCII
	lookWordEndHalfASCII
	lookWordStartHalfUnicode
	lookWordEndHalfUnicode
)

type lookSet uint32

func lookBit(l lookKind) lookSet { return 1 << l }

func (s lookSet) contains(l lookKind) bool { return s&lookBit(l) != 0 }

const (
	looksLF = 1<<lookStartLF | 1<<lookEndLF
	looksCR = 1<<lookStartCRLF | 1<<lookEndCRLF

	looksASCIIWord = 1<<lookWordASCII | 1<<lookWordASCIINegate | 1<<lookWordStartASCII | 1<<lookWordEndASCII |
		1<<lookWordStartHalfASCII | 1<<lookWordEndHalfASCII
	looksUnicodeWord = 1<<lookWordUnicode | 1<<lookWordUnicodeNegate | 1<<lookWordStartUnicode | 1<<lookWordEndUnicode |
		1<<lookWordStartHalfUnicode | 1<<lookWordEndHalfUnicode
)

type hirKind uint8

const (
	hirEmpty hirKind = iota
	hirLiteral
	hirClass
	hirLook
	hirRepetition
	hirCapture
	hirConcat
	hirAlternation
)

const noLen = -1

// unlimited is the maximum of a repetition that has none.
const unlimited = math.MaxUint64

// hir is the crate's Hir: the pattern without its syntax.
type hir struct {
	kind   hirKind
	look   lookKind
	lit    string // UTF-8
	cls    *class
	min    uint64 // of a repetition
	max    uint64 // unlimited: none
	greedy bool
	index  uint32 // of a capture
	name   string
	subs   []*hir

	// The original's Properties, as far as they are needed here. A length
	// of noLen is None.
	minLen, maxLen   int
	looks            lookSet
	prefix, suffix   lookSet // look-arounds that every match begins or ends with
	captures         bool    // it has captures
	altLiteral, only bool    // an alternation of literals; only a literal
}

func newEmpty() *hir { return &hir{kind: hirEmpty} }

func newFail() *hir {
	return &hir{kind: hirClass, cls: &class{bytes: true}, minLen: noLen, maxLen: noLen}
}

func newLiteral(s string) *hir {
	if s == "" {
		return newEmpty()
	}
	return &hir{kind: hirLiteral, lit: s, minLen: len(s), maxLen: len(s), altLiteral: true, only: true}
}

func newClass(c *class) *hir {
	rs := c.ranges
	if len(rs) == 0 {
		return newFail()
	}
	if len(rs) == 1 && rs[0].lo == rs[0].hi {
		return newLiteral(string(rs[0].lo))
	}
	return &hir{kind: hirClass, cls: c, minLen: utf8.RuneLen(rs[0].lo), maxLen: utf8.RuneLen(rs[len(rs)-1].hi)}
}

func newLook(l lookKind) *hir {
	s := lookBit(l)
	return &hir{kind: hirLook, look: l, looks: s, prefix: s, suffix: s}
}

func newRepetition(lo, hi uint64, greedy bool, sub *hir) *hir {
	// What matches only the empty string is repeated at most once.
	if sub.maxLen == 0 {
		lo = min(lo, 1)
		hi = min(hi, 1)
	}
	if lo == 0 && hi == 0 {
		return newEmpty()
	}
	if lo == 1 && hi == 1 {
		return sub
	}
	h := &hir{kind: hirRepetition, min: lo, max: hi, greedy: greedy, subs: []*hir{sub},
		minLen: noLen, maxLen: noLen, looks: sub.looks, captures: sub.captures}
	if sub.minLen != noLen {
		if over, n := bits.Mul64(uint64(sub.minLen), lo); over != 0 || n > math.MaxInt {
			h.minLen = math.MaxInt
		} else {
			h.minLen = int(n)
		}
	}
	if sub.maxLen != noLen && hi != unlimited {
		if over, n := bits.Mul64(uint64(sub.maxLen), hi); over == 0 && n <= math.MaxInt {
			h.maxLen = int(n)
		}
	}
	if lo > 0 {
		h.prefix, h.suffix = sub.prefix, sub.suffix
	}
	return h
}

func newCapture(index uint32, name string, sub *hir) *hir {
	return &hir{kind: hirCapture, index: index, name: name, subs: []*hir{sub}, minLen: sub.minLen, maxLen: sub.maxLen,
		looks: sub.looks, prefix: sub.prefix, suffix: sub.suffix, captures: true}
}

func newConcat(subs []*hir) *hir {
	var out []*hir
	var lit []byte
	flush := func() {
		if len(lit) > 0 {
			out = append(out, newLiteral(string(lit)))
			lit = nil
		}
	}
	var prior *hir // a literal that nothing was joined to yet
	put := func(h *hir) {
		if h.kind == hirLiteral {
			switch {
			case prior != nil:
				lit = append(append(lit, prior.lit...), h.lit...)
				prior = nil
			case len(lit) > 0:
				lit = append(lit, h.lit...)
			default:
				prior = h
			}
			return
		}
		if prior != nil {
			out = append(out, prior)
			prior = nil
		}
		flush()
		out = append(out, h)
	}
	for _, sub := range subs {
		switch sub.kind {
		case hirConcat:
			for _, s := range sub.subs {
				put(s)
			}
		case hirEmpty:
		default:
			put(sub)
		}
	}
	if prior != nil {
		out = append(out, prior)
	}
	flush()
	switch len(out) {
	case 0:
		return newEmpty()
	case 1:
		return out[0]
	}
	h := &hir{kind: hirConcat, subs: out, altLiteral: true, only: true}
	for _, s := range out {
		h.looks |= s.looks
		h.captures = h.captures || s.captures
		h.altLiteral = h.altLiteral && s.altLiteral
		h.only = h.only && s.only
		if h.minLen != noLen {
			switch {
			case s.minLen == noLen:
				h.minLen = noLen
			case h.minLen > math.MaxInt-s.minLen:
				h.minLen = math.MaxInt
			default:
				h.minLen += s.minLen
			}
		}
		if h.maxLen != noLen {
			if s.maxLen == noLen || h.maxLen > math.MaxInt-s.maxLen {
				h.maxLen = noLen
			} else {
				h.maxLen += s.maxLen
			}
		}
	}
	for _, s := range out {
		h.prefix |= s.prefix
		if s.maxLen != 0 {
			break
		}
	}
	for _, s := range slices.Backward(out) {
		h.suffix |= s.suffix
		if s.maxLen != 0 {
			break
		}
	}
	return h
}

func newAlternation(subs []*hir) *hir {
	out := make([]*hir, 0, len(subs))
	for _, s := range subs {
		if s.kind == hirAlternation {
			out = append(out, s.subs...)
		} else {
			out = append(out, s)
		}
	}
	switch len(out) {
	case 0:
		return newFail()
	case 1:
		return out[0]
	}
	if c := joinSingletons(out); c != nil {
		return newClass(c)
	}
	if c := joinClasses(out); c != nil {
		return newClass(c)
	}
	if h := liftCommonPrefix(out); h != nil {
		return h
	}
	h := &hir{kind: hirAlternation, subs: out, minLen: out[0].minLen, maxLen: out[0].maxLen,
		prefix: math.MaxUint32, suffix: math.MaxUint32, altLiteral: true}
	for _, s := range out {
		h.looks |= s.looks
		h.prefix &= s.prefix
		h.suffix &= s.suffix
		h.captures = h.captures || s.captures
		h.altLiteral = h.altLiteral && s.only
		if h.minLen != noLen {
			h.minLen = min(h.minLen, s.minLen) // noLen is the smallest
		}
		if h.maxLen != noLen {
			if s.maxLen == noLen {
				h.maxLen = noLen
			} else {
				h.maxLen = max(h.maxLen, s.maxLen)
			}
		}
	}
	return h
}

// joinSingletons makes the class of an alternation of single characters.
func joinSingletons(hs []*hir) *class {
	for _, h := range hs {
		if h.kind != hirLiteral {
			return nil
		}
		if _, n := utf8.DecodeRuneInString(h.lit); n != len(h.lit) {
			return nil
		}
	}
	c := &class{ranges: make([]runeRange, len(hs))}
	for i, h := range hs {
		r, _ := utf8.DecodeRuneInString(h.lit)
		c.ranges[i] = runeRange{r, r}
	}
	c.canonicalize()
	return c
}

// joinClasses makes one class of an alternation of classes. A class of the
// mode without Unicode is ASCII when it gets here, so it can join.
func joinClasses(hs []*hir) *class {
	n := 0
	for _, h := range hs {
		if h.kind != hirClass {
			return nil
		}
		n += len(h.cls.ranges)
	}
	c := &class{ranges: make([]runeRange, 0, n)}
	for _, h := range hs {
		c.ranges = append(c.ranges, h.cls.ranges...)
	}
	c.canonicalize()
	return c
}

// liftCommonPrefix turns ab|ac into a(?:b|c) if all alternatives are
// concatenations with the same beginning; nil if they are not.
func liftCommonPrefix(hs []*hir) *hir {
	if hs[0].kind != hirConcat {
		return nil
	}
	prefix := hs[0].subs
	for _, h := range hs[1:] {
		if h.kind != hirConcat {
			return nil
		}
		n := 0
		for n < len(prefix) && n < len(h.subs) && sameHir(prefix[n], h.subs[n]) {
			n++
		}
		if prefix = prefix[:n]; n == 0 {
			return nil
		}
	}
	alts := make([]*hir, len(hs))
	for i, h := range hs {
		alts[i] = newConcat(h.subs[len(prefix):])
	}
	return newConcat(append(slices.Clone(prefix), newAlternation(alts)))
}

func sameHir(a, b *hir) bool {
	if a == b {
		return true
	}
	if a.kind != b.kind || a.look != b.look || a.lit != b.lit || a.min != b.min || a.max != b.max || a.greedy != b.greedy ||
		a.index != b.index || a.name != b.name || len(a.subs) != len(b.subs) {
		return false
	}
	if a.kind == hirClass && (a.cls.bytes != b.cls.bytes || !slices.Equal(a.cls.ranges, b.cls.ranges)) {
		return false
	}
	for i := range a.subs {
		if !sameHir(a.subs[i], b.subs[i]) {
			return false
		}
	}
	return true
}
