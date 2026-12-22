// Translates the declarations of src/validators/mod.rs and
// src/validators/validation_state.rs: what a validator is, how a file adds one,
// and the state of a validation.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// validator is the trait Validator. The validators of a schema form a tree
// that never changes once it is built; the interpreter that built it is the
// only one that uses it, but several of its threads can.
//
// validate returns the validated object, or an error; with internalErr a
// Python exception is set. Python code can run in it: a validator keeps no
// Go slice of a list or a dict across a call of another validator.
type validator interface {
	validate(ts *TS, in input, st *validationState) (Value, *valError)
	// getName is get_name: the name in error locations of unions and in the
	// title of a ValidationError.
	getName() string
}

// The methods of the trait that few validators have: call them with
// defaultValue and validateAssignment.

// defaultValuer is default_value: false when there is no default. outerLoc is
// nil or the location of the default in the errors.
type defaultValuer interface {
	defaultValue(ts *TS, outerLoc *locItem, st *validationState) (Value, bool, *valError)
}

// assignValidator is validate_assignment: it validates value for the field
// field of obj.
type assignValidator interface {
	validateAssignment(ts *TS, obj Value, field string, value Value, st *validationState) (Value, *valError)
}

// defaultValue is default_value for any validator: false when v has no
// default.
func defaultValue(ts *TS, v validator, outerLoc *locItem, st *validationState) (Value, bool, *valError) {
	if d, ok := v.(defaultValuer); ok {
		return d.defaultValue(ts, outerLoc, st)
	}
	return vm.NULL, false, nil
}

// validateAssignment is validate_assignment for any validator.
func validateAssignment(ts *TS, v validator, obj Value, field string, value Value, st *validationState) (Value, *valError) {
	if a, ok := v.(assignValidator); ok {
		return a.validateAssignment(ts, obj, field, value, st)
	}
	setError(ts, vm.PyExc_TypeError, "validate_assignment is not supported for "+v.getName())
	return vm.NULL, errInternal
}

// definitionsBuilder collects the definitions of a SchemaValidator.
type definitionsBuilder = definitionsBuilderOf[validator]

// buildValidatorFunc is BuildValidator::build: it makes the validator of
// schema, a dict, with config, a dict or NULL. It returns false with an
// exception set on failure.
type buildValidatorFunc func(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool)

// validatorBuilders are the schema types and their builders.
var validatorBuilders = map[string]buildValidatorFunc{}

// registerValidator adds the schema type typ (EXPECTED_TYPE). Call it from an
// init function in the file of the validator.
func registerValidator(typ string, build buildValidatorFunc) {
	if validatorBuilders[typ] != nil {
		panic("pydantic: two validators for the schema type " + typ)
	}
	validatorBuilders[typ] = build
}

/* ----- building */

// buildValidator is build_validator: the validator of schema, with config, a
// dict or NULL. It returns false with an exception set on failure.
func buildValidator(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	if !vm.PyDict_Check(schema) {
		notInstance(ts, schema, "dict")
		return nil, false
	}
	v, ok := schemaReq(ts, schema, strType)
	if !ok {
		return nil, false
	}
	typ, ok := extractStr(ts, v)
	if !ok {
		return nil, false
	}
	if defs.usePrebuilt {
		// If there is a SchemaValidator on the type already, use it.
		if prebuilt := prebuiltValidatorOf(ts, typ, schema); prebuilt != nil {
			return prebuilt, true
		}
	}
	build := validatorBuilders[typ]
	if build == nil {
		if typ == "invalid" {
			return nil, raiseSchemaError(ts, "Cannot construct schema with `InvalidSchema` member.")
		}
		return nil, raiseSchemaError(ts, "Unknown schema type: \"%s\"", typ)
	}
	// orochi: a schema that is too deep, or that is in itself, raises
	// RecursionError, where the crate runs out of stack. The error comes as it
	// is, because each level would add its line to the text.
	if vm.Py_EnterRecursiveCall(ts, " while building a validator") < 0 {
		defs.tooDeep = true
		return nil, false
	}
	result, ok := build(ts, schema, config, defs)
	vm.Py_LeaveRecursiveCall(ts)
	if !ok {
		if !defs.tooDeep {
			raiseSchemaError(ts, "Error building \"%s\" validator:\n  %s", typ, takeErrorText(ts))
		}
		return nil, false
	}
	return result, true
}

/* ----- validation_state.rs */

// exactness is Exactness, how closely the input matched, for unions. An
// exactness of noExactness is None: nobody asks.
type exactness uint8

const (
	noExactness exactness = iota
	exactnessLax
	exactnessStrict
	exactnessExact
)

// partialMode is jiter's PartialMode.
type partialMode uint8

const (
	partialOff partialMode = iota
	partialOn
	partialTrailingStrings
)

func (m partialMode) isActive() bool { return m != partialOff }

// stringCacheMode is jiter's StringCacheMode.
type stringCacheMode uint8

const (
	cacheStringsAll stringCacheMode = iota
	cacheStringsKeys
	cacheStringsNone
)

// validationExtra is Extra, the settings of a validation. NULL and the unset
// values are None.
type validationExtra struct {
	inputType      inputKind
	strict         optBool
	extraBehavior  extraBehavior
	fromAttributes optBool
	cacheStr       stringCacheMode
	byAlias        optBool
	byName         optBool
	context        Value
}

// validationState is ValidationState. A validator that sets a field for the
// validators below it keeps the old value and puts it back, also when they
// fail; the crate's scoped_set and rebind_extra do that:
//
//	old := st.data
//	st.data = data
//	v, err := f.validator.validate(ts, in, st)
//	st.data = old
type validationState struct {
	recursion recursionState
	exactness exactness
	// fieldsSetCount is the number of fields set, for unions; None is
	// hasFieldsSetCount == false.
	fieldsSetCount    int
	hasFieldsSetCount bool
	// allowPartial is on when the last element of the input may be incomplete.
	allowPartial partialMode
	// hasFieldError says that a field of the model at work did not validate.
	hasFieldError bool
	fieldName     Value // the str of the field at work, or NULL
	data          Value // the dict of the fields that are validated, or NULL
	selfInstance  Value // the object whose __init__ validates, or NULL
	extra         validationExtra
}

// strictOr is strict_or.
func (st *validationState) strictOr(def bool) bool { return st.extra.strict.or(def) }

// extraBehaviorOr is extra_behavior_or.
func (st *validationState) extraBehaviorOr(def extraBehavior) extraBehavior {
	if st.extra.extraBehavior == extraUnset {
		return def
	}
	return st.extra.extraBehavior
}

// validateByAliasOr is validate_by_alias_or.
func (st *validationState) validateByAliasOr(def optBool) bool {
	return st.extra.byAlias.orOpt(def).or(true)
}

// validateByNameOr is validate_by_name_or.
func (st *validationState) validateByNameOr(def optBool) bool {
	return st.extra.byName.orOpt(def).or(false)
}

// floorExactness is floor_exactness: it lowers the exactness to e.
func (st *validationState) floorExactness(e exactness) {
	if e < st.exactness {
		st.exactness = e
	}
}

// addFieldsSet is add_fields_set.
func (st *validationState) addFieldsSet(n int) {
	st.fieldsSetCount += n
	st.hasFieldsSetCount = true
}
