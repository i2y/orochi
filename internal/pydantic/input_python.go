// Translates the conversions of single values in src/input/input_python.rs:
// how a Python object becomes a str, an int or a float.

package pydantic

import (
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
)

// maybeAsEnum is maybe_as_enum: the value of a member of an enum, or NULL for
// another object. It returns false with an exception set on failure.
func maybeAsEnum(ts *TS, v Value) (Value, bool) {
	state := stateOf(ts)
	if state.enumMeta.IsNULL() {
		state.enumMeta = vm.PyImport_ImportModuleAttrString(ts, "enum", "EnumMeta")
		if state.enumMeta.IsNULL() {
			return vm.NULL, false
		}
	}
	if !vm.Is(vm.TypeValue(vm.Py_TYPE(vm.TypeValue(vm.Py_TYPE(v)))), state.enumMeta) {
		return vm.NULL, true
	}
	value := vm.PyObject_GetAttr(ts, v, strValue.value(ts))
	if value.IsNULL() {
		vm.X_PyErr_Clear(ts)
	}
	return value, true
}

/* ----- str */

// strPython is validate_str.
func (in input) strPython(ts *TS, strict, coerceNumbersToStr bool) (eitherStr, exactness, *valError) {
	v := in.py
	if vm.PyUnicode_CheckExact(v) {
		return eitherStr{py: v}, exactnessExact, nil
	}
	if vm.PyUnicode_Check(v) {
		// A Go string, so that the result is an exact str, whether or not
		// strConstrainedValidator changes the text.
		s, err := strText(ts, v)
		return eitherStr{s: s}, exactnessStrict, err
	}
	if !strict {
		switch {
		case vm.PyBytes_Check(v):
			s := vm.PyBytes_AS_STRING(v)
			if !utf8.ValidString(s) {
				return eitherStr{}, 0, newValError(errStringUnicode(), in)
			}
			return eitherStr{s: s}, exactnessLax, nil
		case vm.PyByteArray_Check(v):
			s := bytearrayToStr(ts, v)
			if s.IsNULL() {
				vm.X_PyErr_Clear(ts)
				return eitherStr{}, 0, newValError(errStringUnicode(), in)
			}
			return eitherStr{py: s}, exactnessLax, nil
		}
		if coerceNumbersToStr && !vm.PyBool_Check(v) {
			// Only int, float and Decimal.
			number, ok := isNumber(ts, v)
			if !ok {
				return eitherStr{}, 0, errInternal
			}
			if number {
				return strOf(ts, v)
			}
		}
		member, ok := maybeAsEnum(ts, v)
		if !ok {
			return eitherStr{}, 0, errInternal
		}
		if !member.IsNULL() {
			return strOf(ts, member)
		}
	}
	return eitherStr{}, 0, newValError(errStringType(), in)
}

// strOf is Ok(v.str()?.into()) of a lax conversion.
func strOf(ts *TS, v Value) (eitherStr, exactness, *valError) {
	s := vm.PyObject_Str(ts, v)
	if s.IsNULL() {
		return eitherStr{}, 0, errInternal
	}
	return eitherStr{py: s}, exactnessLax, nil
}

// isNumber reports whether v is an int, a float or a Decimal; ok is false with
// an exception set when Decimal cannot be imported.
func isNumber(ts *TS, v Value) (number, ok bool) {
	decimal, ok := getDecimalType(ts)
	if !ok {
		return false, false
	}
	if vm.PyLong_Check(v) || vm.PyFloat_Check(v) {
		return true, true
	}
	r := vm.PyObject_IsInstance(ts, v, vm.TypeValue(decimal))
	if r < 0 {
		vm.X_PyErr_Clear(ts)
	}
	return r > 0, true
}

// bytearrayToStr is bytearray_to_str: v.decode("utf-8"), or NULL with an
// exception set.
func bytearrayToStr(ts *TS, v Value) Value {
	s := vm.PyObject_CallMethodOneArg(ts, v, strDecode.value(ts), strUtf8.value(ts))
	if !s.IsNULL() && !vm.PyUnicode_Check(s) {
		notInstance(ts, s, "str")
		return vm.NULL
	}
	return s
}

