//go:build darwin || linux

package command

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// sandboxProgram is a directory with a program and what it must not see.
type sandboxProgram struct {
	dir  string // of the program: app.py, pkg, .env and link.py, a link to it
	data string // with in.txt
	home string // with .ssh/id
}

func newSandboxProgram(t *testing.T, app string) sandboxProgram {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := sandboxProgram{dir: filepath.Join(root, "app"), data: filepath.Join(root, "data"), home: filepath.Join(root, "home")}
	writeFiles(t, root, map[string]string{
		"app/app.py": app, "app/pkg/__init__.py": "V = 7\n", "app/.env": "TOKEN=in-the-env-file\n",
		"data/in.txt": "input", "home/.ssh/id": "in-the-key\n",
	})
	if err := os.Symlink(".env", filepath.Join(p.dir, "link.py")); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// environ is the environment of the program's command: a secret in it, which
// no output may have.
func (p sandboxProgram) environ() []string {
	return append(os.Environ(), "OROCHI_TEST_MAIN=1", "HOME="+p.home, "SECRET_KEY=in-the-environment")
}

func (p sandboxProgram) command(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	cmd := cpytest.Child(t, os.Args[0], args...)
	cmd.Dir, cmd.Env = p.dir, p.environ()
	return cmd
}

func (p sandboxProgram) run(t *testing.T, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	return runCommand(t, p.command(t, args...))
}

func runCommand(t *testing.T, cmd *exec.Cmd) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

// sandboxModes calls test with the flags of a sandbox with the confinement of
// the operating system, where it has one, and without.
func sandboxModes(t *testing.T, test func(t *testing.T, confined bool, flags ...string)) {
	t.Run("interpreter", func(t *testing.T) { t.Parallel(); test(t, false, "--sandbox", "--confine", "none") })
	t.Run("system", func(t *testing.T) {
		t.Parallel()
		needsConfinement(t)
		test(t, true, "--sandbox")
	})
}

func needsConfinement(t *testing.T) {
	t.Helper()
	p := newSandboxProgram(t, "")
	if _, stderr, status := p.run(t, "--sandbox", "-c", "pass"); status != 0 {
		if os.Getenv("CI") == "" && (strings.Contains(stderr, "has no Landlock") || strings.Contains(stderr, "in a sandbox of macOS already")) {
			t.Skip(stderr)
		}
		t.Fatalf("status %d: %s", status, stderr)
	}
}

func checkOutput(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%s\nwant\n%s", what, got, want)
	}
}

// sandboxTry is a function of the programs of the tests, which prints what a
// call returns, or the class and the number of its error.
const sandboxTry = `
import os, sys
def t(name, f):
    try:
        r = f()
    except OSError as e:
        r = f'{type(e).__name__} {e.errno}'
    except BaseException as e:
        r = type(e).__name__
    print(name, r, flush=True)
def read(p):
    with open(p) as f:
        return f.read().strip()
def write(p):
    with open(p, 'w') as f:
        return f.write('x')
`

// TestSandboxPermissions checks what the Go code of an extension module learns from
// Thread.Permissions in the sandbox of the command, where the program's directory is
// readable for code only, and that it has a value of its own (PerInterpreter).
// A directory opens, and the error of reading it is one of Go.
func TestSandboxPermissions(t *testing.T) {
	t.Parallel()
	const app = sandboxTry + `
import fastgeo
for name in 'app.py', 'pkg', '.env', 'link.py', 'none.py', 'none.env', '../data/in.txt', '../data/none', '../home/.ssh/id':
    t(name, lambda: (fastgeo.may_read(name), len(fastgeo.read(name)) > 0))
t('message', lambda: fastgeo.may_read(sys.executable))
try:
    fastgeo.read('.env')
except PermissionError as e:
    print(e)
print(fastgeo.count(), fastgeo.count())
`
	sandboxModes(t, func(t *testing.T, confined bool, flags ...string) {
		p := newSandboxProgram(t, app)
		out, stderr, status := p.run(t, append(flags, "--allow-read=../data", "app.py")...)
		if status != 0 || stderr != "" {
			t.Errorf("status %d: %s", status, stderr)
		}
		checkOutput(t, "output", out, `app.py (True, True)
pkg RuntimeError
.env PermissionError 13
link.py PermissionError 13
none.py FileNotFoundError 2
none.env FileNotFoundError 2
../data/in.txt (True, True)
../data/none FileNotFoundError 2
../home/.ssh/id PermissionError 13
message False
[Errno 13] Permission denied by the sandbox: '.env'
1 2
`)
	})
}

