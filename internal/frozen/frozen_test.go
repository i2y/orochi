package frozen

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSourcesMatchCPython checks that the copies are CPython 3.15.3's files,
// when the CPython source is fetched.
func TestSourcesMatchCPython(t *testing.T) {
	src := filepath.Join("..", "..", "third_party", "cpython-src")
	if _, err := os.Stat(filepath.Join(src, "Lib")); err != nil {
		t.Skip("third_party/cpython-src is not fetched")
	}
	for path, from := range map[string]string{
		"importlib/_bootstrap.py":          "Lib/importlib/_bootstrap.py",
		"importlib/_bootstrap_external.py": "Lib/importlib/_bootstrap_external.py",
		"zipimport.py":                     "Lib/zipimport.py",
		"os.py":                            "Lib/os.py",
		"__phello__/ham/eggs.py":           "Lib/__phello__/ham/eggs.py",
		"frozen_only.py":                   "Tools/freeze/flag.py",
		"getpath.py":                       "Modules/getpath.py",
	} {
		got, ok := Source(path)
		if !ok {
			t.Errorf("no source for %s", path)
			continue
		}
		want, err := os.ReadFile(filepath.Join(src, from))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("%s differs from CPython's %s: run tools/gen-frozen.sh", path, from)
		}
	}
	if _, ok := Source("missing.py"); ok {
		t.Error("Source found a file that does not exist")
	}
}
