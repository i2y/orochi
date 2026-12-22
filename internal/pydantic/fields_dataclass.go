// Translates src/validators/dataclass.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("dataclass-args", buildDataclassArgs)
	registerValidator("dataclass", buildDataclass)
}

/* ----- dataclass-args */

type dataclassField struct {
	name      string
	key       Value // the name as a str
	loc       locItem
	kwOnly    bool
	init      bool
	initOnly  bool
	frozen    bool
	paths     lookupPathCollection
	validator validator
}

// dataclassArgsValidator is DataclassArgsValidator: the arguments of a
// dataclass. Its output is a tuple of the dict of the fields and a tuple of
// the values for __post_init__, or None.
type dataclassArgsValidator struct {
	aliasOptions
	fields          []dataclassField
	keys            keyIndex
	positionalCount int
	// initOnlyCount is the number of init-only fields, or -1 when their values
	// are not collected.
	initOnlyCount   int
	dataclassName   string
	validatorName   string
	extraBehavior   extraBehavior
	extrasValidator validator // or nil
}

func buildDataclassArgs(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	v := &dataclassArgsValidator{initOnlyCount: -1}
	var ok bool
	if v.extraBehavior, ok = extraBehaviorFrom(ts, schema, config, extraIgnore); !ok {
		return nil, false
	}
	if v.extrasValidator, ok = buildExtrasValidator(ts, schema, config, strExtrasSchema, v.extraBehavior, defs); !ok {
		return nil, false
	}
	fields, ok := schemaReqList(ts, schema, strFields)
	if !ok {
		return nil, false
	}
	n := vm.PyList_Size(ts, fields)
	v.fields = make([]dataclassField, 0, n)
	initOnly := 0
	for i := 0; i < n && i < vm.PyList_Size(ts, fields); i++ {
		f, ok := buildDataclassField(ts, vm.PyList_GetItemRef(ts, fields, i), config, defs)
		if !ok {
			return nil, false
		}
		if !f.kwOnly {
			v.positionalCount++
		}
		if f.initOnly {
			initOnly++
		}
		v.fields = append(v.fields, f)
	}
	collect, ok := schemaBool(ts, schema, strCollectInitOnly)
	if !ok {
		return nil, false
	}
	if collect == optTrue {
		v.initOnlyCount = initOnly
	}
	if v.dataclassName, ok = schemaReqStr(ts, schema, strDataclassName); !ok {
		return nil, false
	}
	v.validatorName = "dataclass-args[" + v.dataclassName + "]"
	if !v.aliasOptions.read(ts, config) {
		return nil, false
	}
	collections := make([]*lookupPathCollection, len(v.fields))
	for i := range v.fields {
		collections[i] = &v.fields[i].paths
	}
	v.keys = newKeyIndex(collections)
	return v, true
}

func buildDataclassField(ts *TS, info, config Value, defs *definitionsBuilder) (f dataclassField, ok bool) {
	if info, ok = asDict(ts, info); !ok {
		return f, false
	}
	if f.key, f.name, ok = schemaReqName(ts, info); !ok {
		return f, false
	}
	f.loc = locText(f.name)
	if f.validator, ok = buildFieldValidator(ts, info, config, "Field '%s'", f.name, defs); !ok {
		return f, false
	}
	if omitsOnError(f.validator) {
		return f, raiseSchemaError(ts, "Field `%s`: omit_on_error cannot be used with arguments", f.name)
	}
	kwOnly, ok := schemaBool(ts, info, strKwOnly)
	if !ok {
		return f, false
	}
	f.kwOnly = kwOnly.or(true)
	if f.paths, ok = buildLookupPaths(ts, info, f.key); !ok {
		return f, false
	}
	init, ok := schemaBool(ts, info, strInit)
	if !ok {
		return f, false
	}
	f.init = init.or(true)
	initOnly, ok := schemaBool(ts, info, strInitOnly)
	if !ok {
		return f, false
	}
	f.initOnly = initOnly.or(false)
	frozen, ok := schemaBool(ts, info, strFrozen)
	f.frozen = frozen.or(false)
	return f, ok
}

func (v *dataclassArgsValidator) getName() string { return v.validatorName }

