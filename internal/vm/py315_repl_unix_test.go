//go:build darwin || linux

package vm

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// py315OpenPTY opens a pseudo-terminal pair for the startup tests of the
// terminal REPL. It is os.openpty() as the Python os module exposes it.
func py315OpenPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	masterFd, slaveFd, errno := posixOpenpty()
	if errno != 0 {
		t.Skipf("no pseudo-terminal: errno %d", errno)
	}
	master = os.NewFile(uintptr(masterFd), "pty-master")
	slave = os.NewFile(uintptr(slaveFd), "pty-slave")
	t.Cleanup(func() {
		master.Close()
		slave.Close()
	})
	return master, slave
}

// runPy315PTYOrochi runs orochi in-process with the slave side of a
// pseudo-terminal as its standard input, input already written on the
// master side. stdout and stderr are pipes, as in the CPython run below:
// only stdin is a terminal, which is what _pymain_run_repl checks.
func runPy315PTYOrochi(t *testing.T, args []string, input string, env []string) pymainResult {
	t.Helper()
	master, slave := py315OpenPTY(t)
	if input != "" {
		if _, err := master.Write([]byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	status := py_BytesMain(append([]string{"orochi"}, args...), slave, &stdout, &stderr, env)
	return pymainResult{stdout.String(), stderr.String(), processExitStatus(status)}
}

// runPy315PTYCPython is runPy315PTYOrochi for the CPython binary.
func runPy315PTYCPython(t *testing.T, python string, args []string, input string, env []string) pymainResult {
	t.Helper()
	master, slave := py315OpenPTY(t)
	if input != "" {
		if _, err := master.Write([]byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := cpytest.Child(t, python, args...)
	cmd.Env = env
	cmd.Stdin = slave
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3.15: %v", err)
		}
		status = exitStatus(exitErr)
	}
	return pymainResult{stdout.String(), stderr.String(), status}
}

// TestPy315PyreplFallbackAndErrors checks the terminal-only control flow of
// _pymain_run_repl: PYTHON_BASIC_REPL, the fallback to the basic REPL when
// importing _pyrepl fails with ModuleNotFoundError, and the two error
// messages of the pyrepl path. The local shadow modules make both
// interpreters take the same paths although orochi's embedded standard
// library is still 3.14's.
func TestPy315PyreplFallbackAndErrors(t *testing.T) {
	python := cpytest.Path(t)

	cases := []struct {
		name  string
		files map[string]string
		input string
		env   []string
	}{
		{name: "PYTHON_BASIC_REPL", input: "raise SystemExit(0)\n\x04",
			files: map[string]string{}, env: []string{"PYTHON_BASIC_REPL=1"}},
		{name: "ModuleNotFoundError falls back", input: "raise SystemExit(0)\n\x04",
			files: map[string]string{
				"_pyrepl.py": "raise ModuleNotFoundError('shadowed pyrepl')\n",
			}},
		{name: "other _pyrepl import error",
			files: map[string]string{
				"_pyrepl.py": "raise RuntimeError('pyrepl boom')\n",
			}},
		{name: "_pyrepl.main import error",
			files: map[string]string{
				"_pyrepl/__init__.py": "",
				"_pyrepl/main.py":     "raise RuntimeError('main boom')\n",
			}},
		{name: "no interactive_console",
			files: map[string]string{
				"_pyrepl/__init__.py": "",
				"_pyrepl/main.py":     "",
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			shadow := t.TempDir()
			files := map[string]string{"readline.py": "raise ImportError('no readline')\n"}
			for name, text := range c.files {
				files[name] = text
			}
			for name, text := range files {
				path := filepath.Join(shadow, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			pythonpath := shadow + string(os.PathListSeparator) + testStdlibDir
			env := append(withoutLocale(cpytest.Env()), "PYTHONPATH="+pythonpath)
			env = append(env, c.env...)
			args := []string{"-q", "-P", "-s", "-B", "-S"}
			want := runPy315PTYCPython(t, python, args, c.input, env)
			got := runPy315PTYOrochi(t, args, c.input, env)
			if got != want {
				t.Errorf("got %+v, want %+v\nstderr diff:\n%s", got, want, lineDiff(got.stderr, want.stderr))
			}
		})
	}
}
