// Translates the serializers of pydantic-core for single values:
// src/serializers/type_serializers/simple.rs, float.rs, string.rs, bytes.rs,
// complex.rs, decimal.rs, fraction.rs, uuid.rs, url.rs, ellipsis.rs,
// missing_sentinel.rs and nullable.rs.

package pydantic

import (
	"encoding/hex"
	"math"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- conversions that the inference shares */

// exactInt is extract::<Int>: the value of v as an int that is no subclass's
// instance, by __index__ if need be; or NULL without an exception.
func exactInt(ts *TS, v Value) Value {
	if vm.PyLong_CheckExact(v) {
		return v
	}
	v = vm.PyNumber_Index(ts, v)
	if v.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return vm.NULL
	}
	if vm.PyLong_CheckExact(v) {
		return v
	}
	if n, overflow := vm.PyLong_AsLongAndOverflow(v); overflow == 0 {
		return vm.PyLong_FromLong(n)
	}
	b, _ := vm.PyLong_AsBigCopy(v)
	return vm.PyLong_FromBig(b)
}

// write is serialize_f64 of type_serializers/float.rs.
func (m infNanMode) write(w *jsonWriter, f float64) {
	switch {
	case !isInfNan(f) || m == infNanConstants:
		w.float(f)
	case m == infNanNull:
		w.null()
	case f != f:
		w.str("NaN")
	case f > 0:
		w.str("Infinity")
	default:
		w.str("-Infinity")
	}
}

// bytesLikeOf returns the content of v, bytes if ob is obBytes and else a
// bytearray.
func bytesLikeOf(ts *TS, ob obType, v Value) (string, bool) {
	if ob == obBytes {
		if !vm.PyBytes_Check(v) {
			notInstance(ts, v, "bytes")
			return "", false
		}
		return vm.PyBytes_AsString(ts, v)
	}
	if !vm.PyByteArray_Check(v) {
		notInstance(ts, v, "bytearray")
		return "", false
	}
	return string(vm.PyByteArray_AsString(v)), true
}

// boolJSONKey is bool_json_key.
func boolJSONKey(ts *TS, key Value) string {
	switch vm.PyObject_IsTrue(ts, key) {
	case -1:
		vm.X_PyErr_Clear(ts)
	case 1:
		return "true"
	}
	return "false"
}

// complexText is complex_to_str.
func complexText(ts *TS, v Value) (string, bool) {
	if !vm.PyComplex_Check(v) {
		notInstance(ts, v, "complex")
		return "", false
	}
	re, im := vm.PyComplex_RealAsDouble(ts, v), vm.PyComplex_ImagAsDouble(ts, v)
	s := rustFloatText(im) + "j"
	if re != 0 {
		sign := ""
		if im != im || !math.Signbit(im) {
			sign = "+"
		}
		s = rustFloatText(re) + sign + s
	}
	return s, true
}

// uuidText is uuid_to_string: the text of the attribute int, a u128.
func uuidText(ts *TS, v Value) (string, bool) {
	n := vm.PyObject_GetAttr(ts, v, strInt.value(ts))
	if n.IsNULL() {
		return "", false
	}
	if n = vm.PyNumber_Index(ts, n); n.IsNULL() {
		return "", false
	}
	b, _ := vm.PyLong_AsBigCopy(n)
	switch {
	case b.Sign() < 0:
		setError(ts, vm.PyExc_ValueError, "can't convert negative int to unsigned")
		return "", false
	case b.BitLen() > 128:
		setError(ts, vm.PyExc_OverflowError, "Python int larger than 128 bits")
		return "", false
	}
	var raw [16]byte
	b.FillBytes(raw[:])
	var text [36]byte
	hex.Encode(text[:8], raw[:4])
	hex.Encode(text[9:13], raw[4:6])
	hex.Encode(text[14:18], raw[6:8])
	hex.Encode(text[19:23], raw[8:10])
	hex.Encode(text[24:], raw[10:])
	text[8], text[13], text[18], text[23] = '-', '-', '-', '-'
	return string(text[:]), true
}

/* ----- none */

// noneSerializer is NoneSerializer.
type noneSerializer struct{ noLaxRetry }

func init() { registerSingleton("none", noneSerializer{}) }

func (s noneSerializer) toPython(ts *TS, value Value, st *serState) Value {
	if vm.Is(value, vm.Py_None) {
		return value
	}
	return st.fallbackPython(ts, "none", value)
}

