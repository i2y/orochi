// Translates src/validators/model_fields.rs.

package pydantic

import (
	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("model-fields", buildModelFields) }

// modelField is Field.
type modelField struct {
	name      string
	key       Value // the name as a str
	loc       locItem
	paths     lookupPathCollection
	validator validator
	frozen    bool
}

// modelFieldsValidator is ModelFieldsValidator.
type modelFieldsValidator struct {
	aliasOptions
	fields              []modelField
	modelName           string
	extraBehavior       extraBehavior
	extrasValidator     validator // or nil
	extrasKeysValidator validator // or nil
	strict              bool
	fromAttributes      bool
	keys                keyIndex    // for Python and strings
	lookup              *lookupTree // for JSON
}

func buildModelFields(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	v := &modelFieldsValidator{modelName: "Model"}
	var ok bool
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	fromAttributes, ok := schemaOrConfigBool(ts, schema, config, strFromAttributes, strFromAttributes)
	if !ok {
		return nil, false
	}
	v.fromAttributes = fromAttributes.or(false)
	if v.extraBehavior, ok = extraBehaviorFrom(ts, schema, config, extraIgnore); !ok {
		return nil, false
	}
	if v.extrasValidator, ok = buildExtrasValidator(ts, schema, config, strExtrasSchema, v.extraBehavior, defs); !ok {
		return nil, false
	}
	if v.extrasKeysValidator, ok = buildExtrasValidator(ts, schema, config, strExtrasKeysSchema, v.extraBehavior, defs); !ok {
		return nil, false
	}
	name, found, ok := schemaStr(ts, schema, strModelName)
	if !ok {
		return nil, false
	}
	if found {
		v.modelName = name
	}

	fields, ok := schemaReqDict(ts, schema, strFields)
	if !ok {
		return nil, false
	}
	v.fields = make([]modelField, 0, vm.PyDict_Size(ts, fields))
	var key, value Value
	for pos := 0; vm.PyDict_Next(fields, &pos, &key, &value); {
		f, ok := buildModelField(ts, key, value, config, defs)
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
	v.lookup = newLookupTree(collections)
	return v, true
}

func buildModelField(ts *TS, key, info, config Value, defs *definitionsBuilder) (modelField, bool) {
	f := modelField{key: key}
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
	if f.paths, ok = buildLookupPaths(ts, info, key); !ok {
		return f, false
	}
	frozen, ok := schemaBool(ts, info, strFrozen)
	f.frozen = frozen.or(false)
	return f, ok
}

func (*modelFieldsValidator) getName() string { return "model-fields" }

func (v *modelFieldsValidator) debugNode() any {
	fields := debugList{}
	for i := range v.fields {
		f := &v.fields[i]
		fields = append(fields, debugStruct{"Field", []debugField{
			{"name", f.name}, {"lookup_path_collection", &f.paths}, {"validator", f.validator}, {"frozen", f.frozen},
		}})
	}
	return debugVariant("ModelFields", "ModelFieldsValidator",
		debugField{"fields", fields}, debugField{"model_name", v.modelName}, debugField{"extra_behavior", v.extraBehavior},
		debugField{"extras_validator", debugOptionalValidator(v.extrasValidator)},
		debugField{"extras_keys_validator", debugOptionalValidator(v.extrasKeysValidator)},
		debugField{"strict", v.strict}, debugField{"from_attributes", v.fromAttributes},
		debugField{"loc_by_alias", v.locByAlias}, debugField{"lookup", v.lookup},
		debugField{"validate_by_alias", v.validateByAlias}, debugField{"validate_by_name", v.validateByName})
}

/* ----- validate */

// modelParts is ValidatedModelFields: what a model gets as __dict__,
// __pydantic_extra__ (a dict or None) and __pydantic_fields_set__.
type modelParts struct {
	dict, extra, fieldsSet Value
}

func (v *modelFieldsValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	p, err := v.validateFields(ts, in, st)
	if err != nil {
		return vm.NULL, err
	}
	return vm.PyTuple_FromSlice([]Value{p.dict, p.extra, p.fieldsSet}), nil
}

// modelFieldsRun is ModelFieldsValidationState: one validation of a
// modelFieldsValidator.
type modelFieldsRun struct {
	modelParts
	v         *modelFieldsValidator
	in        input
	extraMode extraBehavior // ModelExtraValidator
	lookup    lookupType
	count     int // of the fields in fieldsSet
	errors    fieldErrors
}

// validateFields is validate_fields: validate without the tuple.
func (v *modelFieldsValidator) validateFields(ts *TS, in input, st *validationState) (modelParts, *valError) {
	// This validator does not support partial validation yet, so that is
	// turned off, to avoid wrong results.
	st.allowPartial = partialOff

	r := modelFieldsRun{v: v, in: in, extraMode: st.extraBehaviorOr(v.extraBehavior)}
	var ok bool
	if r.lookup, ok = v.aliasOptions.lookupType(ts, st); !ok {
		return modelParts{}, errInternal
	}
	r.dict = newFieldsDict(len(v.fields))
	r.extra = vm.Py_None
	if r.extraMode == extraAllow {
		r.extra = vm.PyDict_New()
	}
	if r.fieldsSet = vm.PySet_New(ts, vm.NULL); r.fieldsSet.IsNULL() {
		return modelParts{}, errInternal
	}

	oldData, oldFieldError := st.data, st.hasFieldError
	st.data, st.hasFieldError = r.dict, false
	var err *valError
	if in.kind == inputJSON {
		err = r.validateJSON(ts, st)
	} else {
		err = r.validateItems(ts, st)
	}
	st.data, st.hasFieldError = oldData, oldFieldError
	if err == nil {
		err = r.errors.err()
	}
	if err != nil {
		return modelParts{}, err
	}
	st.addFieldsSet(r.count)
	return r.modelParts, nil
}

// validateItems is validate_by_get_item: it looks for each field in the input,
// a Python object or a mapping of strings, and then goes through the items that
// no field used, if they matter.
func (r *modelFieldsRun) validateItems(ts *TS, st *validationState) *valError {
	v := r.v
	dict, err := r.in.validateModelFields(ts, st.strictOr(v.strict), st.extra.fromAttributes.or(v.fromAttributes))
	if err != nil {
		for i := range err.lines {
			if err.lines[i].typ.kind == kindDictType {
				err.lines[i].typ = errModelType(v.modelName)
			}
		}
		return err
	}
	trackKeys := r.extraMode != extraIgnore && !dict.isPyGetAttr()
	var used usedKeys
	if trackKeys {
		used.init(&v.keys)
	}

fields:
	for i := range v.fields {
		f := &v.fields[i]
		paths := f.paths.lookupPaths(r.lookup)
		for j := range paths {
			value, found, err := dict.getItem(ts, &paths[j])
			if err != nil {
				if err.kind != lineErrors {
					return err
				}
				r.errors.extendAt(err, f.loc)
				continue fields
			}
			if !found {
				continue
			}
			if trackKeys {
				// Also when the validation fails: the key is no extra one.
				used.insert(&paths[j])
			}
			if err := r.validateField(ts, f, &paths[j], value, st); err != nil {
				return err
			}
			continue fields
		}
		if err := r.fieldDefault(ts, f, st); err != nil {
			return err
		}
	}
	if !trackKeys {
		return nil
	}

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
			r.errors.invalidKey(ts, bad, key)
			continue
		}
		if used, _ := used.contains(&v.keys, k.text); used {
			continue
		}
		if err := r.validateExtra(ts, k, key, value, st); err != nil {
			return err
		}
	}
}

