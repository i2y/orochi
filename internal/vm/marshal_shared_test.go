package vm

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"
)

// TestCodeDataShared: the interpreters of a process that read the same data
// refer to one copy, which goes when none does.
func TestCodeDataShared(t *testing.T) {
	// Not the data of another test, whose interpreter may not be collected yet.
	source := strings.ReplaceAll(sharedCodeSource, "a constant that", "another constant that")
	data := func() weak.Pointer[byte] {
		var first *byte
		for range 2 {
			g := newGILTest(t)
			if err := g.run(g.ts, source); err != "" {
				t.Fatal(err)
			}
			p := unsafe.StringData(asCode(g.get("mod")).instrsData())
			if first == nil {
				first = p
			} else if p != first {
				t.Error("two interpreters have two copies of the same data")
			}
			if err := g.run(g.ts, "del mod, compare, codes, view; mod2 = marshal.loads(data)"); err != "" {
				t.Fatal(err)
			}
			if p := unsafe.StringData(asCode(g.get("mod2")).instrsData()); p != first {
				t.Error("marshal.loads of a bytes object has another copy of the same data")
			}
			if err := g.run(g.ts, "del mod2, data"); err != "" {
				t.Fatal(err)
			}
		}
		w := weak.Make(first)
		runtime.KeepAlive(first)
		return w
	}()
	for range 20 {
		runtime.GC()
		if data.Value() == nil {
			return
		}
	}
	t.Error("the data is alive when nothing refers to it")
}
