// The validators function-before, function-after, function-plain and
// function-wrap, and the handler that a wrap function gets. Translates
// src/validators/function.rs; convert_err of that file is convertErr, beside
// the exceptions.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("function-before", buildFunctionBefore)
	registerValidator("function-after", buildFunctionAfter)
	registerValidator("function-plain", buildFunctionPlain)
	registerValidator("function-wrap", buildFunctionWrap)
}

// functionValidator is what the four validators have in common: the fields
// that the crate repeats in each of them.
type functionValidator struct {
	function  Value
	config    Value // the config or None
	name      string
	fieldName Value // a str or NULL
	infoArg   bool
}

// buildFunction is destructure_function_schema. It leaves the name out.
func buildFunction(ts *TS, schema, config Value) (functionValidator, bool) {
	f := functionValidator{config: orNone(config)}
	spec, ok := schemaReqDict(ts, schema, strFunction)
	if !ok {
		return f, false
	}
	if f.function, ok = schemaReq(ts, spec, strFunction); !ok {
		return f, false
	}
	typeName, ok := schemaReqStr(ts, spec, strType)
	if !ok {
		return f, false
	}
	switch typeName {
	case "with-info":
		f.infoArg = true
	case "no-info":
	default:
		// orochi: the crate panics (PyO3's PanicException).
		return f, raiseSchemaError(ts, "Invalid function type: `%s`", typeName)
	}
	if f.fieldName, ok = schemaGet(ts, spec, strFieldName); !ok {
		return f, false
	}
	if !f.fieldName.IsNULL() && !vm.PyUnicode_Check(f.fieldName) {
		notInstance(ts, f.fieldName, "str")
		return f, false
	}
	return f, true
}

// call calls the function with the value first, or with the value and the
// handler, and with the info when the function takes one. It returns NULL with
// the exception of the function set.
func (f *functionValidator) call(ts *TS, value, handler Value, st *validationState) Value {
	var args [3]Value
	args[0] = value
	n := 1
	if !handler.IsNULL() {
		args[n] = handler
		n++
	}
	if f.infoArg {
		if args[n] = f.newInfo(ts, st); args[n].IsNULL() {
			return vm.NULL
		}
		n++
	}
	return vm.PyObject_CallFunctionObjArgs(ts, f.function, args[:n]...)
}

func (f *functionValidator) getName() string { return f.name }

/* ----- function-before */

type functionBeforeValidator struct {
	functionValidator
	validator validator
}

func buildFunctionBefore(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	inner, f, ok := buildFunctionAround(ts, "function-before", schema, config, defs)
	if !ok {
		return nil, false
	}
	return &functionBeforeValidator{f, inner}, true
}

// buildFunctionAround is impl_build!: the validator of the schema inside, and
// the function with the name of the validator.
func buildFunctionAround(ts *TS, typ string, schema, config Value, defs *definitionsBuilder) (validator, functionValidator, bool) {
	var f functionValidator
	innerSchema, ok := schemaReq(ts, schema, strSchema)
	if !ok {
		return nil, f, false
	}
	inner, ok := buildValidator(ts, innerSchema, config, defs)
	if !ok {
		return nil, f, false
	}
	if f, ok = buildFunction(ts, schema, config); !ok {
		return nil, f, false
	}
	name, ok := functionName(ts, f.function)
	if !ok {
		return nil, f, false
	}
	f.name = typ + "[" + name + "(), " + inner.getName() + "]"
	return inner, f, true
}

// before calls the function with the input.
func (f *functionBeforeValidator) before(ts *TS, in input, st *validationState) (Value, *valError) {
	obj := in.toObject(ts)
	if obj.IsNULL() {
		return vm.NULL, errInternal
	}
	value := f.call(ts, obj, vm.NULL, st)
	if value.IsNULL() {
		return vm.NULL, convertErr(ts, in.asErrorValue())
	}
	return value, nil
}

