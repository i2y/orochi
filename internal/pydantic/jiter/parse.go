package jiter

// This file translates jiter's src/parse.rs.

// Peek is the first byte of the next value, or None.
type Peek int16

// None says that an array has no further value.
const None Peek = -1

// IsNum reports whether the value is a number.
func (p Peek) IsNum() bool {
	return p >= '0' && p <= '9' || p == '-' || p == 'I' || p == 'N'
}

// InterruptEvery is how many bytes are parsed between two calls of
// Parser.Interrupt: a text that is not longer never calls it.
const InterruptEvery = 1 << 18

// Parser has the steps of a parse. The steps after an error are defined
// (the partial mode goes on in the enclosing array or object), and every
// text, valid or not, comes to an end.
type Parser struct {
	data []byte

	// Index is the position in the data.
	Index int

	// AllowInfNan allows NaN, Infinity and -Infinity.
	AllowInfNan bool
	Partial     PartialMode

	// Interrupt, if not nil, is called now and then; the parse ends with
	// the error Interrupted when it returns true.
	Interrupt func() bool
	nextLook  int

	// tape holds the last string that had escapes.
	tape []byte
}

// NewParser returns a parser of data, which must not change before the
// parser and the strings that it returned are out of use.
func NewParser(data []byte) *Parser { return &Parser{data: data, nextLook: InterruptEvery} }

// Reset makes p a parser of data with the buffers it has.
func (p *Parser) Reset(data []byte) {
	*p = Parser{data: data, nextLook: InterruptEvery, tape: p.tape[:0]}
}

// Data returns the text.
func (p *Parser) Data() []byte { return p.data }

// look calls Interrupt.
func (p *Parser) look() *Error {
	p.nextLook = p.Index + InterruptEvery
	if p.Interrupt != nil && p.Interrupt() {
		return jsonErr(Interrupted, p.Index)
	}
	return nil
}

// eatWhitespace returns the next byte that is not white space, or None at
// the end.
func (p *Parser) eatWhitespace() Peek {
	data := p.data
	i := p.Index
	for uint(i) < uint(len(data)) {
		c := data[i]
		if c > ' ' || c != ' ' && c != '\n' && c != '\r' && c != '\t' {
			p.Index = i
			return Peek(c)
		}
		i++
	}
	p.Index = i
	return None
}

// Peek returns the first byte of the next value.
func (p *Parser) Peek() (Peek, *Error) {
	if next := p.eatWhitespace(); next != None {
		return next, nil
	}
	return None, jsonErr(EofWhileParsingValue, p.Index)
}

// ArrayFirst takes the [ of an array and returns the first byte of its first
// value, or None for an empty array, whose ] it takes too.
func (p *Parser) ArrayFirst() (Peek, *Error) {
	p.Index++
	next := p.eatWhitespace()
	switch next {
	case ']':
		p.Index++
		return None, nil
	case None:
		return None, jsonErr(EofWhileParsingList, p.Index)
	}
	return next, nil
}

// ArrayStep takes the comma after a value of an array and returns the first
// byte of the next value, or takes the ] and returns None.
func (p *Parser) ArrayStep() (Peek, *Error) {
	if p.Index >= p.nextLook {
		if e := p.look(); e != nil {
			return None, e
		}
	}
	switch p.eatWhitespace() {
	case ',':
		p.Index++
		switch next := p.eatWhitespace(); next {
		case ']':
			return None, jsonErr(TrailingComma, p.Index)
		case None:
			return None, jsonErr(EofWhileParsingValue, p.Index)
		default:
			return next, nil
		}
	case ']':
		p.Index++
		return None, nil
	case None:
		return None, jsonErr(EofWhileParsingList, p.Index)
	}
	return None, jsonErr(ExpectedListCommaOrEnd, p.Index)
}

