// Translates pydantic-core's src/serializers/fields.rs and
// src/serializers/computed_fields.rs, and the types that have fields:
// src/serializers/type_serializers/typed_dict.rs, model.rs and dataclass.rs.

package pydantic

import (
	"fmt"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- keys */

// serKey is a str of a schema that becomes a key of the output, with its JSON.
type serKey struct {
	str  Value
	text string
	// json and jsonASCII are the text in quotes and with escapes, the second
	// for ensure_ascii.
	json, jsonASCII string
}

// newSerKey is extract::<PyBackedStr>.
func newSerKey(ts *TS, v Value) (serKey, bool) {
	text, ok := extractStr(ts, v)
	if !ok {
		return serKey{}, false
	}
	k := serKey{str: v, text: text, json: string(appendJSONString(nil, text, false))}
	k.jsonASCII = k.json
	if ascii := string(appendJSONString(nil, text, true)); ascii != k.json {
		k.jsonASCII = ascii
	}
	return k, true
}

// schemaKey reads the str schema[key]; found is false when it is not there.
func schemaKey(ts *TS, schema Value, key internedString) (k serKey, found, ok bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return serKey{}, false, ok
	}
	k, ok = newSerKey(ts, v)
	return k, ok, ok
}

// field is serialize_entry_string_key: it adds an entry whose key is ready.
func (m *serMap) field(ts *TS, key *serKey, value Value, valueSer typeSerializer, st *serState) bool {
	if m.w == nil {
		return m.entryObject(ts, key.str, value, valueSer, st)
	}
	m.state = m.w.beginValue(m.state)
	if m.w.ascii {
		m.w.buf = append(m.w.buf, key.jsonASCII...)
	} else {
		m.w.buf = append(m.w.buf, key.json...)
	}
	m.w.colon()
	if !valueSer.serJSON(ts, value, m.w, st) {
		return false
	}
	m.w.endValue()
	return true
}

/* ----- fields.rs */

// serField is SerField.
type serField struct {
	key              serKey
	alias            serKey
	hasAlias         bool
	serializer       typeSerializer // nil: the schema excludes the field
	def              defaultSerializer
	fieldFunction    bool // isFieldFunction(serializer)
	required         bool
	serializeByAlias optBool
	excludeIf        Value // or NULL
}

// outKey is get_key.
func (f *serField) outKey(extra *serExtra) *serKey {
	if f.hasAlias && extra.serializeByAliasOr(f.serializeByAlias) {
		return &f.alias
	}
	return &f.key
}

// serFieldFrom reads what a schema says of the field key, whose text in errors
// is label. It returns false with an exception set on failure.
func serFieldFrom(ts *TS, info, config Value, key serKey, label string, required bool, byAlias optBool, defs *serDefinitionsBuilder) (serField, bool) {
	f := serField{key: key, required: required, serializeByAlias: byAlias}
	exclude, ok := schemaBool(ts, info, strSerializationExclude)
	if !ok || exclude == optTrue {
		return f, ok
	}
	if f.alias, f.hasAlias, ok = schemaKey(ts, info, strSerializationAlias); !ok {
		return f, false
	}
	if f.excludeIf, ok = schemaGet(ts, info, strSerializationExcludeIf); !ok {
		return f, false
	}
	schema, ok := schemaReqDict(ts, info, strSchema)
	if !ok {
		return f, false
	}
	if f.serializer = buildSerializer(ts, schema, config, defs); f.serializer == nil {
		schemaErrorAround(ts, defs, "Field `%s`:", label)
		return f, false
	}
	f.def, _ = f.serializer.(defaultSerializer)
	f.fieldFunction = isFieldFunction(f.serializer)
	return f, true
}

// fieldsMode is FieldsMode.
type fieldsMode uint8

const (
	fieldsSimpleDict     fieldsMode = iota // no extra items
	fieldsModelExtra                       // a tuple of __dict__ and __pydantic_extra__
	fieldsTypedDictAllow                   // one dict with extra items
)

