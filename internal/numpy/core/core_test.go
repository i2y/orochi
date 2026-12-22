package core_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	_ "github.com/i2y/orochi/internal/numpy/core"
	"github.com/i2y/orochi/internal/vm"
)

// TestMain makes the layout of an installed Python whose standard library
// is stdlib/lib, the sources of the library that orochi embeds, as the
// vm's tests do, so that the isolated interpreters of the tests find it.
func TestMain(m *testing.M) {
	root := ""
	if lib, err := filepath.Abs("../../../stdlib/lib"); err == nil {
		if r, err := os.MkdirTemp("", "orochi-pythonhome-"); err == nil {
			if makeTestPythonhome(r, lib) == nil {
				root = r
				vm.PREFIX = r
				vm.EXEC_PREFIX = r
			} else {
				os.RemoveAll(r)
			}
		}
	}
	status := m.Run()
	if root != "" {
		os.RemoveAll(root)
	}
	os.Exit(status)
}

// makeTestPythonhome makes root/lib/python3.15 with a symlink to each
// entry of lib and a real lib-dynload directory.
func makeTestPythonhome(root, lib string) error {
	stdlib := filepath.Join(root, "lib", "python3.15")
	if err := os.MkdirAll(filepath.Join(stdlib, "lib-dynload"), 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(lib)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "lib-dynload" {
			continue
		}
		if err := os.Symlink(filepath.Join(lib, entry.Name()), filepath.Join(stdlib, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// numpySrc returns the directory of NumPy's sources (the sdist that
// tools/fetch-numpy.sh unpacks), or skips the test.
func numpySrc(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../third_party/numpy-src")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "numpy", "_core", "_exceptions.py")); err != nil {
		t.Skipf("NumPy's sources are not in %s (run tools/fetch-numpy.sh): %v", dir, err)
	}
	return dir
}

// prelude makes the packages numpy and numpy._core stubs whose __path__
// is NumPy's sources, so that the Python modules the extension imports
// (numpy.exceptions, numpy._core._exceptions, ...) load without running
// numpy/__init__.py, and binds mu to the extension.
func prelude(src string) string {
	return fmt.Sprintf(`import sys, types
_np = types.ModuleType('numpy'); _np.__path__ = [%[1]s + '/numpy']; sys.modules['numpy'] = _np
_core = types.ModuleType('numpy._core'); _core.__path__ = [%[1]s + '/numpy/_core']
sys.modules['numpy._core'] = _core; _np._core = _core
import numpy._core._multiarray_umath as mu
del sys, types, _np, _core
`, strconv.Quote(src))
}

// runProgram runs src in a new isolated interpreter and returns its output.
func runProgram(src string) (output string, err error) {
	var out bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
		output = out.String()
	}()
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.UseHashSeed = 1 // PYTHONHASHSEED=0, which an isolated configuration ignores
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = &out
	config.WriteBytecode = 0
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

// runScript runs testdata/<name>.py and compares its output with
// testdata/<name>.expected, which tools/gen_expected.py writes from NumPy.
func runScript(t *testing.T, name string) {
	src := numpySrc(t)
	body, err := os.ReadFile(filepath.Join("testdata", name+".py"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", name+".expected"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := runProgram(prelude(src) + string(body))
	if err != nil {
		t.Fatalf("%v\noutput:\n%s", err, got)
	}
	gotLines := strings.Split(got, "\n")
	wantLines := strings.Split(string(want), "\n")
	bad, skipped := 0, 0
	for i := 0; i < len(gotLines) || i < len(wantLines); i++ {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w && cpuDefined(g) && cpuDefined(w) && runtime.GOARCH != "arm64" {
			skipped++
			continue
		}
		if g != w {
			t.Errorf("line %d:\n got: %s\nwant: %s", i+1, g, w)
			if bad++; bad > 20 {
				t.Fatal("too many differences")
			}
		}
	}
	if skipped > 0 {
		t.Logf("lines of [cpu] cases that differ from NumPy's on arm64, as the CPUs' conversions do: %d", skipped)
	}
}

// cpuDefined reports whether line is the output of a case whose label starts with
// "[cpu]": one that converts NaN, an infinity or an out-of-range float to an integer.
// C leaves those conversions undefined, and NumPy gives what the CPU's instruction
// gives: arm64's saturates (NaN gives 0), amd64's gives the smallest int64. The
// expected outputs come from NumPy on arm64, so the lines are compared there only.
func cpuDefined(line string) bool { return strings.HasPrefix(line, "[cpu] ") }

func TestCoreBasic(t *testing.T) { runScript(t, "core_basic") }

func TestUfuncBasic(t *testing.T) { runScript(t, "ufunc_basic") }

func TestUfuncReduce(t *testing.T) { runScript(t, "ufunc_reduce") }

// TestBenchUfunc runs tools/bench_ufunc.py under orochi when
// NPCORE_BENCH_OUT names the file to write its output to (see
// tools/bench_ufunc.sh); it is skipped otherwise.
func TestBenchUfunc(t *testing.T) {
	outPath := os.Getenv("NPCORE_BENCH_OUT")
	if outPath == "" {
		t.Skip("NPCORE_BENCH_OUT is not set")
	}
	src := numpySrc(t)
	tools, err := filepath.Abs("../tools")
	if err != nil {
		t.Fatal(err)
	}
	prog := prelude(src) + fmt.Sprintf(`import sys
sys.path.insert(0, %s)
import bench_ufunc
with open(%s, 'w') as f:
    f.write('\n'.join(bench_ufunc.bench(mu)) + '\n')
`, strconv.Quote(tools), strconv.Quote(outPath))
	if out, err := runProgram(prog); err != nil {
		t.Fatalf("%v\noutput:\n%s", err, out)
	}
}

func TestUfuncBuffered(t *testing.T)   { runScript(t, "ufunc_buffered") }
func TestUfuncAccumulate(t *testing.T) { runScript(t, "ufunc_accumulate") }
func TestUfuncReduceat(t *testing.T)   { runScript(t, "ufunc_reduceat") }
func TestUfuncCast(t *testing.T)       { runScript(t, "ufunc_cast") }
func TestUfuncMore(t *testing.T)       { runScript(t, "ufunc_more") }
func TestNumberSlots(t *testing.T)     { runScript(t, "number_slots") }
func TestUfuncWhere(t *testing.T)      { runScript(t, "ufunc_where") }
func TestUfuncSignature(t *testing.T)  { runScript(t, "ufunc_signature") }
func TestUfuncWrap(t *testing.T)       { runScript(t, "ufunc_wrap") }
func TestArrayAttr(t *testing.T)       { runScript(t, "array_attr") }
func TestUfuncOverride(t *testing.T)   { runScript(t, "ufunc_override") }
func TestUfuncOuter(t *testing.T)      { runScript(t, "ufunc_outer") }
func TestArrayContains(t *testing.T)   { runScript(t, "array_contains") }
func TestGoal(t *testing.T)            { runScript(t, "goal") }
func TestArrayMethods(t *testing.T)    { runScript(t, "array_methods") }
func TestModuleFuncs(t *testing.T)     { runScript(t, "module_funcs") }
func TestArrayFlags(t *testing.T)      { runScript(t, "array_flags") }
func TestCastFuncs(t *testing.T)       { runScript(t, "cast_funcs") }
func TestArraySubclass(t *testing.T)   { runScript(t, "array_subclass") }
func TestUfuncResolve(t *testing.T)    { runScript(t, "ufunc_resolve") }
