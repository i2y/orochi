//go:build darwin || linux

package orochi

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// TestSandboxFileFunctions checks the functions of os for files that take a
// path and have no form with a directory descriptor (statvfs, pathconf,
// chflags, the extended attributes) and those that move data between
// descriptors: they work inside the entries as without a sandbox, follow
// links inside them, and are refused outside.
func TestSandboxFileFunctions(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	for _, l := range [][2]string{
		{filepath.Join(out, "secret"), filepath.Join(rw, "abs-out")},
		{"../ro/a.txt", filepath.Join(rw, "rel-ro")},
		{"file", filepath.Join(rw, "own")},
		{"missing", filepath.Join(rw, "dangling")},
	} {
		if err := os.Symlink(l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}
	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, nil,
		map[string]string{"RO": ro, "RW": rw, "OUT": out}, `
import errno, stat
fd = os.open(RW + '/file', os.O_RDWR | os.O_CREAT)
rofd = os.open(RO + '/a.txt', os.O_RDONLY)
def bsize(p):
    return os.statvfs(p).f_bsize > 0
def name_max(p):
    return os.pathconf(p, 'PC_NAME_MAX')
for name, f in (('statvfs', bsize), ('pathconf', name_max)):
    t(name + ' ro', f, RO + '/a.txt')
    t(name + ' dir', f, RO)
    t(name + ' bytes', f, os.fsencode(RW))
    t(name + ' link', f, RW + '/rel-ro')
    t(name + ' fd', f, rofd)
    t(name + ' missing', f, RW + '/missing')
    t(name + ' dangling', f, RW + '/dangling')
    t(name + ' out', f, OUT + '/secret')
    t(name + ' out dir', f, OUT)
    t(name + ' link out', f, RW + '/abs-out')
    t(name + ' dotdot out', f, RW + '/../out')
    t(name + ' root', f, '/')
    t(name + ' devnull', f, os.devnull)
t('pathconf bad name', os.pathconf, RO, 12345)
t('pathconf bad name out', os.pathconf, OUT, 12345)
t('fstatvfs', lambda: os.fstatvfs(rofd).f_bsize > 0)
t('fpathconf', os.fpathconf, rofd, 'PC_NAME_MAX')
t('confstr', lambda: os.confstr('CS_PATH').startswith('/'))
t('confstr user directory', os.confstr, 65537)
t('sync', os.sync)
t('chroot', os.chroot, RW)
t('writev', os.writev, fd, [b'ab', b'cd'])
t('pwrite', os.pwrite, fd, b'X', 1)
b = bytearray(10)
t('preadv', lambda: (os.preadv(fd, [b], 0), bytes(b[:4])))
t('pwritev ro', lambda: os.pwritev(rofd, [b'x'], 0))
t('lockf', os.lockf, fd, os.F_TLOCK, 0)
t('unlock', os.lockf, fd, os.F_ULOCK, 0)
if hasattr(os, 'chflags'):
    HID = stat.UF_HIDDEN
    def flags(p):
        return os.lstat(p).st_flags
    t('chflags', lambda: (os.chflags(RW + '/file', HID), flags(RW + '/file')) == (None, HID))
    t('chflags link', lambda: (os.chflags(RW + '/own', 0), flags(RW + '/file'), flags(RW + '/own')))
    t('chflags nofollow', lambda: (os.chflags(RW + '/own', HID, follow_symlinks=False), flags(RW + '/file'), flags(RW + '/own')) == (None, 0, HID))
    t('lchflags link out', lambda: (os.lchflags(RW + '/abs-out', HID), flags(RW + '/abs-out')) == (None, HID))
    t('chflags link out', os.chflags, RW + '/abs-out', HID)
    t('chflags ro', os.chflags, RO + '/a.txt', HID)
    t('chflags link ro', os.chflags, RW + '/rel-ro', HID)
    t('lchflags ro', os.lchflags, RO + '/a.txt', HID)
    t('chflags out', os.chflags, OUT + '/secret', HID)
    t('chflags devnull', os.chflags, os.devnull, HID)
    t('chflags missing', os.chflags, RW + '/missing', 0)
else:
    # The file system may have no extended attributes for users.
    def attr(*args, f=os.setxattr, **kw):
        try:
            return f(*args, **kw)
        except OSError as e:
            if e.errno == errno.ENOTSUP:
                return None
            raise
    t('chflags', lambda: attr(RW + '/file', 'user.a', b'v') is None)
    t('chflags link', lambda: (attr(RW + '/own', 'user.a', b'v'), 0, 0))
    t('chflags nofollow', lambda: attr(RW + '/own', 'user.a', f=os.getxattr) in (b'v', None))
    t('lchflags link out', lambda: 'user.a' not in os.listxattr(RW + '/abs-out', follow_symlinks=False))
    t('chflags link out', os.setxattr, RW + '/abs-out', 'user.a', b'v')
    t('chflags ro', os.setxattr, RO + '/a.txt', 'user.a', b'v')
    t('chflags link ro', os.removexattr, RW + '/rel-ro', 'user.a')
    t('lchflags ro', os.setxattr, rofd, 'user.a', b'v')
    t('chflags out', os.listxattr, OUT + '/secret')
    t('chflags devnull', os.setxattr, os.devnull, 'user.a', b'v')
    t('chflags missing', os.setxattr, RW + '/missing', 'user.a', b'v')
    def made():
        fds = [os.memfd_create('x'), os.eventfd(3), os.timerfd_create(1)]
        os.write(fds[0], b'abc')
        os.eventfd_write(fds[1], 2)
        os.posix_fallocate(fd, 0, 10)
        os.posix_fadvise(rofd, 0, 0, 0)
        os.fdatasync(fd)
        os.sendfile(fds[0], rofd, 0, 1)
        os.copy_file_range(rofd, fd, 1)
        r = os.eventfd_read(fds[1]), os.timerfd_gettime(fds[2])
        for f in fds:
            os.close(f)
        return r
    assert made() == (5, (0.0, 0.0)), made()
`)
	acc := "PermissionError " + fmt.Sprint(int(syscall.EACCES))
	perm := "PermissionError " + fmt.Sprint(int(syscall.EPERM))
	noent := "FileNotFoundError " + fmt.Sprint(int(syscall.ENOENT))
	want := ""
	pathconfNull := "ok 255"
	if runtime.GOOS == "darwin" {
		pathconfNull = "OSError " + fmt.Sprint(int(syscall.EINVAL)) // as without a sandbox
	}
	for _, f := range [][3]string{{"statvfs", "ok True", "ok True"}, {"pathconf", "ok 255", pathconfNull}} {
		for _, line := range []string{
			" ro: " + f[1], " dir: " + f[1], " bytes: " + f[1], " link: " + f[1], " fd: " + f[1],
			" missing: " + noent, " dangling: " + noent, " out: " + acc, " out dir: " + acc,
			" link out: " + acc, " dotdot out: " + acc, " root: " + acc, " devnull: " + f[2],
		} {
			want += f[0] + line + "\n"
		}
	}
	checkLines(t, got, want+`pathconf bad name: OSError `+fmt.Sprint(int(syscall.EINVAL))+`
		pathconf bad name out: `+acc+`
		fstatvfs: ok True
		fpathconf: ok 255
		confstr: ok True
		confstr user directory: `+perm+`
		sync: `+perm+`
		chroot: `+perm+`
		writev: ok 4
		pwrite: ok 1
		preadv: ok (4, b'aXcd')
		pwritev ro: OSError `+fmt.Sprint(int(syscall.EBADF))+`
		lockf: ok None
		unlock: ok None
		chflags: ok True
		chflags link: ok (None, 0, 0)
		chflags nofollow: ok True
		lchflags link out: ok True
		chflags link out: `+acc+`
		chflags ro: `+acc+`
		chflags link ro: `+acc+`
		lchflags ro: `+acc+`
		chflags out: `+acc+`
		chflags devnull: `+acc+`
		chflags missing: `+noent+`
	`)
	if st, err := os.Stat(filepath.Join(ro, "a.txt")); err != nil || st.Size() == 0 {
		t.Errorf("a.txt: %v, %v", st, err)
	}
}

