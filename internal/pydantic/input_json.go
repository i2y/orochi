// Translates the methods for str, bool, int and float of
// src/input/input_json.rs: an input that is a JSON value, or a key of a JSON
// object. The date and time, container and argument methods are in the files
// of their types.

package pydantic

import (
	"math/big"
	"strconv"

	"github.com/i2y/orochi/internal/pydantic/jiter"
)

// The methods below are for the kinds inputJSON and inputJSONKey. A str is
// "strict" and not "exact" because in JSON it also stands for values such as
// a UUID or a date.

// validateStrJSON is validate_str.
func (in input) validateStrJSON(strict, coerceNumbers bool) (eitherStr, exactness, *valError) {
	v := in.js
	if v.Kind() == jiter.Str {
		return eitherStr{s: v.Str(), ascii: v.ASCII()}, exactnessStrict, nil
	}
	if !strict && coerceNumbers {
		switch v.Kind() {
		case jiter.Int:
			return eitherStr{s: strconv.FormatInt(v.Int(), 10)}, exactnessLax, nil
		case jiter.BigInt:
			return eitherStr{s: v.BigIntText()}, exactnessLax, nil
		case jiter.Float:
			return eitherStr{s: rustFloatText(v.Float())}, exactnessLax, nil
		}
	}
	return eitherStr{}, 0, newValError(errStringType(), in)
}

// exactStrJSON is exact_str.
func (in input) exactStrJSON() (eitherStr, *valError) {
	// A key is only "strict" as a str, which the default method refuses.
	if in.kind == inputJSON && in.js.Kind() == jiter.Str {
		return eitherStr{s: in.js.Str(), ascii: in.js.ASCII()}, nil
	}
	return eitherStr{}, newValError(errStringType(), in)
}

// validateBoolJSON is validate_bool.
func (in input) validateBoolJSON(strict bool) (bool, exactness, *valError) {
	v := in.js
	if in.kind == inputJSONKey {
		return in.strAsBool(v.Str(), exactnessLax)
	}
	if v.Kind() == jiter.Bool {
		return v.Bool(), exactnessExact, nil
	}
	if !strict {
		switch v.Kind() {
		case jiter.Str:
			return in.strAsBool(v.Str(), exactnessLax)
		case jiter.Int:
			return in.intAsBool(v.Int())
		case jiter.Float:
			if i, err := in.floatAsInt(v.Float()); err == nil {
				return in.intAsBool(i)
			}
		}
	}
	return false, 0, newValError(errBoolType(), in)
}

// validateIntJSON is validate_int.
func (in input) validateIntJSON(strict bool) (eitherInt, exactness, *valError) {
	v := in.js
	if in.kind == inputJSONKey {
		return in.strAsInt(v.Str(), exactnessLax)
	}
	switch v.Kind() {
	case jiter.Int:
		return eitherInt{i: v.Int()}, exactnessExact, nil
	case jiter.BigInt:
		return eitherInt{big: v.BigInt()}, exactnessExact, nil
	}
	if !strict {
		switch v.Kind() {
		case jiter.Bool:
			e := eitherInt{}
			if v.Bool() {
				e.i = 1
			}
			return e, exactnessLax, nil
		case jiter.Float:
			i, err := in.floatAsInt(v.Float())
			if err != nil {
				return eitherInt{}, 0, err
			}
			return eitherInt{i: i}, exactnessLax, nil
		case jiter.Str:
			return in.strAsInt(v.Str(), exactnessLax)
		}
	}
	return eitherInt{}, 0, newValError(errIntType(), in)
}

// exactIntJSON is exact_int.
func (in input) exactIntJSON() (eitherInt, *valError) {
	e, match, err := in.validateIntJSON(true)
	if err == nil && match != exactnessExact {
		err = newValError(errIntType(), in)
	}
	return e, err
}

// validateFloatJSON is validate_float.
func (in input) validateFloatJSON(strict bool) (eitherFloat, exactness, *valError) {
	v := in.js
	if in.kind == inputJSONKey {
		return in.strAsFloat(v.Str(), exactnessLax)
	}
	switch v.Kind() {
	case jiter.Float:
		return eitherFloat{f: v.Float()}, exactnessExact, nil
	case jiter.Int:
		return eitherFloat{f: float64(v.Int())}, exactnessStrict, nil
	case jiter.BigInt:
		// The nearest float, or an infinity.
		f, _ := new(big.Float).SetInt(v.BigInt()).Float64()
		return eitherFloat{f: f}, exactnessStrict, nil
	}
	if !strict {
		switch v.Kind() {
		case jiter.Bool:
			e := eitherFloat{}
			if v.Bool() {
				e.f = 1
			}
			return e, exactnessLax, nil
		case jiter.Str:
			return in.strAsFloat(v.Str(), exactnessLax)
		}
	}
	return eitherFloat{}, 0, newValError(errFloatType(), in)
}
