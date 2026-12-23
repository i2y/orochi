//go:build (darwin || linux) && !orochi_nocryptography

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPipCryptography checks that pip takes cryptography, which is a part of
// the executable, for an installed package that needs nothing else.
func TestPipCryptography(t *testing.T) {
	dir := t.TempDir()
	index, venv := filepath.Join(dir, "index"), filepath.Join(dir, "venv")
	if err := os.Mkdir(index, 0o755); err != nil {
		t.Fatal(err)
	}
	w := testWheel{name: "tokens", version: "1.0", tag: "py3-none-any", metadata: "Requires-Dist: cryptography>=3.4.0\n", files: []wheelFile{{name: "tokens.py", data: `
from cryptography.hazmat.primitives import hashes
h = hashes.Hash(hashes.SHA256())
h.update(b'abc')
print(h.finalize().hex()[:8])
`}}}
	if err := os.WriteFile(filepath.Join(index, w.filename()), w.bytes(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, ok := runPython(t, os.Args[0], nil, "-I", "-m", "venv", venv); !ok {
		t.Fatalf("venv: %s", out)
	}
	env := []string{"PIP_NO_INDEX=1", "PIP_FIND_LINKS=" + index, "PIP_NO_CACHE_DIR=1", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_CONFIG_FILE=" + os.DevNull, "HOME=" + dir}
	python := filepath.Join(venv, "bin", "python")
	for _, c := range []struct{ args, want string }{
		{"-m pip install tokens", "Successfully installed tokens-1.0"},
		{"-m pip show cryptography", "Required-by: tokens"},
		{"-m tokens", "ba7816bf"},
	} {
		if out, ok := runPython(t, python, env, strings.Fields(c.args)...); !ok || !strings.Contains(out, c.want) {
			t.Errorf("%s: ok=%v, output %q, want %q", c.args, ok, out, c.want)
		}
	}
}