// validateField validates value, which path found, for the field f. Like the
// methods below it keeps the errors of the input in r.errors, and returns only
// those that end the validation.
func (r *modelFieldsRun) validateField(ts *TS, f *modelField, path *lookupPath, value input, st *validationState) *valError {
	oldName := st.fieldName
	st.fieldName = f.key
	result, err := f.validator.validate(ts, value, st)
	st.fieldName = oldName
	if err == nil {
		if vm.PyDict_SetItem(ts, r.dict, f.key, result) < 0 || vm.PySet_Add(ts, r.fieldsSet, f.key) < 0 {
			return errInternal
		}
		r.count++
		return nil
	}
	switch err.kind {
	case useDefaultErr:
		return r.fieldDefault(ts, f, st)
	case omitErr:
		st.hasFieldError = true
	case lineErrors:
		st.hasFieldError = true
		r.errors.extendPath(err, path, r.v.locByAlias, f.name)
	default:
		return err
	}
	return nil
}

// fieldDefault is the end of validate_field, for a field without a value: it
// takes the default value.
func (r *modelFieldsRun) fieldDefault(ts *TS, f *modelField, st *validationState) *valError {
	oldName := st.fieldName
	st.fieldName = f.key
	value, found, err := defaultValue(ts, f.validator, &f.loc, st)
	st.fieldName = oldName
	switch {
	case err != nil && err.kind == omitErr:
	case err != nil && err.kind == lineErrors:
		st.hasFieldError = true
		// The place has the name of the field, also when it has an alias. That
		// is a default that does not validate: an error of the model.
		r.errors.extend(err)
	case err != nil:
		return err
	case found:
		if vm.PyDict_SetItem(ts, r.dict, f.key, value) < 0 {
			return errInternal
		}
	default:
		st.hasFieldError = true
		r.errors.add(errMissing(), r.in, f.paths.errorLoc(r.lookup, r.v.locByAlias))
	}
	return nil
}

