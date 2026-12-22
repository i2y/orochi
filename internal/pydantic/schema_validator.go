// Translates the class SchemaValidator of src/validators/mod.rs.

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// schemaValidatorObject is SchemaValidator.
type schemaValidatorObject struct {
	vm.Object
	validator   validator
	definitions *definitionTable[validator]
	// schema and config are what the object was made from, for __reduce__;
	// config is NULL when it was empty.
	schema Value
	config Value
	title  Value
	// hideInput is hide_input_in_errors, and errorCause validation_error_cause.
	hideInput  bool
	errorCause bool
	cacheStr   stringCacheMode
}

// GCTree is impl_py_gc_traverse!(SchemaValidator): the validators are the
// object's own. The handlers of wrap functions and the iterators of generators
// share them and do not have this method.
func (v *schemaValidatorObject) GCTree() []any { return []any{v.validator, v.definitions} }

func init() {
	method := func(name, parameters string, f vm.MethFastcallKw) vm.PyMethodDef {
		return vm.PyMethodDef{
			MlName: name, MlMeth: f, MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
			MlDoc: name + "($self, " + parameters + ")\n--\n\n",
		}
	}
	registerClass(classSchemaValidator, &classSpec{
		name:          "SchemaValidator",
		basicsize:     120,
		layout:        vm.LayoutOf[schemaValidatorObject](0),
		textSignature: "(schema, config=None, _use_prebuilt=True)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newSchemaValidator
			t.TpRepr = schemaValidatorRepr
			t.TpMethods = []vm.PyMethodDef{
				method("validate_python", "input, *, strict=None, extra=None, from_attributes=None, context=None, "+
					"self_instance=None, allow_partial=..., by_alias=None, by_name=None", validatePython),
				method("isinstance_python", "input, *, strict=None, extra=None, from_attributes=None, context=None, "+
					"self_instance=None, by_alias=None, by_name=None", isinstancePython),
				method("validate_json", "input, *, strict=None, extra=None, context=None, self_instance=None, "+
					"allow_partial=..., by_alias=None, by_name=None", validateJSON),
				method("validate_strings", "input, *, strict=None, extra=None, context=None, allow_partial=..., "+
					"by_alias=None, by_name=None", validateStrings),
				method("validate_assignment", "obj, field_name, field_value, *, strict=None, extra=None, "+
					"from_attributes=None, context=None, by_alias=None, by_name=None", validateAssignmentMethod),
				method("get_default_value", "*, strict=None, context=None", getDefaultValue),
				noargs("__reduce__", schemaValidatorReduce),
			}
			t.TpMembers = []vm.PyMemberDef{{
				Name:     "title",
				Get:      func(_ *TS, self Value) Value { return vm.ObjectOf[schemaValidatorObject](self).title },
				ReadOnly: true,
			}}
		},
	})
}

var schemaValidatorNew = signature{
	function:   "SchemaValidator.__new__",
	positional: []string{"schema", "config", "_use_prebuilt"},
	required:   1,
}

func newSchemaValidator(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [3]Value
	if !schemaValidatorNew.parseTuple(ts, args, kwds, a[:]) {
		return vm.NULL
	}
	schema := a[0]
	config, ok := argOptDict(ts, a[1], "config")
	if !ok {
		return vm.NULL
	}
	// _use_prebuilt is false when a class is rebuilt, so that no stale
	// validator is used.
	usePrebuilt, ok := argBool(ts, a[2], "_use_prebuilt", true)
	if !ok {
		return vm.NULL
	}

	defs := newDefinitionsBuilder[validator](usePrebuilt)
	v, ok := buildValidator(ts, schema, config, defs)
	if !ok {
		return vm.NULL
	}
	definitions, ok := defs.finish(ts)
	if !ok {
		return vm.NULL
	}
	title, ok := schemaGet(ts, config, strTitle)
	if !ok {
		return vm.NULL
	}
	if title.IsNULL() {
		title = vm.PyUnicode_FromString(v.getName())
	}
	hideInput, ok := schemaBool(ts, config, strHideInputInErrors)
	if !ok {
		return vm.NULL
	}
	errorCause, ok := schemaBool(ts, config, strValidationErrorCause)
	if !ok {
		return vm.NULL
	}
	cacheStr, ok := schemaStringCacheMode(ts, config)
	if !ok {
		return vm.NULL
	}

	self := vm.PyType_GenericAlloc(ts, t, 0)
	if self.IsNULL() {
		return vm.NULL
	}
	sv := vm.ObjectOf[schemaValidatorObject](self)
	sv.validator, sv.definitions = v, definitions
	sv.schema = schema
	if !config.IsNULL() && vm.PyDict_Size(ts, config) != 0 {
		sv.config = config
	}
	sv.title = title
	sv.hideInput, sv.errorCause = hideInput.or(false), errorCause.or(false)
	sv.cacheStr = cacheStr
	return self
}