func (v *dataclassArgsValidator) debugNode() any {
	fields := debugList{}
	for i := range v.fields {
		f := &v.fields[i]
		fields = append(fields, debugStruct{"Field", []debugField{
			{"kw_only", f.kwOnly}, {"name", f.name}, {"init", f.init}, {"init_only", f.initOnly},
			{"lookup_path_collection", &f.paths}, {"validator", f.validator}, {"frozen", f.frozen},
		}})
	}
	return debugVariant("DataclassArgs", "DataclassArgsValidator",
		debugField{"fields", fields}, debugField{"positional_count", v.positionalCount},
		debugField{"init_only_count", debugOptionalUsize(v.initOnlyCount)},
		debugField{"dataclass_name", v.dataclassName}, debugField{"validator_name", v.validatorName},
		debugField{"extra_behavior", v.extraBehavior},
		debugField{"extras_validator", debugOptionalValidator(v.extrasValidator)},
		debugField{"loc_by_alias", v.locByAlias}, debugField{"validate_by_alias", v.validateByAlias},
		debugField{"validate_by_name", v.validateByName})
}

// dataclassArgsRun is one validation of a dataclassArgsValidator.
type dataclassArgsRun struct {
	in        input
	args      arguments
	output    Value
	initOnly  []Value
	errors    fieldErrors
	lookup    lookupType
	used      usedKeys
	fieldsSet int
}

func (v *dataclassArgsValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	// There is no partial validation of dataclasses.
	st.allowPartial = partialOff

	args, err := in.validateDataclassArgs(ts, v.dataclassName)
	if err != nil {
		return vm.NULL, err
	}
	r := dataclassArgsRun{in: in, args: args, output: newFieldsDict(len(v.fields))}
	if v.initOnlyCount > 0 {
		r.initOnly = make([]Value, 0, v.initOnlyCount)
	}
	r.used.init(&v.keys)

	oldData, oldFieldError := st.data, st.hasFieldError
	st.data, st.hasFieldError = r.output, false
	err = v.validateArguments(ts, &r, st)
	st.data, st.hasFieldError = oldData, oldFieldError
	if err != nil {
		return vm.NULL, err
	}
	if err := r.errors.err(); err != nil {
		return vm.NULL, err
	}
	initOnly := vm.Py_None
	if v.initOnlyCount >= 0 {
		initOnly = vm.PyTuple_Pack(r.initOnly...)
	}
	return vm.PyTuple_Pack(r.output, initOnly), nil
}

func (v *dataclassArgsValidator) validateArguments(ts *TS, r *dataclassArgsRun, st *validationState) *valError {
	extra := st.extraBehaviorOr(v.extraBehavior)
	var ok bool
	if r.lookup, ok = v.aliasOptions.lookupType(ts, st); !ok {
		return errInternal
	}
	for i := range v.fields {
		if err := v.validateField(ts, r, i, st); err != nil {
			return err
		}
	}
	for i := v.positionalCount; i < r.args.argsLen(); i++ {
		if vm.X_Py_CheckVisit(ts) {
			return errInternal
		}
		r.errors.add(errUnexpectedPositionalArgument(), r.args.arg(i), location{locInt(int64(i))})
	}
	if r.args.hasKwargs && r.args.kwargsLen(ts) != r.used.count {
		if err := v.validateExtras(ts, r, extra, st); err != nil {
			return err
		}
	}
	st.addFieldsSet(r.fieldsSet)
	return nil
}

// setItem is the macro set_item!.
func (v *dataclassArgsValidator) setItem(ts *TS, r *dataclassArgsRun, f *dataclassField, value Value) *valError {
	if f.initOnly {
		if v.initOnlyCount >= 0 {
			r.initOnly = append(r.initOnly, value)
		}
	} else if vm.PyDict_SetItem(ts, r.output, f.key, value) < 0 {
		return errInternal
	}
	return nil
}

