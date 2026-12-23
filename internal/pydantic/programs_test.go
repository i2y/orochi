package pydantic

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
// that only the first one compiles core_schema.py and the standard library.
var bytecodeCache string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "orochi-pydantic-")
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
func runPython(src string) (output string, err error) { return runPythonEnv(src, nil) }

// runPythonEnv is runPython with the environment environ; nil is that of the
// process.
func runPythonEnv(src string, environ []string) (output string, err error) {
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
	config.Environ = environ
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

// runPrograms runs the programs of testdata that match one of the patterns,
// such as "err_*", and compares the output of each with name.out, which the
// original pydantic_core 2.50.5 wrote on CPython. A program finds
// typing_extensions and the other modules of testdata on sys.path.
func runPrograms(t *testing.T, patterns ...string) {
	folder, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range patterns {
		programs, err := filepath.Glob(filepath.Join(folder, pattern+".py"))
		if err != nil {
			t.Fatal(err)
		}
		if len(programs) == 0 {
			t.Errorf("no program matches %s", pattern)
		}
		for _, program := range programs {
			name := strings.TrimSuffix(filepath.Base(program), ".py")
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				want, err := os.ReadFile(strings.TrimSuffix(program, ".py") + ".out")
				if err != nil {
					t.Fatal(err)
				}
				// The .out files of these programs are written without a module
				// pydantic (scripts/pydantic/oracle.py), whose version is in the links.
				hide := ""
				if strings.HasPrefix(name, "oracle_") {
					hide = "sys.modules['pydantic'] = None"
				}
				got, err := runPython(fmt.Sprintf(`import runpy, sys
sys.path[:0] = [%s, %s]
%s
sys.argv = [%s]
runpy.run_path(sys.argv[0], run_name='__main__')
`, strconv.Quote(folder), strconv.Quote(filepath.Join(folder, "site")), hide, strconv.Quote(program)))
				if err != nil {
					t.Errorf("%v", err)
				}
				compareLines(t, string(want), got)
			})
		}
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

func TestModule(t *testing.T) {
	runPrograms(t, "module", "schema_validator", "schema_gather")
}

func TestRecursionGuard(t *testing.T) {
	var s recursionState
	a, b := new(int), new(int)
	obj := func(i int) Value { return vm.PyLong_FromLong(int64(i)) }
	for i := range 40 {
		if e := s.enter(obj(i), a); e != recursionOK {
			t.Fatalf("enter %d: %d", i, e)
		}
		if e := s.enter(obj(i), a); e != recursionCyclic {
			t.Fatalf("enter %d again: %d", i, e)
		}
		if e := s.enter(obj(i), b); e != recursionOK {
			t.Fatalf("enter %d with another node: %d", i, e)
		}
		s.leave(obj(i), b)
	}
	for i := 39; i >= 0; i-- {
		s.leave(obj(i), a)
	}
	if s.depth != 0 || len(s.keys) != 0 || len(s.set) != 0 {
		t.Fatalf("after all leaves: depth %d, %d keys, %d in the set", s.depth, len(s.keys), len(s.set))
	}
	for i := range recursionGuardLimit {
		if e := s.enter(obj(i), a); e != recursionOK {
			t.Fatalf("enter %d: %d", i, e)
		}
	}
	if e := s.enter(obj(1000), a); e != recursionDepth || !s.atDepthLimit() {
		t.Fatalf("at the limit: %d", e)
	}
}
