package jiter

// This file translates jiter's src/number_decoder.rs. orochi: one scan takes
// the value and the checks of all its decoders; an int beyond int64 stays
// text, which the caller converts when it needs the value; strconv converts
// the floats that one multiplication or division does not give exactly.

import (
	"math"
	"math/big"
	"math/bits"
	"strconv"
)

// Kind is the type of a value.
type Kind uint8

const (
	Null Kind = iota
	Bool
	// Int is an int64.
	Int
	// BigInt is an int beyond int64, at most maxIntDigits digits.
	BigInt
	Float
	Str
	Array
	Object
)

// Number is a number of the text.
type Number struct {
	Kind Kind // Int, BigInt or Float
	bits uint64
	text []byte
}

// Int returns the value of an Int.
func (n Number) Int() int64 { return int64(n.bits) }

// Float returns the value of a Float.
func (n Number) Float() float64 { return math.Float64frombits(n.bits) }

// Text returns the digits of a BigInt, with a minus sign for a negative one:
// a view of the parsed text.
func (n Number) Text() string { return viewString(n.text) }

func floatNumber(f float64) Number { return Number{Kind: Float, bits: math.Float64bits(f)} }

// BigInt returns the value of a BigInt.
func (n Number) BigInt() *big.Int { return bigFromText(n.Text()) }

// bigFromText converts decimal digits, at most maxIntDigits, with a minus sign
// for a negative number.
func bigFromText(text string) *big.Int {
	if bits.UintSize != 64 {
		i, _ := new(big.Int).SetString(text, 10)
		return i
	}
	digits := text
	if digits[0] == '-' {
		digits = digits[1:]
	}
	// 19 digits at a time: faster than SetString for all sizes there are, and
	// a word has room for 19 digits.
	words := make([]big.Word, 0, len(digits)/19+1)
	for size := (len(digits)-1)%19 + 1; len(digits) != 0; size = 19 {
		var carry uint64
		for _, c := range []byte(digits[:size]) {
			carry = carry*10 + uint64(c-'0')
		}
		digits = digits[size:]
		for i, w := range words {
			hi, lo := bits.Mul64(uint64(w), 1e19)
			lo, c := bits.Add64(lo, carry, 0)
			words[i] = big.Word(lo)
			carry = hi + c
		}
		if carry != 0 {
			words = append(words, big.Word(carry))
		}
	}
	i := new(big.Int).SetBits(words)
	if text[0] == '-' {
		i.Neg(i)
	}
	return i
}

// maxIntDigits is the most digits that an int, or the integer part of a
// float, can have, CPython's default of sys.set_int_max_str_digits().
const maxIntDigits = 4300

func isDigit(c byte) bool { return c-'0' <= 9 }

// NumberIntFromBytes parses data, all of it, as an int.
func NumberIntFromBytes(data []byte) (Number, *Error) {
	if len(data) == 0 {
		return Number{}, jsonErr(InvalidNumber, 0)
	}
	n, index, err := decodeInt(data, data[0])
	if err != nil {
		if err.Type == FloatExpectingInt {
			err.Type = InvalidNumber
		}
		return Number{}, err
	}
	if index != len(data) {
		return Number{}, jsonErr(InvalidNumber, index)
	}
	return n, nil
}

// decodeInt parses the int at the start of data.
func decodeInt(data []byte, first byte) (Number, int, *Error) {
	index := 0
	if first == '-' {
		index = 1
		if len(data) == 1 {
			return Number{}, 0, jsonErr(EofWhileParsingValue, 1)
		}
		first = data[1]
	}
	switch {
	case first == 'I' || first == 'N' && index == 0:
		return Number{}, 0, jsonErr(FloatExpectingInt, index)
	case !isDigit(first):
		return Number{}, 0, jsonErr(InvalidNumber, index)
	}
	n, end, err := decodeDigits(data, 0, index)
	if err != nil {
		return Number{}, 0, err
	}
	if n.Kind == Float {
		return Number{}, 0, jsonErr(FloatExpectingInt, end)
	}
	return n, end, nil
}

