// Translated from regex-syntax 0.8.11: src/ast/parse.rs, with the options
// that the regex crate uses (nest limit 250, no octal escapes).

package rustregex

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const nestLimit = 250

const eof = rune(-1)

type parser struct {
	pattern          string
	pos              position
	captureIndex     uint32
	ignoreWhitespace bool
	stackGroup       []groupState
	stackClass       []classState
	captureNames     map[string]span
}

// groupState is an open group, or an alternation if group is nil.
type groupState struct {
	concat           *node // what comes before the group
	group            *node
	ignoreWhitespace bool
	alternation      *node
}

// classState is an open bracket (set and the union that it belongs to), or
// an operator with its left side.
type classState struct {
	union *node
	set   *node
	op    byte
	lhs   *node
}

// The parser stops at the first error: fail panics with it, and parse
// returns it.
func (p *parser) fail(s span, msg string) {
	panic(&syntaxError{msg: msg, span: s})
}

func parse(pattern string) (n *node, err *syntaxError) {
	defer func() {
		if e := recover(); e != nil {
			var ok bool
			if err, ok = e.(*syntaxError); !ok {
				panic(e)
			}
			n = nil
		}
	}()
	p := &parser{pattern: pattern, pos: position{0, 1, 1}, captureNames: map[string]span{}}
	n = p.parse()
	p.checkNesting(n, 0)
	return n, nil
}

func (p *parser) eof() bool { return p.pos.offset == len(p.pattern) }

// char is the character at the position; the caller has seen that there is
// one.
func (p *parser) char() rune {
	c, _ := p.decode(p.pos.offset)
	return c
}

func (p *parser) decode(i int) (rune, int) {
	if i >= len(p.pattern) {
		return eof, 0
	}
	if b := p.pattern[i]; b < utf8.RuneSelf {
		return rune(b), 1
	}
	return utf8.DecodeRuneInString(p.pattern[i:])
}

// bump goes to the next character and tells whether there is one.
func (p *parser) bump() bool {
	if p.eof() {
		return false
	}
	c, n := p.decode(p.pos.offset)
	if c == '\n' {
		p.pos.line++
		p.pos.column = 1
	} else {
		p.pos.column++
	}
	p.pos.offset += n
	return !p.eof()
}

func (p *parser) bumpIf(prefix string) bool {
	if !strings.HasPrefix(p.pattern[p.pos.offset:], prefix) {
		return false
	}
	for range len(prefix) {
		p.bump()
	}
	return true
}

func (p *parser) isLookaroundPrefix() bool {
	return p.bumpIf("?=") || p.bumpIf("?!") || p.bumpIf("?<=") || p.bumpIf("?<!")
}

func (p *parser) bumpAndBumpSpace() bool {
	if !p.bump() {
		return false
	}
	p.bumpSpace()
	return !p.eof()
}

// bumpSpace skips white space and comments if the flag x is set.
func (p *parser) bumpSpace() {
	if !p.ignoreWhitespace {
		return
	}
	for !p.eof() {
		switch c := p.char(); {
		case isWhitespace(c):
			p.bump()
		case c == '#':
			for !p.eof() {
				c := p.char()
				p.bump()
				if c == '\n' {
					break
				}
			}
		default:
			return
		}
	}
}

// peek is the character after the one at the position, or eof.
func (p *parser) peek() rune {
	if p.eof() {
		return eof
	}
	_, n := p.decode(p.pos.offset)
	c, _ := p.decode(p.pos.offset + n)
	return c
}

func (p *parser) peekSpace() rune {
	if !p.ignoreWhitespace {
		return p.peek()
	}
	if p.eof() {
		return eof
	}
	_, n := p.decode(p.pos.offset)
	start := p.pos.offset + n
	inComment := false
	for i, c := range p.pattern[start:] {
		if isWhitespace(c) {
			// As in the original, where a newline does not end a comment.
			continue
		} else if !inComment && c == '#' {
			inComment = true
		} else if inComment && c == '\n' {
			inComment = false
		} else {
			start += i
			break
		}
	}
	c, _ := p.decode(start)
	return c
}

