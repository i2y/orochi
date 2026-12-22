//go:build darwin || linux

package vm

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// runPosixProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has posix, and returns what it wrote to the standard
// output and error. A panic of the interpreter fails the test.
func runPosixProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		mod := PyInit_posix(ts)
		if mod.IsNULL() || _PyImport_SetModuleString(ts, "posix", mod) < 0 {
			failure = "module posix: " + formatExceptionForPanic(ts)
			return
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// posixPrelude is the start of the programs of the posix tests: D is a
// new directory (its real path), and show prints the result of a call, or
// its exception, with D written <D>.
const posixPrelude = `
import posix, sys
D = POSIX_TEST_DIR
DB = D.encode()
def norm(x):
    if isinstance(x, str):
        return x.replace(D, '<D>')
    if isinstance(x, bytes):
        if x[:len(DB)] == DB:
            return b'<D>' + x[len(DB):]
        return x
    if isinstance(x, tuple):
        return tuple(norm(i) for i in x)
    if isinstance(x, list):
        return [norm(i) for i in x]
    return x
def exc(e):
    s = type(e).__name__ + ' ' + repr(norm(str(e)))
    if isinstance(e, OSError):
        s += ' errno=%r filename=%r filename2=%r' % (e.errno, norm(e.filename), norm(e.filename2))
    return s
def show(label, f, *args, **kw):
    try:
        r = f(*args, **kw)
    except BaseException as e:
        print(label, 'EXC', exc(e))
    else:
        print(label, repr(norm(r)))
`

// posixKnownMissing are the names of CPython's posix module on darwin and
// linux that orochi leaves out (see the top of posixmodule.go).
var posixKnownMissing = []string{
	"fork", "forkpty",
}

// posixKnownMissingFunctions are the HAVE_* names of CPython's
// _have_functions that orochi's leaves out.
var posixKnownMissingFunctions = []string{}

// posixKnownExtra are the names of orochi's posix module that CPython's lacks:
// the spawn functions, which CPython's os.py makes from os.fork (see the top
// of posixmodule_spawn_unix.go).
var posixKnownExtra = []string{
	"P_NOWAIT", "P_NOWAITO", "P_WAIT", "spawnv", "spawnve", "spawnvp", "spawnvpe",
}

// posixProgram returns the program src after posixPrelude, for the new
// directory dir.
func posixProgram(dir, src string) string {
	return strings.Replace(posixPrelude, "POSIX_TEST_DIR", fmt.Sprintf("%q", dir), 1) + src
}

// posixTestDir returns a new directory for a run of a program, by its real
// path (getcwd and scandir report real paths).
func posixTestDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// checkPosixProgram runs src (after posixPrelude) with CPython and with
// orochi, each in a directory of its own, and compares what they print.
// The lines that start with a word of special are compared by the
// function special gives instead.
func checkPosixProgram(t *testing.T, src string, special map[string]func(t *testing.T, got, want string)) {
	t.Helper()
	wantOut, wantErr, status := runCPythonFull(t, posixProgram(posixTestDir(t), src))
	if status != 0 {
		t.Fatalf("CPython exited with %d:\n%s", status, wantErr)
	}
	// orochi changes the working directory of the process: restore it.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(wd)
	gotOut, gotErr := runPosixProgram(t, posixProgram(posixTestDir(t), src))
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
	pick := func(out string) (string, map[string]string) {
		var rest []string
		lines := map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			word, _, _ := strings.Cut(line, " ")
			if _, ok := special[word]; ok {
				lines[word] = line
				continue
			}
			rest = append(rest, line)
		}
		return strings.Join(rest, "\n"), lines
	}
	got, gotSpecial := pick(gotOut)
	want, wantSpecial := pick(wantOut)
	if got != want {
		t.Errorf("stdout differs:\n%s", lineDiff(got, want))
	}
	for word, compare := range special {
		compare(t, gotSpecial[word], wantSpecial[word])
	}
}

// posixWords returns the words of line after its first.
func posixWords(line string) []string {
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil
	}
	return f[1:]
}

// posixCompareSets compares the words of the lines got and want, but for
// the words of want in missing, which got must not have.
func posixCompareSets(t *testing.T, what string, got, want string, missing []string) {
	t.Helper()
	g, w := posixWords(got), posixWords(want)
	var wantKept []string
	for _, name := range w {
		if !slices.Contains(missing, name) {
			wantKept = append(wantKept, name)
		}
	}
	if !slices.Equal(g, wantKept) {
		t.Errorf("%s:\n got %v\nwant %v", what, g, wantKept)
	}
}

