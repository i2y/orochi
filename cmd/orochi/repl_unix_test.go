//go:build darwin || linux

package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// A KeyboardInterrupt that ends the program ends the command by SIGINT, as
// in CPython's python3 (exit_sigint of Modules/main.c), so that a shell
// that runs it knows of the user's ^C.
func TestKeyboardInterruptEndsCommandBySIGINT(t *testing.T) {
	for _, src := range []string{
		"raise KeyboardInterrupt",
		"import os, signal, time\nos.kill(os.getpid(), signal.SIGINT)\ntime.sleep(60)",
	} {
		cmd := cpytest.Command(t, "-c", src)
		checkSIGINT(t, "python3", src, cmd.Run())
		checkSIGINT(t, "orochi", src, runCommand(t, "-I", "-c", src))
	}
	// An exit status of 130 that the program asks for is only that.
	err := runCommand(t, "-I", "-c", "raise SystemExit(130)")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 130 {
		t.Errorf("SystemExit(130): the command ended with %v, want exit status 130", err)
	}
}

func checkSIGINT(t *testing.T, who, src string, err error) {
	t.Helper()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGINT {
			return
		}
	}
	t.Errorf("%s -c %q ended with %v, want death by SIGINT", who, src, err)
}

// replDriver runs an interpreter in a pseudo-terminal of 80x24, sends it
// the keystrokes of a session one step at a time, and prints all that the
// terminal showed, as repr() lines, and the exit status. After each step it
// waits until the output has the step's marker (any output when there is
// none), the last text that the step makes, and has then been quiet for a while,
// so that the keystrokes of a step never come before the interpreter is ready for
// them.
//
// usage: driver.py EXE HOME SESSION [NAME=VALUE...]
//
// SESSION is the JSON of {"args": [...], "env": {...}, "files": {...},
// "steps": [[hex of the bytes to send, marker or null], ...]}; the
// NAME=VALUE arguments are more variables of the interpreter's environment.
const replDriver = `import fcntl, json, os, select, struct, subprocess, sys, termios, time

exe, home, session = sys.argv[1], sys.argv[2], json.loads(sys.argv[3])
extra = dict(arg.split('=', 1) for arg in sys.argv[4:])
buf = bytearray()

def pump(timeout):
    r, _, _ = select.select([master], [], [], max(timeout, 0))
    if not r:
        return False
    try:
        data = os.read(master, 65536)
    except OSError:
        return None
    if not data:
        return None
    buf.extend(data)
    return True

def settle(start, marker, submitted=False, limit=90.0):
    end = time.monotonic() + limit
    want = marker.encode() if marker is not None else b''
    while time.monotonic() < end:
        new = bytes(buf[start:])
        if submitted and want:
            # The editor redraws the line, prompt included, at every key, and
            # a terminal in canonical mode echoes the line: the next prompt
            # comes after the newline that submits the line.
            new = new[new.index(b'\n') + 1:] if b'\n' in new else b''
        if (want in new) if want else new:
            break
        if pump(end - time.monotonic()) is None:
            return
    else:
        proc.kill()
        sys.exit(f'{marker!r} does not come: {bytes(buf[start:])}')
    while pump(0.3):
        pass

for name, text in (session['files'] or {}).items():
    with open(os.path.join(home, name), 'w') as f:
        f.write(text)
master, slave = os.openpty()
fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack('HHHH', 24, 80, 0, 0))
env = {
    'PATH': '/usr/bin:/bin',
    'HOME': home,
    'TERM': 'xterm-256color',
    'PAGER': 'cat',
    'PYTHON_HISTORY': os.path.join(home, '.python_history'),
}
env.update(session['env'] or {})
env.update(extra)
proc = subprocess.Popen([exe, '-q'] + (session['args'] or []),
                        stdin=slave, stdout=slave, stderr=slave, env=env,
                        cwd=home, start_new_session=True,
                        preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0))
os.close(slave)
settle(0, '>>> ')
for data, marker in session['steps']:
    start = len(buf)
    keys = bytes.fromhex(data)
    os.write(master, keys)
    settle(start, marker, keys.endswith(b'\r'))
try:
    proc.wait(timeout=90)
except subprocess.TimeoutExpired:
    proc.kill()
    proc.wait()
while pump(0.2):
    pass
os.close(master)
for line in bytes(buf).split(b'\n'):
    print(repr(line))
print('exit', proc.returncode)
`

// replStep is a step of a session: keystrokes, and the text that the
// output has once the interpreter is done with them ("" for any output).
// After keystrokes that end with a carriage return, the text counts only
// after the newline that submits the line, because the editor redraws the
// prompt at every key and a canonical-mode terminal echoes the line.
type replStep struct{ send, marker string }

type replSession struct {
	args  []string
	env   map[string]string
	files map[string]string
	steps []replStep
}

func (s replSession) json() string {
	steps := [][]any{}
	for _, st := range s.steps {
		var marker any
		if st.marker != "" {
			marker = st.marker
		}
		steps = append(steps, []any{hex.EncodeToString([]byte(st.send)), marker})
	}
	b, err := json.Marshal(map[string]any{"args": s.args, "env": s.env, "files": s.files, "steps": steps})
	if err != nil {
		panic(err)
	}
	return string(b)
}

const prompt, more = ">>> ", "... "

// up is the key Up of the terminal in the mode of the application cursor
// keys, which the REPL turns on.
const up = "\x1bOA"