// validateExtra is validate_extra_key_value: k is the text of key, for the
// place of errors and for the extra dict, unless there is a validator for keys,
// which gets key.
func (r *modelFieldsRun) validateExtra(ts *TS, k keyText, key, value input, st *validationState) *valError {
	v := r.v
	switch r.extraMode {
	case extraForbid:
		r.errors.add(errExtraForbidden(), value, location{locText(k.text)})
		return nil
	case extraIgnore:
		return nil
	}
	// The value is validated also when the key is wrong.
	var pyKey, result Value
	var err *valError
	if v.extrasKeysValidator == nil {
		if pyKey = k.toObject(ts, st); pyKey.IsNULL() {
			return errInternal
		}
	} else if pyKey, err = v.extrasKeysValidator.validate(ts, key, st); err != nil {
		if err.kind != lineErrors {
			return err
		}
		r.errors.extendAt(err, locText(k.text))
		pyKey = vm.NULL
	} else if !vm.PyUnicode_Check(pyKey) {
		// The keys are in the set of fields, and are attributes.
		name, ok := qualName(ts, vm.Py_TYPE(pyKey))
		if ok {
			setError(ts, vm.PyExc_TypeError, "Extra keys must be strings, got `"+name+"`")
		}
		return errInternal
	}
	if v.extrasValidator == nil {
		if result = value.toObject(ts); result.IsNULL() {
			return errInternal
		}
	} else if result, err = v.extrasValidator.validate(ts, value, st); err != nil {
		if err.kind != lineErrors {
			return err
		}
		r.errors.extendAt(err, locText(k.text))
		return nil
	}
	if !pyKey.IsNULL() && (vm.PyDict_SetItem(ts, r.extra, pyKey, result) < 0 || vm.PySet_Add(ts, r.fieldsSet, pyKey) < 0) {
		return errInternal
	}
	return nil
}

/* ----- JSON */