// fieldsSerializer is GeneralFieldsSerializer.
type fieldsSerializer struct {
	noLaxRetry
	fields   []serField
	byName   map[string]int
	computed []computedField
	// hasComputed is set also when the list of the computed fields is empty.
	hasComputed bool
	mode        fieldsMode
	extra       typeSerializer // of the extra items, or nil
	required    int
}

// insert adds a field, or replaces the one with the same name.
func (s *fieldsSerializer) insert(f serField) {
	if i, found := s.byName[f.key.text]; found {
		s.fields[i] = f
		return
	}
	if s.byName == nil {
		s.byName = map[string]int{}
	}
	s.byName[f.key.text] = len(s.fields)
	s.fields = append(s.fields, f)
}

// finish reads the computed fields of schema and counts the required ones.
func (s *fieldsSerializer) finish(ts *TS, schema, config Value, defs *serDefinitionsBuilder) bool {
	for i := range s.fields {
		if s.fields[i].required {
			s.required++
		}
	}
	return s.addComputed(ts, schema, config, defs)
}

// isFieldFunction says whether s is a function that belongs to a field, which
// serialize_as_any does not replace.
func isFieldFunction(s typeSerializer) bool {
	f, ok := s.(*functionSerializer)
	return ok && f.isFieldSerializer
}

// serItems is a small vector: the entries of most models need no allocation.
type serItems [16]vm.DictItem

// dictItems appends the entries of the dict d to items. They are collected
// before the first is serialized, since Python code can change d.
func dictItems(d Value, items []vm.DictItem) []vm.DictItem { return vm.PyDict_AppendItems(d, items) }

// serialize writes value, a dict or, in the mode fieldsModelExtra, a tuple of
// two dicts.
func (s *fieldsSerializer) serialize(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	main, extra := value, vm.NULL
	if s.mode == fieldsModelExtra {
		if !vm.PyTuple_Check(value) {
			return serFallback(ts, s.getName(), value, w, st)
		}
		pair := vm.ObjectOf[vm.TupleObject](value).ObItem
		if len(pair) != 2 {
			return serFallback(ts, s.getName(), value, w, st)
		}
		main, extra = pair[0], argOpt(pair[1])
	}
	if !vm.PyDict_Check(main) || !extra.IsNULL() && !vm.PyDict_Check(extra) {
		return serFallback(ts, s.getName(), value, w, st)
	}
	if st.model.IsNULL() {
		raiseUnexpectedText(ts, "No model found for fields serialization")
		return vm.NULL
	}
	var buf serItems
	return s.serializeItems(ts, st.model, dictItems(main, buf[:0]), nil, extra, w, st)
}

// serializeItems is serialize_iterators. The main fields are items or, when
// names is set, the attributes of model that have these names. extra is a dict
// or NULL.
func (s *fieldsSerializer) serializeItems(ts *TS, model Value, items []vm.DictItem, names []Value, extra Value, w *jsonWriter, st *serState) Value {
	out := newSerMap(w, max(len(items), len(names)))
	missing, ok := missingSentinel(ts)
	if !ok {
		return vm.NULL
	}
	extraSer := s.extra
	if extraSer == nil || st.extra.serializeAsAny {
		extraSer = anySerializer{}
	}
	given, outerName := st.incEx, st.fieldName
	used, ok := s.serializeFields(ts, model, items, names, missing, extraSer, &out, st)
	st.fieldName = outerName
	st.setIncEx(given)
	if !ok {
		return vm.NULL
	}

	if st.check != serCheckNone && s.required > used {
		u := &unexpectedValue{
			message:    fmt.Sprintf("Expected %d fields but got %d", s.required, used),
			hasMessage: true, fieldName: st.fieldName, inputValue: model,
		}
		u.setModelType(ts, model)
		raiseUnexpectedValue(ts, u)
		return vm.NULL
	}

	if !extra.IsNULL() {
		ok := forEachEntry(ts, extra, func(key, value Value) bool {
			if !vm.PyUnicode_Check(key) {
				notInstance(ts, key, "str")
				return false
			}
			return !out.stop(ts) && s.serializeExtra(ts, key, value, missing, extraSer, &out, st)
		})
		if !ok {
			return vm.NULL
		}
	}
	if len(s.computed) != 0 && !s.serializeComputed(ts, model, missing, &out, st) {
		return vm.NULL
	}
	return out.end()
}