// TestSandboxUnreadableDirectories checks that the code of a sandbox can
// remove a temporary directory that holds directories that it cannot read:
// tempfile gives them back the rights first, with os.chflags on darwin and
// os.chmod, which need none.
func TestSandboxUnreadableDirectories(t *testing.T) {
	rw := t.TempDir()
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, func(o *Options) { o.Env = []string{"TMPDIR=" + rw} }, map[string]string{"RW": rw}, `
import tempfile
for mode in 0, 0o100, 0o200, 0o400:
    d = tempfile.TemporaryDirectory()
    os.makedirs(d.name + '/a/b')
    open(d.name + '/a/f', 'w').close()
    for name in '/a/b', '/a/f', '/a', '':
        os.chmod(d.name + name, mode)
    if hasattr(os, 'chflags'):
        os.chflags(d.name, 0)
        os.lchflags(d.name, 0)
    d.cleanup()
    print(os.path.exists(d.name))
print(os.listdir(RW))
`)
	if want := "False\nFalse\nFalse\nFalse\n[]\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestSandboxAboveEntries checks that os.mkdir says of a directory above an
// entry that it exists, as without a sandbox, through links too: os.makedirs
// of an entry needs it, whose os.path.exists of the parent is False. Nothing
// else about these directories changes, nor about the others.
func TestSandboxAboveEntries(t *testing.T) {
	root := t.TempDir() // on darwin a path through the link /var
	rw, out := filepath.Join(root, "a", "b", "rw"), filepath.Join(root, "out")
	for _, d := range []string{rw, out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"above": "a", "entry": rw, "aside": "out", "nothing": "missing", "new": "a/b/rw/new"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{root, real} {
		got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil, map[string]string{"ROOT": root}, `
import pathlib, shutil
RW = ROOT + '/a/b/rw'
t('entry', os.makedirs, RW, exist_ok=True)
t('slash', os.makedirs, RW + '/', exist_ok=True)
t('bytes', os.makedirs, os.fsencode(RW), exist_ok=True)
t('no exist_ok', os.makedirs, RW)
t('below', os.makedirs, RW + '/c/d', exist_ok=True)
t('again', os.makedirs, RW + '/c/d', exist_ok=True)
t('Path', pathlib.Path(RW).mkdir, parents=True, exist_ok=True)
t('copytree', lambda: shutil.copytree(RW + '/c', RW, dirs_exist_ok=True) == RW)
t('through a link', os.makedirs, ROOT + '/above/b/rw', exist_ok=True)
t('a link to it', os.makedirs, ROOT + '/entry', exist_ok=True)

t('mkdir /', os.mkdir, '/')
t('mkdir above', os.mkdir, ROOT + '/a')
t('mkdir above/', os.mkdir, ROOT + '/a/b/')
t('mkdir ..', os.mkdir, RW + '/..')
t('mkdir link above', os.mkdir, ROOT + '/above')
t('mkdir link entry', os.mkdir, ROOT + '/entry')

t('mkdir beside', os.mkdir, ROOT + '/out')
t('mkdir link beside', os.mkdir, ROOT + '/aside')
t('mkdir link nothing', os.mkdir, ROOT + '/nothing')
t('mkdir link new', os.mkdir, ROOT + '/new')
t('mkdir missing', os.mkdir, ROOT + '/a/missing')
t('mkdir ../missing', os.mkdir, RW + '/../missing')
t('makedirs beside', os.makedirs, ROOT + '/out', exist_ok=True)
t('makedirs missing', os.makedirs, ROOT + '/a/missing/x', exist_ok=True)

t('stat', os.stat, ROOT + '/a')
t('exists', os.path.exists, ROOT + '/a')
t('listdir', os.listdir, ROOT + '/a')
t('rmdir', os.rmdir, ROOT + '/a')
t('rename', os.rename, RW + '/c', ROOT + '/a')
t('chmod', os.chmod, ROOT + '/a', 0o755)
`)
		const acc = "PermissionError 13"
		checkLines(t, got, `
		entry: ok None
		slash: ok None
		bytes: ok None
		no exist_ok: FileExistsError 17
		below: ok None
		again: ok None
		Path: ok None
		copytree: ok True
		through a link: ok None
		a link to it: ok None
		mkdir /: FileExistsError 17
		mkdir above: FileExistsError 17
		mkdir above/: FileExistsError 17
		mkdir ..: FileExistsError 17
		mkdir link above: FileExistsError 17
		mkdir link entry: FileExistsError 17
		mkdir beside: `+acc+`
		mkdir link beside: `+acc+`
		mkdir link nothing: `+acc+`
		mkdir link new: `+acc+`
		mkdir missing: `+acc+`
		mkdir ../missing: `+acc+`
		makedirs beside: `+acc+`
		makedirs missing: `+acc+`
		stat: `+acc+`
		exists: ok False
		listdir: `+acc+`
		rmdir: `+acc+`
		rename: `+acc+`
		chmod: `+acc+`
	`)
	}
	if names, err := filepath.Glob(filepath.Join(root, "a", "*")); err != nil || len(names) != 1 {
		t.Errorf("in a: %q, %v", names, err)
	}
	if _, err := os.Lstat(filepath.Join(rw, "new")); err == nil {
		t.Error("mkdir made the target of a link")
	}
}

