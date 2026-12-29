package cryptography

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// bytecodeCache is a directory that the interpreters of the tests share, so
// that only the first one compiles the package and the standard library.
var bytecodeCache string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "orochi-cryptography-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bytecodeCache = dir
	status := m.Run()
	os.RemoveAll(dir)
	os.Exit(status)
}

// runPython runs src as __main__ in a new interpreter and returns what it
// writes, with an error when it raises.
func runPython(src string) (output string, err error) {
	var out bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
		output = out.String()
	}()
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.UseHashSeed = 1 // PYTHONHASHSEED=0
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = &out
	config.WriteBytecode = 0
	config.EmbeddedStdlib = stdlib.FS
	config.EmbeddedStdlibCacheDir = bytecodeCache
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		return "", fmt.Errorf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	rc := vm.PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if vm.Py_FinalizeEx(ts) < 0 {
		return "", fmt.Errorf("finalization failed")
	}
	if rc != 0 {
		return "", fmt.Errorf("the program raised")
	}
	return "", nil
}

// runProgram runs the program name of testdata, with arguments, and returns
// what it writes.
func runProgram(t *testing.T, name string, args ...string) string {
	t.Helper()
	folder, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	argv := strconv.Quote(filepath.Join(folder, name+".py"))
	for _, arg := range args {
		argv += ", " + strconv.Quote(filepath.Join(folder, arg))
	}
	got, err := runPython(fmt.Sprintf(`import runpy, sys
sys.path.insert(0, %s)
sys.argv = [%s]
runpy.run_path(sys.argv[0], run_name='__main__')
`, strconv.Quote(folder), argv))
	if err != nil {
		t.Fatalf("%v\n%s", err, got[:min(len(got), 3000)])
	}
	return got
}

// TestPrograms compares the output of the programs with that of the original
// cryptography 46.0.3 on CPython (scripts/cryptography/oracle.py).
func TestPrograms(t *testing.T) {
	for _, name := range []string{"module", "hash_functions", "rsa_keys", "rsa_operations", "aead_kdf"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, err := os.ReadFile(filepath.Join("testdata", name+".out"))
			if err != nil {
				t.Fatal(err)
			}
			compareLines(t, string(want), runProgram(t, name))
		})
	}
}

// TestVectors reads signatures, ciphertexts and encrypted keys that the
// original made.
func TestVectors(t *testing.T) {
	if got := runProgram(t, "vectors_read", "vectors.json"); !strings.HasPrefix(got, "{'pss': ") {
		t.Errorf("got %q", got)
	}
}

func TestUnsupported(t *testing.T) {
	if got := runProgram(t, "unsupported"); got != "ok\n" {
		t.Errorf("got %q", got)
	}
}

// compareLines reports the first lines in which got is not want.
func compareLines(t *testing.T, want, got string) {
	t.Helper()
	if got == want {
		return
	}
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	line := func(lines []string, i int) string {
		if i < len(lines) {
			return strconv.Quote(lines[i])
		}
		return "(no line)"
	}
	const most = 20
	bad := 0
	for i := 0; i < len(w) || i < len(g); i++ {
		if line(w, i) != line(g, i) {
			if bad++; bad <= most {
				t.Errorf("line %d:\n got %s\nwant %s", i+1, line(g, i), line(w, i))
			}
		}
	}
	if bad > most {
		t.Errorf("%d lines differ", bad)
	}
}

// TestInstalled imports the package from a directory of sys.path: its Python
// files are used, with the module of this package, unless the version is
// another one.
func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("python")); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`
import sys
sys.path.insert(0, %s)
import cryptography
print(cryptography.__file__.startswith(sys.path[0]), cryptography.__version__)
try:
    from cryptography.hazmat.backends import default_backend
    from cryptography.hazmat.primitives import hashes
    print(default_backend().hash_supported(hashes.SHA256()))
except ImportError as e:
    print('ImportError', '46.0.3' in str(e), '1.0' in str(e))
`, strconv.Quote(dir))
	if got, err := runPython(src); err != nil || got != "True 46.0.3\nTrue\n" {
		t.Errorf("%v, got %s", err, got)
	}
	about := filepath.Join(dir, "cryptography", "__about__.py")
	data, err := os.ReadFile(about)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(about, bytes.ReplaceAll(data, []byte("46.0.3"), []byte("1.0")), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := runPython(src); err != nil || got != "True 1.0\nImportError True True\n" {
		t.Errorf("%v, got %s", err, got)
	}
}
