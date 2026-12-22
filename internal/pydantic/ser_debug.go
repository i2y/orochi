// The Debug format of the serializers, for the repr of a SchemaSerializer.

package pydantic

import (
	"cmp"
	"maps"
	"slices"

	"github.com/i2y/orochi/internal/vm"
)

func (noneSerializer) debugNode() any     { return debugVariant("None", "NoneSerializer") }
func (strSerializer) debugNode() any      { return debugVariant("Str", "StrSerializer") }
func (complexSerializer) debugNode() any  { return debugVariant("Complex", "ComplexSerializer") }
func (ellipsisSerializer) debugNode() any { return debugVariant("Ellipsis", "EllipsisSerializer") }
func (anySerializer) debugNode() any      { return debugVariant("Any", "AnySerializer") }
func (m infNanMode) debugNode() any       { return [...]debugRaw{"Null", "Constants", "Strings"}[m] }
func (m bytesMode) debugNode() any        { return [...]debugRaw{"Utf8", "Base64", "Hex"}[m] }
func (m temporalMode) debugNode() any     { return [...]debugRaw{"Iso8601", "Seconds", "Milliseconds"}[m] }
func (u whenUsed) debugNode() any {
	return [...]debugRaw{"Always", "UnlessNone", "Json", "JsonUnlessNone"}[u]
}
func (m fieldsMode) debugNode() any {
	return [...]debugRaw{"SimpleDict", "ModelExtra", "TypedDictAllow"}[m]
}
func (k serKey) debugNode() any { return debugRaw(rustDebugString(k.text)) }
func (s *bytesSerializer) debugNode() any {
	return debugVariant("Bytes", "BytesSerializer", debugField{"bytes_mode", s.mode})
}
func (s *jsonSerializer) debugNode() any {
	return debugVariant("Json", "JsonSerializer", debugField{"serializer", s.serializer})
}
func (s prebuiltSerializer) debugNode() any {
	return debugVariant("Prebuilt", "PrebuiltSerializer", debugField{"schema_serializer", vm.ValueOf(s.own)})
}

// debugOptionalSerializer is an Option of a serializer: None for nil.
func debugOptionalSerializer(s typeSerializer) any {
	if s == nil {
		return debugNone
	}
	return debugSome{s}
}

func debugSerializers(list []typeSerializer) debugList {
	items := make(debugList, len(list))
	for i, s := range list {
		items[i] = s
	}
	return items
}

// debugNode of a nil filter is that of a SchemaFilter without sets. The items
// are sorted; the crate's have the order of its random keys.
func (f *schemaFilter) debugNode() any {
	var include, exclude map[int64]struct{}
	if f != nil {
		include, exclude = f.include, f.exclude
	}
	return debugStruct{"SchemaFilter", []debugField{{"include", debugOptionalSet(include)}, {"exclude", debugOptionalSet(exclude)}}}
}

func debugOptionalSet(m map[int64]struct{}) any {
	if m == nil {
		return debugNone
	}
	return debugSome{sortedSet(m)}
}

func sortedSet[K cmp.Ordered](m map[K]struct{}) debugSet {
	set := debugSet{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		set = append(set, k)
	}
	return set
}

func (s *numberSerializer) debugNode() any {
	switch s.ob {
	case obInt:
		return debugVariant("Int", "IntSerializer")
	case obBool:
		return debugVariant("Bool", "BoolSerializer")
	}
	return debugVariant("Float", "FloatSerializer", debugField{"inf_nan_mode", s.infNan})
}

func (s *knownSerializer) debugNode() any {
	name := map[obType]string{obDecimal: "Decimal", obFraction: "Fraction", obUuid: "Uuid"}[s.ob]
	return debugVariant(name, name+"Serializer")
}

func (s *urlSerializer) debugNode() any {
	if s.class == classUrl {
		return debugVariant("Url", "UrlSerializer")
	}
	return debugVariant("MultiHostUrl", "MultiHostUrlSerializer")
}

func (s *temporalSerializer) debugNode() any {
	name := [...]string{kindDatetime: "Datetime", kindDate: "Date", kindTime: "Time", kindTimedelta: "TimeDelta"}[s.kind]
	return debugVariant(name, name+"Serializer", debugField{"temporal_mode", s.mode})
}

