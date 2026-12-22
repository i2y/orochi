// Stand-ins for functions of the input, until they are translated.

package pydantic

import (
	"math/big"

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

func (in input) asPython() (Value, bool) { return in.py, in.kind == inputPython }

func (in input) toObject(ts *TS) Value {
	if in.kind == inputJSON {
		return stubJSON(ts, in.js)
	}
	return in.py
}

func stubJSON(ts *TS, v *jiter.Value) Value {
	switch v.Kind() {
	case jiter.Bool:
		if v.Bool() {
			return vm.Py_True
		}
		return vm.Py_False
	case jiter.Int:
		return vm.PyLong_FromLong(v.Int())
	case jiter.BigInt:
		return vm.PyLong_FromBig(v.BigInt())
	case jiter.Float:
		return vm.PyFloat_FromDouble(v.Float())
	case jiter.Str:
		return vm.PyUnicode_FromString(v.Str())
	}
	return vm.Py_None
}

func (in input) validateBool(ts *TS, strict bool) (bool, exactness, *valError) {
	switch {
	case in.kind == inputPython && vm.PyBool_Check(in.py):
		return vm.Is(in.py, vm.Py_True), exactnessExact, nil
	case in.kind == inputJSON && in.js.Kind() == jiter.Bool:
		return in.js.Bool(), exactnessExact, nil
	}
	return false, noExactness, newValError(errBoolType(), in)
}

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
	}
	return eitherStr{}, noExactness, newValError(errStringType(), in)
}

func (in input) exactStr(ts *TS) (eitherStr, *valError) {
	if in.kind == inputPython && vm.PyUnicode_CheckExact(in.py) {
		return eitherStr{py: in.py}, nil
	}
	return eitherStr{}, newValError(errIntType(), in)
}

func isStrict(ts *TS, schema, config Value) (strict, ok bool) {
	v, ok := schemaOrConfig(ts, schema, config, strStrict, strStrict)
	if !ok || v.IsNULL() {
		return false, ok
	}
	return extractBool(ts, v)
}
