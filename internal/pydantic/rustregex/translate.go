// Translated from regex-syntax 0.8.11: src/hir/translate.rs, with the
// options that the regex crate uses for &str patterns (only valid UTF-8 can
// match, the line terminator is \n).

package rustregex

import (
	"slices"
	"unicode/utf8"
)

// asciiClasses are the classes [:name:].
var asciiClasses = map[string][]runeRange{
	"alnum":  {{'0', '9'}, {'A', 'Z'}, {'a', 'z'}},
	"alpha":  {{'A', 'Z'}, {'a', 'z'}},
	"ascii":  {{0, 0x7f}},
	"blank":  {{'\t', '\t'}, {' ', ' '}},
	"cntrl":  {{0, 0x1f}, {0x7f, 0x7f}},
	"digit":  {{'0', '9'}},
	"graph":  {{'!', '~'}},
	"lower":  {{'a', 'z'}},
	"print":  {{' ', '~'}},
	"punct":  {{'!', '/'}, {':', '@'}, {'[', '`'}, {'{', '~'}},
	"space":  {{'\t', '\r'}, {' ', ' '}},
	"upper":  {{'A', 'Z'}},
	"word":   {{'0', '9'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}},
	"xdigit": {{'0', '9'}, {'A', 'F'}, {'a', 'f'}},
}

type hirFlags struct {
	caseInsensitive   bool
	multiLine         bool
	dotMatchesNewLine bool
	swapGreed         bool
	noUnicode         bool
	crlf              bool
}

type translator struct {
	flags hirFlags
	// Classes that were made, by a hash of their ranges: a pattern can
	// write the same large class thousands of times.
	classes map[uint64][]*class
}

func (t *translator) fail(s span, msg string) {
	panic(&syntaxError{msg: msg, span: s})
}

func translate(n *node) (h *hir, err *syntaxError) {
	defer func() {
		if e := recover(); e != nil {
			var ok bool
			if err, ok = e.(*syntaxError); !ok {
				panic(e)
			}
			h = nil
		}
	}()
	t := &translator{classes: map[uint64][]*class{}}
	return t.expr(n), nil
}

func (t *translator) setFlags(items []flagItem) {
	on := true
	for _, it := range items {
		switch it.flag {
		case '-':
			on = false
		case 'i':
			t.flags.caseInsensitive = on
		case 'm':
			t.flags.multiLine = on
		case 's':
			t.flags.dotMatchesNewLine = on
		case 'U':
			t.flags.swapGreed = on
		case 'u':
			t.flags.noUnicode = !on
		case 'R':
			t.flags.crlf = on
		}
	}
}

// intern returns the class equal to c that was made first.
func (t *translator) intern(c *class) *class {
	h := uint64(14695981039346656037)
	for _, r := range c.ranges {
		h = (h ^ uint64(r.lo)<<32 ^ uint64(r.hi)) * 1099511628211
	}
	for _, o := range t.classes[h] {
		if o.bytes == c.bytes && slices.Equal(o.ranges, c.ranges) {
			return o
		}
	}
	c.ranges = slices.Clip(c.ranges)
	t.classes[h] = append(t.classes[h], c)
	return c
}

func (t *translator) class(c *class) *hir { return newClass(t.intern(c)) }

func (t *translator) expr(n *node) *hir {
	switch n.kind {
	case nodeFlags:
		// Flags hold until the end of the group that they are in.
		t.setFlags(n.flags)
	case nodeLiteral:
		c := t.literal(n)
		if t.flags.caseInsensitive {
			if t.flags.noUnicode {
				if l := c | 0x20; c < utf8.RuneSelf && 'a' <= l && l <= 'z' {
					return t.class(&class{ranges: []runeRange{{l - 32, l - 32}, {l, l}}, bytes: true})
				}
			} else if len(foldingsIn(c, c)) > 0 {
				cls := &class{ranges: []runeRange{{c, c}}}
				cls.caseFold()
				return t.class(cls)
			}
		}
		return newLiteral(string(c))
	case nodeDot:
		return t.dot(n.span)
	case nodeAssertion:
		return newLook(t.assertion(n.sub))
	case nodePerl:
		return t.class(t.perlClass(n))
	case nodeUnicode:
		return t.class(t.unicodeClass(n))
	case nodeBracketed:
		return t.class(t.bracketed(n))
	case nodeRepetition:
		sub := t.expr(n.subs[0])
		return newRepetition(n.min, n.max, n.lazy == t.flags.swapGreed, sub)
	case nodeGroup:
		old := t.flags
		t.setFlags(n.flags)
		sub := t.expr(n.subs[0])
		t.flags = old
		if n.index == 0 {
			return sub
		}
		return newCapture(n.index, n.name, sub)
	case nodeConcat, nodeAlternation:
		subs := make([]*hir, len(n.subs))
		for i, sub := range n.subs {
			subs[i] = t.expr(sub)
		}
		if n.kind == nodeConcat {
			return newConcat(subs)
		}
		return newAlternation(subs)
	}
	return newEmpty()
}

// literal is the character of n. Without Unicode, \xNN is a byte, and one
// above \x7f could match what is not UTF-8.
func (t *translator) literal(n *node) rune {
	if t.flags.noUnicode && n.hexByte && n.c > 0x7f {
		t.fail(n.span, errInvalidUTF8)
	}
	return n.c
}

