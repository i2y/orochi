// Translates src/validators/uuid.rs. The parsing of a UUID and its errors are
// those of the crate uuid 1.23.4 (Copyright 2013-2014 The Rust Project
// Developers, 2018 The Uuid Project Developers, MIT or Apache-2.0).

package pydantic

import (
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("uuid", buildUuidValidator) }

var (
	uuidTypeSlot        = vm.NewInterpSlot[Value]()
	uuidSafeUnknownSlot = vm.NewInterpSlot[Value]()
)

var strIsSafe = newInterned("is_safe")

// uuidValidator is UuidValidator.
type uuidValidator struct {
	strict  bool
	version int // 0 is None
}

func buildUuidValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	v := &uuidValidator{}
	version, ok := schemaGet(ts, schema, strVersion)
	if !ok {
		return nil, false
	}
	if !version.IsNULL() {
		n, ok := extractI64(ts, version)
		if !ok {
			return nil, false
		}
		switch {
		case n < 0:
			setError(ts, vm.PyExc_OverflowError, "number too small to fit in target type")
			return nil, false
		case n > 255:
			setError(ts, vm.PyExc_OverflowError, "number too large to fit in target type")
			return nil, false
		case n < 1 || n == 2 || n > 8:
			// orochi: the crate panics.
			return nil, raiseSchemaError(ts, "internal error: entered unreachable code")
		}
		v.version = int(n)
	}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	return v, true
}

func (v *uuidValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	class, ok := importTypeOnce(ts, uuidTypeSlot, "uuid", "UUID")
	if !ok {
		return vm.NULL, errInternal
	}
	if obj, ok := in.asPython(); ok {
		// input_as_python_instance
		switch vm.PyObject_IsInstance(ts, obj, vm.ValueOf(class)) {
		case 1:
			if v.version != 0 {
				version := vm.PyObject_GetAttr(ts, obj, strVersion.value(ts))
				if version.IsNULL() {
					return vm.NULL, errInternal
				}
				same := false
				if !vm.Is(version, vm.Py_None) {
					n, ok := extractUsize(ts, version)
					if !ok {
						return vm.NULL, errInternal
					}
					same = n == v.version
				}
				if !same {
					return vm.NULL, newValError(errUuidVersion(v.version), in)
				}
			}
			return obj, nil
		case -1:
			vm.X_PyErr_Clear(ts)
		}
	}
	if st.extra.inputType == inputPython {
		if st.strictOr(v.strict) {
			return vm.NULL, newValError(errIsInstanceOf(qualNameOr(ts, class, "UUID")), in)
		}
		// In JSON a string is the exact form of a UUID.
		st.floorExactness(exactnessLax)
	}
	id, err := v.getUuid(ts, in)
	if err != nil {
		return vm.NULL, err
	}
	// The variant must be that of RFC 9562.
	if v.version != 0 && (id.version() != v.version || id[8]&0xc0 != 0x80) {
		return vm.NULL, newValError(errUuidVersion(v.version), in)
	}
	return createPyUuid(ts, class, &id)
}

func (*uuidValidator) getName() string { return "uuid" }

func (v *uuidValidator) debugNode() any {
	version := any(debugNone)
	if v.version != 0 {
		version = debugSome{v.version}
	}
	return debugVariant("Uuid", "UuidValidator", debugField{"strict", v.strict}, debugField{"version", version})
}

// getUuid is get_uuid: the UUID of a str or bytes, which have its text, or of
// 16 bytes.
func (v *uuidValidator) getUuid(ts *TS, in input) (uuidBytes, *valError) {
	var id uuidBytes
	var message string
	if either, _, err := in.validateStr(ts, true, false); dropError(ts, err) {
		s, err := either.text(ts)
		if err != nil {
			return id, err
		}
		id, message = parseUuid(s)
	} else {
		either, _, err := in.validateBytes(ts, true, valBytesUTF8)
		if !dropError(ts, err) {
			return id, newValError(errUuidType(), in)
		}
		b := either.bytes()
		isText := false
		if utf8.ValidString(b) {
			id, message = parseUuid(b)
			isText = message == ""
		}
		if !isText {
			message = ""
			if len(b) != len(id) {
				message = fmt.Sprintf("invalid length: expected 16 bytes, found %d", len(b))
			}
			copy(id[:], b)
		}
	}
	if message != "" {
		return id, newValError(errUuidParsing(message), in)
	}
	if v.version != 0 && id.version() != v.version {
		return id, newValError(errUuidVersion(v.version), in)
	}
	return id, nil
}

