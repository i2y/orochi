package command

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// command runs the test binary as the command with testModules and args, and
// returns its standard output and error and its exit status.
func command(t *testing.T, env []string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	cmd := cpytest.Child(t, os.Args[0], args...)
	cmd.Env = append(append(os.Environ(), "OROCHI_TEST_MAIN=1"), env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

// TestExtensionModules checks what a program sees of the extension modules of
// Main: in its threads, in the interpreter of a subprocess, and for a module
// in a package whose Python files are on sys.path.
func TestExtensionModules(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "geo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "geo", "__init__.py"), []byte("from ._native import name\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, status := command(t, []string{"PYTHONPATH=" + dir}, "-c", `
import subprocess, sys, threading
import fastgeo, geo
assert fastgeo.area(6, 7) == 42
assert geo.name == 'native' and geo._native.__name__ == 'geo._native'
assert 'fastgeo' not in sys.builtin_module_names
assert fastgeo.__spec__.origin != 'built-in' and not hasattr(fastgeo, '__file__')
counters = []
th = threading.Thread(target=lambda: counters.append(fastgeo.Counter()))
th.start()
th.join()
assert [counters[0].add(), counters[0].add()] == [1, 2]
# An exception of a function that the module calls goes through it.
try:
    fastgeo.lookup({}, 'missing')
except KeyError as e:
    assert e.args == ('missing',)
else:
    raise AssertionError
print(subprocess.check_output([sys.executable, '-c', 'import fastgeo; print(fastgeo.area(2, 3))'], text=True), end='')
`)
	if status != 0 || stdout != "6\n" {
		t.Errorf("exit status %d, stdout %q, stderr:\n%s", status, stdout, stderr)
	}
}

// TestExtensionFiles uses a package whose Python files come with its module: by an
// import, from a folder that has one with the name of the package and Go code in it,
// by -m, and in the interpreter of a subprocess.
func TestExtensionFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "maps", "maps.go"), []byte("package maps\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const code = `
import importlib.metadata, subprocess, sys
import maps
assert maps.tiles(3) == 64 and importlib.metadata.version('maps') == '0.3.0'
print(maps.__file__.replace('\\', '/').rpartition('/orochi-maps/')[2], flush=True)
subprocess.run([sys.executable, '-I', '-m', 'maps', '2'], check=True)
`
	for range 2 { // with the bytecode in the cache too
		stdout, stderr, status := command(t, []string{"PYTHONPATH=" + dir, "HOME=" + dir, "XDG_CACHE_HOME=" + filepath.Join(dir, "cache")}, "-c", code)
		if want := "maps/__init__.py\ntiles 16\n"; status != 0 || stdout != want {
			t.Errorf("exit status %d, stdout %q, want %q, stderr:\n%s", status, stdout, want, stderr)
		}
	}
}

// TestExtensionInterpreters checks that an interpreter that the program makes
// cannot import the modules, as it cannot import a single-phase one.
func TestExtensionInterpreters(t *testing.T) {
	stdout, stderr, status := command(t, nil, "-c", `
from concurrent import interpreters
interp = interpreters.create()
try:
    interp.exec('import fastgeo')
except interpreters.ExecutionFailed as e:
    print(e.excinfo.type.__name__)
import fastgeo
print(fastgeo.area(1, 2))
`)
	if status != 0 || stdout != "ImportError\n2\n" {
		t.Errorf("exit status %d, stdout %q, stderr:\n%s", status, stdout, stderr)
	}
}

// TestExtensionInnerInterpreter checks that an interpreter that the Go code of
// a module opens has the modules of its Options alone.
func TestExtensionInnerInterpreter(t *testing.T) {
	stdout, stderr, status := command(t, nil, "-c", `
import fastgeo
print(fastgeo.inner("""
import sys
print(sys.version_info[:2])
try:
    import fastgeo
except ImportError as e:
    print(e)
"""), end='')
print(fastgeo.area(1, 2), fastgeo.inner('print(1)'), end='')
`)
	if want := "(3, 15)\nNo module named 'fastgeo'\n2 1\n"; status != 0 || stdout != want {
		t.Errorf("exit status %d, stdout %q, want %q, stderr:\n%s", status, stdout, want, stderr)
	}
}

// TestExtensionErrors checks a panic in a function of a module, which ends the
// process, and modules that Main does not take.
func TestExtensionErrors(t *testing.T) {
	_, stderr, status := command(t, nil, "-c", "import fastgeo\ntry:\n    fastgeo.crash()\nexcept BaseException:\n    pass")
	if status != 2 || !strings.Contains(stderr, "fastgeo crashed") {
		t.Errorf("a panic: exit status %d, stderr:\n%s", status, stderr)
	}
	stdout, stderr, status := command(t, []string{"OROCHI_TEST_MAIN=twice"}, "-c", "print('ran')")
	if status != 2 || stdout != "" || !strings.Contains(stderr, `"fastgeo" is registered twice`) {
		t.Errorf("two modules of one name: exit status %d, stdout %q, stderr:\n%s", status, stdout, stderr)
	}
}
