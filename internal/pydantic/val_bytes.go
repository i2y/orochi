// Translates src/validators/bytes.rs, ValBytesMode of src/validators/config.rs
// and validate_bytes of the three inputs. The decoding of base64 and hex and
// its errors are those of the crates base64 0.23.1 and hex 0.4.3.

package pydantic

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("bytes", buildBytesValidator) }

// bytesValidator is BytesValidator and BytesConstrainedValidator.
type bytesValidator struct {
	strict      bool
	constrained bool
	mode        valBytesMode
	minLength   int // -1 is None
	maxLength   int // -1 is None
}

func buildBytesValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	maxLength, ok := schemaGet(ts, schema, strMaxLength)
	if !ok {
		return nil, false
	}
	minLength, ok := schemaGet(ts, schema, strMinLength)
	if !ok {
		return nil, false
	}
	v := &bytesValidator{constrained: !minLength.IsNULL() || !maxLength.IsNULL()}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	if v.mode, ok = valBytesModeFromConfig(ts, config); !ok {
		return nil, false
	}
	if v.minLength, ok = schemaUsize(ts, schema, strMinLength); !ok {
		return nil, false
	}
	v.maxLength, ok = schemaUsize(ts, schema, strMaxLength)
	return v, ok
}

func (v *bytesValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	b, e, err := in.validateBytes(ts, st.strictOr(v.strict), v.mode)
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	if v.constrained {
		length := len(b.bytes())
		if v.minLength >= 0 && length < v.minLength {
			return vm.NULL, newValError(errBytesTooShort(v.minLength), in)
		}
		if v.maxLength >= 0 && length > v.maxLength {
			return vm.NULL, newValError(errBytesTooLong(v.maxLength), in)
		}
	}
	return b.toPython(), nil
}

func (v *bytesValidator) getName() string {
	if v.constrained {
		return "constrained-bytes"
	}
	return "bytes"
}

func (v *bytesValidator) debugNode() any {
	modes := [...]debugRaw{valBytesUTF8: "Utf8", valBytesBase64: "Base64", valBytesHex: "Hex"}
	mode := debugStruct{"ValBytesMode", []debugField{{"ser", modes[v.mode]}}}
	if !v.constrained {
		return debugVariant("Bytes", "BytesValidator", debugField{"strict", v.strict}, debugField{"bytes_mode", mode})
	}
	return debugVariant("ConstrainedBytes", "BytesConstrainedValidator",
		debugField{"strict", v.strict}, debugField{"bytes_mode", mode},
		debugField{"max_length", debugOptionalUsize(v.maxLength)}, debugField{"min_length", debugOptionalUsize(v.minLength)})
}

/* ----- the input */

// eitherBytes is EitherBytes: a bytes object, or s when py is NULL.
type eitherBytes struct {
	py Value
	s  string
}

// bytes is as_slice.
func (b eitherBytes) bytes() string {
	if b.py.IsNULL() {
		return b.s
	}
	return vm.PyBytes_AS_STRING(b.py)
}

func (b eitherBytes) toPython() Value {
	if b.py.IsNULL() {
		return vm.PyBytes_FromString(b.s)
	}
	return b.py
}

// validateBytes is validate_bytes.
func (in input) validateBytes(ts *TS, strict bool, mode valBytesMode) (eitherBytes, exactness, *valError) {
	switch in.kind {
	case inputJSON:
		if in.js.Kind() != jiter.Str {
			return eitherBytes{}, noExactness, newValError(errBytesType(), in)
		}
		return in.bytesFromText(in.js.Str(), true, mode, exactnessStrict)
	case inputJSONKey:
		return in.bytesFromText(in.js.Str(), true, mode, exactnessStrict)
	case inputStrings:
		if !vm.PyUnicode_Check(in.py) {
			return eitherBytes{}, noExactness, newValError(errBytesType(), in)
		}
		s, err := strText(ts, in.py)
		if err != nil {
			return eitherBytes{}, noExactness, err
		}
		return in.bytesFromText(s, false, mode, exactnessStrict)
	}
	switch {
	case vm.PyBytes_CheckExact(in.py):
		return eitherBytes{py: in.py}, exactnessExact, nil
	case vm.PyBytes_Check(in.py):
		return eitherBytes{py: in.py}, exactnessStrict, nil
	case strict:
	case vm.PyUnicode_Check(in.py):
		s, err := strText(ts, in.py)
		if err != nil {
			return eitherBytes{}, noExactness, err
		}
		return in.bytesFromText(s, false, mode, exactnessLax)
	case vm.PyByteArray_Check(in.py):
		return eitherBytes{s: string(vm.PyByteArray_AS_STRING(in.py))}, exactnessLax, nil
	}
	return eitherBytes{}, noExactness, newValError(errBytesType(), in)
}

// bytesFromText returns the bytes that s stands for. A view says that s is a
// part of a larger text, which the result shall not keep alive.
func (in input) bytesFromText(s string, view bool, mode valBytesMode, e exactness) (eitherBytes, exactness, *valError) {
	b, typ, ok := mode.deserializeString(s)
	if !ok {
		return eitherBytes{}, noExactness, newValError(typ, in)
	}
	if view && mode == valBytesUTF8 {
		b = strings.Clone(b)
	}
	return eitherBytes{s: b}, e, nil
}

