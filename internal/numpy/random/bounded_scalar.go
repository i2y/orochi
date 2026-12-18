// Translation of the scalar range arithmetic in
// numpy/random/_bounded_integers.pyx.in in NumPy 2.5.5. The broadcast loop's
// buffering is exposed by the bounded primitive functions in bounded.go.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

import (
	"errors"
	"math/big"
)

// scalarRange translates the shared scalar prefix of the generated _rand_*
// functions: subtract one from an open upper endpoint before any fixed-width
// conversion, validate the resulting closed endpoints, and compute the unsigned
// offset and inclusive range. low and high are arbitrary-precision because the
// Cython implementation keeps Python integers until after this subtraction.
func scalarRange(low, high *big.Int, closed bool, min, max *big.Int, typeName string, signed bool) (off, rng uint64, err error) {
	if low == nil || high == nil {
		return 0, 0, errors.New("low and high must be integers")
	}
	l := new(big.Int).Set(low)
	h := new(big.Int).Set(high)
	if !closed {
		h.Sub(h, big.NewInt(1))
	}
	if l.Cmp(min) < 0 {
		return 0, 0, errors.New("low is out of bounds for " + typeName)
	}
	if h.Cmp(max) > 0 {
		return 0, 0, errors.New("high is out of bounds for " + typeName)
	}
	if l.Cmp(h) > 0 {
		return 0, 0, errors.New("low is greater than high in the closed interval")
	}
	r := new(big.Int).Sub(h, l)
	if signed {
		// Conversion through int64 implements the fixed-width two's-complement
		// reinterpretation performed by the pair of C casts in Cython.
		return uint64(l.Int64()), r.Uint64(), nil
	}
	return l.Uint64(), r.Uint64(), nil
}

func scalarRangeSigned(low, high *big.Int, closed bool, min, max int64, typeName string) (off, rng uint64, err error) {
	return scalarRange(low, high, closed, big.NewInt(min), big.NewInt(max), typeName, true)
}

func scalarRangeUnsigned(low, high *big.Int, closed bool, max uint64, typeName string) (off, rng uint64, err error) {
	return scalarRange(low, high, closed, big.NewInt(0), new(big.Int).SetUint64(max), typeName, false)
}

// RandUint64Fill translates the scalar path of _rand_uint64. len(out) is the
// requested size. The output contains the same bit patterns as NumPy's uint64
// ndarray. low and high are the Python-level endpoints before the open-endpoint
// adjustment; this permits high=2**64 for the full open interval [0, 2**64).
func RandUint64Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []uint64) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeUnsigned(low, high, closed, ^uint64(0), "uint64")
	if err != nil {
		return err
	}
	BoundedUint64Fill(bitgenState, off, rng, useMasked, out)
	return nil
}

// RandInt64Fill translates the scalar path of _rand_int64.
func RandInt64Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []int64) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeSigned(low, high, closed, -0x8000000000000000, 0x7fffffffffffffff, "int64")
	if err != nil {
		return err
	}
	tmp := make([]uint64, len(out))
	BoundedUint64Fill(bitgenState, off, rng, useMasked, tmp)
	for i, v := range tmp {
		out[i] = int64(v)
	}
	return nil
}

// RandUint32Fill translates the scalar path of _rand_uint32.
func RandUint32Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []uint32) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeUnsigned(low, high, closed, 0xffffffff, "uint32")
	if err != nil {
		return err
	}
	BoundedUint32Fill(bitgenState, uint32(off), uint32(rng), useMasked, out)
	return nil
}

// RandInt32Fill translates the scalar path of _rand_int32.
func RandInt32Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []int32) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeSigned(low, high, closed, -0x80000000, 0x7fffffff, "int32")
	if err != nil {
		return err
	}
	tmp := make([]uint32, len(out))
	BoundedUint32Fill(bitgenState, uint32(int32(off)), uint32(rng), useMasked, tmp)
	for i, v := range tmp {
		out[i] = int32(v)
	}
	return nil
}

// RandUint16Fill translates the scalar path of _rand_uint16.
func RandUint16Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []uint16) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeUnsigned(low, high, closed, 0xffff, "uint16")
	if err != nil {
		return err
	}
	BoundedUint16Fill(bitgenState, uint16(off), uint16(rng), useMasked, out)
	return nil
}

// RandInt16Fill translates the scalar path of _rand_int16.
func RandInt16Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []int16) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeSigned(low, high, closed, -0x8000, 0x7fff, "int16")
	if err != nil {
		return err
	}
	tmp := make([]uint16, len(out))
	BoundedUint16Fill(bitgenState, uint16(int16(off)), uint16(rng), useMasked, tmp)
	for i, v := range tmp {
		out[i] = int16(v)
	}
	return nil
}

// RandUint8Fill translates the scalar path of _rand_uint8.
func RandUint8Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []uint8) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeUnsigned(low, high, closed, 0xff, "uint8")
	if err != nil {
		return err
	}
	BoundedUint8Fill(bitgenState, uint8(off), uint8(rng), useMasked, out)
	return nil
}

// RandInt8Fill translates the scalar path of _rand_int8.
func RandInt8Fill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []int8) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeSigned(low, high, closed, -0x80, 0x7f, "int8")
	if err != nil {
		return err
	}
	tmp := make([]uint8, len(out))
	BoundedUint8Fill(bitgenState, uint8(int8(off)), uint8(rng), useMasked, tmp)
	for i, v := range tmp {
		out[i] = int8(v)
	}
	return nil
}

// RandBoolFill translates the scalar path of _rand_bool.
func RandBoolFill(bitgenState BitGen, low, high *big.Int, useMasked, closed bool, out []bool) error {
	if len(out) == 0 {
		return nil
	}
	off, rng, err := scalarRangeUnsigned(low, high, closed, 1, "bool")
	if err != nil {
		return err
	}
	BoundedBoolFill(bitgenState, off != 0, rng != 0, useMasked, out)
	return nil
}