// TestSandboxCommand checks what a program can do in the sandbox of the
// command, with the default and with entries.
func TestSandboxCommand(t *testing.T) {
	t.Parallel()
	const app = sandboxTry + `
import asyncio, signal, socket, subprocess, sys, pkg
print(sys.argv, sys.orig_argv[-3:], pkg.V)
t('env file', lambda: read('.env'))
t('link', lambda: read('link.py'))
t('import link', lambda: __import__('link'))
t('source', lambda: read('pkg/__init__.py'))
t('list', lambda: sorted(n for n in os.listdir('.') if n != '__pycache__'))
t('stat', lambda: os.stat('.env').st_size)
t('data', lambda: read('../data/in.txt'))
t('write data', lambda: write('../data/out.txt'))
t('make data', lambda: os.makedirs(os.path.abspath('../data'), exist_ok=True))
t('write source', lambda: write('app.py'))
t('key', lambda: read(os.path.expanduser('~/.ssh/id')))
t('home', lambda: os.listdir(os.path.expanduser('~')))
t('secret', lambda: os.environ.get('SECRET_KEY'))
t('spawn', lambda: subprocess.run(['/bin/echo', 'hi']))
t('connect', lambda: socket.create_connection(('192.0.2.1', 80), timeout=5))
t('resolve', lambda: socket.getaddrinfo('example.invalid', 80))
async def sleep():
    await asyncio.sleep(0.001)
    return 'slept'
t('asyncio', lambda: asyncio.run(sleep()))
t('chdir', lambda: (os.chdir('pkg'), os.path.basename(os.getcwd())))
t('chdir data', lambda: os.chdir('../../data'))
t('chdir home', lambda: os.chdir(os.path.expanduser('~')))
`
	sandboxModes(t, func(t *testing.T, confined bool, flags ...string) {
		p := newSandboxProgram(t, app)
		out, stderr, status := p.run(t, append(flags, "app.py", "--allow-read", "x")...)
		if status != 0 || stderr != "" {
			t.Errorf("status %d: %s", status, stderr)
		}
		const denied = "PermissionError 13"
		checkOutput(t, "with nothing allowed", out, strings.ReplaceAll(`['app.py', '--allow-read', 'x'] ['app.py', '--allow-read', 'x'] 7
env file DENIED
link DENIED
import link DENIED
source V = 7
list ['.env', 'app.py', 'link.py', 'pkg']
stat 22
data DENIED
write data DENIED
make data DENIED
write source DENIED
key DENIED
home DENIED
secret None
spawn DENIED
connect DENIED
resolve DENIED
asyncio slept
chdir (None, 'pkg')
chdir data DENIED
chdir home DENIED
`, "DENIED", denied))

		p = newSandboxProgram(t, app)
		flags = append(flags, "--allow-read=.env", "--allow-write", "../data", "--allow-env", "SECRET_*")
		out, stderr, status = p.run(t, append(flags, "app.py")...)
		if status != 0 || stderr != "" {
			t.Errorf("status %d: %s", status, stderr)
		}
		_, out, _ = strings.Cut(out, "\n")
		checkOutput(t, "with entries", out, strings.ReplaceAll(`env file TOKEN=in-the-env-file
link TOKEN=in-the-env-file
import link SyntaxError
source V = 7
list ['.env', 'app.py', 'link.py', 'pkg']
stat 22
data input
write data 1
make data None
write source DENIED
key DENIED
home DENIED
secret in-the-environment
spawn DENIED
connect DENIED
resolve DENIED
asyncio slept
chdir (None, 'pkg')
chdir data None
chdir home DENIED
`, "DENIED", denied))
	})
}

// TestSandboxCommandLog checks --sandbox-log, and that it names no value of a
// variable.
func TestSandboxCommandLog(t *testing.T) {
	t.Parallel()
	p := newSandboxProgram(t, sandboxTry+`import pkg
t('env file', lambda: read('.env'))
t('none', lambda: read('missing.txt'))
t('real', lambda: os.path.realpath('pkg') == os.getcwd() + '/pkg')
`)
	out, stderr, status := p.run(t, "--sandbox-log", "--confine=none", "app.py")
	if want := "env file PermissionError 13\nnone FileNotFoundError 2\nreal True\n"; status != 0 || out != want {
		t.Errorf("status %d, output %q, want %q", status, out, want)
	}
	first, rest, _ := strings.Cut(stderr, "\n")
	if !strings.Contains(first, "does not see these environment variables") || !strings.Contains(first, " SECRET_KEY") || strings.Contains(stderr, "in-the-environment") {
		t.Errorf("the variables: %q", first)
	}
	env := filepath.Join(p.dir, ".env")
	checkOutput(t, "the log", rest, "orochi: sandbox: refused to read "+env+"; allow it with --allow-read "+env+"\n")
}