// TestSandboxWayBack checks that a path does not tell the code what there is
// outside the entries: one that goes there and back with ".." has the same
// outcome for a directory, a file, a link and for nothing. The ways back that
// tell nothing work: from a directory above an entry, from the working
// directory, and in the target of a link that the host made.
func TestSandboxWayBack(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a/b/rw/in", "a/b/c", "a/dir/sub", "out/dir/sub", "links"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"a/b/rw/f", "a/file", "out/file"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("text"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{
		"a/link": "dir/sub", "out/link": "dir/sub", "a/dangling": "nowhere", "out/dangling": "nowhere",
		"links/host": "../out/dir/../../a/b/rw", "links/a": "../a/b", "a/b/rw/in/up": "../../../../a/b/rw/f",
	} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	// The library is an entry too. The working directory is above it in a checkout that
	// holds it, and not a link to it: there the code may know the name of the directory.
	// In the directory other, which has a link, it may not.
	lib, err := filepath.EvalSymlinks(testLib(t))
	if err != nil {
		t.Fatal(err)
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(other, "third_party", "cpython-src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(lib, filepath.Join(other, "third_party", "cpython-src", "Lib")); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if wd, err = filepath.EvalSymlinks(wd); err != nil {
		t.Fatal(err)
	}
	for _, wd := range []string{wd, other} {
		t.Chdir(wd)
		rel, err := filepath.Rel(wd, real)
		if err != nil {
			t.Fatal(err)
		}
		again := "PermissionError 13"
		if strings.HasPrefix(lib, wd+"/") {
			again = "ok 'text'"
		}
		for _, root := range []string{root, real, rel} {
			testWayBack(t, root, real, filepath.Base(wd), again)
		}
	}
}

