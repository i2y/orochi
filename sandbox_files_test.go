//go:build darwin || linux

package orochi

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
