// Translates src/lookup_key.rs: where a field is found in the input, by its
// name, by its aliases, and by paths into nested values.

package pydantic

import (
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

// pathItemKind is the variant of a PathItem.
type pathItemKind uint8

const (
	pathStr pathItemKind = iota // S: a key of a dict, or an attribute
	pathPos                     // Pos: an index of a list or a tuple, or an int key of a dict
	pathNeg                     // Neg: the same, below zero; n is the absolute value
)

// pathItem is PathItem.
type pathItem struct {
	kind pathItemKind
	key  Value  // the str as the schema has it, or the int
	text string // the text of the str
	n    uint64
}

// lookupPath is LookupPath: a str, and for few paths what follows it.
type lookupPath struct {
	first pathItem // always a pathStr
	rest  []pathItem
	keyID int // the number of the first key, for the validators with a keyIndex
}

// lookupPathCollection is LookupPathCollection: the paths by alias, and then
// the path by name, which is always there.
type lookupPathCollection struct {
	paths []lookupPath
}

// lookupType is LookupType: whether a field is looked up by its name, by its
// alias or by both.
type lookupType uint8

const (
	lookupName  lookupType = 1
	lookupAlias lookupType = 2
	lookupBoth  lookupType = 3
)

// lookupTypeFromBools is LookupType::from_bools. It returns false with
// ValueError set when both are false.
func lookupTypeFromBools(ts *TS, validateByAlias, validateByName bool) (lookupType, bool) {
	switch {
	case validateByAlias && validateByName:
		return lookupBoth, true
	case validateByAlias:
		return lookupAlias, true
	case validateByName:
		return lookupName, true
	}
	setError(ts, vm.PyExc_ValueError, "`validate_by_name` and `validate_by_alias` cannot both be set to `False`.")
	return 0, false
}

// matches is LookupType::matches.
func (t lookupType) matches(other lookupType) bool { return t&other != 0 }

/* ----- building */

// newStrPathItem makes the item of the str key, or returns false with
// UnicodeEncodeError set.
func newStrPathItem(ts *TS, key Value) (pathItem, bool) {
	text, ok := strUTF8(ts, key)
	return pathItem{kind: pathStr, key: key, text: text}, ok
}

// newPathItem is PathItem::from_py.
func newPathItem(ts *TS, v Value) (pathItem, bool) {
	if vm.PyUnicode_Check(v) {
		return newStrPathItem(ts, v)
	}
	if n, ok := extractU64(ts, v); ok {
		return pathItem{kind: pathPos, key: vm.PyLong_FromUnsignedLongLong(n), n: n}, true
	}
	vm.X_PyErr_Clear(ts)
	if n, ok := extractI64(ts, v); ok {
		return pathItem{kind: pathNeg, key: vm.PyLong_FromLong(n), n: -uint64(n)}, true
	}
	vm.X_PyErr_Clear(ts)
	setError(ts, vm.PyExc_TypeError, "Item in an alias path should be a string or int")
	return pathItem{}, false
}

// newLookupPath is LookupPath::from_list.
func newLookupPath(ts *TS, v Value) (lookupPath, bool) {
	var p lookupPath
	if !vm.PyList_Check(v) {
		notInstance(ts, v, "list")
		return p, false
	}
	n := vm.PyList_Size(ts, v)
	if n == 0 {
		return p, raiseSchemaError(ts, "Each alias path should have at least one element")
	}
	first := vm.PyList_GetItemRef(ts, v, 0)
	if !vm.PyUnicode_Check(first) {
		setError(ts, vm.PyExc_TypeError, "The first item in an alias path should be a string")
		return p, false
	}
	var ok bool
	if p.first, ok = newStrPathItem(ts, first); !ok {
		return p, false
	}
	// The __index__ of an item can change the list.
	for i := 1; i < n && i < vm.PyList_Size(ts, v); i++ {
		item, ok := newPathItem(ts, vm.PyList_GetItemRef(ts, v, i))
		if !ok {
			return p, false
		}
		p.rest = append(p.rest, item)
	}
	return p, true
}

// newLookupPaths is LookupPath::from_mulitiple_list.
func newLookupPaths(ts *TS, v Value) ([]lookupPath, bool) {
	if !vm.PyList_Check(v) {
		notInstance(ts, v, "list")
		return nil, false
	}
	n := vm.PyList_Size(ts, v)
	if n == 0 {
		return nil, raiseSchemaError(ts, "Lookup paths should have at least one element")
	}
	paths := make([]lookupPath, 0, n+1)
	for i := 0; i < n && i < vm.PyList_Size(ts, v); i++ {
		p, ok := newLookupPath(ts, vm.PyList_GetItemRef(ts, v, i))
		if !ok {
			return nil, false
		}
		paths = append(paths, p)
	}
	return paths, true
}

// extractValidationAlias is the FromPyObject of ValidationAlias with
// into_paths: v is a str, a path (a list of str and int) or a list of paths.
// It returns false with TypeError set when v is none of them.
func extractValidationAlias(ts *TS, v Value) ([]lookupPath, bool) {
	var errs [3]string
	if !vm.PyUnicode_Check(v) {
		notInstance(ts, v, "str")
	} else if first, ok := newStrPathItem(ts, v); ok {
		return []lookupPath{{first: first}}, true
	}
	errs[0] = takeErrorText(ts)
	if p, ok := newLookupPath(ts, v); ok {
		return []lookupPath{p}, true
	}
	errs[1] = takeErrorText(ts)
	if paths, ok := newLookupPaths(ts, v); ok {
		return paths, true
	}
	errs[2] = takeErrorText(ts)

	var b strings.Builder
	b.WriteString("failed to extract enum ValidationAlias ('Str | AliasPath | AliasChoices')")
	for i, variant := range [...]string{"Str", "AliasPath", "AliasChoices"} {
		b.WriteString("\n- variant " + variant + " (" + variant + "): TypeError: failed to extract field ValidationAlias::" +
			variant + ".0, caused by " + errs[i])
	}
	setError(ts, vm.PyExc_TypeError, b.String())
	return nil, false
}

// newLookupPathCollection is LookupPathCollection::new with the extraction of
// the alias: validationAlias is the value of "validation_alias" in the schema,
// or NULL, and fieldName is a str. It returns false with an exception set on
// failure.
func newLookupPathCollection(ts *TS, validationAlias, fieldName Value) (lookupPathCollection, bool) {
	var paths []lookupPath
	if !validationAlias.IsNULL() {
		var ok bool
		if paths, ok = extractValidationAlias(ts, validationAlias); !ok {
			return lookupPathCollection{}, false
		}
	}
	name, ok := newStrPathItem(ts, fieldName)
	if !ok {
		return lookupPathCollection{}, false
	}
	return lookupPathCollection{paths: append(paths, lookupPath{first: name})}, true
}

/* ----- LookupPathCollection */

// byName is the field by_name.
func (c *lookupPathCollection) byName() *lookupPath { return &c.paths[len(c.paths)-1] }

// byAlias is the field by_alias.
func (c *lookupPathCollection) byAlias() []lookupPath { return c.paths[:len(c.paths)-1] }

// lookupPaths is lookup_paths: the paths to try for t, in order. There is
// always one at least, because a field without an alias is looked up by name.
//
// try_lookup is a loop over them that ends at the first path that finds
// something or fails.
func (c *lookupPathCollection) lookupPaths(t lookupType) []lookupPath {
	aliases := len(c.paths) - 1
	switch {
	case aliases == 0 || t == lookupBoth:
		return c.paths
	case t == lookupAlias:
		return c.paths[:aliases]
	}
	return c.paths[aliases:]
}

// errorLoc is error_loc: the location of the error of a missing field.
func (c *lookupPathCollection) errorLoc(t lookupType, locByAlias bool) location {
	if locByAlias && t.matches(lookupAlias) && len(c.paths) > 1 {
		return c.paths[0].loc()
	}
	return c.byName().loc()
}

/* ----- LookupPath */

// firstKey is first_key.
func (p *lookupPath) firstKey() string { return p.first.text }

// String is the Display of LookupPath, such as 'a'.'b'.0.
func (p *lookupPath) String() string {
	if len(p.rest) == 0 {
		return p.first.String()
	}
	var b strings.Builder
	b.WriteString(p.first.String())
	for i := range p.rest {
		b.WriteByte('.')
		b.WriteString(p.rest[i].String())
	}
	return b.String()
}

// loc is loc: the path as a location.
func (p *lookupPath) loc() location {
	loc := make(location, 0, 1+len(p.rest))
	for i := len(p.rest) - 1; i >= 0; i-- {
		loc = append(loc, p.rest[i].toLocItem())
	}
	return append(loc, locPyStr(p.first.key, p.first.text))
}

// applyErrorLoc is apply_error_loc: it adds the place of the field to the
// location of l.
func (p *lookupPath) applyErrorLoc(l *lineError, locByAlias bool, fieldName string) {
	if !locByAlias {
		l.loc = append(l.loc, locText(fieldName))
		return
	}
	for i := len(p.rest) - 1; i >= 0; i-- {
		l.loc = append(l.loc, p.rest[i].toLocItem())
	}
	l.loc = append(l.loc, locPyStr(p.first.key, p.first.text))
}

// The lookups in Python objects return NULL and true when there is nothing at
// the path, and false when an exception is set.

// pyGetDictItem is py_get_dict_item: the lookup in a dict.
func (p *lookupPath) pyGetDictItem(ts *TS, dict Value) (Value, bool) {
	var v Value
	if vm.PyDict_GetItemRef(ts, dict, p.first.key, &v) < 0 {
		return vm.NULL, false
	}
	if len(p.rest) != 0 {
		return p.followItems(ts, v), true
	}
	return v, true
}

// pyGetMappingItem is py_get_mapping_item: the lookup with the method get of
// a mapping.
func (p *lookupPath) pyGetMappingItem(ts *TS, mapping Value) (Value, bool) {
	v, ok := mappingGet(ts, mapping, p.first.key)
	if !ok {
		return vm.NULL, false
	}
	return p.followItems(ts, v), true
}

// followItems looks up what follows the first item of the path in v, which is
// NULL when the first item was not found.
func (p *lookupPath) followItems(ts *TS, v Value) Value {
	for i := range p.rest {
		if v.IsNULL() {
			break
		}
		v = p.rest[i].pyGetItem(ts, v)
	}
	return v
}

// pyGetStringMappingItem is py_get_string_mapping_item: the lookup in the dict
// of an inputStrings. It returns false when there is nothing at the path.
func (p *lookupPath) pyGetStringMappingItem(ts *TS, dict Value) (input, bool, *valError) {
	v, ok := p.pyGetDictItem(ts, dict)
	if !ok {
		return input{}, false, errInternal
	}
	if v.IsNULL() {
		return input{}, false, nil
	}
	in, err := newStringMappingValue(v)
	return in, err == nil, err
}

// newStringMappingValue is StringMapping::new_value: a str or a dict.
func newStringMappingValue(v Value) (input, *valError) {
	if vm.PyUnicode_Check(v) || vm.PyDict_Check(v) {
		return stringsInput(v), nil
	}
	return input{}, newValError(errStringType(), pythonInput(v))
}

// simplePyGetAttr is simple_py_get_attr: the lookup in the attributes of an
// object.
func (p *lookupPath) simplePyGetAttr(ts *TS, obj Value) (Value, bool) {
	var v Value
	if vm.PyObject_GetOptionalAttr(ts, obj, p.first.key, &v) < 0 {
		return vm.NULL, false
	}
	for i := range p.rest {
		if v.IsNULL() {
			break
		}
		var ok bool
		if v, ok = p.rest[i].pyGetAttrs(ts, v); !ok {
			return vm.NULL, false
		}
	}
	return v, true
}

// pyGetAttr is py_get_attr: the lookup in the dict kwargs, which can be NULL,
// and then in the attributes of obj. An exception of an attribute becomes the
// error get_attribute_error.
func (p *lookupPath) pyGetAttr(ts *TS, obj, kwargs Value) (Value, *valError) {
	if !kwargs.IsNULL() {
		v, ok := p.pyGetDictItem(ts, kwargs)
		if !ok {
			vm.X_PyErr_Clear(ts)
		} else if !v.IsNULL() {
			return v, nil
		}
	}
	v, ok := p.simplePyGetAttr(ts, obj)
	if !ok {
		return vm.NULL, newValError(errGetAttributeError(pyErrString(ts)), pythonInput(obj))
	}
	return v, nil
}

// jsonGet is json_get: the lookup in the members of a JSON object, or nil.
// The last of several members with one key counts.
func (p *lookupPath) jsonGet(members []jiter.Member) *jiter.Value {
	v := lastMember(members, p.first.text)
	for i := range p.rest {
		if v == nil {
			break
		}
		v = p.rest[i].jsonGet(v)
	}
	return v
}

func lastMember(members []jiter.Member, key string) *jiter.Value {
	for i := len(members) - 1; i >= 0; i-- {
		if members[i].Key == key {
			return &members[i].Value
		}
	}
	return nil
}

// getItem is ValidatedDict::get_item: what the path finds in the dict, or
// false.
func (d *validatedDict) getItem(ts *TS, p *lookupPath) (input, bool, *valError) {
	var v Value
	ok := true
	switch d.kind {
	case dictExact:
		v, ok = p.pyGetDictItem(ts, d.py)
	case dictMapping:
		v, ok = p.pyGetMappingItem(ts, d.py)
	case dictGetAttr:
		var err *valError
		if v, err = p.pyGetAttr(ts, d.py, d.kwargs); err != nil {
			return input{}, false, err
		}
	case dictStrings:
		return p.pyGetStringMappingItem(ts, d.py)
	case dictJSON:
		value := p.jsonGet(d.js)
		return jsonInput(value), value != nil, nil
	}
	if !ok {
		return input{}, false, errInternal
	}
	return pythonInput(v), !v.IsNULL(), nil
}

/* ----- PathItem */

// String is the Display of PathItem.
func (item *pathItem) String() string {
	switch item.kind {
	case pathPos:
		return strconv.FormatUint(item.n, 10)
	case pathNeg:
		return "-" + strconv.FormatUint(item.n, 10)
	}
	return "'" + item.text + "'"
}

// toLocItem is to_loc_item.
func (item *pathItem) toLocItem() locItem {
	switch item.kind {
	case pathPos:
		return locInt(int64(item.n))
	case pathNeg:
		return locInt(-int64(item.n))
	}
	return locPyStr(item.key, item.text)
}

// pyGetItem is py_get_item: v[item], or NULL when that fails for any reason.
func (item *pathItem) pyGetItem(ts *TS, v Value) Value {
	// Strings are not indexed.
	if vm.PyUnicode_Check(v) {
		return vm.NULL
	}
	r := vm.PyObject_GetItem(ts, v, item.key)
	if r.IsNULL() {
		vm.X_PyErr_Clear(ts)
	}
	return r
}

// pyGetAttrs is py_get_attrs: an attribute, or an item of a dict, or for an
// index an item of anything.
func (item *pathItem) pyGetAttrs(ts *TS, v Value) (Value, bool) {
	if item.kind != pathStr {
		return item.pyGetItem(ts, v), true
	}
	var r Value
	switch {
	case vm.PyDict_CheckExact(v):
		if vm.PyDict_GetItemRef(ts, v, item.key, &r) < 0 {
			return vm.NULL, false
		}
	case vm.PyDict_Check(v):
		// Through the type, so that a subclass of dict can have its own
		// __getitem__.
		if r = vm.PyObject_GetItem(ts, v, item.key); r.IsNULL() {
			vm.X_PyErr_Clear(ts)
		}
	default:
		if vm.PyObject_GetOptionalAttr(ts, v, item.key, &r) < 0 {
			return vm.NULL, false
		}
	}
	return r, true
}

// jsonGet is json_get of PathItem.
func (item *pathItem) jsonGet(v *jiter.Value) *jiter.Value {
	switch v.Kind() {
	case jiter.Object:
		if item.kind == pathStr {
			return lastMember(v.Object(), item.text)
		}
	case jiter.Array:
		items := v.Array()
		size := uint64(len(items))
		switch {
		case item.kind == pathPos && item.n < size:
			return &items[item.n]
		case item.kind == pathNeg && item.n <= size:
			return &items[size-item.n]
		}
	}
	return nil
}

// mappingGet is mapping_get of src/tools.rs: mapping.get(key,
// PydanticUndefined), with NULL for a key that is not there.
func mappingGet(ts *TS, mapping, key Value) (Value, bool) {
	undefined := stateOf(ts).undefined
	v := vm.PyObject_CallMethodObjArgs(ts, mapping, strGet.value(ts), key, undefined)
	if v.IsNULL() {
		return vm.NULL, false
	}
	if vm.Is(v, undefined) {
		return vm.NULL, true
	}
	return v, true
}

/* ----- repr */

func (c *lookupPathCollection) debugNode() any {
	aliases := debugList{}
	for i := range c.byAlias() {
		aliases = append(aliases, &c.paths[i])
	}
	return debugStruct{"LookupPathCollection", []debugField{{"by_name", c.byName()}, {"by_alias", aliases}}}
}

func (p *lookupPath) debugNode() any {
	rest := debugList{}
	for i := range p.rest {
		rest = append(rest, &p.rest[i])
	}
	return debugStruct{"LookupPath", []debugField{{"first_item", debugTuple{"PathItemString", []any{p.first.text}}}, {"rest", rest}}}
}

func (item *pathItem) debugNode() any {
	switch item.kind {
	case pathPos:
		return debugTuple{"Pos", []any{item.n}}
	case pathNeg:
		return debugTuple{"Neg", []any{item.n}}
	}
	return debugTuple{"S", []any{debugTuple{"PathItemString", []any{item.text}}}}
}
