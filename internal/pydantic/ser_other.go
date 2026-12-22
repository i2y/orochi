// Translates serializers of pydantic-core that hold others or stand for them:
// src/serializers/type_serializers/literal.rs, enum_.rs, with_default.rs,
// json.rs, json_or_python.rs, definitions.rs and other.rs.

package pydantic

import (
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- literal.rs */

// literalSerializer is LiteralSerializer.
type literalSerializer struct {
	noLaxRetry
	expectedInt map[int64]struct{}
	expectedStr map[string]struct{}
	expectedPy  Value // a list, or NULL when there are no other values
	name        string
}

func init() { registerSerializer("literal", buildLiteralSerializer) }

func buildLiteralSerializer(ts *TS, schema, _ Value, _ *serDefinitionsBuilder) typeSerializer {
	v, ok := schemaReqList(ts, schema, strExpected)
	if !ok {
		return nil
	}
	expected := vm.ObjectOf[vm.ListObject](v)
	if len(expected.ObItem) == 0 {
		raiseSchemaError(ts, "`expected` should have length > 0")
		return nil
	}
	s := &literalSerializer{expectedInt: map[int64]struct{}{}, expectedStr: map[string]struct{}{}}
	others := vm.ValueOf(vm.PyList_New(0))
	var reprs []string
	for i := 0; i < len(expected.ObItem); i++ {
		item := expected.ObItem[i]
		repr := vm.PyObject_Repr(ts, item)
		if repr.IsNULL() {
			return nil
		}
		text, ok := strUTF8(ts, repr)
		if !ok {
			return nil
		}
		reprs = append(reprs, text)
		if !vm.PyBool_Check(item) {
			if n, ok := tryI64(ts, item); ok {
				s.expectedInt[n] = struct{}{}
				continue
			}
			if vm.PyUnicode_Check(item) {
				text, ok := strUTF8(ts, item)
				if !ok {
					return nil
				}
				s.expectedStr[text] = struct{}{}
				continue
			}
		}
		if vm.PyList_Append(ts, others, item) < 0 {
			return nil
		}
		s.expectedPy = others
	}
	s.name = "literal[" + strings.Join(reprs, ",") + "]"
	return s
}

// literalMatch is OutputValue.
type literalMatch uint8

const (
	literalError literalMatch = iota // an exception is set
	literalInt
	literalStr
	literalOther
	literalFallback
)

func (s *literalSerializer) check(ts *TS, value Value, st *serState) (match literalMatch, n int64, text string) {
	if st.check == serCheckNone {
		return literalOther, 0, ""
	}
	if len(s.expectedInt) != 0 && !vm.PyBool_Check(value) {
		if n, ok := tryI64(ts, value); ok {
			if _, found := s.expectedInt[n]; found {
				return literalInt, n, ""
			}
		}
	}
	if len(s.expectedStr) != 0 && vm.PyUnicode_Check(value) {
		text, ok := strUTF8(ts, value)
		if !ok {
			return literalError, 0, ""
		}
		if _, found := s.expectedStr[text]; found {
			return literalStr, 0, text
		}
	}
	if !s.expectedPy.IsNULL() {
		switch vm.PySequence_Contains(ts, s.expectedPy, value) {
		case -1:
			return literalError, 0, ""
		case 1:
			return literalOther, 0, ""
		}
	}
	return literalFallback, 0, ""
}

func (s *literalSerializer) toPython(ts *TS, value Value, st *serState) Value {
	match, n, text := s.check(ts, value, st)
	switch match {
	case literalError:
		return vm.NULL
	case literalInt, literalStr:
		switch {
		case st.extra.mode != serModeJSON:
			return value
		case match == literalInt:
			return vm.MakeInt(n)
		}
		return vm.PyUnicode_FromString(text)
	case literalOther:
		return inferToPython(ts, value, st)
	}
	return st.fallbackPython(ts, s.name, value)
}

func (s *literalSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	match, n, text := s.check(ts, key, st)
	switch match {
	case literalError:
		return "", false
	case literalInt:
		return strconv.FormatInt(n, 10), true
	case literalStr:
		return text, true
	case literalOther:
		return inferJSONKey(ts, key, st)
	}
	return st.fallbackKey(ts, s.name, key)
}

func (s *literalSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	match, n, text := s.check(ts, value, st)
	switch match {
	case literalError:
		return false
	case literalInt:
		w.int64(n)
		return true
	case literalStr:
		w.str(text)
		return true
	case literalOther:
		return inferSerialize(ts, value, w, st)
	}
	return st.fallbackJSON(ts, s.name, value, w)
}

func (s *literalSerializer) getName() string { return s.name }

/* ----- enum_.rs */

// enumSerializer is EnumSerializer.
type enumSerializer struct {
	class      *vm.TypeObject
	serializer typeSerializer // of the values; any for members of several types
}

func init() { registerSerializer("enum", buildEnumSerializer) }

func buildEnumSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	subType, found, ok := schemaStr(ts, schema, strSubType)
	if !ok {
		return nil
	}
	s := &enumSerializer{serializer: anySerializer{}}
	switch {
	case !found:
	case subType == "int" || subType == "str" || subType == "float":
		if s.serializer = serializerBuilders[subType](ts, schema, config, defs); s.serializer == nil {
			return nil
		}
	default:
		raiseSchemaError(ts, "`sub_type` must be one of: 'int', 'str', 'float' or None")
		return nil
	}
	cls, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return nil
	}
	if s.class, ok = asClass(ts, cls); !ok {
		return nil
	}
	return s
}