// testWayBack runs the program of TestSandboxWayBack with a path to its directory real, in
// the working directory of the name wd. again is what the way out of that and down into
// it again gives.
func testWayBack(t *testing.T, root, real, wd, again string) {
	t.Helper()
	got := runSandboxed(t, Sandbox{Write: []string{filepath.Join(real, "a", "b", "rw")}}, nil,
		map[string]string{"ROOT": root, "WD": wd}, `
import shutil
RW = ROOT + '/a/b/rw'

def outcome(f, *args):
    try:
        return 'ok ' + type(f(*args)).__name__
    except OSError as e:
        return '%s %s %s' % (type(e).__name__, e.errno, e.strerror)

# The way from each place outside back to the entry, and what is asked.
calls = [
    (os.stat, ''), (os.stat, '/f'), (os.stat, '/f/'), (os.lstat, '/f'), (os.listdir, ''), (os.readlink, '/in/up'),
    (open, '/f'), (lambda p: open(p, 'a'), '/f'), (os.path.exists, '/f'), (lambda p: os.access(p, os.R_OK), '/f'),
    (os.mkdir, ''), (os.mkdir, '/f'), (os.rmdir, ''), (os.unlink, '/none'), (os.utime, '/f'), (lambda p: os.chmod(p, 0o644), '/f'),
    (lambda p: os.rename(p, p), '/f'), (lambda p: os.link(RW + '/f', p), '/f'), (lambda p: os.makedirs(p, exist_ok=True), ''),
]
for place, up in ('/a/', '/a/b/rw'), ('/out/', '/../a/b/rw'):
    for tail in '/..', '/../.', '/../../%s' % place.strip('/'), '/sub/../..':
        for n, (f, what) in enumerate(calls):
            ways = [ROOT + place + name + tail + up.removeprefix('/a') + what if place == '/a/' else
                    ROOT + place + name + tail + up + what
                    for name in ('dir', 'file', 'link', 'dangling', 'missing')]
            got = {outcome(f, w) for w in ways}
            if len(got) != 1:
                print('differ:', place, tail, n, what, sorted(got))
    # Above the entry, and out of it, mkdir says no more either.
    got = {outcome(os.mkdir, ROOT + place + name + tail) for name in ('dir', 'file', 'link', 'dangling', 'missing')
           for tail in ('/..', '/../..')}
    print(place, sorted(got))
    got = {outcome(os.stat, RW + '/../../..' + place + name + '/../../a/b/rw/f') for name in ('dir', 'file', 'link', 'dangling', 'missing')}
    print(place, sorted(got))

t('above', lambda: open(ROOT + '/a/../a/b/../b/rw/f').read())
t('above to the root', lambda: open(ROOT + '/a/../../' + os.path.basename(ROOT) + '/a/b/rw/f').read())
t('in', lambda: open(RW + '/in/../f').read())
t('in, missing', lambda: open(RW + '/missing/../f').read())
t('out and in', lambda: open(RW + '/../rw/f').read())
t('beside', lambda: open(RW + '/../c/../rw/f').read())
t('link of the host', lambda: open(ROOT + '/links/host/f').read())
t('link above', lambda: open(ROOT + '/links/a/../b/rw/f').read())
t('link in the entry', lambda: open(RW + '/in/up').read())
t('working directory', lambda: open(os.path.relpath(RW, os.curdir) + '/f').read() if not ROOT.startswith('/') else 'text')
t('and down again', lambda: open('../' + WD + '/' + os.path.relpath(RW, os.curdir) + '/f').read())
`)
	const acc = "PermissionError 13"
	checkLines(t, got, `
		/a/ ['PermissionError 13 Permission denied by the sandbox']
		/a/ ['PermissionError 13 Permission denied by the sandbox']
		/out/ ['PermissionError 13 Permission denied by the sandbox']
		/out/ ['PermissionError 13 Permission denied by the sandbox']
		above: ok 'text'
		above to the root: ok 'text'
		in: ok 'text'
		in, missing: FileNotFoundError 2
		out and in: ok 'text'
		beside: `+acc+`
		link of the host: ok 'text'
		link above: ok 'text'
		link in the entry: ok 'text'
		working directory: ok 'text'
		and down again: `+again+`
	`)
}
