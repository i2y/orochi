package orochi

import (
	"context"
	"testing"
)

// TestMemoryLimitOfCalls checks that the builtins that call a builtin for each
// item stop soon after the memory passes its limit.
func TestMemoryLimitOfCalls(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for _, src := range []string{
		"list(map(bytes, [30_000] * 100_000))",
		"sorted([30_000] * 100_000, key=bytes)",
	} {
		t.Run(src, func(t *testing.T) {
			// On a busy machine the collector can be late: one run of three
			// that stays near the limit is enough.
			for try := 1; ; try++ {
				limit := setTestMemoryLimit(t, 128<<20)
				p := startPeakSampler()
				err := it.Exec(context.Background(), src)
				over := p.end() - limit
				checkMemoryError(t, err)
				t.Logf("%d MiB over the limit", over>>20)
				if over <= 128<<20 {
					break
				}
				if try == 3 {
					t.Fatalf("the memory passed the limit by %d MiB", over>>20)
				}
			}
		})
	}
}