func (s *enumSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch {
	case vm.Py_TYPE(value) != s.class:
		return st.fallbackPython(ts, s.getName(), value)
	case st.extra.mode != serModeJSON:
		return value
	}
	v := vm.PyObject_GetAttr(ts, value, strValue.value(ts))
	if v.IsNULL() {
		return vm.NULL
	}
	return serToPython(ts, s.serializer, v, st)
}

func (s *enumSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if vm.Py_TYPE(key) != s.class {
		return st.fallbackKey(ts, s.getName(), key)
	}
	v := vm.PyObject_GetAttr(ts, key, strValue.value(ts))
	if v.IsNULL() {
		return "", false
	}
	return serJSONKey(ts, s.serializer, v, st)
}

func (s *enumSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if vm.Py_TYPE(value) != s.class {
		return st.fallbackJSON(ts, s.getName(), value, w)
	}
	v := vm.PyObject_GetAttr(ts, value, strValue.value(ts))
	return !v.IsNULL() && serToJSON(ts, s.serializer, v, w, st)
}

func (s *enumSerializer) getName() string         { return "enum" }
func (s *enumSerializer) retryWithLaxCheck() bool { return s.serializer.retryWithLaxCheck() }

/* ----- with_default.rs */

// withDefaultSerializer is WithDefaultSerializer.
type withDefaultSerializer struct {
	def        defaultType
	serializer typeSerializer
}

func init() {
	registerSerializer("default", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		s := &withDefaultSerializer{}
		var ok bool
		if s.def, ok = newDefaultType(ts, schema); !ok {
			return nil
		}
		if s.serializer = buildSubSerializer(ts, schema, config, strSchema, defs); s.serializer == nil {
			return nil
		}
		return s
	})
}

func (s *withDefaultSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return serToPython(ts, s.serializer, value, st)
}

func (s *withDefaultSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return serJSONKey(ts, s.serializer, key, st)
}

func (s *withDefaultSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return serToJSON(ts, s.serializer, value, w, st)
}

func (s *withDefaultSerializer) getName() string         { return "default" }
func (s *withDefaultSerializer) retryWithLaxCheck() bool { return s.serializer.retryWithLaxCheck() }

// getDefault is get_default. A factory that takes the data of the other fields
// counts as none.
func (s *withDefaultSerializer) getDefault(ts *TS) (Value, bool) {
	if s.def.kind == defaultFactory && s.def.takesData {
		return vm.NULL, true
	}
	return s.def.defaultValue(ts, vm.NULL)
}

/* ----- json.rs */

// jsonSerializer is JsonSerializer: in a round trip the value is a str that
// holds JSON.
type jsonSerializer struct {
	noLaxRetry
	serializer typeSerializer
}

func init() {
	registerSerializer("json", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		s := &jsonSerializer{}
		if s.serializer = buildSubSerializerOrAny(ts, schema, config, strSchema, defs); s.serializer == nil {
			return nil
		}
		return s
	})
}

// text is to_json_bytes with the state of the serialization that runs.
func (s *jsonSerializer) text(ts *TS, value Value, st *serState) (string, bool) {
	w := &jsonWriter{indent: -1}
	if !serToJSON(ts, s.serializer, value, w, st) {
		raiseJSONError(ts, w)
		return "", false
	}
	return w.bytes(ts)
}

func (s *jsonSerializer) toPython(ts *TS, value Value, st *serState) Value {
	if st.extra.roundTrip {
		return strOrNull(s.text(ts, value, st))
	}
	return serToPython(ts, s.serializer, value, st)
}

func (s *jsonSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if st.extra.roundTrip {
		return s.text(ts, key, st)
	}
	return inferJSONKey(ts, key, st)
}

func (s *jsonSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if st.extra.roundTrip {
		return w.strOK(s.text(ts, value, st))
	}
	return serToJSON(ts, s.serializer, value, w, st)
}

func (s *jsonSerializer) getName() string { return "json" }

/* ----- json_or_python.rs */

// jsonOrPythonSerializer is JsonOrPythonSerializer.
type jsonOrPythonSerializer struct {
	noLaxRetry
	json, python typeSerializer
	name         string
}

func init() {
	registerSerializer("json-or-python", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		jsonSchema, ok := schemaReqDict(ts, schema, strJsonSchema)
		if !ok {
			return nil
		}
		pythonSchema, ok := schemaReqDict(ts, schema, strPythonSchema)
		if !ok {
			return nil
		}
		s := &jsonOrPythonSerializer{}
		if s.json = buildSerializer(ts, jsonSchema, config, defs); s.json == nil {
			return nil
		}
		if s.python = buildSerializer(ts, pythonSchema, config, defs); s.python == nil {
			return nil
		}
		s.name = "json-or-python[json=" + s.json.getName() + ", python=" + s.python.getName() + "]"
		return s
	})
}

