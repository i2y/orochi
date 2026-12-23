// The usual format specifications (orochi's own): a fill character and an
// alignment, a sign, #, 0, a width, a grouping, a precision and a type, for
// ints of int64, floats and ASCII strs, made in one go in a buffer of bytes.
// formatter_unicode.go has the translation of Python/formatter_unicode.c, which
// does all others and raises for the wrong ones.

package vm

import (
	"math"
	"strconv"
	"unsafe"
)

// shortSpec is a parsed format specification.
type shortSpec struct {
	fill      byte
	align     byte // '<', '>', '=', '^' or 0
	sign      byte // '+', '-', ' ' or 0
	group     byte // ',', '_' or 0
	typ       byte // or 0
	zero      bool // the fill character comes from a 0 before the width
	alternate bool
	width     int
	precision int // or -1
}

// shortSpecMost is the largest width and precision that parse takes.
const shortSpecMost = 99

// parse sets p to the parts of the ASCII string s, which is not empty, and
// reports whether it could. The z of floats and the grouping of the fraction
// are for parse_internal_render_format_spec, as what is wrong is.
func (p *shortSpec) parse(s string) bool {
	isAlign := func(c byte) bool { return c == '<' || c == '>' || c == '=' || c == '^' }
	*p = shortSpec{fill: ' ', precision: -1}
	i, filled := 0, false
	if len(s) >= 2 && isAlign(s[1]) {
		p.fill, p.align, i, filled = s[0], s[1], 2, true
	} else if isAlign(s[0]) {
		p.align, i = s[0], 1
	}
	if i < len(s) && (s[i] == '+' || s[i] == '-' || s[i] == ' ') {
		p.sign = s[i]
		i++
	}
	if i < len(s) && s[i] == '#' {
		p.alternate = true
		i++
	}
	if !filled && i < len(s) && s[i] == '0' {
		p.fill, p.zero = '0', true
		i++
	}
	for ; i < len(s) && s[i]-'0' <= 9; i++ {
		if p.width = 10*p.width + int(s[i]-'0'); p.width > shortSpecMost {
			return false
		}
	}
	if i < len(s) && (s[i] == ',' || s[i] == '_') {
		p.group = s[i]
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		if i == len(s) || s[i]-'0' > 9 {
			return false
		}
		p.precision = 0
		for ; i < len(s) && s[i]-'0' <= 9; i++ {
			if p.precision = 10*p.precision + int(s[i]-'0'); p.precision > shortSpecMost {
				return false
			}
		}
	}
	if i < len(s) {
		p.typ = s[i]
		i++
	}
	return i == len(s)
}

// isText reports whether p is right for a str.
func (p *shortSpec) isText() bool {
	return (p.typ == 0 || p.typ == 's') && p.align != '=' && p.sign|p.group == 0 && !p.alternate
}

// whole reports whether format(s, p) is the exact str s itself.
func (p *shortSpec) whole(s *StrObject) bool {
	n := PyUnicode_GET_LENGTH(s)
	return p.isText() && p.width <= n && (p.precision < 0 || p.precision >= n)
}

// append appends format(v, p) to out and reports whether it could. It leaves
// all but exact ints that fit in an int64, exact floats and exact ASCII strs to
// the general code, and what that refuses.
func (p *shortSpec) append(out []byte, v Value) ([]byte, bool) {
	start := len(out)
	prefix := 0 // the bytes before the digits
	switch Py_TYPE(v) {
	case &PyUnicode_Type:
		s := asStr(v)
		if !s.ascii || !p.isText() {
			return out, false
		}
		text := s.data
		if p.precision >= 0 && p.precision < len(text) {
			text = text[:p.precision]
		}
		return p.pad(append(out, text...), start, 0, true)
	case &PyLong_Type:
		i, large := longValue(v)
		if large != nil {
			return out, false
		}
		base := 10
		switch p.typ {
		case 0, 'd':
		case 'x', 'X':
			base = 16
		case 'o':
			base = 8
		case 'b':
			base = 2
		default:
			return p.appendFloat(out, float64(i))
		}
		if p.precision >= 0 || p.group != 0 && base != 10 {
			return out, false
		}
		out = p.appendSign(out, i < 0)
		if p.alternate && base != 10 {
			out = append(out, '0', p.typ)
		}
		prefix = len(out) - start
		out = strconv.AppendUint(out, absUint64(i), base)
		if p.typ == 'X' {
			for k, c := range out[start+prefix:] {
				if c >= 'a' {
					out[start+prefix+k] = c - ('a' - 'A')
				}
			}
		}
	case &PyFloat_Type:
		return p.appendFloat(out, PyFloat_AS_DOUBLE(v))
	default:
		return out, false
	}
	return p.pad(out, start, prefix, false)
}

