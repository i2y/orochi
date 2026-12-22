// Translates how pydantic-core builds serializers (CombinedSerializer of
// src/serializers/shared.rs), src/serializers/prebuilt.rs,
// src/serializers/polymorphism_trampoline.rs and
// src/serializers/type_serializers/any.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

/* ----- CombinedSerializer::build */

// buildSerializer is CombinedSerializer::build: the serializer of schema, a
// dict, or nil with an exception set.
func buildSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	// The depth of the tree also bounds that of a call of it.
	if !defs.enterBuild(ts, " while building a serializer") {
		return nil
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	s := buildSerializerInner(ts, schema, config, defs)
	if s == nil {
		return nil
	}
	if vm.X_Py_CheckVisit(ts) {
		defs.ended = true
		return nil
	}
	return wrapPolymorphism(ts, s, schema)
}

// buildSubSerializer builds the serializer of schema[key], which must be there.
func buildSubSerializer(ts *TS, schema, config Value, key internedString, defs *serDefinitionsBuilder) typeSerializer {
	sub, ok := schemaReqDict(ts, schema, key)
	if !ok {
		return nil
	}
	return buildSerializer(ts, sub, config, defs)
}

// buildSubSerializerOrAny builds the serializer of schema[key], or returns that
// of "any" when schema does not have the key.
func buildSubSerializerOrAny(ts *TS, schema, config Value, key internedString, defs *serDefinitionsBuilder) typeSerializer {
	sub, ok := schemaDict(ts, schema, key)
	if !ok {
		return nil
	}
	if sub.IsNULL() {
		return anySerializer{}
	}
	return buildSerializer(ts, sub, config, defs)
}

// buildSerializerList builds the serializers of the schemas in the list items.
// orochi: Python code that runs while one is built can change the list.
func buildSerializerList(ts *TS, items, config Value, defs *serDefinitionsBuilder) ([]typeSerializer, bool) {
	list := vm.ObjectOf[vm.ListObject](items)
	serializers := make([]typeSerializer, 0, len(list.ObItem))
	for i := 0; i < len(list.ObItem); i++ {
		item, ok := asDict(ts, list.ObItem[i])
		if !ok {
			return nil, false
		}
		s := buildSerializer(ts, item, config, defs)
		if s == nil {
			return nil, false
		}
		serializers = append(serializers, s)
	}
	return serializers, true
}

// schemaErrorAround raises SchemaError with the exception that is set, after a
// first line, and returns nil. An exception that is not about the
// schema stays as it is.
func schemaErrorAround(ts *TS, defs *serDefinitionsBuilder, format string, args ...any) typeSerializer {
	if defs.ended {
		return nil
	}
	raiseSchemaError(ts, format+"\n  %s", append(args, takeErrorText(ts))...)
	return nil
}

// buildSerializerInner is build_inner.
func buildSerializerInner(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	ser, ok := schemaDict(ts, schema, strSerialization)
	if !ok {
		return nil
	}
	if !ser.IsNULL() {
		typ, found, ok := schemaStr(ts, ser, strType)
		switch {
		case !ok:
			return nil
		case !found:
		case typ == "function-plain" || typ == "function-wrap":
			// These two mean something else as the type of a schema, and get
			// the whole schema.
			build := buildFunctionPlainSerializer
			if typ == "function-wrap" {
				build = buildFunctionWrapSerializer
			}
			if s := build(ts, schema, config, defs); s != nil {
				return s
			}
			return schemaErrorAround(ts, defs, "Error building `%s` serializer:", typ)
		case typ == "include-exclude-sequence" || typ == "include-exclude-dict" || typ == "base64":
			// These do not replace the type of the schema.
		default:
			return buildSerializer(ts, ser, config, defs)
		}
	}
	typ, ok := schemaReqStr(ts, schema, strType)
	if !ok {
		return nil
	}
	if defs.usePrebuilt {
		if s, ok := prebuiltSerializerOf(ts, typ, schema); ok {
			return s
		}
	}
	build := serializerBuilders[typ]
	if build == nil {
		raiseSchemaError(ts, "Unknown serialization schema type: `%s`", typ)
		return nil
	}
	if s := build(ts, schema, config, defs); s != nil {
		return s
	}
	return schemaErrorAround(ts, defs, "Error building `%s` serializer:", typ)
}

/* ----- polymorphism_trampoline.rs */

// polymorphismTrampoline is PolymorphismTrampoline: it hands the instances of
// subclasses of a model or dataclass to their own serializers.
type polymorphismTrampoline struct {
	class      *vm.TypeObject
	serializer typeSerializer
	enabled    bool // enabled_from_config
}