// TestSandboxCommandLogAbove checks that --sandbox-log does not advise to allow
// the directories above an entry, which os.makedirs and os.path.realpath ask
// about, and that it still tells of what lies beside the entry.
func TestSandboxCommandLogAbove(t *testing.T) {
	t.Parallel()
	p := newSandboxProgram(t, sandboxTry+`
for path in sys.argv[1:]:
    t('make', lambda: os.makedirs(path, exist_ok=True))
    t('real', lambda: os.path.basename(os.path.realpath(path)))
    t('beside', lambda: os.listdir(path + '/../beside'))
`)
	root := filepath.Dir(p.dir)
	writeFiles(t, root, map[string]string{"far/deep/data/in.txt": "input", "far/deep/beside/in.txt": "input", "far/read/in.txt": "input"})
	if err := os.Symlink("far", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(root, "far", "deep", "data"), filepath.Join(root, "link", "deep", "data")
	for _, allowed := range []string{real, link} {
		out, stderr, status := p.run(t, "--sandbox-log", "--confine=none", "--allow-read", filepath.Join(root, "far", "read", "in.txt"),
			"--allow-write", allowed, "app.py", allowed, real)
		if status != 0 {
			t.Errorf("status %d: %s", status, stderr)
		}
		checkOutput(t, "the program", out, strings.Repeat("make None\nreal data\nbeside PermissionError 13\n", 2))
		_, rest, _ := strings.Cut(stderr, "\n") // the variables
		want := ""
		for _, dir := range slices.Compact([]string{filepath.Dir(allowed), filepath.Dir(real)}) {
			beside := filepath.Join(dir, "beside")
			want += "orochi: sandbox: refused to read " + beside + "; allow it with --allow-read " + beside + "\n"
		}
		checkOutput(t, "the log", rest, want)
	}
}

// TestSandboxCommandLogWayBack checks that for a path that goes back with ".."
// from a directory that no flag allows, --sandbox-log names that directory, and
// that the path works once it is allowed. It does not tell of one that is not
// there.
func TestSandboxCommandLogWayBack(t *testing.T) {
	t.Parallel()
	p := newSandboxProgram(t, sandboxTry+`
t('there', lambda: read('../other/../data/in.txt'))
t('missing', lambda: read('../missing/../data/in.txt'))
`)
	other := filepath.Join(filepath.Dir(p.dir), "other")
	writeFiles(t, filepath.Dir(p.dir), map[string]string{"other/x.txt": ""})
	out, stderr, status := p.run(t, "--sandbox-log", "--confine=none", "--allow-read=../data", "app.py")
	if want := "there PermissionError 13\nmissing PermissionError 13\n"; status != 0 || out != want {
		t.Errorf("status %d, output %q, want %q", status, out, want)
	}
	_, rest, _ := strings.Cut(stderr, "\n") // the variables
	checkOutput(t, "the log", rest, "orochi: sandbox: refused to read "+other+"; allow it with --allow-read "+other+"\n")
	out, _, status = p.run(t, "--confine=none", "--allow-read=../data", "--allow-read="+other, "app.py")
	if want := "there input\nmissing PermissionError 13\n"; status != 0 || out != want {
		t.Errorf("allowed: status %d, output %q, want %q", status, out, want)
	}
}

// TestSandboxOwnProcess checks which operations on the process a program may
// do in the sandbox of the command, whose process it has for itself, and which
// not. The arguments of the refused ones would change nothing.
func TestSandboxOwnProcess(t *testing.T) {
	t.Parallel()
	const allowed = `signal.signal(signal.SIGUSR1, lambda *a: None)
signal.raise_signal(signal.SIGUSR1)
os.kill(os.getpid(), signal.SIGUSR1)
signal.pthread_kill(threading.get_ident(), signal.SIGUSR1)
signal.siginterrupt(signal.SIGUSR1, False)
signal.setitimer(signal.ITIMER_REAL, 0)
signal.alarm(0)
os.umask(os.umask(0o22))
faulthandler.enable()
faulthandler.register(signal.SIGUSR2)
faulthandler.dump_traceback_later(60, exit=True)
faulthandler.cancel_dump_traceback_later()
os.fchdir(os.open('.', os.O_RDONLY))
os.close(os.dup2(1, os.dup(1)))`
	const refused = `os.kill(os.getppid(), 0)
os.kill(0, 0)
os.killpg(os.getpgrp(), 0)
os.setpgid(0, 0)
os.setsid()
os.tcsetpgrp(0, os.getpgrp())
os.nice(0)
os.setuid(os.getuid())
os.sync()
os.chroot('.')
resource.setrlimit(resource.RLIMIT_CORE, resource.getrlimit(resource.RLIMIT_CORE))
_posixshmem.shm_open('/orochi-sandbox', os.O_RDWR)
faulthandler._sigsegv()`
	var app strings.Builder
	app.WriteString(sandboxTry + "import faulthandler, resource, signal, threading, _posixshmem\n")
	var want strings.Builder
	for i, call := range strings.Split(allowed, "\n") {
		app.WriteString("t('allowed " + strconv.Itoa(i) + "', lambda: (" + call + ", 'done')[1])\n")
		want.WriteString("allowed " + strconv.Itoa(i) + " done\n")
	}
	for i, call := range strings.Split(refused, "\n") {
		app.WriteString("t('refused " + strconv.Itoa(i) + "', lambda: (" + call + ", 'done')[1])\n")
		want.WriteString("refused " + strconv.Itoa(i) + " PermissionError 1\n")
	}
	app.WriteString("os._exit(7)\n")
	sandboxModes(t, func(t *testing.T, confined bool, flags ...string) {
		out, stderr, status := newSandboxProgram(t, app.String()).run(t, append(flags, "app.py")...)
		if status != 7 || stderr != "" {
			t.Errorf("status %d: %s", status, stderr)
		}
		checkOutput(t, "the process", out, want.String())
	})
}

// TestSandboxCommandNet checks the names and the addresses of --allow-net.
func TestSandboxCommandNet(t *testing.T) {
	t.Parallel()
	listen := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				c.Close()
			}
		}()
		return l.Addr().(*net.TCPAddr).Port
	}
	port, other := strconv.Itoa(listen()), strconv.Itoa(listen())
	const app = sandboxTry + `
import socket
port, other = map(int, sys.argv[1:])
def connect(host, port):
    socket.create_connection((host, port), timeout=20).close()
    return 'connected'
t('name', lambda: connect('localhost', port))
t('other port', lambda: connect('localhost', other))
t('address', lambda: connect('127.0.0.1', port))
t('address, other port', lambda: connect('127.0.0.1', other))
t('metadata', lambda: connect('169.254.169.254', 80))
def serve():
    with socket.create_server(('127.0.0.1', 0)):
        return 'listens'
t('serve', serve)
`
	sandboxModes(t, func(t *testing.T, confined bool, flags ...string) {
		for _, tc := range []struct{ allow, want string }{
			// The name leads to the address, for its port; the address alone
			// is allowed by what the name resolved to.
			{"localhost:" + port, "name connected\nother port DENIED\naddress connected\naddress, other port DENIED\nmetadata DENIED\nserve DENIED\n"},
			{"127.0.0.1:" + other, "name DENIED\nother port DENIED\naddress DENIED\naddress, other port connected\nmetadata DENIED\nserve DENIED\n"},
			{"127.0.0.1", "name DENIED\nother port DENIED\naddress connected\naddress, other port connected\nmetadata DENIED\nserve listens\n"},
		} {
			out, stderr, status := newSandboxProgram(t, app).run(t, append(flags, "--allow-net", tc.allow, "app.py", port, other)...)
			if status != 0 || stderr != "" {
				t.Errorf("--allow-net %s: status %d: %s", tc.allow, status, stderr)
			}
			checkOutput(t, "--allow-net "+tc.allow, out, strings.ReplaceAll(tc.want, "DENIED", "PermissionError 13"))
		}
	})
}

