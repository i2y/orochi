// Translates pydantic-core's src/serializers/type_serializers/function.rs: the
// serializers that call functions, and what these get.

package pydantic

import (
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	// Nothing but a function in "serialization" changes how a value is written,
	// not one that validates.
	for _, typ := range [...]string{"function-before", "function-after", "function-wrap"} {
		registerSerializer(typ, func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
			return buildSubSerializer(ts, schema, config, strSchema, defs)
		})
	}
	registerSingleton("function-plain", anySerializer{})
}

// functionSerializer is FunctionPlainSerializer and FunctionWrapSerializer.
type functionSerializer struct {
	function     Value
	name         string
	functionName string
	returns      typeSerializer
	// inner is the serializer inside of a wrap function, and else
	// fallback_serializer, which is nil when the function is always used.
	inner             typeSerializer
	whenUsed          whenUsed
	isFieldSerializer bool
	infoArg           bool
	wrap              bool
}

// newFunctionSerializer reads what both kinds have in common. schema is the
// whole schema, whose "serialization" is the schema of the function.
func newFunctionSerializer(ts *TS, schema Value) (s *functionSerializer, ser Value, ok bool) {
	s = &functionSerializer{}
	if ser, ok = schemaReqDict(ts, schema, strSerialization); !ok {
		return nil, ser, false
	}
	if s.function, ok = schemaReq(ts, ser, strFunction); !ok {
		return nil, ser, false
	}
	isField, ok := schemaBool(ts, ser, strIsFieldSerializer)
	if !ok {
		return nil, ser, false
	}
	info, ok := schemaBool(ts, ser, strInfoArg)
	if !ok {
		return nil, ser, false
	}
	s.isFieldSerializer, s.infoArg = isField.or(false), info.or(false)
	s.functionName, ok = functionName(ts, s.function)
	return s, ser, ok
}

func buildFunctionPlainSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	s, ser, ok := newFunctionSerializer(ts, schema)
	if !ok {
		return nil
	}
	if s.returns = buildSubSerializerOrAny(ts, ser, config, strReturnSchema, defs); s.returns == nil {
		return nil
	}
	if s.whenUsed, ok = whenUsedFrom(ts, ser, usedAlways); !ok {
		return nil
	}
	if s.whenUsed != usedAlways {
		outer := copyOuterSchema(ts, schema)
		if outer.IsNULL() {
			return nil
		}
		if s.inner = buildSerializer(ts, outer, config, defs); s.inner == nil {
			return nil
		}
	}
	s.name = "plain_function[" + s.functionName + "]"
	return s
}

func buildFunctionWrapSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	s, ser, ok := newFunctionSerializer(ts, schema)
	if !ok {
		return nil
	}
	s.wrap = true
	inner, ok := schemaDict(ts, ser, strSchema)
	if !ok {
		return nil
	}
	if inner.IsNULL() {
		if inner = copyOuterSchema(ts, schema); inner.IsNULL() {
			return nil
		}
	}
	if s.inner = buildSerializer(ts, inner, config, defs); s.inner == nil {
		return nil
	}
	if s.returns = buildSubSerializerOrAny(ts, ser, config, strReturnSchema, defs); s.returns == nil {
		return nil
	}
	s.name = "wrap_function[" + s.functionName + ", " + s.inner.getName() + "]"
	if s.whenUsed, ok = whenUsedFrom(ts, ser, usedAlways); !ok {
		return nil
	}
	return s
}

// copyOuterSchema is copy_outer_schema: the schema without "serialization",
// and without "ref", which is a definition already.
func copyOuterSchema(ts *TS, schema Value) Value {
	schema = vm.PyDict_Copy(ts, schema)
	if schema.IsNULL() || vm.PyDict_DelItem(ts, schema, strSerialization.value(ts)) < 0 {
		return vm.NULL
	}
	switch vm.PyDict_Contains(ts, schema, strRef.value(ts)) {
	case -1:
		vm.X_PyErr_Clear(ts)
	case 1:
		if vm.PyDict_DelItem(ts, schema, strRef.value(ts)) < 0 {
			vm.X_PyErr_Clear(ts)
		}
	}
	return schema
}

