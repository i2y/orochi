package vm

import (
	"runtime"
	"testing"
	"time"
)

// TestFinalizersFoundWhileObjectsAreMade: a collection finds the garbage with
// finalizers that was there when it started, also when the program makes many such
// objects while it marks.
func TestFinalizersFoundWhileObjectsAreMade(t *testing.T) {
	type node struct {
		next *node
		_    [7]uint64
	}
	g := newGILTest(t)
	var ballast *node // the collection takes a while
	for range 1 << 21 {
		ballast = &node{next: ballast}
	}
	if err := g.run(g.ts, `
found = 0
class Old:
    def __del__(self):
        global found
        found += 1
class New:
    def __del__(self): pass
def make(cls, n):
    for _ in range(n): cls()
`); err != "" {
		t.Fatal(err)
	}
	runtime.GC()
	runPendingFinalizers(g.ts)
	if err := g.run(g.ts, "found = 0\nmake(Old, 5000)"); err != "" {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		runtime.GC()
		close(done)
	}()
	for marking := true; marking; {
		if err := g.run(g.ts, "make(New, 2000)"); err != "" {
			t.Fatal(err)
		}
		select {
		case <-done:
			marking = false
		default:
		}
	}
	runtime.KeepAlive(ballast)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		err := g.run(g.ts, "if found <= 4900: raise ValueError(found)")
		if err == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}
