package jiter

// This file translates jiter's tests/main.rs and the tests of its sources.
// The tests of the iterator Jiter, which this package does not have, use the
// steps of Parser. Where the crate compares with serde_json, the expected
// texts are written out or come from encoding/json.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// show returns a text of v that has its types.
func show(v *Value) string {
	switch v.Kind() {
	case Null:
		return "null"
	case Bool:
		return strconv.FormatBool(v.Bool())
	case Int:
		return fmt.Sprintf("Int(%d)", v.Int())
	case BigInt:
		return fmt.Sprintf("BigInt(%s)", v.BigInt())
	case Float:
		return fmt.Sprintf("Float(%s)", strconv.FormatFloat(v.Float(), 'g', -1, 64))
	case Str:
		return strconv.Quote(v.Str())
	case Array:
		var parts []string
		items := v.Array()
		for i := range items {
			parts = append(parts, show(&items[i]))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case Object:
		var parts []string
		members := v.Object()
		for i := range members {
			parts = append(parts, strconv.Quote(members[i].Key)+": "+show(&members[i].Value))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "?"
}

func parsed(data string, cfg Config) string {
	v, err := Parse([]byte(data), cfg)
	if err != nil {
		return err.Description([]byte(data))
	}
	return show(&v)
}

func mustParse(t *testing.T, data []byte, cfg Config) Value {
	t.Helper()
	v, err := Parse(data, cfg)
	if err != nil {
		t.Fatalf("%.200q: %v", data, err)
	}
	return v
}

func wantError(t *testing.T, data []byte, typ ErrorType, index int) {
	t.Helper()
	_, err := Parse(data, Config{})
	if err == nil {
		t.Fatalf("%.200q: no error, want %q at %d", data, typ, index)
	}
	if err.Type != typ || err.Index != index {
		t.Errorf("%.200q: %v, want %q at %d", data, err, typ, index)
	}
}

func short(p LinePosition) string { return fmt.Sprintf("%d:%d", p.Line, p.Column) }

// jsonVec lists the values of the text with their positions, by the steps of
// the parser.
func jsonVec(p *Parser, peek Peek, out []string) ([]string, *Error) {
	pos := short(FindPosition(p.Data(), p.Index))
	add := func(s string) { out = append(out, s) }
	switch peek {
	case 't':
		add("true @ " + pos)
		return out, p.ConsumeTrue()
	case 'f':
		add("false @ " + pos)
		return out, p.ConsumeFalse()
	case 'n':
		add("null @ " + pos)
		return out, p.ConsumeNull()
	case '"':
		s, err := p.ConsumeString()
		add(fmt.Sprintf("String(%s) @ %s", s.Text(), pos))
		return out, err
	case '[':
		add("[ @ " + pos)
		next, err := p.ArrayFirst()
		for err == nil && next != None {
			if out, err = jsonVec(p, next, out); err != nil {
				return out, err
			}
			next, err = p.ArrayStep()
		}
		add("]")
		return out, err
	case '{':
		add("{ @ " + pos)
		key, ok, err := p.ObjectFirst()
		for err == nil && ok {
			add("Key(" + key.Text() + ")")
			var next Peek
			if next, err = p.Peek(); err != nil {
				return out, err
			}
			if out, err = jsonVec(p, next, out); err != nil {
				return out, err
			}
			key, ok, err = p.ObjectStep()
		}
		add("}")
		return out, err
	}
	n, err := p.ConsumeNumber(peek)
	if err != nil {
		return out, err
	}
	v := numberValue(n)
	add(show(&v) + " @ " + pos)
	return out, nil
}

func TestSingle(t *testing.T) {
	for _, c := range []struct{ json, want string }{
		{`"foobar"`, "String(foobar) @ 1:1"},
		{"1234", "Int(1234) @ 1:1"},
		{"0", "Int(0) @ 1:1"},
		{"0 ", "Int(0) @ 1:1"},
		{"-0", "Int(0) @ 1:1"},
		{"-1234", "Int(-1234) @ 1:1"},
		{"12.34", "Float(12.34) @ 1:1"},
		{"-12.34", "Float(-12.34) @ 1:1"},
		{"-0.0", "Float(-0) @ 1:1"},
		{"2.2e10", "Float(2.2e+10) @ 1:1"},
		{"20e10", "Float(2e+11) @ 1:1"},
		{"2.2e+10", "Float(2.2e+10) @ 1:1"},
		{"2.2e-2", "Float(0.022) @ 1:1"},
		{"0.000e123", "Float(0) @ 1:1"},
		{"2e2147483647", "Float(+Inf) @ 1:1"},
		{"2e2147483648", "Float(+Inf) @ 1:1"},
		{"2e2147483646", "Float(+Inf) @ 1:1"},
		{"-2e2147483646", "Float(-Inf) @ 1:1"},
		{"0.0E667", "Float(0) @ 1:1"},
		{"2e-2147483647", "Float(0) @ 1:1"},
		{"2e-2147483648", "Float(0) @ 1:1"},
		{"2e-2147483646", "Float(0) @ 1:1"},
		{"8e-7766666666", "Float(0) @ 1:1"},
		{"200.08e-76200000102", "Float(0) @ 1:1"},
		{"2e99999999999999999999", "Float(+Inf) @ 1:1"},
		{"2e-99999999999999999999", "Float(0) @ 1:1"},
		{"0e459", "Float(0) @ 1:1"},
		{"0e99999999999999999999", "Float(0) @ 1:1"},
		{"null", "null @ 1:1"},
		{"true", "true @ 1:1"},
		{"false", "false @ 1:1"},
		{"NaN", "Float(NaN) @ 1:1"},
		{"Infinity", "Float(+Inf) @ 1:1"},
		{"-Infinity", "Float(-Inf) @ 1:1"},
		{"  true", "true @ 1:3"},
		{"", "!EOF while parsing a value @ 1:0"},
		{`"foobar`, "!EOF while parsing a string @ 1:7"},
		{"-", "!EOF while parsing a value @ 1:1"},
		{"truX", "!expected ident @ 1:4"},
		{"tru", "!EOF while parsing a value @ 1:3"},
		{"trX", "!expected ident @ 1:3"},
		{"falsX", "!expected ident @ 1:5"},
		{"fals", "!EOF while parsing a value @ 1:4"},
		{"nulX", "!expected ident @ 1:4"},
		{"nul", "!EOF while parsing a value @ 1:3"},
		{`{"foo": "bar",}`, "!trailing comma @ 1:15"},
		{"[1, 2,]", "!trailing comma @ 1:7"},
		{"[1, 2,;", "!expected value @ 1:7"},
		{"[9,", "!EOF while parsing a value @ 1:3"},
		{`{"foo":42;`, "!expected `,` or `}` @ 1:10"},
		{`{"foo":42,;`, "!key must be a string @ 1:11"},
		{`{"x": 9,`, "!EOF while parsing a value @ 1:8"},
		{`{"":`, "!EOF while parsing a value @ 1:4"},
		{`{"foo": 1`, "!EOF while parsing an object @ 1:9"},
		{`{"foo"1`, "!expected `:` @ 1:7"},
		{"[true, false]", "[ @ 1:1, true @ 1:2, false @ 1:8, ]"},
		{`{"foo": "ba"}`, "{ @ 1:1, Key(foo), String(ba) @ 1:9, }"},
		{`{"foo": null}`, "{ @ 1:1, Key(foo), null @ 1:9, }"},
		{`{"foo":true}`, "{ @ 1:1, Key(foo), true @ 1:8, }"},
		{`[["Not too deep"]]`, "[ @ 1:1, [ @ 1:2, String(Not too deep) @ 1:3, ], ]"},
		{"{4: 4}", "!key must be a string @ 1:2"},
		{"[", "!EOF while parsing a list @ 1:1"},
		{"[1]]", "!trailing characters @ 1:4"},
		{"0E", "!EOF while parsing a value @ 1:2"},
		{"0.", "!EOF while parsing a value @ 1:2"},
		{"2E[", "!invalid number @ 1:3"},
		{"2z", "!trailing characters @ 1:2"},
		{"-\n", "!invalid number @ 2:0"},
		{"00", "!invalid number @ 1:2"},
		{"001", "!invalid number @ 1:2"},
		{"[1 x]", "!expected `,` or `]` @ 1:4"},
		{"[1\nx]", "!expected `,` or `]` @ 2:1"},
		{"06", "!invalid number @ 1:2"},
		{"[\x16\x08", "!expected value @ 1:2"},
		{"[\x00", "!expected value @ 1:2"},
		{"xx", "!expected value @ 1:1"},
		{"92233720368547758070", "BigInt(92233720368547758070) @ 1:1"},
		{"-92233720368547758070", "BigInt(-92233720368547758070) @ 1:1"},
		{strings.Repeat("9", 50), "BigInt(" + strings.Repeat("9", 50) + ") @ 1:1"},
		{"18446744073709551615000.0", "Float(1.8446744073709552e+22) @ 1:1"},
	} {
		p := NewParser([]byte(c.json))
		p.AllowInfNan = true
		var out []string
		peek, err := p.Peek()
		if err == nil {
			out, err = jsonVec(p, peek, nil)
		}
		if err == nil {
			err = p.Finish()
		}
		got := strings.Join(out, ", ")
		if err != nil {
			got = fmt.Sprintf("!%s @ %s", err.Type, short(FindPosition(p.Data(), err.Index)))
		}
		if got != c.want {
			t.Errorf("%q: %s, want %s", c.json, got, c.want)
		}
		_, treeErr := Parse([]byte(c.json), Config{AllowInfNan: true})
		if (treeErr == nil) != (err == nil) || err != nil && *treeErr != *err {
			t.Errorf("%q: Parse gives %v, the steps %v", c.json, treeErr, err)
		}
	}
}

func TestStrings(t *testing.T) {
	for _, c := range []struct{ json, want string }{
		{`  "foobar"  `, "foobar"},
		{`  "foo\nbar"  `, "foo\nbar"},
		{`  "\u00a3"  `, "£"},
		{`  "\""  `, `"`},
		{`"\\"`, `\`},
		{`"\/"`, `/`},
		{`"\b\f\n\r\t"`, "\b\f\n\r\t"},
		{`"\u4e2d\u6587"`, "中文"},
		{`"\udBdd\udFdd"`, "\xf4\x87\x9f\x9d"},
		{`"&#34; \u0022 %22 0x22 034 &#x22;"`, `&#34; " %22 0x22 034 &#x22;`},
		{`"\u0000"`, "\x00"},
	} {
		v := mustParse(t, []byte(c.json), Config{})
		if v.Kind() != Str || v.Str() != c.want {
			t.Errorf("%s: %s, want %q", c.json, show(&v), c.want)
		}
	}
}

func TestStringErrors(t *testing.T) {
	for _, c := range []struct {
		json  string
		typ   ErrorType
		index int
		pos   string
	}{
		{`"\uxx`, EofWhileParsingString, 5, "1:5"},
		{`"\udBdd`, EofWhileParsingString, 7, "1:7"},
		{`"\udBdd\`, EofWhileParsingString, 8, "1:8"},
		{`"\udBdd\u12`, EofWhileParsingString, 11, "1:11"},
		{`"\uddBd"`, LoneLeadingSurrogateInHexEscape, 6, "1:7"},
		{`"\uddBd"                     `, LoneLeadingSurrogateInHexEscape, 6, "1:7"},
		{`"\udBdd\u0041"`, LoneLeadingSurrogateInHexEscape, 12, "1:13"},
		{`"\udBd8x`, UnexpectedEndOfHexEscape, 7, "1:8"},
		{`"\udBd8xx`, UnexpectedEndOfHexEscape, 7, "1:8"},
		{"\"un\\uDBBB\x00", UnexpectedEndOfHexEscape, 9, "1:10"},
		{`"\ud8e0\e`, UnexpectedEndOfHexEscape, 8, "1:9"},
		{"\"\n", ControlCharacterWhileParsingString, 1, "2:0"},
		{` "\u12xx" `, InvalidEscape, 6, "1:7"},
		{`"\x"`, InvalidEscape, 2, "1:3"},
		{"\"123\x08\x0c\n\r\t\"", ControlCharacterWhileParsingString, 4, "1:5"},
		{"\"\\\"\xce,\xa3\"", InvalidUnicodeCodePoint, 2, "1:3"},
		{"\"\xce\"", InvalidUnicodeCodePoint, 1, "1:2"},
		{"\"\x1b \"", ControlCharacterWhileParsingString, 1, "1:2"},
		{"\"  \xd2\"", InvalidUnicodeCodePoint, 3, "1:4"},
		{"\"  \xd2\"" + strings.Repeat(" ", 100), InvalidUnicodeCodePoint, 3, "1:4"},
		{`"con(\u0trol character (\u000.00`, InvalidEscape, 8, "1:9"},
	} {
		wantError(t, []byte(c.json), c.typ, c.index)
		if got := short(FindPosition([]byte(c.json), c.index)); got != c.pos {
			t.Errorf("%q: position %s, want %s", c.json, got, c.pos)
		}
	}
	err := &Error{ControlCharacterWhileParsingString, 4}
	if got, want := err.Error(), `control character (\u0000-\u001F) found while parsing a string at index 4`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestInvalidUTF8Position(t *testing.T) {
	for _, padding := range []int{0, 1, 15, 16, 31, 32, 63, 64} {
		for _, invalid := range []string{"\x80", "\xc0", "\xff", "\xc2", "\xe2\x82", "\xf0\x9f\x92", "\xc2x", "\xed\xa0\x80"} {
			data := []byte("\n  \"é" + strings.Repeat(" ", padding))
			index := len(data)
			data = append(append(data, invalid...), '"')
			wantError(t, data, InvalidUnicodeCodePoint, index)
			if got, want := FindPosition(data, index), (LinePosition{2, index}); got != want {
				t.Errorf("%q: %v, want %v", data, got, want)
			}
		}
	}
}

func TestUTF8Range(t *testing.T) {
	for _, tail := range []string{"", strings.Repeat(" ", 20)} {
		for c := range 256 {
			data := append([]byte{'"', ':', byte(c)}, tail+`"`...)
			v, err := Parse(data, Config{})
			switch {
			case c < ' ':
				wantError(t, data, ControlCharacterWhileParsingString, 2)
			case c == '"' && tail == "":
				wantError(t, data, TrailingCharacters, 3)
			case c == '"':
				wantError(t, data, TrailingCharacters, len(data)-1)
			case c == '\\' && tail == "":
				wantError(t, data, EofWhileParsingString, 4)
			case c == '\\':
				wantError(t, data, InvalidEscape, 3)
			case c >= 0x80:
				wantError(t, data, InvalidUnicodeCodePoint, 2)
			case err != nil || v.Str() != string(data[1:len(data)-1]):
				t.Errorf("%q: %s, %v", data, show(&v), err)
			}
		}
	}
}

func TestInfNan(t *testing.T) {
	if got := parsed("[1, NaN, Infinity, -Infinity]", Config{AllowInfNan: true}); got != "[Int(1), Float(NaN), Float(+Inf), Float(-Inf)]" {
		t.Error(got)
	}
	if got, want := parsed("[1, NaN]", Config{}), "expected value at line 1 column 5"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	wantError(t, []byte("[NaN]"), ExpectedSomeValue, 1)
	wantError(t, []byte("[Infinity]"), ExpectedSomeValue, 1)
	wantError(t, []byte("[-Infinity]"), InvalidNumber, 2)
	wantError(t, []byte("[-NaN]"), InvalidNumber, 2)
}

func TestPosition(t *testing.T) {
	for _, c := range []struct {
		data         string
		find         int
		line, column int
	}{
		{"", 0, 1, 0},
		{"", 1, 1, 0},
		{"123456", 0, 1, 1},
		{"123456", 1, 1, 2},
		{"123456", 3, 1, 4},
		{"123456", 5, 1, 6},
		{"123456", 6, 1, 6},
		{"123456", 7, 1, 6},
		{"123456\n789", 6, 2, 0},
		{"123456\n789", 7, 2, 1},
		{"123456\n789", 8, 2, 2},
		{"123456\n789", 20, 2, 3},
	} {
		if got, want := FindPosition([]byte(c.data), c.find), (LinePosition{c.line, c.column}); got != want {
			t.Errorf("%q, %d: %v, want %v", c.data, c.find, got, want)
		}
	}
}

func TestValues(t *testing.T) {
	for _, c := range []struct{ json, want string }{
		{`{"foo": "bar", "spam": [1, null, true]}`, `{"foo": "bar", "spam": [Int(1), null, true]}`},
		{`["foo", "\u00a3", "\""]`, `["foo", "£", "\""]`},
		{"[1   , null, true]", "[Int(1), null, true]"},
		{"[   ]", "[]"},
		{"{ }", "{}"},
		{"[1, 2, [3, 4], 5, 6]", "[Int(1), Int(2), [Int(3), Int(4)], Int(5), Int(6)]"},
		{`{"a": 1, "b": 2, "a": 3}`, `{"a": Int(1), "b": Int(2), "a": Int(3)}`},
		{`[true, false, null, 1, 2.5, "x", [1, [2, [3]]], {"a": {"b": [1, {"c": 2}]}}]`,
			`[true, false, null, Int(1), Float(2.5), "x", [Int(1), [Int(2), [Int(3)]]], {"a": {"b": [Int(1), {"c": Int(2)}]}}]`},
		{"[1, 2,]", "trailing comma at line 1 column 7"},
		{"[1]]", "trailing characters at line 1 column 4"},
	} {
		if got := parsed(c.json, Config{}); got != c.want {
			t.Errorf("%s: %s, want %s", c.json, got, c.want)
		}
	}
}

func readTestdata(t testing.TB, name string) []byte {
	data, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPass1(t *testing.T) {
	v := mustParse(t, readTestdata(t, "pass1"), Config{})
	items := v.Array()
	if len(items) != 20 || items[0].Str() != "JSON Test Pattern pass1" {
		t.Error(show(&v))
	}
}

func TestRecursionLimit(t *testing.T) {
	for _, open := range []string{"[", "[ ", `{"a": `} {
		data := []byte(strings.Repeat(open, 2000))
		wantError(t, data, RecursionLimitExceeded, 201*len(open))
	}
	// An empty array or object may lie one level deeper than another value.
	for _, c := range []struct {
		depth int
		inner string
		ok    bool
	}{{200, "", true}, {200, "1", true}, {201, "", true}, {201, "1", false}, {202, "", false}} {
		data := strings.Repeat("[", c.depth) + c.inner + strings.Repeat("]", c.depth)
		if _, err := Parse([]byte(data), Config{}); (err == nil) != c.ok {
			t.Errorf("depth %d, %q inside: %v", c.depth, c.inner, err)
		}
	}
	v := mustParse(t, []byte("["+strings.Repeat("[1], ", 1999)+"[1]]"), Config{})
	if n := len(v.Array()); n != 2000 {
		t.Error(n)
	}
}

func TestDigitLimit(t *testing.T) {
	for _, sign := range []string{"", "-"} {
		for _, digits := range []int{4299, 4300, 4301, 4302, 5900, 1e7} {
			text := sign + strings.Repeat("9", digits)
			n, err := NumberIntFromBytes([]byte(text))
			if digits > 4300 {
				index := len(sign) + 4301
				wantError(t, []byte(text), NumberOutOfRange, index)
				wantError(t, []byte(text+".5"), NumberOutOfRange, index)
				if err == nil || err.Type != NumberOutOfRange || err.Index != index {
					t.Errorf("%d digits: %v", digits, err)
				}
				continue
			}
			v := mustParse(t, []byte(text), Config{})
			want, _ := new(big.Int).SetString(text, 10)
			if err != nil || n.Kind != BigInt || n.Text() != text || v.BigInt().Cmp(want) != 0 {
				t.Errorf("%d digits: %v", digits, err)
			}
			if v := mustParse(t, []byte(text+".5"), Config{}); v.Kind() != Float || !math.IsInf(v.Float(), 0) {
				t.Errorf("%d digits and a fraction: %s", digits, show(&v))
			}
		}
	}
}

func TestIntLengths(t *testing.T) {
	for size := 1; size < 100; size++ {
		for _, sign := range []string{"", "-"} {
			text := sign + strings.Repeat("9", size)
			want := "BigInt(" + text + ")"
			if size < 19 {
				want = "Int(" + text + ")"
			}
			if got := parsed(text, Config{}); got != want {
				t.Errorf("%s, want %s", got, want)
			}
		}
	}
	for _, c := range []struct{ json, want string }{
		{"9223372036854775807", "Int(9223372036854775807)"},
		{"-9223372036854775808", "Int(-9223372036854775808)"},
		{"9223372036854775808", "BigInt(9223372036854775808)"},
		{"-9223372036854775809", "BigInt(-9223372036854775809)"},
		{"18446744073709551616", "BigInt(18446744073709551616)"},
	} {
		if got := parsed(c.json, Config{}); got != c.want {
			t.Errorf("%s, want %s", got, c.want)
		}
	}
}

func TestNumberBoundaries(t *testing.T) {
	for _, integer := range []string{"1234567", "12345678", "123456789", "123456789012345", "1234567890123456",
		"12345678901234567", "123456789012345678", "1234567890123456789"} {
		for _, sign := range []string{"", "-"} {
			for _, suffix := range []string{"", ".125", "e-3", "E+3"} {
				token := sign + integer + suffix
				want := "Int(" + token + ")"
				if suffix != "" {
					f, _ := strconv.ParseFloat(token, 64)
					v := FloatValue(f)
					want = show(&v)
				}
				for _, offset := range []int{0, 1, 7, 15} {
					for _, trailing := range []string{"", ", 12345678901234567890]", "/", ":", "\x00", "\x80", "\xff", "]"} {
						p := NewParser([]byte(strings.Repeat(" ", offset) + token + trailing))
						peek, _ := p.Peek()
						n, err := p.ConsumeNumber(peek)
						v := numberValue(n)
						if err != nil || show(&v) != want || p.Index != offset+len(token) {
							t.Errorf("%q: %s, %v at %d, want %s", p.Data(), show(&v), err, p.Index, want)
						}
					}
				}
			}
		}
	}
}

func TestDigitRuns(t *testing.T) {
	for _, size := range []int{1, 7, 8, 9, 15, 16, 17, 18, 19, 20, 23, 24, 25, 40} {
		digits := strings.Repeat("7", size)
		for _, number := range []string{digits, "-" + digits, "1." + digits, "0." + digits, "1.5e" + digits, digits + "." + digits + "e-" + digits} {
			for _, trail := range []string{"", ",", "]", " "} {
				_, end, err := decodeNumber([]byte(number+trail), 0, number[0], false)
				if err != nil || end != len(number) {
					t.Errorf("%s%s: %d, %v", number, trail, end, err)
				}
			}
		}
	}
	for _, c := range []struct {
		json  string
		typ   ErrorType
		index int
	}{
		{"1.", EofWhileParsingValue, 2},
		{"1.e", InvalidNumber, 2},
		{"1.5e", EofWhileParsingValue, 4},
		{"1.5e+", EofWhileParsingValue, 5},
		{"1.5e+x", InvalidNumber, 5},
		{"1.5ex", InvalidNumber, 4},
		{"1e-", EofWhileParsingValue, 3},
		{"0.x", InvalidNumber, 2},
		{"0ex", InvalidNumber, 2},
		{"-01", InvalidNumber, 2},
		{"-a", InvalidNumber, 1},
		{"2121515572557277572557277e", EofWhileParsingValue, 26},
	} {
		wantError(t, []byte(c.json), c.typ, c.index)
	}
}

func TestNumberIntFromBytes(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"123", "Int(123)"},
		{"0", "Int(0)"},
		{"-0", "Int(0)"},
		{"-123", "Int(-123)"},
		{strings.Repeat("9", 29), "BigInt(" + strings.Repeat("9", 29) + ")"},
		{"x23", "invalid number at index 0"},
		{"", "invalid number at index 0"},
		{"-", "EOF while parsing a value at index 1"},
		{"-x", "invalid number at index 1"},
		{"-N", "invalid number at index 1"},
		{"NaN", "invalid number at index 0"},
		{"-Infinity", "invalid number at index 1"},
		{"2x3", "invalid number at index 1"},
		{"123 ", "invalid number at index 3"},
		{"123.1", "invalid number at index 3"},
		{"0.1", "invalid number at index 1"},
		{"1e3", "invalid number at index 1"},
		{"0123", "invalid number at index 1"},
		{strings.Repeat("9", 4309), "number out of range at index 4301"},
	} {
		n, err := NumberIntFromBytes([]byte(c.text))
		v := numberValue(n)
		got := show(&v)
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%.40q: %s, want %s", c.text, got, c.want)
		}
	}
}

// TestStringOffsets puts characters of all lengths, escapes and the end of the
// string at every offset of the eight bytes that the decoder reads at once.
func TestStringOffsets(t *testing.T) {
	for pad := range 40 {
		prefix := strings.Repeat("a", pad)
		for _, insert := range []string{"é", "±", "中", "💩", "中中中中", `\n`, `\"`, `\u4e2d`, ""} {
			for _, suffix := range []int{0, 1, 20} {
				data := []byte(`"` + prefix + insert + strings.Repeat("b", suffix) + `"`)
				var want string
				if err := json.Unmarshal(data, &want); err != nil {
					t.Fatal(err)
				}
				v := mustParse(t, data, Config{})
				if v.Str() != want {
					t.Errorf("%s: %q", data, v.Str())
				}
				if v.ASCII() && strings.ContainsFunc(want, func(r rune) bool { return r >= utf8.RuneSelf }) {
					t.Errorf("%s: ASCII", data)
				}
				if !v.ASCII() && (insert == "" || insert == `\n`) {
					t.Errorf("%s: not ASCII", data)
				}
				// In partial mode a string that is cut off anywhere gives a prefix.
				for cut := 1; cut <= len(data); cut++ {
					v := mustParse(t, data[:cut], Config{Partial: PartialTrailingStrings})
					if v.Kind() != Str || !strings.HasPrefix(want, v.Str()) {
						t.Errorf("%s cut at %d: %s", data, cut, show(&v))
					}
				}
			}
		}
		wantError(t, []byte(`"`+prefix+"\x07a\""), ControlCharacterWhileParsingString, pad+1)
		for _, lead := range []string{"é", "中", "💩"} {
			prefix := strings.Repeat(lead, pad)
			v := mustParse(t, []byte(`"`+prefix+`\n"`), Config{})
			if v.Str() != prefix+"\n" {
				t.Errorf("%q", v.Str())
			}
			wantError(t, []byte(`"`+prefix+"\x07\""), ControlCharacterWhileParsingString, len(prefix)+1)
		}
	}
}

func TestPartial(t *testing.T) {
	const list = `["string", true, null, 1, "foo`
	const object = `{"a": "value", "b": true, "c": false, "d": null, "e": 1, "f": 2.22, "g": [`
	for _, c := range []struct {
		json string
		mode PartialMode
		want string
	}{
		{list, PartialOn, `["string", true, null, Int(1)]`},
		{list, PartialTrailingStrings, `["string", true, null, Int(1), "foo"]`},
		{object, PartialTrailingStrings, `{"a": "value", "b": true, "c": false, "d": null, "e": Int(1), "f": Float(2.22), "g": []}`},
		{`"foo\`, PartialTrailingStrings, `"foo"`},
		{`"foo\u`, PartialTrailingStrings, `"foo"`},
		{`"foo\u1`, PartialTrailingStrings, `"foo"`},
		{`"foo\u12`, PartialTrailingStrings, `"foo"`},
		{`"foo\u123`, PartialTrailingStrings, `"foo"`},
		{`"foo\ud83d\ud`, PartialTrailingStrings, `"foo"`},
		{`"foo`, PartialOn, "EOF while parsing a string at line 1 column 4"},
		{``, PartialOn, "EOF while parsing a value at line 1 column 0"},
		{`[`, PartialOn, `[]`},
		{`{`, PartialOn, `{}`},
		{`{"a`, PartialTrailingStrings, `{}`},
		{`{"a"`, PartialTrailingStrings, `{}`},
		{`{"a":`, PartialTrailingStrings, `{}`},
		{`{"a": 1, "b`, PartialTrailingStrings, `{"a": Int(1)}`},
		{`{"a": 1, "b":`, PartialOn, `{"a": Int(1)}`},
		{`[1, 2.`, PartialOn, `[Int(1)]`},
		{`[1, -`, PartialOn, `[Int(1)]`},
		{`[1, tru`, PartialOn, `[Int(1)]`},
		{`[1, trux`, PartialOn, "expected ident at line 1 column 8"},
		{`[1, 2 x`, PartialOn, `[Int(1), Int(2)]`},
		{`[[1, "a`, PartialOn, `[[Int(1)]]`},
		{`[{"a": [1, {"b": "c`, PartialOn, `[{"a": [Int(1), {}]}]`},
		{`[{"a": [1, {"b": "c`, PartialTrailingStrings, `[{"a": [Int(1), {"b": "c"}]}]`},
		{`[1] x`, PartialOn, `[Int(1)]`},
		{`[1,]`, PartialOn, "trailing comma at line 1 column 4"},
	} {
		if got := parsed(c.json, Config{Partial: c.mode}); got != c.want {
			t.Errorf("%s: %s, want %s", c.json, got, c.want)
		}
	}
	for _, data := range [][]byte{[]byte(list), []byte(object), readTestdata(t, "pass1"), readTestdata(t, "medium_response")} {
		for _, mode := range []PartialMode{PartialOn, PartialTrailingStrings} {
			whole, _ := Parse(data, Config{Partial: mode})
			for i := 1; i < len(data); i++ {
				if v := mustParse(t, data[:i], Config{Partial: mode}); v.Kind() != whole.Kind() {
					t.Errorf("%s: %s", data[:i], show(&v))
				}
			}
		}
	}
}

// checkFloat compares with strconv.
func checkFloat(t *testing.T, text string) {
	t.Helper()
	want, _ := strconv.ParseFloat(text, 64)
	v := mustParse(t, []byte(text), Config{})
	if v.Kind() != Float || math.Float64bits(v.Float()) != math.Float64bits(want) {
		t.Errorf("%s: %s, want %v", text, show(&v), want)
	}
}

func TestManyFloats(t *testing.T) {
	state := uint64(0x853c49e6748fea9b)
	rand := func() uint64 {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		return state
	}
	digit := func() byte { return '0' + byte(rand()%10) }
	for _, text := range []string{"12.12", "13.813696130201759", "599.01160859540181", "195.050856528187481310935284622811025225961617"} {
		checkFloat(t, text)
	}
	for exp := -350; exp <= 350; exp++ {
		for _, mantissa := range []string{"1", "7.3", "2.225073858507", "1.7976931348623157", "9007199254740992", "9007199254740993.0"} {
			checkFloat(t, fmt.Sprintf("%se%d", mantissa, exp))
			checkFloat(t, fmt.Sprintf("-%sE%d", mantissa, exp))
		}
	}
	for intLen := 1; intLen <= 25; intLen++ {
		for fracLen := 1; fracLen <= 30; fracLen++ {
			var s []byte
			if rand()%2 == 0 {
				s = append(s, '-')
			}
			s = append(s, '1'+byte(rand()%9))
			for i := 1; i < intLen; i++ {
				s = append(s, digit())
			}
			s = append(s, '.')
			for range fracLen {
				s = append(s, digit())
			}
			checkFloat(t, string(s))
		}
	}
	for checked := 0; checked < 10_000; {
		f := math.Float64frombits(rand())
		if math.IsInf(f, 0) || math.IsNaN(f) {
			continue
		}
		checkFloat(t, strconv.FormatFloat(f, 'e', -1, 64))
		if s := strconv.FormatFloat(f, 'f', -1, 64); strings.Contains(s, ".") {
			checkFloat(t, s)
		}
		checked++
	}
	for range 10_000 {
		s := []byte("0.0000"[:2+rand()%5])
		for n := rand()%25 + 1; n > 0; n-- {
			s = append(s, digit())
		}
		checkFloat(t, string(s))
		checkFloat(t, fmt.Sprintf("%d.%018d5", rand()%1_000_000, rand()%1_000_000_000_000_000_000))
	}
	checkFloat(t, "5"+strings.Repeat("0", 500)+"E-6666")
	checkFloat(t, "5"+strings.Repeat("0", 500)+"E-500")
}

// TestLongExponents has texts whose exponent makes up for as many digits,
// which strconv alone does not convert rightly.
func TestLongExponents(t *testing.T) {
	zeros := strings.Repeat("0", 200_000)
	half := "9007199254740993" // half way between two floats
	for _, c := range []struct {
		text string
		want float64
	}{
		{"0." + zeros + "15e200001", 1.5},
		{"-0." + zeros + "15e+200001", -1.5},
		{"0." + zeros + "15e200310", math.Inf(1)},
		{"0." + zeros + "15e199600", 0},
		{"0." + zeros + half + "e200016", 9007199254740992},
		{"0." + zeros + half + zeros + "1e200016", 9007199254740994},
		{"1.5" + zeros + "e00000000000000000002", 150},
		{"12.5e-00001", 1.25},
		{"0.0e-99999", 0},
		{"1" + zeros[:4000] + ".0e-04000", 1},
		{"1e00308", 1e308},
		{"5e-00324", 5e-324},
	} {
		v := mustParse(t, []byte(c.text), Config{})
		if v.Kind() != Float || v.Float() != c.want {
			t.Errorf("%.20s...%s: %s, want %v", c.text, c.text[max(0, len(c.text)-20):], show(&v), c.want)
		}
	}
}

// TestReuse checks that a parse does not see what another left, and that no
// reference stays in the memory that is kept.
func TestReuse(t *testing.T) {
	documents := []string{
		`{"a": "escaped\nvalue", "b": [1, 2, {"c": [3, `,
		`[1, "two\n"] x`,
		`{"person": {"name": "x", "tags": ["a", "b"]}, "count": 3}`,
		"[]", "{}", `"just a string"`,
		`[5, {"b": "six\n"}]`,
	}
	var want []string
	for _, d := range documents {
		want = append(want, parsed(d, Config{}))
	}
	b := new(builder)
	for range 3 {
		for i, d := range documents {
			b.p.Reset([]byte(d))
			v, err := b.parse()
			got := show(&v)
			if err != nil {
				got = err.Description([]byte(d))
			}
			b.values.release()
			b.members.release()
			if got != want[i] {
				t.Errorf("%s: %s, want %s", d, got, want[i])
			}
			for _, v := range b.values.items[:cap(b.values.items)] {
				if v != (Value{}) {
					t.Errorf("%s: a value is left: %s", d, show(&v))
				}
			}
			for _, m := range b.members.items[:cap(b.members.items)] {
				if m != (Member{}) {
					t.Errorf("%s: a member is left: %q", d, m.Key)
				}
			}
		}
	}
}

func TestInterrupt(t *testing.T) {
	data := []byte("[" + strings.Repeat("[1, 2], ", 1<<18) + "0]")
	calls := 0
	_, err := Parse(data, Config{Interrupt: func() bool { calls++; return calls == 3 }})
	if err == nil || err.Type != Interrupted || calls != 3 {
		t.Errorf("%v after %d calls", err, calls)
	}
}

// fromAny returns the text of show for a value of encoding/json.
func fromAny(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(v)
	case string:
		return strconv.Quote(v)
	case json.Number:
		var n Value
		if i, err := strconv.ParseInt(string(v), 10, 64); err == nil {
			n = IntValue(i)
		} else if i, ok := new(big.Int).SetString(string(v), 10); ok {
			return fmt.Sprintf("BigInt(%s)", i)
		} else {
			f, _ := strconv.ParseFloat(string(v), 64)
			n = FloatValue(f)
		}
		return show(&n)
	case []any:
		var parts []string
		for _, e := range v {
			parts = append(parts, fromAny(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return "?"
}

// FuzzParse compares with encoding/json. The documents with objects are
// compared as arrays of their keys and values, because a map of Go has
// neither their order nor the keys that are there twice.
func FuzzParse(f *testing.F) {
	for _, name := range []string{"pass1", "pass2", "medium_response", "unicode", "short_floats", "x100"} {
		f.Add(readTestdata(f, name))
	}
	for _, s := range []string{`[1, -0, 0.5e-3, 1E400, 12345678901234567890123]`, `"\ud83d\ude00\u00e9é"`, `{"a": {"a": 1, "a": [null]}}`, "[1,\n2,]", `"\ud800"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, mode := range []PartialMode{PartialOff, PartialOn, PartialTrailingStrings} {
			v, err := Parse(data, Config{AllowInfNan: true, Partial: mode})
			if err != nil {
				_ = err.Description(data)
			} else {
				_ = show(&v)
			}
		}
		v, err := Parse(data, Config{})
		if !json.Valid(data) {
			if err == nil {
				t.Fatalf("%q: %s is not valid", data, show(&v))
			}
			return
		}
		if err != nil {
			switch err.Type {
			case InvalidUnicodeCodePoint, LoneLeadingSurrogateInHexEscape, UnexpectedEndOfHexEscape, NumberOutOfRange, RecursionLimitExceeded:
				return // encoding/json has no such error
			}
			t.Fatalf("%q: %v", data, err)
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		var want any
		if bytes.IndexByte(data, '{') >= 0 {
			if d.Decode(&want) != nil {
				return
			}
			compareAny(t, data, &v, want)
			return
		}
		if e := d.Decode(&want); e != nil {
			t.Fatalf("%q: %v", data, e)
		}
		if got, want := show(&v), fromAny(want); got != want {
			t.Errorf("%q: %s, want %s", data, got, want)
		}
	})
}

// compareAny compares a value with one of encoding/json, whose objects keep
// the last value of each key.
func compareAny(t *testing.T, data []byte, v *Value, want any) {
	switch want := want.(type) {
	case []any:
		items := v.Array()
		if v.Kind() != Array || len(items) != len(want) {
			t.Fatalf("%q: %s, want %v", data, show(v), want)
		}
		for i := range items {
			compareAny(t, data, &items[i], want[i])
		}
	case map[string]any:
		if v.Kind() != Object {
			t.Fatalf("%q: %s, want %v", data, show(v), want)
		}
		last := map[string]*Value{}
		members := v.Object()
		for i := range members {
			last[members[i].Key] = &members[i].Value
		}
		if len(last) != len(want) {
			t.Fatalf("%q: %s, want %v", data, show(v), want)
		}
		for k, w := range want {
			if last[k] == nil {
				t.Fatalf("%q: no key %q", data, k)
			}
			compareAny(t, data, last[k], w)
		}
	default:
		if got, want := show(v), fromAny(want); got != want {
			t.Fatalf("%q: %s, want %s", data, got, want)
		}
	}
}

// TestDivPow10 compares divPow10 with strconv, also half way between two
// floats and next to it.
func TestDivPow10(t *testing.T) {
	check := func(m uint64, k int) {
		t.Helper()
		want, err := strconv.ParseFloat(fmt.Sprintf("%de-%d", m, k), 64)
		if err != nil {
			t.Fatal(err)
		}
		if got := divPow10(m, k); got != want {
			t.Fatalf("%d / 10**%d: got %v, want %v", m, k, got, want)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 300_000 {
		check(max(1, r.Uint64()>>r.IntN(64)), r.IntN(20))
	}
	for range 100_000 {
		// (2n+1) / 2 * 2**j with a number n of 53 bits.
		k := r.IntN(11)
		half := (1<<53|r.Uint64N(1<<53))<<1 | 1 // 55 bits: a tie for k == 0
		check(half, 0)
		if p := uint64pow10[k]; half>>uint(k*7/2) < math.MaxUint64/p {
			m := (half >> uint(k*7/2)) * p
			check(max(1, m), k)
			check(m+1, k)
			check(max(2, m)-1, k)
		}
	}
	for k := range 20 {
		for _, m := range []uint64{1, 2, 5, 10, 1<<53 - 1, 1 << 53, 1<<53 + 1, 1<<54 + 2, 1<<54 + 6, math.MaxUint64, math.MaxUint64 - 1, uint64pow10[k]} {
			check(m, k)
		}
	}
	// An exact tie of a quotient: (2**54+1) * 5 / 10 is 2**53 + 0.5.
	for _, m := range []uint64{(1<<54 + 1) * 5, (1<<54 + 3) * 5, (1<<54+1)*5 + 1, (1<<54+1)*5 - 1} {
		check(m, 1)
	}
}

func TestBigFromText(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for n := 19; n <= maxIntDigits; n += 1 + n/40 {
		for _, sign := range []string{"", "-"} {
			for _, tail := range []string{"", strings.Repeat("0", n-1), strings.Repeat("9", n-1)} {
				b := []byte(sign + "1" + tail)
				for tail == "" && len(b) < n+len(sign) {
					b = append(b, byte('0'+r.IntN(10)))
				}
				want, ok := new(big.Int).SetString(string(b), 10)
				if got := bigFromText(string(b)); !ok || got.Cmp(want) != 0 {
					t.Fatalf("%s: got %v", b, got)
				}
			}
		}
	}
}
