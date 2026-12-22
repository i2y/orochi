// Translates src/input/input_abstract.rs, and the methods for single values of
// its implementations in src/input/input_python.rs, src/input/input_json.rs
// and src/input/input_string.rs.

package pydantic

import (
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

// inputKind is InputType, and says which of the crate's implementations of the
// trait Input an input is.
type inputKind uint8

const (
	inputPython  inputKind = iota // a Python object (input_python.rs)
	inputJSON                     // a JSON value (input_json.rs)
	inputStrings                  // a StringMapping: a str or a dict of them (input_string.rs)
	inputJSONKey                  // a key of a JSON object (impl Input for str); no InputType
)

// input is what a validator validates. It is passed by value, so that no item
// of a list or a dict needs an allocation of its own.
type input struct {
	kind inputKind
	py   Value // the object, when kind is inputPython or inputStrings
	// js is the value when kind is inputJSON. When kind is inputJSONKey it is
	// a Str that the loop over the object uses again for the next key: nothing
	// keeps it.
	js *jiter.Value
}

func pythonInput(v Value) input         { return input{kind: inputPython, py: v} }
func jsonInput(v *jiter.Value) input    { return input{kind: inputJSON, js: v} }
func jsonKeyInput(v *jiter.Value) input { return input{kind: inputJSONKey, js: v} }
func stringsInput(v Value) input        { return input{kind: inputStrings, py: v} }

// asErrorValue is as_error_value.
func (in input) asErrorValue() inputValue {
	if in.kind == inputJSONKey {
		key := *in.js
		return inputValue{js: &key}
	}
	return inputValue{py: in.py, js: in.js}
}

// toObject is to_object: the input as a Python object, or NULL with an
// exception set.
func (in input) toObject(ts *TS) Value {
	if in.js != nil {
		return jsonToPython(ts, in.js)
	}
	return in.py
}

// isNone is is_none.
func (in input) isNone() bool {
	switch in.kind {
	case inputPython:
		return vm.Is(in.py, vm.Py_None)
	case inputJSON:
		return in.js.Kind() == jiter.Null
	}
	return false
}

// asPython is as_python: false when the input is not a Python object. A
// StringMapping is not one.
func (in input) asPython() (Value, bool) { return in.py, in.kind == inputPython }

// identity is identity: the object that can hold itself, for the recursion
// guard. JSON values and strs have none, as they cannot be cyclic.
func (in input) identity() (Value, bool) {
	switch in.kind {
	case inputPython:
		return in.py, true
	case inputStrings:
		return in.py, vm.PyDict_Check(in.py)
	}
	return vm.NULL, false
}

/* ----- the texts of an input */

// strText is py_string_str: the UTF-8 of the str v, or string_unicode.
func strText(ts *TS, v Value) (string, *valError) {
	s, ok := strUTF8(ts, v)
	if !ok {
		vm.PyErr_Clear(ts)
		return "", newValErrorValue(errStringUnicode(), inputValue{py: v})
	}
	return s, nil
}

// maybeAsString is maybe_as_string: the text of a str or of bytes, and false
// for other objects. Bytes that are not UTF-8 give the error unicodeError.
func maybeAsString(ts *TS, v Value, unicodeError func() errorType) (string, bool, *valError) {
	if vm.PyUnicode_Check(v) {
		s, err := strText(ts, v)
		return s, true, err
	}
	if vm.PyBytes_Check(v) {
		s := vm.PyBytes_AS_STRING(v)
		if !utf8.ValidString(s) {
			return "", true, newValErrorValue(unicodeError(), inputValue{py: v})
		}
		return s, true, nil
	}
	return "", false, nil
}

/* ----- bool */

// validateBool is validate_bool.
func (in input) validateBool(ts *TS, strict bool) (bool, exactness, *valError) {
	switch in.kind {
	case inputPython:
		return in.pythonBool(ts, strict)
	case inputJSON:
		switch in.js.Kind() {
		case jiter.Bool:
			return in.js.Bool(), exactnessExact, nil
		case jiter.Str:
			if !strict {
				return in.strAsBool(in.js.Str(), exactnessLax)
			}
		case jiter.Int:
			if !strict {
				return in.intAsBool(in.js.Int())
			}
		case jiter.Float:
			if !strict {
				if i, err := in.floatAsInt(in.js.Float()); err == nil {
					return in.intAsBool(i)
				}
			}
		}
	case inputJSONKey:
		return in.strAsBool(in.js.Str(), exactnessLax)
	case inputStrings:
		if vm.PyUnicode_Check(in.py) {
			s, err := strText(ts, in.py)
			if err != nil {
				return false, 0, err
			}
			return in.strAsBool(s, exactnessStrict)
		}
	}
	return false, 0, newValError(errBoolType(), in)
}

func (in input) pythonBool(ts *TS, strict bool) (bool, exactness, *valError) {
	if vm.PyBool_Check(in.py) {
		return vm.Is(in.py, vm.Py_True), exactnessExact, nil
	}
	if !strict {
		s, ok, err := maybeAsString(ts, in.py, errBoolParsing)
		if err != nil {
			return false, 0, err
		}
		if ok {
			return in.strAsBool(s, exactnessLax)
		}
		if i, ok := tryI64(ts, in.py); ok {
			return in.intAsBool(i)
		}
		if f, ok := tryF64(ts, in.py); ok {
			if i, err := in.floatAsInt(f); err == nil {
				return in.intAsBool(i)
			}
		}
	}
	return false, 0, newValError(errBoolType(), in)
}

// tryF64 is extract::<f64> without the exception: the value of a float or of
// an object with __float__ or __index__.
func tryF64(ts *TS, v Value) (float64, bool) {
	if vm.PyFloat_CheckExact(v) {
		return vm.PyFloat_AS_DOUBLE(v), true
	}
	if t := vm.Py_TYPE(v); t.NbFloat == nil && t.NbIndex == nil && !vm.PyFloat_Check(v) {
		return 0, false
	}
	f := vm.PyFloat_AsDouble(ts, v)
	if f == -1 && vm.PyErr_Occurred(ts) != nil {
		vm.PyErr_Clear(ts)
		return 0, false
	}
	return f, true
}

/* ----- StringMapping */

// newStringsKey is StringMapping::new_key: the input for a key of a dict of
// strings, or string_type.
func newStringsKey(key Value) (input, *valError) {
	if !vm.PyUnicode_Check(key) {
		return input{}, newValErrorValue(errStringType(), inputValue{py: key})
	}
	return stringsInput(key), nil
}

// newStringsValue is StringMapping::new_value: the input for a str or a dict.
func newStringsValue(v Value) (input, *valError) {
	if !vm.PyUnicode_Check(v) && !vm.PyDict_Check(v) {
		return input{}, newValErrorValue(errStringType(), inputValue{py: v})
	}
	return stringsInput(v), nil
}
