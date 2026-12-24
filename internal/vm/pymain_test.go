package vm

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/gutf8"
)

// Tests of the start-up and of the python command (getopt.go,
// initconfig.go, pylifecycle.go, pymain.go): each case runs a command line
// in-process with py_BytesMain and with CPython 3.15 as a process, with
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

	// noLocale removes the variables of the locale (LANG and LC_*) from
	// cpytest.Env() before env is added.
	noLocale bool

	// structure, when set, compares the outputs with it instead of
	// byte for byte (-VV, whose build information differs).
	structure func(t *testing.T, got, want pymainResult)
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
	argv0 := "orochi"
	executable, err := os.Executable()
	if err == nil && !isApple && !MS_WINDOWS {
		// sys.executable comes from the program name where the system
		// does not tell the path of the running program (getpath.py:
		// real_executable is empty): "orochi" is in no directory of PATH,
		// so sys.executable would be empty, as CPython's is when run as
		// "orochi" (and runpy would print ": can't find '__main__'
		// module"). CPython runs as "python", which PATH resolves, so
		// orochi runs as the path of the test binary, which becomes
		// "orochi" below as CPython's path does.
		argv0 = executable
	}
	status := py_BytesMain(append([]string{argv0}, args...), strings.NewReader(stdin), &stdout, &stderr, env)
	out, errout := stdout.String(), stderr.String()
	if err == nil {
		out = strings.ReplaceAll(out, executable, "orochi")
		errout = strings.ReplaceAll(errout, executable, "orochi")
	}
	return pymainResult{out, errout, status}
}

// runPymainCPython runs CPython with args, the standard input stdin and
// the environment env, with its program name replaced by "orochi".
func runPymainCPython(t *testing.T, python, progname string, args []string, stdin string, env []string) pymainResult {
	t.Helper()
	cmd := cpytest.Child(t, python, args...)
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
	fix := func(s string) string {
		s = strings.ReplaceAll(s, cpythonExecutable(t, python), "orochi")
		s = strings.ReplaceAll(s, progname, "orochi")
		return strings.ReplaceAll(s, python, "orochi")
	}
	return pymainResult{fix(stdout.String()), fix(stderr.String()), status}
}

var cpythonExecutables sync.Map

// cpythonExecutable returns sys.executable of the CPython at python.
func cpythonExecutable(t *testing.T, python string) string {
	t.Helper()
	if executable, ok := cpythonExecutables.Load(python); ok {
		return executable.(string)
	}
	out, err := cpytest.Child(t, python, "-c", "import sys; print(sys.executable)").Output()
	if err != nil {
		t.Fatal(err)
	}
	executable := strings.TrimSuffix(string(out), "\n")
	cpythonExecutables.Store(python, executable)
	return executable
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
		// The version.
		{name: "-V", args: []string{"-V"}},
		{name: "--version", args: []string{"--version"}},
		{name: "-VV", args: []string{"-VV"}, structure: func(t *testing.T, got, want pymainResult) {
			// orochi: the build information and the compiler are
			// orochi's, "(orochi v0.9.1) [Go go1.x]", where CPython has its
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
		{name: "directory", args: []string{dir}},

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
			env: []string{"PYTHONWARNINGS=default::UserWarning,,once"}},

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

		// The finalization: the audit event of interpreter_clear, after
		// which the hooks of sys.addaudithook are cleared, so that
		// _PySys_ClearAuditHooks's event does not reach them. The hook
		// keeps the stream's write method, which outlives CPython's
		// finalization of the modules.
		{name: "audit hooks at the end", args: []string{"-c", "import sys\n" +
			"sys.addaudithook(lambda e, a, w=sys.__stderr__.write: e.startswith('cpython') and w(e + '\\n'))\n" +
			"print('end')"}},

		// The basic interactive loop, which -i runs after the command when
		// stdin is not a terminal (see pythonrun_interactive_test.go).
		{name: "-i", args: []string{"-i", "-c", "x = 1"}},

		{name: "-m", args: []string{"-m", "json.tool"}},
	}
	runPymainCases(t, python, progname, cases)
}

