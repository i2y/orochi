package serve

import (
	"runtime/debug"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

// TestGC: several interpreters get a GOGC of 200, if nobody has set one.
func TestGC(t *testing.T) {
	old := debug.SetGCPercent(100)
	defer vm.PyMem_SetGCPercent(old)
	for _, test := range []struct {
		interpreters int
		env          string
		want         int
	}{{1, "", 500}, {2, "", 200}, {2, "300", 500}} {
		t.Setenv("GOGC", test.env)
		vm.PyMem_SetGCPercent(500)
		s := newServer()
		s.opt.Interpreters = test.interpreters
		s.setGC()
		if got := debug.SetGCPercent(100); got != test.want {
			t.Errorf("%d interpreters, GOGC=%s: %d, want %d", test.interpreters, test.env, got, test.want)
		}
	}
}
