// Tests of the floating-point exception status. NumPy 2.5.5.

package fpstatus

import (
	"math"
	"runtime"
	"testing"
)

// The flag values are NumPy's (numpy/_core/include/numpy/npy_math.h).
func TestFlagValues(t *testing.T) {
	if FPE_DIVIDEBYZERO != 1 || FPE_OVERFLOW != 2 || FPE_UNDERFLOW != 4 || FPE_INVALID != 8 {
		t.Fatal("NPY_FPE_* values changed")
	}
}

// Arithmetic with operands that Go cannot fold at compile time.
var (
	one, zero, big, tiny, inf = 1.0, 0.0, math.MaxFloat64, math.SmallestNonzeroFloat64, math.Inf(1)
	nan                       = math.NaN()
)

//go:noinline
func div(a, b float64) float64 { return a / b }

//go:noinline
func mul(a, b float64) float64 { return a * b }

//go:noinline
func add(a, b float64) float64 { return a + b }

//go:noinline
func sqrt(a float64) float64 { return math.Sqrt(a) }

func skipUnsupported(t *testing.T) {
	if !Supported {
		t.Skip("no floating-point exception flags on this platform")
	}
}

// The hardware raises the flags that C's operations raise, and a Clear returns
// them and leaves none.
func TestOperationsRaiseFlags(t *testing.T) {
	skipUnsupported(t)
	cases := []struct {
		name string
		op   func() float64
		want int
	}{
		{"1/0", func() float64 { return div(one, zero) }, FPE_DIVIDEBYZERO},
		{"0/0", func() float64 { return div(zero, zero) }, FPE_INVALID},
		{"max*2", func() float64 { return mul(big, 2) }, FPE_OVERFLOW},
		{"tiny/3", func() float64 { return div(tiny, 3) }, FPE_UNDERFLOW},
		{"inf-inf", func() float64 { return add(inf, -inf) }, FPE_INVALID},
		{"sqrt(-1)", func() float64 { return sqrt(-one) }, FPE_INVALID},
		{"1+1", func() float64 { return add(one, one) }, 0},
		{"1/3", func() float64 { return div(one, 3) }, 0}, // inexact is not a NumPy flag
		{"nan+1", func() float64 { return add(nan, one) }, 0},
		{"inf*0", func() float64 { return mul(inf, zero) }, FPE_INVALID},
	}
	for _, c := range cases {
		var b Barrier
		ClearFloatstatusBarrier(&b)
		c.op()
		if got := GetFloatstatusBarrier(&b); got != c.want {
			t.Errorf("%s: flags %d, want %d", c.name, got, c.want)
		}
	}
}

func TestSetClearGet(t *testing.T) {
	skipUnsupported(t)
	for _, c := range []struct {
		name string
		set  func()
		want int
	}{
		{"divbyzero", SetFloatstatusDivbyzero, FPE_DIVIDEBYZERO},
		{"overflow", SetFloatstatusOverflow, FPE_OVERFLOW},
		{"underflow", SetFloatstatusUnderflow, FPE_UNDERFLOW},
		{"invalid", SetFloatstatusInvalid, FPE_INVALID},
	} {
		var b Barrier
		ClearFloatstatusBarrier(&b)
		c.set()
		if got := GetFloatstatusBarrier(&b); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
		// Getting does not clear; clearing returns what was set and clears.
		runtime.LockOSThread()
		ClearFloatstatus()
		c.set()
		SetFloatstatusInvalid()
		if got := GetFloatstatus(); got != c.want|FPE_INVALID {
			t.Errorf("%s: Get %d, want %d", c.name, got, c.want|FPE_INVALID)
		}
		if got := GetFloatstatus(); got != c.want|FPE_INVALID {
			t.Errorf("%s: second Get %d, want %d", c.name, got, c.want|FPE_INVALID)
		}
		if got := ClearFloatstatus(); got != c.want|FPE_INVALID {
			t.Errorf("%s: Clear %d, want %d", c.name, got, c.want|FPE_INVALID)
		}
		if got := GetFloatstatus(); got != 0 {
			t.Errorf("%s: after Clear %d, want 0", c.name, got)
		}
		runtime.UnlockOSThread()
	}
}