func (v *dataclassArgsValidator) validateField(ts *TS, r *dataclassArgsRun, index int, st *validationState) *valError {
	f := &v.fields[index]
	if !f.init {
		value, found, err := defaultValue(ts, f.validator, &f.loc, st)
		switch {
		case err != nil && err.kind == lineErrors:
			r.errors.extend(err)
		case err != nil && err.kind != omitErr:
			return err
		case err == nil && found:
			r.fieldsSet++
			return v.setItem(ts, r, f, value)
		}
		return nil
	}

	var path *lookupPath // not nil for a keyword argument
	var kwValue input
	if r.args.hasKwargs {
		var err *valError
		if path, kwValue, err = r.args.lookupKwarg(ts, &f.paths, r.lookup); err != nil {
			return err
		}
		if path != nil {
			r.used.insert(path)
		}
	}
	value := kwValue
	switch hasPos := !f.kwOnly && index < r.args.argsLen(); {
	case hasPos && path != nil:
		r.errors.add(errMultipleArgumentValues(), kwValue, location{f.loc})
		return nil
	case hasPos:
		value = r.args.arg(index)
	case path == nil:
		return v.setDefault(ts, r, f, st)
	}
	oldName := st.fieldName
	st.fieldName = f.key
	result, err := f.validator.validate(ts, value, st)
	st.fieldName = oldName
	if err == nil {
		r.fieldsSet++
		return v.setItem(ts, r, f, result)
	}
	if err.kind != lineErrors {
		return err
	}
	st.hasFieldError = true
	if path != nil {
		r.errors.extendPath(err, path, v.locByAlias, f.name)
	} else {
		r.errors.extendAt(err, locInt(int64(index)))
	}
	return nil
}

// setDefault sets the field f, for which there is no argument, to its default.
func (v *dataclassArgsValidator) setDefault(ts *TS, r *dataclassArgsRun, f *dataclassField, st *validationState) *valError {
	oldName := st.fieldName
	st.fieldName = f.key
	value, found, err := defaultValue(ts, f.validator, &f.loc, st)
	st.fieldName = oldName
	switch {
	case err == nil && found:
		return v.setItem(ts, r, f, value)
	case err == nil:
		st.hasFieldError = true
		r.errors.add(errMissing(), r.in, f.paths.errorLoc(r.lookup, v.locByAlias))
	case err.kind == lineErrors:
		st.hasFieldError = true
		r.errors.extend(err)
	case err.kind != omitErr:
		return err
	}
	return nil
}

// validateExtras goes through the keyword arguments that no field used.
func (v *dataclassArgsValidator) validateExtras(ts *TS, r *dataclassArgsRun, extra extraBehavior,
	st *validationState) *valError {
	it := r.args.iterKwargs(ts)
	for {
		key, value, ok, err := it.next(ts)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		k, bad, err := validateKey(ts, key)
		if err != nil {
			return err
		}
		if bad != nil {
			r.errors.invalidKey(ts, bad, key)
			continue
		}
		used, isName := r.used.contains(&v.keys, k.text)
		if used {
			continue
		}
		if extra == extraForbid {
			r.errors.add(errUnexpectedKeywordArgument(), value, location{key.locItem(ts)})
			continue
		}
		// An extra key that is the name of a field, which can be when fields
		// are looked up by alias, would replace the field.
		if extra != extraAllow || isName {
			continue
		}
		var result Value
		if v.extrasValidator == nil {
			if result = value.toObject(ts); result.IsNULL() {
				return errInternal
			}
		} else if result, err = v.extrasValidator.validate(ts, value, st); err != nil {
			if err.kind != lineErrors {
				return err
			}
			r.errors.extendAt(err, key.locItem(ts))
			continue
		}
		if vm.PyDict_SetItem(ts, r.output, k.toObject(ts, st), result) < 0 {
			return errInternal
		}
	}
}

func (v *dataclassArgsValidator) validateAssignment(ts *TS, obj Value, field string, value Value,
	st *validationState) (Value, *valError) {
	dict, ok := asDict(ts, obj)
	if !ok {
		return vm.NULL, errInternal
	}
	var f *dataclassField
	for i := range v.fields {
		if v.fields[i].name == field {
			f = &v.fields[i]
			break
		}
	}
	if f == nil {
		// Unknown fields can be set when extra ones are allowed, as in the
		// dataclasses of the standard library.
		if st.extraBehaviorOr(v.extraBehavior) != extraAllow {
			return vm.NULL, newValErrorLoc(errNoSuchAttribute(field), pythonInput(value), locText(field))
		}
		return assignedDataclassArgs(ts, dict, vm.PyUnicode_FromString(field), value)
	}
	if f.frozen {
		return vm.NULL, newValErrorLoc(errFrozenField(), pythonInput(value), f.loc)
	}
	// The data that validators see is without the field, as in Pydantic V1.
	data := vm.PyDict_Copy(ts, dict)
	if data.IsNULL() || vm.PyDict_Pop(ts, data, f.key, nil) < 0 {
		return vm.NULL, errInternal
	}
	oldData, oldName := st.data, st.fieldName
	st.data, st.fieldName = data, f.key
	result, err := f.validator.validate(ts, pythonInput(value), st)
	st.data, st.fieldName = oldData, oldName
	if err != nil {
		return vm.NULL, err.withOuterLocation(f.loc)
	}
	return assignedDataclassArgs(ts, dict, f.key, result)
}