// serializeFields is the loop over the entries. It returns how many of the
// required fields there were. The caller sets back the field name and the
// include and exclude of st.
func (s *fieldsSerializer) serializeFields(ts *TS, model Value, items []vm.DictItem, names []Value, missing Value, extraSer typeSerializer, out *serMap, st *serState) (used int, ok bool) {
	given := st.incEx
	// The keys are usually the names of the schema, the same objects, in the
	// order of the schema.
	next := 0
	for i := range max(len(items), len(names)) {
		if i&63 == 63 && (vm.X_Py_CheckVisits(ts, 63) || out.stop(ts)) {
			return 0, false
		}
		var key, value Value
		if names != nil {
			key = names[i]
			if value = vm.PyObject_GetAttr(ts, model, key); value.IsNULL() {
				return 0, false
			}
		} else {
			key, value = items[i].Key, items[i].Value
		}
		var f *serField
		if next < len(s.fields) && vm.Is(s.fields[next].key.str, key) {
			f = &s.fields[next]
			next++
		} else {
			text, ok := extractStr(ts, key)
			if !ok {
				return 0, false
			}
			if index, found := s.byName[text]; found {
				f = &s.fields[index]
				next = index + 1
			}
		}
		switch {
		case f != nil:
			if f.required {
				used++
			}
			nextIncEx, r := s.keepField(ts, f, key, value, missing, given, st)
			if r == filterError {
				return 0, false
			}
			if r == filterOmit {
				continue
			}
			ser := f.serializer
			if st.extra.serializeAsAny && !f.fieldFunction {
				ser = anySerializer{}
			}
			st.fieldName = key
			st.setIncEx(nextIncEx)
			if !out.field(ts, f.outKey(&st.extra), value, ser, st) {
				return 0, false
			}
		case s.mode == fieldsTypedDictAllow:
			st.fieldName = key
			st.setIncEx(given)
			if !s.serializeExtra(ts, key, value, missing, extraSer, out, st) {
				return 0, false
			}
		case st.check == serCheckStrict:
			u := &unexpectedValue{message: "Unexpected field `" + displayObject(ts, key) + "`", hasMessage: true, fieldName: key}
			u.setModelType(ts, model)
			raiseUnexpectedValue(ts, u)
			return 0, false
		}
	}
	return used, true
}

// setModelType sets the type of the field to the name of the class of model.
func (u *unexpectedValue) setModelType(ts *TS, model Value) {
	name := vm.PyType_GetName(ts, vm.Py_TYPE(model))
	if name.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return
	}
	u.fieldType, u.hasFieldType = displayObject(ts, name), true
}

// keepField is what prepare_value finds of a field: whether it is written, and
// the include and exclude for its value.
func (s *fieldsSerializer) keepField(ts *TS, f *serField, key, value, missing Value, given incEx, st *serState) (incEx, filterResult) {
	if f.serializer == nil {
		return incEx{}, filterOmit
	}
	next := incEx{}
	if !given.empty() {
		var r filterResult
		if next, r = (*schemaFilter)(nil).keyFilter(ts, key, given); r != filterKeep {
			return next, r
		}
	}
	if r := keepByValue(ts, value, missing, f.excludeIf, st); r != filterKeep {
		return next, r
	}
	if !st.extra.excludeDefaults || f.def == nil {
		return next, filterKeep
	}
	def, ok := f.def.getDefault(ts)
	if !ok {
		return next, filterError
	}
	if def.IsNULL() {
		return next, filterKeep
	}
	// This is ==, in which identity does not count.
	equal := vm.PyObject_RichCompare(ts, value, def, vm.Py_EQ)
	if equal.IsNULL() {
		return next, filterError
	}
	switch vm.PyObject_IsTrue(ts, equal) {
	case -1:
		return next, filterError
	case 0:
		return next, filterKeep
	}
	return next, filterOmit
}

