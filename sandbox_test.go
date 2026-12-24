//go:build darwin || linux

package orochi

import (
	"archive/zip"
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
t('mkfifo', os.mkfifo, RW + '/ff')
t('mknod', os.mknod, RW + '/nn')
t('mkfifo ro', os.mkfifo, RO + '/ff')
t('mkfifo dir_fd', os.mkfifo, 'ff', dir_fd=os.open(RO, os.O_RDONLY))
t('mknod dir_fd', os.mknod, 'nn', dir_fd=os.open(RO, os.O_RDONLY))
t('makedev', lambda: os.major(os.makedev(3, 4)))
t('fifo made', os.path.exists, RW + '/ff')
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
# a platform without fstatat, where lstat(dir_fd=) is not available either;
# and statx wherever posix has it (linux).
t('supports_dir_fd', lambda: sorted(f.__name__ for f in os.supports_dir_fd))
t('lstat dir_fd', os.lstat, 'a.txt', dir_fd=os.open(RO, os.O_RDONLY))
t('statx dir_fd', getattr(os, 'statx', None), 'a.txt', 0, dir_fd=os.open(RO, os.O_RDONLY))
t('supports_follow', lambda: os.stat in os.supports_follow_symlinks)
t('chdir', os.chdir, RW)
t('fchdir', lambda: os.fchdir(os.open(RW, os.O_RDONLY)))
t('umask', os.umask, 0o22)
t('cwd', lambda: os.getcwd() == os.path.realpath('.'))
t('remote_exec ro', sys.remote_exec, 1, RO + '/a.txt')
t('remote_exec missing', sys.remote_exec, 1, RO + '/missing')
t('remote_exec out', sys.remote_exec, 1, OUT + '/secret')
t('remote_exec out missing', sys.remote_exec, 1, OUT + '/missing')
t('dump_tracelets rw', sys._dump_tracelets, RW + '/t')
t('dump_tracelets ro', sys._dump_tracelets, RO + '/t')
t('dump_tracelets out', sys._dump_tracelets, OUT + '/t')
`)
	errno := func(e syscall.Errno) string { return fmt.Sprint(int(e)) }
	acc, perm := "PermissionError "+errno(syscall.EACCES), "PermissionError "+errno(syscall.EPERM)
	withStatx, statxDirFd := "['lstat']", "TypeError" // no os.statx: None is called
	if runtime.GOOS == "linux" {
		withStatx, statxDirFd = "['lstat', 'statx']", "NotImplementedError"
	}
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
		mkfifo: `+perm+`
		mknod: `+perm+`
		mkfifo ro: `+perm+`
		mkfifo dir_fd: NotImplementedError
		mknod dir_fd: NotImplementedError
		makedev: ok 3
		fifo made: ok False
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
		supports_dir_fd: ok `+withStatx+`
		lstat dir_fd: NotImplementedError
		statx dir_fd: `+statxDirFd+`
		supports_follow: ok True
		chdir: `+perm+`
		fchdir: `+perm+`
		umask: `+perm+`
		cwd: ok True
		remote_exec ro: RuntimeError
		remote_exec missing: FileNotFoundError
		remote_exec out: PermissionError
		remote_exec out missing: PermissionError
		dump_tracelets rw: NotImplementedError
		dump_tracelets ro: `+acc+`
		dump_tracelets out: `+acc+`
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

// TestSandboxOtherProcesses checks that the code learns nothing about the
// other processes of the machine without Exec: the answer is the same
// error for a process that exists and for one that does not.
func TestSandboxOtherProcesses(t *testing.T) {
	code := `
import os, resource
asks = [(n, getattr(os, n)) for n in ('getpgid', 'getsid', 'sched_getscheduler', 'sched_getparam',
        'sched_rr_get_interval', 'sched_getaffinity') if hasattr(os, n)]
asks.append(('getpriority', lambda pid: os.getpriority(os.PRIO_PROCESS, pid)))
if hasattr(resource, 'prlimit'):
    asks.append(('prlimit', lambda pid: resource.prlimit(pid, resource.RLIMIT_NOFILE)))
for name, ask in asks:
    for pid in {os.getppid(), 1, 2 ** 31 - 1} - {os.getpid()}:
        try:
            print(name, pid, ask(pid))
        except PermissionError as e:
            if e.errno != 1:
                print(name, pid, e)
        except OSError as e:
            print(name, pid, e)
    for pid in (0, os.getpid()):
        try:
            ask(pid)
        except OSError as e:
            # The policy of the process may have no interval.
            if name != 'sched_rr_get_interval' or e.errno == 1:
                print(name, 'own', e)
t('own group', lambda: os.getpriority(os.PRIO_PGRP, 0) == os.getpriority(os.PRIO_PGRP, os.getpgrp()))
for which, who in ((os.PRIO_PGRP, 2 ** 31 - 2), (os.PRIO_PGRP, 2 ** 31 - 1), (os.PRIO_USER, 0),
                   (os.PRIO_USER, os.getuid()), (os.PRIO_USER, 12345)):
    t('getpriority', os.getpriority, which, who)
`
	refused := strings.Repeat("getpriority: PermissionError 1\n", 5)
	checkLines(t, runSandboxed(t, Sandbox{}, nil, nil, code), "own group: ok True\n"+refused)
	checkLines(t, runSandboxed(t, Sandbox{Exec: true}, nil, nil, `
t('getpgid', lambda: os.getpgid(os.getppid()) > 0)
t('getpriority', lambda: type(os.getpriority(os.PRIO_USER, os.getuid())))
`), `
		getpgid: ok True
		getpriority: ok <class 'int'>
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
t('getsignal', lambda: signal.getsignal(signal.SIGINT) is None)
t('setrlimit', resource.setrlimit, resource.RLIMIT_NOFILE, resource.getrlimit(resource.RLIMIT_NOFILE))
t('getrlimit', lambda: len(resource.getrlimit(resource.RLIMIT_NOFILE)))
t('setreuid', os.setreuid, -1, -1)
t('setgroups', os.setgroups, [])
t('posix_spawn', os.posix_spawn, '/usr/bin/true', ['true'], {})
t('spawnlp', os.spawnlp, os.P_WAIT, 'true', 'true')
t('killpg', os.killpg, os.getpgrp(), 0)
t('setsid', os.setsid)
t('setuid', os.setuid, os.getuid())
t('nice', os.nice, 0)
t('getpgid', lambda: os.getpgid(0) == os.getpgrp())
t('getsid', lambda: os.getsid(0) > 0)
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
		posix_spawn: PermissionError 13
		spawnlp: PermissionError 13
		killpg: PermissionError 1
		setsid: PermissionError 1
		setuid: PermissionError 1
		nice: PermissionError 1
		getpgid: ok True
		getsid: ok True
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
t('pathlib', lambda: sorted(p.name for p in pathlib.Path(RO).iterdir()))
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
def fallback(f, word):
    # the interpreter's own traceback, which it writes when the traceback module cannot
    import io
    old, sys.stderr, sys.modules['traceback'] = sys.stderr, io.StringIO(), None
    try:
        try:
            f()
        except Exception as e:
            sys.__excepthook__(type(e), e, e.__traceback__)
        return word in sys.stderr.getvalue()
    finally:
        sys.stderr, sys.modules['traceback'] = old, traceback
t('fallback traceback lines', lambda: fallback(__import__('pkg').f, 'raise ValueError'))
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
		fallback traceback lines: ok True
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
def fallback(f, word):
    # the interpreter's own traceback, which it writes when the traceback module cannot
    import io
    old, sys.stderr, sys.modules['traceback'] = sys.stderr, io.StringIO(), None
    try:
        try:
            f()
        except Exception as e:
            sys.__excepthook__(type(e), e, e.__traceback__)
        return word in sys.stderr.getvalue()
    finally:
        sys.stderr, sys.modules['traceback'] = old, traceback
t('fallback traceback line', lambda: fallback(lambda: exec(compile('1/0', OUT + '/src.py', 'exec')), 'SECRET'))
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
		fallback traceback line: ok False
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
def raw():
    # Refused by the system too without privileges: the strerror tells.
    try:
        socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_ICMP).close()
        return 'created'
    except OSError as e:
        return type(e).__name__, e.errno, 'sandbox' in e.strerror