// wrapPolymorphism is maybe_wrap_in_polymorphism_trampoline.
func wrapPolymorphism(ts *TS, s typeSerializer, schema Value) typeSerializer {
	typ, ok := schemaReqStr(ts, schema, strType)
	if !ok {
		return nil
	}
	if typ != "model" && typ != "dataclass" {
		return s
	}
	config, ok := schemaDict(ts, schema, strConfig)
	if !ok {
		return nil
	}
	enabled, ok := schemaBool(ts, config, strPolymorphicSerialization)
	if !ok {
		return nil
	}
	cls, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return nil
	}
	class, ok := asClass(ts, cls)
	if !ok {
		return nil
	}
	return &polymorphismTrampoline{class: class, serializer: s, enabled: enabled.or(false)}
}

func (s *polymorphismTrampoline) serialize(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	if st.check != serCheckStrict && vm.Py_TYPE(value) != s.class &&
		st.extra.polymorphicSerialization.or(s.enabled) {
		switch vm.PyObject_IsInstance(ts, value, vm.TypeValue(s.class)) {
		case -1:
			return vm.NULL
		case 1:
			own, ok := pydanticSerializerOf(ts, value)
			if !ok {
				return vm.NULL
			}
			if own != nil {
				return callPydanticSerializer(ts, own, value, w, st)
			}
		}
	}
	return serNoInfer(ts, s.serializer, value, w, st)
}

func (s *polymorphismTrampoline) toPython(ts *TS, value Value, st *serState) Value {
	return s.serialize(ts, value, nil, st)
}

func (s *polymorphismTrampoline) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return serJSONKey(ts, s.serializer, key, st)
}

func (s *polymorphismTrampoline) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return !s.serialize(ts, value, w, st).IsNULL()
}

func (s *polymorphismTrampoline) getName() string         { return s.serializer.getName() }
func (s *polymorphismTrampoline) retryWithLaxCheck() bool { return s.serializer.retryWithLaxCheck() }

/* ----- prebuilt.rs */

// prebuiltSerializer is PrebuiltSerializer: the serializer that a complete
// model or dataclass has already.
type prebuiltSerializer struct{ own *schemaSerializerObject }

const whileSerializing = " while serializing"

// prebuiltSerializerOf is try_get_from_schema.
func prebuiltSerializerOf(ts *TS, typ string, schema Value) (typeSerializer, bool) {
	v, ok := getPrebuilt(ts, typ, schema, strDunderPydanticSerializer)
	if !ok || !isInstanceOf(ts, v, classSchemaSerializer) {
		return nil, false
	}
	own := vm.ObjectOf[schemaSerializerObject](v)
	inner := own.serializer
	if trampoline, ok := inner.(*polymorphismTrampoline); ok {
		inner = trampoline.serializer
	}
	if f, ok := inner.(*functionSerializer); ok && f.wrap {
		return nil, false // it would wrap twice
	}
	return prebuiltSerializer{own}, true
}

// orochi: the serializer of a class can hold that of another class, and so on, so
// the depth of a schema is no bound of the stack.

func (s prebuiltSerializer) toPython(ts *TS, value Value, st *serState) Value {
	if vm.X_Py_EnterTreeCall(ts, whileSerializing) < 0 {
		return vm.NULL
	}
	result := s.own.serializer.toPython(ts, value, st)
	vm.Py_LeaveRecursiveCall(ts)
	return result
}

func (s prebuiltSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if vm.X_Py_EnterTreeCall(ts, whileSerializing) < 0 {
		return "", false
	}
	text, ok := s.own.serializer.jsonKey(ts, key, st)
	vm.Py_LeaveRecursiveCall(ts)
	return text, ok
}

func (s prebuiltSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if vm.X_Py_EnterTreeCall(ts, whileSerializing) < 0 {
		return false
	}
	ok := s.own.serializer.serJSON(ts, value, w, st)
	vm.Py_LeaveRecursiveCall(ts)
	return ok
}

func (s prebuiltSerializer) getName() string { return s.own.serializer.getName() }

func (s prebuiltSerializer) retryWithLaxCheck() bool {
	return vm.X_Py_StackIsLow() || s.own.serializer.retryWithLaxCheck()
}

/* ----- any.rs */

// anySerializer is AnySerializer: it goes by the type of the value.
type anySerializer struct{ noLaxRetry }

func init() {
	for _, typ := range [...]string{"any", "is-instance", "is-subclass", "callable"} {
		registerSingleton(typ, anySerializer{})
	}
}

func (anySerializer) toPython(ts *TS, value Value, st *serState) Value {
	return inferToPython(ts, value, st)
}

func (anySerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return inferJSONKey(ts, key, st)
}

func (anySerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return inferSerialize(ts, value, w, st)
}

func (anySerializer) getName() string { return "any" }