func (s *missingSentinelSerializer) debugNode() any {
	return debugVariant("MissingSentinel", "MissingSentinelSerializer", debugField{"serializer", debugOptionalSerializer(s.inner)})
}

func (s *nullableSerializer) debugNode() any {
	return debugVariant("Nullable", "NullableSerializer", debugField{"serializer", s.inner})
}

func (s *itemsSerializer) debugNode() any {
	name := [...]string{
		itemsList: "List", itemsSet: "Set", itemsFrozenset: "FrozenSet", itemsDeque: "Deque", itemsGenerator: "Generator",
	}[s.kind]
	fields := []debugField{{"item_serializer", s.item}}
	if s.kind != itemsSet && s.kind != itemsFrozenset {
		fields = append(fields, debugField{"filter", s.filter})
	}
	if s.kind != itemsGenerator {
		fields = append(fields, debugField{"name", s.name})
	}
	return debugVariant(name, name+"Serializer", fields...)
}

func (s *tupleSerializer) debugNode() any {
	return debugVariant("Tuple", "TupleSerializer", debugField{"serializers", debugSerializers(s.items)},
		debugField{"variadic_item_index", debugOptionalUsize(s.variadic)}, debugField{"filter", s.filter}, debugField{"name", s.name})
}

func (s *namedTupleSerializer) debugNode() any {
	return debugVariant("NamedTuple", "NamedTupleSerializer", debugField{"class", s.class},
		debugField{"serializers", debugSerializers(s.items)}, debugField{"filter", s.filter}, debugField{"name", s.name})
}

func (s *mappingSerializer) debugNode() any {
	name := map[obType]string{obDict: "Dict", obFrozendict: "FrozenDict", obOrderedDict: "OrderedDict", obCounter: "Counter"}[s.ob]
	return debugVariant(name, name+"Serializer", debugField{"key_serializer", s.key}, debugField{"value_serializer", s.value},
		debugField{"filter", s.filter}, debugField{"name", s.name})
}

func (s *fieldsSerializer) debugStruct() debugStruct {
	fields, names := make(debugList, len(s.fields)), make(debugMap, len(s.fields))
	for i := range s.fields {
		f := &s.fields[i]
		var alias any = debugNone
		if f.hasAlias {
			alias = debugSome{f.alias}
		}
		fields[i] = debugStruct{"SerField", []debugField{
			{"key", f.key}, {"alias", alias}, {"serializer", debugOptionalSerializer(f.serializer)}, {"required", f.required},
			{"serialize_by_alias", f.serializeByAlias}, {"serialization_exclude_if", debugOptional(f.excludeIf)},
		}}
		names[i] = debugField{rustDebugString(f.key.text), i}
	}
	var computed any = debugNone
	if s.hasComputed {
		list := make(debugList, len(s.computed))
		for i := range s.computed {
			f := &s.computed[i]
			list[i] = debugStruct{"ComputedField", []debugField{
				{"property_name", f.property}, {"serializer", f.serializer}, {"alias", f.alias},
				{"serialize_by_alias", f.serializeByAlias}, {"serialization_exclude_if", debugOptional(f.excludeIf)},
			}}
		}
		computed = debugSome{debugTuple{"ComputedFields", []any{list}}}
	}
	return debugStruct{"GeneralFieldsSerializer", []debugField{
		{"fields", debugStruct{"SerFields", []debugField{{"fields", fields}, {"by_name", names}}}},
		{"computed_fields", computed}, {"mode", s.mode}, {"extra_serializer", debugOptionalSerializer(s.extra)},
		{"filter", (*schemaFilter)(nil)}, {"required_fields", s.required},
	}}
}

func (s *fieldsSerializer) debugNode() any { return debugTuple{"Fields", []any{s.debugStruct()}} }

func (s *typedDictSerializer) debugNode() any {
	return debugVariant("TypedDict", "TypedDictSerializer", debugField{"serializer", s.debugStruct()})
}

func (s *modelSerializer) debugNode() any {
	return debugVariant("Model", "ModelSerializer", debugField{"class", vm.TypeValue(s.class)}, debugField{"serializer", s.serializer},
		debugField{"has_extra", s.hasExtra}, debugField{"root_model", s.rootModel}, debugField{"name", s.name})
}