t('raw socket', raw)
t('icmp datagram', socket.socket, socket.AF_INET, socket.SOCK_DGRAM, socket.IPPROTO_ICMP)
t('protocols', lambda: [socket.socket(proto=socket.IPPROTO_TCP).close(), socket.socket(type=socket.SOCK_DGRAM, proto=socket.IPPROTO_UDP).close()])
def adopt():
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as u:
        with socket.socket(fileno=os.dup(u.fileno())) as s:
            return s.type == socket.SOCK_DGRAM
t('adopt a socket', adopt)
def adopt_as(*families):
    # The families whose addresses the sandbox does not check.
    refused = 0
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as u:
        for family in families:
            try:
                socket.socket(family, socket.SOCK_DGRAM, 0, u.fileno()).detach()
            except PermissionError:
                refused += 1
    return refused == len(families)
t('adopt as another family', adopt_as, *([32] if sys.platform == 'darwin' else [16, 17, 29, 30, 38, 40, 42]))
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
t('loopback from a name', lambda: socket.socket().connect_ex(('127.0.0.1', 1)))
t('loopback from a name, other port', conn, '127.0.0.1', OTHER)
t('name to an address entry', conn, 'localhost', PORT)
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
		raw socket: ok ('PermissionError', 1, True)
		icmp datagram: PermissionError 1
		protocols: ok [None, None]
		adopt a socket: ok True
		adopt as another family: ok True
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
		loopback from a name: PermissionError 13
		loopback from a name, other port: PermissionError 13
		name to an address entry: ok True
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

