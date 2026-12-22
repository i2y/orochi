// The declarations that the serializers of all schema types share: the traits
// TypeSerializer, DoSerialize and SerializeMap of pydantic-core's
// src/serializers/shared.rs, and the table of the builders.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// typeSerializer is the trait TypeSerializer.
type typeSerializer interface {
	// toPython is to_python: value for the mode of st, which is "python",
	// "json" or a mode of the user's. NULL means that an exception is set.
	toPython(ts *TS, value Value, st *serState) Value
	// jsonKey is json_key: the text of key as the key of a JSON object. false
	// means that an exception is set.
	jsonKey(ts *TS, key Value, st *serState) (string, bool)
	// serJSON is serde_serialize: it writes value to w. false means that an
	// exception is set, or that w has an error message.
	serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool
	getName() string
	// retryWithLaxCheck is retry_with_lax_check: a union tries the serializer
	// again with subclasses allowed.
	retryWithLaxCheck() bool
}

// noLaxRetry is the default of retry_with_lax_check, for embedding.
type noLaxRetry struct{}

func (noLaxRetry) retryWithLaxCheck() bool { return false }

// defaultSerializer is get_default, which only the serializer of "default" has:
// NULL when there is no default, false with an exception set on failure.
type defaultSerializer interface {
	getDefault(ts *TS) (Value, bool)
}

// serDefinitionsBuilder collects the definitions of a SchemaSerializer.
type serDefinitionsBuilder = definitionsBuilderOf[typeSerializer]

// buildSerializerFunc is BuildSerializer::build: it makes the serializer of
// schema, a dict, with config, a dict or NULL. It returns nil with an exception
// set on failure.
type buildSerializerFunc func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer

// serializerBuilders are the schema types, and the types of "serialization"
// schemas, with their builders (find_serializer).
var serializerBuilders = map[string]buildSerializerFunc{}

// registerSerializer adds the type typ (EXPECTED_TYPE). Call it from an init
// function in the file of the serializer.
func registerSerializer(typ string, build buildSerializerFunc) {
	if serializerBuilders[typ] != nil {
		panic("pydantic: two serializers for the type " + typ)
	}
	serializerBuilders[typ] = build
}

// registerSingleton adds the type typ whose serializer is always s.
func registerSingleton(typ string, s typeSerializer) {
	registerSerializer(typ, func(*TS, Value, Value, *serDefinitionsBuilder) typeSerializer { return s })
}

/* ----- the calls that look at serialize_as_any */

// serToPython is CombinedSerializer::to_python: it goes over to the inference
// when serialize_as_any is set. The method toPython is to_python_no_infer.
func serToPython(ts *TS, s typeSerializer, value Value, st *serState) Value {
	if st.extra.serializeAsAny {
		return inferToPython(ts, value, st)
	}
	return s.toPython(ts, value, st)
}

// serJSONKey is CombinedSerializer::json_key.
func serJSONKey(ts *TS, s typeSerializer, key Value, st *serState) (string, bool) {
	if st.extra.serializeAsAny {
		return inferJSONKey(ts, key, st)
	}
	return s.jsonKey(ts, key, st)
}

// serToJSON is CombinedSerializer::serde_serialize, and the serialization of a
// PydanticSerializer.
func serToJSON(ts *TS, s typeSerializer, value Value, w *jsonWriter, st *serState) bool {
	if st.extra.serializeAsAny {
		return inferSerialize(ts, value, w, st)
	}
	return s.serJSON(ts, value, w, st)
}

/* ----- values of another type than the schema's */

// fallbackPython is warn_fallback_py and infer_to_python.
func (st *serState) fallbackPython(ts *TS, name string, value Value) Value {
	if !st.warnFallback(ts, name, value) {
		return vm.NULL
	}
	return inferToPython(ts, value, st)
}

// fallbackKey is warn_fallback_py and infer_json_key.
func (st *serState) fallbackKey(ts *TS, name string, key Value) (string, bool) {
	if !st.warnFallback(ts, name, key) {
		return "", false
	}
	return inferJSONKey(ts, key, st)
}

// fallbackJSON is warn_fallback_ser and infer_serialize.
func (st *serState) fallbackJSON(ts *TS, name string, value Value, w *jsonWriter) bool {
	return st.warnFallbackJSON(ts, w, name, value) && inferSerialize(ts, value, w, st)
}

// invalidAsJSONKey is invalid_as_json_key.
func (st *serState) invalidAsJSONKey(ts *TS, name, expectedType string, key Value) (string, bool) {
	if vm.Is(key, vm.Py_None) {
		setError(ts, vm.PyExc_TypeError, "`"+expectedType+"` not valid as object key")
		return "", false
	}
	return st.fallbackKey(ts, name, key)
}

/* ----- DoSerialize and SerializeMap */

// The crate writes some functions once for both outputs, over the trait
// DoSerialize. Here these are functions with a parameter w, which is nil when
// they make a Python object (SerializeToPython) and else the writer
// (SerializeToJson). They return the object, or None when they have written
// JSON, or NULL on failure.

// jsonDone is the result of such a function that has written JSON.
func jsonDone(ok bool) Value {
	if !ok {
		return vm.NULL
	}
	return vm.Py_None
}

// serNoInfer is serialize_no_infer.
func serNoInfer(ts *TS, s typeSerializer, value Value, w *jsonWriter, st *serState) Value {
	if w == nil {
		return s.toPython(ts, value, st)
	}
	return jsonDone(s.serJSON(ts, value, w, st))
}

// serFallback is serialize_fallback.
func serFallback(ts *TS, name string, value Value, w *jsonWriter, st *serState) Value {
	if w == nil {
		return st.fallbackPython(ts, name, value)
	}
	return jsonDone(st.fallbackJSON(ts, name, value, w))
}

// serStr is serialize_str of the str v.
func serStr(ts *TS, v Value, w *jsonWriter) Value {
	if w == nil {
		return v
	}
	return jsonDone(w.pyStr(ts, v))
}

// serMap is the trait SerializeMap: a dict, or an object of the JSON text.
type serMap struct {
	w         *jsonWriter
	dict      Value
	state     jsonState
	plainKeys bool // the text of a str is its key in JSON
}

// newSerMap begins a dict or an object of about n entries.
func newSerMap(w *jsonWriter, n int) serMap {
	if w == nil {
		return serMap{dict: vm.X_PyDict_NewPresized(n)}
	}
	return serMap{w: w, state: w.beginObject(-1)}
}

// stop is jsonWriter.stop, also for Python objects.
func (m *serMap) stop(ts *TS) bool {
	if m.w != nil {
		return m.w.stop(ts)
	}
	return vm.X_Py_CheckVisit(ts)
}

// entryObject adds an entry with a key that is ready to the dict.
func (m *serMap) entryObject(ts *TS, key, value Value, valueSer typeSerializer, st *serState) bool {
	value = valueSer.toPython(ts, value, st)
	return !value.IsNULL() && vm.PyDict_SetItem(ts, m.dict, key, value) >= 0
}

// entryText writes an entry of the JSON object.
func (m *serMap) entryText(ts *TS, key string, value Value, valueSer typeSerializer, st *serState) bool {
	m.state = m.w.key(m.state, key)
	if !valueSer.serJSON(ts, value, m.w, st) {
		return false
	}
	m.w.endValue()
	return true
}

func (m *serMap) end() Value {
	if m.w == nil {
		return m.dict
	}
	m.w.endObject(m.state)
	return vm.Py_None
}