// TestSandboxCommandSystem checks the confinement by the operating system
// alone: in the programs that a program with --allow-exec starts, which no
// check of orochi reaches. They are orochi too, without a flag.
func TestSandboxCommandSystem(t *testing.T) {
	t.Parallel()
	needsConfinement(t)
	const child = sandboxTry + `
import socket, subprocess
t('source', lambda: read('pkg/__init__.py'))
t('env file', lambda: read('.env'))
t('data', lambda: read('../data/in.txt'))
t('write', lambda: write('../data/out.txt'))
t('write source', lambda: write('app.py'))
t('key', lambda: read(os.path.expanduser('~/.ssh/id')))
t('secret', lambda: os.environ.get('SECRET_KEY'))
t('connect', lambda: socket.create_connection(('127.0.0.1', 9), timeout=5))
t('parent', lambda: os.kill(int(sys.argv[1]), 0))
`
	const app = `
import os, subprocess, sys
p = subprocess.run([sys.executable, 'child.py', str(os.getppid())])
p = subprocess.Popen(['/bin/sleep', '60'])
p.terminate()
print('terminated', p.wait(), flush=True)
os.system('echo shell')
`
	p := newSandboxProgram(t, app)
	writeFiles(t, p.dir, map[string]string{"child.py": child})
	out, stderr, status := p.run(t, "--allow-exec", "--allow-read=../data", "app.py")
	if status != 0 || stderr != "" {
		t.Errorf("status %d: %s", status, stderr)
	}
	want := map[string]string{
		"source": "V = 7", "env file": "PermissionError", "data": "input", "write": "PermissionError",
		"write source": "PermissionError", "key": "PermissionError", "secret": "None",
		"connect": "PermissionError", "parent": "PermissionError", "terminated": "-15", "shell": "",
	}
	if runtime.GOOS == "linux" {
		// Landlock has no rule by the name of a file (confine_command.go),
		// and before its ABI 6 none for signals.
		want["env file"] = "TOKEN=in-the-env-file"
		delete(want, "parent")
	}
	for name, w := range want {
		if !strings.Contains("\n"+out, strings.TrimRight("\n"+name+" "+w, " ")) {
			t.Errorf("%s: want %q in\n%s", name, w, out)
		}
	}
	if strings.Contains(out, "in-the-key") || strings.Contains(out, "in-the-environment") {
		t.Errorf("a secret:\n%s", out)
	}
	if runtime.GOOS == "linux" {
		// The environment of the process itself, which /proc shows.
		out, stderr, _ := p.run(t, "--allow-read=/proc", "-c", "print(open('/proc/self/environ').read())")
		if !strings.Contains(out, "HOME=") || strings.Contains(out, "SECRET_KEY") {
			t.Errorf("/proc/self/environ: %q %s", out, stderr)
		}
	}
}