func (t *translator) dot(s span) *hir {
	if t.flags.noUnicode {
		t.fail(s, errInvalidUTF8)
	}
	var c class
	switch {
	case t.flags.dotMatchesNewLine:
		c.ranges = []runeRange{{0, utf8.MaxRune}}
	case t.flags.crlf:
		c.ranges = []runeRange{{0, 9}, {11, 12}, {14, utf8.MaxRune}}
	default:
		c.ranges = []runeRange{{0, 9}, {11, utf8.MaxRune}}
	}
	return t.class(&c)
}

func (t *translator) assertion(kind byte) lookKind {
	line := func(text, lf, crlf lookKind) lookKind {
		switch {
		case !t.flags.multiLine:
			return text
		case t.flags.crlf:
			return crlf
		}
		return lf
	}
	word := func(ascii, unicode lookKind) lookKind {
		if t.flags.noUnicode {
			return ascii
		}
		return unicode
	}
	switch kind {
	case assertStartLine:
		return line(lookStart, lookStartLF, lookStartCRLF)
	case assertEndLine:
		return line(lookEnd, lookEndLF, lookEndCRLF)
	case assertStartText:
		return lookStart
	case assertEndText:
		return lookEnd
	case assertWordBoundary:
		return word(lookWordASCII, lookWordUnicode)
	case assertNotWordBoundary:
		return word(lookWordASCIINegate, lookWordUnicodeNegate)
	case assertWordStart:
		return word(lookWordStartASCII, lookWordStartUnicode)
	case assertWordEnd:
		return word(lookWordEndASCII, lookWordEndUnicode)
	case assertWordStartHalf:
		return word(lookWordStartHalfASCII, lookWordStartHalfUnicode)
	}
	return word(lookWordEndHalfASCII, lookWordEndHalfUnicode)
}

func (t *translator) perlClass(n *node) *class {
	c := &class{folded: true, bytes: t.flags.noUnicode}
	switch {
	case t.flags.noUnicode:
		c.ranges = asciiClasses[map[byte]string{'d': "digit", 's': "space", 'w': "word"}[n.sub]]
	case n.sub == 'd':
		c.ranges = perlDigit()
	case n.sub == 's':
		c.ranges = perlSpace()
	default:
		c.ranges = perlWord()
	}
	if n.negated {
		c.negate()
	}
	t.checkBytes(c, n.span)
	return c
}

// checkBytes fails if a class of the mode without Unicode is not ASCII.
func (t *translator) checkBytes(c *class, s span) {
	if c.bytes && !c.isASCII() {
		t.fail(s, errInvalidUTF8)
	}
}

// foldAndNegate folds first: (?i)[^x] would else match every character.
func (t *translator) foldAndNegate(c *class, negated bool, s span) {
	if t.flags.caseInsensitive {
		c.caseFold()
	}
	if negated {
		c.negate()
	}
	t.checkBytes(c, s)
}

func (t *translator) unicodeClass(n *node) *class {
	if t.flags.noUnicode {
		t.fail(n.span, errUnicodeNotAllowed)
	}
	var rs []runeRange
	var msg string
	if n.byValue {
		rs, msg = unicodeClassByValue(n.name, n.value)
	} else {
		rs, msg = unicodeClassByName(n.name)
	}
	if msg != "" {
		t.fail(n.span, msg)
	}
	c := &class{ranges: rs}
	t.foldAndNegate(c, n.negated, n.span)
	return c
}

// builder collects the items of a class; its ranges are put in order when
// all are there.
type builder struct {
	ranges []runeRange
	folded bool
}

func (b *builder) add(c *class) {
	b.ranges = append(b.ranges, c.ranges...)
	b.folded = b.folded && c.folded
}

func (t *translator) finish(b *builder) *class {
	c := &class{ranges: b.ranges, folded: b.folded, bytes: t.flags.noUnicode}
	c.canonicalize()
	return c
}

func (t *translator) bracketed(n *node) *class {
	b := builder{folded: true}
	t.classItem(n.subs[0], &b)
	c := t.finish(&b)
	t.foldAndNegate(c, n.negated, n.span)
	return c
}

func (t *translator) classItem(n *node, b *builder) {
	switch n.kind {
	case nodeLiteral:
		c := t.classLiteral(n)
		b.ranges = append(b.ranges, runeRange{c, c})
		b.folded = false
	case nodeRange:
		b.ranges = append(b.ranges, runeRange{t.classLiteral(n.subs[0]), t.classLiteral(n.subs[1])})
		b.folded = false
	case nodeASCII:
		c := &class{ranges: asciiClasses[n.name], bytes: t.flags.noUnicode}
		t.foldAndNegate(c, n.negated, n.span)
		b.add(c)
	case nodeUnicode:
		b.add(t.unicodeClass(n))
	case nodePerl:
		b.add(t.perlClass(n))
	case nodeBracketed:
		b.add(t.bracketed(n))
	case nodeUnion:
		for _, item := range n.subs {
			t.classItem(item, b)
		}
	case nodeBinaryOp:
		operand := func(n *node) *class {
			b := builder{folded: true}
			t.classItem(n, &b)
			return t.finish(&b)
		}
		first, ops := binaryOps(n)
		lhs := operand(first)
		for _, op := range ops {
			rhs := operand(op.subs[1])
			if t.flags.caseInsensitive {
				rhs.caseFold()
				lhs.caseFold()
			}
			switch op.sub {
			case '&':
				lhs.intersect(rhs)
			case '-':
				lhs.difference(rhs)
			case '~':
				lhs.symmetricDifference(rhs)
			}
		}
		b.add(lhs)
	}
}

func (t *translator) classLiteral(n *node) rune {
	c := t.literal(n)
	if t.flags.noUnicode && c > 0x7f {
		t.fail(n.span, errUnicodeNotAllowed)
	}
	return c
}
