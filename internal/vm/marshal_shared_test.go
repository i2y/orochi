package vm

import (
	"runtime"
	"testing"
	"unsafe"
)

// TestCodeDataShared: the interpreters of a process that read the same data
// refer to one copy, which goes when none does.
func TestCodeDataShared(t *testing.T) {
	entries := func(p *byte) int {
		sharedCode.Lock()
		defer sharedCode.Unlock()
		n := 0
		for _, e := range sharedCode.data {
			if q := e.p.Value(); q != nil && (p == nil || p == q) {
				n++
			}
		}
		return n
	}
	runtime.GC()
	before := entries(nil)
	func() {
		var first *byte
		for range 2 {
			g := newGILTest(t)
			if err := g.run(g.ts, sharedCodeSource); err != "" {
				t.Fatal(err)
			}
			p := unsafe.StringData(asCode(g.get("mod")).coInstrs)
			if first == nil {
				first = p
			} else if p != first {
				t.Error("two interpreters have two copies of the same data")
			}
			if err := g.run(g.ts, "del mod, compare, codes, view; mod2 = marshal.loads(data)"); err != "" {
				t.Fatal(err)
			}
			if p := unsafe.StringData(asCode(g.get("mod2")).coInstrs); p != first {
				t.Error("marshal.loads of a bytes object has another copy of the same data")
			}
			if err := g.run(g.ts, "del mod2, data"); err != "" {
				t.Fatal(err)
			}
		}
		runtime.KeepAlive(first)
	}()
	for range 20 {
		runtime.GC()
		if entries(nil) <= before {
			return
		}
	}
	t.Errorf("%d data that nothing refers to are alive, %d before", entries(nil), before)
}
