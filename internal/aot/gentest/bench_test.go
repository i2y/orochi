package gentest_test

import (
	"path/filepath"
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest/compiled"
)

// BenchmarkKernels measures the kernels interpreted and compiled, without
// the counters, the best of 5 runs each, and logs the times and results:
//
//	go test -run '^$' -bench Kernels -benchtime 1x -pgo=../../../cmd/orochi/default.pgo -v .
func BenchmarkKernels(b *testing.B) {
	compiledDir, interpretedDir := testDirs(b)
	compiled.SetCounting(false)
	defer compiled.SetCounting(true)
	for _, dir := range []string{interpretedDir, compiledDir} {
		out := runIn(dir, `
import time
import kernels

def best(label, f):
    times = []
    for _ in range(5):
        start = time.perf_counter()
        r = f()
        times.append(time.perf_counter() - start)
    print('%-26s %8.1f ms  %r' % (label, min(times) * 1e3, r))

best('fib(30)', lambda: aotmod.fib(30))
best('floop(10**7)', lambda: aotmod.floop(10**7))
best('eval_A_loop(1000)', lambda: kernels.eval_A_loop(1000))
best('mandelbrot(200, 200, 100)', lambda: kernels.mandelbrot(200, 200, 100))
`)
		b.Logf("%s:\n%s", filepath.Base(dir), out)
	}
}
