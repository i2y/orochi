package jiter

// This file translates jiter's src/string_decoder.rs and
// src/simd/fallback_string.rs. orochi: it looks at eight bytes at a time.

import (
	"encoding/binary"
	"math/bits"
	"unicode/utf8"
	"unsafe"
)

// String is a string of the text: its bytes as they are there, or, when it
// has escapes, in the parser's buffer, which the next string uses again.
type String struct {
	Bytes []byte
	// ASCII: all bytes are below 0x80. It can be false for such a string.
	ASCII bool
	// Tape: Bytes lie in the parser's buffer.
	Tape bool
}

// Text returns the string: a view of the parsed text where it can.
func (s String) Text() string {
	if s.Tape {
		return string(s.Bytes)
	}
	return viewString(s.Bytes)
}

// View returns the string, valid until the parser takes the next string.
func (s String) View() string { return viewString(s.Bytes) }

// viewString returns a string that shares the bytes of b.
func viewString(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

const (
	swarOnes  = 0x0101010101010101
	swarHighs = 0x8080808080808080
)

// stringChunk returns the index of the first quote or backslash of
// data[index:] and the byte itself, with 0 for the end of the data, which it
// gives in partial mode only. ascii is cleared if a byte before it is not
// ASCII.
func stringChunk(data []byte, index int, ascii, allowPartial bool) (int, byte, bool, *Error) {
	var high uint64
	for index+8 <= len(data) {
		x := binary.LittleEndian.Uint64(data[index:])
		// The lowest bit of stop is at the first quote, backslash or control
		// character; a borrow can set wrong bits only above it.
		quote := x ^ swarOnes*'"'
		backslash := x ^ swarOnes*'\\'
		stop := ((quote-swarOnes)&^quote | (backslash-swarOnes)&^backslash | (x-swarOnes*' ')&^x) & swarHighs
		if stop != 0 {
			high |= x & (stop&-stop - 1) & swarHighs
			index += bits.TrailingZeros64(stop) >> 3
			c := data[index]
			if c < ' ' {
				return 0, 0, false, jsonErr(ControlCharacterWhileParsingString, index)
			}
			return index, c, ascii && high == 0, nil
		}
		high |= x & swarHighs
		index += 8
	}
	for ; index < len(data); index++ {
		c := data[index]
		switch {
		case c == '"' || c == '\\':
			return index, c, ascii && high == 0, nil
		case c < ' ':
			return 0, 0, false, jsonErr(ControlCharacterWhileParsingString, index)
		}
		high |= uint64(c) & 0x80
	}
	if allowPartial {
		return index, 0, ascii && high == 0, nil
	}
	return 0, 0, false, jsonErr(EofWhileParsingString, index)
}

// decodeString returns the string whose quote is at index, and the index
// after it. The index is one past the end for a string that is cut off.
func (p *Parser) decodeString(index int, allowPartial bool) (String, int, *Error) {
	start := index + 1
	end, c, ascii, err := stringChunk(p.data, start, true, allowPartial)
	if err != nil {
		return String{}, 0, err
	}
	if c == '\\' {
		return p.decodeToTape(end, start, ascii, allowPartial)
	}
	s := p.data[start:end:end]
	if !ascii {
		if s, err = toStr(s, start, allowPartial); err != nil {
			return String{}, 0, err
		}
	}
	return String{Bytes: s, ASCII: ascii}, end + 1, nil
}

// tapeKeep is the largest buffer that a parser keeps for its next text.
const tapeKeep = 1 << 16

// decodeToTape decodes the string that starts at start and has its first
// backslash at index.
func (p *Parser) decodeToTape(index, start int, ascii, allowPartial bool) (String, int, *Error) {
	data := p.data
	tape := p.tape[:0]
	defer func() { p.tape = tape }()
	finish := func(index int) (String, int, *Error) {
		s := tape
		if !ascii {
			var err *Error
			if s, err = toStr(tape, start, allowPartial); err != nil {
				return String{}, 0, err
			}
		}
		return String{Bytes: s, ASCII: ascii, Tape: true}, index, nil
	}
	chunkStart := start
	for {
		// data[index] is a backslash.
		tape = append(tape, data[chunkStart:index]...)
		index++
		if index >= len(data) {
			if allowPartial {
				return finish(index)
			}
			return String{}, 0, jsonErr(EofWhileParsingString, index)
		}
		switch c := data[index]; c {
		case '"', '\\', '/':
			tape = append(tape, c)
		case 'b':
			tape = append(tape, '\b')
		case 'f':
			tape = append(tape, '\f')
		case 'n':
			tape = append(tape, '\n')
		case 'r':
			tape = append(tape, '\r')
		case 't':
			tape = append(tape, '\t')
		case 'u':
			r, newIndex, err := parseEscape(data, index)
			if err != nil {
				if allowPartial && err.Type == EofWhileParsingString {
					return finish(err.Index)
				}
				return String{}, 0, err
			}
			ascii = false
			index = newIndex
			tape = utf8.AppendRune(tape, r)
		default:
			return String{}, 0, jsonErr(InvalidEscape, index)
		}
		index++

		end, c, chunkASCII, err := stringChunk(data, index, ascii, allowPartial)
		if err != nil {
			return String{}, 0, err
		}
		ascii = chunkASCII
		if c != '\\' {
			tape = append(tape, data[index:end]...)
			return finish(end + 1)
		}
		chunkStart = index
		index = end
	}
}

// toStr checks that b is UTF-8. In partial mode it leaves out a character
// that is cut off at the end. start is the index of the string in the data.
func toStr(b []byte, start int, allowPartial bool) ([]byte, *Error) {
	if utf8.Valid(b) {
		return b, nil
	}
	valid := 0
	for {
		r, size := utf8.DecodeRune(b[valid:])
		if r == utf8.RuneError && size <= 1 {
			break
		}
		valid += size
	}
	if allowPartial && !utf8.FullRune(b[valid:]) {
		return b[:valid], nil
	}
	return nil, jsonErr(InvalidUnicodeCodePoint, start+valid)
}

// parseEscape returns the character of the escape whose u is at index, and
// the index of its last byte.
func parseEscape(data []byte, index int) (rune, int, *Error) {
	n, index, err := parseU4(data, index)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case n >= 0xDC00 && n <= 0xDFFF:
		return 0, 0, jsonErr(LoneLeadingSurrogateInHexEscape, index)
	case n >= 0xD800 && n <= 0xDBFF:
		if index+3 > len(data) {
			if index+1 < len(data) && data[index+1] != '\\' {
				return 0, 0, jsonErr(UnexpectedEndOfHexEscape, index+1)
			}
			return 0, 0, jsonErr(EofWhileParsingString, len(data))
		}
		if data[index+1] != '\\' {
			return 0, 0, jsonErr(UnexpectedEndOfHexEscape, index+1)
		}
		if data[index+2] != 'u' {
			return 0, 0, jsonErr(UnexpectedEndOfHexEscape, index+2)
		}
		n2, index, err := parseU4(data, index+2)
		if err != nil {
			return 0, 0, err
		}
		if n2 < 0xDC00 || n2 > 0xDFFF {
			return 0, 0, jsonErr(LoneLeadingSurrogateInHexEscape, index)
		}
		return (n-0xD800)<<10 | (n2 - 0xDC00) + 0x10000, index, nil
	}
	return n, index, nil
}

// parseU4 returns the number of the four hexadecimal digits after index, and
// the index of the last.
func parseU4(data []byte, index int) (rune, int, *Error) {
	if index+5 > len(data) {
		return 0, 0, jsonErr(EofWhileParsingString, len(data))
	}
	var n rune
	for _, c := range data[index+1 : index+5] {
		index++
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, 0, jsonErr(InvalidEscape, index)
		}
		n = n<<4 | rune(c)
	}
	return n, index, nil
}