func TestPosixModule(t *testing.T) {
	checkPosixProgram(t, `
names = sorted(dir(posix))
print('NAMES', *names)
for n in names:
    v = getattr(posix, n)
    if type(v) is int and n not in ('P_NOWAIT', 'P_NOWAITO', 'P_WAIT'):
        print('const', n, v)
print('HAVE', *posix._have_functions)
print(posix.__name__, posix.__doc__[:40], posix.error is OSError)
print(type(posix.environ).__name__, type(posix.uname()).__name__)
for T in (posix.stat_result, posix.statvfs_result, posix.terminal_size,
          posix.times_result, posix.uname_result, posix.waitid_result):
    print(T.__name__, T.__module__, T.__qualname__, T.n_sequence_fields,
          T.n_fields, T.n_unnamed_fields, T.__match_args__)
    print(repr(T.__doc__))
for T in (posix.DirEntry, type(posix.scandir(D))):
    print(T.__name__, T.__module__, T.__qualname__, repr(T.__doc__))
    show('new', T)
print(repr(posix.DirEntry[int]))
`, map[string]func(t *testing.T, got, want string){
		"NAMES": func(t *testing.T, got, want string) {
			var common []string
			for _, name := range strings.Fields(got) {
				if !slices.Contains(posixKnownExtra, name) {
					common = append(common, name)
				}
			}
			if extra := len(strings.Fields(got)) - len(common); extra != len(posixKnownExtra) {
				t.Errorf("%d names of posixKnownExtra, want %d", extra, len(posixKnownExtra))
			}
			posixCompareSets(t, "the names of posix", strings.Join(common, " "), want, posixKnownMissing)
		},
		"HAVE": func(t *testing.T, got, want string) {
			posixCompareSets(t, "_have_functions", got, want, posixKnownMissingFunctions)
		},
	})
}

func TestPosixStat(t *testing.T) {
	checkPosixProgram(t, `
p = D + '/file'
fd = posix.open(p, posix.O_WRONLY | posix.O_CREAT | posix.O_TRUNC, 0o644)
print(posix.write(fd, b'hello'))
posix.close(fd)
posix.utime(p, ns=(1700000000123456789, 1600000000987654321))
st = posix.stat(p)
print(st.st_mode, st.st_size, st.st_nlink, st.st_uid == posix.getuid(),
      st.st_gid == posix.getgid())
print(st.st_atime, st.st_mtime, st.st_atime_ns, st.st_mtime_ns, st[7], st[8])
print(type(st.st_ino), type(st.st_dev), type(st.st_ctime), type(st.st_ctime_ns),
      st.st_blksize > 0, st.st_blocks, st.st_rdev)
print(len(st), [type(x).__name__ for x in st])
for n in ('st_flags', 'st_gen', 'st_birthtime', 'st_birthtime_ns', 'st_fstype',
          'st_rsize', 'st_creator', 'st_type', 'st_file_attributes', 'st_reparse_tag'):
    print(n, hasattr(st, n), type(getattr(st, n, None)).__name__)
st2 = posix.stat(p.encode())
print(st2.st_mtime_ns == st.st_mtime_ns, st2.st_ino == st.st_ino)
fd = posix.open(p, posix.O_RDONLY)
st3 = posix.fstat(fd)
st4 = posix.stat(fd)
print(st3.st_ino == st.st_ino, st4.st_ino == st.st_ino, st3.st_mtime_ns)
posix.close(fd)

# The float times of many nanosecond times.
x = 12345
for i in range(400):
    x = (x * 1103515245 + 12345) % 2**31
    sec = (x % 7) if i % 3 == 0 else (x % 2**20 if i % 3 == 1 else x * 3)
    x = (x * 1103515245 + 12345) % 2**31
    nsec = x % 1000000000
    posix.utime(p, ns=(sec * 10**9 + nsec, (sec + 1) * 10**9 + nsec // 3))
    st = posix.stat(p)
    print(repr(st.st_atime), repr(st.st_mtime), st.st_atime_ns, st.st_mtime_ns)
posix.utime(p, (1.5, 2.25))
st = posix.stat(p)
print(st.st_atime, st.st_mtime, st.st_atime_ns, st.st_mtime_ns)
posix.utime(p, (-1.5, 3))
st = posix.stat(p)
print(st.st_atime, st.st_mtime, st.st_atime_ns, st.st_mtime_ns)
posix.utime(p, (1, 2.000000000999))
print(posix.stat(p).st_mtime_ns)

# Symbolic links.
posix.symlink('file', D + '/link')
posix.symlink('nowhere', D + '/dangling')
print(posix.readlink(D + '/link'), posix.readlink(DB + b'/link'))
lst = posix.lstat(D + '/link')
print(lst.st_mode, lst.st_size, lst.st_ino != posix.stat(p).st_ino)
print(posix.stat(D + '/link', follow_symlinks=False).st_ino == lst.st_ino)
show('stat dangling', posix.stat, D + '/dangling')
print(posix.lstat(D + '/dangling').st_size)
posix.utime(D + '/link', ns=(5, 6), follow_symlinks=False)
print(posix.lstat(D + '/link').st_mtime_ns, posix.stat(p).st_mtime_ns)

# dir_fd.
dfd = posix.open(D, posix.O_RDONLY)
print(posix.stat('file', dir_fd=dfd).st_size)
print(posix.stat('link', dir_fd=dfd, follow_symlinks=False).st_mode)
print(posix.readlink('link', dir_fd=dfd))
print(posix.access('file', posix.R_OK, dir_fd=dfd))
posix.mkdir('sub', 0o755, dir_fd=dfd)
posix.rename('sub', 'sub2', src_dir_fd=dfd, dst_dir_fd=dfd)
posix.link('file', 'hard', src_dir_fd=dfd, dst_dir_fd=dfd)
print(posix.stat(p).st_nlink)
posix.symlink('file', 'l2', dir_fd=dfd)
posix.utime('file', ns=(7, 8), dir_fd=dfd)
print(posix.stat(p).st_mtime_ns)
posix.chmod('file', 0o600, dir_fd=dfd)
print(posix.stat(p).st_mode)
print(sorted(posix.listdir(dfd)))
posix.unlink('l2', dir_fd=dfd)
posix.unlink('hard', dir_fd=dfd)
posix.rmdir('sub2', dir_fd=dfd)
show('unlink missing', posix.unlink, 'missing', dir_fd=dfd)
show('rmdir missing', posix.rmdir, 'missing', dir_fd=dfd)
show('mkdir exists', posix.mkdir, 'file', dir_fd=dfd)
print(sorted(posix.listdir(dfd)))
posix.close(dfd)
show('stat bad dir_fd', posix.stat, 'file', dir_fd=1000000)
show('stat str dir_fd', posix.stat, 'file', dir_fd='a')
show('stat float dir_fd', posix.stat, 'file', dir_fd=1.5)
show('stat fd dir_fd', posix.stat, 0, dir_fd=3)
show('stat fd nofollow', posix.stat, 0, follow_symlinks=False)

# The stat_result type.
r = posix.stat_result(tuple(range(10)))
print(r)
print(r.st_atime, r.st_mtime, r.st_ctime, r.st_atime_ns, r.st_mtime_ns)
r = posix.stat_result(tuple(range(10)) + (1.5, 2.5, 3.5))
print(r.st_atime, r.st_mtime, r.st_ctime, r[7], r[8])
r = posix.stat_result(tuple(range(10)), {'st_atime_ns': 7})
print(r.st_atime_ns, r.st_atime)
show('stat_result short', posix.stat_result, (1, 2, 3))
show('stat_result long', posix.stat_result, tuple(range(30)))
show('stat_result reduce', lambda: posix.stat_result(tuple(range(10))).__reduce__()[1][0])
`, nil)
}

