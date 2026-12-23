// Translates InternalValidator of src/validators/generator.rs.

package pydantic

import (
	"maps"
	"slices"

	"github.com/i2y/orochi/internal/vm"
)

// internalValidator is InternalValidator: a validator with the state of the
// validation that made it, for an object that Python code can call in the
// middle of that validation or after it.
type internalValidator struct {
	name      string
	validator validator
	// st is what the crate keeps field by field. A validator puts back what it
	// changes, but for the fields that begin sets.
	st        validationState
	hideInput bool
	cause     bool
	// running stands for the mutable borrow of the object that has the
	// validator.
	running bool
}

// newInternalValidator is InternalValidator::new. name is the title of the
// ValidationErrors.
func newInternalValidator(name string, v validator, st *validationState, hideInput, cause bool) internalValidator {
	iv := internalValidator{name: name, validator: v, st: *st, hideInput: hideInput, cause: cause}
	iv.st.recursion.keys = slices.Clone(st.recursion.keys)
	iv.st.recursion.set = maps.Clone(st.recursion.set)
	return iv
}

// begin starts a call, or returns false with the RuntimeError of PyO3 set when
// one is running.
func (iv *internalValidator) begin(ts *TS) bool {
	if iv.running {
		setError(ts, vm.PyExc_RuntimeError, "Already borrowed")
		return false
	}
	iv.running = true
	iv.st.allowPartial = partialOff
	iv.st.hasFieldError = false
	return true
}

// validate is InternalValidator::validate: it returns NULL with an exception
// set on failure. outer is nil or a location before those of the errors.
func (iv *internalValidator) validate(ts *TS, in input, outer *locItem) Value {
	if !iv.begin(ts) {
		return vm.NULL
	}
	v, err := iv.validator.validate(ts, in, &iv.st)
	iv.running = false
	return iv.result(ts, v, err, outer)
}

// validateAssignment is InternalValidator::validate_assignment.
func (iv *internalValidator) validateAssignment(ts *TS, model Value, field string, value Value, outer *locItem) Value {
	if !iv.begin(ts) {
		return vm.NULL
	}
	st := &iv.st
	fieldName, count, hasCount := st.fieldName, st.fieldsSetCount, st.hasFieldsSetCount
	st.fieldName = vm.PyUnicode_FromString(field)
	st.fieldsSetCount, st.hasFieldsSetCount = 0, false
	v, err := validateAssignment(ts, iv.validator, model, field, value, st)
	st.fieldName, st.fieldsSetCount, st.hasFieldsSetCount = fieldName, count, hasCount
	iv.running = false
	return iv.result(ts, v, err, outer)
}

func (iv *internalValidator) result(ts *TS, v Value, err *valError, outer *locItem) Value {
	if err != nil {
		return raiseValError(ts, vm.PyUnicode_FromString(iv.name), inputPython, err, outer, iv.hideInput, iv.cause)
	}
	return v
}

// repr is the repr of an object of the class name that has the validator.
func (iv *internalValidator) repr(ts *TS, name string) Value {
	if iv.running {
		setError(ts, vm.PyExc_RuntimeError, "Already mutably borrowed")
		return vm.NULL
	}
	return vm.PyUnicode_FromString(name + "(" + debugText(iv.validator, false) + ")")
}