func (p *parser) span() span { return splat(p.pos) }

func (p *parser) spanChar() span {
	c, n := p.decode(p.pos.offset)
	next := position{p.pos.offset + n, p.pos.line, p.pos.column + 1}
	if c == '\n' {
		next.line++
		next.column = 1
	}
	return span{p.pos, next}
}

func (p *parser) parse() *node {
	concat := &node{kind: nodeConcat, span: p.span()}
	for {
		p.bumpSpace()
		if p.eof() {
			break
		}
		switch c := p.char(); c {
		case '(':
			concat = p.pushGroup(concat)
		case ')':
			concat = p.popGroup(concat)
		case '|':
			concat = p.pushAlternate(concat)
		case '[':
			concat.subs = append(concat.subs, p.parseSetClass())
		case '?':
			p.parseUncountedRepetition(concat, 0, 1)
		case '*':
			p.parseUncountedRepetition(concat, 0, unlimited)
		case '+':
			p.parseUncountedRepetition(concat, 1, unlimited)
		case '{':
			p.parseCountedRepetition(concat)
		default:
			concat.subs = append(concat.subs, p.parsePrimitive())
		}
	}
	return p.popGroupEnd(concat)
}

func (p *parser) pushAlternate(concat *node) *node {
	concat.span.end = p.pos
	if n := len(p.stackGroup); n > 0 && p.stackGroup[n-1].alternation != nil {
		alt := p.stackGroup[n-1].alternation
		alt.subs = append(alt.subs, concat.joined())
	} else {
		alt := &node{kind: nodeAlternation, span: span{concat.span.start, p.pos}, subs: []*node{concat.joined()}}
		p.stackGroup = append(p.stackGroup, groupState{alternation: alt})
	}
	p.bump()
	return &node{kind: nodeConcat, span: p.span()}
}

func (p *parser) pushGroup(concat *node) *node {
	group := p.parseGroup()
	state := flagState(group.flags, 'x')
	if group.kind == nodeFlags {
		if state >= 0 {
			p.ignoreWhitespace = state == 1
		}
		concat.subs = append(concat.subs, group)
		return concat
	}
	p.stackGroup = append(p.stackGroup, groupState{concat: concat, group: group, ignoreWhitespace: p.ignoreWhitespace})
	if state >= 0 {
		p.ignoreWhitespace = state == 1
	}
	return &node{kind: nodeConcat, span: p.span()}
}

func (p *parser) popGroupState() (groupState, bool) {
	n := len(p.stackGroup)
	if n == 0 {
		return groupState{}, false
	}
	s := p.stackGroup[n-1]
	p.stackGroup = p.stackGroup[:n-1]
	return s, true
}

func (p *parser) popGroup(groupConcat *node) *node {
	s, ok := p.popGroupState()
	alt := s.alternation
	if ok && alt != nil {
		s, ok = p.popGroupState()
	}
	if !ok {
		p.fail(p.spanChar(), errGroupUnopened)
	}
	p.ignoreWhitespace = s.ignoreWhitespace
	groupConcat.span.end = p.pos
	p.bump()
	group := s.group
	group.span.end = p.pos
	if alt != nil {
		alt.span.end = groupConcat.span.end
		alt.subs = append(alt.subs, groupConcat.joined())
		group.subs = []*node{alt.joined()}
	} else {
		group.subs = []*node{groupConcat.joined()}
	}
	s.concat.subs = append(s.concat.subs, group)
	return s.concat
}

func (p *parser) popGroupEnd(concat *node) *node {
	concat.span.end = p.pos
	s, ok := p.popGroupState()
	if !ok {
		return concat.joined()
	}
	if s.group != nil {
		p.fail(s.group.span, errGroupUnclosed)
	}
	alt := s.alternation
	alt.span.end = p.pos
	alt.subs = append(alt.subs, concat.joined())
	if s, ok := p.popGroupState(); ok {
		p.fail(s.group.span, errGroupUnclosed)
	}
	return alt
}

