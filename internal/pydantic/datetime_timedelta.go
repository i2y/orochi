// Translates src/validators/timedelta.rs.

package pydantic

import (
	"math/big"
	"strconv"

	"github.com/i2y/orochi/internal/pydantic/speedate"
	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("timedelta", buildTimedeltaValidator) }

type timedeltaValidator struct {
	strict      bool
	constrained bool
	multipleOf  *speedate.Duration
	bounds      temporalBounds[speedate.Duration]
	precision   speedate.MicrosecondsPrecisionOverflowBehavior
}

func (*timedeltaValidator) getName() string { return "timedelta" }

func buildTimedeltaValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	read := func(ts *TS, in input) (r speedate.Duration, f temporalFailure, ok bool) {
		v, _, f := in.readTimedelta(ts, false, speedate.Error)
		if f.kind == noFailure {
			r, ok = v.toDuration(ts)
		}
		return r, f, ok
	}
	d := &timedeltaValidator{}
	var ok bool
	if d.multipleOf, ok = boundFromSchema(ts, schema, strMultipleOf, "timedelta", read); !ok {
		return nil, false
	}
	if m := d.multipleOf; m != nil && (!m.Positive || *m == speedate.Duration{Positive: true}) {
		setError(ts, vm.PyExc_ValueError, "'multiple_of' must be greater than 0")
		return nil, false
	}
	if !d.bounds.build(ts, schema, "timedelta", read) {
		return nil, false
	}
	if d.strict, ok = strictFromSchema(ts, schema, config); !ok {
		return nil, false
	}
	if d.precision, ok = microsecondsPrecision(ts, schema, config); !ok {
		return nil, false
	}
	d.constrained = d.multipleOf != nil || d.bounds.any()
	return d, true
}

func (d *timedeltaValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	delta, match, f := in.readTimedelta(ts, st.strictOr(d.strict), d.precision)
	if f.kind != noFailure {
		return vm.NULL, f.valError(in, errTimeDeltaType, errTimeDeltaParsing)
	}
	st.floorExactness(match)
	v := delta.intoPy(ts)
	if v.IsNULL() {
		return vm.NULL, errInternal
	}
	if d.constrained {
		raw, ok := delta.toDuration(ts)
		if !ok {
			return vm.NULL, errInternal
		}
		text := func(bound speedate.Duration) (string, bool) { return humanTimedelta(ts, bound) }
		if d.multipleOf != nil && !isMultipleOf(raw, *d.multipleOf) {
			s, ok := text(*d.multipleOf)
			if !ok {
				return vm.NULL, errInternal
			}
			return vm.NULL, newValErrorValue(errMultipleOf(textNumber(s)), inputValue{py: v})
		}
		if err := d.bounds.check(raw, text, inputValue{py: v}); err != nil {
			return vm.NULL, err
		}
	}
	return v, nil
}

// isMultipleOf reports whether d is a whole number of times m, which is
// positive. The sign of d does not matter.
func isMultipleOf(d, m speedate.Duration) bool {
	a, b := absSeconds(d), absSeconds(m)
	if microsFit(a) && microsFit(b) {
		return (a*1_000_000+int64(d.Microsecond))%(b*1_000_000+int64(m.Microsecond)) == 0
	}
	x, y := bigMicroseconds(a, d.Microsecond), bigMicroseconds(b, m.Microsecond)
	return x.Rem(x, y).Sign() == 0
}

func absSeconds(d speedate.Duration) int64 { return 86_400*int64(d.Day) + int64(d.Second) }

func bigMicroseconds(seconds int64, microseconds uint32) *big.Int {
	n := big.NewInt(seconds)
	n.Mul(n, big.NewInt(1_000_000))
	return n.Add(n, big.NewInt(int64(microseconds)))
}

// humanTimedelta is pydelta_to_human_readable of the duration as a timedelta:
// "-2 days and 23 hours and 1 second".
func humanTimedelta(ts *TS, d speedate.Duration) (string, bool) {
	v := durationAsPyTimedelta(ts, d)
	if v.IsNULL() {
		return "", false
	}
	seconds := vm.GET_TD_SECONDS(v)
	var buf []byte
	part := func(n int, unit string) {
		if n == 0 {
			return
		}
		if buf != nil {
			buf = append(buf, " and "...)
		}
		buf = strconv.AppendInt(buf, int64(n), 10)
		buf = append(buf, ' ')
		buf = append(buf, unit...)
		if n != 1 {
			buf = append(buf, 's')
		}
	}
	part(vm.GET_TD_DAYS(v), "day")
	part(seconds/3600, "hour")
	part(seconds%3600/60, "minute")
	part(seconds%60, "second")
	part(vm.GET_TD_MICROSECONDS(v), "microsecond")
	if buf == nil {
		buf = append(buf, "0 seconds"...)
	}
	return string(buf), true
}