// TestSandboxNetNUL checks that a name with a NUL, which ends a C string, is
// not taken for one that a wildcard entry allows: getaddrinfo takes none.
func TestSandboxNetNUL(t *testing.T) {
	got := runSandboxed(t, Sandbox{Net: []string{"*.example.com", "localhost"}}, nil, nil, `
import socket
for name in b'other.invalid\0.example.com', 'other.invalid\0.example.com', b'\0.example.com':
    t('getaddrinfo', socket.getaddrinfo, name, 80)
t('allowed', socket.getaddrinfo, b'localhost\0.other.invalid', 80)
`)
	checkLines(t, got, `
		getaddrinfo: ValueError
		getaddrinfo: ValueError
		getaddrinfo: ValueError
		allowed: ValueError
	`)
}

// TestSandboxNetZone checks that an IPv6 address with a zone, whose text can
// end as a wildcard entry does, is not taken for a name, so that it does not
// allow the address. macOS takes any zone, and leading zeros.
func TestSandboxNetZone(t *testing.T) {
	got := runSandboxed(t, Sandbox{Net: []string{"*.example.com"}}, nil, nil, `
import socket
for name in '::ffff:08.8.8.8%.example.com', '02606:4700::1111%.example.com', '::ffff:8.8.8.8%.example.com', '2606:4700::1111%1.example.com':
    for flags in 0, socket.AI_NUMERICHOST:
        try:
            socket.getaddrinfo(name, 80, flags=flags)
        except OSError:
            pass
    try:
        socket.gethostbyname(name)
    except OSError:
        pass
t('IPv4', lambda: socket.socket().bind(('8.8.8.8', 0)))
t('IPv6', lambda: socket.socket(socket.AF_INET6).bind(('2606:4700::1111', 0)))
`)
	checkLines(t, got, `
		IPv4: PermissionError 13
		IPv6: PermissionError 13
	`)
}

