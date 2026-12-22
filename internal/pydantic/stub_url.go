package pydantic

import (
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
)

// Stand-ins for the parts of input.go and tools.go that the URL validators
// use, until those are there.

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
		return "", newValError(errStringUnicode(), pythonInput(e.py))
	}
	return s, nil
}

func (in input) validateStr(ts *TS, strict, coerceNumbersToStr bool) (eitherStr, exactness, *valError) {
	if vm.PyUnicode_Check(in.py) {
		return eitherStr{py: in.py}, exactnessExact, nil
	}
	if !strict {
		var b []byte
		switch {
		case vm.PyBytes_Check(in.py):
			b = []byte(vm.PyBytes_AS_STRING(in.py))
		case vm.PyByteArray_Check(in.py):
			b = vm.PyByteArray_AS_STRING(in.py)
		default:
			return eitherStr{}, 0, newValError(errStringType(), in)
		}
		if !utf8.Valid(b) {
			return eitherStr{}, 0, newValError(errStringUnicode(), in)
		}
		return eitherStr{s: string(b)}, exactnessLax, nil
	}
	return eitherStr{}, 0, newValError(errStringType(), in)
}

func schemaBool(ts *TS, d Value, key internedString) (optBool, bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return unset, ok
	}
	b, ok := extractBool(ts, v)
	return someBool(b), ok
}

func schemaStr(ts *TS, d Value, key internedString) (s string, found, ok bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return "", false, ok
	}
	s, ok = extractStr(ts, v)
	return s, true, ok
}

func schemaUsize(ts *TS, d Value, key internedString) (int, bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return -1, ok
	}
	return extractUsize(ts, v)
}

func schemaList(ts *TS, d Value, key internedString) (Value, bool) {
	v, ok := schemaGet(ts, d, key)
	if ok && !v.IsNULL() && !vm.PyList_Check(v) {
		notInstance(ts, v, "list")
		return vm.NULL, false
	}
	return v, ok
}

func schemaOrConfigBool(ts *TS, schema, config Value, schemaKey, configKey internedString) (optBool, bool) {
	b, ok := schemaBool(ts, schema, schemaKey)
	if !ok || b != unset {
		return b, ok
	}
	return schemaBool(ts, config, configKey)
}

func isStrict(ts *TS, schema, config Value) (bool, bool) {
	b, ok := schemaOrConfigBool(ts, schema, config, strStrict, strStrict)
	return b.or(false), ok
}
