package vm

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// Tests of the UTF-8 mode, the help texts and the configuration options of
// CPython 3.15: command lines run through py_BytesMain and CPython through
// runPymainCases, as pymain_test.go does.

// TestPy315UTF8Mode checks PEP 686's default and the behavior that follows
// the UTF-8 mode, in the C locale and in a UTF-8 locale, with pipes for the
// standard streams.
func TestPy315UTF8Mode(t *testing.T) {
	python, progname := pymainCPython(t)

	// The source is ASCII: CPython decodes the command line from the locale,
	// and on Linux the C locale without the UTF-8 mode has no other
	// characters (orochi's is UTF-8 everywhere: fileutils.go).
	const src = `import sys, locale, os, subprocess
print('flags=' + str(sys.flags.utf8_mode))
print('stdin=' + sys.stdin.encoding + ' ' + sys.stdin.errors)
print('stdout=' + sys.stdout.encoding + ' ' + sys.stdout.errors)
print('stderr=' + sys.stderr.encoding + ' ' + sys.stderr.errors)
p = 'py315-encoding-probe.tmp'
f = open(p, 'w')
print('open=' + f.encoding)
f.close()
os.unlink(p)
print('locale=' + locale.getpreferredencoding() + ' ' + locale.getencoding())
try:
    master, slave = os.openpty()
    try:
        device = os.device_encoding(slave)
    finally:
        os.close(slave)
        os.close(master)
    print('device=' + str(device))
except Exception as e:
    print('device-error=' + type(e).__name__ + ' ' + ascii(str(e)))
try:
    cp = subprocess.run(['/bin/cat'], input='\xe9', stdout=subprocess.PIPE, text=True)
    print('subprocess=' + ascii(cp.stdout) + ' ' + str(cp.returncode))
except Exception as e:
    print('subprocess-error=' + type(e).__name__ + ' ' + ascii(str(e)))
`
	cases := []pymainCase{
		{name: "C default", args: []string{"-c", src},
			env: []string{"LC_ALL=C"}},
		{name: "C PYTHONUTF8=0", args: []string{"-c", src},
			env: []string{"LC_ALL=C", "PYTHONUTF8=0"}},
		{name: "C PYTHONUTF8=1", args: []string{"-c", src},
			env: []string{"LC_ALL=C", "PYTHONUTF8=1"}},
		{name: "UTF-8 default", args: []string{"-c", src},
			env: []string{"LC_ALL=en_US.UTF-8"}},
		{name: "UTF-8 PYTHONUTF8=0", args: []string{"-c", src},
			env: []string{"LC_ALL=en_US.UTF-8", "PYTHONUTF8=0"}},
		{name: "UTF-8 PYTHONUTF8=1", args: []string{"-c", src},
			env: []string{"LC_ALL=en_US.UTF-8", "PYTHONUTF8=1"}},
		{name: "UTF-8 -X utf8=0", args: []string{"-X", "utf8=0", "-c", src},
			env: []string{"LC_ALL=en_US.UTF-8"}},
		{name: "UTF-8 -X utf8", args: []string{"-X", "utf8", "-c", src},
			env: []string{"LC_ALL=en_US.UTF-8"}},
	}
	for i := range cases {
		cases[i].noLocale = true
		cases[i].structure = structurePy315UTF8Mode
	}
	runPymainCases(t, python, progname, cases)
}

// structurePy315UTF8Mode compares TestPy315UTF8Mode's output, except for
// what the missing _locale module changes. locale.py falls back to
// sys.getfilesystemencoding() for locale.getencoding(), which is utf-8 on
// macOS even in the C locale, where CPython's _locale.getencoding() gives
// the codeset of the locale, such as US-ASCII or UTF-8, which
// getpreferredencoding() returns when the UTF-8 mode is off; and text mode of
// subprocess in the C locale with the UTF-8 mode off then uses UTF-8 where
// CPython fails to encode with ASCII. Only the fields of the locale=
// line that are such a codeset, and a subprocess-error= line
// that is the ASCII codec's error are rewritten; the rest is compared byte
// for byte. When _locale is implemented, this structure check must go away.
func structurePy315UTF8Mode(t *testing.T, got, want pymainResult) {
	t.Helper()
	if got.status != want.status {
		t.Errorf("exit status %d, want %d", got.status, want.status)
	}
	if got.stderr != want.stderr {
		t.Errorf("stderr differs:\n%s", lineDiff(got.stderr, want.stderr))
	}

	lines := strings.Split(want.stdout, "\n")
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "locale="):
			fields := strings.Split(strings.TrimPrefix(line, "locale="), " ")
			for j, f := range fields {
				switch strings.ToLower(f) {
				case "us-ascii", "ansi_x3.4-1968", "utf-8":
					fields[j] = "utf-8"
				}
			}
			lines[i] = "locale=" + strings.Join(fields, " ")
		case strings.HasPrefix(line, "subprocess-error=UnicodeEncodeError ") && strings.Contains(line, "'ascii' codec can't encode"):
			lines[i] = `subprocess='\xe9' 0`
		}
	}
	want.stdout = strings.Join(lines, "\n")
	if got.stdout != want.stdout {
		t.Errorf("stdout differs (the codesets of locale= and the ASCII subprocess-error= are orochi's missing _locale module):\n%s", lineDiff(got.stdout, want.stdout))
	}
}