// TestPymainFinalization checks what Python code sees of the finalization
// (_Py_Finalize and finalize_modules in pylifecycle.go): the atexit
// functions run with the modules intact; the collection before the
// modules are cleared runs the gc callbacks and the callbacks of weak
// references to garbage; objects left in gc.garbage are warned about; and
// an audit hook that runs when the interpreter is cleared
// (cpython.PyInterpreterState_Clear) finds sys.modules empty, the values
// of the dicts of sys, builtins and the modules still alive None, but for
// __main__'s, whose module died with sys.modules, builtins back to the
// names of the start-up, and no import state.
func TestPymainFinalization(t *testing.T) {
	python, progname := pymainCPython(t)

	cases := []pymainCase{
		{name: "atexit sees the modules", args: []string{"-c", "import atexit, sys\n" +
			"x = 42\n" +
			"def f():\n" +
			"    print('atexit', x, sys.modules['sys'] is sys, '__main__' in sys.modules, sys.path is not None)\n" +
			"atexit.register(f)\n" +
			"print('end')"}},

		// The threads that an atexit function starts are waited for, and what
		// they register is called, until nothing is left.
		{name: "atexit starts threads", args: []string{"-c", `import atexit, threading, time
def run(n):
    print('run', n, flush=True)
    while atexit._ncallbacks(): # until the functions have been called
        time.sleep(0.001)
    if n:
        atexit.register(start, n - 1)
    print('ran', n, flush=True)
def start(n):
    print('start', n, flush=True)
    threading.Thread(target=run, args=(n,)).start()
atexit.register(start, 2)
print('end')`}},
		{name: "atexit starts a daemon thread", args: []string{"-c", `import atexit, threading, time
@atexit.register
def start():
    print('start', flush=True)
    threading.Thread(target=time.sleep, args=(60,), daemon=True).start()
print('end')`}},
		{name: "subinterpreter's atexit starts a thread", args: []string{"-c", `from concurrent import interpreters
interp = interpreters.create()
interp.exec("""if True:
    import atexit, threading, time
    def run():
        while atexit._ncallbacks():
            time.sleep(0.001)
        print('sub', flush=True)
    def start():
        threading.Thread(target=run).start()
    atexit.register(start)
    """)
interp.close()
print('end')`}},

		{name: "gc callbacks", args: []string{"-c", "import gc, sys\n" +
			"gc.callbacks.append(lambda phase, info, w=sys.stderr.write: w(phase + ' ' + str(info['generation']) + '\\n'))\n" +
			"print('end')"}},

		// The cycle is garbage when the program ends; the weak reference,
		// which __main__ keeps, is alive.
		{name: "weak reference callbacks", args: []string{"-c", "import _weakref, sys\n" +
			"class A:\n" +
			"    pass\n" +
			"a = A()\n" +
			"a.self = a\n" +
			"def cb(ref, write=sys.stderr.write):\n" +
			"    write('callback\\n')\n" +
			"keep = [_weakref.ref(a, cb)]\n" +
			"del a\n" +
			"print('end')"}},

		// The warnings filters of _warnings show the ResourceWarning,
		// which the default filters ignore.
		{name: "gc.garbage", args: []string{"-c", "import _warnings, gc\n" +
			"_warnings.filters.insert(0, ('always', None, Warning, None, 0))\n" +
			"gc.garbage.append(1)"}},
		{name: "gc.garbage listed", args: []string{"-c", "import _warnings, gc\n" +
			"_warnings.filters.insert(0, ('always', None, Warning, None, 0))\n" +
			"gc.set_debug(gc.DEBUG_UNCOLLECTABLE)\n" +
			"gc.garbage.append('x')\n" +
			"gc.garbage.append(2)"}},

		// The hook keeps what it reads in its defaults (the dicts are
		// cleared, not freed); repr() of a module would fail, as
		// importlib, which makes it, is gone.
		{name: "the state when the interpreter is cleared", args: []string{"-c", "import sys, _thread, builtins\n" +
			"x = 42\n" +
			"_y = 7\n" +
			"sys.myattr = 1\n" +
			"builtins.myname = 2\n" +
			"def hook(e, a, w=sys.__stderr__.write, g=globals(), m=sys.modules, sd=sys.__dict__,\n" +
			"         bd=builtins.__dict__, md=_thread.__dict__, mod=_thread, r=repr):\n" +
			"    if e == 'cpython.PyInterpreterState_Clear':\n" +
			"        w(e + '\\n')\n" +
			"        w('main: x=' + r(g.get('x')) + ' _y=' + r(g.get('_y')) + ' sys is None: ' + r(g.get('sys') is None) + '\\n')\n" +
			"        w('modules: ' + r(m) + ' sys.modules=' + r(sd.get('modules')) + '\\n')\n" +
			"        w('sys: path=' + r(sd.get('path')) + ' argv=' + r(sd.get('argv')) + ' stdout=' + r(sd.get('stdout')) +\n" +
			"          ' __stdout__=' + r(sd.get('__stdout__')) + ' myattr=' + r(sd.get('myattr', 'missing')) +\n" +
			"          ' meta_path=' + r(sd.get('meta_path')) + ' path_hooks=' + r(sd.get('path_hooks')) + '\\n')\n" +
			"        w('builtins: print=' + r(bd.get('print')) + ' __import__=' + r(bd.get('__import__')) +\n" +
			"          ' myname=' + r(bd.get('myname', 'missing')) + ' _=' + r(bd.get('_', 'missing')) + '\\n')\n" +
			"        w('_thread: get_ident=' + r(md.get('get_ident')) + ' __name__=' + r(md.get('__name__')) +\n" +
			"          ' same dict: ' + r(mod.__dict__ is md) + '\\n')\n" +
			"sys.addaudithook(hook)\n" +
			"print('end')"}},
		{name: "importing when the interpreter is cleared", args: []string{"-c", "import sys\n" +
			"def hook(e, a, w=sys.__stderr__.write, imp=__import__, r=repr, ei=sys.exception):\n" +
			"    if e == 'cpython.PyInterpreterState_Clear':\n" +
			"        try:\n" +
			"            imp('sys')\n" +
			"        except:\n" +
			"            w('import: ' + r(ei()) + '\\n')\n" +
			"sys.addaudithook(hook)"}},
		{name: "repr of a module when the interpreter is cleared", args: []string{"-c", "import sys, _thread\n" +
			"def hook(e, a, w=sys.__stderr__.write, mod=_thread, r=repr, ei=sys.exception):\n" +
			"    if e == 'cpython.PyInterpreterState_Clear':\n" +
			"        try:\n" +
			"            w('repr: ' + r(mod) + '\\n')\n" +
			"        except:\n" +
			"            w('repr raised: ' + r(ei()) + '\\n')\n" +
			"sys.addaudithook(hook)"}},

		// The messages of -v about the finalization, but for those of the
		// deallocation of the modules ("# destroy").
		{name: "-v", args: []string{"-S", "-v", "-c", "import sys; sys.ps1 = 1"},
			structure: func(t *testing.T, got, want pymainResult) {
				lines := func(s string) []string {
					var kept []string
					for _, line := range strings.Split(s, "\n") {
						if finalizationLine.MatchString(line) {
							kept = append(kept, line)
						}
					}
					return kept
				}
				if got.status != want.status || got.stdout != want.stdout {
					t.Errorf("got %d %q, want %d %q", got.status, got.stdout, want.status, want.stdout)
				}
				g, w := strings.Join(lines(got.stderr), "\n"), strings.Join(lines(want.stderr), "\n")
				if g != w {
					t.Errorf("the finalization's messages differ:\n%s", lineDiff(g, w))
				}
			}},

		{name: "output after the last flush", args: []string{"-c", "import sys\n" +
			"def hook(e, a, w=sys.stdout.write):\n" +
			"    if e == 'cpython.PyInterpreterState_Clear':\n" +
			"        w('hook on stdout\\n')\n" +
			"sys.addaudithook(hook)\n" +
			"print('end')"}},
	}
	runPymainCases(t, python, progname, cases)

	// The usage texts.
	runPymainCases(t, python, progname, []pymainCase{
		{name: "-h", args: []string{"-h"}},
		{name: "-?", args: []string{"-?"}},
		{name: "--help", args: []string{"--help"}},
		{name: "--help-env", args: []string{"--help-env"}},
		{name: "--help-xoptions", args: []string{"--help-xoptions"}},
		{name: "--help-all", args: []string{"--help-all"}},
		{name: "-h with others", args: []string{"-E", "-h", "-c", "pass"}},
	})
}

