// The JSON writer of the serializers: pydantic-core's src/serializers/ser.rs
// (PythonSerializer, its escapes and compounds) with the formatters of
// src/serializers/shared.rs and serde_json's PrettyFormatter, and the text of
// floats of the crate zmij.

package pydantic

import (
	"math"
	"math/big"
	"strconv"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
)

// jsonWriter writes JSON into buf: PythonSerializer with one of its four
// formatters, which indent and ascii choose.
//
// A serializer that fails returns false, with an exception set on the thread
// state or with a message in the writer (fail). Rust turns each exception into
// such a message at once; orochi does it where the message is needed
// (serErrorMessage), as no Python code runs in between.
type jsonWriter struct {
	buf []byte

	indent int  // spaces for each level, or -1: compact
	ascii  bool // escape what is not ASCII

	level    int  // current_indent of PrettyFormatter
	hasValue bool // has_value of PrettyFormatter

	failed bool
	err    string
}

// jsonState is serde_json's State of an array or object that is written.
type jsonState uint8

const (
	jsonEmpty jsonState = iota // "[]" was written at once, since the length was 0
	jsonFirst
	jsonRest
)

// fail sets the error message of w and returns false.
func (w *jsonWriter) fail(msg string) bool {
	w.failed = true
	w.err = msg
	return false
}

const jsonSpaces = "                                                                "

// newline begins a line of the current level.
func (w *jsonWriter) newline() {
	w.buf = append(w.buf, '\n')
	for n := w.level * w.indent; n > 0; n -= len(jsonSpaces) {
		w.buf = append(w.buf, jsonSpaces[:min(n, len(jsonSpaces))]...)
	}
}

// beginArray and beginObject write the bracket. length is -1 when it is not
// known. With length 0 the closing bracket follows at once, and the end
// function writes nothing unless a value came nevertheless (as in Rust).
func (w *jsonWriter) beginArray(length int) jsonState  { return w.begin('[', ']', length) }
func (w *jsonWriter) beginObject(length int) jsonState { return w.begin('{', '}', length) }

func (w *jsonWriter) begin(open, end byte, length int) jsonState {
	w.level++
	w.hasValue = false
	w.buf = append(w.buf, open)
	if length == 0 {
		w.closeWith(end)
		return jsonEmpty
	}
	return jsonFirst
}

// beginValue writes what comes before a value of an array or a key of an
// object, and returns the next state.
func (w *jsonWriter) beginValue(state jsonState) jsonState {
	if state != jsonFirst {
		w.buf = append(w.buf, ',')
	}
	if w.indent >= 0 {
		w.newline()
	}
	return jsonRest
}

// endValue follows each value.
func (w *jsonWriter) endValue() { w.hasValue = true }

// endArray and endObject write the closing bracket.
func (w *jsonWriter) endArray(state jsonState)  { w.end(']', state) }
func (w *jsonWriter) endObject(state jsonState) { w.end('}', state) }

func (w *jsonWriter) end(end byte, state jsonState) {
	if state != jsonEmpty {
		w.closeWith(end)
	}
}

func (w *jsonWriter) closeWith(end byte) {
	w.level--
	if w.indent >= 0 && w.hasValue {
		w.newline()
	}
	w.buf = append(w.buf, end)
}

// key writes the key of an object and the colon.
func (w *jsonWriter) key(state jsonState, key string) jsonState {
	state = w.beginValue(state)
	w.str(key)
	w.colon()
	return state
}

func (w *jsonWriter) colon() {
	if w.indent >= 0 {
		w.buf = append(w.buf, ':', ' ')
	} else {
		w.buf = append(w.buf, ':')
	}
}

func (w *jsonWriter) null() { w.buf = append(w.buf, "null"...) }

func (w *jsonWriter) bool(v bool) {
	if v {
		w.buf = append(w.buf, "true"...)
	} else {
		w.buf = append(w.buf, "false"...)
	}
}

func (w *jsonWriter) int64(v int64) { w.buf = strconv.AppendInt(w.buf, v, 10) }