// assignedDataclassArgs sets key in dict and returns the dict in the shape of
// the output of validate, which the validators around this one expect.
func assignedDataclassArgs(ts *TS, dict, key, value Value) (Value, *valError) {
	if vm.PyDict_SetItem(ts, dict, key, value) < 0 {
		return vm.NULL, errInternal
	}
	return vm.PyTuple_Pack(dict, vm.Py_None), nil
}

/* ----- dataclass */

// dataclassValidator is DataclassValidator.
type dataclassValidator struct {
	strict        bool
	validator     validator
	class         *vm.TypeObject
	genericOrigin *vm.TypeObject // or nil
	fields        []Value        // the names
	postInit      bool
	postInitName  Value // the str "__post_init__"
	revalidate    revalidate
	name          string
	frozen        bool
	slots         bool
}

func buildDataclass(ts *TS, schema, _ Value, defs *definitionsBuilder) (validator, bool) {
	// A dataclass ignores the config around it and always uses its own.
	config, ok := schemaDict(ts, schema, strConfig)
	if !ok {
		return nil, false
	}
	v := &dataclassValidator{}
	cls, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return nil, false
	}
	if v.class, ok = asClass(ts, cls); !ok {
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
	if v.name, ok = schemaReqStr(ts, schema, strClsName); !ok {
		vm.X_PyErr_Clear(ts)
		if v.name, ok = classNameOf(ts, cls); !ok {
			return nil, false
		}
	}
	subSchema, ok := schemaReq(ts, schema, strSchema)
	if !ok {
		return nil, false
	}
	if v.validator, ok = buildValidator(ts, subSchema, config, defs); !ok {
		return nil, false
	}
	postInit, ok := schemaBool(ts, schema, strPostInit)
	if !ok {
		return nil, false
	}
	v.postInit = postInit.or(false)
	v.postInitName = strDunderPostInit.value(ts)
	if v.fields, ok = schemaReqStrs(ts, schema, strFields); !ok {
		return nil, false
	}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	if v.revalidate, ok = revalidateFrom(ts, schema, config); !ok {
		return nil, false
	}
	frozen, ok := schemaBool(ts, schema, strFrozen)
	if !ok {
		return nil, false
	}
	v.frozen = frozen.or(false)
	slots, ok := schemaBool(ts, schema, strSlots)
	v.slots = slots.or(false)
	return v, ok
}

func (v *dataclassValidator) getName() string { return v.name }

func (v *dataclassValidator) debugNode() any {
	fields := debugList{}
	for _, name := range v.fields {
		fields = append(fields, name)
	}
	var origin, postInit any = debugNone, debugNone
	if v.genericOrigin != nil {
		origin = debugSome{vm.TypeValue(v.genericOrigin)}
	}
	if v.postInit {
		postInit = debugSome{v.postInitName}
	}
	return debugVariant("Dataclass", "DataclassValidator",
		debugField{"strict", v.strict}, debugField{"validator", v.validator},
		debugField{"class", vm.TypeValue(v.class)}, debugField{"generic_origin", origin},
		debugField{"fields", fields}, debugField{"post_init", postInit},
		debugField{"revalidate", v.revalidate}, debugField{"name", v.name},
		debugField{"frozen", v.frozen}, debugField{"slots", v.slots})
}

func (v *dataclassValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if self := st.selfInstance; !self.IsNULL() {
		// The validation was called by __init__ of the dataclass. The object
		// is not for the validators below.
		st.selfInstance = vm.NULL
		output, err := v.validator.validate(ts, in, st)
		st.selfInstance = self
		if err != nil {
			return vm.NULL, err
		}
		return self, v.setDictCall(ts, self, output, in)
	}

	// As for models: an instance of the generic class that the class comes
	// from is input too, but has to be validated again.
	instance, ok := in.asInstance(ts, v.class)
	again := false
	if !ok && v.genericOrigin != nil {
		instance, ok = in.asInstance(ts, v.genericOrigin)
		again = ok
	}
	if ok {
		if !again && !v.revalidate.shouldRevalidate(instance, v.class) {
			return instance, nil
		}
		dict := v.dataclassToDict(ts, instance)
		if dict.IsNULL() {
			return vm.NULL, errInternal
		}
		output, err := v.validator.validate(ts, pythonInput(dict), st)
		if err != nil {
			return vm.NULL, err
		}
		return v.create(ts, output, in)
	}
	if st.strictOr(v.strict) && st.extra.inputType == inputPython {
		return vm.NULL, newValError(errDataclassExactType(v.name), in)
	}
	output, err := v.validator.validate(ts, in, st)
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(exactnessStrict)
	return v.create(ts, output, in)
}

