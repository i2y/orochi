// Translates src/validators/complex.rs and validate_complex of the three
// inputs.

package pydantic

import (
	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	registerValidator("complex", func(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
		strict, ok := isStrict(ts, schema, config)
		return complexValidator{strict}, ok
	})
}

// complexValidator is ComplexValidator.
type complexValidator struct{ strict bool }

func (v complexValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	c, e, err := in.validateComplex(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	return c, nil
}

func (complexValidator) getName() string { return "complex" }

func (v complexValidator) debugNode() any {
	return debugVariant("Complex", "ComplexValidator", debugField{"strict", v.strict})
}

// validateComplex is validate_complex. The result is a complex object.
func (in input) validateComplex(ts *TS, strict bool) (Value, exactness, *valError) {
	var number float64
	switch in.kind {
	case inputJSON:
		switch in.js.Kind() {
		case jiter.Str:
			return stringToComplex(ts, vm.PyUnicode_FromString(in.js.Str()), in)
		case jiter.Float:
			number = in.js.Float()
		case jiter.Int:
			number = float64(in.js.Int())
		default:
			return vm.NULL, noExactness, newValError(errComplexType(), in)
		}
		if strict {
			return vm.NULL, noExactness, newValError(errComplexStrParsing(), in)
		}
		return vm.PyComplex_FromDoubles(number, 0), exactnessLax, nil
	case inputJSONKey:
		return stringToComplex(ts, vm.PyUnicode_FromString(in.js.Str()), in)
	case inputStrings:
		if !vm.PyUnicode_Check(in.py) {
			return vm.NULL, noExactness, newValError(errComplexType(), in)
		}
		return stringToComplex(ts, in.py, in)
	}
	if vm.PyComplex_Check(in.py) {
		return in.py, exactnessStrict, nil
	}
	if strict {
		return vm.NULL, noExactness, newValError(errIsInstanceOf("complex"), in)
	}
	// The constructor takes strs and all else. That a str is not a complex
	// number is not said: another type of value may have been meant.
	c := vm.PyObject_CallOneArg(ts, vm.ValueOf(&vm.PyComplex_Type), in.py)
	if !c.IsNULL() {
		return c, exactnessLax, nil
	}
	vm.X_PyErr_Clear(ts)
	return vm.NULL, noExactness, newValError(errComplexType(), in)
}

// stringToComplex is string_to_complex for inputs whose strings are strict.
func stringToComplex(ts *TS, s Value, in input) (Value, exactness, *valError) {
	c := vm.PyObject_CallOneArg(ts, vm.ValueOf(&vm.PyComplex_Type), s)
	if !c.IsNULL() {
		return c, exactnessStrict, nil
	}
	if vm.PyErr_ExceptionMatches(ts, vm.PyExc_ValueError) {
		vm.X_PyErr_Clear(ts)
		return vm.NULL, noExactness, newValError(errComplexStrParsing(), in)
	}
	return vm.NULL, noExactness, errInternal
}