func (s noneSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if vm.Is(key, vm.Py_None) {
		return "None", true
	}
	return st.fallbackKey(ts, "none", key)
}

func (s noneSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if vm.Is(value, vm.Py_None) {
		w.null()
		return true
	}
	return st.fallbackJSON(ts, "none", value, w)
}

func (s noneSerializer) getName() string { return "none" }

/* ----- int, bool and float */

// numberSerializer is IntSerializer, BoolSerializer and FloatSerializer.
type numberSerializer struct {
	ob     obType     // obInt, obBool or obFloat
	infNan infNanMode // of floats
}

func init() {
	registerSingleton("int", &numberSerializer{ob: obInt})
	registerSingleton("bool", &numberSerializer{ob: obBool})
	registerSerializer("float", func(ts *TS, _, config Value, _ *serDefinitionsBuilder) typeSerializer {
		m, ok := infNanModes.fromConfig(ts, config)
		if !ok {
			return nil
		}
		return &numberSerializer{ob: obFloat, infNan: infNanMode(m)}
	})
}

// extract is value.extract() of the Rust type into a Python object: NULL
// without an exception when it fails.
func (s *numberSerializer) extract(ts *TS, value Value) Value {
	switch s.ob {
	case obInt:
		return exactInt(ts, value)
	case obBool:
		b, ok := extractBool(ts, value)
		switch {
		case !ok:
			vm.X_PyErr_Clear(ts)
			return vm.NULL
		case b:
			return vm.Py_True
		}
		return vm.Py_False
	}
	f, ok := tryF64(ts, value)
	if !ok {
		return vm.NULL
	}
	return vm.PyFloat_FromDouble(f)
}

func (s *numberSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch st.extra.lookup.isType(ts, value, s.ob) {
	case isTypeExact:
		return value
	case isTypeSubclass:
		switch {
		case st.check == serCheckStrict:
			raiseUnexpectedValue(ts, &unexpectedValue{})
			return vm.NULL
		case st.extra.mode != serModeJSON:
			return inferToPython(ts, value, st)
		}
		if v := s.extract(ts, value); !v.IsNULL() {
			return v
		}
		return s.raiseExtract(ts, value)
	}
	return st.fallbackPython(ts, s.getName(), value)
}

// raiseExtract sets the exception of an extract that failed: that of a value
// which isinstance() takes for one of the type, but which has no such value.
func (s *numberSerializer) raiseExtract(ts *TS, value Value) Value {
	switch s.ob {
	case obInt:
		setError(ts, vm.PyExc_TypeError, "Expected int, got "+displayObject(ts, vm.TypeValue(vm.Py_TYPE(value))))
	case obBool:
		extractBool(ts, value)
	default:
		extractF64(ts, value)
	}
	if vm.PyErr_Occurred(ts) == nil {
		notInstance(ts, value, s.getName())
	}
	return vm.NULL
}

func (s *numberSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	switch {
	case st.extra.lookup.isType(ts, key, s.ob) == isTypeFalse:
		return st.fallbackKey(ts, s.getName(), key)
	case s.ob == obBool:
		return boolJSONKey(ts, key), true
	}
	return strLossy(ts, key)
}

func (s *numberSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	switch s.ob {
	case obInt:
		if n := exactInt(ts, value); !n.IsNULL() {
			w.pyInt(n)
			return true
		}
	case obFloat:
		if f, ok := tryF64(ts, value); ok {
			s.infNan.write(w, f)
			return true
		}
	default:
		if v := s.extract(ts, value); !v.IsNULL() {
			w.bool(vm.Is(v, vm.Py_True))
			return true
		}
	}
	return st.fallbackJSON(ts, s.getName(), value, w)
}

func (s *numberSerializer) getName() string { return s.ob.String() }

func (s *numberSerializer) retryWithLaxCheck() bool { return s.ob == obInt }

/* ----- str */

// strSerializer is StrSerializer.
type strSerializer struct{ noLaxRetry }

func init() { registerSingleton("str", strSerializer{}) }

func (s strSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch st.extra.lookup.isType(ts, value, obStr) {
	case isTypeFalse:
		return st.fallbackPython(ts, "str", value)
	case isTypeSubclass:
		if st.extra.mode == serModeJSON {
			return strOrNull(extractStr(ts, value))
		}
	}
	return value
}

func (s strSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if !vm.PyUnicode_Check(key) {
		return st.fallbackKey(ts, "str", key)
	}
	return toStringLossy(key), true
}

