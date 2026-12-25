package serve

import (
	"context"
	"runtime/debug"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

// TestGC: the server has a GOGC of 200, if nobody has set one.
func TestGC(t *testing.T) {
	old := debug.SetGCPercent(100)
	defer vm.PyMem_SetGCPercent(old)
	for env, want := range map[string]int{"": 200, "300": 500} {
		t.Setenv("GOGC", env)
		vm.PyMem_SetGCPercent(500) // the command's
		setGC()
		if got := debug.SetGCPercent(100); got != want {
			t.Errorf("GOGC=%s: %d, want %d", env, got, want)
		}
	}
}

// TestCallPanic: a panic of the host's in the thread of run goes on there, and the pool, which
// waits for the end of the call, gets an error.
func TestCallPanic(t *testing.T) {
	s := newServer()
	interp, err := s.thisInterp()
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		ended <- interp.Main(context.Background(), func(*vm.ThreadState) error { panic("mine") })
	}()
	<-s.called
	func() {
		defer func() {
			if r := recover(); r != "mine" {
				t.Errorf("panic %v", r)
			}
		}()
		s.call.run(nil)
	}()
	if err := <-ended; err == nil {
		t.Error("the pool gets no error")
	}
}