func (s *jsonOrPythonSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return serToPython(ts, s.python, value, st)
}

func (s *jsonOrPythonSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return serJSONKey(ts, s.json, key, st)
}

func (s *jsonOrPythonSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return serToJSON(ts, s.json, value, w, st)
}

func (s *jsonOrPythonSerializer) getName() string { return s.name }

/* ----- definitions.rs */

func init() {
	registerSerializer("definitions", buildDefinitionsSerializer)
	registerSerializer("definition-ref", func(ts *TS, schema, _ Value, defs *serDefinitionsBuilder) typeSerializer {
		reference, ok := schemaReqStr(ts, schema, strSchemaRef)
		if !ok {
			return nil
		}
		return &definitionRefSerializer{definition: defs.getDefinition(reference)}
	})
}

func buildDefinitionsSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	v, ok := schemaReqList(ts, schema, strDefinitions)
	if !ok {
		return nil
	}
	list := vm.ObjectOf[vm.ListObject](v)
	for i := 0; i < len(list.ObItem); i++ {
		definition, ok := asDict(ts, list.ObItem[i])
		if !ok {
			return nil
		}
		reference, ok := schemaReqStr(ts, definition, strRef)
		if !ok {
			return nil
		}
		s := buildSerializer(ts, definition, config, defs)
		if s == nil || defs.addDefinition(ts, reference, s) == nil {
			return nil
		}
	}
	return buildSubSerializer(ts, schema, config, strSchema, defs)
}

// definitionRefSerializer is DefinitionRefSerializer.
type definitionRefSerializer struct {
	definition *serDefinition
	lax        optBool // the result of retryWithLaxCheck
	asking     bool
}

func (s *definitionRefSerializer) enter(ts *TS, value Value, st *serState) bool {
	// orochi: definitions that have each other twice, and values that do, take
	// years, without Python code that could end the run.
	if vm.X_Py_CheckVisit(ts) {
		return false
	}
	if e := st.guard.enter(value, s.definition); e != recursionOK {
		raiseRecursion(ts, e)
		return false
	}
	// orochi: 255 definitions of thousands of levels each are too much for the
	// stack.
	if vm.X_Py_EnterTreeCall(ts, whileSerializing) < 0 {
		st.guard.leave(value, s.definition)
		return false
	}
	return true
}

func (s *definitionRefSerializer) leave(ts *TS, value Value, st *serState) {
	vm.Py_LeaveRecursiveCall(ts)
	st.guard.leave(value, s.definition)
}

func (s *definitionRefSerializer) toPython(ts *TS, value Value, st *serState) Value {
	if !s.enter(ts, value, st) {
		return vm.NULL
	}
	result := s.definition.value.toPython(ts, value, st)
	s.leave(ts, value, st)
	return result
}

func (s *definitionRefSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	// orochi: a definition can refer to itself directly, where the crate runs
	// out of stack.
	if vm.X_Py_EnterTreeCall(ts, " while serializing a key") < 0 {
		return "", false
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	return s.definition.value.jsonKey(ts, key, st)
}

func (s *definitionRefSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if !s.enter(ts, value, st) {
		return false
	}
	ok := s.definition.value.serJSON(ts, value, w, st)
	s.leave(ts, value, st)
	return ok
}

func (s *definitionRefSerializer) getName() string { return "definition-ref" }

// retryWithLaxCheck is false while the definition is asked already.
func (s *definitionRefSerializer) retryWithLaxCheck() bool {
	if s.lax == unset && !s.asking {
		if vm.X_Py_StackIsLow() {
			return true
		}
		s.asking = true
		s.lax = someBool(s.definition.value.retryWithLaxCheck())
		s.asking = false
	}
	return s.lax == optTrue
}

/* ----- other.rs */

func init() {
	registerSerializer("chain", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		v, ok := schemaReqList(ts, schema, strSteps)
		if !ok {
			return nil
		}
		steps := vm.ObjectOf[vm.ListObject](v).ObItem
		if len(steps) == 0 {
			// orochi: the crate panics.
			raiseSchemaError(ts, "One or more steps are required for a chain validator")
			return nil
		}
		last, ok := asDict(ts, steps[len(steps)-1])
		if !ok {
			return nil
		}
		return buildSerializer(ts, last, config, defs)
	})
	for typ, key := range map[string]internedString{"custom-error": strSchema, "lax-or-strict": strStrictSchema} {
		registerSerializer(typ, func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
			return buildSubSerializer(ts, schema, config, key, defs)
		})
	}
	registerSerializer("call", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		return buildSubSerializerOrAny(ts, schema, config, strReturnSchema, defs)
	})
	registerSerializer("arguments", func(ts *TS, _, _ Value, _ *serDefinitionsBuilder) typeSerializer {
		raiseSchemaError(ts, "`arguments` validators require a custom serializer")
		return nil
	})
}