func (f *functionBeforeValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	value, err := f.before(ts, in, st)
	if err != nil {
		return vm.NULL, err
	}
	return f.validator.validate(ts, pythonInput(value), st)
}

func (f *functionBeforeValidator) validateAssignment(ts *TS, obj Value, field string, value Value, st *validationState) (Value, *valError) {
	model, err := f.before(ts, pythonInput(obj), st)
	if err != nil {
		return vm.NULL, err
	}
	return validateAssignment(ts, f.validator, model, field, value, st)
}

/* ----- function-after */

type functionAfterValidator struct {
	functionValidator
	validator validator
}

func buildFunctionAfter(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	inner, f, ok := buildFunctionAround(ts, "function-after", schema, config, defs)
	if !ok {
		return nil, false
	}
	return &functionAfterValidator{f, inner}, true
}

// after calls the function with value, which was made of the input in.
func (f *functionAfterValidator) after(ts *TS, value Value, in input, st *validationState) (Value, *valError) {
	result := f.call(ts, value, vm.NULL, st)
	if result.IsNULL() {
		return vm.NULL, convertErr(ts, in.asErrorValue())
	}
	return result, nil
}

func (f *functionAfterValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	value, err := f.validator.validate(ts, in, st)
	if err != nil {
		return vm.NULL, err
	}
	return f.after(ts, value, in, st)
}

func (f *functionAfterValidator) validateAssignment(ts *TS, obj Value, field string, value Value, st *validationState) (Value, *valError) {
	model, err := validateAssignment(ts, f.validator, obj, field, value, st)
	if err != nil {
		return vm.NULL, err
	}
	return f.after(ts, model, pythonInput(obj), st)
}

// notPrebuilt says that the validator of a complete model class is not used in
// place of its schema when it is this one.
func (f *functionAfterValidator) notPrebuilt() {}

/* ----- function-plain */

type functionPlainValidator struct{ functionValidator }

func buildFunctionPlain(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	f, ok := buildFunction(ts, schema, config)
	if !ok {
		return nil, false
	}
	name, ok := functionName(ts, f.function)
	if !ok {
		return nil, false
	}
	f.name = "function-plain[" + name + "()]"
	return &functionPlainValidator{f}, true
}

func (f *functionPlainValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	obj := in.toObject(ts)
	if obj.IsNULL() {
		return vm.NULL, errInternal
	}
	value := f.call(ts, obj, vm.NULL, st)
	if value.IsNULL() {
		return vm.NULL, convertErr(ts, in.asErrorValue())
	}
	return value, nil
}

/* ----- function-wrap */

type functionWrapValidator struct {
	functionValidator
	validator validator
	hideInput bool
	cause     bool
}

func buildFunctionWrap(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	innerSchema, ok := schemaReq(ts, schema, strSchema)
	if !ok {
		return nil, false
	}
	inner, ok := buildValidator(ts, innerSchema, config, defs)
	if !ok {
		return nil, false
	}
	f, ok := buildFunction(ts, schema, config)
	if !ok {
		return nil, false
	}
	hideInput, ok := schemaBool(ts, config, strHideInputInErrors)
	if !ok {
		return nil, false
	}
	cause, ok := schemaBool(ts, config, strValidationErrorCause)
	if !ok {
		return nil, false
	}
	name, ok := functionName(ts, f.function)
	if !ok {
		return nil, false
	}
	f.name = "function-wrap[" + name + "()]"
	return &functionWrapValidator{f, inner, hideInput.or(false), cause.or(false)}, true
}

func (f *functionWrapValidator) wrap(ts *TS, handler Value, in input, st *validationState) (Value, *valError) {
	obj := in.toObject(ts)
	if obj.IsNULL() {
		return vm.NULL, errInternal
	}
	value := f.call(ts, obj, handler, st)
	if value.IsNULL() {
		return vm.NULL, convertErr(ts, in.asErrorValue())
	}
	return value, nil
}

