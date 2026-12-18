// Benchmarks of the hardware and the software mechanisms of fpstatus (NumPy 2.5.5, ieee754.cpp).

package fpstatus

import (
	"math"
	"runtime"
	"testing"
)

// The cost of the pieces, in ns per call.

func BenchmarkLockUnlock(b *testing.B) {
	for i := 0; i < b.N; i++ {
		runtime.LockOSThread()
		runtime.UnlockOSThread()
	}
}

func BenchmarkRawGet(b *testing.B) {
	var s uint64
	for i := 0; i < b.N; i++ {
		s += rawGet()
	}
	sinkInt = int(s)
}

func BenchmarkRawClear(b *testing.B) {
	for i := 0; i < b.N; i++ {
		rawClear(rawAll)
	}
}

func BenchmarkRawRaise(b *testing.B) {
	for i := 0; i < b.N; i++ {
		rawRaise(rawInvalid)
	}
}

// A bracket around nothing: Clear (flags clean) and Get.
func BenchmarkBracketClean(b *testing.B) {
	for i := 0; i < b.N; i++ {
		var br Barrier
		ClearFloatstatusBarrier(&br)
		sinkInt += GetFloatstatusBarrier(&br)
	}
}

// A bracket whose flags are set, so that Clear has to clear (the second round).
func BenchmarkBracketDirty(b *testing.B) {
	for i := 0; i < b.N; i++ {
		var br Barrier
		ClearFloatstatusBarrier(&br)
		SetFloatstatusInvalid()
		sinkInt += GetFloatstatusBarrier(&br)
	}
}

// A bracket without the thread lock: what the bracket would cost if the lock were free.
func BenchmarkBracketNoLock(b *testing.B) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := 0; i < b.N; i++ {
		sinkInt += ClearFloatstatusBarrier(nil)
		sinkInt += GetFloatstatusBarrier(nil)
	}
}

var sinkInt int

// The loops: n elements, plain, in a hardware bracket, and with the software checks.

func loopData(n int, lo, hi float64) (a, c, out []float64) {
	a = make([]float64, n)
	c = make([]float64, n)
	out = make([]float64, n)
	for i := range a {
		f := float64(i%97+1) / 97
		a[i] = lo + (hi-lo)*f
		c[i] = lo + (hi-lo)*(1-f/2)
	}
	return
}

func plainAdd(out, a, b []float64) {
	for i := range out {
		out[i] = a[i] + b[i]
	}
}
func plainMul(out, a, b []float64) {
	for i := range out {
		out[i] = a[i] * b[i]
	}
}
func plainDiv(out, a, b []float64) {
	for i := range out {
		out[i] = a[i] / b[i]
	}
}
func plainSqrt(out, a []float64) {
	for i := range out {
		out[i] = math.Sqrt(a[i])
	}
}
func plainExp(out, a []float64) {
	for i := range out {
		out[i] = math.Exp(a[i])
	}
}
func plainLog(out, a []float64) {
	for i := range out {
		out[i] = math.Log(a[i])
	}
}
func plainPow(out, a, b []float64) {
	for i := range out {
		out[i] = math.Pow(a[i], b[i])
	}
}
func plainFloorDivide(out, a, b []float64) {
	for i := range out {
		x, y := a[i], b[i]
		mod := math.Mod(x, y)
		div := (x - mod) / y
		if mod != 0 {
			if (y < 0) != (mod < 0) {
				div -= 1
			}
		}
		fd := math.Floor(div)
		if div-fd > 0.5 {
			fd++
		}
		out[i] = fd
	}
}

type kernel struct {
	name  string
	lo    float64
	hi    float64
	plain func(out, a, b []float64)
	sw    func(s *swState, out, a, b []float64)
}

func un(f func(out, a []float64)) func(out, a, b []float64) {
	return func(out, a, b []float64) { f(out, a) }
}
func unsw(f func(s *swState, out, a []float64)) func(s *swState, out, a, b []float64) {
	return func(s *swState, out, a, b []float64) { f(s, out, a) }
}

var kernels = []kernel{
	{"add", 1, 100, plainAdd, swAdd},
	{"multiply", 1, 100, plainMul, swMul},
	{"divide", 1, 100, plainDiv, swDiv},
	{"sqrt", 1, 100, un(plainSqrt), unsw(swSqrt)},
	{"exp", 1, 20, un(plainExp), unsw(swExp)},
	{"log", 1, 100, un(plainLog), unsw(swLog)},
	{"power", 1, 20, plainPow, swPow},
	{"floor_divide", 1, 100, plainFloorDivide, swFloorDivide},
}

func BenchmarkLoops(b *testing.B) {
	for _, k := range kernels {
		for _, n := range []int{1, 16, 1024, 65536} {
			a, c, out := loopData(n, k.lo, k.hi)
			b.Run(k.name+"/"+itoa(n)+"/plain", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					k.plain(out, a, c)
				}
			})
			b.Run(k.name+"/"+itoa(n)+"/hardware", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					var br Barrier
					ClearFloatstatusBarrier(&br)
					k.plain(out, a, c)
					sinkInt += GetFloatstatusBarrier(&br)
				}
			})
			b.Run(k.name+"/"+itoa(n)+"/software", func(b *testing.B) {
				var s swState
				for i := 0; i < b.N; i++ {
					s.flags = 0
					k.sw(&s, out, a, c)
					sinkInt += s.flags
				}
			})
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}