func (s strSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if !vm.PyUnicode_Check(value) {
		return st.fallbackJSON(ts, "str", value, w)
	}
	return w.pyStr(ts, value)
}

func (s strSerializer) getName() string { return "str" }

/* ----- bytes */

// bytesSerializer is BytesSerializer.
type bytesSerializer struct {
	noLaxRetry
	mode bytesMode
}

func init() {
	registerSerializer("bytes", func(ts *TS, _, config Value, _ *serDefinitionsBuilder) typeSerializer {
		m, ok := bytesModes.fromConfig(ts, config)
		if !ok {
			return nil
		}
		return &bytesSerializer{mode: bytesMode(m)}
	})
}

func (s *bytesSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch {
	case !vm.PyBytes_Check(value):
		return st.fallbackPython(ts, "bytes", value)
	case st.extra.mode != serModeJSON:
		return value
	}
	b, _ := vm.PyBytes_AsString(ts, value)
	return strOrNull(s.mode.text(ts, b))
}

func (s *bytesSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if !vm.PyBytes_Check(key) {
		return st.fallbackKey(ts, "bytes", key)
	}
	b, _ := vm.PyBytes_AsString(ts, key)
	return s.mode.text(ts, b)
}

func (s *bytesSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if !vm.PyBytes_Check(value) {
		return st.fallbackJSON(ts, "bytes", value, w)
	}
	b, _ := vm.PyBytes_AsString(ts, value)
	return s.mode.write(w, b)
}

func (s *bytesSerializer) getName() string { return "bytes" }

/* ----- complex */

// complexSerializer is ComplexSerializer.
type complexSerializer struct{ noLaxRetry }

func init() { registerSingleton("complex", complexSerializer{}) }

func (s complexSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch {
	case !vm.PyComplex_Check(value):
		return st.fallbackPython(ts, "complex", value)
	case st.extra.mode == serModeJSON:
		return strOrNull(complexText(ts, value))
	}
	return value
}

func (s complexSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return st.invalidAsJSONKey(ts, "complex", "complex", key)
}

func (s complexSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if !vm.PyComplex_Check(value) {
		return st.fallbackJSON(ts, "complex", value, w)
	}
	return w.strOK(complexText(ts, value))
}

func (s complexSerializer) getName() string { return "complex" }

/* ----- decimal, fraction and uuid */

// knownSerializer is DecimalSerializer, FractionSerializer and UuidSerializer:
// the inference for one type.
type knownSerializer struct {
	noLaxRetry
	ob obType
}

func init() {
	for _, ob := range [...]obType{obDecimal, obFraction, obUuid} {
		registerSingleton(ob.String(), &knownSerializer{ob: ob})
	}
}

func (s *knownSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch {
	case st.extra.lookup.isType(ts, value, s.ob) == isTypeFalse:
		return st.fallbackPython(ts, s.getName(), value)
	case s.ob != obUuid:
		return inferToPythonKnown(ts, s.ob, value, st)
	case st.extra.mode == serModeJSON:
		return strOrNull(uuidText(ts, value))
	}
	return value
}

func (s *knownSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if st.extra.lookup.isType(ts, key, s.ob) == isTypeFalse {
		return st.fallbackKey(ts, s.getName(), key)
	}
	return inferJSONKeyKnown(ts, s.ob, key, st)
}

func (s *knownSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	switch {
	case st.extra.lookup.isType(ts, value, s.ob) == isTypeFalse:
		return st.fallbackJSON(ts, s.getName(), value, w)
	case s.ob == obUuid:
		return w.strOK(uuidText(ts, value))
	}
	return inferSerializeKnown(ts, s.ob, value, w, st)
}

func (s *knownSerializer) getName() string { return s.ob.String() }

/* ----- url */

// urlSerializer is UrlSerializer and MultiHostUrlSerializer.
type urlSerializer struct {
	noLaxRetry
	class classID
	name  string
}

func init() {
	for _, s := range [...]*urlSerializer{
		{class: classUrl, name: "url"}, {class: classMultiHostUrl, name: "multi-host-url"},
	} {
		registerSingleton(s.name, s)
	}
}

// text is the __str__ of the class itself, not that of a subclass.
func (s *urlSerializer) text(ts *TS, v Value) Value { return class(ts, s.class).TpStr(ts, v) }

func (s *urlSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch {
	case !isInstanceOf(ts, value, s.class):
		return st.fallbackPython(ts, s.name, value)
	case st.extra.mode == serModeJSON:
		return s.text(ts, value)
	}
	return value
}

