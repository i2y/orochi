package compiler

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/parser"
)

func parseAndCompile(t testing.TB, src string, mode string) (co *bytecode.Code, ms runtime.MemStats, elapsed time.Duration) {
	t.Helper()
	pm := parser.Py_file_input
	if mode == "eval" {
		pm = parser.Py_eval_input
	}
	mod, exc := parser.ParseString([]byte(src), "<test>", pm, nil, nil)
	if exc != nil {
		t.Fatalf("%s: %s", exc.Type, exc.Msg)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	co, exc = Compile(mod, "<test>", mode, nil, 0, []byte(src), nil)
	elapsed = time.Since(start)
	runtime.ReadMemStats(&after)
	if exc != nil {
		t.Fatalf("%s: %s", exc.Type, exc.Msg)
	}
	ms.TotalAlloc = after.TotalAlloc - before.TotalAlloc
	return co, ms, elapsed
}

// Compiling must take time and memory in proportion to the code, as CPython's
// does. Before, every jump split all the code into blocks again, so a chain of
// comparisons or of and, or a module of if statements, took minutes and
// gigabytes at the lengths below, and test_compile's test_stack_overflow (200000
// statements) did not end. A comparison chain keeps two operands at a time, as
// C's stack does; a module of statements takes no more registers than
// CompactRegisters can pack, however many statements it has.
func TestLongChainsCompileInLinearTime(t *testing.T) {
	for _, tc := range []struct {
		name, src, mode string
		maxMB           uint64
		maxRegs         int
	}{
		{"comparison chain", "0" + strings.Repeat(" < 0", 100000), "eval", 600, 8},
		{"comparison chain of calls", "f(0)" + strings.Repeat(" < f(0)", 100000), "eval", 1500, bytecode.MaxCompactRegisters + 64},
		{"and chain", "x" + strings.Repeat(" and x", 100000), "eval", 600, 8},
		{"if statements", strings.Repeat("if a: b\n", 200000), "exec", 1500, bytecode.MaxCompactRegisters + 64},
		{"if statements with comparison chains", strings.Repeat("if a < b < c: b\n", 50000), "exec", 1000, bytecode.MaxCompactRegisters + 64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			co, ms, elapsed := parseAndCompile(t, tc.src, tc.mode)
			if co.NRegs > tc.maxRegs {
				t.Errorf("co_stacksize is %d, want at most %d", co.NRegs, tc.maxRegs)
			}
			if got := ms.TotalAlloc >> 20; got > tc.maxMB {
				t.Errorf("compiling allocated %d MB, want under %d MB", got, tc.maxMB)
			}
			if elapsed > 20*time.Second {
				t.Errorf("compiling took %v, want a few seconds", elapsed)
			}
			t.Logf("%v, %d MB allocated, NRegs %d", elapsed, ms.TotalAlloc>>20, co.NRegs)
		})
	}
}
