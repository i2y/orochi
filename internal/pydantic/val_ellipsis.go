// Translates src/validators/ellipsis.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("ellipsis", func(*TS, Value, Value, *definitionsBuilder) (validator, bool) {
		return ellipsisValidator{}, true
	})
}

// ellipsisValidator is EllipsisValidator.
type ellipsisValidator struct{}

func (ellipsisValidator) validate(ts *TS, in input, _ *validationState) (Value, *valError) {
	if obj, ok := in.asPython(); ok && vm.Is(obj, vm.Py_Ellipsis) {
		return obj, nil
	}
	return vm.NULL, newValError(errEllipsisError(), in)
}

func (ellipsisValidator) getName() string { return "ellipsis" }
func (ellipsisValidator) debugNode() any  { return debugVariant("Ellipsis", "EllipsisValidator") }