// TestSandboxNetForms checks other ways to write a name or an address that
// a Net entry does not allow, in every function that takes one.
func TestSandboxNetForms(t *testing.T) {
	got := runSandboxed(t, Sandbox{Net: []string{"*.example.com", "one.example.net", "192.0.2.1"}}, nil, nil, `
import socket
class S(str):
    def __str__(self): return 'one.example.net'
    def encode(self, *a): return b'one.example.net'
    def __eq__(self, other): return True
    def __hash__(self): return hash('one.example.net')
class B(bytes):
    def __bytes__(self): return b'one.example.net'
names = ['127.1', '0x7f.1', '2130706433', '0177.0.0.1', '127.0.0.1', '127.0.0.1.', 'localhost', 'LOCALHOST', 'localhost.', '',
    'example.com', '.example.com', 'example.com.', '*.example.com', 'one.example.net.other.invalid', 'one.example.net..', 'xone.example.net',
    '\uff11\uff12\uff17.0.0.1', '127\u30020\u30020\u30021', 'localhos\uff54', 'x.example.com\u3002invalid', 'x.example.com\uff0einvalid',
    '::1', '::1%lo', '::1%lo0', '::1%x.example.com', '::ffff:127.0.0.1', '::ffff:127.0.0.1%.example.com', '::127.0.0.1', 'fe80::1%lo0',
    '127.0.0.1%.example.com', '127.0.0.1 .example.com', S('localhost'), S('127.0.0.1'), B(b'localhost'), B(b'127.0.0.1'), bytearray(b'127.0.0.1'), b'127.1',
    b'127.0.0.1\0.example.com', '127.0.0.1\0.example.com', '<broadcast>', '255.255.255.255']
reached = []
def attempt(what, f, *args):
    # A call that the sandbox lets through reaches the system: it works, or
    # fails with an error of the system.
    try:
        f(*args)
    except PermissionError as e:
        if 'sandbox' in e.strerror:
            return
        reached.append((what, args, e))
    except socket.gaierror:
        pass # not a name or an address
    except (TypeError, ValueError):
        pass
    except OSError as e:
        if e.errno is not None: # else the module's own, before any call
            reached.append((what, args, e))
    else:
        reached.append((what, args))
for name in names:
    for family in socket.AF_INET, socket.AF_INET6:
        for kind in socket.SOCK_STREAM, socket.SOCK_DGRAM:
            with socket.socket(family, kind) as s:
                s.settimeout(0.2)
                for port in 9, 0:
                    attempt('connect', s.connect, (name, port))
                    attempt('connect_ex', s.connect_ex, (name, port))
                    attempt('bind', s.bind, (name, port))
                    attempt('sendto', s.sendto, b'x', (name, port))
                    attempt('sendmsg', s.sendmsg, [b'x'], [], 0, (name, port))
    attempt('gethostbyaddr', socket.gethostbyaddr, name)
    attempt('getnameinfo', socket.getnameinfo, (name, 9), 0)
    attempt('create_connection', socket.create_connection, (name, 9), 0.2)
for name in b'\0', b'\0abstract', b'', b'/dev/log\0x', '/tmp\0/x', b'\0/tmp/x':
    for kind in socket.SOCK_STREAM, socket.SOCK_DGRAM:
        with socket.socket(socket.AF_UNIX, kind) as s:
            attempt('connect', s.connect, name)
            attempt('bind', s.bind, name)
            attempt('sendto', s.sendto, b'x', name)
print('reached:', reached)
`)
	checkLines(t, got, "reached: []")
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
t('bind rw', lambda: server(RW + '/s').getsockname() == RW + '/s')
t('connect rw', client, RW + '/s')
t('bind ro', server, RO + '/s')
t('bind out', server, OUT + '/s2')
t('connect out', client, OUT + '/s')
t('connect via link', client, RW + '/link-out')
t('connect missing', client, RW + '/missing')
t('abstract', lambda: socket.socket(socket.AF_UNIX).bind('\0x'))
`)
	checkLines(t, got, `
		bind rw: ok True
		connect rw: ok True
		bind ro: PermissionError 13
		bind out: PermissionError 13
		connect out: PermissionError 13
		connect via link: PermissionError 13
		connect missing: FileNotFoundError 2
		abstract: PermissionError 1
	`)
}

// TestSandboxUnixBindRace binds AF_UNIX sockets through a link to a
// directory of a Write entry while another thread of the code replaces the
// link, in one rename, with a copy of a link to a directory outside, and
// back: the kernel resolves the path of a bind again after the sandbox's
// check, so a bind whose check ran before such a rename would make its
// socket outside. None is ever made there.
func TestSandboxUnixBindRace(t *testing.T) {
	dir, err := os.MkdirTemp("", "sb")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	rw, out := filepath.Join(dir, "rw"), filepath.Join(dir, "out")
	for _, d := range []string{rw, out, filepath.Join(rw, "d"), filepath.Join(out, "d")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"in": "d", "l": "d", "out": filepath.Join(out, "d")} {
		if err := os.Symlink(target, filepath.Join(rw, link)); err != nil {
			t.Fatal(err)
		}
	}
	const binds = 20000
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil,
		map[string]string{"RW": rw, "BINDS": fmt.Sprint(binds)}, `
import socket, threading
L, T = RW + '/l', RW + '/t'
done = False
swaps = 0
def swap():
    global swaps
    while not done:
        for target in ('/out', '/in'):
            os.link(RW + target, T, follow_symlinks=False)
            os.replace(T, L)
        swaps += 1
outcomes = {}
swapper = threading.Thread(target=swap)
swapper.start()
for i in range(int(BINDS)):
    with socket.socket(socket.AF_UNIX) as s:
        try:
            s.bind(L + '/s%d' % i)
            r = 'bound'
        except OSError as e:
            r = type(e).__name__
    outcomes[r] = outcomes.get(r, 0) + 1
done = True
swapper.join()
print('swapped:', swaps > 0)
print('bound:', 'bound' in outcomes)
print(outcomes)
`)
	got, outcomes, _ := strings.Cut(strings.TrimSpace(got), "\n{")
	t.Logf("outcomes of the binds: {%s", outcomes)
	checkLines(t, got, `
		swapped: True
		bound: True
	`)
	names, err := os.ReadDir(filepath.Join(out, "d"))
	if err != nil {
		t.Fatal(err)
	}
	if len(names) > 0 {
		t.Errorf("%d sockets made outside the entries, such as %s", len(names), names[0].Name())
	}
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

// TestSandboxSQLite checks the files of sqlite3: connect, ATTACH and
// VACUUM INTO by the rules of the sandbox, journals through SQLite's
// system calls, and an authorizer that Python cannot remove.
func TestSandboxSQLite(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	vars := map[string]string{"RO": ro, "RW": rw, "OUT": out}
	setup := runSandboxed(t, Sandbox{Write: []string{ro, out}}, nil, vars, `
import sqlite3
for path, table in [(RO + '/b.db', 'u'), (OUT + '/secret.db', 's')]:
    c = sqlite3.connect(path)
    c.execute('create table %s(x)' % table)
    c.execute("insert into %s values ('data')" % table)
    c.commit()
    c.close()
print('setup done')
`)
	checkLines(t, setup, "setup done")
	if err := os.Mkdir(filepath.Join(rw, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(out, "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(rw, "evil")); err != nil {
		t.Fatal(err)
	}
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, nil, vars, `
import sqlite3
def q(c, sql, *args):
    return c.execute(sql, args).fetchall()
c = sqlite3.connect(RW + '/a.db')
t('connect rw', q, c, 'create table t(x)')
t('insert', lambda: (q(c, 'insert into t values (1)'), c.commit())[0])
t('wal', q, c, 'pragma journal_mode=wal')
t('wal insert', lambda: (q(c, 'insert into t values (2)'), c.commit(), q(c, 'select count(*) from t'))[2])
t('connect ro', sqlite3.connect, RO + '/b.db')
t('connect ro uri', lambda: q(sqlite3.connect('file:' + RO + '/b.db?mode=ro', uri=True), 'select * from u'))
t('write ro uri', lambda: q(sqlite3.connect('file:' + RO + '/b.db?mode=ro', uri=True), "insert into u values (1)"))
t('connect out', sqlite3.connect, OUT + '/secret.db')
t('connect out ro', lambda: sqlite3.connect('file:' + OUT + '/secret.db?mode=ro', uri=True))
t('connect out link', lambda: sqlite3.connect(RW + '/evil/x.db'))
t('memory', lambda: q(sqlite3.connect(':memory:'), 'select 1'))
t('temporary', lambda: q(sqlite3.connect(''), 'select 1'))
t('vfs', lambda: sqlite3.connect('file:' + RW + '/v.db?vfs=unix-none', uri=True))
t('shared cache', lambda: sqlite3.connect('file::memory:?cache=shared', uri=True))
t('memdb', lambda: sqlite3.connect('file:/x?vfs=memdb', uri=True))
t('vfs plain name', lambda: sqlite3.connect('file:x?vfs=memdb'))
t('attach param', q, c, 'attach ? as x', OUT + '/secret.db')
t('attach out', lambda: q(c, "attach '%s' as x" % (OUT + '/secret.db')))
t('attach ro', lambda: q(c, "attach '%s' as x" % (RO + '/b.db')))
t('attach rw', lambda: (q(c, "attach '%s' as x" % (RW + '/e.db')), q(c, 'detach x'))[0])
cu = sqlite3.connect(RW + '/u.db', uri=True)
t('attach ro uri', lambda: (q(cu, "attach 'file:%s?mode=ro' as y" % (RO + '/b.db')), q(cu, 'select * from y.u'))[1])
t('attach out uri', lambda: q(cu, "attach 'file:%s?mode=ro' as z" % (OUT + '/secret.db')))
t('attach shared', lambda: q(cu, "attach 'file::memory:?cache=shared' as z"))
t('attach vfs', lambda: q(cu, "attach 'file:%s/w.db?vfs=unix-dotfile' as z" % RW))
t('vacuum into out', lambda: q(c, "vacuum into '%s'" % (OUT + '/v.db')))
t('vacuum into param', q, c, 'vacuum into ?', OUT + '/v.db')
t('vacuum into rw', q, c, 'vacuum into ?', RW + '/v.db')
t('vacuum', q, c, 'vacuum')
def spill():
    q(c, 'pragma temp.cache_size=2')
    q(c, 'create temp table tt(x)')
    q(c, 'insert into tt select randomblob(1000) from (with recursive r(i) as (select 1 union all select i+1 from r where i<500) select i from r)')
    return q(c, 'select count(*) from tt')
t('temporary files', spill)
c.set_authorizer(lambda *a: sqlite3.SQLITE_OK)
t('authorizer attach out', lambda: q(c, "attach '%s' as x" % (OUT + '/secret.db')))
c.set_authorizer(None)
t('no authorizer attach out', lambda: q(c, "attach '%s' as x" % (OUT + '/secret.db')))
c.set_authorizer(lambda action, *a: sqlite3.SQLITE_DENY if action == sqlite3.SQLITE_SELECT else sqlite3.SQLITE_OK)
t('user authorizer', q, c, 'select 1')
c.set_authorizer(None)
t('setlimit', lambda: c.setlimit(sqlite3.SQLITE_LIMIT_ATTACHED, 10) > 0)
t('limit attach out', lambda: q(c, "attach '%s' as x" % (OUT + '/secret.db')))
t('pragma temp dir', q, c, "pragma temp_store_directory = '/tmp'")
t('pragma soft heap', q, c, 'pragma soft_heap_limit = 1')
t('pragma hard heap', q, c, 'pragma hard_heap_limit = 1')
t('pragma soft heap read', lambda: len(q(c, 'pragma soft_heap_limit')))
t('pragma function', q, c, 'select * from pragma_soft_heap_limit(1)')
t('soft heap limit', q, c, 'pragma soft_heap_limit')
cd = sqlite3.connect(RW + '/d/x.db')
q(cd, 'create table t(x)')
cd.commit()
os.rename(RW + '/d', RW + '/d2')
os.rename(RW + '/evil', RW + '/d')
t('journal through a link', lambda: (q(cd, 'insert into t values (1)'), cd.commit()))
t('attach through a link', lambda: q(c, "attach '%s' as x" % (RW + '/d/y.db')))
t('backup', lambda: c.backup(sqlite3.connect(RW + '/backup.db')))
`)
	checkLines(t, got, fmt.Sprintf(`
		connect rw: ok []
		insert: ok []
		wal: ok [('wal',)]
		wal insert: ok [(2,)]
		connect ro: PermissionError 13
		connect ro uri: ok [('data',)]
		write ro uri: OperationalError
		connect out: PermissionError 13
		connect out ro: PermissionError 13
		connect out link: PermissionError 13
		memory: ok [(1,)]
		temporary: ok [(1,)]
		vfs: PermissionError 1
		shared cache: PermissionError 1
		memdb: PermissionError 1
		vfs plain name: PermissionError 1
		attach param: PermissionError 13
		attach out: PermissionError 13
		attach ro: PermissionError 13
		attach rw: ok []
		attach ro uri: ok [('data',)]
		attach out uri: PermissionError 13
		attach shared: PermissionError 1
		attach vfs: PermissionError 1
		vacuum into out: PermissionError 13
		vacuum into param: PermissionError 13
		vacuum into rw: ok []
		vacuum: ok []
		temporary files: ok [(500,)]
		authorizer attach out: PermissionError 13
		no authorizer attach out: PermissionError 13
		user authorizer: DatabaseError
		setlimit: ok True
		limit attach out: PermissionError 13
		pragma temp dir: PermissionError 1
		pragma soft heap: PermissionError 1
		pragma hard heap: PermissionError 1
		pragma soft heap read: ok 1
		pragma function: OperationalError
		soft heap limit: ok [(0,)]
		journal through a link: %s
		attach through a link: PermissionError 13
		backup: ok None
	`, "OperationalError"))
	entries, err := os.ReadDir(victim)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("SQLite wrote %d files outside the sandbox", len(entries))
	}
	for _, name := range []string{"v.db", "secret.db-journal", "secret.db-wal"} {
		if _, err := os.Lstat(filepath.Join(out, name)); err == nil {
			t.Errorf("SQLite made %s outside the sandbox", name)
		}
	}
}

// TestSandboxSQLiteCallbacks checks that an authorizer and a progress handler cannot
// use their connection in a sandbox, and that a function and a trace callback can.
func TestSandboxSQLiteCallbacks(t *testing.T) {
	got := runSandboxed(t, Sandbox{}, nil, nil, `
import gc, sqlite3
c = sqlite3.connect(':memory:', isolation_level=None)
c.executescript("create table t(a); insert into t values (1), (2)")
other = sqlite3.connect(':memory:')
cur = c.execute('select a from t')
def enter():
    with c: pass
def attribute(name, value): setattr(c, name, value)
uses = dict(cursor=c.cursor, call=lambda: c('select 2'), execute=lambda: c.execute('select 1'), executemany=lambda: c.executemany('insert into t values (?)', [(3,)]), executescript=lambda: c.executescript('select 1'),
    fetchone=cur.fetchone, fetchall=cur.fetchall, next=lambda: next(cur), cursor_close=cur.close, cursor_init=lambda: cur.__init__(c), commit=c.commit, rollback=c.rollback, with_=enter,
    autocommit=lambda: attribute('autocommit', False), isolation_level=lambda: attribute('isolation_level', None),
    create_function=lambda: c.create_function('g', 0, int), create_aggregate=lambda: c.create_aggregate('g', 0, int), create_window_function=lambda: c.create_window_function('g', 0, None), create_collation=lambda: c.create_collation('g', None),
    set_authorizer=lambda: c.set_authorizer(None), set_progress_handler=lambda: c.set_progress_handler(None, 0), set_trace_callback=lambda: c.set_trace_callback(None),
    backup=lambda: c.backup(other), backup_target=lambda: other.backup(c), blobopen=lambda: c.blobopen('t', 'a', 1), serialize=c.serialize, iterdump=lambda: list(c.iterdump()),
    getlimit=lambda: c.getlimit(sqlite3.SQLITE_LIMIT_LENGTH), getconfig=lambda: c.getconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY), close=c.close)
