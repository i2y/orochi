package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// extensionsProgram uses the packages whose extension modules are Go.
const extensionsProgram = `
import importlib, sys
import asyncpg, greenlet, pydantic_core, rpds
from cryptography.hazmat.primitives import hashes
print(greenlet.greenlet(lambda x: x + 1).switch(1), hashes.Hash(hashes.SHA256()).finalize().hex()[:8],
      asyncpg.Range(1, 2), pydantic_core.to_json([1]), rpds.List([1]))
print([n for n in sys.builtin_module_names if '.' in n])
for name in ('pydantic_core._pydantic_core', 'asyncpg.pgproto.pgproto', 'asyncpg.protocol.record',
             'asyncpg.protocol._protocol', 'greenlet._greenlet', 'cryptography.hazmat.bindings._rust', 'rpds.rpds'):
    module = sys.modules[name]
    print(module, importlib.reload(module) is module)
`

// TestExtensionModules checks that a binary finds the extension modules of the
// packages that are Go.
func TestExtensionModules(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	root := tempDir(t)
	src := filepath.Join(root, "src")
	writeTree(t, src, map[string]string{"main.py": extensionsProgram})
	app := filepath.Join(root, "app")
	site := filepath.Join(repoRoot(t), "internal", "pydantic", "testdata", "site")
	var stderr bytes.Buffer
	if status := run([]string{"-o", app, "-path", site, "-orochi", repoRoot(t), filepath.Join(src, "main.py")}, io.Discard, &stderr, buildEnv()); status != 0 {
		t.Fatalf("orochi-compile -o: exit status %d\n%s", status, stderr.String())
	}
	cmd := cpytest.Child(t, app)
	cmd.Dir, cmd.Env = root, childEnv()
	out, err := cmd.CombinedOutput()
	var want strings.Builder
	want.WriteString("2 e3b0c442 <Range [1, 2)> b'[1]' List([1])\n[]\n")
	for _, name := range []string{"pydantic_core._pydantic_core", "asyncpg.pgproto.pgproto", "asyncpg.protocol.record",
		"asyncpg.protocol._protocol", "greenlet._greenlet", "cryptography.hazmat.bindings._rust", "rpds.rpds"} {
		want.WriteString("<module '" + name + "' (embedded)> True\n")
	}
	if err != nil || string(out) != want.String() {
		t.Errorf("%v, got\n%swant\n%s", err, out, want.String())
	}
}
