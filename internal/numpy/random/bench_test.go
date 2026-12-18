// Benchmarks for the translated NumPy 2.5.5 bit-generator and distribution
// functions in numpy/random/src/mt19937 and numpy/random/src/distributions.

package random

import "testing"

func BenchmarkMT19937NextUint64(b *testing.B) {
	mt, err := NewMT19937(uint64(1234))
	if err != nil {
		b.Fatal(err)
	}
	var x uint64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x = mt.NextUint64()
	}
	_ = x
}

func BenchmarkMT19937NextDouble(b *testing.B) {
	mt, err := NewMT19937(uint64(1234))
	if err != nil {
		b.Fatal(err)
	}
	var x float64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x = mt.NextDouble()
	}
	_ = x
}

func BenchmarkStandardNormal(b *testing.B) {
	mt, err := NewMT19937(uint64(1234))
	if err != nil {
		b.Fatal(err)
	}
	var x float64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x = StandardNormal(mt)
	}
	_ = x
}

func BenchmarkLegacyGauss(b *testing.B) {
	mt, err := NewMT19937(uint64(1234))
	if err != nil {
		b.Fatal(err)
	}
	aug := &AugBitGen{BitGenerator: mt}
	var x float64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x = LegacyGauss(aug)
	}
	_ = x
}

func BenchmarkBoundedUint64Fill(b *testing.B) {
	const count = 1024
	mt, err := NewMT19937(uint64(1234))
	if err != nil {
		b.Fatal(err)
	}
	out := make([]uint64, count)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		BoundedUint64Fill(mt, 0, 0xdeadbeef, false, out)
	}
	b.StopTimer()
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*count), "ns/value")
	_ = out[0]
}
