// Stand-ins for functions of the input, until they are translated.

package pydantic

import (
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

func (in input) validateInt(ts *TS, strict bool) (eitherInt, exactness, *valError) {
	switch {
	case in.kind == inputPython && vm.PyLong_Check(in.py) && !vm.PyBool_Check(in.py):
		return eitherInt{py: in.py}, exactnessExact, nil
	case in.kind == inputJSON && in.js.Kind() == jiter.Int:
		return eitherInt{i: in.js.Int()}, exactnessExact, nil
	}
	return eitherInt{}, noExactness, newValError(errIntType(), in)
}

func (in input) exactInt(ts *TS) (eitherInt, *valError) {
	e, _, err := in.validateInt(ts, true)
	return e, err
}

func (in input) validateFloat(ts *TS, strict bool) (eitherFloat, exactness, *valError) {
	switch {
	case in.kind == inputPython && vm.PyFloat_Check(in.py):
		return eitherFloat{f: vm.PyFloat_AS_DOUBLE(in.py)}, exactnessExact, nil
	case in.kind == inputJSON && in.js.Kind() == jiter.Float:
		return eitherFloat{f: in.js.Float()}, exactnessExact, nil
	}
	return eitherFloat{}, noExactness, newValError(errFloatType(), in)
}

func (in input) validateStr(ts *TS, strict, coerceNumbersToStr bool) (eitherStr, exactness, *valError) {
	switch {
	case in.kind != inputJSON && vm.PyUnicode_Check(in.py):
		return eitherStr{py: in.py}, exactnessStrict, nil
	case in.kind == inputJSON && in.js.Kind() == jiter.Str:
		return eitherStr{s: in.js.Str()}, exactnessStrict, nil
	case in.kind == inputPython && !strict:
		var b []byte
		switch {
		case vm.PyBytes_Check(in.py):
			b = []byte(vm.PyBytes_AS_STRING(in.py))
		case vm.PyByteArray_Check(in.py):
			b = vm.PyByteArray_AS_STRING(in.py)
		default:
			return eitherStr{}, noExactness, newValError(errStringType(), in)
		}
		if !utf8.Valid(b) {
			return eitherStr{}, noExactness, newValError(errStringUnicode(), in)
		}
		return eitherStr{s: string(b)}, exactnessLax, nil
	}
	return eitherStr{}, noExactness, newValError(errStringType(), in)
}

func (in input) exactStr(ts *TS) (eitherStr, *valError) {
	if in.kind == inputPython && vm.PyUnicode_CheckExact(in.py) {
		return eitherStr{py: in.py}, nil
	}
	return eitherStr{}, newValError(errIntType(), in)
}
