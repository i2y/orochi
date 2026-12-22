// Translates src/input/shared.rs: the conversions between texts, numbers and
// bools that all inputs share.

package pydantic

import "math"

// strAsBool is str_as_bool, with the exactness of the result.
func (in input) strAsBool(s string, e exactness) (bool, exactness, *valError) {
	var lower [5]byte
	if len(s) > 0 && len(s) <= len(lower) {
		for i := range len(s) {
			c := s[i]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			lower[i] = c
		}
		switch string(lower[:len(s)]) {
		case "0", "f", "n", "no", "off", "false":
			return false, e, nil
		case "1", "t", "y", "on", "yes", "true":
			return true, e, nil
		}
	}
	return false, 0, newValError(errBoolParsing(), in)
}

// intAsBool is int_as_bool.
func (in input) intAsBool(i int64) (bool, exactness, *valError) {
	if i != 0 && i != 1 {
		return false, 0, newValError(errBoolParsing(), in)
	}
	return i == 1, exactnessLax, nil
}

// floatAsInt is float_as_int.
func (in input) floatAsInt(f float64) (int64, *valError) {
	switch {
	case math.IsInf(f, 0) || math.IsNaN(f):
		return 0, newValError(errFiniteNumber(), in)
	case f != math.Trunc(f):
		return 0, newValError(errIntFromFloat(), in)
	case math.MinInt64 < f && f < math.MaxInt64:
		return int64(f), nil
	}
	return 0, newValError(errIntParsingSize(), in)
}
