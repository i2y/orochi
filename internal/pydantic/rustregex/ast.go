// Translated from regex-syntax 0.8.11: src/ast/mod.rs.

package rustregex

type nodeKind uint8

const (
	nodeEmpty nodeKind = iota
	nodeFlags
	nodeLiteral
	nodeDot
	nodeAssertion
	nodeUnicode // \pN \p{...}
	nodePerl    // \d \s \w
	nodeBracketed
	nodeRepetition
	nodeGroup
	nodeAlternation
	nodeConcat

	// Only in a bracketed class, beside nodeEmpty, nodeLiteral,
	// nodeUnicode, nodePerl and nodeBracketed.
	nodeRange
	nodeASCII // [:alpha:]
	nodeUnion
	nodeBinaryOp
)

// node is the crate's Ast, and its ClassSet and ClassSetItem.
type node struct {
	kind    nodeKind
	negated bool // of nodeUnicode, nodePerl, nodeASCII, nodeBracketed
	hexByte bool // a literal written as \xNN
	lazy    bool // a repetition with ?
	sub     byte // which one: d, s or w; an assertion; the operator & - or ~
	c       rune
	span    span
	min     uint64
	max     uint64
	subs    []*node // the items; low and high of a range; both sides of an operator
	index   uint32  // of a group that captures
	name    string  // of a group; of a class
	value   string  // of a class \p{name=value}
	byValue bool
	flags   []flagItem
}

// flagItem is a flag, or '-'.
type flagItem struct {
	flag byte
	span span
}

// flagState tells whether the flags set (1) or clear (0) flag, or do not
// name it (-1).
func flagState(items []flagItem, flag byte) int {
	on := 1
	for _, it := range items {
		switch it.flag {
		case '-':
			on = 0
		case flag:
			return on
		}
	}
	return -1
}

// The assertions, in node.sub.
const (
	assertStartLine byte = iota
	assertEndLine
	assertStartText
	assertEndText
	assertWordBoundary
	assertNotWordBoundary
	assertWordStart
	assertWordEnd
	assertWordStartHalf
	assertWordEndHalf
)

// joined is the crate's into_ast of a concatenation or an alternation, and
// into_item of a union.
func (n *node) joined() *node {
	switch len(n.subs) {
	case 0:
		return &node{kind: nodeEmpty, span: n.span}
	case 1:
		return n.subs[0]
	}
	return n
}

// pushItem adds an item to a union of a class.
func (n *node) pushItem(item *node) {
	if len(n.subs) == 0 {
		n.span.start = item.span.start
	}
	n.span.end = item.span.end
	n.subs = append(n.subs, item)
}