/* ----- the modes */

// valBytesMode is ValBytesMode: what a str stands for (val_json_bytes).
type valBytesMode uint8

const (
	valBytesUTF8 valBytesMode = iota
	valBytesBase64
	valBytesHex
)

// valBytesModeFromConfig is ValBytesMode::from_config.
func valBytesModeFromConfig(ts *TS, config Value) (valBytesMode, bool) {
	s, found, ok := schemaStr(ts, config, strValJsonBytes)
	if !found || !ok {
		return valBytesUTF8, ok
	}
	switch s {
	case "utf8":
		return valBytesUTF8, true
	case "base64":
		return valBytesBase64, true
	case "hex":
		return valBytesHex, true
	}
	return valBytesUTF8, raiseSchemaError(ts, "Invalid BytesMode serialization mode: `%s`, expected utf8 or base64 or hex or ", s)
}

// deserializeString is deserialize_string: the bytes of s, or false with the
// error type.
func (m valBytesMode) deserializeString(s string) (string, errorType, bool) {
	var b, encoding, message string
	switch m {
	case valBytesUTF8:
		return s, errorType{}, true
	case valBytesBase64:
		var bad byte
		b, bad, message = decodeBase64(s, '-', '_')
		if bad == '/' || bad == '+' {
			b, _, message = decodeBase64(s, '+', '/')
		}
		encoding = "base64"
	case valBytesHex:
		b, message = decodeHex(s)
		encoding = "hex"
	}
	if message != "" {
		return "", errBytesInvalidEncoding(encoding, message), false
	}
	return b, errorType{}, true
}

// decodeBase64 decodes s, whose padding can be missing. c62 and c63 are the
// symbols for 62 and 63. An error comes as a message, with the symbol when it
// is one that the alphabet does not have.
func decodeBase64(s string, c62, c63 byte) (decoded string, bad byte, message string) {
	const invalid = 0xff
	value := func(c byte) byte {
		switch {
		case 'A' <= c && c <= 'Z':
			return c - 'A'
		case 'a' <= c && c <= 'z':
			return c - 'a' + 26
		case '0' <= c && c <= '9':
			return c - '0' + 52
		case c == c62:
			return 62
		case c == c63:
			return 63
		}
		return invalid
	}
	invalidByte := func(i int) (string, byte, string) {
		return "", s[i], fmt.Sprintf("Invalid symbol %d, offset %d.", s[i], i)
	}
	rem := len(s) % 4
	if rem == 1 {
		// Say that there is a newline at the end rather than that the length
		// is wrong.
		if last := len(s) - 1; s[last] != '=' && value(s[last]) == invalid {
			return invalidByte(last)
		}
	}
	// The last quad, complete or not, can have padding.
	quads := len(s) - rem
	if rem == 0 && quads > 0 {
		quads -= 4
	}
	out := make([]byte, 0, (len(s)+3)/4*3)
	for i := 0; i < quads; i += 4 {
		var accum uint32
		for j := i; j < i+4; j++ {
			v := value(s[j])
			if v == invalid {
				return invalidByte(j)
			}
			accum = accum<<6 | uint32(v)
		}
		out = append(out, byte(accum>>16), byte(accum>>8), byte(accum))
	}

	// decode_suffix
	var accum uint32
	symbols, padding, firstPadding := 0, 0, 0
	var lastValue byte
	for i := quads; i < len(s); i++ {
		if s[i] == '=' {
			if i-quads < 2 {
				return invalidByte(i)
			}
			if padding == 0 {
				firstPadding = i
			}
			padding++
			continue
		}
		if padding > 0 {
			return invalidByte(firstPadding)
		}
		v := value(s[i])
		if v == invalid {
			return invalidByte(i)
		}
		lastValue = v
		accum |= uint32(v) << (26 - 6*symbols)
		symbols++
	}
	if len(s) != 0 && symbols < 2 {
		return "", 0, fmt.Sprintf("Invalid input length: %d", quads+symbols)
	}
	n := symbols * 6 / 8
	if accum<<(8*n) != 0 {
		last := quads + symbols - 1
		return "", 0, fmt.Sprintf("Invalid last symbol 0x%02x ('%c') at offset %d, decoded as 0b%08b.", s[last], s[last], last, lastValue)
	}
	for range n {
		out = append(out, byte(accum>>24))
		accum <<= 8
	}
	return string(out), 0, ""
}

// decodeHex decodes pairs of hexadecimal digits. An error comes as a message.
func decodeHex(s string) (decoded, message string) {
	if len(s)%2 != 0 {
		return "", "Odd number of digits"
	}
	out := make([]byte, len(s)/2)
	for i := range len(s) {
		v, ok := hexDigit(s[i])
		if !ok {
			return "", fmt.Sprintf("Invalid character %s at position %d", rustDebugChar(rune(s[i])), i)
		}
		out[i/2] = out[i/2]<<4 | v
	}
	return string(out), ""
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// rustDebugChar is Rust's format!("{c:?}") of a char.
func rustDebugChar(c rune) string {
	switch c {
	case '"':
		return `'"'`
	case '\'':
		return `'\''`
	}
	s := rustDebugString(string(c))
	return "'" + s[1:len(s)-1] + "'"
}