// keepByValue is exclude_field_by_value, with the result as that of a filter.
func keepByValue(ts *TS, value, missing, excludeIf Value, st *serState) filterResult {
	if st.extra.excludeNone && vm.Is(value, vm.Py_None) || vm.Is(value, missing) {
		return filterOmit
	}
	if excludeIf.IsNULL() {
		return filterKeep
	}
	result := vm.PyObject_CallOneArg(ts, excludeIf, value)
	if result.IsNULL() {
		return filterError
	}
	exclude, ok := extractBool(ts, result)
	switch {
	case !ok:
		return filterError
	case exclude:
		return filterOmit
	}
	return filterKeep
}

// serializeExtra is serialize_extra.
func (s *fieldsSerializer) serializeExtra(ts *TS, key, value, missing Value, ser typeSerializer, out *serMap, st *serState) bool {
	text, ok := strUTF8(ts, key)
	if !ok {
		return false
	}
	given := st.incEx
	next, r := (*schemaFilter)(nil).keyFilter(ts, key, given)
	if r == filterKeep {
		r = keepByValue(ts, value, missing, vm.NULL, st)
	}
	if r != filterKeep {
		return r == filterOmit
	}
	st.incEx = next
	if out.w == nil {
		ok = out.entryObject(ts, key, value, ser, st)
	} else {
		ok = out.entryText(ts, text, value, ser, st)
	}
	st.incEx = given
	return ok
}

func (s *fieldsSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return s.serialize(ts, value, nil, st)
}

func (s *fieldsSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return st.invalidAsJSONKey(ts, s.getName(), "fields", key)
}

func (s *fieldsSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return !s.serialize(ts, value, w, st).IsNULL()
}

func (s *fieldsSerializer) getName() string { return "general-fields" }

/* ----- computed_fields.rs */

// computedField is ComputedField. A key without an alias is its own.
type computedField struct {
	property         serKey
	alias            serKey
	serializer       typeSerializer
	serializeByAlias optBool
	excludeIf        Value // or NULL
}

// addComputed is ComputedFields::new.
func (s *fieldsSerializer) addComputed(ts *TS, schema, config Value, defs *serDefinitionsBuilder) bool {
	v, ok := schemaGet(ts, schema, strComputedFields)
	if !ok || v.IsNULL() {
		return ok
	}
	if v, ok = asList(ts, v); !ok {
		return false
	}
	s.hasComputed = true
	list := vm.ObjectOf[vm.ListObject](v)
	for i := 0; i < len(list.ObItem); i++ {
		schema, ok := asDict(ts, list.ObItem[i])
		if !ok {
			return false
		}
		f, ok := newComputedField(ts, schema, config, defs)
		if !ok {
			return false
		}
		s.computed = append(s.computed, f)
	}
	return true
}

func newComputedField(ts *TS, schema, config Value, defs *serDefinitionsBuilder) (f computedField, ok bool) {
	name, ok := schemaReq(ts, schema, strPropertyName)
	if !ok {
		return f, false
	}
	if f.property, ok = newSerKey(ts, name); !ok {
		return f, false
	}
	returns, ok := schemaReqDict(ts, schema, strReturnSchema)
	if !ok {
		return f, false
	}
	if f.serializer = buildSerializer(ts, returns, config, defs); f.serializer == nil {
		schemaErrorAround(ts, defs, "Computed field `%s`:", f.property.text)
		return f, false
	}
	alias, found, ok := schemaKey(ts, schema, strAlias)
	if !ok {
		return f, false
	}
	if f.alias = f.property; found {
		f.alias = alias
	}
	if f.serializeByAlias, ok = schemaBool(ts, config, strSerializeByAlias); !ok {
		return f, false
	}
	f.excludeIf, ok = schemaGet(ts, schema, strSerializationExcludeIf)
	return f, ok
}