// schemaStringCacheMode is get_as::<StringCacheMode> of "cache_strings", which
// is All without the key.
func schemaStringCacheMode(ts *TS, config Value) (stringCacheMode, bool) {
	v, ok := schemaGet(ts, config, strCacheStrings)
	if !ok || v.IsNULL() {
		return cacheStringsAll, ok
	}
	return extractStringCacheMode(ts, v)
}

/* ----- the arguments that the methods share */

// takeState returns a zero state for a validation, and dropState takes it
// back: an interpreter keeps one, so that a validation does not allocate it. A
// validation that starts within another one gets a new state.
func takeState(ts *TS) *validationState {
	m := stateOf(ts)
	st := m.validation
	if st == nil {
		return new(validationState)
	}
	m.validation = nil
	return st
}

func dropState(ts *TS, st *validationState) {
	keys := st.recursion.keys
	*st = validationState{}
	st.recursion.keys = keys[:0]
	stateOf(ts).validation = st
}

// validationArgs are the keyword arguments of the methods; the zero value has
// the defaults.
type validationArgs struct {
	strict, extra, fromAttributes, context, selfInstance, allowPartial, byAlias, byName Value
}

// state puts the arguments into a new state, which the caller gives to
// dropState. It returns nil with an exception set when one has the wrong type.
// The errors come in the order of the parameters, those of the value of extra
// after them.
func (a *validationArgs) state(ts *TS, sv *schemaValidatorObject, inputType inputKind) *validationState {
	st := takeState(ts)
	st.extra.inputType = inputType
	st.extra.cacheStr = sv.cacheStr
	if a != nil && !a.fill(ts, st) {
		dropState(ts, st)
		return nil
	}
	return st
}

func (a *validationArgs) fill(ts *TS, st *validationState) bool {
	var ok bool
	if st.extra.strict, ok = argOptBool(ts, a.strict, "strict"); !ok {
		return false
	}
	extra, ok := argOptStr(ts, a.extra, "extra")
	if !ok {
		return false
	}
	if st.extra.fromAttributes, ok = argOptBool(ts, a.fromAttributes, "from_attributes"); !ok {
		return false
	}
	st.extra.context = argOpt(a.context)
	st.selfInstance = argOpt(a.selfInstance)
	if st.allowPartial, ok = argPartialMode(ts, a.allowPartial, "allow_partial"); !ok {
		return false
	}
	if st.extra.byAlias, ok = argOptBool(ts, a.byAlias, "by_alias"); !ok {
		return false
	}
	if st.extra.byName, ok = argOptBool(ts, a.byName, "by_name"); !ok {
		return false
	}
	if extra.IsNULL() {
		return true
	}
	s, ok := strUTF8(ts, extra)
	if !ok {
		return false
	}
	if st.extra.extraBehavior, ok = extraBehaviorOf(s); !ok {
		setError(ts, vm.PyExc_ValueError, "SchemaError: Invalid extra_behavior: `"+s+"`")
	}
	return ok
}

// raise is prepare_validation_err: it raises the exception for e and returns
// NULL.
func (sv *schemaValidatorObject) raise(ts *TS, e *valError, inputType inputKind) Value {
	return raiseValError(ts, sv.title, inputType, e, nil, sv.hideInput, sv.errorCause)
}

/* ----- the methods */

var validatePythonSignature = signature{
	function:   "SchemaValidator.validate_python",
	positional: []string{"input"},
	required:   1,
	keywordOnly: []string{"strict", "extra", "from_attributes", "context", "self_instance", "allow_partial",
		"by_alias", "by_name"},
}

func validatePython(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	var in Value
	var st *validationState
	if len(args) == 1 && kwnames == nil {
		in = args[0]
		st = (*validationArgs)(nil).state(ts, sv, inputPython)
	} else {
		var a [9]Value
		if !validatePythonSignature.parse(ts, args, kwnames, a[:]) {
			return vm.NULL
		}
		in = a[0]
		st = (&validationArgs{a[1], a[2], a[3], a[4], a[5], a[6], a[7], a[8]}).state(ts, sv, inputPython)
	}
	if st == nil {
		return vm.NULL
	}
	v, err := sv.validator.validate(ts, pythonInput(in), st)
	dropState(ts, st)
	if err != nil {
		return sv.raise(ts, err, inputPython)
	}
	return v
}

var isinstancePythonSignature = signature{
	function:   "SchemaValidator.isinstance_python",
	positional: []string{"input"},
	required:   1,
	keywordOnly: []string{"strict", "extra", "from_attributes", "context", "self_instance", "by_alias",
		"by_name"},
}

func isinstancePython(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	var a [8]Value
	if !isinstancePythonSignature.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	st := (&validationArgs{a[1], a[2], a[3], a[4], a[5], vm.NULL, a[6], a[7]}).state(ts, sv, inputPython)
	if st == nil {
		return vm.NULL
	}
	_, err := sv.validator.validate(ts, pythonInput(a[0]), st)
	dropState(ts, st)
	switch {
	case err == nil:
		return vm.Py_True
	case err.kind == lineErrors:
		return vm.Py_False
	}
	return sv.raise(ts, err, inputPython)
}

