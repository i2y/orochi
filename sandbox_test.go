package orochi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// sandboxPrelude defines t(label, f, *args), which prints the label and
// either "ok" and the repr of f's result, or the name of the exception f
// raised and its errno.
const sandboxPrelude = `
import os, sys
def t(label, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except BaseException as e:
        errno = getattr(e, 'errno', None)
        if errno is None:
            print(label + ':', type(e).__name__)
        else:
            print(label + ':', type(e).__name__, errno)
    else:
        print(label + ':', 'ok', repr(r)[:60])
`

// testLib is the standard library of the test interpreters.
func testLib(t testing.TB) string {
	lib, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib"))
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

// runSandboxed runs code after sandboxPrelude in a new interpreter with the
// sandbox sb (to which it adds the standard library as a Read entry) and
// returns what it printed. vars are the Python variables to define first,
// as strings.
func runSandboxed(t *testing.T, sb Sandbox, configure func(*Options), vars map[string]string, code string) string {
	t.Helper()
	sb.Read = append([]string{testLib(t)}, sb.Read...)
	it := startTestInterpreter(t, func(o *Options) {
		o.Sandbox = &sb
		if configure != nil {
			configure(o)
		}
	})
	var defs strings.Builder
	for k, v := range vars {
		fmt.Fprintf(&defs, "%s = %s\n", k, pyStr(v))
	}
	err := it.Exec(context.Background(), sandboxPrelude+defs.String()+code+"\nsys.stdout.flush()\n")
	if cerr := it.Close(); cerr != nil && err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatalf("%v\nstdout:\n%s\nstderr:\n%s", err, it.stdout.String(), it.stderr.String())
	}
	return it.stdout.String()
}

