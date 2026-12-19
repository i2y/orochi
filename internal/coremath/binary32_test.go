package coremath

import "math"

func init() {
	// CORE_MATH_SUPPORT_ERRNO is off (doc.go), so the constants used only to
	// decide whether errno is set are not translated.
	literalExceptions["expf.go"] = []string{"-0x1.5d58ap+06"}
	literalExceptions["expm1f.go"] = []string{"-0x1p-126", "-0x1p-126"}
	literalExceptions["log1pf.go"] = []string{"-0x1p-126", "-0x800000", "-0x800000"}
	// In round-to-nearest, the C's constant expressions with 0x1p-25 and
	// 0x1p-26 round to their other operand: -1 + 2^-26 is exactly -1, and
	// the three exp2f corrections are below half a float32 ulp. The Go
	// translation writes those rounded values instead of the constant
	// expressions, which Go would evaluate exactly at compile time (doc.go).
	literalExceptions["expm1f.go"] = append(literalExceptions["expm1f.go"], "-0x1p-26", "-0x1p-26")
	literalExceptions["exp2f.go"] = []string{"-0x1p-25", "-0x1p-26", "-0x1p-26"}
}

// binary32Edges are inputs at the edges of the binary32 functions' paths and
// of the range of float32.
func binary32Edges() []float32 {
	xs := []float32{
		0, math.Float32frombits(0x80000000), 1, -1, 2, -2, 0.5, -0.5,
		float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
		math.Float32frombits(0x7f800001), math.Float32frombits(0xff800001), // signaling NaNs
		math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
		0x1p-126, -0x1p-126, math.Float32frombits(0x007fffff), math.Float32frombits(0x807fffff),
	}
	add := func(x float32) {
		xs = append(xs, math.Nextafter32(x, float32(math.Inf(-1))), x, math.Nextafter32(x, float32(math.Inf(1))))
	}
	// expf's thresholds.
	add(0x1.93813ep-16)
	add(-0x1.93813ep-16)
	add(0x1.62e42ep+6)
	add(-0x1.9d1d8p+6)
	add(-0x1.5d58ap+6)
	// exp2f's thresholds and exceptional inputs.
	add(0x1p-26)
	add(-0x1p-26)
	add(128)
	add(-128)
	add(-126)
	add(-149)
	add(-150)
	for _, bits := range []uint32{0x3b429d37, 0xbcf3a937, 0xb8d3d026} {
		add(math.Float32frombits(bits))
	}
	// logf and log2f near 1.
	add(1)
	// log1pf's thresholds.
	add(-1)
	add(0x1p-25)
	add(-0x1p-25)
	add(0x1.1p-6)
	add(-0x1.1p-6)
	// expm1f's thresholds.
	add(0x1.6a09e8p-24)
	add(-0x1.6a09e8p-24)
	add(0x1.4p-3)
	add(-0x1.4p-3)
	add(0x1.62e43p+6)
	add(-0x1.62e43p+6)
	add(math.Float32frombits(0xc18aa123))
	return xs
}