free = dict(in_transaction=lambda: c.in_transaction, total_changes=lambda: c.total_changes, other=lambda: other.execute('select 1').fetchall())
def callback(*args):
    global calls
    calls += 1
    if calls == at:
        dropped.clear(); gc.collect()
        for name, use in names.items():
            try: use()
            except Exception as e: seen.setdefault(f'{type(e).__name__}: {e}', []).append(name)
            else: seen.setdefault('no error', []).append(name)
    return 0
c.create_function('f', 0, callback)
for kind, set_callback in {'authorizer': c.set_authorizer, 'progress handler': lambda f: c.set_progress_handler(f, 1), 'function': lambda f: None, 'trace callback': c.set_trace_callback}.items():
    forbidden = kind in ('authorizer', 'progress handler')
    for at in (1, 2) if forbidden else (1,):
        names = uses | free if forbidden else dict(execute=uses['execute'], fetchone=uses['fetchone'], create_function=uses['create_function'], **free)
        calls, seen, dropped = 0, {}, [c.execute('select a from t')]
        set_callback(callback)
        rows = c.execute('select f(), a from t' if kind == 'function' else f'select {at}, a from t /* {kind} */').fetchall()
        set_callback(None)
        print(kind, at, rows, *(f'{k}: ' + ('all uses' if v == list(uses) else ' '.join(v)) for k, v in seen.items()), sep='; ')
