// Translates the methods for str, bool, int and float of
// src/input/input_string.rs: an input that is a StringMapping, a str or a dict
// of them. The date and time, container and argument methods are in the files
// of their types.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// stringsText is the text of a str; ok is false for a dict.
func (in input) stringsText(ts *TS) (s string, ok bool, err *valError) {
	if !vm.PyUnicode_Check(in.py) {
		return "", false, nil
	}
	s, err = strText(ts, in.py)
	return s, true, err
}

// validateStrStrings is validate_str.
func (in input) validateStrStrings(*TS) (eitherStr, exactness, *valError) {
	if !vm.PyUnicode_Check(in.py) {
		return eitherStr{}, 0, newValError(errStringType(), in)
	}
	return eitherStr{py: in.py}, exactnessStrict, nil
}

// exactStrStrings is exact_str: a str is only "strict" here.
func (in input) exactStrStrings(*TS) (eitherStr, *valError) {
	return eitherStr{}, newValError(errStringType(), in)
}

// validateBoolStrings is validate_bool.
func (in input) validateBoolStrings(ts *TS) (bool, exactness, *valError) {
	s, ok, err := in.stringsText(ts)
	switch {
	case err != nil:
		return false, 0, err
	case !ok:
		return false, 0, newValError(errBoolType(), in)
	}
	return in.strAsBool(s, exactnessStrict)
}

// validateIntStrings is validate_int.
func (in input) validateIntStrings(ts *TS) (eitherInt, exactness, *valError) {
	s, ok, err := in.stringsText(ts)
	switch {
	case err != nil:
		return eitherInt{}, 0, err
	case !ok:
		return eitherInt{}, 0, newValError(errIntType(), in)
	}
	return in.strAsInt(s, exactnessStrict)
}

// exactIntStrings is exact_int: an int is only "strict" here.
func (in input) exactIntStrings(ts *TS) (eitherInt, *valError) {
	if _, _, err := in.validateIntStrings(ts); err != nil {
		return eitherInt{}, err
	}
	return eitherInt{}, newValError(errIntType(), in)
}

// validateFloatStrings is validate_float.
func (in input) validateFloatStrings(ts *TS) (eitherFloat, exactness, *valError) {
	s, ok, err := in.stringsText(ts)
	switch {
	case err != nil:
		return eitherFloat{}, 0, err
	case !ok:
		return eitherFloat{}, 0, newValError(errFloatType(), in)
	}
	return in.strAsFloat(s, exactnessStrict)
}