// serializeComputed is ComputedFields::serialize.
func (s *fieldsSerializer) serializeComputed(ts *TS, model, missing Value, out *serMap, st *serState) bool {
	if st.extra.roundTrip || st.extra.excludeComputedFields {
		return true
	}
	given, outerName := st.incEx, st.fieldName
	for i := range s.computed {
		f := &s.computed[i]
		next, r := (*schemaFilter)(nil).keyFilter(ts, f.property.str, given)
		if r == filterError {
			return false
		}
		if r == filterOmit {
			continue
		}
		value := vm.PyObject_GetAttr(ts, model, f.property.str)
		if value.IsNULL() {
			return false
		}
		if r = keepByValue(ts, value, missing, f.excludeIf, st); r == filterError {
			return false
		}
		if r == filterOmit {
			continue
		}
		key := &f.property
		if st.extra.serializeByAliasOr(f.serializeByAlias) {
			key = &f.alias
		}
		st.fieldName, st.incEx = f.property.str, next
		ok := out.field(ts, key, value, f.serializer, st)
		st.fieldName, st.incEx = outerName, given
		if !ok {
			return false
		}
	}
	return true
}

/* ----- typed_dict.rs, and ModelFieldsBuilder of model.rs */

func init() {
	registerSerializer("typed-dict", buildTypedDictSerializer)
	registerSerializer("model-fields", buildModelFieldsSerializer)
	registerSerializer("model", buildModelSerializer)
	registerSerializer("dataclass-args", buildDataclassArgsSerializer)
	registerSerializer("dataclass", buildDataclassSerializer)
}

// typedDictSerializer is TypedDictSerializer.
type typedDictSerializer struct{ fieldsSerializer }

func buildTypedDictSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	total, ok := schemaOrConfigBool(ts, schema, config, strTotal, strTypedDictTotal)
	if !ok {
		return nil
	}
	s := &typedDictSerializer{}
	if !s.setMode(ts, schema, config, fieldsTypedDictAllow) {
		return nil
	}
	byAlias, ok := schemaBool(ts, config, strSerializeByAlias)
	if !ok {
		return nil
	}
	fields, ok := schemaReqDict(ts, schema, strFields)
	if !ok || !s.setExtra(ts, schema, config, defs) {
		return nil
	}
	required := func(info Value) (bool, bool) {
		r, ok := schemaBool(ts, info, strRequired)
		return r.or(total.or(true)), ok
	}
	if !s.addFields(ts, fields, config, byAlias, required, defs) || !s.finish(ts, schema, config, defs) {
		return nil
	}
	return s
}

func buildModelFieldsSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	s := &fieldsSerializer{}
	if !s.setMode(ts, schema, config, fieldsModelExtra) {
		return nil
	}
	fields, ok := schemaReqDict(ts, schema, strFields)
	if !ok || !s.setExtra(ts, schema, config, defs) {
		return nil
	}
	byAlias, ok := schemaBool(ts, config, strSerializeByAlias)
	if !ok {
		return nil
	}
	required := func(Value) (bool, bool) { return true, true }
	if !s.addFields(ts, fields, config, byAlias, required, defs) || !s.finish(ts, schema, config, defs) {
		return nil
	}
	return s
}

// setMode sets the mode allow when extra items are allowed.
func (s *fieldsSerializer) setMode(ts *TS, schema, config Value, allow fieldsMode) bool {
	extra, ok := extraBehaviorFrom(ts, schema, config, extraIgnore)
	if extra == extraAllow {
		s.mode = allow
	}
	return ok
}

// setExtra builds the serializer of the extra items.
func (s *fieldsSerializer) setExtra(ts *TS, schema, config Value, defs *serDefinitionsBuilder) bool {
	v, ok := schemaGet(ts, schema, strExtrasSchema)
	if !ok || v.IsNULL() {
		return ok
	}
	if s.mode == fieldsSimpleDict {
		return raiseSchemaError(ts, "extras_schema can only be used if extra_behavior=allow")
	}
	if v, ok = asDict(ts, v); !ok {
		return false
	}
	s.extra = buildSerializer(ts, v, config, defs)
	return s.extra != nil
}

// addFields adds the fields of a dict of names and schemas.
func (s *fieldsSerializer) addFields(ts *TS, fields, config Value, byAlias optBool, required func(info Value) (bool, bool), defs *serDefinitionsBuilder) bool {
	return forEachEntry(ts, fields, func(k, info Value) bool {
		key, ok := newSerKey(ts, k)
		if !ok {
			return false
		}
		if info, ok = asDict(ts, info); !ok {
			return false
		}
		req, ok := required(info)
		if !ok {
			return false
		}
		f, ok := serFieldFrom(ts, info, config, key, key.text, req, byAlias, defs)
		if ok {
			s.insert(f)
		}
		return ok
	})
}

