// Translates src/validators/any.rs, src/validators/none.rs,
// src/validators/bool.rs and src/validators/nullable.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("any", func(*TS, Value, Value, *definitionsBuilder) (validator, bool) {
		return &anyValidator{}, true
	})
	registerValidator("none", func(*TS, Value, Value, *definitionsBuilder) (validator, bool) {
		return &noneValidator{}, true
	})
	registerValidator("bool", func(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
		strict, ok := isStrict(ts, schema, config)
		return &boolValidator{strict}, ok
	})
	registerValidator("nullable", buildNullable)
}

// anyValidator is AnyValidator. A validator of a container that has one for
// its items can copy them instead.
type anyValidator struct{}

func (*anyValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	// In a union, any is better than a lax conversion.
	st.floorExactness(exactnessStrict)
	v := in.toObject(ts)
	if v.IsNULL() {
		return v, errInternal
	}
	return v, nil
}

func (*anyValidator) getName() string { return "any" }
func (*anyValidator) debugNode() any  { return debugVariant("Any", "AnyValidator") }

type noneValidator struct{}

func (*noneValidator) validate(_ *TS, in input, _ *validationState) (Value, *valError) {
	if in.isNone() {
		return vm.Py_None, nil
	}
	return vm.NULL, newValError(errNoneRequired(), in)
}

func (*noneValidator) getName() string { return "none" }
func (*noneValidator) debugNode() any  { return debugVariant("None", "NoneValidator") }

type boolValidator struct{ strict bool }

func (v *boolValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	b, e, err := in.validateBool(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	if b {
		return vm.Py_True, nil
	}
	return vm.Py_False, nil
}

func (*boolValidator) getName() string { return "bool" }
func (v *boolValidator) debugNode() any {
	return debugVariant("Bool", "BoolValidator", debugField{"strict", v.strict})
}

type nullableValidator struct {
	validator validator
	name      string
}

func buildNullable(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	inner, ok := schemaReq(ts, schema, strSchema)
	if !ok {
		return nil, false
	}
	v, ok := buildValidator(ts, inner, config, defs)
	if !ok {
		return nil, false
	}
	return &nullableValidator{v, "nullable[" + v.getName() + "]"}, true
}

func (v *nullableValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if in.isNone() {
		return vm.Py_None, nil
	}
	return v.validator.validate(ts, in, st)
}

func (v *nullableValidator) getName() string { return v.name }
func (v *nullableValidator) debugNode() any {
	return debugVariant("Nullable", "NullableValidator", debugField{"validator", v.validator}, debugField{"name", v.name})
}
