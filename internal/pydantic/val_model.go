// Translates src/validators/model.rs. createClass, forceSetattr and revalidate
// are in fields_class.go.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("model", buildModel) }

// rootField is ROOT_FIELD, the only field of a root model.
const rootField = "root"

// modelValidator is ModelValidator.
type modelValidator struct {
	revalidate revalidate
	validator  validator
	// fields is validator when that is a modelFieldsValidator, or nil.
	fields        *modelFieldsValidator
	class         *vm.TypeObject
	genericOrigin *vm.TypeObject // or nil
	postInit      Value          // the name of a method, or NULL
	frozen        bool
	customInit    bool
	rootModel     bool
	undefined     Value
	name          string
}

func buildModel(ts *TS, schema, _ Value, defs *definitionsBuilder) (validator, bool) {
	// A model ignores the config around it and always uses its own.
	config, ok := schemaDict(ts, schema, strConfig)
	if !ok {
		return nil, false
	}
	v := &modelValidator{undefined: stateOf(ts).undefined}
	class, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return nil, false
	}
	if v.class, ok = asClass(ts, class); !ok {
		return nil, false
	}
	origin, ok := schemaGet(ts, schema, strGenericOrigin)
	if !ok {
		return nil, false
	}
	if !origin.IsNULL() {
		if v.genericOrigin, ok = asClass(ts, origin); !ok {
			return nil, false
		}
	}
	inner, ok := schemaReq(ts, schema, strSchema)
	if !ok {
		return nil, false
	}
	if v.validator, ok = buildValidator(ts, inner, config, defs); !ok {
		return nil, false
	}
	v.fields, _ = v.validator.(*modelFieldsValidator)
	if v.name, ok = classNameOf(ts, class); !ok {
		return nil, false
	}
	if v.revalidate, ok = revalidateFrom(ts, schema, config); !ok {
		return nil, false
	}
	if v.postInit, ok = schemaGet(ts, schema, strPostInit); !ok {
		return nil, false
	}
	if !v.postInit.IsNULL() && !vm.PyUnicode_Check(v.postInit) {
		notInstance(ts, v.postInit, "str")
		return nil, false
	}
	for _, option := range [...]struct {
		key   internedString
		place *bool
	}{{strFrozen, &v.frozen}, {strCustomInit, &v.customInit}, {strRootModel, &v.rootModel}} {
		b, ok := schemaBool(ts, schema, option.key)
		if !ok {
			return nil, false
		}
		*option.place = b.or(false)
	}
	return v, true
}

func (v *modelValidator) getName() string { return v.name }

func (v *modelValidator) debugNode() any {
	var origin any = debugNone
	if v.genericOrigin != nil {
		origin = debugSome{vm.TypeValue(v.genericOrigin)}
	}
	return debugVariant("Model", "ModelValidator",
		debugField{"revalidate", v.revalidate}, debugField{"validator", v.validator},
		debugField{"class", vm.TypeValue(v.class)}, debugField{"generic_origin", origin},
		debugField{"post_init", debugOptional(v.postInit)}, debugField{"frozen", v.frozen},
		debugField{"custom_init", v.customInit}, debugField{"root_model", v.rootModel},
		debugField{"undefined", v.undefined}, debugField{"name", v.name})
}

func (v *modelValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if !st.selfInstance.IsNULL() {
		// BaseModel.__init__ validates.
		return v.validateInit(ts, st.selfInstance, in, st)
	}

	// An instance of the class is taken as it is, or validated again: then its
	// __dict__ is the input, and the new instance gets its set of fields. An
	// instance of the generic origin, such as one of Model[int] for Model[Any],
	// always is validated again.
	obj, isInstance := in.asInstance(ts, v.class)
	force := false
	if !isInstance && v.genericOrigin != nil {
		obj, isInstance = in.asInstance(ts, v.genericOrigin)
		force = isInstance
	}
	if !isInstance {
		// A new model is no exact match.
		st.floorExactness(exactnessStrict)
		return v.validateConstruct(ts, in, vm.NULL, st)
	}
	if !force && !v.revalidate.shouldRevalidate(obj, v.class) {
		return obj, nil
	}
	fieldsSet := vm.PyObject_GetAttr(ts, obj, strDunderPydanticFieldsSet.value(ts))
	if fieldsSet.IsNULL() {
		return vm.NULL, errInternal
	}
	var inner Value
	if v.rootModel {
		inner = vm.PyObject_GetAttr(ts, obj, strRoot.value(ts))
	} else {
		inner = modelItems(ts, obj)
	}
	if inner.IsNULL() {
		return vm.NULL, errInternal
	}
	return v.validateConstruct(ts, pythonInput(inner), fieldsSet, st)
}