// exactStrPython is exact_str.
//
// orochi: int_type is what the crate gives here, although it is about a str.
func (in input) exactStrPython() (eitherStr, *valError) {
	if vm.PyUnicode_CheckExact(in.py) {
		return eitherStr{py: in.py}, nil
	}
	return eitherStr{}, newValError(errIntType(), in)
}

/* ----- int */

// intPython is validate_int.
func (in input) intPython(ts *TS, strict bool) (eitherInt, exactness, *valError) {
	v := in.py
	if vm.PyLong_CheckExact(v) {
		return eitherInt{py: v}, exactnessExact, nil
	}
	if vm.PyLong_Check(v) {
		// bool is a subclass of int.
		e := exactnessStrict
		if vm.PyBool_Check(v) {
			if strict {
				return eitherInt{}, 0, newValError(errIntType(), in)
			}
			e = exactnessLax
		}
		return upcastInt(v), e, nil
	}
	if !strict {
		s, ok, err := maybeAsString(ts, v, errIntParsing)
		if err != nil {
			return eitherInt{}, 0, err
		}
		if ok {
			return in.strAsInt(s, exactnessLax)
		}
		return in.otherAsInt(ts)
	}
	return eitherInt{}, 0, newValError(errIntType(), in)
}

// otherAsInt is the part of validate_int for a lax input that is no int, str
// or bytes.
func (in input) otherAsInt(ts *TS) (eitherInt, exactness, *valError) {
	v := in.py
	if !vm.PyFloat_CheckExact(v) {
		if d, _, err := in.validateDecimal(ts, true); err == nil {
			i, err := in.decimalAsInt(ts, d)
			return i, exactnessLax, err
		} else if err == errInternal {
			vm.X_PyErr_Clear(ts)
		}
		if f, _, err := in.validateFraction(ts, true); err == nil {
			i, err := in.fractionAsInt(ts, f)
			return i, exactnessLax, err
		} else if err == errInternal {
			vm.X_PyErr_Clear(ts)
		}
	}
	if f, ok := tryF64(ts, v); ok {
		i, err := in.floatAsInt(f)
		return eitherInt{i: i}, exactnessLax, err
	}
	member, ok := maybeAsEnum(ts, v)
	if !ok {
		return eitherInt{}, 0, errInternal
	}
	if !member.IsNULL() {
		// As in the crate, whatever object the value of the member is.
		return eitherInt{py: member}, exactnessLax, nil
	}
	return eitherInt{}, 0, newValError(errIntType(), in)
}

// upcastInt is EitherInt::upcast: the value of an int of a subclass, so that
// the result is an exact int.
func upcastInt(v Value) eitherInt {
	i, overflow := vm.PyLong_AsLongAndOverflow(v)
	if overflow != 0 {
		big, _ := vm.PyLong_AsBigCopy(v)
		return eitherInt{big: big}
	}
	return eitherInt{i: i}
}

// exactIntPython is exact_int.
func (in input) exactIntPython() (eitherInt, *valError) {
	if vm.PyLong_CheckExact(in.py) {
		return eitherInt{py: in.py}, nil
	}
	return eitherInt{}, newValError(errIntType(), in)
}

/* ----- float */

// floatPython is validate_float.
func (in input) floatPython(ts *TS, strict bool) (eitherFloat, exactness, *valError) {
	v := in.py
	if vm.PyFloat_CheckExact(v) {
		return eitherFloat{f: vm.PyFloat_AS_DOUBLE(v), py: v}, exactnessExact, nil
	}
	if !strict {
		s, ok, err := maybeAsString(ts, v, errFloatParsing)
		if err != nil {
			return eitherFloat{}, 0, err
		}
		if ok {
			return in.strAsFloat(s, exactnessLax)
		}
	}
	if f, ok := tryF64(ts, v); ok {
		e := exactnessStrict
		if vm.PyBool_Check(v) {
			if strict {
				return eitherFloat{}, 0, newValError(errFloatType(), in)
			}
			e = exactnessLax
		}
		return eitherFloat{f: f}, e, nil
	}
	return eitherFloat{}, 0, newValError(errFloatType(), in)
}

/* ----- bool */

// boolPython is validate_bool.
func (in input) boolPython(ts *TS, strict bool) (bool, exactness, *valError) {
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
