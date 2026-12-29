package rpds

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// bytecodeCache is a directory that the interpreters of the tests share, so
// that only the first one compiles the standard library.
var bytecodeCache string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "orochi-rpds-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bytecodeCache = dir
	status := m.Run()
	os.RemoveAll(dir)
	os.Exit(status)
}

// runProgram runs the program name of testdata, with an argument, in a new
// interpreter and returns what it writes.
func runProgram(t *testing.T, name, arg string) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic: %v\n%s\n%s", r, debug.Stack(), out.String())
		}
	}()
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.UseHashSeed = 1 // PYTHONHASHSEED=0
	config.Stdin = strings.NewReader("")
	config.Stdout, config.Stderr = &out, &out
	config.WriteBytecode = 0
	config.EmbeddedStdlib = stdlib.FS
	config.EmbeddedStdlibCacheDir = bytecodeCache
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		t.Fatalf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	rc := vm.PyRun_SimpleStringFlags(ts, fmt.Appendf(nil, "import sys\nsys.argv = ['', %q]\n%s", arg, src), nil)
	if vm.Py_FinalizeEx(ts) < 0 || rc != 0 {
		t.Fatalf("the program raised\n%s", out.String())
	}
	return out.String()
}

// TestAnswers compares what the classes answer with what those of the original
// rpds-py 2026.12.2 do on CPython.
func TestAnswers(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "answers.out"))
	if err != nil {
		t.Fatal(err)
	}
	want, got := strings.Split(string(data), "\n"), strings.Split(runProgram(t, "answers.py", ""), "\n")
	if len(got) != len(want) {
		t.Errorf("%d lines, want %d", len(got), len(want))
	}
	bad := 0
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			if bad++; bad <= 20 {
				t.Errorf("line %d:\n got %s\nwant %s", i+1, got[i], want[i])
			}
		}
	}
}

// TestModel compares the collections with Python's own after random operations.
func TestModel(t *testing.T) {
	for _, seed := range []string{"1", "2", "3"} {
		t.Run(seed, func(t *testing.T) {
			t.Parallel()
			if got := runProgram(t, "model.py", seed); got != "ok\n" {
				t.Errorf("got %q", got)
			}
		})
	}
}