// ObjectFirst takes the { of an object, its first key and the colon. ok is
// false for an empty object, whose } it takes too.
func (p *Parser) ObjectFirst() (key String, ok bool, err *Error) {
	p.Index++
	switch p.eatWhitespace() {
	case '"':
		return p.objectKey()
	case '}':
		p.Index++
		return String{}, false, nil
	case None:
		return String{}, false, jsonErr(EofWhileParsingObject, p.Index)
	}
	return String{}, false, jsonErr(KeyMustBeAString, p.Index)
}

// ObjectStep takes the comma after a value of an object, the next key and
// the colon, or takes the } and returns false.
func (p *Parser) ObjectStep() (key String, ok bool, err *Error) {
	if p.Index >= p.nextLook {
		if e := p.look(); e != nil {
			return String{}, false, e
		}
	}
	switch p.eatWhitespace() {
	case ',':
		p.Index++
		switch p.eatWhitespace() {
		case '"':
			return p.objectKey()
		case '}':
			return String{}, false, jsonErr(TrailingComma, p.Index)
		case None:
			return String{}, false, jsonErr(EofWhileParsingValue, p.Index)
		}
		return String{}, false, jsonErr(KeyMustBeAString, p.Index)
	case '}':
		p.Index++
		return String{}, false, nil
	case None:
		return String{}, false, jsonErr(EofWhileParsingObject, p.Index)
	}
	return String{}, false, jsonErr(ExpectedObjectCommaOrEnd, p.Index)
}

// objectKey takes a key and the colon that should follow.
func (p *Parser) objectKey() (String, bool, *Error) {
	key, index, err := p.decodeString(p.Index, false)
	if err != nil {
		return String{}, false, err
	}
	p.Index = index
	switch p.eatWhitespace() {
	case ':':
		p.Index++
		return key, true, nil
	case None:
		return String{}, false, jsonErr(EofWhileParsingObject, p.Index)
	}
	return String{}, false, jsonErr(ExpectedColon, p.Index)
}

// Finish checks that nothing follows.
func (p *Parser) Finish() *Error {
	if p.eatWhitespace() == None {
		return nil
	}
	return jsonErr(TrailingCharacters, p.Index)
}

// ConsumeTrue takes true, whose first byte Peek returned.
func (p *Parser) ConsumeTrue() *Error { return p.consumeIdent("true") }

// ConsumeFalse takes false.
func (p *Parser) ConsumeFalse() *Error { return p.consumeIdent("false") }

// ConsumeNull takes null.
func (p *Parser) ConsumeNull() *Error { return p.consumeIdent("null") }

// ConsumeString takes a string, whose quote Peek returned. The result is
// valid until the next string is taken.
func (p *Parser) ConsumeString() (String, *Error) {
	s, index, err := p.decodeString(p.Index, p.Partial == PartialTrailingStrings)
	if err != nil {
		return String{}, err
	}
	p.Index = index
	return s, nil
}

// ConsumeNumber takes a number, or whatever else starts with first, the byte
// that Peek returned.
func (p *Parser) ConsumeNumber(first Peek) (Number, *Error) {
	n, index, err := decodeNumber(p.data, p.Index, byte(first), p.AllowInfNan)
	if err != nil {
		if !first.IsNum() {
			err = jsonErr(ExpectedSomeValue, p.Index)
		}
		return Number{}, err
	}
	p.Index = index
	return n, nil
}

func (p *Parser) consumeIdent(ident string) *Error {
	index, err := consumeIdent(p.data, p.Index, ident)
	if err != nil {
		return err
	}
	p.Index = index
	return nil
}

// consumeIdent returns the index after ident, whose first byte is at index.
func consumeIdent(data []byte, index int, ident string) (int, *Error) {
	if end := index + len(ident); end <= len(data) && string(data[index:end]) == ident {
		return end, nil
	}
	for i := 1; i < len(ident); i++ {
		index++
		if index >= len(data) {
			break
		}
		if data[index] != ident[i] {
			return 0, jsonErr(ExpectedSomeIdent, index)
		}
	}
	return 0, jsonErr(EofWhileParsingValue, index)
}
