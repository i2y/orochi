// The declarations that the serializers of all schema types share
// (src/serializers). The state, the JSON writer and the filters are
// provisional until the serializers are translated.

package pydantic

// typeSerializer is the trait TypeSerializer. A result of false means that a
// Python exception is set.
type typeSerializer interface {
	// toPython is to_python: value for the mode of st, which is "python",
	// "json" or a mode of the user's.
	toPython(ts *TS, value Value, st *serState) (Value, bool)
	// jsonKey is json_key: the text of key as the key of a JSON object.
	jsonKey(ts *TS, key Value, st *serState) (string, bool)
	// serJSON is serde_serialize: it writes value to w.
	serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool
	getName() string
	// retryWithLaxCheck is retry_with_lax_check: a union tries the serializer
	// again with subclasses allowed.
	retryWithLaxCheck() bool
}

// defaultSerializer is get_default, which only the serializer of "default" has
// (and those that hand it on): NULL when there is no default.
type defaultSerializer interface {
	getDefault(ts *TS) (Value, bool)
}

// serDefinitionsBuilder collects the definitions of a SchemaSerializer.
type serDefinitionsBuilder = definitionsBuilderOf[typeSerializer]

// buildSerializerFunc is BuildSerializer::build, as buildValidatorFunc is for
// the validators.
type buildSerializerFunc func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) (typeSerializer, bool)

// serializerBuilders are the schema types, and the types of "serialization"
// schemas, with their builders.
var serializerBuilders = map[string]buildSerializerFunc{}

// registerSerializer adds the type typ (EXPECTED_TYPE). Call it from an init
// function in the file of the serializer.
func registerSerializer(typ string, build buildSerializerFunc) {
	if serializerBuilders[typ] != nil {
		panic("pydantic: two serializers for the type " + typ)
	}
	serializerBuilders[typ] = build
}

// serState is SerializationState.
type serState struct {
	recursion recursionState
}

// jsonWriter collects the JSON text of a serialization.
type jsonWriter struct {
	buf []byte
}