var validateJSONSignature = signature{
	function:    "SchemaValidator.validate_json",
	positional:  []string{"input"},
	required:    1,
	keywordOnly: []string{"strict", "extra", "context", "self_instance", "allow_partial", "by_alias", "by_name"},
}

func validateJSON(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	var a [8]Value
	if !validateJSONSignature.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	st := (&validationArgs{a[1], a[2], vm.NULL, a[3], a[4], a[5], a[6], a[7]}).state(ts, sv, inputJSON)
	if st == nil {
		return vm.NULL
	}
	v, err := sv.validateJSON(ts, pythonInput(a[0]), st)
	dropState(ts, st)
	if err != nil {
		return sv.raise(ts, err, inputJSON)
	}
	return v
}

// validateJSON is _validate_json.
func (sv *schemaValidatorObject) validateJSON(ts *TS, in input, st *validationState) (Value, *valError) {
	data, _, err := jsonBytes(ts, in)
	if err != nil {
		return vm.NULL, err
	}
	value, err := parseJSON(ts, in, data, st.allowPartial)
	if err != nil {
		return vm.NULL, err
	}
	return sv.validator.validate(ts, jsonInput(value), st)
}

var validateStringsSignature = signature{
	function:    "SchemaValidator.validate_strings",
	positional:  []string{"input"},
	required:    1,
	keywordOnly: []string{"strict", "extra", "context", "allow_partial", "by_alias", "by_name"},
}

func validateStrings(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	var a [7]Value
	if !validateStringsSignature.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	in, err := newStringsValue(a[0])
	if err != nil && !a[2].IsNULL() && vm.PyUnicode_Check(a[2]) {
		a[2] = vm.NULL // the error of the input comes before that of the text of extra
	}
	st := (&validationArgs{a[1], a[2], vm.NULL, a[3], vm.NULL, a[4], a[5], a[6]}).state(ts, sv, inputStrings)
	if st == nil {
		return vm.NULL
	}
	var v Value
	if err == nil {
		v, err = sv.validator.validate(ts, in, st)
	}
	dropState(ts, st)
	if err != nil {
		return sv.raise(ts, err, inputStrings)
	}
	return v
}

var validateAssignmentSignature = signature{
	function:    "SchemaValidator.validate_assignment",
	positional:  []string{"obj", "field_name", "field_value"},
	required:    3,
	keywordOnly: []string{"strict", "extra", "from_attributes", "context", "by_alias", "by_name"},
}

func validateAssignmentMethod(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	var a [9]Value
	if !validateAssignmentSignature.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	field, ok := argStr(ts, a[1], "field_name")
	if !ok {
		return vm.NULL
	}
	st := (&validationArgs{a[3], a[4], a[5], a[6], vm.NULL, vm.NULL, a[7], a[8]}).state(ts, sv, inputPython)
	if st == nil {
		return vm.NULL
	}
	st.fieldName = a[1]
	v, err := validateAssignment(ts, sv.validator, a[0], field, a[2], st)
	dropState(ts, st)
	if err != nil {
		return sv.raise(ts, err, inputPython)
	}
	return v
}

var getDefaultValueSignature = signature{
	function:    "SchemaValidator.get_default_value",
	keywordOnly: []string{"strict", "context"},
}

func getDefaultValue(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	var a [2]Value
	if !getDefaultValueSignature.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	st := (&validationArgs{strict: a[0], context: a[1]}).state(ts, sv, inputPython)
	if st == nil {
		return vm.NULL
	}
	v, ok, err := defaultValue(ts, sv.validator, nil, st)
	dropState(ts, st)
	switch {
	case err != nil:
		return sv.raise(ts, err, inputPython)
	case !ok:
		return vm.Py_None
	}
	return newSome(ts, v)
}

func schemaValidatorReduce(_ *TS, self Value) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	// Without prebuilt validators: those of the process that unpickles can be
	// others.
	return vm.PyTuple_Pack(vm.TypeValue(vm.Py_TYPE(self)),
		vm.PyTuple_Pack(sv.schema, orNone(sv.config), vm.Py_False))
}

func schemaValidatorRepr(ts *TS, self Value) Value {
	sv := vm.ObjectOf[schemaValidatorObject](self)
	// orochi: a title that is no str raises TypeError here, where the crate
	// panics.
	title, ok := extractStr(ts, sv.title)
	if !ok {
		return vm.NULL
	}
	var b strings.Builder
	b.WriteString("SchemaValidator(title=" + rustDebugString(title) + ", validator=")
	b.WriteString(debugText(sv.validator, true))
	b.WriteString(", definitions=" + sv.definitions.debugText())
	b.WriteString(", cache_strings=" + sv.cacheStr.pythonText() + ")")
	return vm.PyUnicode_FromString(b.String())
}

// pythonText is the mode as a repr shows it.
func (m stringCacheMode) pythonText() string {
	switch m {
	case cacheStringsAll:
		return "True"
	case cacheStringsKeys:
		return "'keys'"
	}
	return "False"
}
