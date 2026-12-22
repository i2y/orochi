// Translates src/validators/decimal.rs and validate_decimal of the three
// inputs.

package pydantic

import (
	"math"
	"math/bits"
	"strings"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("decimal", buildDecimalValidator) }

var (
	decimalTypeSlot      = vm.NewInterpSlot[Value]()
	decimalExceptionSlot = vm.NewInterpSlot[Value]()
)

// getDecimalType is get_decimal_type: decimal.Decimal.
func getDecimalType(ts *TS) (*vm.TypeObject, bool) {
	return importTypeOnce(ts, decimalTypeSlot, "decimal", "Decimal")
}

// matchesDecimalException reports whether the exception that is set is a
// decimal.DecimalException. When that cannot be imported, ok is false and the
// exception of the import is set.
func matchesDecimalException(ts *TS) (matches, ok bool) {
	exc := vm.PyErr_GetRaisedException(ts)
	typ, ok := importTypeOnce(ts, decimalExceptionSlot, "decimal", "DecimalException")
	if !ok {
		return false, false
	}
	vm.PyErr_SetRaisedException(ts, exc)
	return vm.PyErr_ExceptionMatches(ts, typ), true
}

// decimalValidator is DecimalValidator.
type decimalValidator struct {
	strict        bool
	allowInfNaN   bool
	checkDigits   bool
	hasMaxDigits  bool
	hasPlaces     bool
	multipleOf    Value
	bounds        numericBounds
	maxDigits     uint64
	decimalPlaces uint64
}

// validateAsDecimal is validate_as_decimal: NULL when the schema does not have
// key.
func validateAsDecimal(ts *TS, schema Value, key internedString) (Value, bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return v, ok
	}
	d, _, err := pythonInput(v).validateDecimal(ts, false)
	if !dropError(ts, err) {
		setError(ts, vm.PyExc_ValueError, "'"+key.String()+"' must be coercible to a Decimal instance")
		return vm.NULL, false
	}
	return d, true
}

func buildDecimalValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	v := &decimalValidator{}
	allow, ok := schemaOrConfigBool(ts, schema, config, strAllowInfNan, strAllowInfNan)
	if !ok {
		return nil, false
	}
	v.allowInfNaN = allow.or(false)
	if v.decimalPlaces, v.hasPlaces, ok = schemaGetU64(ts, schema, strDecimalPlaces); !ok {
		return nil, false
	}
	if v.maxDigits, v.hasMaxDigits, ok = schemaGetU64(ts, schema, strMaxDigits); !ok {
		return nil, false
	}
	v.checkDigits = v.hasPlaces || v.hasMaxDigits
	if v.allowInfNaN && v.checkDigits {
		setError(ts, vm.PyExc_ValueError, "allow_inf_nan=True cannot be used with max_digits or decimal_places")
		return nil, false
	}

	if v.multipleOf, ok = validateAsDecimal(ts, schema, strMultipleOf); !ok {
		return nil, false
	}
	if !v.multipleOf.IsNULL() {
		// is_finite() comes first, because the comparison of a NaN raises.
		positive, ok := callBool(ts, v.multipleOf, strIsFinite)
		if ok && positive {
			positive, ok = compareObjects(ts, v.multipleOf, vm.PyLong_FromLong(0), vm.Py_GT)
		}
		if !ok {
			return nil, false
		}
		if !positive {
			setError(ts, vm.PyExc_ValueError, "'multiple_of' must be a finite number greater than 0")
			return nil, false
		}
	}

	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	if !v.bounds.build(ts, schema, validateAsDecimal) {
		return nil, false
	}
	return v, true
}

// schemaGetU64 is get_as::<u64>.
func schemaGetU64(ts *TS, schema Value, key internedString) (n uint64, present, ok bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return 0, false, ok
	}
	n, ok = extractU64(ts, v)
	return n, true, ok
}

