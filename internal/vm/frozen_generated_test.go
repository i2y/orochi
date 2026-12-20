package vm

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/frozen"
)

// newGeneratorThreadState starts an interpreter configured as the code
// generators of tools/ configure theirs (hash seed 0, no bytecode writing),
// so that what it compiles is what they marshal.
func newGeneratorThreadState(t *testing.T) *ThreadState {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &stdout
	config.Stderr = &stderr
	config.WriteBytecode = 0
	config.UseHashSeed = 1
	config.HashSeed = 0
	config.ModuleSearchPathsSet = 1
	// The tree of third_party/cpython-src is the one being ported to, which
	// the runtime does not yet start with; boot with the embedded library.
	config.ModuleSearchPaths = []string{filepath.Join("..", "..", "stdlib", "lib")}
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\nstderr:\n%s", status.Func, status.ErrMsg, stderr.String())
	}
	t.Cleanup(func() { Py_FinalizeEx(ts) })
	return ts
}

// TestFrozenCodeGenerated checks that internal/frozen/frozen_code.go is
// what the current compiler produces for every frozen source. Regenerate it
// with: go generate ./internal/frozen
func TestFrozenCodeGenerated(t *testing.T) {
	ts := newGeneratorThreadState(t)

	if want := bytecode.FormatFingerprint(uint32(PYC_MAGIC_NUMBER)); frozen.CodeFingerprint != want {
		t.Errorf("generated frozen code fingerprint is %s, want %s; run: go generate ./internal/frozen", frozen.CodeFingerprint, want)
	}

	seen := make(map[string]bool)
	for _, spec := range FrozenModuleSpecsForGeneration() {
		if seen[spec.FrozenID] {
			continue
		}
		seen[spec.FrozenID] = true
		source, ok := frozen.Source(spec.Source)
		if !ok {
			t.Errorf("missing frozen source %s", spec.Source)
			continue
		}
		filename := PyUnicode_FromString("<frozen " + spec.FrozenID + ">")
		co := Py_CompileStringObject(ts, source, filename, Py_file_input, nil, 0)
		if co.IsNULL() {
			t.Errorf("compiling %s failed", spec.Source)
			continue
		}
		data := PyMarshal_WriteObjectToString(ts, co, Py_MARSHAL_VERSION)
		if data.IsNULL() {
			t.Errorf("marshaling %s failed", spec.Source)
			continue
		}
		got, ok := frozen.MarshaledCode(spec.FrozenID)
		if !ok {
			t.Errorf("missing generated frozen code for %s; run: go generate ./internal/frozen", spec.FrozenID)
			continue
		}
		if got != PyBytes_AS_STRING(data) {
			t.Errorf("generated frozen code for %s does not match the compiler; run: go generate ./internal/frozen", spec.FrozenID)
		}
	}
}

// TestFrozenCodeFingerprintMismatchFallsBack checks that generated code
// whose bytecode-format fingerprint does not match the executable is not
// trusted: the frozen modules are compiled from their embedded sources and
// start-up still succeeds.
func TestFrozenCodeFingerprintMismatchFallsBack(t *testing.T) {
	old := embeddedFrozenCodeFingerprint
	embeddedFrozenCodeFingerprint = "test fingerprint mismatch"
	defer func() { embeddedFrozenCodeFingerprint = old }()

	before := frozenSourceCompilations.Load()
	_ = newInitializedThreadState(t)
	if frozenSourceCompilations.Load() == before {
		t.Fatal("a fingerprint mismatch did not compile any frozen source")
	}
}

// TestEmbeddedStdlibBootstrapGenerated checks that
// embedded_stdlib_code.go is what the current compiler produces for
// embedded_stdlib.py, the importer of the embedded standard library.
// Regenerate it with: go generate ./internal/frozen
func TestEmbeddedStdlibBootstrapGenerated(t *testing.T) {
	ts := newGeneratorThreadState(t)
	if want := bytecode.FormatFingerprint(uint32(PYC_MAGIC_NUMBER)); embeddedStdlibBootstrapFingerprint != want {
		t.Errorf("generated bootstrap fingerprint is %s, want %s; run: go generate ./internal/frozen", embeddedStdlibBootstrapFingerprint, want)
	}
	co := Py_CompileStringObject(ts, []byte(embeddedStdlibPythonSource), PyUnicode_FromString("<embedded stdlib>"), Py_file_input, nil, 0)
	if co.IsNULL() {
		t.Fatal("compiling embedded_stdlib.py failed")
	}
	data := PyMarshal_WriteObjectToString(ts, co, Py_MARSHAL_VERSION)
	if data.IsNULL() {
		t.Fatal("marshaling embedded_stdlib.py failed")
	}
	if embeddedStdlibBootstrapMarshaled != PyBytes_AS_STRING(data) {
		t.Error("embedded_stdlib_code.go does not match embedded_stdlib.py and the compiler; run: go generate ./internal/frozen")
	}
}