// modelItems returns the __dict__ of a model, with the extra items if there are
// any, or NULL with an exception set.
func modelItems(ts *TS, model Value) Value {
	// With the dict from_attributes does not matter.
	dict := vm.PyObject_GetAttr(ts, model, strDunderDict.value(ts))
	if dict.IsNULL() {
		return vm.NULL
	}
	extra := vm.PyObject_GetAttr(ts, model, strDunderPydanticExtra.value(ts))
	if extra.IsNULL() || vm.Is(extra, vm.Py_None) {
		if extra.IsNULL() {
			return vm.NULL
		}
		return dict
	}
	if _, ok := asDict(ts, dict); !ok {
		return vm.NULL
	}
	all := vm.PyDict_Copy(ts, dict)
	if all.IsNULL() {
		return vm.NULL
	}
	if !isMapping(ts, extra) {
		notInstance(ts, extra, "Mapping")
		return vm.NULL
	}
	if vm.PyDict_Update(ts, all, extra) < 0 {
		return vm.NULL
	}
	return all
}

// validateInner is validate_inner_fields: what the validator of the fields
// returns, without a tuple if that is not wrapped in another.
func (v *modelValidator) validateInner(ts *TS, in input, st *validationState) (modelParts, *valError) {
	if v.fields != nil {
		return v.fields.validateFields(ts, in, st)
	}
	r, err := v.validator.validate(ts, in, st)
	if err != nil {
		return modelParts{}, err
	}
	parts, ok := extractTuple(ts, r, 3)
	if !ok {
		return modelParts{}, errInternal
	}
	return modelParts{parts[0], parts[1], parts[2]}, nil
}

// validateRoot validates the input of a root model.
func (v *modelValidator) validateRoot(ts *TS, in input, st *validationState) (Value, *valError) {
	oldName := st.fieldName
	st.fieldName = strRoot.value(ts)
	r, err := v.validator.validate(ts, in, st)
	st.fieldName = oldName
	return r, err
}

// setRoot sets the attributes of a root model.
func (v *modelValidator) setRoot(ts *TS, obj Value, in input, root Value) bool {
	fieldsSet := vm.PySet_New(ts, vm.NULL)
	if fieldsSet.IsNULL() {
		return false
	}
	name := strRoot.value(ts)
	if in.kind != inputPython || !vm.Is(in.py, v.undefined) {
		if vm.PySet_Add(ts, fieldsSet, name) < 0 {
			return false
		}
	}
	return forceSetattr(ts, obj, strDunderPydanticFieldsSet.value(ts), fieldsSet) && forceSetattr(ts, obj, name, root)
}

// setModelAttrs is set_model_attrs.
func setModelAttrs(ts *TS, obj Value, p modelParts) bool {
	return forceSetattr(ts, obj, strDunderDict.value(ts), p.dict) &&
		forceSetattr(ts, obj, strDunderPydanticExtra.value(ts), p.extra) &&
		forceSetattr(ts, obj, strDunderPydanticPrivate.value(ts), vm.Py_None) &&
		forceSetattr(ts, obj, strDunderPydanticFieldsSet.value(ts), p.fieldsSet)
}

// validateInit is validate_init: it validates the input and sets the
// attributes of self, whose __init__ runs.
func (v *modelValidator) validateInit(ts *TS, self Value, in input, st *validationState) (Value, *valError) {
	// The validators below make their own instances.
	st.selfInstance = vm.NULL
	err := v.initSelf(ts, self, in, st)
	st.selfInstance = self
	if err != nil {
		return vm.NULL, err
	}
	return v.callPostInit(ts, self, in, st)
}

func (v *modelValidator) initSelf(ts *TS, self Value, in input, st *validationState) *valError {
	ok := false
	if v.rootModel {
		root, err := v.validateRoot(ts, in, st)
		if err != nil {
			return err
		}
		ok = v.setRoot(ts, self, in, root)
	} else {
		parts, err := v.validateInner(ts, in, st)
		if err != nil {
			return err
		}
		ok = setModelAttrs(ts, self, parts)
	}
	if !ok {
		return errInternal
	}
	return nil
}

// validateConstruct is validate_construct: it makes a new instance. fieldsSet
// is the set of fields of the instance that is validated again, or NULL.
func (v *modelValidator) validateConstruct(ts *TS, in input, fieldsSet Value, st *validationState) (Value, *valError) {
	if v.customInit {
		// The class has an __init__ of its own, which validates in turn.
		kwargs, ok := in.asKwargs(ts)
		if !ok {
			return vm.NULL, errInternal
		}
		if !kwargs.IsNULL() {
			r := vm.PyObject_Call(ts, vm.TypeValue(v.class), vm.PyTuple_New(0), vm.ObjectOf[vm.DictObject](kwargs))
			if r.IsNULL() {
				return r, convertErr(ts, in.asErrorValue())
			}
			return r, nil
		}
	}

	var root Value
	var parts modelParts
	var err *valError
	if v.rootModel {
		root, err = v.validateRoot(ts, in, st)
	} else {
		parts, err = v.validateInner(ts, in, st)
	}
	if err != nil {
		return vm.NULL, err
	}
	obj := createClass(ts, v.class)
	if obj.IsNULL() {
		return obj, errInternal
	}
	ok := false
	if v.rootModel {
		ok = v.setRoot(ts, obj, in, root)
	} else {
		if !fieldsSet.IsNULL() {
			parts.fieldsSet = fieldsSet
		}
		ok = setModelAttrs(ts, obj, parts)
	}
	if !ok {
		return vm.NULL, errInternal
	}
	return v.callPostInit(ts, obj, in, st)
}