func TestPosixErrors(t *testing.T) {
	checkPosixProgram(t, `
p = D + '/file'
posix.close(posix.open(p, posix.O_WRONLY | posix.O_CREAT, 0o644))
class P:
    def __fspath__(self):
        return D + '/file'
class PB:
    def __fspath__(self):
        return DB + b'/file'
class Bad:
    def __fspath__(self):
        return 1
class S(str):
    pass
class B(bytes):
    pass
show('stat missing', posix.stat, D + '/nope')
show('stat none', posix.stat, None)
show('stat list', posix.stat, [])
show('stat null', posix.stat, 'a\0b')
show('stat bytes null', posix.stat, b'a\0b')
show('stat float', posix.stat, 1.5)
show('stat no args', posix.stat)
show('stat two args', posix.stat, 'a', 'b')
show('stat bad keyword', posix.stat, 'a', foo=1)
show('stat path keyword', lambda: posix.stat(path=p).st_size)
show('stat pathlike', lambda: posix.stat(P()).st_size)
show('stat pathlike bytes', lambda: posix.stat(PB()).st_size)
show('stat bad pathlike', posix.stat, Bad())
show('stat str subclass', lambda: posix.stat(S(p)).st_size)
show('stat bytes subclass', lambda: posix.stat(B(p.encode())).st_size)
show('stat empty', posix.stat, '')
show('lstat fd', posix.lstat, 0)
show('fspath str', posix.fspath, 'a')
show('fspath bytes', posix.fspath, b'a')
show('fspath str subclass', lambda: type(posix.fspath(S('a'))).__name__)
show('fspath pathlike', posix.fspath, P())
show('fspath int', posix.fspath, 1)
show('fspath bad', posix.fspath, Bad())
show('fspath none', posix.fspath, None)
show('listdir file', posix.listdir, p)
show('listdir missing', posix.listdir, D + '/nope')
show('listdir int', posix.listdir, 1000000)
show('mkdir exists', posix.mkdir, D)
show('mkdir missing parent', posix.mkdir, D + '/a/b')
show('rmdir not empty', posix.rmdir, D)
show('rmdir file', posix.rmdir, p)
show('rename missing', posix.rename, D + '/nope', D + '/nope2')
show('rename mixed', posix.rename, D + '/nope', DB + b'/nope2')
show('replace missing', posix.replace, D + '/nope', D + '/nope2')
show('link missing', posix.link, D + '/nope', D + '/nope2')
show('symlink exists', posix.symlink, 'x', p)
show('open excl', posix.open, p, posix.O_CREAT | posix.O_EXCL | posix.O_WRONLY)
show('open missing', posix.open, D + '/nope', posix.O_RDONLY)
show('open bad flags', posix.open, p, 'x')
show('close bad', posix.close, -1)
show('close huge', posix.close, 2**40)
show('close float', posix.close, 1.5)
show('fstat bad', posix.fstat, 1000000)
show('read bad', posix.read, 1000000, 1)
show('read negative', posix.read, 0, -1)
show('write bad', posix.write, 1000000, b'x')
show('write str', posix.write, 1, 'x')
show('lseek bad', posix.lseek, 1000000, 0, 0)
show('lseek bad whence', posix.lseek, 0, 0, 'x')
show('chdir file', posix.chdir, p)
show('chdir missing', posix.chdir, D + '/nope')
show('readlink not link', posix.readlink, p)
show('readlink missing', posix.readlink, D + '/nope')
show('unlink missing', posix.unlink, D + '/nope')
show('remove missing', posix.remove, D + '/nope')
show('unlink dir', lambda: type(posix.unlink(D)))
show('utime both', posix.utime, p, (1, 2), ns=(1, 2))
show('utime times int', posix.utime, p, 5)
show('utime times short', posix.utime, p, (1,))
show('utime times str', posix.utime, p, ('a', 1))
show('utime ns int', posix.utime, p, ns=5)
show('utime ns float', posix.utime, p, ns=(1.5, 2))
show('utime fd nofollow', posix.utime, 0, follow_symlinks=False)
show('utime missing', posix.utime, D + '/nope')
show('access bad mode', posix.access, p, 'r')
show('access missing', posix.access, D + '/nope', posix.F_OK)
show('access', posix.access, p, posix.R_OK | posix.W_OK)
show('access effective', posix.access, p, posix.R_OK, effective_ids=True)
show('chmod bad mode', posix.chmod, p, 'x')
show('chmod missing', posix.chmod, D + '/nope', 0o644)
show('chown bad uid', posix.chown, p, 'x', -1)
show('chown big uid', posix.chown, p, 2**40, -1)
show('chown negative uid', posix.chown, p, -2, -1)
show('chown same', posix.chown, p, -1, -1)
show('chown own', posix.chown, p, posix.getuid(), posix.getgid())
show('lchown own', posix.lchown, p, posix.getuid(), -1)
show('fchown bad', posix.fchown, 1000000, -1, -1)
show('truncate missing', posix.truncate, D + '/nope', 0)
show('truncate negative', posix.truncate, p, -1)
show('ftruncate bad', posix.ftruncate, 1000000, 0)
show('umask bad', posix.umask, 'x')
show('kill bad signal', posix.kill, posix.getpid(), 1000)
show('kill zero', posix.kill, posix.getpid(), 0)
show('waitpid not child', posix.waitpid, 1, posix.WNOHANG)
show('urandom negative', posix.urandom, -1)
show('urandom', lambda: (len(posix.urandom(0)), len(posix.urandom(1000)), type(posix.urandom(3))))
show('putenv empty', posix.putenv, '', 'x')
show('putenv equal', posix.putenv, 'A=B', 'x')
show('putenv null', posix.putenv, 'A\0', 'x')
show('putenv value null', posix.putenv, 'A', 'x\0')
show('putenv int', posix.putenv, 1, 'x')
show('unsetenv empty', posix.unsetenv, '')
show('unsetenv equal', posix.unsetenv, 'A=B')
show('unsetenv missing', posix.unsetenv, 'OROCHI_NO_SUCH_VARIABLE')
show('register_at_fork none', posix.register_at_fork)
show('register_at_fork positional', posix.register_at_fork, len)
show('register_at_fork bad', posix.register_at_fork, before=1)
show('register_at_fork bad child', posix.register_at_fork, after_in_child=1)
show('register_at_fork', posix.register_at_fork, before=len, after_in_parent=len)
show('get_terminal_size bad', posix.get_terminal_size, 1000000)
show('get_inheritable bad', posix.get_inheritable, 1000000)
show('set_inheritable bad', posix.set_inheritable, 1000000, True)
show('get_blocking bad', posix.get_blocking, 1000000)
show('set_blocking bad', posix.set_blocking, 1000000, True)
show('dup bad', posix.dup, 1000000)
show('dup2 bad', posix.dup2, 1000000, 1000001)
show('dup2 negative', posix.dup2, 0, -1)
show('device_encoding bad', posix.device_encoding, 1000000)
show('isatty bad', posix.isatty, 1000000)
show('fsync bad', posix.fsync, 1000000)
show('fsync object', posix.fsync, P())
show('fchdir bad', posix.fchdir, 1000000)
show('fchmod bad', posix.fchmod, 1000000, 0o644)
show('strerror', lambda: [posix.strerror(i) for i in range(0, 110)])
show('strerror big', lambda: (posix.strerror(1000), posix.strerror(-1)))
show('strerror bad', posix.strerror, 'x')
show('_exit bad', posix._exit, 'x')
show('scandir missing', posix.scandir, D + '/nope')
show('scandir file', posix.scandir, p)
show('scandir bad', posix.scandir, 1.5)
show('closerange bad', posix.closerange, 'a', 1)
show('pipe extra', posix.pipe, 1)
show('cpu_count extra', posix.cpu_count, 1)
show('times extra', posix.times, 1)
`, nil)
}