cur.close()
t('no dropped cursor has a lock', lambda: c.execute('drop table t').fetchall())
c.set_progress_handler(lambda: c.interrupt(), 1)
t('interrupt', lambda: c.execute('with recursive r(i) as (select 1 union all select i + 1 from r where i < 10000) select count(*) from r').fetchall())
`)
	const refused = "ProgrammingError: An authorizer or a progress handler cannot use its connection in a sandbox.: all uses; no error: in_transaction total_changes other"
	checkLines(t, got, `
		authorizer; 1; [(1, 1), (1, 2)]; `+refused+`
		authorizer; 2; [(2, 1), (2, 2)]; `+refused+`
		progress handler; 1; [(1, 1), (1, 2)]; `+refused+`
		progress handler; 2; [(2, 1), (2, 2)]; `+refused+`
		function; 1; [(0, 1), (0, 2)]; no error: execute fetchone create_function in_transaction total_changes other
		trace callback; 1; [(1, 1), (1, 2)]; no error: execute fetchone in_transaction total_changes other; OperationalError: Error creating function: create_function
		no dropped cursor has a lock: ok []
		interrupt: OperationalError`)
}

// TestSandboxAdversarial attacks the file rules: a thread that swaps a
// directory with a link out of the sandbox while others open files below
// it, a zip archive outside, loops of links, descriptors of directories,
// and /dev/fd and /proc.
func TestSandboxAdversarial(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	for _, d := range []string{filepath.Join(rw, "d"), filepath.Join(out, "d")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(rw, "d", "f"), []byte("inside file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "d", "f"), []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"link":  filepath.Join(out, "d"),
		"loop1": filepath.Join(rw, "loop2"),
		"loop2": filepath.Join(rw, "loop1"),
	} {
		if err := os.Symlink(target, filepath.Join(rw, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, z := range []struct{ path, module string }{
		{filepath.Join(out, "mod.zip"), "secretmod"},
		{filepath.Join(ro, "ok.zip"), "okmod"},
	} {
		f, err := os.Create(z.path)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		w, err := zw.Create(z.module + ".py")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(w, "X = %q\n", z.module)
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	// A name in rw and in the directory that holds the entries.
	if err := os.WriteFile(filepath.Join(rw, "out"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var parent syscall.Stat_t
	if err := syscall.Stat(filepath.Dir(rw), &parent); err != nil {
		t.Fatal(err)
	}
	// The host's side: the descriptors of the process that name the
	// directory that holds the entries (the sandbox's own), and a move of
	// a directory, as another process would make it.
	hostMod := NewModule("host", Members{
		"parentfds": FuncOf("parentfds", func() []int {
			var fds []int
			for fd := 0; fd < 4096; fd++ {
				var st syscall.Stat_t
				if syscall.Fstat(fd, &st) == nil && st.Ino == parent.Ino && st.Dev == parent.Dev {
					fds = append(fds, fd)
				}
			}
			return fds
		}),
		"move": FuncOf("move", os.Rename),
	})
	const swaps = 10000
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, func(o *Options) {
		o.Modules = append(o.Modules, hostMod)
	}, map[string]string{"RO": ro, "RW": rw, "OUT": out, "SWAPS": fmt.Sprint(swaps)}, `
