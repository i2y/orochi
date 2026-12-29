//go:build (darwin || linux) && !orochi_nogreenlet && !orochi_norpds

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallAnyRpds checks lock files with rpds-py, which is a part of the
// executable, in several versions.
func TestInstallAnyRpds(t *testing.T) {
	testInstallAny(t, "rpds-py", "rpds", "2026.12.2", "0.27.1", "2027.1.0")
}

// TestPipRpds checks that pip takes rpds-py, whose module has another name, for
// an installed package.
func TestPipRpds(t *testing.T) {
	dir := t.TempDir()
	index, venv := filepath.Join(dir, "index"), filepath.Join(dir, "venv")
	if err := os.Mkdir(index, 0o755); err != nil {
		t.Fatal(err)
	}
	w := testWheel{name: "maps", version: "1.0", tag: "py3-none-any", metadata: "Requires-Dist: rpds-py>=0.25.0\n",
		files: []wheelFile{{name: "maps.py", data: "from rpds import HashTrieMap\nprint(HashTrieMap(a=1))\n"}}}
	if err := os.WriteFile(filepath.Join(index, w.filename()), w.bytes(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, ok := runPython(t, os.Args[0], nil, "-I", "-m", "venv", venv); !ok {
		t.Fatalf("venv: %s", out)
	}
	env := []string{"PIP_NO_INDEX=1", "PIP_FIND_LINKS=" + index, "PIP_NO_CACHE_DIR=1", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_CONFIG_FILE=" + os.DevNull, "HOME=" + dir}
	for _, c := range []struct{ args, want string }{
		{"-m pip install maps", "Successfully installed maps-1.0"},
		{"-m pip show rpds-py", "Required-by: maps"},
		{"-m maps", "HashTrieMap({'a': 1})"},
	} {
		if out, ok := runPython(t, filepath.Join(venv, "bin", "python"), env, strings.Fields(c.args)...); !ok || !strings.Contains(out, c.want) {
			t.Errorf("%s: ok=%v, output %q, want %q", c.args, ok, out, c.want)
		}
	}
}