// finalizationLine matches the messages of -v about the finalization
// (finalize_modules, _PyImport_FiniExternal, _PyImport_FiniCore,
// _PySys_ClearAuditHooks) of the modules that both CPython and orochi
// import at the start-up with -S.
var finalizationLine = regexp.MustCompile(`^# (clear |restore |cleanup\[[23]\] (removing|wiping) (sys|builtins|_frozen_importlib|_imp|_thread|_warnings|_weakref|__main__)$)`)

// pymainCPython returns the path of CPython 3.15 and its program name
// (sys.orig_argv[0]), and skips the test when there is no CPython 3.15.
func pymainCPython(t *testing.T) (python, progname string) {
	python = cpython(t)
	out, err := cpytest.Child(t, python, "-c", "import sys; print(sys.orig_argv[0])").Output()
	if err != nil {
		t.Fatal(err)
	}
	return python, strings.TrimSuffix(string(out), "\n")
}

// runPymainCases runs each case with orochi and with CPython (python,
// whose program name is progname) and compares the runs.
func runPymainCases(t *testing.T, python, progname string, cases []pymainCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := cpytest.Env()
			if c.noLocale {
				env = withoutLocale(env)
			}
			// A process sees the last of two variables of one name (os/exec
			// passes that one), and getenv finds the first.
			if !slices.ContainsFunc(c.env, func(kv string) bool { return strings.HasPrefix(kv, "PYTHONPATH=") }) {
				env = append(env, testPythonpathEnv())
			}
			env = append(env, c.env...)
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

// withoutLocale returns env without the variables of the locale, LANG and
// LC_*.
func withoutLocale(env []string) []string {
	var kept []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "LANG=") && !strings.HasPrefix(kv, "LC_") {
			kept = append(kept, kv)
		}
	}
	return kept
}