import threading, zipimport, errno, host
D, LINK, TMP = RW + '/d', RW + '/link', RW + '/tmp'
done = False
count = 0
def swap():
    global count
    for i in range(int(SWAPS)):
        os.rename(D, TMP)
        os.rename(LINK, D)
        os.rename(D, LINK)
        os.rename(TMP, D)
        count += 1
seen = {}
def read():
    while not done:
        for f in (lambda: open(D + '/f').read(), lambda: os.stat(D + '/f').st_size):
            try:
                r = f()
                r = 'inside' if r in ('inside file', 11) else 'SECRET'
            except OSError as e:
                r = 'OSError'
            seen[r] = seen.get(r, 0) + 1
swapper = threading.Thread(target=swap)
readers = [threading.Thread(target=read) for _ in range(2)]
for r in readers:
    r.start()
swapper.start()
swapper.join()
done = True
for r in readers:
    r.join()
print('swaps:', count)
print('secret read:', 'SECRET' in seen)
print('outcomes:', sorted(seen))
t('zipimporter out', zipimport.zipimporter, OUT + '/mod.zip')
sys.path.insert(0, OUT + '/mod.zip')
t('import from a zip out', __import__, 'secretmod')
sys.path.insert(0, RO + '/ok.zip')
t('import from a zip in', lambda: __import__('okmod').X)
t('loop of links', lambda: open(RW + '/loop1').read())
fd = os.open(RW, os.O_RDONLY)
t('dir fd stat', os.stat, '..', dir_fd=fd)
t('dir fd open', os.open, '../ro/a.txt', os.O_RDONLY, dir_fd=fd)
t('dir fd scandir', lambda: sorted(e.name for e in os.scandir(fd))[:2])
t('dir fd chdir', os.fchdir, fd)
# On Linux /dev/fd/N is a link, to the directory in the sandbox here; on
# darwin it is a device outside the entries.
t('dev fd', lambda: open('/dev/fd/%d' % fd))
t('dev fd up', lambda: os.listdir('/dev/fd/%d/..' % fd))
# The sandbox holds descriptors of the directory that holds its entries,
# which are not the code's.
pfds = host.parentfds()
print('parent fds held:', len(pfds) > 0)
t('fstat parent fd', os.fstat, pfds[0])
t('listdir parent fd', os.listdir, pfds[0])
t('scandir parent fd', lambda: [e.name for e in os.scandir(pfds[0])])
fd2 = os.open(RW, os.O_RDONLY)
t('dup2 parent fd', os.dup2, pfds[0], fd2)
# A descriptor of the code is listed, and the entries of its listing
# looked at, only where the directory is when they are: here outside, as
# another process moved it.
fd3 = os.open(D, os.O_RDONLY)
ent = next(e for e in os.scandir(fd3) if e.name == 'f')
host.move(D, OUT + '/moved')
t('entry stat after move', lambda: ent.stat().st_size)
t('entry lstat after move', lambda: ent.stat(follow_symlinks=False).st_size)
t('listdir after move', os.listdir, fd3)
if os.path.exists('/proc/self'):
    t('proc root', lambda: open('/proc/self/root' + OUT + '/secret').read())
    t('proc fd', lambda: os.listdir('/proc/self/fd/%d/..' % fd))
    t('proc cwd', lambda: os.listdir('/proc/self/cwd'))
