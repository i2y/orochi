package vm

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// Tests of the start-up and of the python command (getopt.go,
// initconfig.go, pylifecycle.go, pymain.go): each case runs a command line
// in-process with py_BytesMain and with CPython 3.14 as a process, with
// the same arguments, standard input and environment (cpytest.Env() plus
// the case's variables), and compares their standard output, standard
// error and exit status. CPython's program name (sys.orig_argv[0], the
// path of Python.app on macOS) becomes "orochi" in its output.

// pymainCase is a command line of TestPymain.
type pymainCase struct {
	name  string
	args  []string // after the program name
	env   []string // added to cpytest.Env()
	stdin string

	// structure, when set, compares the outputs with it instead of
	// byte for byte (-VV, whose build information differs).
	structure func(t *testing.T, got, want pymainResult)

	// differs, when set, says why orochi's run differs from CPython's;
	// want is then what orochi gives, and the test fails when the runs
	// stop differing, so that the entry can go.
	differs string
	want    pymainResult
}

// pymainResult is what a run printed and its exit status.
type pymainResult struct {
	stdout, stderr string
	status         int
}

// runPymainOrochi runs orochi in-process with args (after the program
// name "orochi"), the standard input stdin and the environment env.
func runPymainOrochi(args []string, stdin string, env []string) pymainResult {
	var stdout, stderr bytes.Buffer
	status := py_BytesMain(append([]string{"orochi"}, args...), strings.NewReader(stdin), &stdout, &stderr, env)
	return pymainResult{stdout.String(), stderr.String(), status}
}

// runPymainCPython runs CPython with args, the standard input stdin and
// the environment env, with its program name replaced by "orochi".
func runPymainCPython(t *testing.T, python, progname string, args []string, stdin string, env []string) pymainResult {
	t.Helper()
	cmd := exec.Command(python, args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitStatus(exitErr)
	}
	fix := func(s string) string { return strings.ReplaceAll(s, progname, "orochi") }
	return pymainResult{fix(stdout.String()), fix(stderr.String()), status}
}

// exitStatus returns the exit status of the process of err, or 128 plus
// the number of the signal that killed it, as a shell shows it (and as
// orochi's exit_sigint returns it).
func exitStatus(err *exec.ExitError) int {
	if ws, ok := err.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return err.ExitCode()
}

// versionLine is the line of -VV: the version, the build information and
// the compiler.
var versionLine = regexp.MustCompile(`^Python (\S+) \(([^()]*(?:\([^()]*\))?[^()]*)\) \[(.*)\]\n$`)