func (f *functionWrapValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	handler := vm.PyType_GenericAlloc(ts, class(ts, classValidatorCallable), 0)
	if handler.IsNULL() {
		return vm.NULL, errInternal
	}
	h := vm.ObjectOf[validatorCallable](handler)
	h.validator = newInternalValidator("ValidatorCallable", f.validator, st, f.hideInput, f.cause)
	value, err := f.wrap(ts, handler, in, st)
	st.exactness = h.validator.st.exactness
	st.fieldsSetCount = h.validator.st.fieldsSetCount
	st.hasFieldsSetCount = h.validator.st.hasFieldsSetCount
	return value, err
}

func (f *functionWrapValidator) validateAssignment(ts *TS, obj Value, field string, value Value, st *validationState) (Value, *valError) {
	handler := vm.PyType_GenericAlloc(ts, class(ts, classAssignmentValidatorCallable), 0)
	if handler.IsNULL() {
		return vm.NULL, errInternal
	}
	h := vm.ObjectOf[assignmentValidatorCallable](handler)
	h.fieldName, h.fieldValue = field, value
	h.validator = newInternalValidator("AssignmentValidatorCallable", f.validator, st, f.hideInput, f.cause)
	return f.wrap(ts, handler, pythonInput(obj), st)
}

// notPrebuilt is as for functionAfterValidator.
func (f *functionWrapValidator) notPrebuilt() {}

/* ----- repr */

// debugVariant is the Debug of a function validator: variant is its name in
// CombinedValidator, inner the validator inside or nil.
func (f *functionValidator) debugVariant(variant string, inner validator, more ...debugField) any {
	var fields []debugField
	if inner != nil {
		fields = append(fields, debugField{"validator", inner})
	}
	fields = append(fields, debugField{"func", f.function}, debugField{"config", f.config}, debugField{"name", f.name},
		debugField{"field_name", debugOptional(f.fieldName)}, debugField{"info_arg", f.infoArg})
	return debugVariant(variant, variant+"Validator", append(fields, more...)...)
}

func (f *functionBeforeValidator) debugNode() any {
	return f.debugVariant("FunctionBefore", f.validator)
}
func (f *functionAfterValidator) debugNode() any { return f.debugVariant("FunctionAfter", f.validator) }
func (f *functionPlainValidator) debugNode() any { return f.debugVariant("FunctionPlain", nil) }
func (f *functionWrapValidator) debugNode() any {
	return f.debugVariant("FunctionWrap", f.validator, debugField{"hide_input_in_errors", f.hideInput},
		debugField{"validation_error_cause", f.cause})
}

/* ----- ValidatorCallable, AssignmentValidatorCallable */

// validatorCallable is ValidatorCallable, the handler of a wrap function.
type validatorCallable struct {
	vm.Object
	validator internalValidator
}

// assignmentValidatorCallable is AssignmentValidatorCallable, the handler when
// a field is assigned to.
type assignmentValidatorCallable struct {
	vm.Object
	fieldName  string
	fieldValue Value
	validator  internalValidator
}

func init() {
	registerClass(classValidatorCallable, handlerClass("ValidatorCallable", 400, vm.LayoutOf[validatorCallable](0),
		func(self Value) *internalValidator { return &vm.ObjectOf[validatorCallable](self).validator },
		func(ts *TS, self, value Value, outer *locItem) Value {
			return vm.ObjectOf[validatorCallable](self).validator.validate(ts, pythonInput(value), outer)
		}))
	registerClass(classAssignmentValidatorCallable, handlerClass("AssignmentValidatorCallable", 432,
		vm.LayoutOf[assignmentValidatorCallable](0),
		func(self Value) *internalValidator { return &vm.ObjectOf[assignmentValidatorCallable](self).validator },
		func(ts *TS, self, model Value, outer *locItem) Value {
			h := vm.ObjectOf[assignmentValidatorCallable](self)
			return h.validator.validateAssignment(ts, model, h.fieldName, h.fieldValue, outer)
		}))
}