// appendSign appends the sign of a number.
func (p *shortSpec) appendSign(out []byte, negative bool) []byte {
	if negative {
		return append(out, '-')
	}
	if p.sign == '+' || p.sign == ' ' {
		return append(out, p.sign)
	}
	return out
}

// appendFloat is append of a float. The digits are those of _Py_dg_dtoa, which
// takes them from strconv too.
func (p *shortSpec) appendFloat(out []byte, x float64) ([]byte, bool) {
	start := len(out)
	precision, typ := p.precision, p.typ
	if precision < 0 {
		precision = 6
	}
	switch typ {
	case 'f', 'F':
		typ = 'f'
	case '%':
		x *= 100
		typ = 'f'
	case 'e', 'E':
	case 'g', 'G':
		precision = max(precision, 1)
	default: // among them none, which is close to repr
		return out, false
	}
	if p.alternate || precision > 20 || !(math.Abs(x) < 1e20) {
		return out, false
	}
	out = p.appendSign(out, math.Signbit(x))
	prefix := len(out) - start
	out = strconv.AppendFloat(out, math.Abs(x), typ, precision, 64)
	if p.typ == '%' {
		out = append(out, '%')
	}
	return p.pad(out, start, prefix, false)
}

// pad puts the grouping and the padding into the number or text from start on
// in out, with prefix bytes before its digits; text tells which it is.
func (p *shortSpec) pad(out []byte, start, prefix int, text bool) ([]byte, bool) {
	align := p.align
	if align == 0 {
		switch {
		case text:
			align = '<'
		case p.zero:
			align = '='
		default:
			align = '>'
		}
	}
	if p.group != 0 {
		if align == '=' && p.fill == '0' {
			return out, false // the zeros are grouped too
		}
		from := start + prefix
		n := from
		for n < len(out) && out[n]-'0' <= 9 {
			n++
		}
		for n -= 3; n > from; n -= 3 {
			out = append(out, 0)
			copy(out[n+1:], out[n:])
			out[n] = p.group
		}
	}
	size := len(out) - start
	fill := p.width - size
	if fill <= 0 {
		return out, true
	}
	left := fill
	switch align {
	case '<':
		left = 0
	case '^':
		left = fill / 2
	case '=':
		start += prefix
		size -= prefix
	}
	for range fill {
		out = append(out, p.fill)
	}
	if left > 0 {
		all := out[start:]
		copy(all[left:], all[:size])
		for i := range all[:left] {
			all[i] = p.fill
		}
	}
	return out, true
}

// formatShort returns format(v, spec) for an int, a float or a str v and an
// ASCII spec that is not empty, or NULL (without an exception) when that is for
// the general code.
func formatShort(v Value, spec string) Value {
	var p shortSpec
	if !p.parse(spec) {
		return NULL
	}
	if PyUnicode_CheckExact(v) && p.whole(asStr(v)) {
		return v
	}
	var buf [128]byte
	out, ok := p.append(buf[:0], v)
	if !ok {
		return NULL
	}
	return newStrPiece(unsafe.String(unsafe.SliceData(out), len(out)), true).value()
}
