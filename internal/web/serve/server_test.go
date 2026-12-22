package serve

import (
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