// ClearFloatstatusFlags clears the flags of its argument and keeps the others.
func TestClearFloatstatusFlags(t *testing.T) {
	skipUnsupported(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	flags := []int{FPE_DIVIDEBYZERO, FPE_OVERFLOW, FPE_UNDERFLOW, FPE_INVALID}
	set := func(f int) {
		switch f {
		case FPE_DIVIDEBYZERO:
			SetFloatstatusDivbyzero()
		case FPE_OVERFLOW:
			SetFloatstatusOverflow()
		case FPE_UNDERFLOW:
			SetFloatstatusUnderflow()
		case FPE_INVALID:
			SetFloatstatusInvalid()
		}
	}
	// every pair: set both, clear one, the other stays; and every mask
	for _, a := range flags {
		for _, b := range flags {
			if a == b {
				continue
			}
			ClearFloatstatus()
			set(a)
			set(b)
			ClearFloatstatusFlags(a)
			if got := GetFloatstatus(); got != b {
				t.Errorf("set %d and %d, cleared %d: flags %d, want %d", a, b, a, got, b)
			}
		}
	}
	for mask := 0; mask < 16; mask++ {
		ClearFloatstatus()
		for _, f := range flags {
			set(f)
		}
		ClearFloatstatusFlags(mask)
		if got := GetFloatstatus(); got != 15&^mask {
			t.Errorf("cleared mask %d: flags %d, want %d", mask, got, 15&^mask)
		}
	}
	// clearing a flag that is not set, and the empty mask, change nothing
	ClearFloatstatus()
	SetFloatstatusOverflow()
	ClearFloatstatusFlags(FPE_UNDERFLOW)
	ClearFloatstatusFlags(0)
	if got := GetFloatstatus(); got != FPE_OVERFLOW {
		t.Errorf("flags %d, want %d", got, FPE_OVERFLOW)
	}
	ClearFloatstatus()
}

// All four set together, and the inexact flag is not reported.
func TestAllFlags(t *testing.T) {
	skipUnsupported(t)
	var b Barrier
	ClearFloatstatusBarrier(&b)
	SetFloatstatusDivbyzero()
	SetFloatstatusOverflow()
	SetFloatstatusUnderflow()
	SetFloatstatusInvalid()
	if got := GetFloatstatusBarrier(&b); got != 15 {
		t.Fatalf("flags %d, want 15", got)
	}
	ClearFloatstatusBarrier(&b)
	div(one, 3)
	if got := GetFloatstatusBarrier(&b); got != 0 {
		t.Fatalf("inexact reported: %d", got)
	}
}

// The barrier locks the thread once, and the bracket calls may repeat.
func TestBarrierLock(t *testing.T) {
	var b Barrier
	ClearFloatstatusBarrier(&b)
	ClearFloatstatusBarrier(&b) // not a second lock
	if !b.locked {
		t.Fatal("bracket not open")
	}
	GetFloatstatusBarrier(&b)
	if b.locked {
		t.Fatal("bracket still open after Get")
	}
	GetFloatstatusBarrier(&b) // closed: only reads
	b.Release()
	ClearFloatstatusBarrier(&b)
	b.Release() // the path that does not read
	b.Release()
	if b.locked {
		t.Fatal("bracket still open after Release")
	}
	(*Barrier)(nil).Release()
	ClearFloatstatusBarrier(nil)
	GetFloatstatusBarrier(nil)

}

// The flags of one goroutine's bracket are not those of another's.
func TestGoroutinesAreIndependent(t *testing.T) {
	skipUnsupported(t)
	done := make(chan int)
	var b Barrier
	ClearFloatstatusBarrier(&b)
	go func() {
		var c Barrier
		ClearFloatstatusBarrier(&c)
		SetFloatstatusInvalid()
		done <- GetFloatstatusBarrier(&c)
	}()
	if got := <-done; got != FPE_INVALID {
		t.Errorf("other goroutine: %d", got)
	}
	if got := GetFloatstatusBarrier(&b); got != 0 {
		t.Errorf("this goroutine saw %d", got)
	}
}