func TestPosixDirectories(t *testing.T) {
	checkPosixProgram(t, `
for name in ('b', 'a', 'c.txt', 'dir'):
    if name == 'dir':
        posix.mkdir(D + '/' + name)
    else:
        fd = posix.open(D + '/' + name, posix.O_WRONLY | posix.O_CREAT, 0o644)
        posix.write(fd, name.encode() * 3)
        posix.close(fd)
posix.symlink('a', D + '/la')
posix.symlink('dir', D + '/ldir')
posix.symlink('nowhere', D + '/dangling')
print(sorted(posix.listdir(D)))
print(sorted(posix.listdir(DB)))
print(sorted(posix.listdir(path=D + '/')))
print(posix.listdir(D + '/dir'))
fd = posix.open(D, posix.O_RDONLY)
print(sorted(posix.listdir(fd)))
print(sorted(posix.listdir(fd)))
posix.close(fd)

with posix.scandir(D) as it:
    print(type(it).__name__)
    entries = sorted(it, key=lambda e: e.name)
for e in entries:
    print(repr(e), e.name, norm(e.path), norm(posix.fspath(e)), e.is_dir(), e.is_file(),
          e.is_symlink(), e.is_dir(follow_symlinks=False),
          e.is_file(follow_symlinks=False), e.is_junction(),
          e.inode() == posix.lstat(e.path).st_ino)
    try:
        st = e.stat()
        print('  stat', st.st_mode, st.st_size, st.st_ino == posix.stat(e.path).st_ino, e.stat() is st)
    except OSError as err:
        print('  stat', exc(err))
    st = e.stat(follow_symlinks=False)
    print('  lstat', st.st_mode, st.st_size, st.st_ino == e.inode())
for e in sorted(posix.scandir(DB), key=lambda e: e.name):
    print(repr(e), e.name, norm(e.path), type(e.inode()))
fd = posix.open(D, posix.O_RDONLY)
for e in sorted(posix.scandir(fd), key=lambda e: e.name):
    print(repr(e), e.name, e.path, e.is_file(), e.is_symlink(), e.stat(follow_symlinks=False).st_size)
print(sorted(e.name for e in posix.scandir(fd)))
posix.close(fd)
it = posix.scandir(D + '/dir')
show('next empty', next, it)
it.close()
it.close()
it = posix.scandir(D)
next(it)
it.close()
show('next closed', next, it)
it = posix.scandir(D)
with it:
    pass
show('next after with', next, it)
show('enter twice', lambda: it.__enter__() is it)
print(sorted(e.name for e in posix.scandir(path=D)))
show('scandir bytes fd', lambda: [e.name for e in posix.scandir(D + '/dir')])

# The working directory.
wd = posix.getcwd()
posix.chdir(D)
print(norm(posix.getcwd()), norm(posix.getcwdb()))
print(sorted(posix.listdir()), sorted(posix.listdir(None)), sorted(posix.listdir('.')))
print(sorted(e.name for e in posix.scandir()))
print(sorted(e.path for e in posix.scandir()))
print(sorted(e.path for e in posix.scandir('.')))
print(sorted(e.path for e in posix.scandir(b'.')))
posix.chdir('dir')
print(norm(posix.getcwd()))
fd = posix.open('..', posix.O_RDONLY)
posix.fchdir(fd)
print(norm(posix.getcwd()))
posix.chdir(D + '/dir')
posix.chdir(fd)
print(norm(posix.getcwd()))
posix.close(fd)
posix.mkdir(D + '/gone')
posix.chdir(D + '/gone')
posix.rmdir(D + '/gone')
show('getcwd removed', posix.getcwd)
show('getcwdb removed', posix.getcwdb)
posix.chdir(wd)

# Renames and removals.
posix.rename(D + '/c.txt', D + '/d.txt')
posix.replace(D + '/d.txt', D + '/b')
print(sorted(posix.listdir(D)))
show('rename over dir', posix.rename, D + '/b', D + '/dir')
posix.remove(D + '/la')
posix.unlink(DB + b'/ldir')
posix.rmdir(D + '/dir')
print(sorted(posix.listdir(D)))
posix.mkdir(D + '/m', 0o700)
print(posix.stat(D + '/m').st_mode)
old = posix.umask(0o27)
posix.mkdir(D + '/m2', mode=0o777)
posix.umask(old)
print(posix.stat(D + '/m2').st_mode)
`, nil)
}