// call calls the function with value. used is false when value goes to the
// inner serializer instead, and result is NULL when an exception is set.
func (s *functionSerializer) call(ts *TS, value Value, st *serState) (result Value, used bool) {
	if !s.whenUsed.shouldUse(value, st.extra.mode == serModeJSON) {
		return value, false
	}
	var buf [4]Value
	args := buf[:0]
	handler := vm.NULL
	if s.wrap {
		if handler = newSerializationCallable(ts, s.inner, st); handler.IsNULL() {
			return vm.NULL, true
		}
	}
	if s.isFieldSerializer {
		if st.model.IsNULL() {
			kind := "plain"
			if s.wrap {
				kind = "wrap"
			}
			setError(ts, vm.PyExc_RuntimeError, "Function "+kind+" serializer expected to be run inside the context of a model field but no model was found")
			return vm.NULL, true
		}
		args = append(args, st.model)
	}
	args = append(args, value)
	if s.wrap {
		args = append(args, handler)
	}
	if s.infoArg {
		info := newSerializationInfo(ts, st, s.isFieldSerializer)
		if info.IsNULL() {
			return vm.NULL, true
		}
		args = append(args, info)
	}
	return vm.PyObject_Vectorcall(ts, s.function, args, nil), true
}

// onError is on_error: it handles the exception of the function. When it
// returns true, the value is to be inferred.
func (s *functionSerializer) onError(ts *TS, st *serState) bool {
	exc := vm.PyErr_GetRaisedException(ts)
	switch {
	case isInstanceOf(ts, exc, classPydanticSerializationUnexpectedValue):
		if st.check != serCheckNone {
			vm.PyErr_SetRaisedException(ts, exc)
			return false
		}
		u := vm.ObjectOf[unexpectedValueObject](exc).unexpectedValue
		st.warnings.register(&u)
		return true
	case isInstanceOf(ts, exc, classPydanticSerializationError):
		return raiseSerializationError(ts, vm.ObjectOf[serializationErrorObject](exc).message)
	case vm.PyType_IsSubtype(vm.Py_TYPE(exc), vm.PyExc_RecursionError):
		return raiseSerializationError(ts, "Error calling function `"+s.functionName+"`: RecursionError")
	}
	vm.PyErr_SetRaisedException(ts, exc)
	raiseSerializationError(ts, "Error calling function `"+s.functionName+"`: "+takeErrorText(ts))
	if raised := vm.PyErr_GetRaisedException(ts); !raised.IsNULL() {
		vm.PyException_SetCause(raised, exc)
		vm.PyErr_SetRaisedException(ts, raised)
	}
	return false
}

// next returns the serializer for the result of call. The function has
// filtered its result already: include and exclude are for the inner
// serializer alone.
func (s *functionSerializer) next(used bool, st *serState) typeSerializer {
	if used {
		st.incEx = incEx{}
		return s.returns
	}
	return s.inner
}

func (s *functionSerializer) toPython(ts *TS, value Value, st *serState) Value {
	v, used := s.call(ts, value, st)
	if v.IsNULL() {
		if !s.onError(ts, st) {
			return vm.NULL
		}
		return inferToPython(ts, value, st)
	}
	given := st.incEx
	v = serToPython(ts, s.next(used, st), v, st)
	st.incEx = given
	return v
}

func (s *functionSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	v, used := s.call(ts, key, st)
	if v.IsNULL() {
		if !s.onError(ts, st) {
			return "", false
		}
		return inferJSONKey(ts, key, st)
	}
	given := st.incEx
	text, ok := serJSONKey(ts, s.next(used, st), v, st)
	st.incEx = given
	return text, ok
}

func (s *functionSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	v, used := s.call(ts, value, st)
	if v.IsNULL() {
		return s.onError(ts, st) && inferSerialize(ts, value, w, st)
	}
	given := st.incEx
	ok := serToJSON(ts, s.next(used, st), v, w, st)
	st.incEx = given
	return ok
}

func (s *functionSerializer) getName() string { return s.name }

func (s *functionSerializer) retryWithLaxCheck() bool {
	return s.inner != nil && s.inner.retryWithLaxCheck() || s.returns.retryWithLaxCheck()
}

/* ----- SerializationCallable */

// serializationCallableObject is SerializationCallable, the handler of a wrap
// function.
type serializationCallableObject struct {
	vm.Object
	serializer typeSerializer
	state      *serState
	// borrowed is set during a call, in which another one fails, as pyo3 has it.
	borrowed bool
}

func newSerializationCallable(ts *TS, s typeSerializer, st *serState) Value {
	v := vm.PyType_GenericAlloc(ts, class(ts, classSerializationCallable), 0)
	if !v.IsNULL() {
		o := vm.ObjectOf[serializationCallableObject](v)
		o.serializer, o.state = s, st.owned()
	}
	return v
}

