package rustregex

import (
	"math/rand/v2"
	"slices"
	"sort"
	"unicode/utf8"
)

// The engine is not a translation. The crate searches bytes with several
// engines; Compile needs only the answer whether there is a match, which
// one engine over characters gives: an NFA whose sets of states are
// remembered as a DFA (dfa.go).

type instOp uint8

const (
	instMatch instOp = iota
	instSplit        // goes to out and out1
	instRune         // consumes a character of set arg
	instLook         // goes to out if the look-around arg holds
	instFail
)

type inst struct {
	op        instOp
	arg       int32
	out, out1 int32
}

type prog struct {
	insts    []inst
	start    int32
	anchored bool // every match begins at the start of the text
	looks    lookSet
	sets     [][]runeRange

	// The characters fall into kinds that no set tells apart. The end of
	// the text is one more, the last.
	ascii  [utf8.RuneSelf]int32
	bounds []rune  // where intervals of characters of one kind begin
	kinds  []int32 // the kind of each interval
	reps   []rune  // a character of each kind
	after  []uint8 // what look-arounds see of each kind (context*)
}

// What a look-around can see of the character before or after it.
const (
	contextEdge uint8 = 1 << iota // the start or the end of the text
	contextLF
	contextCR
	contextUnicodeWord
	contextASCIIWord
)

type compiler struct {
	prog *prog
	sets map[*class]int32
	runs map[rune]int32
}

func compileProg(h *hir) *prog {
	p := &prog{anchored: h.prefix.contains(lookStart), looks: h.looks}
	c := compiler{prog: p, sets: map[*class]int32{}, runs: map[rune]int32{}}
	match := c.add(inst{op: instMatch})
	p.start = c.compile(h, match)
	p.partition()
	return p
}

func (c *compiler) add(i inst) int32 {
	c.prog.insts = append(c.prog.insts, i)
	return int32(len(c.prog.insts) - 1)
}

func (c *compiler) addSet(rs []runeRange) int32 {
	c.prog.sets = append(c.prog.sets, rs)
	return int32(len(c.prog.sets) - 1)
}

// compile adds the instructions of h, after which it goes on at next, and
// returns the first. Which alternative comes first does not matter.
func (c *compiler) compile(h *hir, next int32) int32 {
	switch h.kind {
	case hirLiteral:
		for s := h.lit; s != ""; {
			r, n := utf8.DecodeLastRuneInString(s)
			s = s[:len(s)-n]
			set, ok := c.runs[r]
			if !ok {
				set = c.addSet([]runeRange{{r, r}})
				c.runs[r] = set
			}
			next = c.add(inst{op: instRune, arg: set, out: next})
		}
		return next
	case hirClass:
		if len(h.cls.ranges) == 0 {
			return c.add(inst{op: instFail})
		}
		set, ok := c.sets[h.cls]
		if !ok {
			set = c.addSet(h.cls.ranges)
			c.sets[h.cls] = set
		}
		return c.add(inst{op: instRune, arg: set, out: next})
	case hirLook:
		return c.add(inst{op: instLook, arg: int32(h.look), out: next})
	case hirCapture:
		return c.compile(h.subs[0], next)
	case hirConcat:
		for _, sub := range slices.Backward(h.subs) {
			next = c.compile(sub, next)
		}
		return next
	case hirAlternation:
		start := c.compile(h.subs[len(h.subs)-1], next)
		for _, sub := range slices.Backward(h.subs[:len(h.subs)-1]) {
			start = c.add(inst{op: instSplit, out: c.compile(sub, next), out1: start})
		}
		return start
	case hirRepetition:
		sub := h.subs[0]
		if h.max == unlimited {
			loop := c.add(inst{op: instSplit, out1: next})
			start := c.compile(sub, loop)
			c.prog.insts[loop].out = start
			if h.min == 0 {
				return loop
			}
			for range h.min - 1 {
				start = c.compile(sub, start)
			}
			return start
		}
		start := next
		for range h.max - h.min {
			start = c.add(inst{op: instSplit, out: c.compile(sub, start), out1: next})
		}
		for range h.min {
			start = c.compile(sub, start)
		}
		return start
	}
	return next
}

