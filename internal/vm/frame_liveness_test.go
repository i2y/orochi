package vm

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestLivenessOfWideCode checks that the registers of a code object with very
// many registers and instructions all count as live, instead of taking
// gigabytes of bit sets, and that its frame ends as usual.
func TestLivenessOfWideCode(t *testing.T) {
	ts := newTestThreadState(t)
	src := "y = 1\nx = t'" + strings.Repeat("a{y}", 20000) + "'"
	code := Py_CompileStringExFlags(ts, []byte(src), "test", Py_file_input, nil, 0)
	if code.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	co := asCode(code)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	live := co.liveInRegisters()
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 100<<20 {
		t.Errorf("took %d MB", got>>20)
	}
	if len(live) != len(co.code) || !slices.Equal(live[0], live[len(live)-1]) || live[0][0] != ^uint64(0) {
		t.Errorf("not every register is live")
	}
	out, stderr, _ := runOrochi("import gc, weakref\nclass A: pass\ndef f():\n    global r\n    y = A(); r = weakref.ref(y)\n    x = t'" +
		strings.Repeat("a{y}", 20000) + "'\n    return len(x.interpolations)\nprint(f(), type(gc.collect()).__name__, r())")
	if out != "20000 int None\n" || stderr != "" {
		t.Errorf("got %q, %.2000q", out, stderr)
	}
}