// repeated takes the expression that a repetition is about from concat.
func (p *parser) repeated(concat *node) *node {
	n := len(concat.subs)
	if n == 0 || concat.subs[n-1].kind == nodeEmpty || concat.subs[n-1].kind == nodeFlags {
		p.fail(p.span(), errRepetitionMissing)
	}
	return concat.subs[n-1]
}

func (p *parser) parseUncountedRepetition(concat *node, lo, hi uint64) {
	sub := p.repeated(concat)
	lazy := false
	if p.bump() && p.char() == '?' {
		lazy = true
		p.bump()
	}
	concat.subs[len(concat.subs)-1] = &node{kind: nodeRepetition, span: span{sub.span.start, p.pos},
		min: lo, max: hi, lazy: lazy, subs: []*node{sub}}
}

func (p *parser) parseCountedRepetition(concat *node) {
	start := p.pos
	sub := p.repeated(concat)
	unclosed := func() { p.fail(span{start, p.pos}, errRepetitionCountUnclosed) }
	if !p.bumpAndBumpSpace() {
		unclosed()
	}
	// The error of the first number comes after those of the braces.
	lo, countSpan, countErr := p.parseDecimal()
	if p.eof() {
		unclosed()
	}
	hi := lo
	if p.char() == ',' {
		if !p.bumpAndBumpSpace() {
			unclosed()
		}
		if countErr != "" {
			p.fail(countSpan, countErr)
		}
		hi = unlimited
		if p.char() != '}' {
			if hi, countSpan, countErr = p.parseDecimal(); countErr != "" {
				p.fail(countSpan, countErr)
			}
		}
	} else if countErr != "" {
		p.fail(countSpan, countErr)
	}
	if p.eof() || p.char() != '}' {
		unclosed()
	}
	lazy := false
	if p.bumpAndBumpSpace() && p.char() == '?' {
		lazy = true
		p.bump()
	}
	if lo > hi {
		p.fail(span{start, p.pos}, errRepetitionCountInvalid)
	}
	concat.subs[len(concat.subs)-1] = &node{kind: nodeRepetition, span: span{sub.span.start, p.pos},
		min: lo, max: hi, lazy: lazy, subs: []*node{sub}}
}

// parseGroup parses the beginning of a group, up to its first expression,
// or flags like (?i).
func (p *parser) parseGroup() *node {
	open := p.spanChar()
	p.bump()
	p.bumpSpace()
	if p.isLookaroundPrefix() {
		p.fail(span{open.start, p.pos}, errUnsupportedLookAround)
	}
	inner := p.span()
	if p.bumpIf("?P<") || p.bumpIf("?<") {
		index := p.nextCaptureIndex(open)
		return &node{kind: nodeGroup, span: open, index: index, name: p.parseCaptureName()}
	}
	if !p.bumpIf("?") {
		return &node{kind: nodeGroup, span: open, index: p.nextCaptureIndex(open)}
	}
	if p.eof() {
		p.fail(open, errGroupUnclosed)
	}
	flags := p.parseFlags()
	end := p.char()
	p.bump()
	if end == ')' {
		// Empty flags, (?), are a repetition without its expression.
		if len(flags) == 0 {
			p.fail(inner, errRepetitionMissing)
		}
		return &node{kind: nodeFlags, span: span{open.start, p.pos}, flags: flags}
	}
	return &node{kind: nodeGroup, span: open, flags: flags}
}

func (p *parser) nextCaptureIndex(s span) uint32 {
	if p.captureIndex == math.MaxUint32 {
		p.fail(s, errCaptureLimitExceeded)
	}
	p.captureIndex++
	return p.captureIndex
}

func isCaptureChar(c rune, first bool) bool {
	if c < utf8.RuneSelf {
		return c == '_' || 'a' <= c|0x20 && c|0x20 <= 'z' || !first && (c == '.' || c == '[' || c == ']' || '0' <= c && c <= '9')
	}
	return isAlphabetic(c) || !first && isNumeric(c)
}

