package vm

import (
	"runtime"
	"runtime/debug"
	"testing"
	"time"
	"weak"
)

// TestFinalizersFoundWhileObjectsAreMade: a collection finds the garbage with
// finalizers that was there when it started, also when the program makes many such
// objects while it marks.
//
// No other collection comes just before it. The tables are looked through once
// after each collection, and when the next one marks already by then, that keeps
// the garbage until the one after it.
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
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	runPendingFinalizers(g.ts)
	fs := &g.ts.interp.fin
	fs.passTables()
	last := fs.nextSeq
	if err := g.run(g.ts, "found = 0\nmake(Old, 5000)"); err != "" {
		t.Fatal(err)
	}
	var old []weak.Pointer[Object]
	for _, e := range fs.registry {
		if e.seq > last {
			old = append(old, e.wp)
		}
	}
	freed := 0 // by this collection: a later one finds the rest
	done := make(chan struct{})
	go func() {
		runtime.GC()
		for _, wp := range old {
			if wp.Value() == nil {
				freed++
			}
		}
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
	if freed <= 4900 {
		t.Errorf("the collection has found %d objects of %d", freed, len(old))
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if err := g.run(g.ts, "found"); err != "" { // a safe point
			t.Fatal(err)
		}
		found := PyLong_AsLong(g.ts, g.get("found"))
		if found > 4900 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the finalizers of %d objects of 5000 have run", found)
		}
	}
}
