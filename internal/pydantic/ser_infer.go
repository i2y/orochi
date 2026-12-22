// Translates pydantic-core's src/serializers/infer.rs: the serialization of a
// value by its type.

package pydantic

import (
	"math"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- infer_to_python */

// inferToPython is infer_to_python: NULL means that an exception is set.
func inferToPython(ts *TS, value Value, st *serState) Value {
	return inferToPythonKnown(ts, st.extra.lookup.typeOf(ts, value), value, st)
}

// inferToPythonKnown is infer_to_python_known.
func inferToPythonKnown(ts *TS, ob obType, value Value, st *serState) Value {
	json := st.extra.mode == serModeJSON
	if ob.isLeaf() {
		if json && st.guard.atDepthLimit() {
			raiseRecursion(ts, recursionDepth)
			return vm.NULL
		}
		return value
	}
	if ob == obFloat && !json {
		return value
	}
	if vm.X_Py_CheckVisit(ts) {
		return vm.NULL
	}
	if e := st.guard.enter(value, inferNode); e != recursionOK {
		if json {
			raiseRecursion(ts, e)
			return vm.NULL
		}
		return value
	}
	var result Value
	if json {
		result = inferToJSONable(ts, ob, value, st)
	} else {
		result = inferToObject(ts, ob, value, st)
	}
	st.guard.leave(value, inferNode)
	return result
}

// strOrNull makes the str s, or returns NULL when ok is false.
func strOrNull(s string, ok bool) Value {
	if !ok {
		return vm.NULL
	}
	return vm.PyUnicode_FromString(s)
}

// inferToJSONable is infer_to_python_known in the mode "json" for the types
// that are no leaves.
func inferToJSONable(ts *TS, ob obType, value Value, st *serState) Value {
	switch ob {
	case obIntSubclass:
		if n := exactInt(ts, value); !n.IsNULL() {
			return n
		}
		setError(ts, vm.PyExc_TypeError, "Expected int, got "+safeRepr(ts, value))
		return vm.NULL
	case obFloat, obFloatSubclass:
		f, ok := extractF64(ts, value)
		switch {
		case !ok:
			return vm.NULL
		case isInfNan(f) && st.config.infNan == infNanNull:
			return vm.Py_None
		case ob == obFloat:
			return value
		}
		return vm.PyFloat_FromDouble(f)
	case obDecimal, obFraction:
		return vm.PyUnicode_FromString(displayObject(ts, value))
	case obStrSubclass:
		return strOrNull(extractStr(ts, value))
	case obBytes, obBytearray:
		b, ok := bytesLikeOf(ts, ob, value)
		if !ok {
			return vm.NULL
		}
		return strOrNull(st.config.bytes.text(ts, b))
	case obTuple, obList, obSet, obFrozenset, obDeque, obGenerator:
		var out seqOut
		if !inferSequence(ts, ob, value, &out, st) {
			return vm.NULL
		}
		return out.list()
	case obDict, obCounter, obFrozendict, obOrderedDict:
		return inferPairs(ts, ob, value, nil, st)
	case obDatetime, obDate, obTime:
		return st.config.temporal.toPython(ts, temporalKindOf(ob), value)
	case obTimedelta:
		return st.config.timedelta.toPython(ts, kindTimedelta, value)
	case obUrl, obMultiHostUrl, obPath, obIpv4Address, obIpv6Address, obIpv4Network, obIpv6Network:
		return serViaStr(ts, value, nil)
	case obUuid:
		return strOrNull(uuidText(ts, value))
	case obPydanticSerializable:
		return serPydanticSerializable(ts, value, nil, st)
	case obDataclass:
		return inferDataclass(ts, value, nil, st)
	case obEnum:
		v := vm.PyObject_GetAttr(ts, value, strValue.value(ts))
		if v.IsNULL() {
			return vm.NULL
		}
		return inferToPython(ts, v, st)
	case obComplex:
		return strOrNull(complexText(ts, value))
	case obPattern:
		return serPattern(ts, value, nil)
	}
	// Unknown
	switch {
	case !st.extra.fallback.IsNULL():
		next := vm.PyObject_CallOneArg(ts, st.extra.fallback, value)
		if next.IsNULL() {
			return vm.NULL
		}
		return inferToPython(ts, next, st)
	case st.extra.serializeUnknown:
		return vm.PyUnicode_FromString(unknownText(ts, value))
	}
	raiseUnknownType(ts, value)
	return vm.NULL
}

// inferToObject is infer_to_python_known in the other modes, which keep most
// objects.
func inferToObject(ts *TS, ob obType, value Value, st *serState) Value {
	switch ob {
	case obTuple, obList, obSet, obFrozenset, obDeque:
		var out seqOut
		if !inferSequence(ts, ob, value, &out, st) {
			return vm.NULL
		}
		switch ob {
		case obTuple:
			return out.tuple()
		case obList:
			return out.list()
		case obDeque:
			maxlen, ok := dequeMaxlen(ts, value)
			if !ok {
				return vm.NULL
			}
			return newDeque(ts, out.list(), maxlen)
		}
		return out.set(ts, ob == obFrozenset)
	case obDict:
		return inferPairs(ts, ob, value, nil, st)
	case obFrozendict, obOrderedDict, obCounter:
		dict := inferPairs(ts, ob, value, nil, st)
		if dict.IsNULL() {
			return vm.NULL
		}
		return newMapping(ts, st, ob, dict)
	case obPydanticSerializable:
		return serPydanticSerializable(ts, value, nil, st)
	case obDataclass:
		return inferDataclass(ts, value, nil, st)
	case obGenerator:
		if !castIterator(ts, value) {
			return vm.NULL
		}
		return newSerializationIterator(ts, value, anySerializer{}, nil, st)
	case obComplex:
		if !vm.PyComplex_Check(value) {
			notInstance(ts, value, "complex")
			return vm.NULL
		}
	case obFraction:
		return vm.PyUnicode_FromString(displayObject(ts, value))
	case obUnknown:
		if !st.extra.fallback.IsNULL() {
			next := vm.PyObject_CallOneArg(ts, st.extra.fallback, value)
			if next.IsNULL() {
				return vm.NULL
			}
			return inferToPython(ts, next, st)
		}
	}
	return value
}

func isInfNan(f float64) bool { return f != f || math.IsInf(f, 0) }

// temporalKindOf returns the kind for obDatetime, obDate and obTime.
func temporalKindOf(ob obType) temporalKind {
	switch ob {
	case obDate:
		return kindDate
	case obTime:
		return kindTime
	}
	return kindDatetime
}

// castIterator is cast::<PyIterator>: it raises TypeError unless v is one.
func castIterator(ts *TS, v Value) bool {
	if !vm.PyIter_Check(v) {
		notInstance(ts, v, "Iterator")
		return false
	}
	return true
}

// inferSequence serializes the items of value, which has one of the types with
// items but no keys, to out.
func inferSequence(ts *TS, ob obType, value Value, out *seqOut, st *serState) bool {
	switch ob {
	case obList:
		if !vm.PyList_Check(value) {
			notInstance(ts, value, "list")
			return false
		}
		return serSequence(ts, value, anySerializer{}, nil, out, st)
	case obTuple:
		if !vm.PyTuple_Check(value) {
			notInstance(ts, value, "tuple")
			return false
		}
		return serSequence(ts, value, anySerializer{}, nil, out, st)
	case obSet, obFrozenset:
		if ob == obSet && !vm.PySet_Check(value) {
			notInstance(ts, value, "set")
			return false
		}
		if ob == obFrozenset && !vm.PyFrozenSet_Check(value) {
			notInstance(ts, value, "frozenset")
			return false
		}
		old := st.incEx
		st.incEx = incEx{}
		ok := serSet(ts, value, anySerializer{}, out, st)
		st.incEx = old
		return ok
	case obDeque:
		length := vm.PyObject_Size(ts, value)
		if length < 0 {
			return false
		}
		it := vm.PyObject_GetIter(ts, value)
		return !it.IsNULL() && serIterator(ts, it, length, length, anySerializer{}, nil, out, st)
	}
	// Generator
	if !castIterator(ts, value) {
		return false
	}
	it := vm.PyObject_GetIter(ts, value)
	return !it.IsNULL() && serIterator(ts, it, -1, -1, anySerializer{}, nil, out, st)
}

/* ----- infer_serialize */

// inferSerialize is infer_serialize: it writes value to w. false means that an
// exception is set, or that w has an error message.
func inferSerialize(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return inferSerializeKnown(ts, st.extra.lookup.typeOf(ts, value), value, w, st)
}

// inferSerializeKnown is infer_serialize_known.
func inferSerializeKnown(ts *TS, ob obType, value Value, w *jsonWriter, st *serState) bool {
	if ob.isLeaf() {
		if st.guard.atDepthLimit() {
			return inferRecursion(ts, recursionDepth, w, st)
		}
		switch ob {
		case obNone:
			w.null()
		case obBool:
			w.bool(vm.Is(value, vm.Py_True))
		case obInt:
			w.pyInt(value)
		default:
			return w.pyStr(ts, value)
		}
		return true
	}
	if ob == obFloat && !st.guard.atDepthLimit() && vm.PyFloat_CheckExact(value) {
		// A float is in no cycle, so the guard has nothing to remember.
		st.config.infNan.write(w, vm.PyFloat_AS_DOUBLE(value))
		return true
	}
	if vm.X_Py_CheckVisit(ts) {
		return false
	}
	if e := st.guard.enter(value, inferNode); e != recursionOK {
		return inferRecursion(ts, e, w, st)
	}
	ok := inferSerializeUnguarded(ts, ob, value, w, st)
	st.guard.leave(value, inferNode)
	return ok
}

// inferRecursion is on_recursion_error.
func inferRecursion(ts *TS, e recursionError, w *jsonWriter, st *serState) bool {
	if st.extra.serializeUnknown {
		w.str("...")
		return true
	}
	raiseRecursion(ts, e)
	return false
}

// inferSerializeUnguarded is infer_serialize_known_unguarded for the types that
// are no leaves.
func inferSerializeUnguarded(ts *TS, ob obType, value Value, w *jsonWriter, st *serState) bool {
	switch ob {
	case obIntSubclass:
		n := exactInt(ts, value)
		if n.IsNULL() {
			setError(ts, vm.PyExc_TypeError, "Expected int, got "+displayObject(ts, vm.TypeValue(vm.Py_TYPE(value))))
			return false
		}
		w.pyInt(n)
		return true
	case obComplex:
		return w.strOK(complexText(ts, value))
	case obFloat, obFloatSubclass:
		f, ok := extractF64(ts, value)
		if ok {
			st.config.infNan.write(w, f)
		}
		return ok
	case obDecimal, obFraction:
		w.str(displayObject(ts, value))
		return true
	case obStrSubclass:
		if !vm.PyUnicode_Check(value) {
			notInstance(ts, value, "str")
			return false
		}
		return w.pyStr(ts, value)
	case obBytes, obBytearray:
		b, ok := bytesLikeOf(ts, ob, value)
		return ok && st.config.bytes.write(w, b)
	case obDict, obCounter, obFrozendict, obOrderedDict:
		return !inferPairs(ts, ob, value, w, st).IsNULL()
	case obList, obTuple, obSet, obFrozenset, obDeque, obGenerator:
		out := seqOut{w: w}
		return inferSequence(ts, ob, value, &out, st)
	case obDatetime, obDate, obTime:
		return st.config.temporal.write(ts, temporalKindOf(ob), value, w)
	case obTimedelta:
		return st.config.timedelta.write(ts, kindTimedelta, value, w)
	case obUrl, obMultiHostUrl, obPath, obIpv4Address, obIpv6Address, obIpv4Network, obIpv6Network:
		return !serViaStr(ts, value, w).IsNULL()
	case obPydanticSerializable:
		return !serPydanticSerializable(ts, value, w, st).IsNULL()
	case obDataclass:
		return !inferDataclass(ts, value, w, st).IsNULL()
	case obUuid:
		return w.strOK(uuidText(ts, value))
	case obEnum:
		v := vm.PyObject_GetAttr(ts, value, strValue.value(ts))
		return !v.IsNULL() && inferSerialize(ts, v, w, st)
	case obPattern:
		return !serPattern(ts, value, w).IsNULL()
	}
	// Unknown
	switch {
	case !st.extra.fallback.IsNULL():
		next := vm.PyObject_CallOneArg(ts, st.extra.fallback, value)
		return !next.IsNULL() && inferSerialize(ts, next, w, st)
	case st.extra.serializeUnknown:
		w.str(unknownText(ts, value))
		return true
	}
	return w.fail(serializationErrMarker + unknownTypeText(ts, value))
}

func unknownTypeText(ts *TS, value Value) string {
	return "Unable to serialize unknown type: " + safeRepr(ts, vm.TypeValue(vm.Py_TYPE(value)))
}

// raiseUnknownType raises unknown_type_error.
func raiseUnknownType(ts *TS, value Value) { raiseSerializationError(ts, unknownTypeText(ts, value)) }

// unknownText is serialize_unknown.
func unknownText(ts *TS, value Value) string {
	if s := vm.PyObject_Str(ts, value); !s.IsNULL() {
		return toStringLossy(s)
	}
	vm.X_PyErr_Clear(ts)
	if name := vm.PyType_GetQualName(ts, vm.Py_TYPE(value)); !name.IsNULL() {
		return "<Unserializable " + toStringLossy(name) + " object>"
	}
	vm.X_PyErr_Clear(ts)
	return "<Unserializable object>"
}

/* ----- infer_json_key */

// inferJSONKey is infer_json_key: the text of key as the key of a JSON object.
// false means that an exception is set.
func inferJSONKey(ts *TS, key Value, st *serState) (string, bool) {
	return inferJSONKeyKnown(ts, st.extra.lookup.typeOf(ts, key), key, st)
}

// inferJSONKeyKnown is infer_json_key_known.
func inferJSONKeyKnown(ts *TS, ob obType, key Value, st *serState) (string, bool) {
	switch ob {
	case obStr, obStrSubclass:
		return extractStr(ts, key)
	case obNone:
		return "None", true
	case obInt, obIntSubclass, obUrl, obMultiHostUrl, obPath,
		obIpv4Address, obIpv6Address, obIpv4Network, obIpv6Network:
		return strLossy(ts, key)
	case obFloat, obFloatSubclass:
		f, ok := extractF64(ts, key)
		if !ok {
			return "", false
		}
		if isInfNan(f) && st.config.infNan == infNanNull {
			return "None", true
		}
		return strLossy(ts, key)
	case obDecimal, obFraction:
		return displayObject(ts, key), true
	case obBool:
		return boolJSONKey(ts, key), true
	case obBytes, obBytearray:
		b, ok := bytesLikeOf(ts, ob, key)
		if !ok {
			return "", false
		}
		return st.config.bytes.text(ts, b)
	case obDatetime, obDate, obTime:
		return st.config.temporal.jsonKey(ts, temporalKindOf(ob), key)
	case obTimedelta:
		return st.config.timedelta.jsonKey(ts, kindTimedelta, key)
	case obUuid:
		return uuidText(ts, key)
	case obDataclass, obPydanticSerializable:
		// The instance must be hashable.
		if vm.PyObject_Hash(ts, key) == -1 {
			return "", false
		}
		return strLossy(ts, key)
	case obComplex:
		return complexText(ts, key)
	case obPattern:
		pattern := vm.PyObject_GetAttr(ts, key, strPattern.value(ts))
		if pattern.IsNULL() {
			return "", false
		}
		return strLossy(ts, pattern)
	case obList, obSet, obFrozenset, obDeque, obDict, obFrozendict, obOrderedDict, obCounter, obGenerator:
		setError(ts, vm.PyExc_TypeError, "`"+ob.String()+"` not valid as object key")
		return "", false
	}

	// orochi: the crate has no guard for keys that hold others, and crashes
	// where the stack ends.
	if vm.Py_EnterRecursiveCall(ts, " while serializing a key") != 0 {
		return "", false
	}
	defer vm.Py_LeaveRecursiveCall(ts)
	switch ob {
	case obTuple:
		if !vm.PyTuple_Check(key) {
			notInstance(ts, key, "tuple")
			return "", false
		}
		var keys keyBuilder
		for _, item := range vm.ObjectOf[vm.TupleObject](key).ObItem {
			if vm.X_Py_CheckVisit(ts) || !keys.pushOK(inferJSONKey(ts, item, st)) {
				return "", false
			}
		}
		return keys.String(), true
	case obEnum:
		v := vm.PyObject_GetAttr(ts, key, strValue.value(ts))
		if v.IsNULL() {
			return "", false
		}
		return inferJSONKey(ts, v, st)
	}
	// Unknown
	switch {
	case !st.extra.fallback.IsNULL():
		next := vm.PyObject_CallOneArg(ts, st.extra.fallback, key)
		if next.IsNULL() {
			return "", false
		}
		return inferJSONKey(ts, next, st)
	case st.extra.serializeUnknown:
		return unknownText(ts, key), true
	}
	raiseUnknownType(ts, key)
	return "", false
}

// strLossy is v.str()?.to_string_lossy(), and to_str_json_key.
func strLossy(ts *TS, v Value) (string, bool) {
	s := vm.PyObject_Str(ts, v)
	if s.IsNULL() {
		return "", false
	}
	return toStringLossy(s), true
}

// keyBuilder is KeyBuilder: the text of a tuple as a key.
type keyBuilder struct {
	b    strings.Builder
	some bool
}

// pushOK adds the text of an item, and returns ok.
func (k *keyBuilder) pushOK(s string, ok bool) bool {
	if ok {
		if k.some {
			k.b.WriteByte(',')
		}
		k.some = true
		k.b.WriteString(s)
	}
	return ok
}

func (k *keyBuilder) String() string { return k.b.String() }

/* ----- objects with serializers of their own */

// pydanticSerializerOf is get_pydantic_serializer: the SchemaSerializer that
// the class of value has, or nil when it has none. A class that is not complete
// has an object in its place whose rebuild() completes it.
func pydanticSerializerOf(ts *TS, value Value) (*schemaSerializerObject, bool) {
	var own Value
	if vm.PyObject_GetOptionalAttr(ts, value, strDunderPydanticSerializer.value(ts), &own) < 0 {
		return nil, false
	}
	if own.IsNULL() {
		return nil, true
	}
	exact := class(ts, classSchemaSerializer)
	if vm.Py_TYPE(own) == exact {
		return vm.ObjectOf[schemaSerializerObject](own), true
	}
	switch vm.PyObject_HasAttrWithError(ts, own, strRebuild.value(ts)) {
	case -1:
		return nil, false
	case 1:
		// The call comes from anywhere, so no frame has the names of the
		// class: parent_namespace_depth is 0.
		rebuild := vm.PyObject_GetAttr(ts, own, strRebuild.value(ts))
		if rebuild.IsNULL() {
			return nil, false
		}
		kwargs := vm.PyDict_New()
		if vm.PyDict_SetItem(ts, kwargs, strParentNamespaceDepth.value(ts), vm.MakeInt(0)) < 0 {
			return nil, false
		}
		rebuilt := vm.PyObject_VectorcallDict(ts, rebuild, nil, vm.ObjectOf[vm.DictObject](kwargs))
		if rebuilt.IsNULL() {
			return nil, false
		}
		if !vm.Is(rebuilt, vm.Py_None) {
			own = rebuilt
		}
	}
	if vm.Py_TYPE(own) != exact {
		notInstance(ts, own, "SchemaSerializer")
		return nil, false
	}
	return vm.ObjectOf[schemaSerializerObject](own), true
}

// serPydanticSerializable is serialize_pydantic_serializable.
func serPydanticSerializable(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	own, ok := pydanticSerializerOf(ts, value)
	switch {
	case !ok:
		return vm.NULL
	case own == nil:
		raiseUnknownType(ts, value)
		return vm.NULL
	}
	return callPydanticSerializer(ts, own, value, w, st)
}

// callPydanticSerializer is call_pydantic_serializer.
func callPydanticSerializer(ts *TS, own *schemaSerializerObject, value Value, w *jsonWriter, st *serState) Value {
	old := st.config
	st.config = own.config
	// With serialize_as_any the other functions would come back here.
	result := vm.NULL
	if vm.X_Py_EnterTreeCall(ts, whileSerializing) == 0 {
		result = serNoInfer(ts, own.serializer, value, w, st)
		vm.Py_LeaveRecursiveCall(ts)
	}
	st.config = old
	return result
}

// serPattern is serialize_pattern.
func serPattern(ts *TS, value Value, w *jsonWriter) Value {
	pattern := vm.PyObject_GetAttr(ts, value, strPattern.value(ts))
	if pattern.IsNULL() {
		return vm.NULL
	}
	return serViaStr(ts, pattern, w)
}

// serViaStr is serialize_via_str.
func serViaStr(ts *TS, value Value, w *jsonWriter) Value {
	s := vm.PyObject_Str(ts, value)
	if s.IsNULL() {
		return vm.NULL
	}
	return serStr(ts, s, w)
}

/* ----- serialize_pairs */

// inferPairs is serialize_pairs for a value of one of the types with keys: a
// dict, or JSON.
func inferPairs(ts *TS, ob obType, value Value, w *jsonWriter, st *serState) Value {
	var pairs serPairs
	switch {
	case ob == obOrderedDict:
		if !castMapping(ts, value) || !pairs.fromItems(ts, value) {
			return vm.NULL
		}
	case ob == obFrozendict && !vm.PyFrozenDict_Check(value):
		notInstance(ts, value, "frozendict")
		return vm.NULL
	case ob != obFrozendict && !vm.PyDict_Check(value):
		notInstance(ts, value, "dict")
		return vm.NULL
	default:
		pairs.dict = newSerDictIter(ts, value)
	}
	return serMapping(ts, &pairs, anySerializer{}, anySerializer{}, nil, newSerMap(w, pairs.dict.size), true, st)
}

// dataclassFieldSlot holds dataclasses._FIELD.
var dataclassFieldSlot = vm.NewInterpSlot[Value]()

// inferDataclass is infer_serialize_dataclass: the fields that
// dataclasses.fields() gives, each by the type of its value.
func inferDataclass(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	fields := vm.PyObject_GetAttr(ts, value, strDunderDataclassFields.value(ts))
	if fields.IsNULL() {
		return vm.NULL
	}
	if _, ok := asDict(ts, fields); !ok {
		return vm.NULL
	}
	marker, ok := importSlot(ts, dataclassFieldSlot, "dataclasses", "_FIELD")
	if !ok {
		return vm.NULL
	}
	pairs := serPairs{dict: newSerDictIter(ts, fields), dataclass: value, marker: marker}
	return serMapping(ts, &pairs, anySerializer{}, anySerializer{}, nil, newSerMap(w, pairs.dict.size), true, st)
}
