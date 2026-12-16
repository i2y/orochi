package stdlib

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// TestOverlay checks the overlay of FS on two small layers, since a
// development checkout has no bytecode zip to lay over the sources.
func TestOverlay(t *testing.T) {
	lower := fstest.MapFS{
		"LICENSE":             {Data: []byte("license")},
		"a.py":                {Data: []byte("a = 1\n")},
		"pkg/__init__.py":     {Data: []byte("")},
		"pkg/mod.py":          {Data: []byte("b = 2\n")},
		"pkg/sub/__init__.py": {Data: []byte("")},
		"both":                {Data: []byte("lower")},
	}
	upper := fstest.MapFS{
		"__pycache__/a.orochi-314.pyc":       {Data: []byte("pyc of a")},
		"pkg/__pycache__/mod.orochi-314.pyc": {Data: []byte("pyc of mod")},
		"both":                               {Data: []byte("upper")},
	}
	o := overlay{upper: upper, lower: lower}
	if err := fstest.TestFS(o, "LICENSE", "a.py", "pkg/__init__.py", "pkg/mod.py", "pkg/sub/__init__.py", "both",
		"__pycache__/a.orochi-314.pyc", "pkg/__pycache__/mod.orochi-314.pyc"); err != nil {
		t.Fatal(err)
	}
	if data, err := fs.ReadFile(o, "both"); err != nil || string(data) != "upper" {
		t.Errorf("both: %q, %v; want upper's file", data, err)
	}
	for dir, want := range map[string]string{
		".":   "LICENSE __pycache__ a.py both pkg",
		"pkg": "__init__.py __pycache__ mod.py sub",
	} {
		entries, err := fs.ReadDir(o, dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("ReadDir(%q) = %s, want %s", dir, got, want)
		}
	}
	if _, err := o.Open("missing.py"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open(missing.py): %v, want fs.ErrNotExist", err)
	}
	if _, err := o.Open("../a.py"); err == nil {
		t.Errorf("Open(../a.py) succeeded")
	}
}