// partition finds the kinds of characters. Each set has a random number,
// and what tells the characters of an interval from others is the
// exclusive or of the numbers of the sets that they are in.
func (p *prog) partition() {
	sets := p.sets
	if p.looks&looksLF != 0 || p.looks&looksCR != 0 {
		sets = append(slices.Clip(sets), []runeRange{{'\n', '\n'}}, []runeRange{{'\r', '\r'}})
	}
	if p.looks&looksUnicodeWord != 0 {
		sets = append(slices.Clip(sets), perlWord())
	}
	if p.looks&looksASCIIWord != 0 {
		sets = append(slices.Clip(sets), asciiClasses["word"])
	}
	type mark [2]uint64
	type edge struct {
		at rune
		mark
	}
	edges := []edge{{at: 0}}
	for _, rs := range sets {
		m := mark{rand.Uint64(), rand.Uint64()}
		for _, r := range rs {
			edges = append(edges, edge{r.lo, m})
			if r.hi < utf8.MaxRune {
				edges = append(edges, edge{r.hi + 1, m})
			}
		}
	}
	slices.SortFunc(edges, func(a, b edge) int { return int(a.at - b.at) })
	var now mark
	kinds := map[mark]int32{}
	for i := 0; i < len(edges); {
		at := edges[i].at
		for ; i < len(edges) && edges[i].at == at; i++ {
			now[0] ^= edges[i].mark[0]
			now[1] ^= edges[i].mark[1]
		}
		kind, ok := kinds[now]
		if !ok {
			kind = int32(len(p.reps))
			kinds[now] = kind
			p.reps = append(p.reps, at)
			p.after = append(p.after, contextOf(at))
		}
		if n := len(p.kinds); n == 0 || p.kinds[n-1] != kind {
			p.bounds = append(p.bounds, at)
			p.kinds = append(p.kinds, kind)
		}
	}
	p.after = append(p.after, contextEdge)
	for r := range rune(utf8.RuneSelf) {
		p.ascii[r] = p.findKind(r)
	}
}

func contextOf(r rune) uint8 {
	var c uint8
	switch r {
	case '\n':
		c = contextLF
	case '\r':
		c = contextCR
	}
	if rangesContain(asciiClasses["word"], r) {
		c |= contextASCIIWord | contextUnicodeWord
	} else if r >= utf8.RuneSelf && rangesContain(perlWord(), r) {
		c |= contextUnicodeWord
	}
	return c
}

func (p *prog) findKind(r rune) int32 {
	return p.kinds[sort.Search(len(p.bounds), func(i int) bool { return p.bounds[i] > r })-1]
}

// contextMask leaves of a context what the look-arounds of p can see, so
// that others do not make more states.
func (p *prog) contextMask() uint8 {
	var m uint8
	if p.looks != 0 {
		m |= contextEdge
	}
	if p.looks&looksLF != 0 {
		m |= contextLF
	}
	if p.looks&looksCR != 0 {
		m |= contextLF | contextCR
	}
	if p.looks&looksUnicodeWord != 0 {
		m |= contextUnicodeWord
	}
	if p.looks&looksASCIIWord != 0 {
		m |= contextASCIIWord
	}
	return m
}

// satisfied returns the look-arounds that hold between two characters.
func satisfied(before, after uint8) lookSet {
	var s lookSet
	put := func(l lookKind, holds bool) {
		if holds {
			s |= lookBit(l)
		}
	}
	atStart, atEnd := before&contextEdge != 0, after&contextEdge != 0
	put(lookStart, atStart)
	put(lookEnd, atEnd)
	put(lookStartLF, atStart || before&contextLF != 0)
	put(lookEndLF, atEnd || after&contextLF != 0)
	// Not between \r and \n.
	put(lookStartCRLF, atStart || before&contextLF != 0 || before&contextCR != 0 && after&contextLF == 0)
	put(lookEndCRLF, atEnd || after&contextCR != 0 || after&contextLF != 0 && before&contextCR == 0)
	word := func(bit uint8, boundary, negate, start, end, startHalf, endHalf lookKind) {
		b, a := before&bit != 0, after&bit != 0
		put(boundary, b != a)
		put(negate, b == a)
		put(start, !b && a)
		put(end, b && !a)
		put(startHalf, !b)
		put(endHalf, !a)
	}
	word(contextASCIIWord, lookWordASCII, lookWordASCIINegate, lookWordStartASCII, lookWordEndASCII,
		lookWordStartHalfASCII, lookWordEndHalfASCII)
	word(contextUnicodeWord, lookWordUnicode, lookWordUnicodeNegate, lookWordStartUnicode, lookWordEndUnicode,
		lookWordStartHalfUnicode, lookWordEndHalfUnicode)
	return s
}
