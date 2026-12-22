// Translates src/validators/named_tuple.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("named-tuple", buildNamedTuple) }

type namedTupleField struct {
	name      string
	key       Value // the name as a str
	loc       locItem
	paths     lookupPathCollection
	validator validator
}

// namedTupleValidator is NamedTupleValidator.
type namedTupleValidator struct {
	aliasOptions
	class  *vm.TypeObject
	fields []namedTupleField
	keys   keyIndex
	name   string
}

func buildNamedTuple(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	v := &namedTupleValidator{}
	cls, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return nil, false
	}
	if v.class, ok = asClass(ts, cls); !ok {
		return nil, false
	}
	name, found, ok := schemaStr(ts, schema, strClsName)
	if ok && !found {
		name, ok = classNameOf(ts, cls)
	}
	if !ok {
		return nil, false
	}
	v.name = name
	fields, ok := schemaReqList(ts, schema, strFields)
	if !ok {
		return nil, false
	}
	n := vm.PyList_Size(ts, fields)
	v.fields = make([]namedTupleField, 0, n)
	for i := 0; i < n && i < vm.PyList_Size(ts, fields); i++ {
		f, ok := buildNamedTupleField(ts, vm.PyList_GetItemRef(ts, fields, i), config, defs)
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

func buildNamedTupleField(ts *TS, info, config Value, defs *definitionsBuilder) (f namedTupleField, ok bool) {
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
		return f, raiseSchemaError(ts, "Field '%s': 'on_error = omit' cannot be set for named tuple fields", f.name)
	}
	f.paths, ok = buildLookupPaths(ts, info, f.key)
	return f, ok
}

func (v *namedTupleValidator) getName() string { return v.name }

func (v *namedTupleValidator) debugNode() any {
	fields := debugList{}
	for i := range v.fields {
		f := &v.fields[i]
		fields = append(fields, debugStruct{"NamedTupleField", []debugField{
			{"name", f.name}, {"lookup_path_collection", &f.paths}, {"validator", f.validator},
		}})
	}
	return debugVariant("NamedTuple", "NamedTupleValidator",
		debugField{"class", vm.TypeValue(v.class)}, debugField{"fields", fields},
		debugField{"loc_by_alias", v.locByAlias}, debugField{"validate_by_alias", v.validateByAlias},
		debugField{"validate_by_name", v.validateByName}, debugField{"name", v.name})
}

func (v *namedTupleValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	// There is no partial validation of named tuples.
	st.allowPartial = partialOff

	if instance, ok := in.asInstance(ts, v.class); ok {
		// An instance of the class: its items are validated again, with the
		// names of the fields in the locations of errors. It counts as an
		// exact match, so that a union prefers the class.
		seq, exact, err := pythonInput(instance).validateTuple(ts, false)
		if err != nil {
			return vm.NULL, err
		}
		st.floorExactness(exact)
		items, err := v.validateItems(ts, in, &seq, true, st)
		if err != nil {
			return vm.NULL, err
		}
		return v.createInstance(ts, in, items)
	}

	// Strict mode makes no difference, as for the "call" schema that was used
	// for named tuples before.
	var items []Value
	seq, exact, err := in.validateTuple(ts, false)
	switch {
	case err == nil:
		st.floorExactness(exact)
		items, err = v.validateItems(ts, in, &seq, false, st)
	case err.kind == lineErrors:
		var dict validatedDict
		dict, err = in.validateDict(ts, false)
		if err == nil {
			items, err = v.validateDict(ts, in, &dict, st)
		} else if err.kind == lineErrors {
			err = newValError(errNamedTupleType(v.name), in)
		}
	}
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(exactnessStrict)
	return v.createInstance(ts, in, items)
}

func (v *namedTupleValidator) createInstance(ts *TS, in input, items []Value) (Value, *valError) {
	instance := vm.PyObject_Vectorcall(ts, vm.TypeValue(v.class), items, nil)
	if instance.IsNULL() {
		return vm.NULL, convertErr(ts, in.asErrorValue())
	}
	return instance, nil
}

