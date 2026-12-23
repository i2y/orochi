package vm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestPosixDescriptorsLinux compares memfd_create, eventfd, the timerfd
// functions and getrandom with CPython's.
func TestPosixDescriptorsLinux(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
import time
docs('memfd_create', 'eventfd', 'eventfd_read', 'eventfd_write', 'timerfd_create',
     'timerfd_settime', 'timerfd_settime_ns', 'timerfd_gettime', 'timerfd_gettime_ns', 'getrandom')
fd = posix.memfd_create('Hi')
show('memfd', lambda: (posix.get_inheritable(fd), posix.write(fd, b'test'), posix.pread(fd, 10, 0), posix.readlink('/proc/self/fd/%d' % fd)))
show('memfd bytes', lambda: posix.close(posix.memfd_create(b'x', posix.MFD_ALLOW_SEALING)))
show('memfd flags 0', lambda: posix.get_inheritable(posix.memfd_create('x', 0)))
show('memfd bad flags', posix.memfd_create, 'x', 0x8000)
show('memfd long name', posix.memfd_create, 'x' * 300)
show('memfd nul', posix.memfd_create, 'a\0b')
show('memfd int', posix.memfd_create, 3)
show('memfd flags str', posix.memfd_create, 'x', 'y')
show('memfd none', posix.memfd_create)

fd = posix.eventfd(3)
show('eventfd inheritable', posix.get_inheritable, fd)
show('eventfd_read', posix.eventfd_read, fd)
show('eventfd_write', posix.eventfd_write, fd, 5)
show('eventfd_write more', posix.eventfd_write, fd, 2**40)
show('eventfd_read', posix.eventfd_read, fd)
show('eventfd_write max', posix.eventfd_write, fd, 2**64 - 1)
show('eventfd_write -1', posix.eventfd_write, fd, -1)
show('eventfd_write big', posix.eventfd_write, fd, 2**64)
show('eventfd_write str', posix.eventfd_write, fd, 'x')
show('eventfd_write one', posix.eventfd_write, fd)
sem = posix.eventfd(2, posix.EFD_SEMAPHORE | posix.EFD_NONBLOCK | posix.EFD_CLOEXEC)
for i in range(3):
    show('semaphore %d' % i, posix.eventfd_read, sem)
show('eventfd keywords', lambda: posix.eventfd_read(fd=posix.eventfd(initval=7, flags=0)))
show('eventfd -1', posix.eventfd, -1)
show('eventfd big', posix.eventfd, 2**32)
show('eventfd str', posix.eventfd, 'x')
show('eventfd bad flags', posix.eventfd, 0, 1 << 30)
show('eventfd_read bad fd', posix.eventfd_read, 9999)
show('eventfd_read -1', posix.eventfd_read, -1)
show('eventfd_write bad fd', posix.eventfd_write, 9999, 1)
r, w = posix.pipe()
show('eventfd_write pipe', posix.eventfd_write, w, 1)
show('eventfd_read pipe', posix.eventfd_read, r)

fd = posix.timerfd_create(time.CLOCK_MONOTONIC)
show('timerfd inheritable', posix.get_inheritable, fd)
show('timerfd blocking', posix.get_blocking, fd)
show('timerfd nonblocking', lambda: posix.get_blocking(posix.timerfd_create(time.CLOCK_REALTIME, flags=posix.TFD_NONBLOCK)))
show('gettime', posix.timerfd_gettime, fd)
show('gettime_ns', posix.timerfd_gettime_ns, fd)
show('settime_ns', posix.timerfd_settime_ns, fd, initial=1000000, interval=500000)
show('read', lambda: int.from_bytes(posix.read(fd, 8), 'little') >= 1)
show('gettime_ns interval', lambda: posix.timerfd_gettime_ns(fd)[1])
show('settime', lambda: posix.timerfd_settime(fd, initial=1000, interval=0.25)[1])
show('gettime', lambda: (999 < posix.timerfd_gettime(fd)[0] <= 1000, posix.timerfd_gettime(fd)[1]))
show('settime absolute', lambda: posix.timerfd_settime(fd, flags=posix.TFD_TIMER_ABSTIME, initial=time.clock_gettime(time.CLOCK_MONOTONIC) - 1)[1])
show('read absolute', lambda: posix.read(fd, 8))
show('settime disarm', lambda: posix.timerfd_settime(fd))
show('gettime disarmed', posix.timerfd_gettime, fd)
show('settime int', lambda: posix.timerfd_settime(fd, initial=1000, interval=3)[1])
show('settime nan', lambda: posix.timerfd_settime(fd, initial=float('nan')))
show('settime inf', lambda: posix.timerfd_settime(fd, interval=float('inf')))
show('settime negative', lambda: posix.timerfd_settime(fd, initial=-1.5))
show('settime_ns negative', lambda: posix.timerfd_settime_ns(fd, initial=-1))
show('settime_ns interval negative', lambda: posix.timerfd_settime_ns(fd, initial=1, interval=-10**9))
show('settime_ns big', lambda: posix.timerfd_settime_ns(fd, initial=2**63))
show('settime str', lambda: posix.timerfd_settime(fd, initial='x'))
show('settime_ns float', lambda: posix.timerfd_settime_ns(fd, initial=1.5))
show('settime bad flags', lambda: posix.timerfd_settime(fd, flags=1 << 20))
show('settime positional', posix.timerfd_settime, fd, 0)
show('settime bad fd', posix.timerfd_settime, 9999)
show('settime_ns bad fd', posix.timerfd_settime_ns, 9999)
show('gettime bad fd', posix.timerfd_gettime, 9999)
show('gettime_ns bad fd', posix.timerfd_gettime_ns, 9999)
show('gettime pipe', posix.timerfd_gettime, r)
show('gettime str', posix.timerfd_gettime, 'x')
show('create bad clock', posix.timerfd_create, 1000)
show('create bad flags', lambda: posix.timerfd_create(1, flags=1))
show('create str', posix.timerfd_create, 'x')
show('create keyword', lambda: posix.timerfd_create(clockid=1))

show('getrandom', lambda: [len(posix.getrandom(n)) for n in (0, 1, 16, 256)])
show('getrandom type', lambda: type(posix.getrandom(4)))
show('getrandom flags', lambda: len(posix.getrandom(16, posix.GRND_NONBLOCK)))
show('getrandom keywords', lambda: len(posix.getrandom(size=16, flags=0)))
show('getrandom differs', lambda: posix.getrandom(16) != posix.getrandom(16))
show('getrandom negative', posix.getrandom, -1)
show('getrandom bad flags', posix.getrandom, 1, 1 << 20)
show('getrandom str', posix.getrandom, 'x')
show('getrandom float', posix.getrandom, 1.5)
show('getrandom big', posix.getrandom, 2**70)
show('getrandom none', posix.getrandom)
for name in ('HAVE_EVENTFD', 'HAVE_TIMERFD_CREATE', 'HAVE_MEMFD_CREATE'):
    show(name, lambda: name in posix._have_functions)
`, nil)
}

// TestPosixXattrLinux compares the functions for extended attributes with
// CPython's, on a file system that may have none.
func TestPosixXattrLinux(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
posix.chdir(D)
docs('getxattr', 'setxattr', 'removexattr', 'listxattr')
fd = posix.open('f', posix.O_RDWR | posix.O_CREAT)
posix.symlink('f', 'l')
def names(*args, **kw):
    return sorted(n for n in posix.listxattr(*args, **kw) if n.startswith('user.'))
show('list', names, 'f')
show('get missing', posix.getxattr, 'f', 'user.a')
show('set', posix.setxattr, 'f', 'user.a', b'value')
show('get', posix.getxattr, 'f', 'user.a')
show('get bytes', posix.getxattr, b'f', b'user.a')
show('get link', posix.getxattr, 'l', 'user.a')
show('get nofollow', lambda: posix.getxattr('l', 'user.a', follow_symlinks=False))
show('get fd', posix.getxattr, fd, 'user.a')
show('get fd nofollow', lambda: posix.getxattr(fd, 'user.a', follow_symlinks=False))
show('set empty', posix.setxattr, 'f', 'user.empty', b'')
show('get empty', posix.getxattr, 'f', 'user.empty')
show('set create', posix.setxattr, 'f', 'user.a', b'x', posix.XATTR_CREATE)
show('set replace', posix.setxattr, 'f', 'user.b', b'x', posix.XATTR_REPLACE)
show('set bad flags', posix.setxattr, 'f', 'user.b', b'x', 1 << 20)
show('set fd', posix.setxattr, fd, 'user.long', bytearray(b'y' * 1000))
show('get long', lambda: len(posix.getxattr('f', 'user.long')))
show('set too long', posix.setxattr, 'f', 'user.c', b'x' * (posix.XATTR_SIZE_MAX + 1))
show('set str', posix.setxattr, 'f', 'user.c', 'x')
show('set nofollow link', lambda: posix.setxattr('l', 'user.c', b'x', follow_symlinks=False))
show('list all', names, 'f')
show('list link', names, 'l')
show('list nofollow', lambda: names('l', follow_symlinks=False))
show('list fd', names, fd)
show('list fd nofollow', lambda: names(fd, follow_symlinks=False))
show('list cwd', lambda: names() == names(None) == names('.'))
show('remove', posix.removexattr, 'f', 'user.a')
show('remove again', posix.removexattr, 'f', 'user.a')
show('remove fd', posix.removexattr, fd, b'user.long')
show('remove link', posix.removexattr, 'l', 'user.empty')
show('remove nofollow', lambda: posix.removexattr('l', 'user.empty', follow_symlinks=False))
show('list after', names, 'f')
for f, more in ((posix.getxattr, ('user.a',)), (posix.setxattr, ('user.a', b'x')), (posix.removexattr, ('user.a',)), (posix.listxattr, ())):
    n = f.__name__
    show(n + ' missing', f, 'nope', *more)
    show(n + ' bad fd', f, 9999, *more)
    show(n + ' nul', f, 'a\0b', *more)
    show(n + ' float', f, 1.5, *more)
    show(n + ' too many', f, 'f', *more, 1, 2, 3)
show('get attribute int', posix.getxattr, 'f', 3)
show('get attribute nul', posix.getxattr, 'f', 'a\0b')
show('get attribute no prefix', posix.getxattr, 'f', 'a')
show('get None', posix.getxattr, None, 'user.a')
`, nil)
}