// createPyUuid is create_py_uuid. It sets the attributes of a new instance
// itself; UUID.__init__ would check them again.
func createPyUuid(ts *TS, class *vm.TypeObject, id *uuidBytes) (Value, *valError) {
	unknown := uuidSafeUnknownSlot.Get(ts)
	if unknown == nil {
		safe := vm.PyImport_ImportModuleAttrString(ts, "uuid", "SafeUUID")
		if safe.IsNULL() {
			return vm.NULL, errInternal
		}
		v := vm.PyObject_GetItem(ts, safe, vm.PyUnicode_FromString("unknown"))
		if v.IsNULL() {
			return vm.NULL, errInternal
		}
		unknown = &v
		uuidSafeUnknownSlot.Set(ts, unknown)
	}
	obj := createClass(ts, class)
	if obj.IsNULL() {
		return vm.NULL, errInternal
	}
	number := vm.PyLong_FromBig(new(big.Int).SetBytes(id[:]))
	if !forceSetattr(ts, obj, strInt.value(ts), number) || !forceSetattr(ts, obj, strIsSafe.value(ts), *unknown) {
		return vm.NULL, errInternal
	}
	return obj, nil
}

/* ----- the crate uuid */

// uuidBytes is Uuid.
type uuidBytes [16]byte

func (id *uuidBytes) version() int { return int(id[6] >> 4) }

// parseUuid is Uuid::parse_str. An error comes as a message.
func parseUuid(s string) (id uuidBytes, message string) {
	digits, hyphenated := s, true
	switch {
	case len(s) == 32:
		hyphenated = false
	case len(s) == 36:
	case len(s) == 38 && s[0] == '{' && s[37] == '}':
		digits = s[1:37]
	case len(s) == 45 && strings.HasPrefix(s, "urn:uuid:"):
		digits = s[9:]
	default:
		return id, uuidErrorMessage(s, false)
	}
	if hyphenated && (digits[8] != '-' || digits[13] != '-' || digits[18] != '-' || digits[23] != '-') {
		return id, uuidErrorMessage(digits, true)
	}
	pos := 0
	for i := range id {
		if hyphenated && (pos == 8 || pos == 13 || pos == 18 || pos == 23) {
			pos++
		}
		hi, ok1 := hexDigit(digits[pos])
		lo, ok2 := hexDigit(digits[pos+1])
		if !ok1 || !ok2 {
			return id, uuidErrorMessage(digits, hyphenated)
		}
		id[i] = hi<<4 | lo
		pos += 2
	}
	return id, ""
}

// uuidErrorMessage is InvalidUuid::into_err and the Display of its result.
func uuidErrorMessage(s string, hyphenated bool) string {
	if len(s) == 0 || len(s) > 45 {
		return fmt.Sprintf("invalid length: found %d", len(s))
	}
	start, end := 0, len(s)
	simple := !hyphenated
	if simple {
		if len(s) > 1 && s[0] == '{' && s[len(s)-1] == '}' {
			start, end, simple = 1, end-1, false
		} else if strings.HasPrefix(s, "urn:uuid:") {
			start, simple = 9, false
		}
	}
	hyphens := 0
	var bounds [4]int
	for i, c := range s[start:end] {
		// The crate looks at the low byte of the character only: U+0141 counts
		// as an A here, and U+012D as a hyphen.
		if byte(c) == '-' {
			simple = false
			if hyphens < 4 {
				bounds[hyphens] = i
			}
			hyphens++
			continue
		}
		if _, ok := hexDigit(byte(c)); ok {
			continue
		}
		return fmt.Sprintf("invalid character: found `%c` at %d", c, i+start)
	}
	if simple {
		return fmt.Sprintf("invalid length: found %d", len(s))
	}
	if hyphens != 4 {
		return fmt.Sprintf("invalid group count: expected 5, found %d", hyphens+1)
	}
	blockStarts := [...]int{0, 9, 14, 19, 24}
	for i, b := range bounds {
		if b != blockStarts[i+1]-1 {
			return fmt.Sprintf("invalid group length in group %d: expected %d, found %d", i, [...]int{8, 4, 4, 4}[i], b-blockStarts[i])
		}
	}
	return fmt.Sprintf("invalid group length in group 4: expected 12, found %d", len(s)-blockStarts[4])
}