func (o *serializationCallableObject) call(ts *TS, value, indexKey Value) Value {
	st := o.state.owned()
	if !indexKey.IsNULL() {
		next, r := filterIndexKey(ts, indexKey, st)
		switch r {
		case filterError:
			return vm.NULL
		case filterOmit:
			vm.PyErr_SetNone(ts, class(ts, classPydanticOmit))
			return vm.NULL
		}
		st.incEx = next
	}
	// The function is part of the type inside: nothing is inferred here.
	v := o.serializer.toPython(ts, value, st)
	if v.IsNULL() || !st.warnings.finalCheck(ts) {
		return vm.NULL
	}
	return v
}

// filterIndexKey says what include and exclude want for the argument
// index_key.
func filterIndexKey(ts *TS, key Value, st *serState) (incEx, filterResult) {
	if index, ok := extractUsize(ts, key); ok {
		filter := newSeqFilter(nil, st, -1)
		return filter.index(ts, index)
	}
	vm.X_PyErr_Clear(ts)
	if vm.PyUnicode_Check(key) || vm.PyLong_Check(key) {
		return (*schemaFilter)(nil).keyFilter(ts, key, st.incEx)
	}
	setError(ts, vm.PyExc_TypeError, "'index_key' is expected to be an integer or a string, got '"+safeRepr(ts, key)+"'")
	return incEx{}, filterError
}

var serializationCallableArgs = signature{
	function: "SerializationCallable.__call__", positional: []string{"value", "index_key"}, required: 1,
}

func init() {
	repr := func(ts *TS, self Value) Value {
		o := vm.ObjectOf[serializationCallableObject](self)
		if o.borrowed {
			setError(ts, vm.PyExc_RuntimeError, "Already mutably borrowed")
			return vm.NULL
		}
		return vm.PyUnicode_FromString("SerializationCallable(serializer=" + o.serializer.getName() + ")")
	}
	registerClass(classSerializationCallable, &classSpec{
		name:      "SerializationCallable",
		basicsize: 432,
		layout:    vm.LayoutOf[serializationCallableObject](0),
		slots: func(t *vm.TypeObject) {
			t.TpRepr, t.TpStr = repr, repr
			t.TpCall = func(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
				var a [2]Value
				if !serializationCallableArgs.parse(ts, args, kwnames, a[:]) {
					return vm.NULL
				}
				o := vm.ObjectOf[serializationCallableObject](self)
				if o.borrowed {
					setError(ts, vm.PyExc_RuntimeError, "Already borrowed")
					return vm.NULL
				}
				o.borrowed = true
				defer endBorrow(ts, &o.borrowed)
				return o.call(ts, a[0], argOpt(a[1]))
			}
		},
	})
}

/* ----- SerializationInfo */

// serializationInfoObject is SerializationInfo.
type serializationInfoObject struct {
	vm.Object
	incEx
	context   Value // or NULL
	fieldName Value // a str, or NULL
	mode      Value // a str

	byAlias                  optBool
	excludeUnset             bool
	excludeDefaults          bool
	excludeNone              bool
	excludeComputedFields    bool
	roundTrip                bool
	serializeAsAny           bool
	polymorphicSerialization optBool
	json                     bool
}

// newSerializationInfo is SerializationInfo::new.
func newSerializationInfo(ts *TS, st *serState, isFieldSerializer bool) Value {
	if isFieldSerializer && st.fieldName.IsNULL() {
		setError(ts, vm.PyExc_RuntimeError, "Model field context expected for field serialization info but no model field was found")
		return vm.NULL
	}
	v := vm.PyType_GenericAlloc(ts, class(ts, classSerializationInfo), 0)
	if v.IsNULL() {
		return v
	}
	i, extra := vm.ObjectOf[serializationInfoObject](v), &st.extra
	i.incEx, i.context = st.incEx, extra.context
	if isFieldSerializer {
		i.fieldName = st.fieldName
	}
	switch extra.mode {
	case serModePython:
		i.mode = strPython.value(ts)
	case serModeJSON:
		i.mode, i.json = strJson.value(ts), true
	default:
		i.mode = vm.PyUnicode_FromString(extra.modeName)
	}
	i.byAlias = extra.byAlias
	i.excludeUnset, i.excludeDefaults = extra.excludeUnset, extra.excludeDefaults
	i.excludeNone, i.excludeComputedFields = extra.excludeNone, extra.excludeComputedFields
	i.roundTrip, i.serializeAsAny = extra.roundTrip, extra.serializeAsAny
	i.polymorphicSerialization = extra.polymorphicSerialization
	return v
}

// object is the IntoPyObject of an Option<bool>.
func (o optBool) object() Value {
	switch o {
	case optTrue:
		return vm.Py_True
	case optFalse:
		return vm.Py_False
	}
	return vm.Py_None
}