// decodeDigits parses the integer part whose first digit is at index and
// whose number starts at start. It returns a Float without a value when a
// point or an exponent follows; bits is then the value of the first 19
// digits.
func decodeDigits(data []byte, start, index int) (Number, int, *Error) {
	digitStart := index
	if data[index] == '0' {
		index++
		if index < len(data) {
			switch c := data[index]; {
			case isDigit(c):
				return Number{}, 0, jsonErr(InvalidNumber, index)
			case c == '.' || c == 'e' || c == 'E':
				return Number{Kind: Float}, index, nil
			}
		}
		return Number{Kind: Int}, index, nil
	}
	var magnitude uint64
	limit := min(len(data), digitStart+19)
	for index < limit && isDigit(data[index]) {
		magnitude = magnitude*10 + uint64(data[index]-'0')
		index++
	}
	long := false
	if index < len(data) && isDigit(data[index]) {
		long = true
		limit = min(len(data), digitStart+maxIntDigits)
		for index < limit && isDigit(data[index]) {
			index++
		}
		if index < len(data) && isDigit(data[index]) {
			return Number{}, 0, jsonErr(NumberOutOfRange, digitStart+maxIntDigits+1)
		}
	}
	if index < len(data) {
		if c := data[index]; c == '.' || c == 'e' || c == 'E' {
			return Number{Kind: Float, bits: magnitude}, index, nil
		}
	}
	switch {
	case long:
	case digitStart == start:
		if magnitude <= math.MaxInt64 {
			return Number{Kind: Int, bits: magnitude}, index, nil
		}
	default:
		if magnitude <= math.MaxInt64+1 {
			return Number{Kind: Int, bits: -magnitude}, index, nil
		}
	}
	return Number{Kind: BigInt, text: data[start:index:index]}, index, nil
}

// decodeNumber parses the number at index, whose first byte is first, and
// returns the index after it.
func decodeNumber(data []byte, index int, first byte, allowInfNan bool) (Number, int, *Error) {
	start := index
	switch first {
	case 'N':
		if !allowInfNan {
			return Number{}, 0, jsonErr(ExpectedSomeValue, index)
		}
		end, err := consumeIdent(data, index, "NaN")
		if err != nil {
			return Number{}, 0, err
		}
		return floatNumber(math.NaN()), end, nil
	case '-':
		index++
		if index >= len(data) {
			return Number{}, 0, jsonErr(EofWhileParsingValue, index)
		}
		first = data[index]
	}
	if !isDigit(first) {
		if first != 'I' {
			return Number{}, 0, jsonErr(InvalidNumber, index)
		}
		sign := 1
		if index != start {
			sign = -1
		}
		if !allowInfNan {
			if sign > 0 {
				return Number{}, 0, jsonErr(ExpectedSomeValue, index)
			}
			return Number{}, 0, jsonErr(InvalidNumber, index)
		}
		end, err := consumeIdent(data, index, "Infinity")
		if err != nil {
			return Number{}, 0, err
		}
		return floatNumber(math.Inf(sign)), end, nil
	}
	n, end, err := decodeDigits(data, start, index)
	if err != nil || n.Kind != Float {
		return n, end, err
	}
	return decodeFraction(data, start, index, end, n.bits)
}

// float64pow10 holds the powers of ten that a float64 holds exactly.
var float64pow10 = [...]float64{
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9,
	1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19,
	1e20, 1e21, 1e22,
}

// decodeFraction parses the rest of the float data[start:], whose first
// digit is at digitStart and whose point or exponent is at index. mantissa
// is the value of the first 19 digits.
func decodeFraction(data []byte, start, digitStart, index int, mantissa uint64) (Number, int, *Error) {
	digits := index - digitStart // how many digits mantissa has, without leading zeros
	if mantissa == 0 {
		digits = 0
	}
	exp := 0
	if data[index] == '.' {
		index++
		if index >= len(data) {
			return Number{}, 0, jsonErr(EofWhileParsingValue, index)
		}
		if !isDigit(data[index]) {
			return Number{}, 0, jsonErr(InvalidNumber, index)
		}
		fraction := index
		for digits < 19 && index < len(data) && isDigit(data[index]) {
			mantissa = mantissa*10 + uint64(data[index]-'0')
			if mantissa != 0 {
				digits++
			}
			index++
		}
		exp = fraction - index
		for index < len(data) && isDigit(data[index]) {
			digits++
			index++
		}
	}
	expDigits := 0
	if index < len(data) && data[index]|0x20 == 'e' {
		index++
		negative := false
		if index < len(data) && (data[index] == '-' || data[index] == '+') {
			negative = data[index] == '-'
			index++
		}
		if index >= len(data) {
			return Number{}, 0, jsonErr(EofWhileParsingValue, index)
		}
		if !isDigit(data[index]) {
			return Number{}, 0, jsonErr(InvalidNumber, index)
		}
		first := index
		e := 0
		for index < len(data) && isDigit(data[index]) {
			if e < 10000 {
				e = e*10 + int(data[index]-'0')
			}
			index++
		}
		expDigits = index - first
		if negative {
			e = -e
		}
		exp += e
	}
	// One operation on two exact numbers rounds once.
	if digits <= 19 && mantissa <= 1<<53 && exp >= -22 && exp <= 22 {
		f := float64(mantissa)
		if exp < 0 {
			f /= float64pow10[-exp]
		} else {
			f *= float64pow10[exp]
		}
		if digitStart != start {
			f = -f
		}
		return floatNumber(f), index, nil
	}
	if digits <= 19 && mantissa != 0 && exp < 0 && exp >= -19 {
		f := divPow10(mantissa, -exp)
		if digitStart != start {
			f = -f
		}
		return floatNumber(f), index, nil
	}
	return floatNumber(convertFloat(viewString(data[start:index]), expDigits)), index, nil
}