func TestPosixFiles(t *testing.T) {
	checkPosixProgram(t, `
fd = posix.open(D + '/rw', posix.O_RDWR | posix.O_CREAT, 0o600)
print(posix.write(fd, b'abcdef'), posix.write(fd, b'gh'), posix.write(fd, b''))
print(posix.lseek(fd, 0, 0), posix.read(fd, 3), posix.lseek(fd, 0, 1))
print(posix.lseek(fd, -1, 2), posix.read(fd, 10), posix.read(fd, 10))
print(posix.lseek(fd, 2, 0), posix.read(fd, 0), type(posix.read(fd, 0)))
posix.ftruncate(fd, 2)
print(posix.fstat(fd).st_size)
posix.truncate(D + '/rw', 4)
print(posix.fstat(fd).st_size)
posix.truncate(fd, 5)
print(posix.fstat(fd).st_size)
print(posix.fsync(fd))
print(posix.get_inheritable(fd), posix.get_blocking(fd), posix.isatty(fd))
posix.set_inheritable(fd, True)
print(posix.get_inheritable(fd))
posix.set_inheritable(fd, False)
print(posix.get_inheritable(fd))
posix.set_blocking(fd, False)
print(posix.get_blocking(fd))
posix.set_blocking(fd, True)
print(posix.get_blocking(fd))
fd2 = posix.dup(fd)
print(fd2 != fd, posix.get_inheritable(fd2))
print(posix.dup2(fd, fd2) == fd2, posix.get_inheritable(fd2))
print(posix.dup2(fd, fd2, inheritable=False) == fd2, posix.get_inheritable(fd2))
print(posix.dup2(fd, fd) == fd)
posix.close(fd2)
show('closed', posix.fstat, fd2)
print(posix.device_encoding(fd))
show('get_terminal_size file', posix.get_terminal_size, fd)
fchmod_result = posix.fchmod(fd, 0o640)
print(fchmod_result, posix.fstat(fd).st_mode)
posix.chmod(fd, 0o600)
print(posix.fstat(fd).st_mode)
posix.close(fd)
r, w = posix.pipe()
print(posix.get_inheritable(r), posix.get_inheritable(w), posix.isatty(r), posix.get_blocking(r))
print(posix.write(w, b'xyz'), posix.read(r, 2), posix.read(r, 2))
print(posix.device_encoding(r))
show('lseek pipe', posix.lseek, r, 0, 0)
show('get_terminal_size pipe', posix.get_terminal_size, r)
show('fstat pipe', lambda: posix.fstat(r).st_mode & 0o170000)
posix.closerange(w, w + 1)
show('fstat closed', posix.fstat, w)
print(posix.read(r, 10))
posix.close(r)
fd = posix.open(D + '/rw', flags=posix.O_RDONLY, mode=0o777)
print(posix.read(fd, 100))
posix.close(fd)
old = posix.umask(0o27)
fd = posix.open(D + '/new', posix.O_WRONLY | posix.O_CREAT | posix.O_EXCL)
posix.umask(old)
print(posix.fstat(fd).st_mode, posix.get_inheritable(fd))
posix.close(fd)
fd = posix.open(D + '/rw', posix.O_RDONLY | posix.O_CLOEXEC)
print(posix.get_inheritable(fd))
posix.close(fd)
dfd = posix.open(D, posix.O_RDONLY)
fd = posix.open('rw', posix.O_RDONLY, dir_fd=dfd)
print(posix.read(fd, 2))
posix.close(fd)
posix.close(dfd)
`, nil)
}