// validateJSON is validate_json_by_iteration: it goes once through the members
// of the object, which have no index, and finds the best input for every field.
// The result is that of validateItems.
func (r *modelFieldsRun) validateJSON(ts *TS, st *validationState) *valError {
	v := r.v
	if r.in.js.Kind() != jiter.Object {
		return newValError(errModelType(v.modelName), r.in)
	}
	members := r.in.js.Object()

	// If several paths of a field match, an alias comes before the name of the
	// field, and for the same path a later member before an earlier one.
	var inputsBuf [16]lookupFieldInput
	inputs := inputsBuf[:]
	if len(v.fields) <= len(inputsBuf) {
		inputs = inputs[:len(v.fields)]
	} else {
		inputs = make([]lookupFieldInput, len(v.fields))
	}
	// The members that may be extra items.
	var extras jsonExtras
	keepExtras := r.extraMode != extraIgnore

	switch {
	case v.lookup.noAliases != nil:
		for i := range members {
			if vm.X_Py_CheckVisit(ts) {
				return errInternal
			}
			m := &members[i]
			if index, found := v.lookup.noAliases[m.Key]; found {
				inputs[index] = lookupFieldInput{lookupFieldByName(index), &m.Value}
			} else if keepExtras {
				extras.insert(m)
			}
		}
	case v.lookup.flat != nil:
		for i := range members {
			if vm.X_Py_CheckVisit(ts) {
				return errInternal
			}
			m := &members[i]
			keep := keepExtras
			for _, info := range v.lookup.flat[m.Key] {
				if offerFieldInput(inputs, info, &m.Value, r.lookup) && info.isMaximumPriorityFor(r.lookup) {
					keep = false
				}
			}
			if keep {
				extras.insert(m)
			}
		}
	default:
		if keepExtras {
			for i := range members {
				if vm.X_Py_CheckVisit(ts) {
					return errInternal
				}
				extras.insert(&members[i])
			}
		}
		v.lookup.nested.collectJSON(members, r.lookup, inputs, nil)
	}

	for i := range v.fields {
		f := &v.fields[i]
		var err *valError
		if value := inputs[i].value; value != nil {
			path := inputs[i].info.pathIn(&f.paths)
			if extra := extras.find(path.firstKey()); extra >= 0 {
				extras.items[extra].consumed = true
			}
			err = r.validateField(ts, f, path, jsonInput(value), st)
		} else {
			err = r.fieldDefault(ts, f, st)
		}
		if err != nil {
			return err
		}
	}

	for i := range extras.items {
		if vm.X_Py_CheckVisit(ts) {
			return errInternal
		}
		extra := &extras.items[i]
		if extra.consumed {
			continue
		}
		m := extra.member
		key := input{kind: inputJSONKey}
		if v.extrasKeysValidator != nil {
			text := jiter.StrValue(m.Key)
			key = jsonKeyInput(&text)
		}
		if err := r.validateExtra(ts, keyText{text: m.Key}, key, jsonInput(&m.Value), st); err != nil {
			return err
		}
	}
	return nil
}

// jsonExtras is the IndexMap of possible extra items: the last member for each
// key, in the place of the first one.
type jsonExtras struct {
	items []jsonExtra
	index map[string]int // of the keys of items, when these are many
}

type jsonExtra struct {
	member   *jiter.Member
	consumed bool // a field used it
}

// manyExtras is the number of items from which on there is an index.
const manyExtras = 16

// find returns the place of key in items, or -1.
func (e *jsonExtras) find(key string) int {
	if e.index != nil {
		if i, found := e.index[key]; found {
			return i
		}
		return -1
	}
	for i := range e.items {
		if e.items[i].member.Key == key {
			return i
		}
	}
	return -1
}

func (e *jsonExtras) insert(m *jiter.Member) {
	if i := e.find(m.Key); i >= 0 {
		e.items[i].member = m
		return
	}
	e.items = append(e.items, jsonExtra{member: m})
	switch {
	case e.index != nil:
		e.index[m.Key] = len(e.items) - 1
	case len(e.items) == manyExtras:
		e.index = make(map[string]int, 2*manyExtras)
		for i := range e.items {
			e.index[e.items[i].member.Key] = i
		}
	}
}

