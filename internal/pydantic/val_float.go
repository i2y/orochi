// Translates src/validators/float.rs.

package pydantic

import (
	"math"

	"github.com/i2y/orochi/internal/vm"
)

func init() {
	registerValidator("float", func(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
		constrained, ok := hasBounds(ts, schema)
		if !ok {
			return nil, false
		}
		if constrained {
			return buildConstrainedFloat(ts, schema, config)
		}
		v := &floatValidator{}
		return v, v.fill(ts, schema, config)
	})
}

type floatValidator struct {
	strict      bool
	allowInfNan bool
}

func (v *floatValidator) fill(ts *TS, schema, config Value) bool {
	var ok bool
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return false
	}
	allow, ok := schemaOrConfigBool(ts, schema, config, strAllowInfNan, strAllowInfNan)
	v.allowInfNan = allow.or(true)
	return ok
}

// number validates the input but for the bounds.
func (v *floatValidator) number(ts *TS, in input, st *validationState) (eitherFloat, *valError) {
	f, e, err := in.validateFloat(ts, st.strictOr(v.strict))
	if err != nil {
		return eitherFloat{}, err
	}
	st.floorExactness(e)
	if !v.allowInfNan && !isFinite(f.asF64()) {
		return eitherFloat{}, newValError(errFiniteNumber(), in)
	}
	return f, nil
}

func isFinite(f float64) bool { return math.Abs(f) <= math.MaxFloat64 }

func (v *floatValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	f, err := v.number(ts, in, st)
	if err != nil {
		return vm.NULL, err
	}
	return f.object(), nil
}

func (*floatValidator) getName() string { return "float" }
func (v *floatValidator) debugNode() any {
	return debugVariant("Float", "FloatValidator",
		debugField{"strict", v.strict}, debugField{"allow_inf_nan", v.allowInfNan})
}

/* ----- ConstrainedFloatValidator */

// optFloat is an Option<f64>.
type optFloat struct {
	f  float64
	is bool
}

func (f optFloat) number() number { return number{kind: numberFloat, float: f.f} }

func (f optFloat) debugNode() any {
	if !f.is {
		return debugNone
	}
	return debugSome{f.f}
}

// schemaFloat is get_as::<f64>.
func schemaFloat(ts *TS, schema Value, key internedString) (optFloat, bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return optFloat{}, ok
	}
	f, ok := extractF64(ts, v)
	return optFloat{f, true}, ok
}

type constrainedFloatValidator struct {
	floatValidator
	multipleOf     optFloat
	le, lt, ge, gt optFloat
}

func buildConstrainedFloat(ts *TS, schema, config Value) (validator, bool) {
	v := &constrainedFloatValidator{}
	var ok bool
	if v.multipleOf, ok = schemaFloat(ts, schema, strMultipleOf); !ok {
		return nil, false
	}
	if v.multipleOf.is && (!isFinite(v.multipleOf.f) || v.multipleOf.f <= 0) {
		setError(ts, vm.PyExc_ValueError, "'multiple_of' must be a finite number greater than 0")
		return nil, false
	}
	if !v.fill(ts, schema, config) {
		return nil, false
	}
	for _, bound := range [...]struct {
		key   internedString
		place *optFloat
	}{{strLe, &v.le}, {strLt, &v.lt}, {strGe, &v.ge}, {strGt, &v.gt}} {
		if *bound.place, ok = schemaFloat(ts, schema, bound.key); !ok {
			return nil, false
		}
	}
	return v, true
}

func (v *constrainedFloatValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	either, err := v.number(ts, in, st)
	if err != nil {
		return vm.NULL, err
	}
	f := either.asF64()
	if v.multipleOf.is {
		m := v.multipleOf.f
		// The conversion of the product keeps Go from joining it with the
		// difference into one operation, which would round once only.
		if diff := math.Abs(f - float64(math.Round(f/m)*m)); diff > 1e-9 {
			return vm.NULL, newValError(errMultipleOf(v.multipleOf.number()), in)
		}
	}
	// A NaN is within no bound.
	switch {
	case v.le.is && !(f <= v.le.f):
		return vm.NULL, newValError(errLessThanEqual(v.le.number()), in)
	case v.lt.is && !(f < v.lt.f):
		return vm.NULL, newValError(errLessThan(v.lt.number()), in)
	case v.ge.is && !(f >= v.ge.f):
		return vm.NULL, newValError(errGreaterThanEqual(v.ge.number()), in)
	case v.gt.is && !(f > v.gt.f):
		return vm.NULL, newValError(errGreaterThan(v.gt.number()), in)
	}
	return either.object(), nil
}

func (*constrainedFloatValidator) getName() string { return "constrained-float" }
func (v *constrainedFloatValidator) debugNode() any {
	return debugVariant("ConstrainedFloat", "ConstrainedFloatValidator",
		debugField{"strict", v.strict}, debugField{"allow_inf_nan", v.allowInfNan},
		debugField{"multiple_of", v.multipleOf},
		debugField{"le", v.le}, debugField{"lt", v.lt}, debugField{"ge", v.ge}, debugField{"gt", v.gt})
}
