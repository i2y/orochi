package vm

import (
	"sync/atomic"
	"testing"
)

// TestOnceAfterPanic: a value that a panic has left half made is made anew by
// retryOnce, and by failOnce is given to nobody.
func TestOnceAfterPanic(t *testing.T) {
	try := func(do func(func()), f func()) (r any) {
		defer func() { r = recover() }()
		do(f)
		return nil
	}
	var retry retryOnce
	var fail failOnce
	calls := 0
	mistake := func() { calls++; panic("mistake") }
	good := func() { calls++ }
	for _, tt := range []struct {
		what  string
		do    func(func())
		f     func()
		r     any
		calls int
	}{
		{"retryOnce", retry.Do, mistake, "mistake", 1},
		{"retryOnce again", retry.Do, good, nil, 1},
		{"retryOnce done", retry.Do, mistake, nil, 0},
		{"failOnce", fail.Do, mistake, "mistake", 1},
		{"failOnce again", fail.Do, good, "mistake", 0},
	} {
		calls = 0
		if r := try(tt.do, tt.f); r != tt.r || calls != tt.calls {
			t.Errorf("%s: panic %v, %d calls; want %v, %d", tt.what, r, calls, tt.r, tt.calls)
		}
	}
}

// TestOnceOfThreads: all callers see the value, which one of them has made.
func TestOnceOfThreads(t *testing.T) {
	var once retryOnce
	var made atomic.Int32
	value := 0
	done := make(chan int)
	for range 8 {
		go func() {
			once.Do(func() { made.Add(1); value = 7 })
			done <- value
		}()
	}
	for range 8 {
		if v := <-done; v != 7 {
			t.Errorf("value %d", v)
		}
	}
	if n := made.Load(); n != 1 {
		t.Errorf("made %d times", n)
	}
}