func (s *typedDictSerializer) serialize(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	outer := st.model
	st.model = value
	result := s.fieldsSerializer.serialize(ts, value, w, st)
	st.model = outer
	return result
}

func (s *typedDictSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return s.serialize(ts, value, nil, st)
}

func (s *typedDictSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return st.invalidAsJSONKey(ts, s.getName(), s.getName(), key)
}

func (s *typedDictSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return !s.serialize(ts, value, w, st).IsNULL()
}

func (s *typedDictSerializer) getName() string { return "typed-dict" }

/* ----- model.rs */

// modelSerializer is ModelSerializer.
type modelSerializer struct {
	class      *vm.TypeObject
	serializer typeSerializer
	// fields is the serializer when it is that of model-fields.
	fields        *fieldsSerializer
	fieldFunction bool // isFieldFunction(serializer)
	hasExtra      bool
	rootModel     bool
	name          string
}

func buildModelSerializer(ts *TS, schema, _ Value, defs *serDefinitionsBuilder) typeSerializer {
	// Models ignore the config of what is around them.
	config, ok := schemaDict(ts, schema, strConfig)
	if !ok {
		return nil
	}
	s := &modelSerializer{}
	if s.class, s.serializer, ok = classAndSerializer(ts, schema, config, defs); !ok {
		return nil
	}
	s.fields, _ = s.serializer.(*fieldsSerializer)
	s.fieldFunction = isFieldFunction(s.serializer)
	root, ok := schemaBool(ts, schema, strRootModel)
	if !ok {
		return nil
	}
	s.rootModel = root.or(false)
	if s.name, ok = classNameOf(ts, vm.TypeValue(s.class)); !ok {
		return nil
	}
	extra, ok := extraBehaviorFrom(ts, schema, config, extraIgnore)
	if !ok {
		return nil
	}
	s.hasExtra = extra == extraAllow
	return s
}

// classAndSerializer reads the keys "cls" and "schema".
func classAndSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) (*vm.TypeObject, typeSerializer, bool) {
	cls, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return nil, nil, false
	}
	class, ok := asClass(ts, cls)
	if !ok {
		return nil, nil, false
	}
	s := buildSubSerializer(ts, schema, config, strSchema, defs)
	return class, s, s != nil
}

// isOfClass says whether value is an instance of class: of the class itself
// in a strict check. It is 1 or 0, or -1 with an exception set.
func isOfClass(ts *TS, value Value, class *vm.TypeObject, check serCheck) int {
	if vm.Py_TYPE(value) == class {
		return 1
	}
	if check == serCheckStrict {
		return 0
	}
	return vm.PyObject_IsInstance(ts, value, vm.TypeValue(class))
}

func (s *modelSerializer) serialize(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	if s.rootModel {
		return s.serializeRoot(ts, value, w, st)
	}
	var dict Value
	if st.check == serCheckNone {
		// Everything with a __dict__ will do.
		if vm.PyObject_GetOptionalAttr(ts, value, strDunderDict.value(ts), &dict) < 0 {
			return vm.NULL
		}
	} else {
		switch isOfClass(ts, value, s.class, st.check) {
		case -1:
			return vm.NULL
		case 1:
			if dict = vm.PyObject_GetAttr(ts, value, strDunderDict.value(ts)); dict.IsNULL() {
				return vm.NULL
			}
		}
	}
	if dict.IsNULL() {
		return serFallback(ts, s.name, value, w, st)
	}
	if !vm.PyDict_Check(dict) {
		notInstance(ts, dict, "dict")
		return vm.NULL
	}
	var buf serItems
	var items []vm.DictItem
	masked := false
	if st.extra.excludeUnset {
		// The value of a field that is not set becomes MISSING, which the
		// serializer of the fields leaves out.
		var ok bool
		if items, masked, ok = s.maskUnset(ts, value, dictItems(dict, buf[:0])); !ok {
			return vm.NULL
		}
	}
	extra := vm.NULL
	if s.hasExtra {
		if extra = vm.PyObject_GetAttr(ts, value, strDunderPydanticExtra.value(ts)); extra.IsNULL() {
			return vm.NULL
		}
	}

	outer := st.model
	st.model = value
	var result Value
	if s.fields != nil && s.takesParts(extra) {
		if !masked {
			items = dictItems(dict, buf[:0])
		}
		result = s.fields.serializeItems(ts, value, items, nil, argOpt(extra), w, st)
	} else {
		result = s.serializeInner(ts, dict, items, masked, extra, w, st)
	}
	st.model = outer
	return result
}