func (p *parser) parseCaptureName() string {
	if p.eof() {
		p.fail(p.span(), errGroupNameUnexpectedEOF)
	}
	start := p.pos
	for p.char() != '>' {
		if !isCaptureChar(p.char(), p.pos == start) {
			p.fail(p.spanChar(), errGroupNameInvalid)
		}
		if !p.bump() {
			break
		}
	}
	end := p.pos
	if p.eof() {
		p.fail(p.span(), errGroupNameUnexpectedEOF)
	}
	p.bump()
	name := p.pattern[start.offset:end.offset]
	if name == "" {
		p.fail(splat(start), errGroupNameEmpty)
	}
	s := span{start, end}
	if original, ok := p.captureNames[name]; ok {
		panic(&syntaxError{msg: errGroupNameDuplicate, span: s, aux: &original})
	}
	p.captureNames[name] = s
	return name
}

func (p *parser) parseFlags() []flagItem {
	var items []flagItem
	var negation *span
	for p.char() != ':' && p.char() != ')' {
		s := p.spanChar()
		msg := errFlagDuplicate
		c := p.char()
		switch c {
		case '-':
			negation = &s
			msg = errFlagRepeatedNegation
		case 'i', 'm', 's', 'U', 'u', 'R', 'x':
			negation = nil
		default:
			p.fail(s, errFlagUnrecognized)
		}
		for _, it := range items {
			if it.flag == byte(c) {
				panic(&syntaxError{msg: msg, span: s, aux: &it.span})
			}
		}
		items = append(items, flagItem{byte(c), s})
		if !p.bump() {
			p.fail(p.span(), errFlagUnexpectedEOF)
		}
	}
	if negation != nil {
		p.fail(*negation, errFlagDanglingNegation)
	}
	return items
}

func (p *parser) parsePrimitive() *node {
	n := &node{kind: nodeLiteral, c: p.char(), span: p.spanChar()}
	switch n.c {
	case '\\':
		return p.parseEscape()
	case '.':
		n.kind = nodeDot
	case '^':
		n.kind, n.sub = nodeAssertion, assertStartLine
	case '$':
		n.kind, n.sub = nodeAssertion, assertEndLine
	}
	p.bump()
	return n
}

func (p *parser) parseEscape() *node {
	start := p.pos
	if !p.bump() {
		p.fail(span{start, p.pos}, errEscapeUnexpectedEOF)
	}
	c := p.char()
	switch c {
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		p.fail(span{start, p.spanChar().end}, errUnsupportedBackreference)
	case 'x', 'u', 'U':
		n := p.parseHex()
		n.span.start = start
		return n
	case 'p', 'P':
		n := p.parseUnicodeClass()
		n.span.start = start
		return n
	case 'd', 's', 'w', 'D', 'S', 'W':
		p.bump()
		return &node{kind: nodePerl, sub: byte(c) | 0x20, negated: c < 'a', span: span{start, p.pos}}
	}

	p.bump()
	n := &node{kind: nodeLiteral, c: c, span: span{start, p.pos}}
	isLetter := 'a' <= c|0x20 && c|0x20 <= 'z'
	if c < utf8.RuneSelf && !isLetter && c != '<' && c != '>' {
		return n // a character that can be escaped (digits are above)
	}
	assertion := func(kind byte) *node {
		n.kind, n.sub = nodeAssertion, kind
		return n
	}
	switch c {
	case 'a':
		n.c = '\a'
	case 'f':
		n.c = '\f'
	case 't':
		n.c = '\t'
	case 'n':
		n.c = '\n'
	case 'r':
		n.c = '\r'
	case 'v':
		n.c = '\v'
	case 'A':
		return assertion(assertStartText)
	case 'z':
		return assertion(assertEndText)
	case 'b':
		assertion(assertWordBoundary)
		if !p.eof() && p.char() == '{' {
			if kind, ok := p.maybeParseSpecialWordBoundary(start); ok {
				n.sub = kind
				n.span.end = p.pos
			}
		}
	case 'B':
		return assertion(assertNotWordBoundary)
	case '<':
		return assertion(assertWordStart)
	case '>':
		return assertion(assertWordEnd)
	default:
		p.fail(n.span, errEscapeUnrecognized)
	}
	return n
}