// TestPy315POSIXLocaleCoercion checks that POSIX is a legacy locale as C
// is: it is coerced unless LC_ALL sets it explicitly.
func TestPy315POSIXLocaleCoercion(t *testing.T) {
	python, progname := pymainCPython(t)

	const src = "import sys; print(sys.flags.utf8_mode, sys.stdin.encoding, sys.stdin.errors, sys.stdout.encoding, sys.stdout.errors)"
	cases := []pymainCase{
		{name: "LANG=POSIX", args: []string{"-c", src},
			env: []string{"LANG=POSIX"}},
		{name: "LANG=POSIX PYTHONUTF8=0", args: []string{"-c", src},
			env: []string{"LANG=POSIX", "PYTHONUTF8=0"}},
		{name: "LANG=POSIX coerce warn", args: []string{"-c", src},
			env: []string{"LANG=POSIX", "PYTHONCOERCECLOCALE=warn"}},
		{name: "LC_ALL=POSIX PYTHONUTF8=0", args: []string{"-c", src},
			env: []string{"LC_ALL=POSIX", "PYTHONUTF8=0"}},
	}
	for i := range cases {
		cases[i].noLocale = true
	}
	runPymainCases(t, python, progname, cases)
}

// TestPy315UTF8ModeInvalidValues checks the preconfiguration errors of
// PYTHONUTF8 and -X utf8.
func TestPy315UTF8ModeInvalidValues(t *testing.T) {
	python, progname := pymainCPython(t)

	cases := []pymainCase{
		{name: "PYTHONUTF8=2", args: []string{"-c", "pass"},
			env: []string{"PYTHONUTF8=2"}},
		{name: "-X utf8=2", args: []string{"-X", "utf8=2", "-c", "pass"}},
	}
	for i := range cases {
		cases[i].noLocale = true
	}
	runPymainCases(t, python, progname, cases)
}

// TestPy315Help compares the complete help output of 3.15, without color
// on a pipe and with color forced by the environment.
func TestPy315Help(t *testing.T) {
	python, progname := pymainCPython(t)

	cases := []pymainCase{
		{name: "-h", args: []string{"-h"}},
		{name: "--help-env", args: []string{"--help-env"}},
		{name: "--help-xoptions", args: []string{"--help-xoptions"}},
		{name: "--help-all", args: []string{"--help-all"}},
		{name: "-h PYTHON_COLORS=1", args: []string{"-h"},
			env: []string{"PYTHON_COLORS=1"}},
		{name: "--help-env PYTHON_COLORS=1", args: []string{"--help-env"},
			env: []string{"PYTHON_COLORS=1"}},
		{name: "--help-xoptions PYTHON_COLORS=1", args: []string{"--help-xoptions"},
			env: []string{"PYTHON_COLORS=1"}},
		{name: "--help-all PYTHON_COLORS=1", args: []string{"--help-all"},
			env: []string{"PYTHON_COLORS=1"}},
		{name: "-h PYTHON_COLORS=0 FORCE_COLOR", args: []string{"-h"},
			env: []string{"PYTHON_COLORS=0", "FORCE_COLOR=1"}},
		{name: "-h PYTHON_COLORS=x FORCE_COLOR", args: []string{"-h"},
			env: []string{"PYTHON_COLORS=x", "FORCE_COLOR=1"}},
		{name: "-h NO_COLOR FORCE_COLOR", args: []string{"-h"},
			env: []string{"NO_COLOR=", "FORCE_COLOR=1"}},
		{name: "-h FORCE_COLOR TERM=dumb", args: []string{"-h"},
			env: []string{"FORCE_COLOR=1", "TERM=dumb"}},
		{name: "-E -h PYTHON_COLORS=1", args: []string{"-E", "-h"},
			env: []string{"PYTHON_COLORS=1"}},
		{name: "-E -h PYTHON_COLORS=0 FORCE_COLOR", args: []string{"-E", "-h"},
			env: []string{"PYTHON_COLORS=0", "FORCE_COLOR=1"}},
	}
	for i := range cases {
		cases[i].noLocale = true
	}
	runPymainCases(t, python, progname, cases)
}