func (s *urlSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if !isInstanceOf(ts, key, s.class) {
		return st.fallbackKey(ts, s.name, key)
	}
	text := s.text(ts, key)
	if text.IsNULL() {
		return "", false
	}
	return extractStr(ts, text)
}

func (s *urlSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if !isInstanceOf(ts, value, s.class) {
		return st.fallbackJSON(ts, s.name, value, w)
	}
	text := s.text(ts, value)
	return !text.IsNULL() && w.pyStr(ts, text)
}

func (s *urlSerializer) getName() string { return s.name }

/* ----- ellipsis and missing-sentinel */

// ellipsisSerializer is EllipsisSerializer.
type ellipsisSerializer struct{ noLaxRetry }

func init() { registerSingleton("ellipsis", ellipsisSerializer{}) }

func (s ellipsisSerializer) toPython(ts *TS, value Value, _ *serState) Value {
	if !vm.Is(value, vm.Py_Ellipsis) {
		raiseUnexpectedText(ts, "Expected 'Ellipsis' object")
		return vm.NULL
	}
	return value
}

func (s ellipsisSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return st.invalidAsJSONKey(ts, "ellipsis", "ellipsis", key)
}

func (s ellipsisSerializer) serJSON(_ *TS, _ Value, w *jsonWriter, _ *serState) bool {
	return w.fail("'Ellipsis' can't be serialized to JSON")
}

func (s ellipsisSerializer) getName() string { return "ellipsis" }

// missingSentinelSerializer is MissingSentinelSerializer. Without an inner
// serializer it takes only MISSING.
type missingSentinelSerializer struct{ inner typeSerializer }

func init() {
	registerSerializer("missing-sentinel", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		sub, ok := schemaDict(ts, schema, strSchema)
		if !ok {
			return nil
		}
		s := &missingSentinelSerializer{}
		if !sub.IsNULL() {
			if s.inner = buildSerializer(ts, sub, config, defs); s.inner == nil {
				return nil
			}
		}
		return s
	})
}

func (s *missingSentinelSerializer) toPython(ts *TS, value Value, st *serState) Value {
	missing, ok := missingSentinel(ts)
	switch {
	case !ok:
		return vm.NULL
	case vm.Is(value, missing):
		return value
	case s.inner != nil:
		return serToPython(ts, s.inner, value, st)
	}
	raiseUnexpectedText(ts, "Expected 'MISSING' sentinel")
	return vm.NULL
}

func (s *missingSentinelSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	missing, ok := missingSentinel(ts)
	switch {
	case !ok:
		return "", false
	case s.inner != nil && !vm.Is(key, missing):
		return serJSONKey(ts, s.inner, key, st)
	}
	return st.invalidAsJSONKey(ts, "missing-sentinel", "missing-sentinel", key)
}

func (s *missingSentinelSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	missing, ok := missingSentinel(ts)
	switch {
	case !ok:
		return false
	case s.inner != nil && !vm.Is(value, missing):
		return serToJSON(ts, s.inner, value, w, st)
	}
	return w.fail("'MISSING' can't be serialized to JSON")
}

func (s *missingSentinelSerializer) getName() string { return "missing-sentinel" }

func (s *missingSentinelSerializer) retryWithLaxCheck() bool {
	return s.inner != nil && s.inner.retryWithLaxCheck()
}

/* ----- nullable */

// nullableSerializer is NullableSerializer.
type nullableSerializer struct{ inner typeSerializer }

func init() {
	registerSerializer("nullable", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		inner := buildSubSerializer(ts, schema, config, strSchema, defs)
		if inner == nil {
			return nil
		}
		return &nullableSerializer{inner}
	})
}

func (s *nullableSerializer) toPython(ts *TS, value Value, st *serState) Value {
	if vm.Is(value, vm.Py_None) {
		return value
	}
	return serToPython(ts, s.inner, value, st)
}

func (s *nullableSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if vm.Is(key, vm.Py_None) {
		return "None", true
	}
	return serJSONKey(ts, s.inner, key, st)
}

func (s *nullableSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if vm.Is(value, vm.Py_None) {
		w.null()
		return true
	}
	return serToJSON(ts, s.inner, value, w, st)
}

func (s *nullableSerializer) getName() string         { return "nullable" }
func (s *nullableSerializer) retryWithLaxCheck() bool { return s.inner.retryWithLaxCheck() }
