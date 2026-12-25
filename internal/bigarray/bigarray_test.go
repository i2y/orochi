package bigarray

import (
	"runtime"
	"testing"
)

func TestLive(t *testing.T) {
	runtime.GC()
	before := Live()
	Make[byte](minSize - 1)
	if got := Live(); got != before {
		t.Fatalf("Live() = %d after a small array, not %d", got, before)
	}
	a := Make[uint32](1 << 20)
	Make[byte](0)
	if got := Live(); got != before+4<<20 {
		t.Fatalf("Live() = %d, not %d", got, before+4<<20)
	}
	runtime.GC()
	if got := Live(); got != before+4<<20 {
		t.Fatalf("Live() = %d after a collection, not %d", got, before+4<<20)
	}
	runtime.KeepAlive(a)
	a = nil
	for range 300 {
		Make[byte](minSize)
	}
	runtime.GC()
	if got := Live(); got != before {
		t.Fatalf("Live() = %d after the arrays are gone, not %d", got, before)
	}
}

// TestTooLong: an array that there cannot be is not counted.
func TestTooLong(t *testing.T) {
	before := Live()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		Make[byte](1 << 62)
	}()
	if got := Live(); got != before {
		t.Fatalf("Live() = %d, not %d", got, before)
	}
}

func TestRefused(t *testing.T) {
	if Refused(1 << 40) {
		t.Fatal("refused without a limit")
	}
	SetLimit(func(size int) bool { return size > 100 })
	defer limit.Store(nil)
	if Refused(0) || Refused(100) || !Refused(101) {
		t.Fatal("the limit does not decide")
	}
}