// TestPosixTransferLinux compares sendfile, copy_file_range, splice,
// fdatasync, posix_fallocate and posix_fadvise with CPython's.
func TestPosixTransferLinux(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
posix.chdir(D)
docs('sendfile', 'copy_file_range', 'splice', 'fdatasync', 'posix_fallocate', 'posix_fadvise')
src = posix.open('src', posix.O_RDWR | posix.O_CREAT)
dst = posix.open('dst', posix.O_RDWR | posix.O_CREAT)
ro = posix.open('src', posix.O_RDONLY)
posix.write(src, bytes(range(65, 91)))
r, w = posix.pipe()
def data(f, *args, **kw):
    posix.ftruncate(dst, 0)
    posix.lseek(dst, 0, 0)
    posix.lseek(src, 3, 0)
    n = f(*args, **kw)
    return n, posix.pread(dst, 100, 0), posix.lseek(src, 0, 1), posix.lseek(dst, 0, 1)
show('sendfile', data, posix.sendfile, dst, src, 0, 5)
show('sendfile None', data, posix.sendfile, dst, src, None, 5)
show('sendfile keywords', data, posix.sendfile, out_fd=dst, in_fd=src, offset=2, count=100)
show('sendfile zero', data, posix.sendfile, dst, src, 0, 0)
show('sendfile past the end', data, posix.sendfile, dst, src, 1000, 5)
show('sendfile pipe', lambda: (posix.sendfile(w, src, 1, 4), posix.read(r, 10)))
show('sendfile negative count', posix.sendfile, dst, src, 0, -1)
show('sendfile negative offset', posix.sendfile, dst, src, -1, 1)
show('sendfile offset str', posix.sendfile, dst, src, 'x', 1)
show('sendfile bad fds', posix.sendfile, 9999, src, 0, 1)
show('sendfile bad in', posix.sendfile, dst, 9999, 0, 1)
show('sendfile five', posix.sendfile, dst, src, 0, 1, ())
show('sendfile count str', posix.sendfile, dst, src, 0, 'x')
show('copy', data, posix.copy_file_range, src, dst, 5)
show('copy offsets', data, posix.copy_file_range, src, dst, 5, 1, 2)
show('copy keywords', data, lambda: posix.copy_file_range(src=src, dst=dst, count=4, offset_dst=1))
show('copy zero', data, posix.copy_file_range, src, dst, 0)
show('copy negative', posix.copy_file_range, src, dst, -1)
show('copy offset str', posix.copy_file_range, src, dst, 1, 'x')
show('copy bad fd', posix.copy_file_range, 9999, dst, 1)
show('copy read-only', posix.copy_file_range, src, ro, 1)
show('copy two', posix.copy_file_range, src, dst)
show('splice to a pipe', lambda: (posix.splice(src, w, 5, offset_src=2), posix.read(r, 10)))
show('splice position', lambda: (posix.lseek(src, 1, 0), posix.splice(src, w, 3), posix.read(r, 10), posix.lseek(src, 0, 1)))
show('splice from a pipe', data, lambda: (posix.write(w, b'pipe data'), posix.splice(r, dst, 4, offset_dst=1), posix.read(r, 10)))
show('splice flags', lambda: posix.splice(r, dst, 4, flags=posix.SPLICE_F_NONBLOCK))
show('splice files', posix.splice, src, dst, 4)
show('splice pipe offset', posix.splice, src, w, 4, 0, 0)
show('splice negative', posix.splice, src, w, -1)
show('splice zero', posix.splice, src, w, 0)
show('splice bad fd', posix.splice, 9999, w, 1)
show('splice flags -1', posix.splice, src, w, 1, None, None, -1)
show('splice flags str', posix.splice, src, w, 1, None, None, 'x')
show('fdatasync', posix.fdatasync, src)
show('fdatasync bad fd', posix.fdatasync, 9999)
show('fdatasync pipe', posix.fdatasync, r)
show('fdatasync str', posix.fdatasync, 'x')
show('fallocate', lambda: (posix.posix_fallocate(dst, 0, 10000), posix.fstat(dst).st_size))
show('fallocate smaller', lambda: (posix.posix_fallocate(dst, 5, 10), posix.fstat(dst).st_size))
show('fallocate at', lambda: (posix.posix_fallocate(dst, 20000, 1), posix.fstat(dst).st_size))
show('fallocate keeps', lambda: (posix.posix_fallocate(src, 0, 26), posix.pread(src, 100, 0)))
show('fallocate zero', posix.posix_fallocate, dst, 0, 0)
show('fallocate negative', posix.posix_fallocate, dst, 0, -42)
show('fallocate offset negative', posix.posix_fallocate, dst, -42, 10)
show('fallocate bad fd', posix.posix_fallocate, 9999, 0, 10)
show('fallocate read-only', posix.posix_fallocate, ro, 0, 10)
show('fallocate pipe', posix.posix_fallocate, w, 0, 10)
show('fallocate str', posix.posix_fallocate, dst, 'x', 10)
show('fallocate two', posix.posix_fallocate, dst, 0)
show('fadvise', posix.posix_fadvise, src, 0, 0, posix.POSIX_FADV_WILLNEED)
show('fadvise all', lambda: [posix.posix_fadvise(src, 0, 0, a) for a in range(6)])
show('fadvise bad advice', posix.posix_fadvise, src, 0, 0, 42)
show('fadvise negative', posix.posix_fadvise, src, 0, -42, 0)
show('fadvise bad fd', posix.posix_fadvise, 9999, 0, 0, 0)
show('fadvise pipe', posix.posix_fadvise, r, 0, 0, 0)
show('fadvise three', posix.posix_fadvise, src, 0, 0)
`, nil)
}

// TestWaitForThreadChildren waits with __WNOTHREAD for children that the main
// thread started, while another thread takes the GIL again and again: the
// kernel looks at the children of the calling thread only, and Go runs the
// wait on another one than the start.
func TestWaitForThreadChildren(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, threading, time
WNOTHREAD = 0x20000000
waits = {
    'waitpid': lambda pid: os.waitpid(pid, WNOTHREAD)[1],
    'wait4': lambda pid: os.wait4(pid, WNOTHREAD)[1],
    'wait3': lambda pid: os.wait3(WNOTHREAD)[1],
    'waitid': lambda pid: os.waitid(os.P_PID, pid, os.WEXITED | WNOTHREAD).si_status,
    'waitid nohang': lambda pid: os.waitid(os.P_PID, pid, os.WEXITED | os.WNOHANG | WNOTHREAD).si_status,
}
stop = threading.Event()
def other():
    while not stop.is_set():
        time.sleep(0.0001)
threads = [threading.Thread(target=other) for _ in range(3)]
for thread in threads: thread.start()
for i in range(12):
    for name, wait in waits.items():
        pid = os.posix_spawn('/bin/sh', ['sh', '-c', 'exit 3'], {})
        if 'nohang' in name:
            os.waitid(os.P_PID, pid, os.WEXITED | os.WNOWAIT)
        try: print(i, name, wait(pid), flush=True)
        except OSError as e: print(i, name, e, flush=True)
stop.set()
for thread in threads: thread.join()
`)
}

