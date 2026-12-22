package vm

import (
	"runtime"
	"testing"
	"weak"
)

// TestSubclassesOfFreedTypes: a type does not keep an entry for each subclass
// that it had.
func TestSubclassesOfFreedTypes(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, "class Base: pass\nkept = [type('K', (Base,), {}) for _ in range(5)]"); err != "" {
		t.Fatal(err)
	}
	for range 10 {
		if err := g.run(g.ts, "for _ in range(1000): type('T', (Base,), {})"); err != "" {
			t.Fatal(err)
		}
		runtime.GC()
	}
	if n := len(asType(g.get("Base")).tpSubclasses); n > 5000 {
		t.Errorf("%d entries", n)
	}
	if err := g.run(g.ts, "assert Base.__subclasses__()[:5] == kept"); err != "" {
		t.Error(err)
	}
}

// TestAppendSubclassKeepsTheOldList: a loop over the subclasses that adds one
// sees the list as it was.
func TestAppendSubclassKeepsTheOldList(t *testing.T) {
	refs := make([]weak.Pointer[TypeObject], 16)
	for i := range refs {
		if i%2 == 0 {
			refs[i] = weak.Make(&PyUnicode_Type)
		}
	}
	before := [16]weak.Pointer[TypeObject](refs)
	got := appendSubclass(refs, &PyLong_Type)
	if [16]weak.Pointer[TypeObject](refs) != before {
		t.Error("the old list has changed")
	}
	if len(got) != 9 || got[8].Value() != &PyLong_Type {
		t.Errorf("%d subclasses", len(got))
	}
}