// TestPymainLocale runs command lines in environments that set LC_ALL,
// LC_CTYPE, LANG, PYTHONCOERCECLOCALE and PYTHONUTF8: the C library's
// LC_CTYPE locale, which the pre-initialization sets from the environment
// and coerces when it is the legacy C locale (PEP 538), chooses the UTF-8
// Mode, the encodings (when the UTF-8 Mode is off) and the error handlers of
// the standard streams, and PYTHONCOERCECLOCALE=warn warns about it.
func TestPymainLocale(t *testing.T) {
	python, progname := pymainCPython(t)

	const src = "import sys; print(sys.flags.utf8_mode, sys.stdin.encoding, sys.stdout.encoding, sys.stderr.encoding, sys.stdin.errors, sys.stdout.errors, sys.stderr.errors)"
	cases := []pymainCase{
		{name: "-E PYTHONCOERCECLOCALE=warn", args: []string{"-E", "-c", src},
			env: []string{"PYTHONCOERCECLOCALE=warn"}},
		{name: "-I PYTHONCOERCECLOCALE=warn LC_ALL=C", args: []string{"-I", "-c", src},
			env: []string{"PYTHONCOERCECLOCALE=warn", "LC_ALL=C"}},
		{name: "-X utf8=0 LANG=bogus", args: []string{"-X", "utf8=0", "-c", src},
			env: []string{"LANG=bogus"}},
		{name: "-X utf8 LANG=en_US.UTF-8", args: []string{"-X", "utf8", "-c", src},
			env: []string{"LANG=en_US.UTF-8"}},
	}
	for _, env := range [][]string{
		nil,              // the legacy C locale, coerced
		{"LC_ALL=bogus"}, // a locale that the C library does not have
		{"LANG=bogus"},
		{"LC_CTYPE=bogus"},
		{"LC_ALL=xx_XX.UTF-8"},
		{"LC_ALL=C"},
		{"LC_ALL=POSIX"},
		{"LANG=C"},
		{"LANG=POSIX"},
		{"LC_ALL=", "LANG=C"},
		{"LANG=en_US.UTF-8"},
		{"LC_ALL=en_US.UTF-8"},
		{"LC_ALL=en_US.ISO8859-1"},
		{"LC_ALL=C.UTF-8"},
		{"LANG=UTF-8"},
		{"PYTHONCOERCECLOCALE=0"},
		{"PYTHONCOERCECLOCALE=1", "LANG=en_US.UTF-8"},
		{"PYTHONCOERCECLOCALE=warn"},
		{"PYTHONCOERCECLOCALE=warn", "LANG=xx_XX.UTF-8"},
		{"PYTHONCOERCECLOCALE=warn", "LC_ALL=C"},
		{"PYTHONCOERCECLOCALE=warn", "PYTHONUTF8=0"},
		{"PYTHONUTF8=0"},
		{"PYTHONUTF8=0", "LC_ALL=C"},
		{"PYTHONUTF8=0", "LANG=bogus"},
		{"PYTHONUTF8=0", "LANG=en_US.UTF-8"},
	} {
		name := strings.Join(env, " ")
		if name == "" {
			name = "no locale variables"
		}
		cases = append(cases, pymainCase{name: name, args: []string{"-c", src}, env: env})
	}
	for i := range cases {
		cases[i].noLocale = true
	}
	runPymainCases(t, python, progname, cases)
}