// create makes an instance with the output of the inner validator.
func (v *dataclassValidator) create(ts *TS, output Value, in input) (Value, *valError) {
	dc := createClass(ts, v.class)
	if dc.IsNULL() {
		return vm.NULL, errInternal
	}
	return dc, v.setDictCall(ts, dc, output, in)
}

// dataclassToDict is dataclass_to_dict: a new dict of the fields of dc, or
// NULL with an exception set.
func (v *dataclassValidator) dataclassToDict(ts *TS, dc Value) Value {
	dict := newFieldsDict(len(v.fields))
	for _, name := range v.fields {
		value := vm.PyObject_GetAttr(ts, dc, name)
		if value.IsNULL() || vm.PyDict_SetItem(ts, dict, name, value) < 0 {
			return vm.NULL
		}
	}
	return dict
}

// setDictCall is set_dict_call: it sets the attributes of dc from the output
// of the inner validator and calls __post_init__.
func (v *dataclassValidator) setDictCall(ts *TS, dc, output Value, in input) *valError {
	parts, ok := extractTuple(ts, output, 2)
	if !ok {
		return errInternal
	}
	dict, postInitArgs := parts[0], parts[1]
	if v.slots {
		if dict, ok = asDict(ts, dict); !ok {
			return errInternal
		}
		// Setting an attribute can run code that changes the dict.
		size := vm.PyDict_Size(ts, dict)
		var key, value Value
		for pos := 0; vm.PyDict_Next(dict, &pos, &key, &value); {
			if !forceSetattr(ts, dc, key, value) {
				return errInternal
			}
			if vm.PyDict_Size(ts, dict) != size {
				// orochi: the crate panics (PyO3's PanicException).
				setError(ts, vm.PyExc_RuntimeError, "dictionary changed size during iteration")
				return errInternal
			}
		}
	} else if !forceSetattr(ts, dc, strDunderDict.value(ts), dict) {
		return errInternal
	}
	if !v.postInit {
		return nil
	}
	name := v.postInitName
	var result Value
	if vm.Is(postInitArgs, vm.Py_None) {
		result = vm.PyObject_CallMethodNoArgs(ts, dc, name)
	} else {
		if !vm.PyTuple_Check(postInitArgs) {
			notInstance(ts, postInitArgs, "tuple")
			return errInternal
		}
		result = vm.PyObject_CallMethodObjArgs(ts, dc, name, vm.ObjectOf[vm.TupleObject](postInitArgs).ObItem...)
	}
	if result.IsNULL() {
		return convertErr(ts, in.asErrorValue())
	}
	return nil
}

func (v *dataclassValidator) validateAssignment(ts *TS, obj Value, field string, value Value,
	st *validationState) (Value, *valError) {
	if v.frozen {
		return vm.NULL, newValError(errFrozenInstance(), pythonInput(value))
	}
	newDict := v.dataclassToDict(ts, obj)
	key := vm.PyUnicode_FromString(field)
	if newDict.IsNULL() || vm.PyDict_SetItem(ts, newDict, key, value) < 0 {
		return vm.NULL, errInternal
	}
	output, err := validateAssignment(ts, v.validator, newDict, field, value, st)
	if err != nil {
		return vm.NULL, err
	}
	parts, ok := extractTuple(ts, output, 2)
	if !ok {
		return vm.NULL, errInternal
	}
	dict, ok := asDict(ts, parts[0])
	if !ok {
		return vm.NULL, errInternal
	}
	if !v.slots {
		if !forceSetattr(ts, obj, strDunderDict.value(ts), dict) {
			return vm.NULL, errInternal
		}
		return obj, nil
	}
	var newValue Value
	if vm.PyDict_GetItemRef(ts, dict, key, &newValue) < 0 {
		return vm.NULL, errInternal
	}
	if newValue.IsNULL() {
		vm.PyErr_SetObject(ts, vm.PyExc_KeyError, key)
		return vm.NULL, errInternal
	}
	if !forceSetattr(ts, obj, key, newValue) {
		return vm.NULL, errInternal
	}
	return obj, nil
}