// maybeParseSpecialWordBoundary parses the braces of \b{start}. If they are
// those of a repetition, it leaves them alone.
func (p *parser) maybeParseSpecialWordBoundary(wbStart position) (byte, bool) {
	valid := func(c rune) bool { return c == '-' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
	start := p.pos
	if !p.bumpAndBumpSpace() {
		p.fail(span{wbStart, p.pos}, errSpecialWordOrRepetition)
	}
	startContents := p.pos
	if !valid(p.char()) {
		p.pos = start
		return 0, false
	}
	var name []rune
	for !p.eof() && valid(p.char()) {
		name = append(name, p.char())
		p.bumpAndBumpSpace()
	}
	if p.eof() || p.char() != '}' {
		p.fail(span{start, p.pos}, errSpecialWordUnclosed)
	}
	end := p.pos
	p.bump()
	switch string(name) {
	case "start":
		return assertWordStart, true
	case "end":
		return assertWordEnd, true
	case "start-half":
		return assertWordStartHalf, true
	case "end-half":
		return assertWordEndHalf, true
	}
	p.fail(span{startContents, end}, errSpecialWordUnrecognized)
	return 0, false
}

func isHex(c rune) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func (p *parser) parseHex() *node {
	kind := p.char()
	if !p.bumpAndBumpSpace() {
		p.fail(p.span(), errEscapeUnexpectedEOF)
	}
	if p.char() == '{' {
		return p.parseHexBrace()
	}
	digits := map[rune]int{'x': 2, 'u': 4, 'U': 8}[kind]
	var hex []byte
	start := p.pos
	for i := range digits {
		if i > 0 && !p.bumpAndBumpSpace() {
			p.fail(p.span(), errEscapeUnexpectedEOF)
		}
		if !isHex(p.char()) {
			p.fail(p.spanChar(), errEscapeHexInvalidDigit)
		}
		hex = append(hex, byte(p.char()))
	}
	// This goes behind the literal, which can be the end.
	p.bumpAndBumpSpace()
	s := span{start, p.pos}
	return &node{kind: nodeLiteral, c: p.hexRune(hex, s), span: s, hexByte: kind == 'x'}
}

// hexRune is the character with the number hex.
func (p *parser) hexRune(hex []byte, s span) rune {
	n, err := strconv.ParseUint(string(hex), 16, 32)
	if err != nil || n > utf8.MaxRune || !utf8.ValidRune(rune(n)) {
		p.fail(s, errEscapeHexInvalid)
	}
	return rune(n)
}

func (p *parser) parseHexBrace() *node {
	var hex []byte
	brace := p.pos
	start := p.spanChar().end
	for p.bumpAndBumpSpace() && p.char() != '}' {
		if !isHex(p.char()) {
			p.fail(p.spanChar(), errEscapeHexInvalidDigit)
		}
		hex = append(hex, byte(p.char()))
	}
	if p.eof() {
		p.fail(span{brace, p.pos}, errEscapeUnexpectedEOF)
	}
	end := p.pos
	p.bumpAndBumpSpace()
	if len(hex) == 0 {
		p.fail(span{brace, p.pos}, errEscapeHexEmpty)
	}
	return &node{kind: nodeLiteral, c: p.hexRune(hex, span{start, end}), span: span{start, p.pos}}
}

// parseDecimal parses the number of a repetition, with an error message.
func (p *parser) parseDecimal() (uint64, span, string) {
	for !p.eof() && isWhitespace(p.char()) {
		p.bump()
	}
	start := p.pos
	var digits []byte
	for !p.eof() && '0' <= p.char() && p.char() <= '9' {
		digits = append(digits, byte(p.char()))
		p.bumpAndBumpSpace()
	}
	s := span{start, p.pos}
	for !p.eof() && isWhitespace(p.char()) {
		p.bumpAndBumpSpace()
	}
	if len(digits) == 0 {
		return 0, s, errRepetitionCountEmpty
	}
	n, err := strconv.ParseUint(string(digits), 10, 32)
	if err != nil {
		return 0, s, errDecimalInvalid
	}
	return n, s, ""
}

func (p *parser) parseSetClass() *node {
	union := &node{kind: nodeUnion, span: p.span()}
	for {
		p.bumpSpace()
		if p.eof() {
			p.failUnclosedClass()
		}
		switch c := p.char(); {
		case c == '[':
			// Inside of brackets this can be [:alpha:].
			if len(p.stackClass) > 0 {
				if n := p.maybeParseASCIIClass(); n != nil {
					union.pushItem(n)
					continue
				}
			}
			union = p.pushClassOpen(union)
		case c == ']':
			var set *node
			if union, set = p.popClass(union); set != nil {
				return set
			}
		case (c == '&' || c == '-' || c == '~') && p.peek() == c:
			p.bump()
			p.bump()
			lhs := p.popClassOp(union.joined())
			p.stackClass = append(p.stackClass, classState{op: byte(c), lhs: lhs})
			union = &node{kind: nodeUnion, span: p.span()}
		default:
			union.pushItem(p.parseSetClassRange())
		}
	}
}

func (p *parser) pushClassOpen(parent *node) *node {
	set, union := p.parseSetClassOpen()
	p.stackClass = append(p.stackClass, classState{union: parent, set: set})
	return union
}

// popClass ends a bracket. It returns the class if it was the outermost
// one, or else the union that goes on.
func (p *parser) popClass(nested *node) (union, set *node) {
	item := p.popClassOp(nested.joined())
	n := len(p.stackClass) - 1
	s := p.stackClass[n]
	p.stackClass = p.stackClass[:n]
	p.bump()
	s.set.span.end = p.pos
	s.set.subs = []*node{item}
	if n == 0 {
		return nil, s.set
	}
	s.union.pushItem(s.set)
	return s.union, nil
}

func (p *parser) failUnclosedClass() {
	for i := len(p.stackClass) - 1; i >= 0; i-- {
		if set := p.stackClass[i].set; set != nil {
			p.fail(set.span, errClassUnclosed)
		}
	}
}

func (p *parser) popClassOp(rhs *node) *node {
	n := len(p.stackClass) - 1
	s := p.stackClass[n]
	if s.set != nil {
		return rhs
	}
	p.stackClass = p.stackClass[:n]
	return &node{kind: nodeBinaryOp, sub: s.op, span: span{s.lhs.span.start, rhs.span.end}, subs: []*node{s.lhs, rhs}}
}

func (p *parser) parseSetClassRange() *node {
	low := p.parseSetClassItem()
	p.bumpSpace()
	if p.eof() {
		p.failUnclosedClass()
	}
	// A hyphen before ] is a literal, and one before another an operator.
	if p.char() != '-' || p.peekSpace() == ']' || p.peekSpace() == '-' {
		if low.kind == nodeAssertion {
			p.fail(low.span, errClassEscapeInvalid)
		}
		return low
	}
	if !p.bumpAndBumpSpace() {
		p.failUnclosedClass()
	}
	high := p.parseSetClassItem()
	s := span{low.span.start, high.span.end}
	for _, n := range []*node{low, high} {
		if n.kind != nodeLiteral {
			p.fail(n.span, errClassRangeLiteral)
		}
	}
	if low.c > high.c {
		p.fail(s, errClassRangeInvalid)
	}
	return &node{kind: nodeRange, span: s, subs: []*node{low, high}}
}

func (p *parser) parseSetClassItem() *node {
	if p.char() == '\\' {
		return p.parseEscape()
	}
	n := &node{kind: nodeLiteral, c: p.char(), span: p.spanChar()}
	p.bump()
	return n
}

// parseSetClassOpen parses [ or [^ and the characters after it that are
// literals only there.
func (p *parser) parseSetClassOpen() (set, union *node) {
	start := p.pos
	unclosed := func(end position) { p.fail(span{start, end}, errClassUnclosed) }
	if !p.bumpAndBumpSpace() {
		unclosed(p.pos)
	}
	negated := false
	if p.char() == '^' {
		if !p.bumpAndBumpSpace() {
			unclosed(p.pos)
		}
		negated = true
	}
	union = &node{kind: nodeUnion, span: p.span()}
	for p.char() == '-' {
		union.pushItem(&node{kind: nodeLiteral, c: '-', span: p.spanChar()})
		if !p.bumpAndBumpSpace() {
			unclosed(start)
		}
	}
	// There is no empty class: ] as the first character is a literal.
	if len(union.subs) == 0 && p.char() == ']' {
		union.pushItem(&node{kind: nodeLiteral, c: ']', span: p.spanChar()})
		if !p.bumpAndBumpSpace() {
			unclosed(p.pos)
		}
	}
	return &node{kind: nodeBracketed, span: span{start, p.pos}, negated: negated}, union
}

// maybeParseASCIIClass parses [:name:] or [:^name:]. What is none is left
// alone: it is a bracket in a bracket.
func (p *parser) maybeParseASCIIClass() *node {
	start := p.pos
	rest := p.pattern[start.offset:]
	if !strings.HasPrefix(rest, "[:") {
		return nil
	}
	name, _, ok := strings.Cut(rest[2:], ":]")
	if !ok || strings.Contains(name, ":") {
		return nil
	}
	n := len("[:") + len(name) + len(":]")
	name, negated := strings.CutPrefix(name, "^")
	if asciiClasses[name] == nil {
		return nil
	}
	for p.pos.offset < start.offset+n {
		p.bump()
	}
	return &node{kind: nodeASCII, name: name, negated: negated, span: span{start, p.pos}}
}

func (p *parser) parseUnicodeClass() *node {
	n := &node{kind: nodeUnicode, negated: p.char() == 'P'}
	if !p.bumpAndBumpSpace() {
		p.fail(p.span(), errEscapeUnexpectedEOF)
	}
	if p.char() != '{' {
		start := p.pos
		c := p.char()
		if c == '\\' {
			p.fail(p.spanChar(), errUnicodeClassInvalid)
		}
		p.bumpAndBumpSpace()
		n.name = string(c)
		n.span = span{start, p.pos}
		return n
	}
	start := p.spanChar().end
	var b strings.Builder
	for p.bumpAndBumpSpace() && p.char() != '}' {
		b.WriteRune(p.char())
	}
	if p.eof() {
		p.fail(p.span(), errEscapeUnexpectedEOF)
	}
	p.bump()
	n.name = b.String()
	for _, op := range []string{"!=", ":", "="} {
		if name, value, ok := strings.Cut(n.name, op); ok {
			n.name, n.value, n.byValue = name, value, true
			n.negated = n.negated != (op == "!=")
			break
		}
	}
	n.span = span{start, p.pos}
	return n
}

// checkNesting is the crate's NestLimiter. It goes no deeper than the
// limit; operators do not count, and only their left sides nest.
func (p *parser) checkNesting(n *node, depth int) {
	switch n.kind {
	case nodeBracketed, nodeRepetition, nodeGroup, nodeAlternation, nodeConcat, nodeUnion:
		if depth++; depth > nestLimit {
			p.fail(n.span, errNestLimitExceeded)
		}
	case nodeBinaryOp:
		lhs, ops := binaryOps(n)
		p.checkNesting(lhs, depth)
		for _, op := range ops {
			p.checkNesting(op.subs[1], depth)
		}
		return
	case nodeRange:
		return
	}
	for _, sub := range n.subs {
		p.checkNesting(sub, depth)
	}
}

// binaryOps returns the leftmost operand of a chain of operators and the
// operators from left to right.
func binaryOps(n *node) (*node, []*node) {
	var ops []*node
	for ; n.kind == nodeBinaryOp; n = n.subs[0] {
		ops = append(ops, n)
	}
	for i, j := 0, len(ops)-1; i < j; i, j = i+1, j-1 {
		ops[i], ops[j] = ops[j], ops[i]
	}
	return n, ops
}