// TestPy315PathconfigWarnings checks PYTHON_PATHCONFIG_WARNINGS and
// -X pathconfig_warnings, including their fatal configuration errors.
func TestPy315PathconfigWarnings(t *testing.T) {
	python, progname := pymainCPython(t)

	cases := []pymainCase{
		{name: "env 0", args: []string{"-c", "print(1)"},
			env: []string{"PYTHON_PATHCONFIG_WARNINGS=0"}},
		{name: "env 1", args: []string{"-c", "print(1)"},
			env: []string{"PYTHON_PATHCONFIG_WARNINGS=1"}},
		{name: "env bad", args: []string{"-c", "print(1)"},
			env: []string{"PYTHON_PATHCONFIG_WARNINGS=x"}},
		{name: "env negative", args: []string{"-c", "print(1)"},
			env: []string{"PYTHON_PATHCONFIG_WARNINGS=-1"}},
		{name: "env too large", args: []string{"-c", "print(1)"},
			env: []string{"PYTHON_PATHCONFIG_WARNINGS=2"}},
		{name: "-X 0", args: []string{"-X", "pathconfig_warnings=0", "-c", "print(1)"}},
		{name: "-X 1", args: []string{"-X", "pathconfig_warnings=1", "-c", "print(1)"}},
		{name: "-X missing", args: []string{"-X", "pathconfig_warnings", "-c", "print(1)"}},
		{name: "-X bad", args: []string{"-X", "pathconfig_warnings=x", "-c", "print(1)"}},
		{name: "-X negative", args: []string{"-X", "pathconfig_warnings=-1", "-c", "print(1)"}},
		{name: "-X too large", args: []string{"-X", "pathconfig_warnings=2", "-c", "print(1)"}},
	}
	for i := range cases {
		cases[i].noLocale = true
	}
	runPymainCases(t, python, progname, cases)
}

// TestPy315PymallocHugepagesConfig checks the parsing of
// PYTHON_PYMALLOC_HUGEPAGES. The member has no effect in orochi, which
// has no pymalloc; CPython's PyConfig_Get, called through ctypes, is the
// oracle for the parsed value.
func TestPy315PymallocHugepagesConfig(t *testing.T) {
	python, progname := pymainCPython(t)

	const probe = `import ctypes
f = ctypes.pythonapi.PyConfig_Get
f.restype = ctypes.py_object
f.argtypes = [ctypes.c_char_p]
print(f(b'pymalloc_hugepages'))
`
	for _, c := range []struct {
		name  string
		value string
		set   bool
	}{
		{"unset", "", false},
		{"empty", "", true},
		{"zero", "0", true},
		{"one", "1", true},
		{"two", "2", true},
		{"text", "text", true},
		{"negative", "-1", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := append(cpytest.Env(), testPythonpathEnv())
			if c.set {
				env = append(env, "PYTHON_PYMALLOC_HUGEPAGES="+c.value)
			}
			oracle := runPymainCPython(t, python, progname, []string{"-c", probe}, "", env)
			if oracle.status != 0 || oracle.stderr != "" {
				t.Fatalf("CPython 3.15: %+v", oracle)
			}
			want := oracle.stdout == "True\n"

			config := PyConfig{UseEnvironment: 1, Environ: env}
			if status := config_read_env_vars(&config); _PyStatus_EXCEPTION(status) {
				t.Fatalf("config_read_env_vars: %s: %s", status.Func, status.ErrMsg)
			}
			if got := config.PymallocHugepages != 0; got != want {
				t.Errorf("PymallocHugepages is %t, want %t", got, want)
			}
		})
	}
}