// TestPosixReadinto compares os.readinto (new in 3.14; _pyio's FileIO and
// multiprocessing's forkserver use it) with CPython's.
func TestPosixReadinto(t *testing.T) {
	checkPosixProgram(t, `
import array
print(posix.readinto.__doc__.splitlines()[0])
fd = posix.open(D + '/ri', posix.O_RDWR | posix.O_CREAT, 0o600)
posix.write(fd, b'abcdefgh')
posix.lseek(fd, 0, 0)
buf = bytearray(3)
print(posix.readinto(fd, buf), buf)
m = memoryview(bytearray(b'......'))
print(posix.readinto(fd, m[2:5]), bytes(m))
a = array.array('b', [0] * 4)
print(posix.readinto(fd, a), a.tobytes())
print(posix.readinto(fd, bytearray(4)), posix.readinto(fd, bytearray()))
posix.lseek(fd, 0, 0)
print(posix.readinto(fd, bytearray()), posix.lseek(fd, 0, 1))
show('bytes', posix.readinto, fd, b'xx')
show('memoryview of bytes', posix.readinto, fd, memoryview(b'xx'))
show('str', posix.readinto, fd, 'xx')
show('int', posix.readinto, fd, 3)
show('fd str', posix.readinto, '0', bytearray(1))
show('one arg', posix.readinto, fd)
show('keyword', lambda: posix.readinto(fd=fd, buffer=bytearray(1)))
posix.close(fd)
show('closed', posix.readinto, fd, bytearray(1))
r, w = posix.pipe()
posix.write(w, b'xyz')
posix.close(w)
b = bytearray(10)
print(posix.readinto(r, b), posix.readinto(r, b), b)
posix.close(r)
import _pyio
with _pyio.FileIO(D + '/ri', 'r') as f:
    print(f.readall())
with _pyio.FileIO(D + '/ri', 'r') as f:
    b = bytearray(5)
    print(f.readinto(b), b, f.read(), f.read())
`, nil)
}

func TestPosixProcess(t *testing.T) {
	t.Setenv("OROCHI_POSIX_TEST", "value=1")
	checkPosixProgram(t, `
print(posix.getuid(), posix.geteuid(), posix.getgid(), posix.getegid())
print(posix.getgroups())
print(posix.getpid() > 0, posix.getppid() > 0, type(posix.getpid()))
show('getlogin', posix.getlogin)
u = posix.uname()
print(u)
print(u.sysname, u[0] == u.sysname, len(u), type(u.release))
print(posix.cpu_count())
t = posix.times()
print(type(t).__name__, len(t), all(type(x) is float for x in t), t.user >= 0,
      [n for n in dir(t) if not n.startswith('_')])
la = posix.getloadavg()
print(type(la).__name__, len(la), all(type(x) is float for x in la))
old = posix.umask(0o22)
print(old, posix.umask(old))
print(posix.environ.get(b'OROCHI_POSIX_TEST'), type(posix.environ).__name__)
print(all(type(k) is bytes and type(v) is bytes for k, v in posix.environ.items()))
print(posix.putenv('OROCHI_POSIX_TEST2', 'x'), posix.unsetenv('OROCHI_POSIX_TEST2'))
print(posix.kill(posix.getpid(), 0))
for s in (0, 1, 0x100, 0x7f, 0x137f, 0x13ff, 0xffff, 0x8b, 0x80, 0x81, 0x87f,
          0x1300, -1, -256, 255, 256 * 255, 0x10000, 0x10085, 2**31 - 1):
    print(s, posix.WIFEXITED(s), posix.WEXITSTATUS(s), posix.WIFSIGNALED(s),
          posix.WTERMSIG(s), posix.WIFSTOPPED(s), posix.WSTOPSIG(s),
          posix.WIFCONTINUED(s), posix.WCOREDUMP(s))
    show('  waitstatus_to_exitcode', posix.waitstatus_to_exitcode, s)
show('W bad', posix.WIFEXITED, 'x')
show('W keyword', posix.WIFEXITED, status=0)
show('W big', posix.WIFEXITED, 2**40)
show('waitstatus_to_exitcode big', posix.waitstatus_to_exitcode, 2**40)
show('waitstatus_to_exitcode keyword', posix.waitstatus_to_exitcode, status=0)
`, nil)
}

