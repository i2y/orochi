// What typed dicts, dataclasses and named tuples share: the keys of the input
// that no field has used, and the checks when their validators are built.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// keyIndex numbers the first keys of all the lookup paths of the fields of a
// schema.
//
// orochi: the crate collects the keys that the fields use in a set of strings,
// for each input; here the set is a bitmap over these numbers.
type keyIndex struct {
	ids   map[string]int
	names []bool // whether the key is the name of a field
}

func newKeyIndex(collections []*lookupPathCollection) keyIndex {
	k := keyIndex{ids: make(map[string]int, len(collections))}
	for _, c := range collections {
		for i := range c.paths {
			p := &c.paths[i]
			id, found := k.ids[p.firstKey()]
			if !found {
				id = len(k.names)
				k.ids[p.firstKey()] = id
				k.names = append(k.names, false)
			}
			p.keyID = id
			if p == c.byName() {
				k.names[id] = true
			}
		}
	}
	return k
}

// usedKeys is the set of the first keys that were used (used_keys): a bit for
// the number of each. It has no slice of itself, so it can be on the stack.
type usedKeys struct {
	first uint64   // the numbers below 64
	more  []uint64 // the numbers from 64 on
	count int
}

func (u *usedKeys) init(k *keyIndex) {
	if n := len(k.names); n > 64 {
		u.more = make([]uint64, (n-1)/64)
	}
}

func (u *usedKeys) insert(p *lookupPath) {
	word, bit := &u.first, uint64(1)<<(p.keyID%64)
	if p.keyID >= 64 {
		word = &u.more[p.keyID/64-1]
	}
	if *word&bit == 0 {
		*word |= bit
		u.count++
	}
}

func (u *usedKeys) has(id int) bool {
	word := u.first
	if id >= 64 {
		word = u.more[id/64-1]
	}
	return word&(1<<(id%64)) != 0
}

// contains reports whether a field used key; isName whether key is the name of
// a field.
func (u *usedKeys) contains(k *keyIndex, key string) (used, isName bool) {
	id, found := k.ids[key]
	return found && u.has(id), found && k.names[id]
}

// keyText is a key as a str: the EitherString of validate_str(true, false).
type keyText struct {
	text string
	py   Value // the str, or NULL when it has to be made
}

// validateKey validates the key of an item of the input as a str. A key that
// is none gives the lines of the error as bad; err is an error that ends the
// validation.
func validateKey(ts *TS, key input) (k keyText, bad, err *valError) {
	switch {
	case key.kind == inputJSONKey:
		return keyText{text: key.js.Str()}, nil, nil
	case !vm.PyUnicode_Check(key.py):
		return k, newValError(errStringType(), key), nil
	}
	text, ok := strUTF8(ts, key.py)
	if ok {
		k.text = text
		// A str of a subclass becomes a plain one, except in a mapping of
		// strings.
		if key.kind == inputStrings || vm.PyUnicode_CheckExact(key.py) {
			k.py = key.py
		}
		return k, nil, nil
	}
	vm.PyErr_Clear(ts)
	e := newValErrorValue(errStringUnicode(), inputValue{py: key.py})
	if key.kind == inputStrings || vm.PyUnicode_CheckExact(key.py) {
		return k, nil, e
	}
	return k, e, nil
}

// toObject is as_py_string.
func (k keyText) toObject(ts *TS, st *validationState) Value {
	if !k.py.IsNULL() {
		return k.py
	}
	return newPyString(ts, k.text, false, st.extra.cacheStr)
}

// fieldErrors collects the errors of the fields.
type fieldErrors []lineError

// add adds one error with a location.
func (e *fieldErrors) add(typ errorType, in input, loc location) {
	*e = append(*e, lineError{typ: typ, loc: loc, input: in.asErrorValue()})
}

// extend adds the lines of err as they are.
func (e *fieldErrors) extend(err *valError) { *e = append(*e, err.lines...) }

// extendAt adds the lines of err below item.
func (e *fieldErrors) extendAt(err *valError, item locItem) { e.extend(err.withOuterLocation(item)) }

// extendPath adds the lines of err below the place of a field.
func (e *fieldErrors) extendPath(err *valError, p *lookupPath, locByAlias bool, fieldName string) {
	for i := range err.lines {
		p.applyErrorLoc(&err.lines[i], locByAlias, fieldName)
	}
	e.extend(err)
}

// invalidKey adds the error of a key that is no str.
func (e *fieldErrors) invalidKey(ts *TS, bad *valError, key input) {
	bad.withOuterLocation(key.locItem(ts))
	for i := range bad.lines {
		bad.lines[i].typ = errInvalidKey()
	}
	e.extend(bad)
}

// err returns the errors, or nil when there are none.
func (e fieldErrors) err() *valError {
	if len(e) == 0 {
		return nil
	}
	return newValErrorLines(e)
}

// defaultOptions are the options of a `default` validator that the builders
// look at (CombinedValidator::WithDefault).
type defaultOptions interface {
	hasDefault() bool
	omitOnError() bool
}

