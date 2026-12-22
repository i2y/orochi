package vm_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestAOTFastInterpreters runs the compiled functions in several interpreters
// at the same time, which share the Go code and what is registered of it, and
// nothing else: each changes globals, defaults and modules of its own at other
// times than the others, and in two threads.
func TestAOTFastInterpreters(t *testing.T) {
	registerFast(t)
	fastReset()
	compiled, interpreted := fastDirs(t)
	const prog = fastShow + `
import math, threading
n = NUMBER
out = []
def work(k):
    r = []
    for i in range(12):
        r.append([show(f, *a) for f, a in (
            (fib, (9,)), (even, (30,)), (total, (40,)), (norm, (3.0, 4.0)), (bump2, (i,)), (far, (i,)),
            (chain, ([0] * 21, 20, i % 3)), (guarded, (12, 5, i % 2)))])
    out.append((k, r))
def change(i):
    if i == n:
        aotfast.STEP = n + 4
    if i == n + 1:
        aotfast.bump.__defaults__ = (n * 10,)
        aotfast2.FACTOR = -n
    if i == n + 2:
        math.sqrt = lambda x: x
    if i == n + 3:
        aotfast.step = lambda i: -i
        aotfast.RATE = 'x'
for i in range(n + 6):
    work(i)
    change(i)
threads = [threading.Thread(target=work, args=(100 + k,)) for k in range(2)]
for t in threads: t.start()
for t in threads: t.join()
out.sort(key=lambda o: o[0])
print(out)
`
	program := func(i int) string { return strings.ReplaceAll(prog, "NUMBER", strconv.Itoa(i)) }
	const interpreters = 4
	var want [interpreters]string
	for i := range want {
		if want[i] = fastRun(interpreted, program(i)); !strings.Contains(want[i], "-- exit status 0\n") {
			t.Fatal(want[i])
		}
	}
	var wg sync.WaitGroup
	for i := range want {
		wg.Go(func() {
			for range 3 {
				if got := fastRun(compiled, program(i)); got != want[i] {
					t.Errorf("interpreter %d:\n%s", i, aotDiff(got, want[i]))
				}
			}
		})
	}
	wg.Wait()
	fastRan(t, fastFib, fastEven, fastTotal, fastNorm, fastBump2, fastFar, fastChain, fastGuarded)
}
