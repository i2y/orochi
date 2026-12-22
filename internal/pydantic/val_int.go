// Translates src/validators/int.rs.

package pydantic

import (
	"cmp"
	"math/big"

	"github.com/i2y/orochi/internal/vm"
)

func init() {
	registerValidator("int", func(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
		constrained, ok := hasBounds(ts, schema)
		if !ok {
			return nil, false
		}
		if constrained {
			return buildConstrainedInt(ts, schema, config)
		}
		strict, ok := isStrict(ts, schema, config)
		return &intValidator{strict}, ok
	})
}

// hasBounds reports whether the schema of an int or a float has one of the
// constraints, whatever its value is.
func hasBounds(ts *TS, schema Value) (constrained, ok bool) {
	for _, key := range [...]internedString{strMultipleOf, strLe, strLt, strGe, strGt} {
		v, ok := schemaGet(ts, schema, key)
		if !ok || !v.IsNULL() {
			return ok, ok
		}
	}
	return false, true
}

type intValidator struct{ strict bool }

func (v *intValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	i, e, err := in.validateInt(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	return i.object(), nil
}

func (*intValidator) getName() string { return "int" }
func (v *intValidator) debugNode() any {
	return debugVariant("Int", "IntValidator", debugField{"strict", v.strict})
}

/* ----- Int */

// bigOrInt is Int of src/input/return_enums.rs: big, or i when that is nil.
type bigOrInt struct {
	i   int64
	big *big.Int
}

// asInt is EitherInt::as_int, with the error int_parsing_size.
func (e eitherInt) asInt(ts *TS) (bigOrInt, *valError) {
	if e.py.IsNULL() {
		return bigOrInt{e.i, e.big}, nil
	}
	if i, ok := tryI64(ts, e.py); ok {
		return bigOrInt{i: i}, nil
	}
	v := e.py
	if !vm.PyLong_Check(v) {
		// The value of a member of an enum can be any object.
		v = vm.PyNumber_Index(ts, v)
		if v.IsNULL() {
			vm.X_PyErr_Clear(ts)
			return bigOrInt{}, newValErrorValue(errIntParsingSize(), inputValue{py: e.py})
		}
	}
	big, _ := vm.PyLong_AsBigCopy(v)
	return bigOrInt{big: big}, nil
}

// cmp compares n with m, as big.Int's Cmp does.
func (n bigOrInt) cmp(m bigOrInt) int {
	if n.big == nil && m.big == nil {
		return cmp.Compare(n.i, m.i)
	}
	return n.asBig().Cmp(m.asBig())
}

func (n bigOrInt) asBig() *big.Int {
	if n.big != nil {
		return n.big
	}
	return big.NewInt(n.i)
}

// isMultipleOf reports whether n is a multiple of m, which is positive.
func (n bigOrInt) isMultipleOf(m bigOrInt) bool {
	if n.big == nil && m.big == nil {
		return n.i%m.i == 0
	}
	return new(big.Int).Rem(n.asBig(), m.asBig()).Sign() == 0
}

// number is n as a value in an error.
func (n bigOrInt) number() number {
	if n.big != nil {
		return number{kind: numberBigInt, big: n.big}
	}
	return number{kind: numberInt, integer: n.i}
}

func (n bigOrInt) debugNode() any {
	if n.big != nil {
		return debugTuple{"Big", []any{debugRaw(n.big.String())}}
	}
	return debugTuple{"I64", []any{n.i}}
}

// optInt is an Option<Int>.
type optInt struct {
	bigOrInt
	is bool
}

func (n optInt) debugNode() any {
	if !n.is {
		return debugNone
	}
	return debugSome{n.bigOrInt}
}

// schemaInt is validate_as_int: a bound, which can be whatever a lax int can
// be.
func schemaInt(ts *TS, schema Value, key internedString) (optInt, bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return optInt{}, ok
	}
	i, _, err := pythonInput(v).validateInt(ts, false)
	if err == nil {
		var n bigOrInt
		if n, err = i.asInt(ts); err == nil {
			return optInt{n, true}, true
		}
	}
	vm.X_PyErr_Clear(ts)
	setError(ts, vm.PyExc_ValueError, "'"+key.String()+"' must be coercible to an integer")
	return optInt{}, false
}

/* ----- ConstrainedIntValidator */

type constrainedIntValidator struct {
	strict         bool
	multipleOf     optInt
	le, lt, ge, gt optInt
}

func buildConstrainedInt(ts *TS, schema, config Value) (validator, bool) {
	v := &constrainedIntValidator{}
	var ok bool
	if v.multipleOf, ok = schemaInt(ts, schema, strMultipleOf); !ok {
		return nil, false
	}
	if v.multipleOf.is && v.multipleOf.cmp(bigOrInt{}) <= 0 {
		setError(ts, vm.PyExc_ValueError, "'multiple_of' must be a finite number greater than 0")
		return nil, false
	}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	for _, bound := range [...]struct {
		key   internedString
		place *optInt
	}{{strLe, &v.le}, {strLt, &v.lt}, {strGe, &v.ge}, {strGt, &v.gt}} {
		if *bound.place, ok = schemaInt(ts, schema, bound.key); !ok {
			return nil, false
		}
	}
	return v, true
}

func (v *constrainedIntValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	i, e, err := in.validateInt(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	n, err := i.asInt(ts)
	switch {
	case err != nil:
		return vm.NULL, err
	case v.multipleOf.is && !n.isMultipleOf(v.multipleOf.bigOrInt):
		return vm.NULL, newValError(errMultipleOf(v.multipleOf.number()), in)
	case v.le.is && n.cmp(v.le.bigOrInt) > 0:
		return vm.NULL, newValError(errLessThanEqual(v.le.number()), in)
	case v.lt.is && n.cmp(v.lt.bigOrInt) >= 0:
		return vm.NULL, newValError(errLessThan(v.lt.number()), in)
	case v.ge.is && n.cmp(v.ge.bigOrInt) < 0:
		return vm.NULL, newValError(errGreaterThanEqual(v.ge.number()), in)
	case v.gt.is && n.cmp(v.gt.bigOrInt) <= 0:
		return vm.NULL, newValError(errGreaterThan(v.gt.number()), in)
	}
	return i.object(), nil
}

func (*constrainedIntValidator) getName() string { return "constrained-int" }
func (v *constrainedIntValidator) debugNode() any {
	return debugVariant("ConstrainedInt", "ConstrainedIntValidator",
		debugField{"strict", v.strict}, debugField{"multiple_of", v.multipleOf},
		debugField{"le", v.le}, debugField{"lt", v.lt}, debugField{"ge", v.ge}, debugField{"gt", v.gt})
}