// takesParts says whether the serializer of the fields takes the dict and
// extra, which is what __pydantic_extra__ gave or NULL.
func (s *modelSerializer) takesParts(extra Value) bool {
	if s.fields.mode != fieldsModelExtra {
		return extra.IsNULL()
	}
	return !extra.IsNULL() && (vm.Is(extra, vm.Py_None) || vm.PyDict_Check(extra))
}

// serializeInner calls a serializer that needs the value of get_inner_value:
// the dict, whose entries are items if masked is set, or a tuple of it and
// extra.
func (s *modelSerializer) serializeInner(ts *TS, dict Value, items []vm.DictItem, masked bool, extra Value, w *jsonWriter, st *serState) Value {
	inner := dict
	if masked {
		inner = vm.PyDict_New()
		for _, item := range items {
			if vm.PyDict_SetItem(ts, inner, item.Key, item.Value) < 0 {
				return vm.NULL
			}
		}
	}
	if s.hasExtra {
		inner = vm.PyTuple_Pack(inner, extra)
	}
	return serNoInfer(ts, s.serializer, inner, w, st)
}

// maskUnset replaces the values of the items that are not in
// __pydantic_fields_set__ by MISSING. masked is false when there are none.
func (s *modelSerializer) maskUnset(ts *TS, model Value, items []vm.DictItem) (_ []vm.DictItem, masked, ok bool) {
	set := vm.PyObject_GetAttr(ts, model, strDunderPydanticFieldsSet.value(ts))
	if set.IsNULL() {
		return nil, false, false
	}
	if !vm.PySet_Check(set) {
		notInstance(ts, set, "set")
		return nil, false, false
	}
	for i := range items {
		switch vm.PySet_Contains(ts, set, items[i].Key) {
		case -1:
			return nil, false, false
		case 0:
			missing, ok := missingSentinel(ts)
			if !ok {
				return nil, false, false
			}
			items[i].Value, masked = missing, true
		}
	}
	return items, masked, true
}

func (s *modelSerializer) serializeRoot(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	switch isOfClass(ts, value, s.class, st.check) {
	case -1:
		return vm.NULL
	case 0:
		return serFallback(ts, s.name, value, w, st)
	}
	name := strRoot.value(ts)
	root := vm.PyObject_GetAttr(ts, value, name)
	if root.IsNULL() {
		return vm.NULL
	}
	ser := s.serializer
	if st.extra.serializeAsAny && !s.fieldFunction {
		ser = anySerializer{}
	}
	outerModel, outerName := st.model, st.fieldName
	st.model, st.fieldName = value, name
	result := serNoInfer(ts, ser, root, w, st)
	st.model, st.fieldName = outerModel, outerName
	return result
}

func (s *modelSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return s.serialize(ts, value, nil, st)
}

func (s *modelSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	switch allowsKey(ts, key, s.class, strDunderDict, st) {
	case -1:
		return "", false
	case 1:
		return inferJSONKeyKnown(ts, obPydanticSerializable, key, st)
	}
	return st.fallbackKey(ts, s.name, key)
}

// allowsKey is allow_value: outside of a union everything with the attribute
// attr will do.
func allowsKey(ts *TS, value Value, class *vm.TypeObject, attr internedString, st *serState) int {
	if st.check != serCheckNone {
		return isOfClass(ts, value, class, st.check)
	}
	var v Value
	return vm.PyObject_GetOptionalAttr(ts, value, attr.value(ts), &v)
}

func (s *modelSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return !s.serialize(ts, value, w, st).IsNULL()
}