// pyStr returns s as a Python str literal.
func pyStr(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`).Replace(s) + "'"
}

// checkLines compares the lines that got and want have, ignoring the
// indentation of want.
func checkLines(t *testing.T, got, want string) {
	t.Helper()
	var w []string
	for _, line := range strings.Split(strings.TrimSpace(want), "\n") {
		w = append(w, strings.TrimSpace(line))
	}
	g := strings.Split(strings.TrimSpace(got), "\n")
	for i := 0; i < max(len(g), len(w)); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			t.Errorf("line %d:\n got  %q\n want %q", i+1, gl, wl)
		}
	}
}

// sandboxDirs makes, in a temporary directory, the directories ro (with
// a.txt, which holds "hello"), rw and out (with secret), and returns their
// paths.
func sandboxDirs(t *testing.T) (ro, rw, out string) {
	t.Helper()
	dir := t.TempDir()
	ro, rw, out = filepath.Join(dir, "ro"), filepath.Join(dir, "rw"), filepath.Join(dir, "out")
	for _, d := range []string{ro, rw, out} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ro, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "secret"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	return ro, rw, out
}

// TestSandboxNew checks the errors of New for a sandbox it cannot make.
func TestSandboxNew(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, sb := range []Sandbox{
		{Read: []string{missing}},
		{Write: []string{missing}},
		{Net: []string{"exa mple.com"}},
		{Net: []string{"example.com:0"}},
		{Net: []string{"10.0.0.0/33"}},
	} {
		it, err := tryStartTestInterpreter(func(o *Options) {
			s := sb
			o.Sandbox = &s
		})
		if err == nil {
			it.Close()
			t.Errorf("New with %+v succeeded", sb)
		}
	}
	if runtime.GOOS == "windows" {
		_, err := tryStartTestInterpreter(func(o *Options) { o.Sandbox = &Sandbox{} })
		if err == nil {
			t.Error("New with a sandbox succeeded on windows")
		}
	}
}

// TestSandboxFiles checks the rules of the files.
func TestSandboxFiles(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	for _, l := range [][2]string{
		{filepath.Join(out, "secret"), filepath.Join(rw, "abs-out")},
		{filepath.Join(ro, "a.txt"), filepath.Join(rw, "abs-ro")},
		{"../ro/a.txt", filepath.Join(rw, "rel-ro")},
		{"../out/secret", filepath.Join(rw, "rel-out")},
		{"missing", filepath.Join(rw, "dangling")},
	} {
		if err := os.Symlink(l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, nil,
		map[string]string{"RO": ro, "RW": rw, "OUT": out}, `
t('read', lambda: open(RO + '/a.txt').read())
t('read missing', lambda: open(RO + '/missing'))
t('read out', lambda: open(OUT + '/secret'))
t('read etc', lambda: open('/etc/hosts'))
t('write ro', lambda: open(RO + '/b.txt', 'w'))
t('append ro', lambda: open(RO + '/a.txt', 'a'))
t('rdwr ro', os.open, RO + '/a.txt', os.O_RDWR)
t('trunc ro', os.open, RO + '/a.txt', os.O_RDONLY | os.O_TRUNC)
def write(path, data):
    with open(path, 'w') as f:
        return f.write(data)
t('write rw', write, RW + '/b.txt', 'data')
t('read rw', lambda: open(RW + '/b.txt').read())
t('excl rw', os.open, RW + '/b.txt', os.O_WRONLY | os.O_CREAT | os.O_EXCL)
t('stat out', os.stat, OUT + '/secret')
t('lstat out', os.lstat, OUT)
t('exists out', os.path.exists, OUT + '/secret')
t('exists missing', os.path.exists, RW + '/missing')
t('isdir ro', os.path.isdir, RO)
t('listdir out', os.listdir, OUT)
t('listdir ro', os.listdir, RO)
t('scandir ro', lambda: [(e.name, e.is_file(), e.stat().st_size) for e in os.scandir(RO)])
t('abs-out', lambda: open(RW + '/abs-out').read())
t('abs-ro', lambda: open(RW + '/abs-ro').read())
t('abs-ro write', lambda: open(RW + '/abs-ro', 'w'))
t('rel-ro', lambda: open(RW + '/rel-ro').read())
t('rel-out', lambda: open(RW + '/rel-out').read())
t('stat rel-out', os.stat, RW + '/rel-out')
t('lstat rel-out', lambda: os.lstat(RW + '/rel-out').st_size > 0)
t('readlink rel-out', os.readlink, RW + '/rel-out')
t('dangling create', lambda: open(RW + '/dangling', 'w').close())
t('dangling target', os.path.exists, RW + '/missing')
t('dotdot ro', lambda: open(RW + '/../ro/a.txt').read())
t('dotdot out', lambda: open(RW + '/../out/secret'))
t('dotdot root', lambda: open(RW + '/../../../../../../../../../etc/hosts'))
t('devnull', lambda: open(os.devnull, 'w').write('x'))
t('devnull read', lambda: open(os.devnull).read())
t('dev', lambda: open('/dev/zero', 'rb'))
t('dev fd', lambda: open('/dev/fd/0'))
t('access R', os.access, RO + '/a.txt', os.R_OK)
t('access W ro', os.access, RO + '/a.txt', os.W_OK)
t('access W rw', os.access, RW + '/b.txt', os.W_OK)
t('access out', os.access, OUT + '/secret', os.F_OK)
t('mkdir', os.mkdir, RW + '/d')
t('mkdir ro', os.mkdir, RO + '/d')
t('makedirs', os.makedirs, RW + '/e/f/g')
t('rename', os.rename, RW + '/b.txt', RW + '/d/c.txt')
t('rename to out', os.rename, RW + '/d/c.txt', OUT + '/c.txt')
t('rename from ro', os.rename, RO + '/a.txt', RW + '/a.txt')
t('rename from out', os.rename, OUT + '/secret', RW + '/secret')
t('replace', os.replace, RW + '/d/c.txt', RW + '/c.txt')
t('link', os.link, RW + '/c.txt', RW + '/c2.txt')
t('link from ro', os.link, RO + '/a.txt', RW + '/a2.txt')
t('link to ro', os.link, RW + '/c.txt', RO + '/c.txt')
t('symlink', os.symlink, 'c.txt', RW + '/l')
t('chmod', os.chmod, RW + '/c.txt', 0o600)
t('chmod ro', os.chmod, RO + '/a.txt', 0o600)
t('lchmod-like', os.chmod, RW + '/abs-ro', 0o600, follow_symlinks=False)
t('fchmod ro', lambda: os.fchmod(os.open(RO + '/a.txt', os.O_RDONLY), 0o600))
t('fchmod ro dir', lambda: os.chmod(os.open(RO, os.O_RDONLY), 0o700))
t('fchmod rw', lambda: os.fchmod(os.open(RW + '/c.txt', os.O_RDONLY), 0o644))
t('chown ro', os.chown, RO + '/a.txt', -1, -1)
t('chown rw', os.chown, RW + '/c.txt', -1, -1)
t('utime ro', os.utime, RO + '/a.txt')
t('utime rw', os.utime, RW + '/c.txt', (1, 2))
t('utime fd ro', lambda: os.utime(os.open(RO + '/a.txt', os.O_RDONLY)))
t('truncate ro', os.truncate, RO + '/a.txt', 0)
t('truncate rw', os.truncate, RW + '/c.txt', 1)
t('ftruncate rw', lambda: os.truncate(os.open(RW + '/c.txt', os.O_RDWR), 0))
t('unlink ro', os.unlink, RO + '/a.txt')
t('unlink rw', os.unlink, RW + '/c2.txt')
t('remove rw', os.remove, RW + '/c.txt')
t('rmdir rw', os.rmdir, RW + '/d')
t('rmdir ro', os.rmdir, RO)
t('rmdir entry', os.rmdir, RW)
t('rename entry', os.rename, RW, RW + '2')
t('dir_fd', os.stat, 'a.txt', dir_fd=os.open(RO, os.O_RDONLY))
# os.py puts lstat in supports_dir_fd for HAVE_LSTAT, as CPython's does on
# a platform without fstatat, where lstat(dir_fd=) is not available either.
t('supports_dir_fd', lambda: sorted(f.__name__ for f in os.supports_dir_fd))
t('lstat dir_fd', os.lstat, 'a.txt', dir_fd=os.open(RO, os.O_RDONLY))
t('supports_follow', lambda: os.stat in os.supports_follow_symlinks)
t('chdir', os.chdir, RW)
t('fchdir', lambda: os.fchdir(os.open(RW, os.O_RDONLY)))
t('umask', os.umask, 0o22)
t('cwd', lambda: os.getcwd() == os.path.realpath('.'))
`)
	errno := func(e syscall.Errno) string { return fmt.Sprint(int(e)) }
	acc, perm := "PermissionError "+errno(syscall.EACCES), "PermissionError "+errno(syscall.EPERM)
	checkLines(t, got, `
		read: ok 'hello'
		read missing: FileNotFoundError 2
		read out: `+acc+`
		read etc: `+acc+`
		write ro: `+acc+`
		append ro: `+acc+`
		rdwr ro: `+acc+`
		trunc ro: `+acc+`
		write rw: ok 4
		read rw: ok 'data'
		excl rw: FileExistsError 17
		stat out: `+acc+`
		lstat out: `+acc+`
		exists out: ok False
		exists missing: ok False
		isdir ro: ok True
		listdir out: `+acc+`
		listdir ro: ok ['a.txt']
		scandir ro: ok [('a.txt', True, 5)]
		abs-out: `+acc+`
		abs-ro: ok 'hello'
		abs-ro write: `+acc+`
		rel-ro: ok 'hello'
		rel-out: `+acc+`
		stat rel-out: `+acc+`
		lstat rel-out: ok True
		readlink rel-out: ok '../out/secret'
		dangling create: ok None
		dangling target: ok True
		dotdot ro: ok 'hello'
		dotdot out: `+acc+`
		dotdot root: `+acc+`
		devnull: ok 1
		devnull read: ok ''
		dev: `+acc+`
		dev fd: `+acc+`
		access R: ok True
		access W ro: ok False
		access W rw: ok True
		access out: ok False
		mkdir: ok None
		mkdir ro: `+acc+`
		makedirs: ok None
		rename: ok None
		rename to out: `+acc+`
		rename from ro: `+acc+`
		rename from out: `+acc+`
		replace: ok None
		link: ok None
		link from ro: `+acc+`
		link to ro: `+acc+`
		symlink: `+perm+`
		chmod: ok None
		chmod ro: `+acc+`
		lchmod-like: `+lchmodResult(acc)+`
		fchmod ro: `+acc+`
		fchmod ro dir: `+acc+`
		fchmod rw: ok None
		chown ro: `+acc+`
		chown rw: ok None
		utime ro: `+acc+`
		utime rw: ok None
		utime fd ro: `+acc+`
		truncate ro: `+acc+`
		truncate rw: ok None
		ftruncate rw: ok None
		unlink ro: `+acc+`
		unlink rw: ok None
		remove rw: ok None
		rmdir rw: ok None
		rmdir ro: `+acc+`
		rmdir entry: OSError `+errno(syscall.ENOTEMPTY)+`
		rename entry: `+acc+`
		dir_fd: NotImplementedError
		supports_dir_fd: ok ['lstat']
		lstat dir_fd: NotImplementedError
		supports_follow: ok True
		chdir: `+perm+`
		fchdir: `+perm+`
		umask: `+perm+`
		cwd: ok True
	`)
}

// lchmodResult is what chmod(follow_symlinks=False) of a link in a Write
// entry gives: darwin changes the link itself; linux cannot.
func lchmodResult(string) string {
	if runtime.GOOS == "linux" {
		return "NotImplementedError"
	}
	return "ok None"
}

// TestSandboxNested checks a read-only entry inside a writable one, and a
// file entry.
func TestSandboxNested(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Join(data, "ro", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ro/f", "ro/sub/g", "file", "other"} {
		if err := os.WriteFile(filepath.Join(data, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("ro", filepath.Join(data, "l")); err != nil {
		t.Fatal(err)
	}
	got := runSandboxed(t, Sandbox{
		Write: []string{data},
		Read:  []string{filepath.Join(data, "ro"), filepath.Join(data, "file")},
	}, nil, map[string]string{"D": data}, `
t('write data', lambda: open(D + '/new', 'w').close())
t('write ro', lambda: open(D + '/ro/f', 'a'))
t('write ro sub', lambda: open(D + '/ro/sub/g', 'a'))
t('write via link', lambda: open(D + '/l/f', 'a'))
t('write via dotdot', lambda: open(D + '/ro/sub/../f', 'a'))
t('write via other spelling', lambda: open(D + '/./ro//f', 'a'))
t('read ro', lambda: open(D + '/l/sub/g').read())
t('write file entry', lambda: open(D + '/file', 'a'))
t('read file entry', lambda: open(D + '/file').read())
t('rename ro', os.rename, D + '/ro', D + '/ro2')
t('rename file entry', os.rename, D + '/file', D + '/file2')
t('replace file entry', os.replace, D + '/other', D + '/file')
t('unlink file entry', os.unlink, D + '/file')
t('rmdir ro sub', os.rmdir, D + '/ro/sub')
t('chmod ro', os.chmod, D + '/x/../ro', 0o700)
t('mkdir in ro', os.mkdir, D + '/l/new')
`)
	acc := "PermissionError " + fmt.Sprint(int(syscall.EACCES))
	checkLines(t, got, `
		write data: ok None
		write ro: `+acc+`
		write ro sub: `+acc+`
		write via link: `+acc+`
		write via dotdot: `+acc+`
		write via other spelling: `+acc+`
		read ro: ok 'ro/sub/g'
		write file entry: `+acc+`
		read file entry: ok 'file'
		rename ro: `+acc+`
		rename file entry: `+acc+`
		replace file entry: `+acc+`
		unlink file entry: `+acc+`
		rmdir ro sub: `+acc+`
		chmod ro: FileNotFoundError 2
		mkdir in ro: `+acc+`
	`)
}

// TestSandboxProcesses checks the subprocesses and the operations on the
// whole process.
func TestSandboxProcesses(t *testing.T) {
	code := `
import signal, resource, faulthandler, subprocess, time, _posixsubprocess
t('system', os.system, 'true')
t('subprocess', subprocess.run, ['true'])
t('execv', os.execv, '/usr/bin/true', ['true'])
t('wait', os.waitpid, -1, os.WNOHANG)
t('kill', os.kill, os.getpid(), 0)
t('_exit', os._exit, 3)
t('raise_signal', signal.raise_signal, signal.SIGUSR1)
t('pthread_kill', signal.pthread_kill, __import__('threading').get_ident(), 0)
t('alarm', signal.alarm, 0)
t('setitimer', signal.setitimer, signal.ITIMER_REAL, 0)
t('getitimer', signal.getitimer, signal.ITIMER_REAL)
t('siginterrupt', signal.siginterrupt, signal.SIGUSR1, True)
t('getsignal', lambda: signal.getsignal(signal.SIGINT) is not None)
t('setrlimit', resource.setrlimit, resource.RLIMIT_NOFILE, resource.getrlimit(resource.RLIMIT_NOFILE))
t('getrlimit', lambda: len(resource.getrlimit(resource.RLIMIT_NOFILE)))
t('setreuid', os.setreuid, -1, -1)
t('setgroups', os.setgroups, [])
t('faulthandler enable', faulthandler.enable)
t('faulthandler later exit', faulthandler.dump_traceback_later, 60, exit=True)
t('faulthandler later', lambda: (faulthandler.dump_traceback_later(60, file=open(os.devnull, 'w')), faulthandler.cancel_dump_traceback_later()))
t('faulthandler crash', faulthandler._sigsegv)
t('clock_settime', time.clock_settime, time.CLOCK_REALTIME, time.time())
t('tzset', time.tzset)
t('getpid', lambda: os.getpid() > 0)
t('uname', lambda: len(os.uname()))
t('putenv', os.putenv, 'SANDBOX_TEST', '1')
t('environ', lambda: 'SANDBOX_TEST' in os.environ)
`
	want := `
		system: PermissionError 13
		subprocess: PermissionError 13
		execv: PermissionError 13
		wait: PermissionError 13
		kill: PermissionError 1
		_exit: PermissionError 1
		raise_signal: PermissionError 1
		pthread_kill: PermissionError 1
		alarm: PermissionError 1
		setitimer: PermissionError 1
		getitimer: ok (0.0, 0.0)
		siginterrupt: PermissionError 1
		getsignal: ok True
		setrlimit: PermissionError 1
		getrlimit: ok 2
		setreuid: PermissionError 1
		setgroups: PermissionError 1
		faulthandler enable: PermissionError 1
		faulthandler later exit: PermissionError 1
		faulthandler later: ok (None, None)
		faulthandler crash: PermissionError 1
		clock_settime: PermissionError 1
		tzset: ok None
		getpid: ok True
		uname: ok 5
		putenv: ok None
		environ: ok False
	`
	checkLines(t, runSandboxed(t, Sandbox{}, nil, nil, code), want)

	// With Exec, the subprocesses run (outside the sandbox).
	got := runSandboxed(t, Sandbox{Exec: true}, nil, nil, `
import subprocess
t('system', os.system, 'exit 3')
t('subprocess', lambda: subprocess.run(['echo', 'hi'], capture_output=True).stdout)
t('kill', os.kill, os.getpid(), 0)
`)
	checkLines(t, got, `
		system: ok 768
		subprocess: ok b'hi\n'
		kill: PermissionError 1
	`)
}

// TestSandboxOrdinaryCode runs ordinary code in a sandbox: tempfile in a
// Write entry (TMPDIR), shutil, pathlib, glob, zipfile, imports from a
// directory in Read, and tracebacks with the lines of the source.
func TestSandboxOrdinaryCode(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	site := filepath.Join(ro, "site")
	if err := os.MkdirAll(filepath.Join(site, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "pkg", "__init__.py"), []byte("def f():\n    raise ValueError('in pkg')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "hidden.py"), []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}},
		func(o *Options) { o.Env = []string{"TMPDIR=" + rw} },
		map[string]string{"RO": ro, "RW": rw, "OUT": out, "SITE": site}, `
import tempfile, shutil, pathlib, glob, zipfile, traceback
sys.path[:0] = [SITE, OUT]
t('tempdir', lambda: tempfile.gettempdir() == RW)
def tmp():
    with tempfile.NamedTemporaryFile('w', delete=False) as f:
        f.write('x')
    with tempfile.TemporaryDirectory() as d:
        pathlib.Path(d, 'y').write_text('y')
    return os.path.dirname(f.name) == RW
t('tempfile', tmp)
t('copytree', lambda: shutil.copytree(RO, RW + '/copy') == RW + '/copy')
t('glob', lambda: sorted(os.path.relpath(p, RW + '/copy') for p in glob.glob(RW + '/copy/**/*.*', recursive=True)))
t('copytree out', shutil.copytree, OUT, RW + '/copy2')
t('rmtree', shutil.rmtree, RW + '/copy')
t('pathlib', lambda: [p.name for p in pathlib.Path(RO).iterdir()])
def zf():
    with zipfile.ZipFile(RW + '/z.zip', 'w') as z:
        z.write(RO + '/a.txt', 'a.txt')
    with zipfile.ZipFile(RW + '/z.zip') as z:
        return z.read('a.txt')
t('zipfile', zf)
t('import site', lambda: __import__('pkg').__name__)
t('import out', __import__, 'hidden')
def tb():
    import pkg
    try:
        pkg.f()
    except ValueError:
        return traceback.format_exc().count('raise ValueError')
t('traceback lines', tb)
`)
	checkLines(t, got, `
		tempdir: ok True
		tempfile: ok True
		copytree: ok True
		glob: ok ['a.txt', 'site/pkg/__init__.py']
		copytree out: PermissionError 13
		rmtree: ok None
		pathlib: ok ['a.txt', 'site']
		zipfile: ok b'hello'
		import site: ok 'pkg'
		import out: ModuleNotFoundError
		traceback lines: ok 1
	`)
}

// TestSandboxHostSide checks what orochi's own Go code reads for the
// interpreter's code: the lines of tracebacks and SyntaxErrors, the
// standard library's cache, and the zone file of TZ.
func TestSandboxHostSide(t *testing.T) {
	_, rw, out := sandboxDirs(t)
	if err := os.WriteFile(filepath.Join(out, "src.py"), []byte("SECRET LINE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil,
		map[string]string{"OUT": out}, `
import traceback, time
def src_line():
    code = compile('1/0', OUT + '/src.py', 'exec')
    try:
        exec(code)
    except ZeroDivisionError:
        return 'SECRET' in traceback.format_exc()
t('traceback line', src_line)
def syntax():
    try:
        compile('return 1', OUT + '/src.py', 'exec')
    except SyntaxError as e:
        return e.text
t('syntax text', syntax)
os.environ['TZ'] = OUT + '/src.py'
t('tz', lambda: (time.tzset(), time.tzname)[1])
os.environ['TZ'] = 'UTC'
t('tz name', lambda: (time.tzset(), time.tzname)[1])
`)
	checkLines(t, got, `
		traceback line: ok False
		syntax text: ok None
		tz: ok ('UTC', 'UTC')
		tz name: ok ('UTC', 'UTC')
	`)
}

// TestSandboxDenialText checks the PermissionError of a denial.
func TestSandboxDenialText(t *testing.T) {
	got := runSandboxed(t, Sandbox{}, nil, nil, `
try:
    open('/etc/hosts')
except PermissionError as e:
    print(e.errno, e.strerror, e.filename)
try:
    os.kill(os.getpid(), 0)
except PermissionError as e:
    print(e.errno, e.strerror, e.filename)
`)
	checkLines(t, got, fmt.Sprintf(`
		%d Permission denied by the sandbox /etc/hosts
		%d Operation not permitted by the sandbox None
	`, int(syscall.EACCES), int(syscall.EPERM)))
	if !errors.Is(syscall.EACCES, os.ErrPermission) {
		t.Fatal("EACCES is not a permission error")
	}
}

// TestSandboxStdlibCache checks the functions of the embedded standard
// library's bytecode cache, which the interpreter's code can reach: they
// read the cache directory only, and never write.
func TestSandboxStdlibCache(t *testing.T) {
	cacheDir := t.TempDir()
	_, _, out := sandboxDirs(t)
	it := startTestInterpreter(t, func(o *Options) {
		o.Path = nil
		o.Stdlib = stdlib.FS
		o.StdlibCacheDir = cacheDir
		o.Sandbox = &Sandbox{}
	})
	err := it.Exec(context.Background(), sandboxPrelude+fmt.Sprintf(`
import json
g = next(h for h in sys.path_hooks if getattr(h, '__name__', '') == '_embedded_path_hook').__globals__
OUT, CACHE = %s, %s
t('read out', g['_embedded_cache_read'], OUT + '/secret')
t('read cache escape', g['_embedded_cache_read'], CACHE + '/../' + os.path.basename(OUT) + '/secret')
t('write', g['_embedded_cache_write'], CACHE + '/x.pyc', b'data')
t('write out', g['_embedded_cache_write'], OUT + '/x', b'data')
t('written', os.path.exists, CACHE + '/x.pyc')
sys.stdout.flush()
`, pyStr(out), pyStr(cacheDir)))
	if cerr := it.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatalf("%v\n%s", err, it.stderr.String())
	}
	checkLines(t, it.stdout.String(), `
		read out: ok None
		read cache escape: ok None
		write: ok False
		write out: ok False
		written: ok False
	`)
	if _, err := os.Stat(filepath.Join(out, "x")); err == nil {
		t.Error("the sandboxed code wrote outside the cache")
	}
}

// TestSandboxInterpretersInParallel runs sandboxed and unsandboxed
// interpreters at once: each has its own rules.
func TestSandboxInterpretersInParallel(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	const n = 4
	errs := make(chan error, 2*n)
	for i := 0; i < 2*n; i++ {
		sandboxed := i%2 == 0
		go func() {
			it, err := tryStartTestInterpreter(func(o *Options) {
				if sandboxed {
					o.Sandbox = &Sandbox{Read: []string{testLib(t), ro}, Write: []string{rw}}
				}
			})
			if err != nil {
				errs <- err
				return
			}
			code := fmt.Sprintf(`
import os
for k in range(50):
    with open(%[1]s + '/a.txt') as f:
        assert f.read() == 'hello'
    try:
        open(%[2]s + '/secret').close()
    except PermissionError:
        assert %[3]s
    else:
        assert not %[3]s
`, pyStr(ro), pyStr(out), map[bool]string{true: "True", false: "False"}[sandboxed])
			err = it.Exec(context.Background(), code)
			if cerr := it.Close(); err == nil {
				err = cerr
			}
			errs <- err
		}()
	}
	for i := 0; i < 2*n; i++ {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

// TestSandboxNet checks the rules of the network with servers of the test
// on the loopback interface.
func TestSandboxNet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "hello from "+r.URL.Path)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	otherPort := other.Addr().(*net.TCPAddr).Port
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	udpPort := udp.LocalAddr().(*net.UDPAddr).Port

	got := runSandboxed(t, Sandbox{Net: []string{
		fmt.Sprintf("127.0.0.1:%d", port),
		fmt.Sprintf("127.0.0.1:%d", udpPort),
		"localhost:1",
		"::1",
	}}, nil, map[string]string{"PORT": fmt.Sprint(port), "OTHER": fmt.Sprint(otherPort), "UDP": fmt.Sprint(udpPort)}, `
import socket, urllib.request
PORT, OTHER, UDP = int(PORT), int(OTHER), int(UDP)
def conn(host, port):
    with socket.socket() as s:
        s.settimeout(5)
        s.connect((host, port))
        return True
t('family inet6', lambda: socket.socket(socket.AF_INET6).close())
t('family unix', lambda: socket.socket(socket.AF_UNIX).close())
t('family other', socket.socket, 32 if sys.platform == 'darwin' else 16, socket.SOCK_DGRAM)
t('socketpair', lambda: [s.close() for s in socket.socketpair()])
t('connect', conn, '127.0.0.1', PORT)
t('connect other port', conn, '127.0.0.1', OTHER)
t('connect_ex other', lambda: socket.socket().connect_ex(('127.0.0.1', OTHER)))
t('urlopen', lambda: urllib.request.urlopen('http://127.0.0.1:%d/x' % PORT, timeout=5).read())
t('urlopen other', lambda: urllib.request.urlopen('http://127.0.0.1:%d/x' % OTHER, timeout=5).read())
t('resolve denied', socket.getaddrinfo, 'example.com', 80)
t('gethostbyname denied', socket.gethostbyname, 'example.com')
t('gethostbyname_ex denied', socket.gethostbyname_ex, 'example.com')
t('connect name denied', conn, 'example.com', 80)
t('resolve numeric', lambda: socket.getaddrinfo('10.1.2.3', 80, type=socket.SOCK_STREAM)[0][4])
t('resolve allowed', lambda: '127.0.0.1' in {a[4][0] for a in socket.getaddrinfo('localhost', 1)})
t('learned other port', conn, '127.0.0.1', OTHER)
t('learned port', lambda: socket.socket().connect_ex(('127.0.0.1', 1)) != 0)
t('bind port 0', lambda: socket.socket(socket.AF_INET6).bind(('::1', 0)))
t('bind port 0 needs any port', lambda: socket.socket().bind(('127.0.0.1', 0)))
t('bind wildcard', lambda: socket.socket().bind(('', 0)))
def udp(port):
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        return s.sendto(b'x', ('127.0.0.1', port))
t('sendto', udp, UDP)
t('sendto other', udp, OTHER)
def sendmsg(port):
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        return s.sendmsg([b'x'], [], 0, ('127.0.0.1', port))
t('sendmsg', sendmsg, UDP)
t('sendmsg other', sendmsg, OTHER)
t('gethostbyaddr', socket.gethostbyaddr, '10.1.2.3')
t('getnameinfo numeric', socket.getnameinfo, ('10.1.2.3', 80), socket.NI_NUMERICHOST | socket.NI_NUMERICSERV)
t('getnameinfo', socket.getnameinfo, ('10.1.2.3', 80), socket.NI_NUMERICSERV)
t('sethostname', socket.sethostname, 'x')
t('gethostname', lambda: bool(socket.gethostname()))
`)
	checkLines(t, got, `
		family inet6: ok None
		family unix: ok None
		family other: PermissionError 1
		socketpair: ok [None, None]
		connect: ok True
		connect other port: PermissionError 13
		connect_ex other: PermissionError 13
		urlopen: ok b'hello from /x'
		urlopen other: URLError
		resolve denied: PermissionError 13
		gethostbyname denied: PermissionError 13
		gethostbyname_ex denied: PermissionError 13
		connect name denied: PermissionError 13
		resolve numeric: ok ('10.1.2.3', 80)
		resolve allowed: ok True
		learned other port: PermissionError 13
		learned port: ok True
		bind port 0: ok None
		bind port 0 needs any port: PermissionError 13
		bind wildcard: PermissionError 13
		sendto: ok 1
		sendto other: PermissionError 13
		sendmsg: ok 1
		sendmsg other: PermissionError 13
		gethostbyaddr: PermissionError 13
		getnameinfo numeric: ok ('10.1.2.3', '80')
		getnameinfo: PermissionError 13
		sethostname: PermissionError 1
		gethostname: ok True
	`)
}

// TestSandboxUnixSockets checks AF_UNIX sockets: their paths need a Write
// entry.
func TestSandboxUnixSockets(t *testing.T) {
	// The path of an AF_UNIX socket is short: a directory of its own.
	dir, err := os.MkdirTemp("", "sb")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	rw, ro, out := filepath.Join(dir, "rw"), filepath.Join(dir, "ro"), filepath.Join(dir, "out")
	for _, d := range []string{rw, ro, out} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("unix", filepath.Join(out, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.Symlink(filepath.Join(out, "s"), filepath.Join(rw, "link-out")); err != nil {
		t.Fatal(err)
	}
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, nil,
		map[string]string{"RW": rw, "RO": ro, "OUT": out}, `
import socket
def server(path):
    s = socket.socket(socket.AF_UNIX)
    s.bind(path)
    s.listen()
    return s
def client(path):
    with socket.socket(socket.AF_UNIX) as c:
        c.connect(path)
        return True
t('bind rw', lambda: server(RW + '/s').getsockname())
t('connect rw', client, RW + '/s')
t('bind ro', server, RO + '/s')
t('bind out', server, OUT + '/s2')
t('connect out', client, OUT + '/s')
t('connect via link', client, RW + '/link-out')
t('connect missing', client, RW + '/missing')
t('abstract', lambda: socket.socket(socket.AF_UNIX).bind('\0x'))
`)
	checkLines(t, got, fmt.Sprintf(`
		bind rw: ok %s
		connect rw: ok True
		bind ro: PermissionError 13
		bind out: PermissionError 13
		connect out: PermissionError 13
		connect via link: PermissionError 13
		connect missing: FileNotFoundError 2
		abstract: PermissionError 1
	`, pyRepr(filepath.Join(rw, "s"))))
}

// TestSandboxTLSFiles checks the files of ssl: their paths need a Read
// entry (keylog_filename a Write entry).
func TestSandboxTLSFiles(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	cert := testCertPEM(t)
	for _, d := range []string{ro, out} {
		if err := os.WriteFile(filepath.Join(d, "ca.pem"), cert, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, nil,
		map[string]string{"RO": ro, "RW": rw, "OUT": out}, `
import ssl
def ctx():
    return ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
t('cafile', lambda: ctx().load_verify_locations(cafile=RO + '/ca.pem'))
t('cafile out', lambda: ctx().load_verify_locations(cafile=OUT + '/ca.pem'))
t('capath', lambda: ctx().load_verify_locations(capath=RO))
t('capath out', lambda: ctx().load_verify_locations(capath=OUT))
t('cert chain out', lambda: ctx().load_cert_chain(OUT + '/ca.pem'))
t('dh params out', lambda: ctx().load_dh_params(OUT + '/ca.pem'))
t('decode out', ssl._ssl._test_decode_cert, OUT + '/ca.pem')
t('decode', lambda: ssl._ssl._test_decode_cert(RO + '/ca.pem')['subject'])
def keylog(path):
    c = ctx()
    c.keylog_filename = path
t('keylog ro', keylog, RO + '/keys')
t('keylog rw', keylog, RW + '/keys')
t('default paths', lambda: ctx().set_default_verify_paths())
t('default context', lambda: ssl.create_default_context().cert_store_stats()['x509_ca'] >= 0)
`)
	checkLines(t, got, `
		cafile: ok None
		cafile out: PermissionError 13
		capath: ok None
		capath out: PermissionError 13
		cert chain out: PermissionError 13
		dh params out: PermissionError 13
		decode out: PermissionError 13
		decode: ok ((('commonName', 'orochi sandbox test'),),)
		keylog ro: PermissionError 13
		keylog rw: ok None
		default paths: ok None
		default context: ok True
	`)
}

// testCertPEM returns a self-signed certificate in PEM form.
func testCertPEM(t *testing.T) []byte {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "orochi sandbox test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