// digitCounts are the numbers of decimal places and of digits of a decimal.
type digitCounts struct {
	decimals, digits uint64
}

// wholeDigits is the number of digits before the point.
func (c digitCounts) wholeDigits() uint64 { return saturatingSub(c.digits, c.decimals) }

func saturatingSub(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// countDigits is count_digits.
func countDigits(numDigits uint64, exponent int64) digitCounts {
	if exponent >= 0 {
		// A positive exponent adds that many zeros at the end.
		digits, carry := bits.Add64(numDigits, uint64(exponent), 0)
		if carry != 0 {
			digits = math.MaxUint64
		}
		return digitCounts{0, digits}
	}
	// With more decimals than digits there are zeros after the point.
	decimals := -uint64(exponent)
	return digitCounts{decimals, max(numDigits, decimals)}
}

// extractDecimalDigitsInfo is extract_decimal_digits_info: the counts of the
// decimal, and those without the zeros at its end. It returns false with an
// exception set on failure.
func extractDecimalDigitsInfo(ts *TS, decimal Value) (counts, normalized digitCounts, ok bool) {
	if vm.PyDec_CheckExact(decimal) {
		digits, exponent := vm.PyDec_Digits(decimal)
		counts, normalized = digitsInfo(uint64(len(digits)), uint64(len(digits)-len(strings.TrimRight(digits, "0"))), exponent)
		return counts, normalized, true
	}
	parts := vm.PyObject_CallMethodNoArgs(ts, decimal, strAsTuple.value(ts))
	if parts.IsNULL() {
		return counts, normalized, false
	}
	if !vm.PyTuple_Check(parts) {
		notInstance(ts, parts, "tuple")
		return counts, normalized, false
	}
	items := vm.ObjectOf[vm.TupleObject](parts).ObItem
	if len(items) != 3 || !vm.PyTuple_Check(items[1]) {
		setError(ts, vm.PyExc_ValueError, "expected a sign, a tuple of digits and an exponent")
		return counts, normalized, false
	}
	digits := vm.ObjectOf[vm.TupleObject](items[1]).ObItem
	numDigits := uint64(len(digits))

	// Decimal.normalize() would round in the current context.
	trailingZeros := uint64(0)
	for i := len(digits) - 1; i >= 0; i-- {
		d, ok := extractU64(ts, digits[i])
		if !ok {
			return counts, normalized, false
		}
		if d != 0 {
			break
		}
		trailingZeros++
	}
	isZero := trailingZeros == numDigits

	// The exponent is a number, because the decimal is finite. Only the
	// decimals of _pydecimal can have one that is not an int64: then every
	// constraint is exceeded.
	exponent, ok := extractI64(ts, items[2])
	if !ok {
		vm.X_PyErr_Clear(ts)
		negative, ok := compareObjects(ts, items[2], vm.PyLong_FromLong(0), vm.Py_LT)
		if !ok {
			return counts, normalized, false
		}
		counts = digitCounts{0, math.MaxUint64}
		if negative {
			counts.decimals = math.MaxUint64
		}
		normalized = counts
		if isZero {
			normalized = digitCounts{0, 1}
		}
		return counts, normalized, true
	}

	counts, normalized = digitsInfo(numDigits, trailingZeros, exponent)
	return counts, normalized, true
}

// digitsInfo returns the counts of a decimal, and those without the zeros at
// its end.
func digitsInfo(numDigits, trailingZeros uint64, exponent int64) (counts, normalized digitCounts) {
	counts = countDigits(numDigits, exponent)
	switch {
	case trailingZeros == numDigits:
		normalized = digitCounts{0, 1}
	case exponent >= 0:
		normalized = counts
	default:
		normalized = countDigits(numDigits-trailingZeros, exponent+int64(trailingZeros))
	}
	return counts, normalized
}

// decimalIsFinite is decimal.is_finite().
func decimalIsFinite(ts *TS, decimal Value) (result, ok bool) {
	if vm.PyDec_CheckExact(decimal) {
		return vm.PyDec_IsFinite(decimal), true
	}
	return callBool(ts, decimal, strIsFinite)
}

func (v *decimalValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	decimal, e, err := in.validateDecimal(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)

	if !v.allowInfNaN || v.checkDigits {
		finite, ok := decimalIsFinite(ts, decimal)
		if !ok {
			return vm.NULL, errInternal
		}
		if !finite {
			return vm.NULL, newValError(errFiniteNumber(), in)
		}
		if v.checkDigits {
			if err := v.validateDigits(ts, decimal, in); err != nil {
				return vm.NULL, err
			}
		}
	}

	if !v.multipleOf.IsNULL() {
		// (decimal / multiple_of) % 1
		isMultiple := false
		fraction := vm.PyNumber_TrueDivide(ts, decimal, v.multipleOf)
		if !fraction.IsNULL() {
			fraction = vm.PyNumber_Remainder(ts, fraction, vm.PyLong_FromLong(1))
		}
		if fraction.IsNULL() {
			// The quotient can be too large for the current decimal context.
			matches, ok := matchesDecimalException(ts)
			if !ok || !matches {
				return vm.NULL, errInternal
			}
			vm.X_PyErr_Clear(ts)
		} else {
			var ok bool
			if isMultiple, ok = compareObjects(ts, fraction, vm.PyLong_FromLong(0), vm.Py_EQ); !ok {
				return vm.NULL, errInternal
			}
		}
		if !isMultiple {
			return vm.NULL, newBoundError(ts, errMultipleOf, strMultipleOf, v.multipleOf, in)
		}
	}

	if err := v.bounds.check(ts, decimal, in, true); err != nil {
		return vm.NULL, err
	}
	return decimal, nil
}

// validateDigits checks max_digits and decimal_places. A decimal whose digits
// cannot be counted passes.
func (v *decimalValidator) validateDigits(ts *TS, decimal Value, in input) *valError {
	counts, normalized, ok := extractDecimalDigitsInfo(ts, decimal)
	if !ok {
		vm.X_PyErr_Clear(ts)
		return nil
	}
	exceeds := func(n, normalized, most uint64) bool { return n > most && normalized > most }
	if v.hasMaxDigits && exceeds(counts.digits, normalized.digits, v.maxDigits) {
		return newValError(errDecimalMaxDigits(clampInt(v.maxDigits)), in)
	}
	if v.hasPlaces {
		if exceeds(counts.decimals, normalized.decimals, v.decimalPlaces) {
			return newValError(errDecimalMaxPlaces(clampInt(v.decimalPlaces)), in)
		}
		if v.hasMaxDigits {
			most := saturatingSub(v.maxDigits, v.decimalPlaces)
			if exceeds(counts.wholeDigits(), normalized.wholeDigits(), most) {
				return newValError(errDecimalWholeDigits(clampInt(most)), in)
			}
		}
	}
	return nil
}

// clampInt returns n, or the largest int: a message then shows a smaller
// constraint than the schema has.
func clampInt(n uint64) int { return int(min(n, math.MaxInt)) }

func (*decimalValidator) getName() string { return "decimal" }

func (v *decimalValidator) debugNode() any {
	optional := func(n uint64, present bool) any {
		if !present {
			return debugNone
		}
		return debugSome{n}
	}
	fields := []debugField{
		{"strict", v.strict}, {"allow_inf_nan", v.allowInfNaN}, {"check_digits", v.checkDigits},
		{"multiple_of", debugOptional(v.multipleOf)},
	}
	fields = append(fields, v.bounds.debugFields()...)
	return debugVariant("Decimal", "DecimalValidator", append(fields,
		debugField{"max_digits", optional(v.maxDigits, v.hasMaxDigits)},
		debugField{"decimal_places", optional(v.decimalPlaces, v.hasPlaces)})...)
}

/* ----- the input */

// validateDecimal is validate_decimal. The result is a Decimal.
func (in input) validateDecimal(ts *TS, strict bool) (Value, exactness, *valError) {
	switch in.kind {
	case inputJSON:
		switch in.js.Kind() {
		case jiter.Float:
			return createDecimalAs(ts, vm.PyUnicode_FromString(rustFloatText(in.js.Float())), in, exactnessStrict)
		case jiter.Str, jiter.Int, jiter.BigInt:
			return createDecimalAs(ts, in.toObject(ts), in, exactnessStrict)
		case jiter.Array:
			if !strict && len(in.js.Array()) == 3 {
				d, e, err := createDecimalAs(ts, in.toObject(ts), in, exactnessLax)
				if dropError(ts, err) {
					return d, e, nil
				}
			}
		}
		return vm.NULL, noExactness, newValError(errDecimalType(), in)
	case inputJSONKey:
		return createDecimalAs(ts, in.toObject(ts), in, exactnessLax)
	case inputStrings:
		if !vm.PyUnicode_Check(in.py) {
			return vm.NULL, noExactness, newValError(errDecimalType(), in)
		}
		return createDecimalAs(ts, in.py, in, exactnessStrict)
	}

	decimalType, ok := getDecimalType(ts)
	if !ok {
		return vm.NULL, noExactness, errInternal
	}
	if vm.Py_TYPE(in.py) == decimalType {
		return in.py, exactnessExact, nil
	}
	if !strict {
		switch {
		case vm.PyUnicode_Check(in.py), vm.PyLong_Check(in.py) && !vm.PyBool_Check(in.py):
			return createDecimalAs(ts, in.py, in, exactnessLax)
		case vm.PyFloat_Check(in.py):
			return createDecimalAs(ts, vm.PyObject_Str(ts, in.py), in, exactnessLax)
		case vm.PyTuple_CheckExact(in.py) && len(vm.ObjectOf[vm.TupleObject](in.py).ObItem) == 3:
			// (sign, digits, exponent)
			d, e, err := createDecimalAs(ts, in.py, in, exactnessLax)
			if dropError(ts, err) {
				return d, e, nil
			}
		}
	}
	switch vm.PyObject_IsInstance(ts, in.py, vm.ValueOf(decimalType)) {
	case 1:
		// An instance of a subclass becomes a Decimal.
		return createDecimalAs(ts, in.py, in, exactnessStrict)
	case -1:
		return vm.NULL, noExactness, errInternal
	}
	if strict {
		return vm.NULL, noExactness, newValError(errIsInstanceOf(qualNameOr(ts, decimalType, "Decimal")), in)
	}
	return vm.NULL, noExactness, newValError(errDecimalType(), in)
}

// createDecimalAs is create_decimal with the exactness of its result. An arg
// of NULL is an exception that is set.
func createDecimalAs(ts *TS, arg Value, in input, e exactness) (Value, exactness, *valError) {
	if arg.IsNULL() {
		return vm.NULL, noExactness, errInternal
	}
	d, err := createDecimal(ts, arg, in)
	if err != nil {
		return vm.NULL, noExactness, err
	}
	return d, e, nil
}

// createDecimal is create_decimal: Decimal(arg), with the errors about in.
func createDecimal(ts *TS, arg Value, in input) (Value, *valError) {
	decimalType, ok := getDecimalType(ts)
	if !ok {
		return vm.NULL, errInternal
	}
	d := vm.PyObject_CallOneArg(ts, vm.ValueOf(decimalType), arg)
	if !d.IsNULL() {
		return d, nil
	}
	matches, ok := matchesDecimalException(ts)
	switch {
	case !ok:
		return vm.NULL, errInternal
	case matches:
		vm.X_PyErr_Clear(ts)
		return vm.NULL, newValError(errDecimalParsing(), in)
	case vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError):
		vm.X_PyErr_Clear(ts)
		return vm.NULL, newValError(errDecimalType(), in)
	}
	return vm.NULL, errInternal
}
