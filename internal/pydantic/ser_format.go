// Translates pydantic-core's src/serializers/type_serializers/format.rs: the
// "serialization" schemas "format" and "to-string".

package pydantic

import "github.com/i2y/orochi/internal/vm"

// whenUsed is WhenUsed.
type whenUsed uint8

const (
	usedAlways whenUsed = iota
	usedUnlessNone
	usedJSON
	usedJSONUnlessNone
)

// whenUsedFrom is WhenUsed::new.
func whenUsedFrom(ts *TS, schema Value, def whenUsed) (whenUsed, bool) {
	s, found, ok := schemaStr(ts, schema, strWhenUsed)
	if !ok || !found {
		return def, ok
	}
	switch s {
	case "always":
		return usedAlways, true
	case "unless-none":
		return usedUnlessNone, true
	case "json":
		return usedJSON, true
	case "json-unless-none":
		return usedJSONUnlessNone, true
	}
	return def, raiseSchemaError(ts, "Invalid value for `when_used`: %s", rustDebugString(s))
}

// shouldUse is should_use, and should_use_json when json is set.
func (u whenUsed) shouldUse(value Value, json bool) bool {
	switch u {
	case usedUnlessNone:
		return !vm.Is(value, vm.Py_None)
	case usedJSON:
		return json
	case usedJSONUnlessNone:
		return json && !vm.Is(value, vm.Py_None)
	}
	return true
}

func init() {
	registerSerializer("format", buildFormatSerializer)
	registerSerializer("to-string", buildToStringSerializer)
}

// formatSerializer is FormatSerializer, and ToStringSerializer when
// formattingString is NULL.
type formatSerializer struct {
	noLaxRetry
	format           Value // the builtin
	formattingString Value
	whenUsed         whenUsed
}

func buildFormatSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	s := &formatSerializer{}
	var ok bool
	if s.formattingString, ok = schemaReq(ts, schema, strFormattingString); !ok {
		return nil
	}
	if !vm.PyUnicode_Check(s.formattingString) {
		notInstance(ts, s.formattingString, "str")
		return nil
	}
	if vm.PyUnicode_GET_LENGTH(vm.ObjectOf[vm.StrObject](s.formattingString)) == 0 {
		return buildToStringSerializer(ts, schema, config, defs)
	}
	if s.format = vm.PyImport_ImportModuleAttrString(ts, "builtins", "format"); s.format.IsNULL() {
		return nil
	}
	if s.whenUsed, ok = whenUsedFrom(ts, schema, usedJSONUnlessNone); !ok {
		return nil
	}
	return s
}

func buildToStringSerializer(ts *TS, schema, _ Value, _ *serDefinitionsBuilder) typeSerializer {
	used, ok := whenUsedFrom(ts, schema, usedJSONUnlessNone)
	if !ok {
		return nil
	}
	return &formatSerializer{whenUsed: used}
}

// call formats value. When that fails it returns NULL and the message.
func (s *formatSerializer) call(ts *TS, value Value) (Value, string) {
	v := vm.PyObject_Vectorcall(ts, s.format, []Value{value, s.formattingString}, nil)
	if !v.IsNULL() {
		return v, ""
	}
	err := takeErrorText(ts)
	repr := "???"
	if r := vm.PyObject_Repr(ts, s.formattingString); !r.IsNULL() {
		repr = displayObject(ts, r)
	} else {
		vm.X_PyErr_Clear(ts)
	}
	return vm.NULL, "Error calling `format(value, " + repr + ")`: " + err
}

func (s *formatSerializer) toPython(ts *TS, value Value, st *serState) Value {
	if !s.whenUsed.shouldUse(value, st.extra.mode == serModeJSON) {
		return value
	}
	if s.formattingString.IsNULL() {
		return serViaStr(ts, value, nil)
	}
	v, err := s.call(ts, value)
	if v.IsNULL() {
		raiseSerializationError(ts, err)
	}
	return v
}

func (s *formatSerializer) jsonKey(ts *TS, key Value, _ *serState) (string, bool) {
	if !s.whenUsed.shouldUse(key, true) {
		return "None", true // none_json_key
	}
	if s.formattingString.IsNULL() {
		v := vm.PyObject_Str(ts, key)
		if v.IsNULL() {
			return "", false
		}
		return toStringLossy(v), true
	}
	v, err := s.call(ts, key)
	if v.IsNULL() {
		return "", raiseSerializationError(ts, err)
	}
	return extractStr(ts, v)
}

func (s *formatSerializer) serJSON(ts *TS, value Value, w *jsonWriter, _ *serState) bool {
	if !s.whenUsed.shouldUse(value, true) {
		w.null()
		return true
	}
	if s.formattingString.IsNULL() {
		return !serViaStr(ts, value, w).IsNULL()
	}
	v, err := s.call(ts, value)
	if v.IsNULL() {
		return w.fail(err)
	}
	return w.strOK(extractStr(ts, v))
}

func (s *formatSerializer) getName() string {
	if s.formattingString.IsNULL() {
		return "to-string"
	}
	return "format"
}
