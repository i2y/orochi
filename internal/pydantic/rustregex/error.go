// Translated from regex-syntax 0.8.11: src/error.rs, src/ast/mod.rs
// (ErrorKind) and src/hir/mod.rs (ErrorKind).

package rustregex

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Error is an error of Compile. Its text is what the crate's error prints.
type Error struct {
	msg string
}

func (e *Error) Error() string { return e.msg }

// position is a place in a pattern: a byte offset, and the line and the
// column, which begin at 1.
type position struct{ offset, line, column int }

type span struct{ start, end position }

func splat(p position) span { return span{p, p} }

func (s span) isOneLine() bool { return s.start.line == s.end.line }

func compareSpans(a, b span) int {
	if a.start.offset != b.start.offset {
		return a.start.offset - b.start.offset
	}
	return a.end.offset - b.end.offset
}

const (
	errCaptureLimitExceeded     = "exceeded the maximum number of capturing groups (4294967295)"
	errClassEscapeInvalid       = "invalid escape sequence found in character class"
	errClassRangeInvalid        = "invalid character class range, the start must be <= the end"
	errClassRangeLiteral        = "invalid range boundary, must be a literal"
	errClassUnclosed            = "unclosed character class"
	errDecimalEmpty             = "decimal literal empty"
	errDecimalInvalid           = "decimal literal invalid"
	errEscapeHexEmpty           = "hexadecimal literal empty"
	errEscapeHexInvalid         = "hexadecimal literal is not a Unicode scalar value"
	errEscapeHexInvalidDigit    = "invalid hexadecimal digit"
	errEscapeUnexpectedEOF      = "incomplete escape sequence, reached end of pattern prematurely"
	errEscapeUnrecognized       = "unrecognized escape sequence"
	errFlagDanglingNegation     = "dangling flag negation operator"
	errFlagDuplicate            = "duplicate flag"
	errFlagRepeatedNegation     = "flag negation operator repeated"
	errFlagUnexpectedEOF        = "expected flag but got end of regex"
	errFlagUnrecognized         = "unrecognized flag"
	errGroupNameDuplicate       = "duplicate capture group name"
	errGroupNameEmpty           = "empty capture group name"
	errGroupNameInvalid         = "invalid capture group character"
	errGroupNameUnexpectedEOF   = "unclosed capture group name"
	errGroupUnclosed            = "unclosed group"
	errGroupUnopened            = "unopened group"
	errNestLimitExceeded        = "exceed the maximum number of nested parentheses/brackets (250)"
	errRepetitionCountInvalid   = "invalid repetition count range, the start must be <= the end"
	errRepetitionCountEmpty     = "repetition quantifier expects a valid decimal"
	errRepetitionCountUnclosed  = "unclosed counted repetition"
	errRepetitionMissing        = "repetition operator missing expression"
	errSpecialWordUnclosed      = "special word boundary assertion is either unclosed or contains an invalid character"
	errSpecialWordUnrecognized  = "unrecognized special word boundary assertion, valid choices are: start, end, start-half or end-half"
	errSpecialWordOrRepetition  = "found either the beginning of a special word boundary or a bounded repetition on a \\b with an opening brace, but no closing brace"
	errUnicodeClassInvalid      = "invalid Unicode character class"
	errUnsupportedBackreference = "backreferences are not supported"
	errUnsupportedLookAround    = "look-around, including look-ahead and look-behind, is not supported"

	errUnicodeNotAllowed            = "Unicode not allowed here"
	errInvalidUTF8                  = "pattern can match invalid UTF-8"
	errUnicodePropertyNotFound      = "Unicode property not found"
	errUnicodePropertyValueNotFound = "Unicode property value not found"
)

// syntaxError is an error with its place; aux is the place of the first
// occurrence of something that must not occur twice.
type syntaxError struct {
	msg  string
	span span
	aux  *span
}

// format is the Display of the crate's Formatter: the pattern with carets
// below the places, and the message.
func (e *syntaxError) format(pattern string) *Error {
	lines := splitLines(pattern)
	count := len(lines)
	// A place can be behind the last newline, which begins one more line.
	if strings.HasSuffix(pattern, "\n") {
		count++
	}
	width := 0
	if count > 1 {
		width = len(strconv.Itoa(count))
	}
	byLine := make([][]span, count)
	var multi []span
	add := func(s span) {
		if s.isOneLine() {
			if i := s.start.line - 1; i < len(byLine) {
				byLine[i] = append(byLine[i], s)
				slices.SortStableFunc(byLine[i], compareSpans)
			}
		} else {
			multi = append(multi, s)
			slices.SortStableFunc(multi, compareSpans)
		}
	}
	add(e.span)
	if e.aux != nil {
		add(*e.aux)
	}

	var b strings.Builder
	b.WriteString("regex parse error:\n")
	divider := ""
	if strings.Contains(pattern, "\n") {
		divider = strings.Repeat("~", 79) + "\n"
	}
	b.WriteString(divider)
	for i, line := range lines {
		if width > 0 {
			fmt.Fprintf(&b, "%*d: ", width, i+1)
		} else {
			b.WriteString("    ")
		}
		b.WriteString(line)
		b.WriteByte('\n')
		if len(byLine[i]) == 0 {
			continue
		}
		padding := 4
		if width > 0 {
			padding = 2 + width
		}
		b.WriteString(strings.Repeat(" ", padding))
		pos := 0
		for _, s := range byLine[i] {
			if n := s.start.column - 1 - pos; n > 0 {
				b.WriteString(strings.Repeat(" ", n))
				pos += n
			}
			n := max(1, s.end.column-s.start.column)
			b.WriteString(strings.Repeat("^", n))
			pos += n
		}
		b.WriteByte('\n')
	}
	b.WriteString(divider)
	if divider != "" && len(multi) > 0 {
		for _, s := range multi {
			fmt.Fprintf(&b, "on line %d (column %d) through line %d (column %d)\n",
				s.start.line, s.start.column, s.end.line, s.end.column-1)
		}
	}
	b.WriteString("error: ")
	b.WriteString(e.msg)
	return &Error{b.String()}
}

// splitLines is Rust's str::lines.
func splitLines(s string) []string {
	var lines []string
	for s != "" {
		line, rest, found := strings.Cut(s, "\n")
		if found {
			line = strings.TrimSuffix(line, "\r")
		}
		lines = append(lines, line)
		s = rest
	}
	return lines
}
