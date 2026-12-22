package vm

import (
	"runtime"
	"testing"
)

// internedSize is the number of the interned strings of interp that are not
// static.
func internedSize(interp *Interpreter) int {
	n := len(interp.interned)
	for key, p := range interp.internedOld {
		if _, young := interp.interned[key]; !young && p.Value() != nil {
			n++
		}
	}
	return n
}

// TestInternedStringsAreFreed: the table of the interned strings lets go those that
// nothing else refers to.
func TestInternedStringsAreFreed(t *testing.T) {
	g := newGILTest(t)
	before := internedSize(g.ts.interp)
	if err := g.run(g.ts, `
import sys
kept = [sys.intern(f"kept-{i}") for i in range(100)]
def add(start):
    for i in range(start, start + 20_000):
        sys.intern(f"dropped-{i}")
def same():
    for i, s in enumerate(kept):
        assert sys.intern(f"kept-{i}") is s, s
        assert sys._is_interned(s), s
`); err != "" {
		t.Fatal(err)
	}
	for _, start := range []string{"0", "20000", "40000", "60000", "80000"} {
		if err := g.run(g.ts, "add("+start+")\nsame()"); err != "" {
			t.Fatal(err)
		}
		runtime.GC()
	}
	if n := internedSize(g.ts.interp) - before; n < 0 || n >= 50_000 {
		t.Errorf("%d strings are left", n)
	}
}

func TestInternedStringsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys
class C: pass
c = C()
names = [f"name_{i}" for i in range(30_000)]
for i, name in enumerate(names):
    setattr(c, name, i)
for i in range(0, 30_000, 777):
    assert sys.intern("name_" + str(i)) is sys.intern("name_" + str(i))
gc.collect()
print(all(sys.intern(k) is k for k in vars(c)))
print(sum(getattr(c, "name_" + str(i)) for i in range(30_000)))
print(c.name_29999, len(vars(c)))
`)
}
