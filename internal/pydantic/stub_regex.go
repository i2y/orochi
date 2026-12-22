// Stand-ins for functions of the input, until they are translated.

package pydantic

import (
	"math/big"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

type eitherStr struct {
	py Value
	s  string
}

func (e eitherStr) text(ts *TS) (string, *valError) {
	if e.py.IsNULL() {
		return e.s, nil
	}
	s, ok := strUTF8(ts, e.py)
	if !ok {
		vm.PyErr_Clear(ts)
		return "", newValErrorValue(errStringUnicode(), inputValue{py: e.py})
	}
	return s, nil
}

type eitherInt struct {
	py  Value
	i   int64
	big *big.Int
}

func (e eitherInt) intoI64(ts *TS) (int64, *valError) {
	if e.py.IsNULL() && e.big == nil {
		return e.i, nil
	}
	v := e.py
	if v.IsNULL() {
		v = vm.PyLong_FromBig(e.big)
	}
	n, ok := tryI64(ts, v)
	if !ok {
		return 0, newValErrorValue(errIntParsingSize(), inputValue{py: v})
	}
	return n, nil
}

type eitherFloat struct{ f float64 }

func (e eitherFloat) asF64() float64 { return e.f }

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
		return eitherFloat{vm.PyFloat_AS_DOUBLE(in.py)}, exactnessExact, nil
	case in.kind == inputJSON && in.js.Kind() == jiter.Float:
		return eitherFloat{in.js.Float()}, exactnessExact, nil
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
