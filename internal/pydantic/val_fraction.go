// Translates src/validators/fraction.rs and validate_fraction of the three
// inputs.

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("fraction", buildFractionValidator) }

var fractionTypeSlot = vm.NewInterpSlot[Value]()

// getFractionType is get_fraction_type: fractions.Fraction.
func getFractionType(ts *TS) (*vm.TypeObject, bool) {
	return importTypeOnce(ts, fractionTypeSlot, "fractions", "Fraction")
}

// fractionValidator is FractionValidator.
type fractionValidator struct {
	strict     bool
	multipleOf Value
	bounds     numericBounds
}

// validateAsFraction is validate_as_fraction: NULL when the schema does not
// have key.
func validateAsFraction(ts *TS, schema Value, key internedString) (Value, bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return v, ok
	}
	f, _, err := pythonInput(v).validateFraction(ts, false)
	if !dropError(ts, err) {
		setError(ts, vm.PyExc_ValueError, "'"+key.String()+"' must be coercible to a Fraction instance")
		return vm.NULL, false
	}
	return f, true
}

func buildFractionValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	v := &fractionValidator{}
	var ok bool
	if v.multipleOf, ok = validateAsFraction(ts, schema, strMultipleOf); !ok {
		return nil, false
	}
	if !v.multipleOf.IsNULL() {
		positive, ok := compareObjects(ts, v.multipleOf, vm.PyLong_FromLong(0), vm.Py_GT)
		if !ok {
			return nil, false
		}
		if !positive {
			setError(ts, vm.PyExc_ValueError, "'multiple_of' must be greater than 0")
			return nil, false
		}
	}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	if !v.bounds.build(ts, schema, validateAsFraction) {
		return nil, false
	}
	return v, true
}

func (v *fractionValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	fraction, e, err := in.validateFraction(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)

	if !v.multipleOf.IsNULL() {
		rest := vm.PyNumber_Remainder(ts, fraction, v.multipleOf)
		if rest.IsNULL() {
			return vm.NULL, errInternal
		}
		isMultiple, ok := compareObjects(ts, rest, vm.PyLong_FromLong(0), vm.Py_EQ)
		if !ok {
			return vm.NULL, errInternal
		}
		if !isMultiple {
			return vm.NULL, newBoundError(ts, errMultipleOf, strMultipleOf, v.multipleOf, in)
		}
	}
	if err := v.bounds.check(ts, fraction, in, false); err != nil {
		return vm.NULL, err
	}
	return fraction, nil
}

func (*fractionValidator) getName() string { return "fraction" }

func (v *fractionValidator) debugNode() any {
	fields := []debugField{{"strict", v.strict}, {"multiple_of", debugOptional(v.multipleOf)}}
	return debugVariant("Fraction", "FractionValidator", append(fields, v.bounds.debugFields()...)...)
}

/* ----- the input */

// validateFraction is validate_fraction. The result is a Fraction.
func (in input) validateFraction(ts *TS, strict bool) (Value, exactness, *valError) {
	switch in.kind {
	case inputJSON:
		switch in.js.Kind() {
		case jiter.Float:
			return createFractionAs(ts, vm.PyUnicode_FromString(rustFloatText(in.js.Float())), in, exactnessStrict)
		case jiter.Str, jiter.Int, jiter.BigInt:
			return createFractionAs(ts, in.toObject(ts), in, exactnessStrict)
		}
		return vm.NULL, noExactness, newValError(errFractionType(), in)
	case inputJSONKey:
		return createFractionAs(ts, in.toObject(ts), in, exactnessLax)
	case inputStrings:
		if !vm.PyUnicode_Check(in.py) {
			return vm.NULL, noExactness, newValError(errFractionType(), in)
		}
		return createFractionAs(ts, in.py, in, exactnessStrict)
	}

	fractionType, ok := getFractionType(ts)
	if !ok {
		return vm.NULL, noExactness, errInternal
	}
	if vm.Py_TYPE(in.py) == fractionType {
		return in.py, exactnessExact, nil
	}
	switch vm.PyObject_IsInstance(ts, in.py, vm.ValueOf(fractionType)) {
	case 1:
		return in.py, exactnessStrict, nil
	case -1:
		return vm.NULL, noExactness, errInternal
	}
	if !strict {
		return createFractionAs(ts, in.py, in, exactnessLax)
	}
	return vm.NULL, noExactness, newValError(errIsInstanceOf(qualNameOr(ts, fractionType, "Fraction")), in)
}

// maxFractionExponent is MAX_FRACTION_EXPONENT: Fraction("1e...") computes
// 10**exp, which must not take longer than the int of a string.
const maxFractionExponent = 4300

// exponentTooLarge is exponent_too_large.
func exponentTooLarge(ts *TS, v Value) bool {
	s, ok := strUTF8(ts, v)
	if !ok {
		vm.X_PyErr_Clear(ts)
		return false
	}
	pos := strings.LastIndexAny(s, "eE")
	if pos < 0 {
		return false
	}
	// Fraction reads the exponent with int(), and allows white space after it
	// that int() refuses in ASCII text, such as U+001C. It rejects the string
	// itself when int() raises.
	exp := vm.PyObject_CallMethodNoArgs(ts, vm.PyUnicode_FromString(s[pos+1:]), strStrip.value(ts))
	if !exp.IsNULL() {
		exp = vm.PyObject_CallOneArg(ts, vm.ValueOf(&vm.PyLong_Type), exp)
	}
	if exp.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return false
	}
	n, overflow := vm.PyLong_AsLongAndOverflow(exp)
	return overflow != 0 || n > maxFractionExponent || n < -maxFractionExponent
}

// createFractionAs is create_fraction with the exactness of its result:
// Fraction(arg), with the errors about in. An arg of NULL is an exception that
// is set.
func createFractionAs(ts *TS, arg Value, in input, e exactness) (Value, exactness, *valError) {
	if arg.IsNULL() {
		return vm.NULL, noExactness, errInternal
	}
	if vm.PyUnicode_Check(arg) && exponentTooLarge(ts, arg) {
		return vm.NULL, noExactness, newValError(errFractionParsing(), in)
	}
	fractionType, ok := getFractionType(ts)
	if !ok {
		return vm.NULL, noExactness, errInternal
	}
	f := vm.PyObject_CallOneArg(ts, vm.ValueOf(fractionType), arg)
	if !f.IsNULL() {
		return f, e, nil
	}
	switch {
	case vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError):
		vm.X_PyErr_Clear(ts)
		return vm.NULL, noExactness, newValError(errFractionType(), in)
	case vm.PyErr_ExceptionMatches(ts, vm.PyExc_ValueError),
		vm.PyErr_ExceptionMatches(ts, vm.PyExc_ZeroDivisionError),
		vm.PyErr_ExceptionMatches(ts, vm.PyExc_OverflowError):
		vm.X_PyErr_Clear(ts)
		return vm.NULL, noExactness, newValError(errFractionParsing(), in)
	}
	return vm.NULL, noExactness, errInternal
}
