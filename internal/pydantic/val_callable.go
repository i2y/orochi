// Translates src/validators/callable.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("callable", func(*TS, Value, Value, *definitionsBuilder) (validator, bool) {
		return callableValidator{}, true
	})
}

// callableValidator is CallableValidator.
type callableValidator struct{}

func (callableValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	st.floorExactness(exactnessLax)
	if obj, ok := in.asPython(); ok && vm.PyCallable_Check(obj) {
		return obj, nil
	}
	return vm.NULL, newValError(errCallableType(), in)
}

func (callableValidator) getName() string { return "callable" }
func (callableValidator) debugNode() any  { return debugVariant("Callable", "CallableValidator") }