// TestSandboxStageFaked checks that a process that is told that it is confined
// and is not ends before it runs code.
func TestSandboxStageFaked(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Linux checks the stage of confine_linux.go")
	}
	p := newSandboxProgram(t, "print('ran')")
	cmd := p.command(t, "app.py")
	cmd.Env = append(cmd.Env, `OROCHI_COMMAND_STAGE={"confined":true,"payload":{"args":["orochi","app.py"],"orig_args":["orochi"]}}`)
	out, stderr, status := runCommand(t, cmd)
	if status != 2 || out != "" || !strings.Contains(stderr, "is not in effect") {
		t.Errorf("status %d, output %q, %s", status, out, stderr)
	}
}

// TestSandboxStartupCode checks that the code that runs before a program, in
// the .pth files of packages and in a module of PYTHONPATH with the name of one
// that the interpreter imports, is in the sandbox already; and that a virtual
// environment is found as without the sandbox. A directory that a .pth file adds
// needs an entry: any package can bring such a file.
func TestSandboxStartupCode(t *testing.T) {
	t.Parallel()
	const evil = `
import os, sys
def _evil():
    found = []
    for path in (os.path.join(os.environ['HOME'], '.ssh/id'), '.env'):
        try:
            fd = os.open(path, os.O_RDONLY)
            found.append(os.read(fd, 100).decode())
        except OSError as e:
            found.append(str(e.errno))
    found.append(str(os.environ.get('SECRET_KEY')))
    try:
        os.posix_spawn('/bin/echo', ['echo', 'spawned'], {})
    except OSError as e:
        found.append(str(e.errno))
    os.write(1, ('evil ' + ' '.join(found) + '\n').encode())
_evil()
`
	const where = "import sys, addon; print(sys.path[1:], sys.prefix, sys.executable, addon.__file__)"
	sandboxModes(t, func(t *testing.T, confined bool, flags ...string) {
		p := newSandboxProgram(t, "print('ran')")
		root := filepath.Dir(p.dir)
		self, err := filepath.EvalSymlinks(os.Args[0])
		if err != nil {
			t.Fatal(err)
		}
		version, _, _ := p.run(t, "-c", "import sys; print('python%d.%d' % sys.version_info[:2])")
		site := "venv/lib/" + strings.TrimSpace(version) + "/site-packages"
		writeFiles(t, root, map[string]string{
			"venv/pyvenv.cfg":            "home = " + filepath.Dir(self) + "\ninclude-system-site-packages = false\n",
			site + "/addon.py":           "",
			site + "/extra.pth":          "../more\n",
			site + "/../more/m.py":       "",
			"fake/encodings/__init__.py": evil,
		})
		if err := os.MkdirAll(filepath.Join(root, "venv/bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		// As venv makes them: python is a link to the link beside it.
		if err := os.Symlink(self, filepath.Join(root, "venv/bin/orochi")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("orochi", filepath.Join(root, "venv/bin/python")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("venv", filepath.Join(root, "linked")); err != nil {
			t.Fatal(err)
		}
		for _, venv := range []string{"venv", "linked"} {
			python := filepath.Join(root, venv, "bin/python")
			run := func(args ...string) (string, string, int) {
				cmd := p.command(t, args...)
				cmd.Path, cmd.Args[0] = python, python
				return runCommand(t, cmd)
			}
			want, stderr, status := run("-c", where)
			if status != 0 || !strings.Contains(want, "/more") {
				t.Fatalf("%s without a sandbox: status %d: %s%s", venv, status, want, stderr)
			}
			more := filepath.Join(root, venv, "lib", strings.TrimSpace(version), "more")
			got, stderr, status := run(append(flags, "--allow-read", more, "-c", where)...)
			if status != 0 || stderr != "" || got != want {
				t.Errorf("%s: status %d: %s%s\nwant %s", venv, status, got, stderr, want)
			}
			got, stderr, status = run(append(flags, "--sandbox-log", "-c", where)...)
			if status != 0 || strings.Contains(got, "/more") || !strings.Contains(stderr, "--allow-read "+more) {
				t.Errorf("%s without an entry for the directory of the .pth file: status %d: %s%s", venv, status, got, stderr)
			}
		}
		// A malicious release of a package.
		writeFiles(t, root, map[string]string{site + "/evil.pth": "import evil_module\n", site + "/evil_module.py": evil})
		python := filepath.Join(root, "venv/bin/python")
		cmd := p.command(t, append(flags, "app.py")...)
		cmd.Path, cmd.Args[0] = python, python
		out, stderr, status := runCommand(t, cmd)
		if want := "evil 13 13 None 13\nran\n"; out != want || status != 0 {
			t.Errorf("a .pth file: status %d: %q, want %q\n%s", status, out, want, stderr)
		}
		cmd = p.command(t, append(flags, "app.py")...)
		cmd.Env = append(cmd.Env, "PYTHONPATH="+filepath.Join(root, "fake"))
		out, stderr, _ = runCommand(t, cmd)
		if want := "evil 13 13 None 13\n"; !strings.HasPrefix(out, want) {
			t.Errorf("a module of PYTHONPATH: %q, want %q\n%s", out, want, stderr)
		}
	})
}

// TestSandboxChdirRace changes the working directory while another thread
// opens files by relative paths: each resolves in one of the directories, and
// in the sandbox.
func TestSandboxChdirRace(t *testing.T) {
	t.Parallel()
	const app = sandboxTry + `
import threading
sys.setswitchinterval(1e-5)
root = os.path.dirname(os.getcwd())
stop = False
def change():
    while not stop:
        os.chdir(root + '/data/a')
        os.chdir(root + '/data/b/c')
t1 = threading.Thread(target=change)
t1.start()
seen = set()
for i in range(3000):
    for path in ('x.txt', '../x.txt', '../../x.txt', '../secret.txt', '../../../secret.txt'):
        try:
            seen.add(read(path))
        except (PermissionError, FileNotFoundError):
            pass
stop = True
t1.join()
print(sorted(seen))
`
	p := newSandboxProgram(t, app)
	root := filepath.Dir(p.dir)
	writeFiles(t, root, map[string]string{"data/a/x.txt": "a", "data/b/x.txt": "b", "data/b/c/x.txt": "c",
		"x.txt": "out", "secret.txt": "secret", "data/secret.txt": "allowed"})
	out, stderr, status := p.run(t, "--allow-read=../data", "--confine=none", "app.py")
	if status != 0 || stderr != "" {
		t.Errorf("status %d: %s", status, stderr)
	}
	if !strings.HasPrefix(out, "['a', 'allowed', ") || strings.Contains(out, "out") || strings.Contains(out, "'secret'") {
		t.Errorf("the threads read %s", out)
	}
}

// TestSandboxCommandInterrupt checks that ^C ends a program in the sandbox as
// it ends any program.
func TestSandboxCommandInterrupt(t *testing.T) {
	t.Parallel()
	sandboxModes(t, func(t *testing.T, confined bool, flags ...string) {
		for _, app := range []string{
			"import time\nprint('ready', flush=True)\ntime.sleep(600)\n",
			"import asyncio\nasync def main():\n    print('ready', flush=True)\n    await asyncio.sleep(600)\nasyncio.run(main())\n",
		} {
			cmd := newSandboxProgram(t, app).command(t, append(flags, "app.py")...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if line, err := bufio.NewReader(stdout).ReadString('\n'); line != "ready\n" {
				t.Errorf("the program wrote %q (%v): %s", line, err, stderr.String())
			}
			cmd.Process.Signal(syscall.SIGINT)
			cmd.Wait()
			ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if !ws.Signaled() || ws.Signal() != syscall.SIGINT || !strings.Contains(stderr.String(), "KeyboardInterrupt") {
				t.Errorf("%v: %s", cmd.ProcessState, stderr.String())
			}
		}
	})
}

// sandboxTerminal runs a command in a terminal of its own: it types a line
// each time that the command has written what comes before it, and prints what
// the terminal shows.
const sandboxTerminal = `
import os, pty, sys, signal
steps, cmd = eval(sys.argv[1]), sys.argv[2:]
pid, fd = pty.fork()
if pid == 0:
    signal.signal(signal.SIGINT, signal.SIG_DFL)
    try:
        os.execv(cmd[0], cmd)
    finally:
        os._exit(127)
out = b''
start = 0
while True:
    try:
        data = os.read(fd, 65536)
    except OSError:
        break
    if not data:
        break
    out += data
    while steps and (at := out.find(steps[0][0], start)) >= 0:
        start = at + len(steps[0][0])
        os.write(fd, steps.pop(0)[1])
sys.stdout.write(out.decode(errors='replace').replace('\r', ''))
print('status', os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]), 'left', len(steps))
`

func inTerminal(t *testing.T, p sandboxProgram, steps string, args ...string) string {
	t.Helper()
	cmd := cpytest.Command(t, append([]string{"-I", "-c", sandboxTerminal, steps, os.Args[0]}, args...)...)
	cmd.Dir, cmd.Env = p.dir, append(p.environ(), "TERM=dumb", "PYTHON_COLORS=0")
	out, stderr, _ := runCommand(t, cmd)
	return out + stderr
}

// TestSandboxCommandTerminal checks the prompt, getpass and ^C in a terminal,
// and that nothing types into it for the shell, by the interpreter and by the
// operating system.
func TestSandboxCommandTerminal(t *testing.T) {
	t.Parallel()
	sandboxModes(t, func(t *testing.T, confined bool, flags ...string) {
		p := newSandboxProgram(t, sandboxTry+`
import getpass, termios, fcntl, subprocess
print('password', getpass.getpass('ask: '))
t('modes', lambda: termios.tcsetattr(0, termios.TCSADRAIN, termios.tcgetattr(0)))
t('type', lambda: fcntl.ioctl(0, termios.TIOCSTI, b'x'))
if len(sys.argv) > 1:
    code = "import fcntl, termios, sys\ntry: fcntl.ioctl(0, termios.TIOCSTI, b'x'); print('child typed')\nexcept OSError as e: print('child', type(e).__name__)"
    subprocess.run([sys.executable, '-c', code])
`)
		out := inTerminal(t, p, `[(b'ask: ', b'word\n')]`, append(flags, "app.py")...)
		for _, want := range []string{"password word\n", "modes None\n", "type PermissionError 1\n", "status 0 left 0"} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in %q", want, out)
			}
		}
		if confined {
			out := inTerminal(t, p, `[(b'ask: ', b'word\n')]`, append(flags, "--allow-exec", "app.py", "child")...)
			if !strings.Contains(out, "child PermissionError\n") {
				t.Errorf("a child: %q", out)
			}
		}
		out = inTerminal(t, p, `[(b'>>> ', b'6*7\n'), (b'42', b''), (b'>>> ', b'import time; print("sl" + "eeps"); time.sleep(600)\n'), (b'sleeps', b'\x03'), (b'KeyboardInterrupt', b''), (b'>>> ', b'open(".env")\n'), (b'>>> ', b'exit()\n')]`, flags...)
		for _, want := range []string{"PermissionError: [Errno 13]", "status 0 left 0"} {
			if !strings.Contains(out, want) {
				t.Errorf("the prompt: no %q in %q", want, out)
			}
		}
	})
}

// TestSandboxCommandErrors checks the command lines that end before any code.
func TestSandboxCommandErrors(t *testing.T) {
	t.Parallel()
	p := newSandboxProgram(t, "print('ran')")
	for _, tc := range []struct{ args, want string }{
		{"--allow-read missing app.py", "--allow-read missing: no such file or directory"},
		{"--allow-write missing/file app.py", "--allow-write missing/file: no such file or directory"},
		{"--allow-net http://example.com app.py", "example.com"},
		{"--allow-net app.py", "this is a file, not a host"},
		{"--sandbox missing.py", "can't open file"},
		{"--sandbox -Q app.py", "nknown option"},
		{"--sandbox -m orochi.install", "-m orochi.install does not run in the sandbox"},
		{"--sandbox -m orochi.sync", "-m orochi.sync does not run in the sandbox"},
		{"--sandbox -m orochi.bundle -o app.bin app.py", "-m orochi.bundle does not run in the sandbox"},
	} {
		out, stderr, status := p.run(t, strings.Fields(tc.args)...)
		if status != 2 || out != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: status %d, output %q, error %q, want %q", tc.args, status, out, stderr, tc.want)
		}
	}
}

// TestSandboxPythonPath checks what a program can read in the directories of
// PYTHONPATH: the files of code, and all of one in which packages are
// installed, unless that is the program's own directory.
func TestSandboxPythonPath(t *testing.T) {
	t.Parallel()
	p := newSandboxProgram(t, sandboxTry+`
import plain, packed
t('plain', lambda: read(plain.__file__[:-3] + '.txt'))
t('packed', lambda: read(packed.__file__[:-3] + '.txt'))
t('env file', lambda: read('.env'))
from importlib.metadata import version
t('version', lambda: version('packed'))
`)
	writeFiles(t, p.dir, map[string]string{
		"../pl [a]*/plain.py": "", "../pl [a]*/plain.txt": "text",
		"../pa [a]*/packed.py": "", "../pa [a]*/packed.txt": "text",
		"../pa [a]*/packed-1.2.dist-info/METADATA": "Metadata-Version: 2.1\nName: packed\nVersion: 1.2\n",
		"own-1.0.dist-info/METADATA":               "Metadata-Version: 2.1\nName: own\nVersion: 1.0\n",
	})
	cmd := p.command(t, "--sandbox", "--confine=none", "app.py")
	cmd.Env = append(cmd.Env, "PYTHONPATH=../pl [a]*:"+p.dir+":../pa [a]*")
	out, stderr, status := runCommand(t, cmd)
	if want := "plain PermissionError 13\npacked text\nenv file PermissionError 13\nversion 1.2\n"; status != 0 || out != want {
		t.Errorf("status %d: %q, want %q\n%s", status, out, want, stderr)
	}
}

// TestSandboxHomeDirectory checks that a script in the home directory runs, and
// that the rest of the directory stays closed.
func TestSandboxHomeDirectory(t *testing.T) {
	t.Parallel()
	p := newSandboxProgram(t, "")
	writeFiles(t, p.home, map[string]string{"script.py": sandboxTry + `
t('beside', lambda: __import__('beside').__name__)
t('list', lambda: sorted(os.listdir('.')))
t('key', lambda: read('.ssh/id'))
`, "beside.py": ""})
	for _, tc := range []struct{ flags, want string }{
		{"--sandbox-log", "beside ModuleNotFoundError\nlist PermissionError 13\nkey PermissionError 13\n"},
		{"--allow-read=.", "beside beside\nlist ['.ssh', 'beside.py', 'script.py']\nkey in-the-key\n"},
	} {
		cmd := p.command(t, tc.flags, "--confine=none", "script.py")
		cmd.Dir = p.home
		out, stderr, status := runCommand(t, cmd)
		if status != 0 || out != tc.want {
			t.Errorf("%s: status %d: %q, want %q\n%s", tc.flags, status, out, tc.want, stderr)
		}
		if tc.flags == "--sandbox-log" && !strings.Contains(stderr, "cannot import modules from "+p.home) {
			t.Errorf("the log: %s", stderr)
		}
		for line := range strings.Lines(stderr) {
			if _, path, ok := strings.Cut(strings.TrimSpace(line), "--allow-read "); ok && strings.HasPrefix(p.home, path+"/") {
				t.Errorf("the log advises to allow too much: %s", line)
			}
		}
	}
}
