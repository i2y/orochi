// Translates src/validators/custom_error.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("custom-error", buildCustomErrorValidator) }

// customError is CustomError: the error that a schema puts in the place of the
// validator's own, of a known type or of the user's.
type customError struct{ typ errorType }

// buildCustomError is CustomError::build: nil when the schema has none.
func buildCustomError(ts *TS, schema Value) (*customError, bool) {
	name, found, ok := schemaStr(ts, schema, strCustomErrorType)
	if !ok || !found {
		return nil, ok
	}
	context, ok := schemaDict(ts, schema, strCustomErrorContext)
	if !ok {
		return nil, false
	}
	if !validErrorType(name) {
		message, ok := schemaReqStr(ts, schema, strCustomErrorMessage)
		if !ok {
			return nil, false
		}
		return &customError{errCustomError(name, message, context)}, true
	}
	switch vm.PyDict_Contains(ts, schema, strCustomErrorMessage.value(ts)) {
	case 0:
	case 1:
		return nil, raiseSchemaError(ts,
			"custom_error_message should not be provided if 'custom_error_type' matches a known error")
	default:
		return nil, false
	}
	typ, ok := errorTypeFromPython(ts, name, context)
	if !ok {
		return nil, false
	}
	return &customError{typ}, true
}

// asValError is as_val_error.
func (c *customError) asValError(in input) *valError { return newValError(c.typ, in) }

// customErrorValidator is CustomErrorValidator.
type customErrorValidator struct {
	validator   validator
	customError *customError
	name        string
}

func buildCustomErrorValidator(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	custom, ok := buildCustomError(ts, schema)
	if !ok {
		return nil, false
	}
	if custom == nil {
		// orochi: the crate panics.
		vm.PyErr_SetObject(ts, vm.PyExc_KeyError, strCustomErrorType.value(ts))
		return nil, false
	}
	v, ok := buildSubValidator(ts, schema, config, strSchema, defs)
	if !ok {
		return nil, false
	}
	return &customErrorValidator{validator: v, customError: custom, name: "custom-error[" + v.getName() + "]"}, true
}

func (c *customErrorValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	v, err := c.validator.validate(ts, in, st)
	if err != nil {
		// Also an exception and an omit.
		dropError(ts, err)
		return vm.NULL, c.customError.asValError(in)
	}
	return v, nil
}

func (c *customErrorValidator) getName() string { return c.name }