func TestPosixPaths(t *testing.T) {
	checkPosixProgram(t, `
paths = ['', '.', '..', '/', '//', '///', '////', 'a', 'a/', 'a//', 'a//b', 'a/./b',
         'a/../b', '../a', '../../a', '/..', '/../a', '//..', '//../a', 'a/b/..',
         'a/b/../..', 'a/b/../../..', 'a/b/../../../c', './a', './/a', '/./a', '//a/../b',
         '///a', '///a/..', 'a/.', 'a/./', '...', 'a/.../b', '.a/..b', '\\\\a\\\\b',
         'C:\\\\a', 'C:/a', 'a/b/c/../../d/./e//f/', '/a/b/../../..', '/a/b/../../../c',
         './', './.', './/.', '../', '..//..', '../.', 'a/../..', 'a/../../b', '/a/./',
         '\u00e9/./x', 'a\udcff/../b']
for p in paths:
    show(repr(p), posix._path_normpath, p)
    show(repr(p.encode('utf-8', 'surrogateescape')), posix._path_normpath, p.encode('utf-8', 'surrogateescape'))
    show(repr(p) + ' splitroot', posix._path_splitroot_ex, p)
    show(repr(p) + ' splitroot bytes', posix._path_splitroot_ex, p.encode('utf-8', 'surrogateescape'))
class P:
    def __fspath__(self):
        return 'a/../b'
show('normpath pathlike', posix._path_normpath, P())
show('normpath int', posix._path_normpath, 1)
show('normpath none', posix._path_normpath, None)
show('normpath null', posix._path_normpath, 'a\0b')
show('normpath keyword', posix._path_normpath, path='a/./b')
show('splitroot pathlike', posix._path_splitroot_ex, P())
show('splitroot int', posix._path_splitroot_ex, 1)
show('splitroot null', posix._path_splitroot_ex, 'a\0b')
show('splitroot keyword', posix._path_splitroot_ex, p='/a')
`, nil)
}

// os.stat, os.lstat, os.fstat and DirEntry.stat of times before 1970 and of times whose nanoseconds need more than 64 bits.
func TestPosixStatTimesRange(t *testing.T) {
	checkSameAsCPython(t, `import os, tempfile, sys
with tempfile.TemporaryDirectory() as d:
    p = os.path.join(d, 'f')
    open(p, 'w').close()
    fd = os.open(p, os.O_RDONLY)
    G = 10**9
    for ns in (0, 1, -1, G - 1, G, -G, -G + 1, 1700000000123456789, -1700000000123456789, 2**63 - 1, 2**63, -2**63, -2**63 - 1, 9223372036 * G, 9223372035 * G + 999999999,
               9223372036854775807 - G, -9223372036 * G, -9223372037 * G, -9223372037 * G + 1, 2**33 * G, 2**34 * G + 5, 2**40 * G + 123456789, -2**40 * G, 2**63 * G - 1, 2**62 * G):
        try: os.utime(p, ns=(ns, ns))
        except (OSError, OverflowError) as e: print(ns, type(e).__name__, e.args[0]); continue
        with os.scandir(d) as it: entry = next(it)
        for st in (os.stat(p), os.lstat(p), os.fstat(fd), entry.stat(), entry.stat(follow_symlinks=False)):
            print(ns, st.st_mtime_ns, st.st_atime_ns, st.st_mtime, st.st_atime, st[7], st[8], type(st.st_mtime_ns).__name__, st.st_ctime_ns // G == st[9] == int(st.st_ctime), len(st), st.n_fields == len(os.stat_result.__match_args__) + st.n_fields - st.n_sequence_fields)
        if hasattr(st, 'st_birthtime'): print(st.st_birthtime if ns < 0 else st.st_birthtime > 1.7e9)
    os.close(fd)
`)
}