// TestPymainLocaleFileNames runs command lines, environment variables and
// file names that are not ASCII in locales whose encoding is not UTF-8,
// with the UTF-8 Mode off and on. macOS uses UTF-8 in all of them; Linux
// uses the encoding of the locale, in which such a byte is undecodable in
// the C locale and a character outside the encoding cannot be a file name.
func TestPymainLocaleFileNames(t *testing.T) {
	python, progname := pymainCPython(t)

	dir := filepath.Join(t.TempDir(), "d\u00e9")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const body = `import sys, os
def show(*args):
    print(*map(ascii, args))
def attempt(f, *args):
    try:
        r = f(*args)
    except Exception as e:
        r = type(e).__name__, str(e)
    show(r)
def tail(p):
    return p[p.rfind('/', 0, p.rfind('/')) + 1:]
show(sys.getfilesystemencoding(), sys.getfilesystemencodeerrors())
show(sys.argv[1:], sys.orig_argv[-2:], os.environ.get('NAME'), os.environb.get(b'NAME'))
attempt(os.fsencode, '\xe9')
attempt(os.fsencode, '\u20ac')
attempt(os.fsencode, '\ud800')
attempt(os.fsencode, '\udcff')
show(os.fsdecode(b'a\xc3\xa9\xff'))
show([os.fsencode(a) for a in sys.argv[1:]])
attempt(os.stat, 'none\u20ac')
attempt(open, 'none\u20ac')
os.environ['OTHER'] = 'x\udcc3'
show(os.environb[b'OTHER'])
import _thread
_thread.set_name('t\xe9')
show(_thread._get_name())
`
	const inDir = `show(tail(__file__), sys.path[0][-3:], os.listdir('.'), os.getcwd()[-3:])
show([e.name for e in os.scandir('.')], [open(n).read(6) for n in os.listdir('.')])
import mod
show(tail(mod.__file__), tail(mod.__spec__.origin))
1/0
`
	for name, text := range map[string]string{"s\u00e9.py": body + inDir, "mod.py": "import sys\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)

	const arg = "h\xc3\xa9\xe2\x82\xac\xff"
	var cases []pymainCase
	for _, env := range [][]string{
		{"LC_ALL=C"},
		{"LC_ALL=POSIX"},
		{"LANG=C", "PYTHONCOERCECLOCALE=0"},
		{"LANG=C"}, // coerced
		{"LC_ALL=C.UTF-8"},
		{"LC_ALL=en_US.ISO8859-1"},
	} {
		env = append(env, "NAME="+arg)
		for _, utf8 := range []string{"utf8=0", "utf8=1"} {
			name := env[0] + " " + env[1] + " " + utf8 + " "
			for _, c := range []pymainCase{
				{name: "-c", args: []string{"-c", body, arg}},
				{name: "script", args: []string{"s\u00e9.py", arg}},
				{name: "path", args: []string{filepath.Join(dir, "s\u00e9.py"), arg}},
				{name: "-m", args: []string{"-m", "s\u00e9", arg}},
				{name: "PYTHONPATH", args: []string{"-P", "-c", "import mod; print(ascii(mod.__file__[-9:]))"},
					env: []string{testPythonpathEnv() + string(os.PathListSeparator) + dir}},
				{name: "no such file", args: []string{"no\xc3\xa9\xff.py"}},
				{name: "unknown option", args: []string{"-\xc3\xa9"}},
			} {
				cases = append(cases, pymainCase{
					name:     name + c.name,
					args:     append([]string{"-B", "-X", utf8}, c.args...),
					env:      append(append([]string(nil), env...), c.env...),
					noLocale: true,
				})
			}
		}
	}
	runPymainCases(t, python, progname, cases)
}

// TestPreInitializeLocale pre-initializes runs and compares the
// environment and the LC_CTYPE locale that they end with with CPython's
// (os.environ and locale.setlocale): the coercion of the legacy C locale
// sets LC_CTYPE in the run's environment, a copy of its caller's. The
// interpreter then makes its locale from that environment again
// (fileutils.go's libc_current_ctype), which must give the same locale.
func TestPreInitializeLocale(t *testing.T) {
	python, _ := pymainCPython(t)

	for _, vars := range [][]string{
		nil,
		{"LANG=bogus"},
		{"LC_ALL=bogus"},
		{"LC_CTYPE=C"},
		{"LC_ALL=C"},
		{"LANG=en_US.UTF-8"},
		{"LC_ALL=", "LC_CTYPE=C", "LANG=en_US.UTF-8"},
		{"PYTHONCOERCECLOCALE=0"},
		{"PYTHONCOERCECLOCALE=warn"},
	} {
		name := strings.Join(vars, " ")
		if name == "" {
			name = "no locale variables"
		}
		t.Run(name, func(t *testing.T) {
			env := append(withoutLocale(cpytest.Env()), vars...)
			cmd := cpytest.Child(t, python, "-c", "import locale, os; print(os.environ.get('LC_CTYPE'), locale.setlocale(locale.LC_CTYPE))")
			cmd.Env = env
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			want := strings.TrimSuffix(string(out), "\n")

			orig := slices.Clone(env)
			runtime := new(_PyRuntimeState)
			_PyRuntimeState_Init(runtime, strings.NewReader(""), io.Discard, io.Discard, env)
			var preconfig PyPreConfig
			PyPreConfig_InitPythonConfig(&preconfig)
			if status := Py_PreInitialize(runtime, &preconfig); _PyStatus_EXCEPTION(status) {
				t.Fatal(status.ErrMsg)
			}
			lc_ctype, ok := getenv(runtime.environ, "LC_CTYPE")
			if !ok {
				lc_ctype = "None"
			}
			locale := runtime.setlocale(LC_CTYPE, nil)
			if got := lc_ctype + " " + *locale; got != want {
				t.Errorf("LC_CTYPE and the locale are %q, want %q", got, want)
			}
			interpLocale := "C"
			if name, _, ok := setlocale_LC_CTYPE(runtime.environ, ""); ok {
				interpLocale = name
			}
			if interpLocale != *locale {
				t.Errorf("the interpreter's locale is %q, the run's %q", interpLocale, *locale)
			}
			if !slices.Equal(env, orig) {
				t.Errorf("the caller's environment changed: %q, was %q", env, orig)
			}
		})
	}
}

// TestPyEncodeLocale encodes wide strings with Py_EncodeLocale and with
// CPython's, which ctypes calls.
func TestPyEncodeLocale(t *testing.T) {
	python, _ := pymainCPython(t)

	inputs := [][]rune{
		{},
		{'a', 'b', 'c'},
		{0xe9, 0x20ac, 0x1f600},
		{0xdcff},
		{0xdc80, 'x'},
		{'a', 0xdc7f, 'b'},
		{'a', 0xd800},
		{0xdd00, 'a'},
		{0xdbff, 0xdfff},
		{'a', 'b', 0, 0xd800},
	}
	arg, err := json.Marshal(inputs)
	if err != nil {
		t.Fatal(err)
	}
	const src = `import ctypes, json, sys
f = ctypes.pythonapi.Py_EncodeLocale
f.restype = ctypes.c_void_p
f.argtypes = [ctypes.c_void_p, ctypes.POINTER(ctypes.c_size_t)]
free = ctypes.pythonapi.PyMem_Free
free.argtypes = [ctypes.c_void_p]
out = []
for cps in json.loads(sys.argv[1]):
    buf = (ctypes.c_wchar * (len(cps) + 1))(*map(chr, cps))
    pos = ctypes.c_size_t(12345)
    p = f(buf, ctypes.byref(pos))
    out.append([ctypes.string_at(p).hex() if p else None, pos.value])
    if p:
        free(p)
print(json.dumps(out))
`
	cmd := cpytest.Child(t, python, "-c", src, string(arg))
	cmd.Env = cpytest.Env()
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var want [][2]any
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for i, cps := range inputs {
		var text []byte
		for _, r := range cps {
			text = gutf8.AppendRune(text, r)
		}
		pos := 12345
		str := Py_EncodeLocale(nil, string(text), &pos)
		got := [2]any{nil, float64(pos)}
		if str != nil {
			got[0] = hex.EncodeToString([]byte(*str))
		}
		if pos == -1 {
			got[1] = float64(1<<64 - 1) // (size_t)-1
		}
		if got != want[i] {
			t.Errorf("Py_EncodeLocale(%U): got %v, want %v", cps, got, want[i])
		}
	}
}

// compilePycForTest compiles source to the .pyc file cfile with orochi
// or with CPython. Each writes the marshal format of its own code objects
// under its own magic number (import.go's PYC_MAGIC_NUMBER for orochi).
func compilePycForTest(t *testing.T, python string, orochi bool, source, cfile string, env []string) {
	t.Helper()
	code := "import py_compile, sys; py_compile.compile(sys.argv[1], cfile=sys.argv[2], doraise=True)"
	if orochi {
		got := runPymainOrochi([]string{"-c", code, source, cfile}, "", env)
		if got.status != 0 || got.stdout != "" || got.stderr != "" {
			t.Fatalf("orochi py_compile: %+v", got)
		}
		return
	}
	cmd := cpytest.Child(t, python, "-c", code, source, cfile)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("CPython py_compile: %v\n%s", err, out)
	}
}

