// Integer coercion helpers used by the NumPy 2.5.5 seeding translations in
// numpy/random/bit_generator.pyx and numpy/random/_mt19937.pyx.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

import (
	"math/big"
	"reflect"
)

func integerValue(x any) (*big.Int, bool) {
	if bi, ok := x.(*big.Int); ok {
		return new(big.Int).Set(bi), true
	}
	v := reflect.ValueOf(x)
	if !v.IsValid() {
		return nil, false
	}
	return integerReflectValue(v)
}

func integerReflectValue(v reflect.Value) (*big.Int, bool) {
	if !v.IsValid() {
		return nil, false
	}
	if v.Kind() == reflect.Interface {
		v = v.Elem()
		if !v.IsValid() {
			return nil, false
		}
	}
	if v.Type() == reflect.TypeOf((*big.Int)(nil)) && !v.IsNil() {
		return new(big.Int).Set(v.Interface().(*big.Int)), true
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return big.NewInt(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return new(big.Int).SetUint64(v.Uint()), true
	}
	return nil, false
}