// TestPosixFallocateWrite checks the emulation of posix_fallocate for file
// systems without fallocate(2) against posix_fallocate(3): the file grows
// to the end of the range, and what it holds stays.
func TestPosixFallocateWrite(t *testing.T) {
	name := filepath.Join(t.TempDir(), "f")
	data := strings.Repeat("orochi", 2000)
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	size := len(data)
	for _, c := range [][2]int64{{0, 1}, {5, 10}, {4000, 9000}, {0, 12000}, {100, 20000}, {50000, 1}, {49999, 5000}} {
		if err := posix_fallocate_write(eintr{}, int(f.Fd()), c[0], c[1]); err != nil {
			t.Fatalf("range %v: %v", c, err)
		}
		size = max(size, int(c[0]+c[1]))
		got, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if want := data + strings.Repeat("\x00", size-len(data)); string(got) != want {
			t.Fatalf("range %v: the file has %d bytes that differ from the %d expected", c, len(got), len(want))
		}
	}
	for _, flags := range []int{os.O_RDONLY, os.O_WRONLY, os.O_RDWR | os.O_APPEND} {
		g, err := os.OpenFile(name, flags, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := posix_fallocate_write(eintr{}, int(g.Fd()), 0, 1); err != unix.EBADF {
			t.Errorf("flags %#x: error %v, want EBADF", flags, err)
		}
		g.Close()
	}
}

// TestPosixGlibcVersion checks where the version of the GNU C library for
// os.confstr comes from: the libc.so.6 beside the program interpreter,
// which may be a symbolic link, or in lib64, and nothing without one.
func TestPosixGlibcVersion(t *testing.T) {
	dir := posixTestDir(t)
	lib := filepath.Join(dir, "lib")
	if err := os.Mkdir(lib, 0o700); err != nil {
		t.Fatal(err)
	}
	loader, lib64 := filepath.Join(dir, "ld.so"), filepath.Join(dir, "lib64")
	if got := glibc_find(loader, lib64); got != "" {
		t.Errorf("without a loader: %q", got)
	}
	if err := os.WriteFile(filepath.Join(lib, "ld.so"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("lib/ld.so", loader); err != nil {
		t.Fatal(err)
	}
	if got := glibc_find(loader, lib64); got != "" {
		t.Errorf("without libc.so.6: %q", got)
	}
	// Red Hat's systems on arm64 have the loader in lib and the library in
	// lib64.
	if err := os.Mkdir(lib64, 0o700); err != nil {
		t.Fatal(err)
	}
	libc := filepath.Join(lib64, "libc.so.6")
	if err := os.WriteFile(libc, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := glibc_find(loader, lib64); got != libc {
		t.Errorf("libc.so.6 in lib64: got %q, want %q", got, libc)
	}
	libc = filepath.Join(lib, "libc.so.6")
	if err := os.WriteFile(libc, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := glibc_find(loader, lib64); got != libc {
		t.Errorf("libc.so.6: got %q, want %q", got, libc)
	}
	for data, want := range map[string][2]string{
		"":                                     {},
		"\x00glibc 2.39\x00x\x00NPTL 2.39\x00": {"glibc 2.39", "NPTL 2.39"},
		"\x00glibc 2.41.9000\x00":              {"glibc 2.41.9000", ""},
		"\x00the glibc 2.39\x00glibc 2.x\x00":  {},
	} {
		if got := glibc_version_strings([]byte(data)); got != want {
			t.Errorf("%q: got %q, want %q", data, got, want)
		}
	}
	if glibc_path() != "" && glibc_versions()[0] == "" {
		t.Errorf("%s has no version", glibc_path())
	}
}

// TestPosixChmodNoFollow checks the two ways to change a mode without
// following a link, that of kernels without fchmodat2 and the sandbox's:
// the results were observed with the C library's fchmodat.
func TestPosixChmodNoFollow(t *testing.T) {
	if unix.Access("/proc/self/fd", unix.F_OK) != nil {
		t.Skip("/proc is not mounted")
	}
	ts := newTestThreadState(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o644)
	os.WriteFile(filepath.Join(dir, "closed"), nil, 0)
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.Symlink("file", filepath.Join(dir, "link"))
	os.Symlink("nothing", filepath.Join(dir, "dangling"))
	os.Symlink("sub", filepath.Join(dir, "sublink"))
	unix.Mkfifo(filepath.Join(dir, "fifo"), 0o644)
	dirfd, err := unix.Open(dir, unix.O_PATH, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dirfd)

	for _, c := range []struct {
		name  string
		flag  int
		errno unix.Errno
	}{
		{"file", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"closed", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"sub", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"fifo", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"sublink/", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"link", unix.AT_SYMLINK_NOFOLLOW, unix.EOPNOTSUPP},
		{"dangling", unix.AT_SYMLINK_NOFOLLOW, unix.EOPNOTSUPP},
		{"sublink", unix.AT_SYMLINK_NOFOLLOW, unix.EOPNOTSUPP},
		{"missing", unix.AT_SYMLINK_NOFOLLOW, unix.ENOENT},
		{"", unix.AT_SYMLINK_NOFOLLOW, unix.ENOENT},
		{"file/x", unix.AT_SYMLINK_NOFOLLOW, unix.ENOTDIR},
		{"file", unix.AT_SYMLINK_NOFOLLOW | unix.AT_EMPTY_PATH, unix.EINVAL},
		{"file", 1, unix.EINVAL},
	} {
		ts.errno = 0
		if r := fchmodat_fallback(ts, dirfd, c.name, 0o600, c.flag); (r == 0) != (c.errno == 0) || ts.errno != int(c.errno) {
			t.Errorf("fchmodat_fallback(%q, %#x) = %d, errno %d, want errno %d", c.name, c.flag, r, ts.errno, c.errno)
		}
		if c.flag == unix.AT_SYMLINK_NOFOLLOW {
			if err := sbChmodNoFollow(dirfd, c.name, 0o600); posix_errno(err) != int(c.errno) && !(err == nil && c.errno == 0) {
				t.Errorf("sbChmodNoFollow(%q): %v, want errno %d", c.name, err, c.errno)
			}
		}
		if st, err := os.Lstat(dir + "/" + c.name); c.errno == 0 && (err != nil || st.Mode().Perm() != 0o600) {
			t.Errorf("%q: mode %v, %v", c.name, st.Mode(), err)
		}
	}

	// A name that changes between a file and a link all the time: the file
	// that the link leads to keeps its mode.
	target := filepath.Join(t.TempDir(), "target")
	os.WriteFile(target, nil, 0o644)
	a, b, name := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "name")
	os.WriteFile(a, nil, 0o644)
	os.Symlink(target, b)
	os.WriteFile(name, nil, 0o644)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			unix.Renameat2(unix.AT_FDCWD, name, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
		}
	}()
	changed := 0
	for range 20000 {
		if chmod_nofollow(dirfd, "name", 0o600) == nil {
			changed++
		}
		if sbChmodNoFollow(dirfd, "name", 0o600) == nil {
			changed++
		}
	}
	close(stop)
	<-done
	if st, err := os.Lstat(target); err != nil || st.Mode().Perm() != 0o644 {
		t.Errorf("the mode of the link's target changed: %v %v", st.Mode(), err)
	}
	t.Logf("%d of 40000 calls found the file", changed)
}

func init() {
	signalChildModes["fchmodat2"] = func() {
		if err := posixRefuseFchmodat2(); err != nil {
			fmt.Println("skip:", err)
			return
		}
		dir := os.Getenv("OROCHI_CHMOD_DIR")
		fmt.Println(unix.Fchmodat(unix.AT_FDCWD, dir+"/file", 0o640, unix.AT_SYMLINK_NOFOLLOW))
		for _, name := range []string{"file", "link", "missing"} {
			fmt.Println(sbChmodNoFollow(unix.AT_FDCWD, dir+"/"+name, 0o600))
		}
	}
}

// posixRefuseFchmodat2 installs a seccomp filter that fails fchmodat2 with
// EPERM, as filters do that were written before that system call.
func posixRefuseFchmodat2() error {
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS}, // the number of the system call
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_FCHMODAT2, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	runtime.LockOSThread() // PR_SET_NO_NEW_PRIVS is the thread's
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&prog))); e != 0 {
		return e
	}
	return nil
}

