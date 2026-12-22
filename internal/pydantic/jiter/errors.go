// Package jiter parses JSON as the Rust crate jiter 0.19.0 does: its values,
// its error texts and positions, its partial mode and its limits. It is a
// translation of that crate (MIT license, Copyright (c) 2022 to present
// Samuel Colvin); each file names the Rust files that it translates.
//
// Parse makes a tree of Values. Parser has the steps of a parse, for code
// that builds something else, such as Python objects, straight from the text.
//
// orochi: what only the crate's own Python package uses is left out: the
// iterator Jiter, the check for duplicate keys, Decimal and LosslessFloat.
package jiter

// This file translates jiter's src/errors.rs and PartialMode of src/lib.rs.

import (
	"bytes"
	"fmt"
)

// ErrorType is the kind of an error in JSON syntax.
type ErrorType uint8

const (
	// FloatExpectingInt: a float was found where an int was expected.
	FloatExpectingInt ErrorType = iota + 1
	EofWhileParsingList
	EofWhileParsingObject
	EofWhileParsingString
	EofWhileParsingValue
	ExpectedColon
	ExpectedListCommaOrEnd
	ExpectedObjectCommaOrEnd
	ExpectedSomeIdent
	ExpectedSomeValue
	InvalidEscape
	InvalidNumber
	NumberOutOfRange
	InvalidUnicodeCodePoint
	ControlCharacterWhileParsingString
	KeyMustBeAString
	LoneLeadingSurrogateInHexEscape
	TrailingComma
	TrailingCharacters
	UnexpectedEndOfHexEscape
	RecursionLimitExceeded

	// Interrupted: Parser.Interrupt stopped the parse. orochi's own; it is
	// never shown.
	Interrupted
)

var errorTexts = [...]string{
	FloatExpectingInt:                  "float value was found where an int was expected",
	EofWhileParsingList:                "EOF while parsing a list",
	EofWhileParsingObject:              "EOF while parsing an object",
	EofWhileParsingString:              "EOF while parsing a string",
	EofWhileParsingValue:               "EOF while parsing a value",
	ExpectedColon:                      "expected `:`",
	ExpectedListCommaOrEnd:             "expected `,` or `]`",
	ExpectedObjectCommaOrEnd:           "expected `,` or `}`",
	ExpectedSomeIdent:                  "expected ident",
	ExpectedSomeValue:                  "expected value",
	InvalidEscape:                      "invalid escape",
	InvalidNumber:                      "invalid number",
	NumberOutOfRange:                   "number out of range",
	InvalidUnicodeCodePoint:            "invalid unicode code point",
	ControlCharacterWhileParsingString: "control character (\\u0000-\\u001F) found while parsing a string",
	KeyMustBeAString:                   "key must be a string",
	LoneLeadingSurrogateInHexEscape:    "lone leading surrogate in hex escape",
	TrailingComma:                      "trailing comma",
	TrailingCharacters:                 "trailing characters",
	UnexpectedEndOfHexEscape:           "unexpected end of hex escape",
	RecursionLimitExceeded:             "recursion limit exceeded",
	Interrupted:                        "interrupted",
}

func (t ErrorType) String() string {
	if int(t) < len(errorTexts) {
		return errorTexts[t]
	}
	return ""
}

// Error is an error from parsing JSON. The functions of this package return
// a *Error, nil for success, and not an error.
type Error struct {
	Type ErrorType
	// Index is the index in the data where the error occurred.
	Index int
}

func (e *Error) Error() string { return fmt.Sprintf("%s at index %d", e.Type, e.Index) }

// Description is the text of the error with its line and column in data,
// the text that was parsed.
func (e *Error) Description(data []byte) string {
	return e.Type.String() + " at " + FindPosition(data, e.Index).String()
}

// AllowedIfPartial reports whether the partial mode takes the error for the
// end of the text.
func (e *Error) AllowedIfPartial() bool {
	switch e.Type {
	case EofWhileParsingList, EofWhileParsingObject, EofWhileParsingString, EofWhileParsingValue,
		ExpectedListCommaOrEnd, ExpectedObjectCommaOrEnd:
		return true
	}
	return false
}

func jsonErr(t ErrorType, index int) *Error { return &Error{Type: t, Index: index} }

// RecursionLimit is how deep a value can lie in arrays and objects.
const RecursionLimit = 200

// LinePosition is a line and a column of a text, both counted from 1. The
// column is 0 at a line's end and in an empty text.
type LinePosition struct {
	Line, Column int
}

func (p LinePosition) String() string { return fmt.Sprintf("line %d column %d", p.Line, p.Column) }

// FindPosition returns the line and column of the byte at index find of data.
func FindPosition(data []byte, find int) LinePosition {
	if find < len(data) {
		data = data[:max(find, 0)+1]
	}
	return LinePosition{
		Line:   1 + bytes.Count(data, []byte{'\n'}),
		Column: len(data) - (bytes.LastIndexByte(data, '\n') + 1),
	}
}

// PartialMode says what a text that ends early gives.
type PartialMode uint8

const (
	// PartialOff: an error.
	PartialOff PartialMode = iota
	// PartialOn: the values that are complete.
	PartialOn
	// PartialTrailingStrings: these, and a string that is cut off.
	PartialTrailingStrings
)

// IsActive reports whether a text can end early.
func (m PartialMode) IsActive() bool { return m != PartialOff }

// AllowTrailingStr reports whether a string that is cut off counts.
func (m PartialMode) AllowTrailingStr() bool { return m == PartialTrailingStrings }

// allows reports whether the mode takes e for the end of the text.
func (m PartialMode) allows(e *Error) bool { return m != PartialOff && e.AllowedIfPartial() }
