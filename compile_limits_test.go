package orochi

import (
	"context"
	"errors"
	"runtime/debug"
	"testing"
	"time"
)

// TestCompileOfLongSource checks that the parser of a long source stops with
// the context of the Run, and with MemoryError at the memory limit.
func TestCompileOfLongSource(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "import ast; a = 'x = 1\\n' * 500_000"); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{"compile(a, 's', 'exec')", "exec(a)", "ast.parse(a)", "eval('(' + a.replace('=', '+').replace('\\n', '+') + '1)')"} {
		t.Run(src, func(t *testing.T) {
			err, late := runUntilDeadline(it, src)
			checkInterrupted(t, err, context.DeadlineExceeded)
			if late > 20*time.Second {
				t.Errorf("the Run ended %v after its context", late)
			}
			debug.FreeOSMemory()
			goLimit := debug.SetMemoryLimit(-1)
			prev := SetMemoryLimit(mappedMemory() + 64<<20)
			err = it.Exec(context.Background(), src)
			SetMemoryLimit(prev)
			debug.SetMemoryLimit(goLimit)
			var exc *Exception
			if !errors.As(err, &exc) || exc.Type != "MemoryError" {
				t.Errorf("Exec returned %.300v, want a MemoryError", err)
			}
		})
	}
	// A syntax error past the first check is still one.
	err := it.Exec(context.Background(), "compile(a + '1 +', 's', 'exec')")
	var exc *Exception
	if !errors.As(err, &exc) || exc.Type != "SyntaxError" {
		t.Errorf("Exec returned %.300v, want a SyntaxError", err)
	}
}