// TestPosixChmodNoFollowFiltered checks the sandbox's chmod where a seccomp
// filter refuses fchmodat2 with EPERM.
func TestPosixChmodNoFollowFiltered(t *testing.T) {
	signalChildCheck()
	dir := t.TempDir()
	os.WriteFile(dir+"/file", nil, 0o644)
	os.Symlink("file", dir+"/link")
	t.Setenv("OROCHI_CHMOD_DIR", dir)
	cmd := cpytest.Child(t, os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), signalModeEnv+"=fchmodat2")
	out, err := cmd.CombinedOutput()
	if strings.HasPrefix(string(out), "skip:") {
		t.Skip(string(out))
	}
	want := fmt.Sprintf("%v\n<nil>\n%v\n%v\n", unix.EPERM, unix.EOPNOTSUPP, unix.ENOENT)
	if string(out) != want || err != nil {
		t.Errorf("got %q, %v; want %q", out, err, want)
	}
	if st, err := os.Lstat(dir + "/file"); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
}

func TestPosixLoginName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loginuid")
	if _, ok := loginuid(path); ok {
		t.Error("a login uid without the file")
	}
	for data, want := range map[string]int64{"0": 0, "1000": 1000, "4294967294": 1<<32 - 2,
		"4294967295": -1, "": -1, "x": -1, "-1": -1, "4294967296": -1} {
		os.WriteFile(path, []byte(data), 0o644)
		got, ok := loginuid(path)
		if ok != (want >= 0) || ok && int64(got) != want {
			t.Errorf("loginuid %q = %d %v, want %d", data, got, ok, want)
		}
	}

	size := 384
	if runtime.GOARCH == "arm64" || runtime.GOARCH == "riscv64" || runtime.GOARCH == "loong64" {
		size = 400
	}
	utmp := func(recs ...any) (b []byte) {
		for i := 0; i < len(recs); i += 3 {
			r := make([]byte, size)
			binary.NativeEndian.PutUint16(r, uint16(recs[i].(int)))
			copy(r[8:40], recs[i+1].(string))
			copy(r[44:76], recs[i+2].(string))
			b = append(b, r...)
		}
		return b
	}
	long := "abcdefghijklmnopqrstuvwxyz0123456789"
	for _, c := range []struct {
		data []byte
		want string // "-" for none
	}{
		{nil, "-"}, {[]byte("short"), "-"},
		{utmp(7, "pts/1", "mia"), "mia"},
		{utmp(6, "pts/1", "LOGIN"), "LOGIN"},
		{utmp(7, "pts/11", "ann", 7, "pts/1", "mia", 7, "pts/1", "zoe"), "mia"},
		{utmp(8, "pts/1", "dead", 5, "pts/1", "init", 0, "pts/1", "empty", 2, "pts/1", "reboot"), "-"},
		{utmp(7, "/dev/pts/1", "mia"), "-"},
		{utmp(7, "pts/1", ""), ""},
		{utmp(7, "pts/1", long), long[:32]},
		{append(utmp(7, "pts/2", "mia"), "short"...), "-"},
	} {
		got, ok := utmp_user(c.data, "pts/1")
		if !ok {
			got = "-"
		}
		if got != c.want {
			t.Errorf("utmp_user = %q, want %q", got, c.want)
		}
	}

	// The errors, which CPython's os.getlogin has with such a standard input.
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])
	closed, err := unix.FcntlInt(uintptr(p[0]), unix.F_DUPFD_CLOEXEC, 900)
	if err != nil {
		t.Fatal(err)
	}
	unix.Close(closed)
	open := func(name string, flags int) int {
		fd, err := unix.Open(name, flags|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { unix.Close(fd) })
		return fd
	}
	utmpPath := filepath.Join(t.TempDir(), "utmp")
	for _, c := range []struct {
		name string
		fd   int
		want unix.Errno
	}{
		{"closed", closed, unix.EBADF}, {"pipe", p[0], unix.ENOTTY}, {"file", open(path, unix.O_RDONLY), unix.ENOTTY},
		{"/dev/null", open("/dev/null", unix.O_RDWR), unix.ENOTTY},
	} {
		if got, e := tty_login(c.fd, utmpPath); got != "" || e != int(c.want) {
			t.Errorf("tty_login of %s = %q %d, want errno %d", c.name, got, e, c.want)
		}
	}
	ptmx := open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY)
	n, err := unix.IoctlGetInt(ptmx, unix.TIOCGPTN)
	if err == nil {
		err = unix.IoctlSetPointerInt(ptmx, unix.TIOCSPTLCK, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("pts/%d", n)
	tty := open("/dev/"+line, unix.O_RDWR|unix.O_NOCTTY)
	if got, e := tty_login(tty, utmpPath); got != "" || e != ENOENT {
		t.Errorf("tty_login without a utmp file = %q %d, want ENOENT", got, e)
	}
	os.WriteFile(utmpPath, utmp(7, "pts/x", "zoe", 7, line, "mia"), 0o644)
	if got, e := tty_login(tty, utmpPath); got != "mia" || e != 0 {
		t.Errorf("tty_login = %q %d, want mia", got, e)
	}

	// The name with its NUL must fit.
	if uid, ok := loginuid(loginuid_path); ok {
		if pw, found := posix_getpwuid_r(nil, uid); found {
			n := len(pw.pwName)
			b := bytes.Repeat([]byte{'z'}, n+1)
			if r := getlogin_r(b); r != 0 || charbuf_str(b) != pw.pwName || b[n] != 0 {
				t.Errorf("getlogin_r = %d %q, want %q", r, b, pw.pwName)
			}
			if r := getlogin_r(b[:n]); r != int(unix.ERANGE) {
				t.Errorf("getlogin_r with %d bytes = %d, want ERANGE", n, r)
			}
		}
	}
}

func TestPosixLoadavgAndProcessors(t *testing.T) {
	var more [5]float64
	for n, want := range map[int]int{-1: 0, 0: 0, 1: 1, 3: 3, 5: 3} {
		if got := getloadavg(more[:], n); got != want || more[3] != 0 || more[4] != 0 {
			t.Errorf("getloadavg of %d = %d %v, want %d", n, got, more, want)
		}
	}
	// The samples are those of /proc/loadavg (proc(5)), which has them with
	// two decimals, unless they change between the two readings.
	if _, err := os.Stat("/proc/loadavg"); err == nil {
		var text [3]float64
		same := false
		for i := 0; i < 5 && !same; i++ {
			data, _ := os.ReadFile("/proc/loadavg")
			getloadavg(more[:], 3)
			fmt.Sscan(string(data), &text[0], &text[1], &text[2])
			same = true
			for k, v := range text {
				same = same && math.Abs(more[k]-v) < 0.0051
			}
		}
		if !same {
			t.Errorf("getloadavg = %v, /proc/loadavg has %v", more[:3], text)
		}
	}

	// Not less than what this process may run on.
	if got := sysconf_SC_NPROCESSORS_ONLN(); got < runtime.NumCPU() {
		t.Errorf("sysconf(_SC_NPROCESSORS_ONLN) = %d with %d processors to run on", got, runtime.NumCPU())
	}
}

// TestPosixCloseRuntimeDescriptors closes every descriptor but the standard
// streams, as programs do that become daemons: Go's runtime keeps those that
// it waits with.
func TestPosixCloseRuntimeDescriptors(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "main", `import gc
def still_runs(label):
    gc.collect()
    time.sleep(0.01)
    print(label, posix.system('exit 3'), flush=True)
r, w = posix.pipe()
posix.closerange(3, 1 << 20)
show('read', posix.read, r, 1)
still_runs('closerange to a big number')
r, w = posix.pipe()
posix.closerange(3, w + 1)
show('write', posix.write, w, b'x')
still_runs('closerange')
posix.pipe()
for fd in range(3, 100):
    try:
        posix.close(fd)
    except OSError as e:
        if e.errno != 9:
            print(fd, e)
still_runs('close')
`)
}