// validateItems is validate_tuple_collection with ValidateItems. nameLocs says
// that the locations of errors have the names of the fields and not indexes.
func (v *namedTupleValidator) validateItems(ts *TS, in input, seq *validatedSeq, nameLocs bool,
	st *validationState) ([]Value, *valError) {
	actualLength := seq.length(ts)
	it, err := seq.iterate(ts)
	if err != nil {
		return nil, err
	}
	output := make([]Value, 0, len(v.fields))
	var errors fieldErrors
	for i := range v.fields {
		f := &v.fields[i]
		loc := f.loc
		if !nameLocs {
			loc = locInt(int64(i))
		}
		item, ok, failed := it.next(ts)
		if failed {
			return nil, it.iterationError(ts, in, i)
		}
		if !ok {
			outer := loc // on the heap, so only here
			value, found, err := defaultValue(ts, f.validator, &outer, st)
			if err != nil {
				return nil, err
			}
			if found {
				output = append(output, value)
			} else {
				errors.add(errMissing(), in, location{loc})
			}
			continue
		}
		oldName := st.fieldName
		st.fieldName = f.key
		value, err := f.validator.validate(ts, item, st)
		st.fieldName = oldName
		switch {
		case err == nil:
			output = append(output, value)
		case err.kind == lineErrors:
			errors.extendAt(err, loc)
		default:
			return nil, err
		}
	}
	if _, ok, failed := it.next(ts); ok || failed {
		vm.X_PyErr_Clear(ts)
		return nil, newValError(errTooLong("NamedTuple", len(v.fields), actualLength), in)
	}
	return output, errors.err()
}

// validateDict is validate_dict_input: the fields from a dict, a mapping or a
// JSON object.
func (v *namedTupleValidator) validateDict(ts *TS, in input, dict *validatedDict, st *validationState) ([]Value, *valError) {
	output := make([]Value, 0, len(v.fields))
	var errors fieldErrors
	var used usedKeys
	used.init(&v.keys)
	lookup, ok := v.aliasOptions.lookupType(ts, st)
	if !ok {
		return nil, errInternal
	}
fields:
	for i := range v.fields {
		f := &v.fields[i]
		paths := f.paths.lookupPaths(lookup)
		for j := range paths {
			value, found, err := dict.getItem(ts, &paths[j])
			if err != nil {
				return nil, err
			}
			if !found {
				continue
			}
			used.insert(&paths[j])
			oldName := st.fieldName
			st.fieldName = f.key
			result, err := f.validator.validate(ts, value, st)
			st.fieldName = oldName
			switch {
			case err == nil:
				output = append(output, result)
			case err.kind == lineErrors:
				errors.extendPath(err, &paths[j], v.locByAlias, f.name)
			default:
				return nil, err
			}
			continue fields
		}
		value, found, err := defaultValue(ts, f.validator, &f.loc, st)
		switch {
		case err == nil && found:
			output = append(output, value)
		case err == nil:
			errors.add(errMissing(), in, f.paths.errorLoc(lookup, v.locByAlias))
		case err.kind == lineErrors:
			errors.extend(err)
		default:
			return nil, err
		}
	}
	if err := v.checkExtras(ts, dict, &used, &errors); err != nil {
		return nil, err
	}
	return output, errors.err()
}

// checkExtras is CheckExtras: a named tuple has no place for extra items.
func (v *namedTupleValidator) checkExtras(ts *TS, dict *validatedDict, used *usedKeys, errors *fieldErrors) *valError {
	it, err := dict.iterate(ts)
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
			errors.invalidKey(ts, bad, key)
		} else if isUsed, _ := used.contains(&v.keys, k.text); !isUsed {
			errors.add(errExtraForbidden(), value, location{key.locItem(ts)})
		}
	}
}