func (s *dataclassSerializer) debugNode() any {
	names := make(debugList, len(s.names))
	for i, name := range s.names {
		names[i] = name
	}
	return debugVariant("Dataclass", "DataclassSerializer", debugField{"class", vm.TypeValue(s.class)},
		debugField{"serializer", s.serializer}, debugField{"fields", names}, debugField{"name", s.name})
}

func (s *polymorphismTrampoline) debugNode() any {
	return debugVariant("PolymorphismTrampoline", "PolymorphismTrampoline", debugField{"class", vm.TypeValue(s.class)},
		debugField{"serializer", s.serializer}, debugField{"enabled_from_config", s.enabled})
}

func (s *functionSerializer) debugNode() any {
	common := func(more ...debugField) []debugField {
		fields := append([]debugField{{"func", s.function}, {"name", s.name}, {"function_name", s.functionName},
			{"return_serializer", s.returns}}, more...)
		return append(fields, debugField{"when_used", s.whenUsed}, debugField{"is_field_serializer", s.isFieldSerializer},
			debugField{"info_arg", s.infoArg})
	}
	if s.wrap {
		return debugVariant("FunctionWrap", "FunctionWrapSerializer", append([]debugField{{"serializer", s.inner}}, common()...)...)
	}
	return debugVariant("Function", "FunctionPlainSerializer",
		common(debugField{"fallback_serializer", debugOptionalSerializer(s.inner)})...)
}

func (s *formatSerializer) debugNode() any {
	if s.formattingString.IsNULL() {
		return debugVariant("ToString", "ToStringSerializer", debugField{"when_used", s.whenUsed})
	}
	return debugVariant("Format", "FormatSerializer", debugField{"format_func", s.format},
		debugField{"formatting_string", s.formattingString}, debugField{"when_used", s.whenUsed})
}

func (s *unionSerializer) debugNode() any {
	choices := debugField{"choices", debugStruct{"UnionChoices", []debugField{{"choices", debugSerializers(s.choices)}}}}
	if s.discriminator == nil {
		return debugVariant("Union", "UnionSerializer", choices, debugField{"name", s.name})
	}
	var name any = debugRaw("<uninit>")
	if s.name != "" {
		name = s.name
	}
	return debugVariant("TaggedUnion", "TaggedUnionSerializer", debugField{"discriminator", s.discriminator},
		debugField{"lookup", debugTuple{"PyHashTable", []any{s.debugLookup()}}}, choices,
		debugField{"name", debugTuple{"OnceLock", []any{name}}})
}

func (s *unionSerializer) debugLookup() debugSet {
	entries := debugSet{}
	for i, tag := range s.tags {
		entries = append(entries, debugStruct{"PyHashTableEntry", []debugField{{"key", tag.key}, {"hash", uint64(tag.hash)}, {"value", i}}})
	}
	return entries
}

func (s *literalSerializer) debugNode() any {
	return debugVariant("Literal", "LiteralSerializer", debugField{"expected_int", sortedSet(s.expectedInt)},
		debugField{"expected_str", sortedSet(s.expectedStr)}, debugField{"expected_py", debugOptional(s.expectedPy)}, debugField{"name", s.name})
}

func (s *enumSerializer) debugNode() any {
	inner := s.serializer
	if _, ok := inner.(anySerializer); ok {
		inner = nil
	}
	return debugVariant("Enum", "EnumSerializer", debugField{"class", vm.TypeValue(s.class)}, debugField{"serializer", debugOptionalSerializer(inner)})
}

func (s *withDefaultSerializer) debugNode() any {
	return debugVariant("WithDefault", "WithDefaultSerializer", debugField{"default", &s.def}, debugField{"serializer", s.serializer})
}

func (s *jsonOrPythonSerializer) debugNode() any {
	return debugVariant("JsonOrPython", "JsonOrPythonSerializer",
		debugField{"json", s.json}, debugField{"python", s.python}, debugField{"name", s.name})
}

func (s *definitionRefSerializer) debugNode() any {
	return debugVariant("Recursive", "DefinitionRefSerializer",
		debugField{"definition", s.definition}, debugField{"retry_with_lax_check", s.retryWithLaxCheck()})
}