// convertFloat converts the decimal float text, whose exponent has expDigits
// digits.
func convertFloat(text string, expDigits int) float64 {
	if expDigits >= 5 {
		return parseLongExponent(text)
	}
	// The only error is the one of a number out of range, with ±Inf as value.
	f, _ := strconv.ParseFloat(text, 64)
	return f
}

// FloatFromText converts a decimal float in the way Go and Rust have it: with
// an optional sign, and digits on one side of the point at least.
func FloatFromText(text string) float64 {
	expDigits := 0
	for i := len(text) - 1; i > 0 && isDigit(text[i]); i-- {
		expDigits++
	}
	if e := len(text) - expDigits - 1; e < 0 || text[e]|0x20 != 'e' && (e < 1 || text[e-1]|0x20 != 'e') {
		expDigits = 0
	}
	return convertFloat(text, expDigits)
}

// uint64pow10 holds the powers of ten that a uint64 holds.
var uint64pow10 = [...]uint64{
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9,
	1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19,
}

// divPow10 returns the float64 nearest to m / 10**k, for m > 0 and k <= 19:
// the usual size of a float64 written with all its digits. The quotient has
// 64 bits, and the remainder says whether there is more.
func divPow10(m uint64, k int) float64 {
	d := uint64pow10[k]
	a, b := bits.LeadingZeros64(m), bits.LeadingZeros64(d)
	hi, lo := m<<a, uint64(0)
	d <<= b
	exp := b - a - 64
	if hi >= d {
		hi, lo = hi>>1, hi<<63
		exp++
	}
	q, r := bits.Div64(hi, lo, d) // q >= 1<<63
	mantissa, rest := q>>11, q&0x7FF
	if rest > 0x400 || rest == 0x400 && (r != 0 || mantissa&1 != 0) {
		mantissa++
	}
	return float64(mantissa) * math.Float64frombits(uint64(exp+11+1023)<<52)
}

// parseLongExponent converts a float with an exponent of five digits or more.
// strconv stops reading an exponent after five digits, which is wrong for a
// text with as many zeros before its first other digit, or digits before its
// point.
func parseLongExponent(text string) float64 {
	negative := text[0] == '-'
	if negative || text[0] == '+' {
		text = text[1:]
	}
	e := len(text) - 1
	for text[e]|0x20 != 'e' {
		e--
	}
	exp, err := strconv.ParseInt(text[e+1:], 10, 64)
	if err != nil {
		// Out of range, with the largest int64 of its sign as value.
		exp /= 2
	}

	// The value is 0.<digits> * 10**exp.
	digits := make([]byte, 2, 1024)
	copy(digits, "0.")
	point := false
	rest := false
	for i := 0; i < e; i++ {
		c := text[i]
		switch {
		case c == '.':
			point = true
			continue
		case c == '0' && len(digits) == 2:
			if point {
				exp--
			}
			continue
		case len(digits) < 1000:
			digits = append(digits, c)
		case c != '0':
			rest = true
		}
		if !point {
			exp++
		}
	}
	var f float64
	switch {
	case len(digits) == 2 || exp < -400:
	case exp > 400:
		f = math.Inf(1)
	default:
		if rest {
			// No number half way between two floats has so many digits, so
			// that it is more than these digits is all that counts.
			digits = append(digits, '1')
		}
		digits = append(digits, 'e')
		digits = strconv.AppendInt(digits, exp, 10)
		f, _ = strconv.ParseFloat(viewString(digits), 64)
	}
	if negative {
		f = -f
	}
	return f
}