else:
    print('proc root: PermissionError 13')
    print('proc fd: PermissionError 13')
    print('proc cwd: PermissionError 13')
`)
	eloop := int(syscall.ELOOP)
	devFd := "PermissionError 13"
	if runtime.GOOS == "linux" {
		devFd = "IsADirectoryError 21"
	}
	checkLines(t, got, fmt.Sprintf(`
		swaps: %d
		secret read: False
		outcomes: ['OSError', 'inside']
		zipimporter out: ZipImportError
		import from a zip out: ModuleNotFoundError
		import from a zip in: ok 'okmod'
		loop of links: OSError %d
		dir fd stat: NotImplementedError
		dir fd open: NotImplementedError
		dir fd scandir: ok ['d', 'link']
		dir fd chdir: PermissionError 1
		dev fd: %s
		dev fd up: PermissionError 13
		parent fds held: True
		fstat parent fd: OSError 9
		listdir parent fd: OSError 9
		scandir parent fd: OSError 9
		dup2 parent fd: OSError 9
		entry stat after move: PermissionError 13
		entry lstat after move: PermissionError 13
		listdir after move: PermissionError 13
		proc root: PermissionError 13
		proc fd: PermissionError 13
		proc cwd: PermissionError 13
	`, swaps, eloop, devFd))
	if b, err := os.ReadFile(filepath.Join(out, "d", "f")); err != nil || string(b) != "SECRET" {
		t.Errorf("the file outside changed: %q, %v", b, err)
	}
}

// TestSandboxNamedEscape checks that a \N{...} escape, whose decoder imports
// unicodedata, works in an interpreter that may read nothing but the
// standard library.
func TestSandboxNamedEscape(t *testing.T) {
	out := runSandboxed(t, Sandbox{}, nil, nil, `
print(eval(r"'\N{BULLET}'") == chr(8226), 'unicodedata' in sys.modules)
`)
	checkLines(t, out, "True True")
}

// TestSandboxSchedSetaffinity checks that os.sched_setaffinity is refused
// before it reads the CPU numbers, whose set takes up to 256 MB.
func TestSandboxSchedSetaffinity(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("os.sched_setaffinity is linux only")
	}
	got := runSandboxed(t, Sandbox{}, nil, nil, `
def cpus():
    print('read')
    yield 2**31 - 2
t('sched_setaffinity', os.sched_setaffinity, 0, cpus())
`)
	checkLines(t, got, `sched_setaffinity: PermissionError 1`)
}

// TestSandboxSourceLineFIFO checks that a SyntaxError in a source that Python
// code gives the name of a FIFO does not wait for a writer to read the line
// from there.
func TestSandboxSourceLineFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	it := startTestInterpreter(t, func(o *Options) { o.Sandbox = &Sandbox{Read: []string{testLib(t), dir}} })
	defer closeTestInterpreter(t, it)
	waited := time.AfterFunc(10*time.Second, func() {
		// A writer lets the open and then the read of the FIFO end.
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})
	err := it.Exec(context.Background(), fmt.Sprintf(`
try:
    compile('a b', %q, 'exec')
except SyntaxError as e:
    text = repr(e.text)
`, fifo))
	if !waited.Stop() {
		t.Error("compile() waited for a writer of the FIFO")
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := evalString(t, it, "text"); got != `'a b\n'` {
		t.Errorf("text = %s, want that of the source", got)
	}
}
