// Translates how pydantic-core serializes dates, times and durations:
// src/serializers/type_serializers/datetime_etc.rs and timedelta.rs, and the
// methods of TemporalMode of src/serializers/config.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// temporalKind is the type of a value that a temporalMode is for.
type temporalKind uint8

const (
	kindDatetime temporalKind = iota
	kindDate
	kindTime
	kindTimedelta
)

// convert returns the text or, in the modes with numbers, the number for v,
// which must be of the given kind.
//
// Each product below has a conversion of its own, so that no compiler joins it
// with the sum to one operation, whose result would have other last bits.
func (m temporalMode) convert(ts *TS, kind temporalKind, v Value) (text string, number float64, ok bool) {
	switch kind {
	case kindDatetime:
		dt, ok := dateTimeFromPy(ts, v)
		switch {
		case !ok:
			return "", 0, false
		case m == temporalISO8601:
			return dt.String(), 0, true
		case m == temporalSeconds:
			return "", float64(dt.TimestampTz()) + float64(float64(dt.Time.Microsecond)/1_000_000), true
		}
		return "", float64(float64(dt.TimestampTz())*1000) + float64(float64(dt.Time.Microsecond)/1000), true

	case kindDate:
		d, ok := dateFromPy(ts, v)
		switch {
		case !ok:
			return "", 0, false
		case m == temporalISO8601:
			return d.String(), 0, true
		case m == temporalSeconds:
			return "", float64(d.Timestamp()), true
		}
		return "", float64(d.TimestampMs()), true

	case kindTime:
		t, ok := timeFromPy(ts, v)
		if !ok {
			return "", 0, false
		}
		if m == temporalISO8601 {
			return t.String(), 0, true
		}
		hour, minute, second, micros := float64(t.Hour), float64(t.Minute), float64(t.Second), float64(t.Microsecond)
		if m == temporalSeconds {
			return "", float64(hour*3600) + float64(minute*60) + second + float64(micros/1_000_000), true
		}
		return "", float64(hour*3_600_000) + float64(minute*60_000) + float64(second*1000) + float64(micros/1000), true
	}

	delta, _ := timedeltaFromPy(v)
	switch m {
	case temporalISO8601:
		d, ok := delta.toDuration(ts)
		if !ok {
			return "", 0, false
		}
		return d.String(), 0, true
	case temporalSeconds:
		number, ok = delta.totalSeconds(ts)
	default:
		number, ok = delta.totalMilliseconds(ts)
	}
	return "", number, ok
}

// toPython is datetime_to_json, date_to_json, time_to_json and
// timedelta_to_json.
func (m temporalMode) toPython(ts *TS, kind temporalKind, v Value) Value {
	text, number, ok := m.convert(ts, kind, v)
	switch {
	case !ok:
		return vm.NULL
	case m == temporalISO8601:
		return vm.PyUnicode_FromString(text)
	}
	return vm.PyFloat_FromDouble(number)
}

// jsonKey is datetime_json_key and the like.
func (m temporalMode) jsonKey(ts *TS, kind temporalKind, v Value) (string, bool) {
	text, number, ok := m.convert(ts, kind, v)
	if ok && m != temporalISO8601 {
		text = rustFloatText(number)
	}
	return text, ok
}

// write is datetime_serialize and the like.
func (m temporalMode) write(ts *TS, kind temporalKind, v Value, w *jsonWriter) bool {
	text, number, ok := m.convert(ts, kind, v)
	switch {
	case !ok:
		return false
	case m == temporalISO8601:
		w.str(text)
	default:
		w.float(number)
	}
	return true
}

// temporalSerializer is DatetimeSerializer, DateSerializer, TimeSerializer and
// TimeDeltaSerializer.
type temporalSerializer struct {
	noLaxRetry
	kind temporalKind
	mode temporalMode
}

var temporalNames = [...]string{kindDatetime: "datetime", kindDate: "date", kindTime: "time", kindTimedelta: "timedelta"}

func init() {
	for i, name := range temporalNames {
		kind := temporalKind(i)
		registerSerializer(name, func(ts *TS, _, config Value, _ *serDefinitionsBuilder) typeSerializer {
			fromConfig := temporalFromConfig
			if kind == kindTimedelta {
				fromConfig = timedeltaFromConfig
			}
			mode, ok := fromConfig(ts, config)
			if !ok {
				return nil
			}
			return &temporalSerializer{kind: kind, mode: mode}
		})
	}
}

// takes says whether v is of the type of s. A datetime is a date for Python,
// but would lose its time.
func (s *temporalSerializer) takes(v Value) bool {
	switch s.kind {
	case kindDatetime:
		return vm.PyDateTime_Check(v)
	case kindDate:
		return vm.PyDate_Check(v) && !vm.PyDateTime_Check(v)
	case kindTime:
		return vm.PyTime_Check(v)
	}
	return vm.PyDelta_Check(v)
}

func (s *temporalSerializer) toPython(ts *TS, value Value, st *serState) Value {
	switch {
	case !s.takes(value):
		return st.fallbackPython(ts, s.getName(), value)
	case st.extra.mode == serModeJSON:
		return s.mode.toPython(ts, s.kind, value)
	}
	return value
}

func (s *temporalSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if !s.takes(key) {
		return st.fallbackKey(ts, s.getName(), key)
	}
	return s.mode.jsonKey(ts, s.kind, key)
}

func (s *temporalSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if !s.takes(value) {
		return st.fallbackJSON(ts, s.getName(), value, w)
	}
	return s.mode.write(ts, s.kind, value, w)
}

func (s *temporalSerializer) getName() string { return temporalNames[s.kind] }
