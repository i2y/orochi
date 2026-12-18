// Translation of numpy/_core/include/numpy/random/bitgen.h in NumPy 2.5.5.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

// BitGen is the Go equivalent of bitgen_t.
//
// Each method advances or otherwise uses the concrete generator exactly as
// the corresponding function pointer in NumPy's bitgen_t does. NextRaw is
// the generator's raw stream exposed by BitGenerator.random_raw; for MT19937
// this is one zero-extended 32-bit draw, while for the 64-bit generators it is
// the same as NextUint64.
type BitGen interface {
	NextUint64() uint64
	NextUint32() uint32
	NextDouble() float64
	NextRaw() uint64
}

func nextUint32(bitgenState BitGen) uint32  { return bitgenState.NextUint32() }
func nextUint64(bitgenState BitGen) uint64  { return bitgenState.NextUint64() }
func nextDouble(bitgenState BitGen) float64 { return bitgenState.NextDouble() }

func nextFloat(bitgenState BitGen) float32 {
	return float32(float32(nextUint32(bitgenState)>>8) * (1.0 / 16777216.0))
}

// uint64ToDouble translates uint64_to_double from numpy/random/_common.pxd.
func uint64ToDouble(x uint64) float64 {
	return float64(float64(x>>11) * (1.0 / 9007199254740992.0))
}