// replScenarios are sessions of the REPL of _pyrepl; a scenario of more
// than one session runs them one after the other in the same home.
var replScenarios = map[string][]replSession{
	// Multi-line input, a function, a traceback.
	"basic": {{steps: []replStep{
		{"def f(x):\r", more}, {"return x * 2\r", more}, {"\r", prompt},
		{"f(21)\r", prompt}, {"1/0\r", prompt}, {"exit\r", ""},
	}}},
	// Completion of a module, a name and an attribute.
	"complete": {{steps: []replStep{
		{"import colle\t", "ctions"}, {"\r", prompt}, {"my_value = 42\r", prompt},
		{"my_v\t", "alue"}, {"\r", prompt}, {"import sys\r", prompt},
		{"sys.maxs\t", "ize"}, {"\r", prompt}, {"exit\r", ""},
	}}},
	// ^C at the prompt, and a SIGINT of the terminal during a loop.
	"sigint": {{steps: []replStep{
		{"x = 1\x03", "KeyboardInterrupt\r\n"}, {"while print('runs') is None:\r", more}, {"while True: pass\r", more}, {"\r", "runs\r\n"},
		{"\x03", prompt}, {"x\r", prompt}, {"exit\r", ""},
	}}},
	// Bracketed paste, wide characters, and ^D.
	"paste": {{steps: []replStep{
		{"\x1b[200~def g():\n    return '\u65e5\u672c'\n\x1b[201~", ""},
		{"\r", ""}, {"\r", ""}, {"g()\r", prompt}, {"len(g())\r", prompt},
		{"\x04", ""},
	}}},
	// The history that a session writes and the next one reads.
	"history": {
		{steps: []replStep{{"hist_a = 'first'\r", prompt}, {"\x04", ""}}},
		{steps: []replStep{{up, "first"}, {"\r", prompt}, {"hist_a\r", prompt}, {"\x04", ""}}},
	},
	// help() through the pager, and ^L.
	"help": {{steps: []replStep{{"help(len)\r", prompt}, {"\x0c", prompt}, {"exit\r", ""}}}},
	// -i after a script.
	"script": {{
		args:  []string{"-i", "script.py"},
		files: map[string]string{"script.py": "a = 6 * 7\nprint('ran', a)\n"},
		steps: []replStep{{"a + 1\r", prompt}, {"exit\r", ""}},
	}},
	// PYTHONSTARTUP.
	"startup": {{
		env:   map[string]string{"PYTHONSTARTUP": "startup.py"},
		files: map[string]string{"startup.py": "b = 'from startup'\n"},
		steps: []replStep{{"b\r", prompt}, {"exit\r", ""}},
	}},
	// The basic REPL: multi-line input, a traceback, ^D.
	"basic-repl": {{env: basicEnv, files: basicFiles, steps: []replStep{
		{"def f(x):\r", more}, {"    return x * 2\r", more}, {"\r", prompt},
		{"f(21)\r", prompt}, {"1/0\r", prompt}, {"\x04", ""},
	}}},
	// ^C at the prompt of the basic REPL, after some input, and in a loop.
	"basic-sigint": {{env: basicEnv, files: basicFiles, steps: []replStep{
		{"\x03", prompt}, {"x = 1\x03", prompt}, {"while print('runs') is None:\r", more},
		{"    while True: pass\r", more}, {"\r", "runs\r\n"}, {"\x03", prompt}, {"x\r", prompt}, {"\x04", ""},
	}}},
	// input() at a terminal in the basic REPL: a line, ^C and ^D.
	"basic-input": {{env: basicEnv, files: basicFiles, steps: []replStep{
		{"input('name? ')\r", "name? "}, {"bob\r", prompt},
		{"input(print('waits') or '')\r", "waits\r\n"}, {"\x03", prompt},
		{"input(print('waits') or '')\r", "waits\r\n"}, {"\x04", prompt}, {"\x04", ""},
	}}},
}

// basicEnv and basicFiles make a session of the basic REPL
// (PYTHON_BASIC_REPL). CPython would read its lines with the readline
// module, which orochi does not have and which CPython imports before it
// adds the working directory to sys.path; a readline.py in the working
// directory, on PYTHONPATH, makes the import fail for both, so that
// CPython reads the lines as orochi does, with PyOS_StdioReadline.
var (
	basicEnv   = map[string]string{"PYTHON_BASIC_REPL": "1", "PYTHONPATH": "."}
	basicFiles = map[string]string{"readline.py": "raise ImportError('no readline')\n"}
)

// TestREPLSameAsCPython runs sessions of the REPL in a pseudo-terminal with
// CPython's python3 and with the command, and compares all that the
// terminal showed and how the sessions ended.
func TestREPLSameAsCPython(t *testing.T) {
	python := cpytest.Path(t)
	driver := filepath.Join(t.TempDir(), "driver.py")
	if err := os.WriteFile(driver, []byte(replDriver), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, sessions []replSession, exe string, extra ...string) string {
		home := t.TempDir()
		var out strings.Builder
		for _, s := range sessions {
			args := append([]string{"-I", driver, exe, home, s.json()}, extra...)
			b, err := cpytest.Child(t, python, args...).CombinedOutput()
			if err != nil {
				t.Fatalf("the driver of %s: %v\n%s", exe, err, b)
			}
			out.Write(b)
		}
		return out.String()
	}
	for name, sessions := range replScenarios {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want := run(t, sessions, python)
			got := run(t, sessions, os.Args[0], "OROCHI_TEST_MAIN=1")
			if got != want {
				t.Errorf("the terminal differs:\n%s", replDiff(got, want))
			}
		})
	}
}

// replDiff lists the lines that differ between got and want.
func replDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	var b strings.Builder
	for i := 0; i < max(len(g), len(w)); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			fmt.Fprintf(&b, "line %d:\n  got:  %s\n  want: %s\n", i+1, gl, wl)
		}
	}
	return b.String()
}