func TestPymain(t *testing.T) {
	python, progname := pymainCPython(t)

	dir := t.TempDir()
	script := filepath.Join(dir, "script.py")
	if err := os.WriteFile(script, []byte("import sys\nprint(sys.argv, sys.path[0], __file__, __name__)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skipFirst := filepath.Join(dir, "skip.py")
	if err := os.WriteFile(skipFirst, []byte("this line is not Python\nimport sys\nprint('skipped', sys._getframe().f_lineno)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raises := filepath.Join(dir, "raises.py")
	if err := os.WriteFile(raises, []byte("def f():\n    return 1/0\n\nf()\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []pymainCase{
		// The usage texts.
		{name: "-h", args: []string{"-h"}},
		{name: "-?", args: []string{"-?"}},
		{name: "--help", args: []string{"--help"}},
		{name: "--help-env", args: []string{"--help-env"}},
		{name: "--help-xoptions", args: []string{"--help-xoptions"}},
		{name: "--help-all", args: []string{"--help-all"}},
		{name: "-h with others", args: []string{"-E", "-h", "-c", "pass"}},

		// The version.
		{name: "-V", args: []string{"-V"}},
		{name: "--version", args: []string{"--version"}},
		{name: "-VV", args: []string{"-VV"}, structure: func(t *testing.T, got, want pymainResult) {
			// orochi: the build information and the compiler are
			// orochi's, "(orochi) [Go go1.x]", where CPython has its
			// build's, e.g. "(main, Jun 10 2026, 10:03:53) [Clang 21.0.0
			// (clang-2100.0.123.102)]".
			g := versionLine.FindStringSubmatch(got.stdout)
			w := versionLine.FindStringSubmatch(want.stdout)
			if g == nil || w == nil {
				t.Fatalf("version line %q, CPython's %q", got.stdout, want.stdout)
			}
			if g[1] != w[1] {
				t.Errorf("version %q, want %q", g[1], w[1])
			}
			if got.stderr != want.stderr || got.status != want.status {
				t.Errorf("stderr %q, status %d, want %q, %d", got.stderr, got.status, want.stderr, want.status)
			}
			t.Logf("orochi: %q; CPython: %q", got.stdout, want.stdout)
		}},
		{name: "-V with others", args: []string{"-c", "pass", "-V"}},

		// Bad command lines.
		{name: "unknown option", args: []string{"-z"}},
		{name: "unknown option after others", args: []string{"-E", "-s", "-y", "-c", "pass"}},
		{name: "unknown long option", args: []string{"--foo"}},
		{name: "-c without its argument", args: []string{"-c"}},
		{name: "-m without its argument", args: []string{"-m"}},
		{name: "-W without its argument", args: []string{"-W"}},
		{name: "-X without its argument", args: []string{"-X"}},
		{name: "--check-hash-based-pycs without its argument", args: []string{"--check-hash-based-pycs"}},
		{name: "--check-hash-based-pycs bad", args: []string{"--check-hash-based-pycs", "sometimes", "-c", "pass"}},

		// -c and sys.argv.
		{name: "-c argv", args: []string{"-c", "import sys; print(sys.argv)", "a", "-b", "--c", "-"}},
		{name: "-c orig_argv", args: []string{"-E", "-c", "import sys; print(sys.orig_argv[1:])", "x"}},
		{name: "-c options after", args: []string{"-c", "import sys; print(sys.argv, sys.flags.ignore_environment)", "-E"}},
		{name: "-c joined", args: []string{"-cimport sys; print(sys.argv)", "y"}},
		{name: "-c __name__", args: []string{"-c", "print(__name__, __file__ if '__file__' in dir() else None)"}},
		{name: "-c dedent", args: []string{"-c", "\n    import sys\n    if True:\n        print(sys.argv)\n", "a"}},

		// Files.
		{name: "missing file", args: []string{"missing_file_for_pymain_test.py"}},
		{name: "missing file absolute", args: []string{filepath.Join(dir, "nope.py")}},
		{name: "script argv", args: []string{script, "a", "b"}},
		{name: "-x", args: []string{"-x", skipFirst}},
		{name: "uncaught exception in a file", args: []string{raises}},
		{name: "directory", args: []string{dir},
			differs: "CPython runs a directory with runpy, which the import system (importlib) " +
				"finds a FileFinder for; orochi has no import system yet, so PyImport_GetImporter " +
				"finds no importer and the directory is opened as a file",
			want: pymainResult{"", "orochi: '" + dir + "' is a directory, cannot continue\n", 1}},

		// The standard input.
		{name: "stdin", args: []string{}, stdin: "import sys\nprint(sys.argv)\n"},
		{name: "- argv", args: []string{"-", "a", "b"}, stdin: "import sys; print(sys.argv)\n"},
		{name: "stdin exception", args: []string{"-"}, stdin: "x = 1\nraise ValueError(x)\n"},

		// Environment variables, -E and -I.
		{name: "PYTHON variables", args: []string{"-c", "import sys; print(sys.flags)"},
			env: []string{"PYTHONOPTIMIZE=2", "PYTHONSAFEPATH=1", "PYTHONNOUSERSITE=1",
				"PYTHONINTMAXSTRDIGITS=5000", "PYTHONUNBUFFERED=1"}},
		{name: "-E ignores PYTHONINTMAXSTRDIGITS", args: []string{"-E", "-c", "import sys; print(sys.flags.int_max_str_digits, sys.flags.ignore_environment)"},
			env: []string{"PYTHONINTMAXSTRDIGITS=10"}},
		{name: "-I ignores PYTHON variables", args: []string{"-I", "-c", "import sys; print(sys.flags)"},
			env: []string{"PYTHONINTMAXSTRDIGITS=10", "PYTHONOPTIMIZE=1", "PYTHONSAFEPATH=1"}},
		{name: "-E ignores PYTHONOPTIMIZE", args: []string{"-E", "-c", "print(__debug__)"},
			env: []string{"PYTHONOPTIMIZE=1"}},
		{name: "PYTHONOPTIMIZE", args: []string{"-c", "print(__debug__)"},
			env: []string{"PYTHONOPTIMIZE=1"}},
		{name: "PYTHONINTMAXSTRDIGITS too small", args: []string{"-c", "pass"},
			env: []string{"PYTHONINTMAXSTRDIGITS=10"}},
		{name: "PYTHONINTMAXSTRDIGITS not a number", args: []string{"-c", "pass"},
			env: []string{"PYTHONINTMAXSTRDIGITS=abc"}},
		{name: "PYTHONINTMAXSTRDIGITS", args: []string{"-c", "import sys; print(sys.flags.int_max_str_digits, sys.get_int_max_str_digits())"},
			env: []string{"PYTHONINTMAXSTRDIGITS=0"}},
		{name: "-X int_max_str_digits", args: []string{"-X", "int_max_str_digits=1000", "-c",
			"import sys; print(sys.flags.int_max_str_digits, sys.get_int_max_str_digits(), sys._xoptions)"}},
		{name: "-X int_max_str_digits too small", args: []string{"-X", "int_max_str_digits=10", "-c", "pass"}},
		{name: "-X int_max_str_digits not a number", args: []string{"-X", "int_max_str_digits=x", "-c", "pass"}},
		{name: "-X int_max_str_digits over the environment", args: []string{"-X", "int_max_str_digits=700", "-c",
			"import sys; print(sys.get_int_max_str_digits())"}, env: []string{"PYTHONINTMAXSTRDIGITS=10"}},

		// Options in sys.flags and their effects.
		{name: "-O", args: []string{"-O", "-c", "import sys; print(__debug__, sys.flags.optimize)"}},
		{name: "-OO -S -s -B -q", args: []string{"-OO", "-S", "-s", "-B", "-q", "-c", "import sys; print(sys.flags)"}},
		{name: "-P -u -d", args: []string{"-P", "-u", "-d", "-c", "import sys; print(sys.flags.safe_path, sys.flags.debug)"}},
		{name: "-X options", args: []string{"-X", "a=b", "-X", "c", "-c", "import sys; print(sys._xoptions)"}},
		{name: "warning options", args: []string{"-W", "error", "-bb", "-X", "dev", "-W", "ignore::DeprecationWarning", "-c",
			"import sys; print(sys.warnoptions, sys.flags.bytes_warning, sys.flags.dev_mode)"},
			env:     []string{"PYTHONWARNINGS=default::UserWarning,,once"},
			differs: "the warnings module cannot be imported: there is no import system (importlib) yet",
			want: pymainResult{"['default', 'default::UserWarning', 'once', 'error', 'ignore::DeprecationWarning', 'error::BytesWarning'] 2 True\n",
				"'import warnings' failed; traceback:\n" +
					"SystemError: orochi: cannot import 'warnings': the import system (importlib) is not set up yet\n", 0}},

		// The end of the program.
		{name: "SystemExit(3)", args: []string{"-c", "raise SystemExit(3)"}},
		{name: "sys.exit(msg)", args: []string{"-c", `import sys; sys.exit("msg")`}},
		{name: "sys.exit()", args: []string{"-c", "import sys; print('out'); sys.exit()"}},
		{name: "sys.exit(None)", args: []string{"-c", "import sys; sys.exit(None)"}},
		{name: "SystemExit big", args: []string{"-c", "raise SystemExit(2**40)"}},
		{name: "SystemExit 259", args: []string{"-c", "raise SystemExit(259)"}},
		{name: "SystemExit -1", args: []string{"-c", "raise SystemExit(-1)"}},
		{name: "SystemExit object", args: []string{"-c", "raise SystemExit([1, 2])"}},
		{name: "output without a newline", args: []string{"-c", "import sys; sys.stdout.write('x'); sys.stderr.write('y')"}},
		{name: "uncaught exception", args: []string{"-c", "print('before'); 1/0"}},
		{name: "KeyboardInterrupt", args: []string{"-c", "raise KeyboardInterrupt"}},
		{name: "SyntaxError", args: []string{"-c", "1 +"}},

		// What is not translated.
		{name: "-m", args: []string{"-m", "json.tool"},
			differs: "runpy cannot be imported: there is no import system (importlib) yet",
			want: pymainResult{"", "Could not import runpy._run_module_as_main\n" +
				"SystemError: orochi: cannot import 'runpy': the import system (importlib) is not set up yet\n", 1}},
		{name: "-i", args: []string{"-i", "-c", "x = 1"},
			differs: interactiveLoopDiffers(),
			want:    pymainResult{"", "RuntimeError: orochi: the interactive loop is not supported yet\n", 1}},
	}
	runPymainCases(t, python, progname, cases)
}

// pymainCPython returns the path of CPython 3.14 and its program name
// (sys.orig_argv[0]), and skips the test when there is no CPython 3.14.
func pymainCPython(t *testing.T) (python, progname string) {
	python = cpython(t)
	out, err := exec.Command(python, "-c", "import sys; print(sys.orig_argv[0])").Output()
	if err != nil {
		t.Fatal(err)
	}
	return python, strings.TrimSuffix(string(out), "\n")
}

// interactiveLoopDiffers says why a run that reaches the interactive loop
// differs from CPython's: "" when the loop is built, else that its
// stand-in raises RuntimeError.
func interactiveLoopDiffers() string {
	if interactiveLoopTranslated {
		return ""
	}
	return "the interactive loop builds only with -tags interactive_pending (pythonrun_interactive.go)"
}

// runPymainCases runs each case with orochi and with CPython (python,
// whose program name is progname) and compares the runs.
func runPymainCases(t *testing.T, python, progname string, cases []pymainCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := append(cpytest.Env(), c.env...)
			want := runPymainCPython(t, python, progname, c.args, c.stdin, env)
			got := runPymainOrochi(c.args, c.stdin, env)
			// The exit status of a process is the low 8 bits of what
			// main returns (on POSIX), which Py_BytesMain returns whole.
			if !MS_WINDOWS {
				got.status &= 0xff
			}
			if c.structure != nil {
				c.structure(t, got, want)
				return
			}
			if c.differs != "" {
				if got == want {
					t.Errorf("orochi now runs as CPython does; remove the difference (%s)", c.differs)
				}
				t.Logf("differs from CPython: %s\nCPython: %+v", c.differs, want)
				want = c.want
			}
			if got.status != want.status {
				t.Errorf("exit status %d, want %d", got.status, want.status)
			}
			if got.stdout != want.stdout {
				t.Errorf("stdout differs:\n%s", lineDiff(got.stdout, want.stdout))
			}
			if got.stderr != want.stderr {
				t.Errorf("stderr differs:\n%s", lineDiff(got.stderr, want.stderr))
			}
		})
	}
}

// TestPymainStreams checks that a run writes only to the streams it is
// given and reads the environment it is given.
func TestPymainStreams(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := py_BytesMain([]string{"orochi", "-c", "import sys; print('out'); print('err', file=sys.stderr); raise SystemExit(5)"},
		strings.NewReader(""), &stdout, &stderr, []string{"PYTHONHASHSEED=0"})
	if status != 5 || stdout.String() != "out\n" || stderr.String() != "err\n" {
		t.Errorf("got %d, %q, %q; want 5, %q, %q", status, stdout.String(), stderr.String(), "out\n", "err\n")
	}

	// A fatal error of the configuration goes to the given stderr.
	stdout.Reset()
	stderr.Reset()
	status = py_BytesMain([]string{"orochi", "-c", "pass"}, strings.NewReader(""), &stdout, &stderr,
		[]string{"PYTHONINTMAXSTRDIGITS=1"})
	want := "Fatal Python error: config_init_int_max_str_digits: PYTHONINTMAXSTRDIGITS: invalid limit; must be >= 640 or 0 for unlimited.\n" +
		"Python runtime state: preinitialized\n\n"
	if status != 1 || stdout.String() != "" || stderr.String() != want {
		t.Errorf("got %d, %q, %q; want 1, \"\", %q", status, stdout.String(), stderr.String(), want)
	}
}

// threadID is the thread identifier of a fatal error's dump of the threads.
var threadID = regexp.MustCompile(`thread 0x[0-9a-f]{16}`)

// TestPymainStdinDirectory runs orochi with a directory as its standard
// input, which is a fatal error of init_sys_streams.
func TestPymainStdinDirectory(t *testing.T) {
	python := cpython(t)
	dir := t.TempDir()
	open := func() *os.File {
		f, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}

	cmd := exec.Command(python, "-c", "pass")
	cmd.Env = cpytest.Env()
	cmd.Stdin = open()
	var cout, cerr bytes.Buffer
	cmd.Stdout = &cout
	cmd.Stderr = &cerr
	want := pymainResult{status: 0}
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatal(err)
		}
		want.status = exitStatus(exitErr)
	}
	want.stdout = cout.String()
	want.stderr = threadID.ReplaceAllString(cerr.String(), "thread 0x...")

	var stdout, stderr bytes.Buffer
	got := pymainResult{status: py_BytesMain([]string{"orochi", "-c", "pass"}, open(), &stdout, &stderr, cpytest.Env())}
	got.stdout = stdout.String()
	got.stderr = threadID.ReplaceAllString(stderr.String(), "thread 0x...")
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestPymainClosedStreams runs orochi with nil standard streams, which
// are file descriptors that are not open: CPython runs with them closed.
func TestPymainClosedStreams(t *testing.T) {
	python := cpython(t)
	if MS_WINDOWS {
		t.Skip("closes the descriptors with sh")
	}
	cases := []struct {
		name, code, redirect string
		stdin                bool
		stdout, stderr       bool
	}{
		{"stdin and stdout", "import sys; print(sys.stdin, sys.stdout, file=sys.stderr); print('lost')", "<&- >&-", false, false, true},
		{"stderr", "import sys; print(sys.stderr); 1/0", "2>&-", true, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", "-c", `exec "$0" -c "$1" `+c.redirect, python, c.code)
			cmd.Env = cpytest.Env()
			var cout, cerr bytes.Buffer
			if c.stdin {
				cmd.Stdin = strings.NewReader("")
			}
			if c.stdout {
				cmd.Stdout = &cout
			}
			if c.stderr {
				cmd.Stderr = &cerr
			}
			want := pymainResult{status: 0}
			if err := cmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatal(err)
				}
				want.status = exitStatus(exitErr)
			}
			want.stdout, want.stderr = cout.String(), cerr.String()

			var stdin io.Reader
			var stdout, stderr io.Writer
			var bout, berr bytes.Buffer
			if c.stdin {
				stdin = strings.NewReader("")
			}
			if c.stdout {
				stdout = &bout
			}
			if c.stderr {
				stderr = &berr
			}
			got := pymainResult{status: py_BytesMain([]string{"orochi", "-c", c.code}, stdin, stdout, stderr, cpytest.Env())}
			got.stdout, got.stderr = bout.String(), berr.String()
			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}