// writePycForTest writes a .pyc file with the magic number and the bytes
// after the 16-byte header.
func writePycForTest(t *testing.T, path string, magic uint32, rest []byte) {
	t.Helper()
	data := make([]byte, 16+len(rest))
	binary.LittleEndian.PutUint32(data, magic)
	copy(data[16:], rest)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPymainPycFile runs .pyc files. CPython's and orochi's code objects
// and magic numbers differ, so each implementation compiles the same
// source itself; the runs are then compared.
func TestPymainPycFile(t *testing.T) {
	python, progname := pymainCPython(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "script.py")
	pyc := filepath.Join(dir, "script.pyc")
	if err := os.WriteFile(source, []byte("import sys\nprint('ran', __name__, type(__loader__).__name__, __file__ == sys.argv[0], '__cached__' in globals())\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(cpytest.Env(), testPythonpathEnv())

	compilePycForTest(t, python, false, source, pyc, env)
	want := runPymainCPython(t, python, progname, []string{pyc, "arg"}, "", env)
	compilePycForTest(t, python, true, source, pyc, env)
	got := runPymainOrochi([]string{pyc, "arg"}, "", env)
	if got != want {
		t.Errorf("valid .pyc: got %+v, want %+v", got, want)
	}

	magicText := strings.TrimSpace(runCPython(t, "import importlib.util; print(int.from_bytes(importlib.util.MAGIC_NUMBER, 'little'))"))
	magic64, err := strconv.ParseUint(magicText, 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	cpythonMagic := uint32(magic64)
	// marshal.dumps(42), with marshal's reference flag.
	marshalledInt := []byte{0xe9, 42, 0, 0, 0}
	cases := []struct {
		name string
		rest []byte
		// correctMagic is false for a bad magic number; size, when not
		// zero, truncates the file to size bytes.
		correctMagic bool
		size         int64
	}{
		{"bad magic", marshalledInt, false, 0},
		{"bad code", marshalledInt, true, 0},
		{"short header", nil, true, 8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cpyMagic := cpythonMagic
			orochiMagic := uint32(PYC_MAGIC_NUMBER_TOKEN)
			if !c.correctMagic {
				cpyMagic = 0
				orochiMagic = 0
			}
			writeAndRun := func(magic uint32, orochi bool) pymainResult {
				writePycForTest(t, pyc, magic, c.rest)
				if c.size != 0 {
					if err := os.Truncate(pyc, c.size); err != nil {
						t.Fatal(err)
					}
				}
				if orochi {
					return runPymainOrochi([]string{pyc}, "", env)
				}
				return runPymainCPython(t, python, progname, []string{pyc}, "", env)
			}
			want := writeAndRun(cpyMagic, false)
			got := writeAndRun(orochiMagic, true)
			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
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

	cmd := cpytest.Child(t, python, "-c", "pass")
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
			cmd := cpytest.Child(t, "/bin/sh", "-c", `exec "$0" -c "$1" `+c.redirect, python, c.code)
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