func (w *jsonWriter) big(v *big.Int) { w.buf = v.Append(w.buf, 10) }

// pyInt writes the int v.
func (w *jsonWriter) pyInt(v Value) {
	n, overflow := vm.PyLong_AsLongAndOverflow(v)
	if overflow == 0 {
		w.int64(n)
	} else if b, ok := vm.PyLong_AsBigCopy(v); ok {
		w.big(b)
	}
}

// jsonEscapes is ESCAPE of ser.rs: 0 for a byte that is written as it is, 'u'
// for one written as \u00xx, else the letter after the backslash.
var jsonEscapes = func() (t [256]byte) {
	for i := range 0x20 {
		t[i] = 'u'
	}
	t['\b'], t['\t'], t['\n'], t['\f'], t['\r'] = 'b', 't', 'n', 'f', 'r'
	t['"'], t['\\'] = '"', '\\'
	return t
}()

const lowerHex = "0123456789abcdef"

// str writes the string s, which is valid UTF-8.
func (w *jsonWriter) str(s string) { w.buf = appendJSONString(w.buf, s, w.ascii) }

// appendJSONString appends s in quotes.
func appendJSONString(b []byte, s string, ascii bool) []byte {
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		esc := jsonEscapes[c]
		if esc == 0 && (c < utf8.RuneSelf || !ascii) {
			i++
			continue
		}
		b = append(b, s[start:i]...)
		if esc != 0 {
			if esc == 'u' {
				b = append(b, '\\', 'u', '0', '0', lowerHex[c>>4], lowerHex[c&15])
			} else {
				b = append(b, '\\', esc)
			}
			i++
		} else {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r >= 0x10000 {
				r -= 0x10000
				b = appendJSONEscape(b, 0xd800+r>>10)
				r = 0xdc00 + r&0x3ff
			}
			b = appendJSONEscape(b, r)
			i += size
		}
		start = i
	}
	b = append(b, s[start:]...)
	return append(b, '"')
}

// strOK writes s if ok is set, and returns ok.
func (w *jsonWriter) strOK(s string, ok bool) bool {
	if ok {
		w.str(s)
	}
	return ok
}

func appendJSONEscape(b []byte, r rune) []byte {
	return append(b, '\\', 'u', lowerHex[r>>12&15], lowerHex[r>>8&15], lowerHex[r>>4&15], lowerHex[r&15])
}

// pyStr writes the str v, or raises UnicodeEncodeError for a lone surrogate.
func (w *jsonWriter) pyStr(ts *TS, v Value) bool {
	s, ok := vm.PyUnicode_AsUTF8AndCheck(ts, vm.ObjectOf[vm.StrObject](v))
	if !ok {
		return false
	}
	w.str(s)
	return true
}

// float writes v as serialize_f64 of PythonSerializer does.
func (w *jsonWriter) float(v float64) { w.buf = appendJSONFloat(w.buf, v) }

// appendJSONFloat appends the shortest text that reads back as v, in the form
// of zmij: 1.0, 0.00001, 1e-6, 1.5e+16.
func appendJSONFloat(b []byte, v float64) []byte {
	abs := math.Abs(v)
	switch {
	case v != v:
		return append(b, "NaN"...)
	case math.IsInf(v, 1):
		return append(b, "Infinity"...)
	case math.IsInf(v, -1):
		return append(b, "-Infinity"...)
	case abs == 0 || abs >= 1e-5 && abs < 1e16:
		b = strconv.AppendFloat(b, v, 'f', -1, 64)
		if math.Trunc(v) == v {
			b = append(b, '.', '0')
		}
		return b
	}
	b = strconv.AppendFloat(b, v, 'e', -1, 64)
	// Go writes the exponent with two digits at least.
	if n := len(b); b[n-2] == '0' && (b[n-3] == '-' || b[n-3] == '+') {
		b[n-2] = b[n-1]
		b = b[:n-1]
	}
	return b
}

// rustFloatText is Rust's Display of an f64, which never has an exponent.
func rustFloatText(v float64) string {
	switch {
	case v != v:
		return "NaN"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