// handlerClass describes the class name of a handler: get returns its
// validator, and call calls it.
func handlerClass(name string, basicsize int, layout *vm.Layout, get func(self Value) *internalValidator,
	call func(ts *TS, self, value Value, outer *locItem) Value) *classSpec {
	sig := signature{
		function:   name + ".__call__",
		positional: []string{"input_value", "outer_location"},
		required:   1,
	}
	repr := func(ts *TS, self Value) Value { return get(self).repr(ts, name) }
	return &classSpec{
		name:      name,
		basicsize: basicsize,
		layout:    layout,
		slots: func(t *vm.TypeObject) {
			t.TpRepr = repr
			t.TpStr = repr
			t.TpCall = func(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
				var a [2]Value
				if !sig.parse(ts, args, kwnames, a[:]) {
					return vm.NULL
				}
				var outer *locItem
				if location := argOpt(a[1]); !location.IsNULL() {
					item := locFromPython(ts, location)
					outer = &item
				}
				return call(ts, self, a[0], outer)
			}
		},
	}
}

/* ----- ValidationInfo */

// validationInfoObject is ValidationInfo, what a function that takes an info
// gets.
type validationInfoObject struct {
	vm.Object
	config    Value // the config or None
	context   Value // the context of the validation or NULL
	data      Value // the dict of the fields that are validated, or NULL
	fieldName Value // a str or NULL
	mode      inputKind
}

// newInfo is ValidationInfo::new, or NULL with an exception set.
func (f *functionValidator) newInfo(ts *TS, st *validationState) Value {
	self := vm.PyType_GenericAlloc(ts, class(ts, classValidationInfo), 0)
	if self.IsNULL() {
		return vm.NULL
	}
	info := vm.ObjectOf[validationInfoObject](self)
	info.config = f.config
	info.context = st.extra.context
	info.data = st.data
	info.fieldName = st.fieldName
	if info.fieldName.IsNULL() {
		info.fieldName = f.fieldName
	}
	info.mode = st.extra.inputType
	return self
}

func init() {
	registerClass(classValidationInfo, &classSpec{
		name:      "ValidationInfo",
		basicsize: 64,
		layout:    vm.LayoutOf[validationInfoObject](0),
		slots: func(t *vm.TypeObject) {
			t.TpRepr = validationInfoRepr
			t.TpGetset = []vm.PyGetSetDef{
				getter("config", func(i *validationInfoObject) Value { return i.config }),
				getter("context", func(i *validationInfoObject) Value { return orNone(i.context) }),
				getter("data", func(i *validationInfoObject) Value { return orNone(i.data) }),
				getter("field_name", func(i *validationInfoObject) Value { return orNone(i.fieldName) }),
				{Name: "mode", Get: func(ts *TS, self Value, _ any) Value {
					return inputKindName(ts, vm.ObjectOf[validationInfoObject](self).mode)
				}},
			}
		},
	})
}

// inputKindName is the IntoPyObject of InputType.
func inputKindName(ts *TS, kind inputKind) Value {
	switch kind {
	case inputJSON:
		return strJson.value(ts)
	case inputStrings:
		return strString.value(ts)
	}
	return strPython.value(ts)
}

func validationInfoRepr(ts *TS, self Value) Value {
	i := vm.ObjectOf[validationInfoObject](self)
	option := func(v Value) string {
		if v.IsNULL() {
			return "None"
		}
		return safeRepr(ts, v)
	}
	context := option(i.context)
	config := vm.PyObject_Repr(ts, i.config)
	if config.IsNULL() {
		return vm.NULL
	}
	return vm.PyUnicode_FromString("ValidationInfo(config=" + displayObject(ts, config) + ", context=" + context +
		", data=" + option(i.data) + ", field_name=" + option(i.fieldName) + ")")
}