func (s *modelSerializer) getName() string         { return s.name }
func (s *modelSerializer) retryWithLaxCheck() bool { return true }

/* ----- dataclass.rs */

func buildDataclassArgsSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	list, ok := schemaReqList(ts, schema, strFields)
	if !ok {
		return nil
	}
	s := &fieldsSerializer{}
	if !s.setMode(ts, schema, config, fieldsTypedDictAllow) {
		return nil
	}
	byAlias, ok := schemaBool(ts, config, strSerializeByAlias)
	if !ok {
		return nil
	}
	fields := vm.ObjectOf[vm.ListObject](list)
	for i := 0; i < len(fields.ObItem); i++ {
		info, ok := asDict(ts, fields.ObItem[i])
		if !ok {
			return nil
		}
		name, ok := schemaReq(ts, info, strName)
		if !ok {
			return nil
		}
		key, ok := newSerKey(ts, name)
		if !ok {
			return nil
		}
		initOnly, ok := schemaBool(ts, info, strInitOnly)
		if !ok {
			return nil
		}
		if initOnly == optTrue {
			continue
		}
		f, ok := serFieldFrom(ts, info, config, key, fmt.Sprint(i), true, byAlias, defs)
		if !ok {
			return nil
		}
		s.insert(f)
	}
	if !s.finish(ts, schema, config, defs) {
		return nil
	}
	return s
}

// dataclassSerializer is DataclassSerializer.
type dataclassSerializer struct {
	class      *vm.TypeObject
	serializer typeSerializer
	names      []Value // the strs of the fields
	name       string
}

func buildDataclassSerializer(ts *TS, schema, _ Value, defs *serDefinitionsBuilder) typeSerializer {
	config, ok := schemaDict(ts, schema, strConfig)
	if !ok {
		return nil
	}
	s := &dataclassSerializer{names: []Value{}}
	if s.class, s.serializer, ok = classAndSerializer(ts, schema, config, defs); !ok {
		return nil
	}
	list, ok := schemaReqList(ts, schema, strFields)
	if !ok {
		return nil
	}
	for _, name := range vm.ObjectOf[vm.ListObject](list).ObItem {
		if !vm.PyUnicode_Check(name) {
			notInstance(ts, name, "str")
			return nil
		}
		s.names = append(s.names, name)
	}
	if s.name, ok = classNameOf(ts, vm.TypeValue(s.class)); !ok {
		return nil
	}
	return s
}

func (s *dataclassSerializer) serialize(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	switch allowsKey(ts, value, s.class, strDunderDataclassFields, st) {
	case -1:
		return vm.NULL
	case 0:
		return serFallback(ts, s.name, value, w, st)
	}
	outer := st.model
	st.model = value
	var result Value
	if fields, ok := s.serializer.(*fieldsSerializer); ok {
		result = fields.serializeItems(ts, value, nil, s.names, vm.NULL, w, st)
	} else if inner := s.innerValue(ts, value); !inner.IsNULL() {
		result = serNoInfer(ts, s.serializer, inner, w, st)
	}
	st.model = outer
	return result
}

// innerValue is get_inner_value: the dict of the fields.
func (s *dataclassSerializer) innerValue(ts *TS, value Value) Value {
	dict := vm.PyDict_New()
	for _, name := range s.names {
		v := vm.PyObject_GetAttr(ts, value, name)
		if v.IsNULL() || vm.PyDict_SetItem(ts, dict, name, v) < 0 {
			return vm.NULL
		}
	}
	return dict
}

func (s *dataclassSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return s.serialize(ts, value, nil, st)
}

func (s *dataclassSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	switch allowsKey(ts, key, s.class, strDunderDataclassFields, st) {
	case -1:
		return "", false
	case 1:
		return inferJSONKeyKnown(ts, obDataclass, key, st)
	}
	return st.fallbackKey(ts, s.name, key)
}

func (s *dataclassSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return !s.serialize(ts, value, w, st).IsNULL()
}

func (s *dataclassSerializer) getName() string         { return s.name }
func (s *dataclassSerializer) retryWithLaxCheck() bool { return true }
