// Package rustregex has the syntax and the meaning of the regular
// expressions of the Rust crate regex 1.13.1, as far as pydantic-core uses
// it: Compile is Regex::new, with the texts of its errors, and MatchString
// is Regex::is_match on a str.
//
// The parser is a translation of the crate regex-syntax 0.8.11
// (Copyright (c) 2014 The Rust Project Developers, MIT or Apache-2.0), with
// its Unicode 16.0.0 tables. The search is linear in the length of the
// text.
package rustregex

import (
	"strings"
	"unicode/utf8"
)

// Regexp is a compiled pattern. Several goroutines can use it at once.
type Regexp struct {
	pattern string
	literal string // if the pattern is only this
	dfa     *dfa
}

// Compile compiles pattern, which has to be valid UTF-8. Its error is an
// *Error.
func Compile(pattern string) (*Regexp, error) {
	if !utf8.ValidString(pattern) {
		return nil, &Error{"regex parse error: the pattern is not valid UTF-8"}
	}
	n, err := parse(pattern)
	if err != nil {
		return nil, err.format(pattern)
	}
	h, err := translate(n)
	if err != nil {
		return nil, err.format(pattern)
	}
	if !checkSize(h) {
		return nil, errTooBig
	}
	re := &Regexp{pattern: pattern}
	if h.kind == hirLiteral {
		re.literal = h.lit
	} else {
		re.dfa = newDFA(compileProg(h))
	}
	return re, nil
}

// String returns the pattern.
func (re *Regexp) String() string { return re.pattern }

// MatchString tells whether the pattern matches somewhere in s, which has
// to be valid UTF-8.
func (re *Regexp) MatchString(s string) bool {
	matched, _ := re.Match(s, nil)
	return matched
}

// Match is MatchString for long searches: it calls poll about every
// millisecond, and ends with the error that poll returns.
func (re *Regexp) Match(s string, poll func() error) (bool, error) {
	if re.dfa == nil {
		return strings.Contains(s, re.literal), nil
	}
	return re.dfa.match(s, poll)
}