// infoAttribute is an attribute of SerializationInfo that __dict__ and repr()
// have too, in this order. get returns NULL for a value that is not given.
type infoAttribute struct {
	name internedString
	get  func(*serializationInfoObject) Value
}

var infoAttributes = [...]infoAttribute{
	{newInterned("include"), func(i *serializationInfoObject) Value { return i.include }},
	{newInterned("exclude"), func(i *serializationInfoObject) Value { return i.exclude }},
	{newInterned("context"), func(i *serializationInfoObject) Value { return i.context }},
	{newInterned("mode"), func(i *serializationInfoObject) Value { return i.mode }},
	{newInterned("by_alias"), func(i *serializationInfoObject) Value { return i.byAlias.object() }},
	{newInterned("exclude_unset"), func(i *serializationInfoObject) Value { return someBool(i.excludeUnset).object() }},
	{newInterned("exclude_defaults"), func(i *serializationInfoObject) Value { return someBool(i.excludeDefaults).object() }},
	{newInterned("exclude_none"), func(i *serializationInfoObject) Value { return someBool(i.excludeNone).object() }},
	{newInterned("exclude_computed_fields"), func(i *serializationInfoObject) Value { return someBool(i.excludeComputedFields).object() }},
	{newInterned("round_trip"), func(i *serializationInfoObject) Value { return someBool(i.roundTrip).object() }},
	{newInterned("serialize_as_any"), func(i *serializationInfoObject) Value { return someBool(i.serializeAsAny).object() }},
}

func serializationInfo_dict(ts *TS, self Value, _ any) Value {
	i := vm.ObjectOf[serializationInfoObject](self)
	dict := vm.PyDict_New()
	for _, a := range infoAttributes {
		if v := a.get(i); !v.IsNULL() && vm.PyDict_SetItem(ts, dict, a.name.value(ts), v) < 0 {
			return vm.NULL
		}
	}
	return dict
}

func serializationInfo_repr(ts *TS, self Value) Value {
	i := vm.ObjectOf[serializationInfoObject](self)
	b := []byte("SerializationInfo(")
	for n, a := range infoAttributes {
		if n != 0 {
			b = append(b, ", "...)
		}
		b = append(b, a.name.String()...)
		b = append(b, '=')
		v := a.get(i)
		switch {
		case a.name == strMode:
			b = append(b, "'"+displayObject(ts, v)+"'"...)
		case n < 3 && !v.IsNULL():
			r := vm.PyObject_Repr(ts, v)
			if r.IsNULL() {
				return vm.NULL
			}
			text, ok := strUTF8(ts, r)
			if !ok {
				return vm.NULL
			}
			b = append(b, text...)
		case v.IsNULL():
			b = append(b, "None"...)
		case vm.Is(v, vm.Py_True):
			b = append(b, "True"...)
		default: // also by_alias=None
			b = append(b, "False"...)
		}
	}
	return vm.PyUnicode_FromString(string(append(b, ')')))
}

func init() {
	registerClass(classSerializationInfo, &classSpec{
		name:      "SerializationInfo",
		basicsize: 104,
		layout:    vm.LayoutOf[serializationInfoObject](0),
		slots: func(t *vm.TypeObject) {
			t.TpRepr, t.TpStr = serializationInfo_repr, serializationInfo_repr
			t.TpMethods = []vm.PyMethodDef{
				noargs("mode_is_json", func(_ *TS, self Value) Value {
					return someBool(vm.ObjectOf[serializationInfoObject](self).json).object()
				}),
			}
			t.TpGetset = []vm.PyGetSetDef{
				{Name: "__dict__", Get: serializationInfo_dict},
				{Name: "field_name", Get: func(ts *TS, self Value, _ any) Value {
					name := vm.ObjectOf[serializationInfoObject](self).fieldName
					if name.IsNULL() {
						setError(ts, vm.PyExc_AttributeError, "No attribute named 'field_name'")
					}
					return name
				}},
				getter("polymorphic_serialization", func(i *serializationInfoObject) Value { return i.polymorphicSerialization.object() }),
			}
			for _, a := range infoAttributes {
				t.TpGetset = append(t.TpGetset, getter(a.name.String(), func(i *serializationInfoObject) Value { return orNone(a.get(i)) }))
			}
		},
	})
}

// endBorrow ends the borrow of an object that threads share, in a deferred call.
func endBorrow(ts *TS, borrowed *bool) {
	if vm.X_PyThreadState_IsAttached(ts) {
		*borrowed = false
	}
}
