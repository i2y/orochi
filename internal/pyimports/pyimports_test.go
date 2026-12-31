package pyimports

import "testing"

func TestImports(t *testing.T) {
	for _, c := range []struct {
		src, name string
		want      bool
	}{
		{"import a.b", "a.b", true},
		{"import a.b.c as d", "a.b", true},
		{"from a.b import c", "a.b", true},
		{"from a.b.c import d", "a.b", true},
		{"from a import x, b", "a.b", true},
		{"from a import *", "a", true},
		{"def f():\n  class C:\n    import a.b", "a.b", true},
		{"try:\n  import a\nexcept ImportError: pass", "a", true},
		{"import a", "a.b", false},
		{"from a import c", "a.b", false},
		{"import a.bc", "a.b", false},
		{"import x.a", "a", false},
		// Another module than the one with the full name.
		{"from . import a", "a", false},
		{"from .a import b", "a.b", false},
		{"if 0:\n  import a", "a", false},
		{"s = 'import a'  # import a", "a", false},
		// What does not compile here may do so elsewhere.
		{"import (", "a", true},
		{"import b\x00", "a", true},
	} {
		if got := Imports("m.py", []byte(c.src), c.name); got != c.want {
			t.Errorf("Imports(%q, %s) = %v, want %v", c.src, c.name, got, c.want)
		}
	}
}