// callPostInit is call_post_init: it returns obj after its method post_init, if
// the model has one.
func (v *modelValidator) callPostInit(ts *TS, obj Value, in input, st *validationState) (Value, *valError) {
	if v.postInit.IsNULL() {
		return obj, nil
	}
	context := st.extra.context
	if context.IsNULL() {
		context = vm.Py_None
	}
	if vm.PyObject_CallMethodOneArg(ts, obj, v.postInit, context).IsNULL() {
		return vm.NULL, convertErr(ts, in.asErrorValue())
	}
	return obj, nil
}

/* ----- validate_assignment */

// validateAssignment is validate_assignment: it sets an attribute of model.
func (v *modelValidator) validateAssignment(ts *TS, model Value, field string, value Value, st *validationState) (Value, *valError) {
	if v.frozen {
		return vm.NULL, newValError(errFrozenInstance(), pythonInput(value))
	}
	if v.rootModel {
		if field != rootField {
			return vm.NULL, newValErrorLoc(errNoSuchAttribute(field), pythonInput(value), locText(field))
		}
		root, err := v.validateRoot(ts, pythonInput(value), st)
		if err != nil {
			return vm.NULL, err
		}
		if !forceSetattr(ts, model, strRoot.value(ts), root) {
			return vm.NULL, errInternal
		}
		return model, nil
	}

	items := assignedItems(ts, model, field, value)
	if items.IsNULL() {
		return vm.NULL, errInternal
	}
	r, err := validateAssignment(ts, v.validator, items, field, value, st)
	if err != nil {
		return vm.NULL, err
	}
	parts, ok := extractTuple(ts, r, 3)
	if !ok {
		return vm.NULL, errInternal
	}
	p := modelParts{parts[0], parts[1], parts[2]}
	if p.dict, ok = asDict(ts, p.dict); !ok {
		return vm.NULL, errInternal
	}
	if !vm.PySet_Check(p.fieldsSet) {
		notInstance(ts, p.fieldsSet, "set")
		return vm.NULL, errInternal
	}
	if !addToFieldsSet(ts, model, p.fieldsSet) ||
		!forceSetattr(ts, model, strDunderDict.value(ts), p.dict) ||
		!forceSetattr(ts, model, strDunderPydanticExtra.value(ts), p.extra) {
		return vm.NULL, errInternal
	}
	return model, nil
}

// assignedItems returns a new dict with the __dict__ of model, its extra items
// and value for field, or NULL with an exception set.
func assignedItems(ts *TS, model Value, field string, value Value) Value {
	old := vm.PyObject_GetAttr(ts, model, strDunderDict.value(ts))
	if old.IsNULL() {
		return old
	}
	if _, ok := asDict(ts, old); !ok {
		return vm.NULL
	}
	items := vm.PyDict_Copy(ts, old)
	if items.IsNULL() {
		return items
	}
	extra := vm.PyObject_GetAttr(ts, model, strDunderPydanticExtra.value(ts))
	if extra.IsNULL() {
		return extra
	}
	if vm.PyDict_Check(extra) && vm.PyDict_Update(ts, items, extra) < 0 {
		return vm.NULL
	}
	if vm.PyDict_SetItem(ts, items, vm.PyUnicode_FromString(field), value) < 0 {
		return vm.NULL
	}
	return items
}

// addToFieldsSet adds the items of the set names to the set of fields of model,
// if it has one.
func addToFieldsSet(ts *TS, model, names Value) bool {
	fieldsSet := vm.PyObject_GetAttr(ts, model, strDunderPydanticFieldsSet.value(ts))
	if fieldsSet.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return true
	}
	if !vm.PySet_Check(fieldsSet) {
		notInstance(ts, fieldsSet, "set")
		return false
	}
	it := vm.PyObject_GetIter(ts, names)
	if it.IsNULL() {
		return false
	}
	for {
		name := vm.PyIter_Next(ts, it)
		if name.IsNULL() {
			return vm.PyErr_Occurred(ts) == nil
		}
		if vm.PySet_Add(ts, fieldsSet, name) < 0 {
			return false
		}
	}
}
