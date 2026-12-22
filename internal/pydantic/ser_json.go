// The JSON writer of the serializers: pydantic-core's src/serializers/ser.rs
// (PythonSerializer, its escapes and compounds) with the formatters of
// src/serializers/shared.rs and serde_json's PrettyFormatter, and the text of
// floats of the crate zmij.

package pydantic

import (
	"math/big"
	"slices"
	"unicode/utf8"
	"unsafe"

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

	// full is set when a string was left out as it does not fit within the
	// memory limit (see bytes). orochi: a few long strings pass the limit
	// before the loops over the values look at it.
	full bool
	// seen is the capacity of buf that room has looked at, or -1 for a look.
	seen int
	// expect is the size of the last JSON (expected_json_size).
	expect int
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

// castFailed is the failure of a cast of v to the class name: a message, which
// is the text of the CastError alone, or a TypeError when w is nil.
func (w *jsonWriter) castFailed(ts *TS, v Value, name string) bool {
	if w != nil {
		return w.fail(castErrorText(ts, v, name))
	}
	notInstance(ts, v, name)
	return false
}

const jsonSpaces = "                                                                "

// newline begins a line of the current level.
func (w *jsonWriter) newline() {
	w.buf = append(w.buf, '\n')
	n := w.level * w.indent
	if n >= 1<<15 && !vm.X_PyMem_Fits(len(w.buf)+n) {
		w.full, w.seen = true, -1
		return
	}
	for ; n > 0; n -= len(jsonSpaces) {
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

func (w *jsonWriter) int64(v int64) { w.buf = appendJSONInt(w.buf, v) }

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
func (w *jsonWriter) str(s string) {
	if n := len(w.buf) + len(s); len(s) >= 1<<15 && n > cap(w.buf) && !vm.X_PyMem_Fits(n) {
		w.full, w.seen = true, -1
		return
	}
	w.buf = appendJSONString(w.buf, s, w.ascii)
}

// stop reports whether the loop over some values ends with an exception: the
// end of the run, or the MemoryError of the memory limit, which counts when buf
// has grown.
func (w *jsonWriter) stop(ts *TS) bool {
	return vm.X_Py_CheckVisit(ts) || cap(w.buf) != w.seen && !w.grown(ts)
}

// grown returns false with a MemoryError set when there is no room for more.
func (w *jsonWriter) grown(ts *TS) bool {
	size := cap(w.buf)
	if size > minLargeBuffer && !w.full {
		// It grows by a quarter each time, with a copy. When it has a sixteenth
		// of the size of the last one, it probably becomes as large.
		if want := w.expect + w.expect/16; size < want && size > want/16 && vm.X_PyMem_Fits(want) {
			w.buf = slices.Grow(w.buf, want-len(w.buf))
			size = cap(w.buf)
		} else {
			w.full = !vm.X_PyMem_Fits(size)
		}
	}
	if w.full {
		vm.PyErr_NoMemory(ts)
		return false
	}
	w.seen = size
	return true
}

// bytes returns the text, or raises MemoryError when some of it is missing. buf
// itself becomes the text when it is too large to be kept, and has little space
// left.
func (w *jsonWriter) bytes(ts *TS) (string, bool) {
	size := len(w.buf)
	if !w.full && cap(w.buf) > maxKeptBuffer && size > cap(w.buf)/8*7 {
		// Nothing writes to these bytes any more.
		text := unsafe.String(unsafe.SliceData(w.buf), size)
		w.buf = nil
		return text, true
	}
	if w.full || !vm.X_PyMem_Fits(size) {
		vm.PyErr_NoMemory(ts)
		return "", false
	}
	return string(w.buf), true
}

// appendJSONString appends s in quotes.
func appendJSONString(b []byte, s string, ascii bool) []byte {
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); {
		if i+8 <= len(s) {
			if x := load64(s[i : i+8]); !jsonSpecial(x) && (!ascii || x&highBits == 0) {
				i += 8
				continue
			}
		}
		c := s[i]
		esc := jsonEscapes[c]
		if esc == 0 && (c < utf8.RuneSelf || !ascii) {
			i++
			continue
		}
		b = append(b, s[start:i]...)
		if esc != 0 {
			b = appendJSONByte(b, esc, c)
			i++
		} else {
			r, size := utf8.DecodeRuneInString(s[i:])
			b = appendJSONRune(b, r)
			i += size
		}
		start = i
	}
	b = append(b, s[start:]...)
	return append(b, '"')
}

const (
	lowBits  = 0x0101010101010101
	highBits = 0x8080808080808080
)

// load64 returns the first eight bytes of s.
func load64(s string) uint64 {
	_ = s[7]
	return uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
		uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
}

// jsonSpecial reports whether a byte of x has an entry in jsonEscapes. A borrow
// can make it true without need, but never false.
func jsonSpecial(x uint64) bool {
	quote, backslash := x^'"'*lowBits, x^'\\'*lowBits
	return ((x-0x20*lowBits)&^x|(quote-lowBits)&^quote|(backslash-lowBits)&^backslash)&highBits != 0
}

// appendJSONUnits appends the code units of a str in quotes. It returns false
// for a lone surrogate.
func appendJSONUnits[T uint8 | uint16 | uint32](b []byte, units []T, ascii bool) ([]byte, bool) {
	b = append(slices.Grow(b, len(units)+len(units)/2+2), '"')
	for len(units) != 0 {
		// Room for a part at its longest, two escapes for each unit, so that the
		// loop only stores.
		part := units[:min(len(units), 32)]
		units = units[len(part):]
		b = slices.Grow(b, len(part)*12)
		out, n := b[:cap(b)], len(b)
		for _, u := range part {
			c := rune(u)
			switch {
			case c < utf8.RuneSelf:
				if esc := jsonEscapes[uint8(c)]; esc != 0 {
					n = len(appendJSONByte(out[:n], esc, uint8(c)))
				} else {
					out[n] = uint8(c)
					n++
				}
			case c >= 0xd800 && c < 0xe000:
				return nil, false
			case ascii:
				n = len(appendJSONRune(out[:n], c))
			case c < 0x800:
				to := (*[2]byte)(out[n:])
				to[0], to[1] = 0xc0|uint8(c>>6), 0x80|uint8(c&0x3f)
				n += 2
			case c < 0x10000:
				to := (*[3]byte)(out[n:])
				to[0], to[1], to[2] = 0xe0|uint8(c>>12), 0x80|uint8(c>>6&0x3f), 0x80|uint8(c&0x3f)
				n += 3
			default:
				n = len(utf8.AppendRune(out[:n], c))
			}
		}
		b = out[:n]
	}
	return append(b, '"'), true
}

// appendJSONByte appends the escape of c, whose entry in jsonEscapes is esc.
func appendJSONByte(b []byte, esc, c byte) []byte {
	if esc == 'u' {
		return append(b, '\\', 'u', '0', '0', lowerHex[c>>4], lowerHex[c&15])
	}
	return append(b, '\\', esc)
}

// appendJSONRune appends the escape of r, which is not ASCII.
func appendJSONRune(b []byte, r rune) []byte {
	if r >= 0x10000 {
		r -= 0x10000
		b = appendJSONEscape(b, 0xd800+r>>10)
		r = 0xdc00 + r&0x3ff
	}
	return appendJSONEscape(b, r)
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
	s := vm.ObjectOf[vm.StrObject](v)
	if n := vm.PyUnicode_GET_LENGTH(s); n >= 1<<15 && len(w.buf)+n > cap(w.buf) && !vm.X_PyMem_Fits(len(w.buf)+n) {
		vm.PyErr_NoMemory(ts)
		return false
	}
	if !vm.PyUnicode_IS_ASCII(s) {
		var buf []byte
		ok := false
		switch vm.PyUnicode_KIND(s) {
		case vm.PyUnicode_1BYTE_KIND:
			buf, ok = appendJSONUnits(w.buf, vm.PyUnicode_1BYTE_DATA(s), w.ascii)
		case vm.PyUnicode_2BYTE_KIND:
			buf, ok = appendJSONUnits(w.buf, vm.PyUnicode_2BYTE_DATA(s), w.ascii)
		default:
			buf, ok = appendJSONUnits(w.buf, vm.PyUnicode_4BYTE_DATA(s), w.ascii)
		}
		if ok {
			w.buf = buf
			return true
		}
	}
	text, ok := vm.PyUnicode_AsUTF8AndCheck(ts, s) // raises for a surrogate
	return w.strOK(text, ok)
}

// float writes v as serialize_f64 of PythonSerializer does.
func (w *jsonWriter) float(v float64) { w.buf = appendJSONFloat(w.buf, v) }
