// Translates src/validators/typed_dict.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("typed-dict", buildTypedDict) }

type typedDictField struct {
	name      string
	key       Value // the name as a str
	loc       locItem
	paths     lookupPathCollection
	required  bool
	validator validator
}

// typedDictValidator is TypedDictValidator.
type typedDictValidator struct {
	aliasOptions
	fields          []typedDictField
	keys            keyIndex
	extraBehavior   extraBehavior
	extrasValidator validator // or nil
	strict          bool
	clsName         string
	hasClsName      bool
}

func buildTypedDict(ts *TS, schema, _ Value, defs *definitionsBuilder) (validator, bool) {
	// A typed dict ignores the config around it and always uses its own.
	config, ok := schemaDict(ts, schema, strConfig)
	if !ok {
		return nil, false
	}
	v := &typedDictValidator{}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	total, ok := schemaOrConfigBool(ts, schema, config, strTotal, strTypedDictTotal)
	if !ok {
		return nil, false
	}
	if v.extraBehavior, ok = extraBehaviorFrom(ts, schema, config, extraIgnore); !ok {
		return nil, false
	}
	if v.extrasValidator, ok = buildExtrasValidator(ts, schema, config, strExtrasSchema, v.extraBehavior, defs); !ok {
		return nil, false
	}
	fields, ok := schemaReqDict(ts, schema, strFields)
	if !ok {
		return nil, false
	}
	if !v.setName(ts, schema) {
		return nil, false
	}

	v.fields = make([]typedDictField, 0, vm.PyDict_Size(ts, fields))
	var key, value Value
	for pos := 0; vm.PyDict_Next(fields, &pos, &key, &value); {
		f, ok := buildTypedDictField(ts, key, value, config, total.or(true), defs)
		if !ok {
			return nil, false
		}
		v.fields = append(v.fields, f)
	}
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

// setName sets the name from cls_name or cls, whichever is right.
func (v *typedDictValidator) setName(ts *TS, schema Value) bool {
	if v.clsName, v.hasClsName = schemaReqStr(ts, schema, strClsName); v.hasClsName {
		return true
	}
	vm.X_PyErr_Clear(ts)
	cls, ok := schemaReq(ts, schema, strCls)
	if !ok || !vm.PyType_Check(cls) {
		vm.X_PyErr_Clear(ts)
		return true
	}
	v.clsName, v.hasClsName = classNameOf(ts, cls)
	return v.hasClsName
}

func buildTypedDictField(ts *TS, key, info, config Value, total bool, defs *definitionsBuilder) (typedDictField, bool) {
	f := typedDictField{key: key}
	info, ok := asDict(ts, info)
	if !ok {
		return f, false
	}
	if f.name, ok = extractStr(ts, key); !ok {
		return f, false
	}
	f.loc = locText(f.name)
	if f.validator, ok = buildFieldValidator(ts, info, config, "Field \"%s\"", f.name, defs); !ok {
		return f, false
	}
	required, ok := schemaBool(ts, info, strRequired)
	if !ok {
		return f, false
	}
	if required == optTrue && hasDefault(f.validator) {
		return f, raiseSchemaError(ts, "Field '%s': a required field cannot have a default value", f.name)
	}
	f.required = required.or(total)
	if f.required && omitsOnError(f.validator) {
		return f, raiseSchemaError(ts, "Field '%s': 'on_error = omit' cannot be set for required fields", f.name)
	}
	f.paths, ok = buildLookupPaths(ts, info, key)
	return f, ok
}

func (v *typedDictValidator) getName() string {
	if v.hasClsName {
		return v.clsName
	}
	return "typed-dict"
}

func (v *typedDictValidator) debugNode() any {
	fields := debugList{}
	for i := range v.fields {
		f := &v.fields[i]
		fields = append(fields, debugStruct{"TypedDictField", []debugField{
			{"name", f.name}, {"lookup_path_collection", &f.paths}, {"required", f.required}, {"validator", f.validator},
		}})
	}
	var name any = debugNone
	if v.hasClsName {
		name = debugSome{v.clsName}
	}
	return debugVariant("TypedDict", "TypedDictValidator",
		debugField{"fields", fields}, debugField{"extra_behavior", v.extraBehavior},
		debugField{"extras_validator", debugOptionalValidator(v.extrasValidator)}, debugField{"strict", v.strict},
		debugField{"loc_by_alias", v.locByAlias}, debugField{"validate_by_alias", v.validateByAlias},
		debugField{"validate_by_name", v.validateByName}, debugField{"cls_name", name})
}

// typedDictRun is one validation of a typedDictValidator.
type typedDictRun struct {
	in     input
	dict   validatedDict
	output Value
	errors fieldErrors
	lookup lookupType
	// trackKeys says that used has the keys that the fields used, for the
	// items that no field uses.
	trackKeys bool
	used      usedKeys
	// lastKey is the last key of the input, if hasLastKey: its value may be
	// incomplete.
	lastKey      locItem
	hasLastKey   bool
	allowPartial partialMode
}

func (v *typedDictValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	extra := st.extraBehaviorOr(v.extraBehavior)
	dict, err := in.validateDict(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	r := typedDictRun{in: in, dict: dict, output: newFieldsDict(len(v.fields)), allowPartial: st.allowPartial}
	if r.allowPartial.isActive() {
		if key, ok := r.dict.lastKey(ts); ok {
			r.lastKey, r.hasLastKey = key.locItem(ts), true
		}
	}
	var ok bool
	if r.lookup, ok = v.aliasOptions.lookupType(ts, st); !ok {
		return vm.NULL, errInternal
	}
	if extra != extraIgnore && !r.dict.isPyGetAttr() {
		r.trackKeys = true
		r.used.init(&v.keys)
	}

	oldData, oldFieldError := st.data, st.hasFieldError
	st.data, st.hasFieldError = r.output, false
	err = v.validateFields(ts, &r, st)
	st.data, st.hasFieldError = oldData, oldFieldError
	if err != nil {
		return vm.NULL, err
	}
	if r.trackKeys {
		if err := v.validateExtras(ts, &r, extra, st); err != nil {
			return vm.NULL, err
		}
	}
	if err := r.errors.err(); err != nil {
		return vm.NULL, err
	}
	return r.output, nil
}

// partialIf is the partial mode for a value that may be the last of the input.
func (r *typedDictRun) partialIf(last bool) partialMode {
	if last {
		return r.allowPartial
	}
	return partialOff
}

func (v *typedDictValidator) validateFields(ts *TS, r *typedDictRun, st *validationState) *valError {
	fieldsSet := 0
fields:
	for i := range v.fields {
		f := &v.fields[i]
		paths := f.paths.lookupPaths(r.lookup)
		for j := range paths {
			path := &paths[j]
			value, found, err := r.dict.getItem(ts, path)
			if err != nil {
				if err.kind == lineErrors {
					// orochi: as in the crate, which means to keep the errors
					// of the last key in partial mode, but compares two forms
					// of LocItem that are never equal.
					continue fields
				}
				return err
			}
			if !found {
				continue
			}
			set, err := v.validateField(ts, r, f, path, value, st)
			if err != nil {
				return err
			}
			if set {
				fieldsSet++
			}
			continue fields
		}

		value, found, err := defaultValue(ts, f.validator, &f.loc, st)
		switch {
		case err != nil && err.kind == lineErrors:
			st.hasFieldError = true
			r.errors.extend(err)
		case err != nil && err.kind == omitErr:
		case err != nil:
			return err
		case found:
			if vm.PyDict_SetItem(ts, r.output, f.key, value) < 0 {
				return errInternal
			}
		default:
			st.hasFieldError = true
			if f.required {
				r.errors.add(errMissing(), r.in, f.paths.errorLoc(r.lookup, v.locByAlias))
			}
		}
	}
	st.addFieldsSet(fieldsSet)
	return nil
}

// validateField validates value, which path found, for the field f. It reports
// whether the output has the field.
func (v *typedDictValidator) validateField(ts *TS, r *typedDictRun, f *typedDictField, path *lookupPath, value input,
	st *validationState) (bool, *valError) {
	if r.trackKeys {
		// Also when the validation fails: the key is no extra one.
		r.used.insert(path)
	}
	last := r.hasLastKey && r.lastKey.equal(locText(path.firstKey()))
	st.allowPartial = r.partialIf(last)

	oldName := st.fieldName
	st.fieldName = f.key
	result, err := f.validator.validate(ts, value, st)
	st.fieldName = oldName
	if err == nil {
		if vm.PyDict_SetItem(ts, r.output, f.key, result) < 0 {
			return false, errInternal
		}
		return true, nil
	}
	st.hasFieldError = true
	switch err.kind {
	case omitErr:
	case lineErrors:
		if !last || f.required {
			r.errors.extendPath(err, path, v.locByAlias, f.name)
		}
	default:
		return false, err
	}
	return false, nil
}

// validateExtras is ValidateExtras: it goes through the items that no field
// used.
func (v *typedDictValidator) validateExtras(ts *TS, r *typedDictRun, extra extraBehavior, st *validationState) *valError {
	it, err := r.dict.iterate(ts)
	if err != nil {
		return err
	}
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
			r.errors.add(errExtraForbidden(), value, location{key.locItem(ts)})
			continue
		}
		// An extra key that is the name of a field, which can be when fields
		// are looked up by alias, would replace the field in the output.
		if isName {
			continue
		}
		pyKey := k.toObject(ts, st)
		var result Value
		if v.extrasValidator == nil {
			if result = value.toObject(ts); result.IsNULL() {
				return errInternal
			}
		} else {
			loc := key.locItem(ts)
			last := r.hasLastKey && r.lastKey.equal(loc)
			st.allowPartial = r.partialIf(last)
			result, err = v.extrasValidator.validate(ts, value, st)
			if err != nil {
				if err.kind != lineErrors {
					return err
				}
				if !last {
					r.errors.extendAt(err, loc)
				}
				continue
			}
		}
		if vm.PyDict_SetItem(ts, r.output, pyKey, result) < 0 {
			return errInternal
		}
	}
}