// os.get_terminal_size checks that the descriptor is a terminal before it asks for the size.
func TestPosixTerminalSizeOfOtherFiles(t *testing.T) {
	checkSameAsCPython(t, `import os
for dev in ('/dev/null', '/dev/zero', '/dev/random', '/', '/etc/hosts'):
    fd = os.open(dev, os.O_RDONLY)
    try: print(dev, os.get_terminal_size(fd))
    except OSError as e: print(dev, e)
    os.close(fd)
for fd in -1, 9999:
    try: print(os.get_terminal_size(fd))
    except OSError as e: print(e)
r, w = os.pipe()
try: print(os.get_terminal_size(w))
except OSError as e: print(e)
a, b = os.openpty()
print(os.get_terminal_size(a), os.get_terminal_size(b))
`)
}

// Reads of more bytes than any allocation can have.
func TestPosixHugeSizes(t *testing.T) {
	checkSameAsCPython(t, `import os, sys, socket, mmap, select, random, io, zlib, tempfile, _random
# Sizes that no allocation can have: MemoryError or OverflowError.
def show(name, f):
    for n in sizes:
        try: r = f(n)
        except (MemoryError, OverflowError, ValueError, OSError) as e: r = type(e).__name__
        else: r = type(r).__name__
        print(name, n, r)
sizes = (2**62, 2**63 - 40, 2**63 - 1)
fd = os.open(os.devnull, os.O_RDWR)
a, b = socket.socketpair()
b.setblocking(False)
show('recv', b.recv)
show('recvfrom', b.recvfrom)
show('recvmsg', b.recvmsg)
show('recvmsg anc', lambda n: b.recvmsg(1, n))
show('getsockopt', lambda n: b.getsockopt(socket.SOL_SOCKET, socket.SO_TYPE, n))
show('getrandbits', random.getrandbits)
show('randbytes', random.randbytes)
show('urandom', os.urandom)
show('zlib.decompress', lambda n: zlib.decompress(zlib.compress(b'x'), bufsize=n))
show('decompressobj', lambda n: zlib.decompressobj().decompress(zlib.compress(b'x'), n))
show('flush', lambda n: zlib.decompressobj().flush(n))
show('BytesIO.read', lambda n: io.BytesIO(b'x').read(n))
show('truncate', lambda n: io.BytesIO(b'x').seek(n))
m = mmap.mmap(-1, 100)
show('mmap.read', m.read)
show('mmap.madvise', lambda n: m.madvise(mmap.MADV_NORMAL, 0, n))
show('mmap', lambda n: mmap.mmap(-1, n))
if sys.platform == 'linux':
    show('os.read', lambda n: os.read(fd, n))
    show('os.pread', lambda n: os.pread(os.open('/etc/passwd', os.O_RDONLY), n, 10**6))
`)
}

// A negative descriptor for os.execve, where the C library checks it.
func TestPosixExecveNegativeFd(t *testing.T) {
	checkSameAsCPython(t, `import os
if os.execve in os.supports_fd:
    for fd in -1, -5, 9999:
        try: os.execve(fd, ['a'], {})
        except OSError as e: print(fd, e)
`)
}

// TestPosixNegativePath calls the functions that take a path or a descriptor
// with the int -1, which path_converter takes as a descriptor (path_t.is_fd):
// with dir_fd or without follow_symlinks it is refused, and alone it is not
// open. The functions with a nullable path are called with None.
func TestPosixNegativePath(t *testing.T) {
	checkPosixProgram(t, `
posix.chdir(D)
posix.close(posix.open('f', posix.O_WRONLY | posix.O_CREAT, 0o644))
posix.mkdir('d')
show('stat', posix.stat, -1)
show('stat follow', posix.stat, -1, follow_symlinks=True)
show('stat nofollow', posix.stat, -1, follow_symlinks=False)
show('stat dir_fd', posix.stat, -1, dir_fd=3)
show('stat keyword', lambda: posix.stat(path=-1))
show('chdir', posix.chdir, -1)
show('chmod', posix.chmod, -1, 0o700)
show('chmod nofollow', posix.chmod, -1, 0o700, follow_symlinks=False)
show('chmod dir_fd', posix.chmod, -1, 0o700, dir_fd=3)
show('chown', posix.chown, -1, -1, -1)
show('chown nofollow', posix.chown, -1, -1, -1, follow_symlinks=False)
show('chown dir_fd', posix.chown, -1, -1, -1, dir_fd=3)
show('utime', posix.utime, -1)
show('utime None', posix.utime, -1, None)
show('utime times', posix.utime, -1, (1, 2))
show('utime ns', posix.utime, -1, ns=(1, 2))
show('utime nofollow', posix.utime, -1, None, follow_symlinks=False)
show('utime dir_fd', posix.utime, -1, None, dir_fd=3)
show('truncate', posix.truncate, -1, 0)
show('truncate big', posix.truncate, -1, 2**40)
show('listdir', lambda: sorted(posix.listdir(-1)))
show('listdir None', lambda: sorted(posix.listdir(None)))
show('listdir default', lambda: sorted(posix.listdir()))
show('scandir', lambda: sorted(e.name for e in posix.scandir(-1)))
show('scandir None', lambda: sorted(e.name for e in posix.scandir(None)))
show('scandir path', lambda: sorted((e.path, e.is_dir()) for e in posix.scandir(-1)))
show('scandir None path', lambda: sorted((e.path, e.is_dir()) for e in posix.scandir(None)))
show('stat after', lambda: oct(posix.stat('f').st_mode & 0o777))
`, nil)
}