func hasDefault(v validator) bool {
	d, ok := v.(defaultOptions)
	return ok && d.hasDefault()
}

func omitsOnError(v validator) bool {
	d, ok := v.(defaultOptions)
	return ok && d.omitOnError()
}

// aliasOptions are the options of the config about aliases.
type aliasOptions struct {
	locByAlias      bool
	validateByAlias optBool
	validateByName  optBool
}

// read reads the options from config, a dict or NULL.
func (o *aliasOptions) read(ts *TS, config Value) bool {
	locByAlias, ok := schemaBool(ts, config, strLocByAlias)
	if !ok {
		return false
	}
	o.locByAlias = locByAlias.or(true)
	if o.validateByAlias, ok = schemaBool(ts, config, strValidateByAlias); !ok {
		return false
	}
	o.validateByName, ok = schemaBool(ts, config, strValidateByName)
	return ok
}

// lookupType returns how the fields are looked up in this validation, or false
// with ValueError set.
func (o *aliasOptions) lookupType(ts *TS, st *validationState) (lookupType, bool) {
	return lookupTypeFromBools(ts, st.validateByAliasOr(o.validateByAlias), st.validateByNameOr(o.validateByName))
}

// buildExtrasValidator builds the validator of key in the schema, which is for
// extra items; nil when the schema has none.
func buildExtrasValidator(ts *TS, schema, config Value, key internedString, extra extraBehavior,
	defs *definitionsBuilder) (validator, bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return nil, ok
	}
	if extra != extraAllow {
		return nil, raiseSchemaError(ts, "%s can only be used if extra_behavior=allow", key)
	}
	return buildValidator(ts, v, config, defs)
}

// buildFieldValidator builds the validator of a field from its dict. format
// is the start of the SchemaError, with a verb for the name.
func buildFieldValidator(ts *TS, field, config Value, format, name string, defs *definitionsBuilder) (validator, bool) {
	schema, ok := schemaReq(ts, field, strSchema)
	if !ok {
		return nil, false
	}
	v, ok := buildValidator(ts, schema, config, defs)
	if !ok {
		if vm.PyErr_ExceptionMatches(ts, vm.PyExc_RecursionError) {
			return nil, false // it comes as it is, as from buildValidator
		}
		return nil, raiseSchemaError(ts, format+":\n  %s", name, takeErrorText(ts))
	}
	return v, true
}

// buildLookupPaths builds the lookup paths of the field name, a str, from its
// dict.
func buildLookupPaths(ts *TS, field, name Value) (lookupPathCollection, bool) {
	alias, ok := schemaGet(ts, field, strValidationAlias)
	if !ok {
		return lookupPathCollection{}, false
	}
	return newLookupPathCollection(ts, alias, name)
}

// classNameOf returns the __name__ of the class cls.
func classNameOf(ts *TS, cls Value) (string, bool) {
	name := vm.PyObject_GetAttr(ts, cls, strDunderName.value(ts))
	if name.IsNULL() {
		return "", false
	}
	return extractStr(ts, name)
}

// schemaReqName is get_as_req for the name of a field: the str and its text.
func schemaReqName(ts *TS, field Value) (key Value, name string, ok bool) {
	if key, ok = schemaReq(ts, field, strName); !ok {
		return key, "", false
	}
	name, ok = extractStr(ts, key)
	return key, name, ok
}

// schemaReqStrs is get_as_req::<Vec<Py<PyString>>>: the items of a sequence of
// str that is no str itself.
func schemaReqStrs(ts *TS, d Value, key internedString) ([]Value, bool) {
	v, ok := schemaReq(ts, d, key)
	if !ok {
		return nil, false
	}
	if vm.PyUnicode_Check(v) {
		setError(ts, vm.PyExc_TypeError, "Can't extract `str` to `Vec`")
		return nil, false
	}
	if !vm.PySequence_Check(v) {
		notInstance(ts, v, "Sequence")
		return nil, false
	}
	it := vm.PyObject_GetIter(ts, v)
	if it.IsNULL() {
		return nil, false
	}
	var out []Value
	for {
		if vm.X_Py_CheckVisit(ts) {
			return nil, false
		}
		item := vm.PyIter_Next(ts, it)
		if item.IsNULL() {
			return out, vm.PyErr_Occurred(ts) == nil
		}
		if !vm.PyUnicode_Check(item) {
			notInstance(ts, item, "str")
			return nil, false
		}
		out = append(out, item)
	}
}

// newFieldsDict returns an empty dict with room for n fields.
//
// orochi: a schema with more fields than that rarely gets them all, so the dict
// grows when it has to.
func newFieldsDict(n int) Value { return vm.X_PyDict_NewPresized(min(n, 40)) }

/* ----- repr */

func (e extraBehavior) debugNode() any {
	switch e {
	case extraAllow:
		return debugRaw("Allow")
	case extraForbid:
		return debugRaw("Forbid")
	}
	return debugRaw("Ignore")
}