/* ----- validate_assignment */

// validateAssignment is validate_assignment: obj is a dict, which gets the new
// value.
func (v *modelFieldsValidator) validateAssignment(ts *TS, obj Value, field string, value Value, st *validationState) (Value, *valError) {
	dict, ok := asDict(ts, obj)
	if !ok {
		return vm.NULL, errInternal
	}
	extra := st.extraBehaviorOr(v.extraBehavior)
	var f *modelField
	for i := range v.fields {
		if v.fields[i].name == field {
			f = &v.fields[i]
			break
		}
	}
	var key Value
	if f != nil {
		key = f.key
	} else {
		key = vm.PyUnicode_FromString(field)
	}

	// The data for functions that validate has the other fields.
	data := vm.PyDict_Copy(ts, dict)
	if data.IsNULL() {
		return vm.NULL, errInternal
	}
	if vm.PyDict_DelItem(ts, data, key) < 0 {
		if !vm.PyErr_ExceptionMatches(ts, vm.PyExc_KeyError) {
			return vm.NULL, errInternal
		}
		vm.X_PyErr_Clear(ts)
	}

	oldData, oldName := st.data, st.fieldName
	st.data = data
	result, err := value, (*valError)(nil)
	switch {
	case f != nil && f.frozen:
		err = newValErrorLoc(errFrozenField(), pythonInput(value), f.loc)
	case f != nil:
		st.fieldName = f.key
		if result, err = f.validator.validate(ts, pythonInput(value), st); err != nil && err.kind == lineErrors {
			err.withOuterLocation(f.loc)
		}
	case extra != extraAllow:
		// Models take new attributes only when the extra behavior is allow.
		err = newValErrorLoc(errNoSuchAttribute(field), pythonInput(value), locText(field))
	case v.extrasValidator != nil:
		if result, err = v.extrasValidator.validate(ts, pythonInput(value), st); err != nil && err.kind == lineErrors {
			err.withOuterLocation(locText(field))
		}
	}
	st.data, st.fieldName = oldData, oldName
	if err != nil {
		return vm.NULL, err
	}
	if vm.PyDict_SetItem(ts, dict, key, result) < 0 {
		return vm.NULL, errInternal
	}

	newExtra := vm.Py_None
	if extra == extraAllow {
		if newExtra = v.splitExtra(ts, dict); newExtra.IsNULL() {
			return vm.NULL, errInternal
		}
	}
	fieldsSet := vm.PySet_New(ts, vm.NULL)
	if fieldsSet.IsNULL() || vm.PySet_Add(ts, fieldsSet, key) < 0 {
		return vm.NULL, errInternal
	}
	return vm.PyTuple_FromSlice([]Value{dict, newExtra, fieldsSet}), nil
}

// splitExtra leaves the fields in dict and returns a new dict with the other
// items, or NULL with an exception set.
func (v *modelFieldsValidator) splitExtra(ts *TS, dict Value) Value {
	fields := newFieldsDict(len(v.fields))
	for i := range v.fields {
		key := v.fields[i].key
		var value Value
		switch vm.PyDict_GetItemRef(ts, dict, key, &value) {
		case -1:
			return vm.NULL
		case 0:
			// The field is not in __dict__ for some reason: whatever comes
			// after this has to see to that.
			continue
		}
		if vm.PyDict_DelItem(ts, dict, key) < 0 || vm.PyDict_SetItem(ts, fields, key, value) < 0 {
			return vm.NULL
		}
	}
	extra := vm.PyDict_Copy(ts, dict)
	if extra.IsNULL() {
		return vm.NULL
	}
	vm.PyDict_Clear(dict)
	if vm.PyDict_Update(ts, dict, fields) < 0 {
		return vm.NULL
	}
	return extra
}
