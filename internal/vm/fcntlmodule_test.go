//go:build darwin || linux

package vm

import (
	"fmt"
	"path/filepath"
	"testing"
)

// fcntlPrelude defines check, which prints what a call returns or the
// exception it raises, and FIONREAD, the ioctl request of the platform.
const fcntlPrelude = `
import fcntl, os, sys
def check(f, *args, **kw):
    try:
        r = f(*args, **kw)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print('ok', repr(r))
FIONREAD = 0x4004667f if sys.platform == 'darwin' else 0x541B
`

// TestFcntlModule compares the fcntl module's names, constants and
// documentation with CPython's.
func TestFcntlModule(t *testing.T) {
	checkSameAsCPython(t, fcntlPrelude+`
names = [k for k in vars(fcntl) if not k.startswith('__')]
print(names)
for k in names:
    v = getattr(fcntl, k)
    if isinstance(v, int):
        print(k, v)
    else:
        print(k, type(v).__name__, v.__name__, v.__qualname__, v.__module__, v.__text_signature__)
        print(repr(v.__doc__))
print(repr(fcntl.__doc__), fcntl.__name__)
`)
}

// TestFcntlFcntl checks fcntl.fcntl on a pipe: its flags and descriptor
// flags with integer arguments, the buffer form with bytes, str and
// buffers, and the errors of its arguments and of the call.
func TestFcntlFcntl(t *testing.T) {
	checkSameAsCPython(t, fcntlPrelude+`
r, w = os.pipe()
fl = fcntl.fcntl(r, fcntl.F_GETFL)
print(fl & os.O_NONBLOCK, fl & os.O_ACCMODE == os.O_RDONLY)
print(fcntl.fcntl(r, fcntl.F_SETFL, fl | os.O_NONBLOCK))
print(fcntl.fcntl(r, fcntl.F_GETFL) & os.O_NONBLOCK == os.O_NONBLOCK)
check(os.read, r, 1)
print(fcntl.fcntl(r, fcntl.F_SETFL, fl))
print(fcntl.fcntl(r, fcntl.F_GETFL) == fl)
print(fcntl.fcntl(w, fcntl.F_GETFL) & os.O_ACCMODE == os.O_WRONLY)
print(fcntl.fcntl(r, fcntl.F_GETFD))
print(fcntl.fcntl(r, fcntl.F_SETFD, 0), fcntl.fcntl(r, fcntl.F_GETFD))
print(fcntl.fcntl(r, fcntl.F_SETFD, fcntl.FD_CLOEXEC), fcntl.fcntl(r, fcntl.F_GETFD))
class F:
    def fileno(self):
        return r
print(fcntl.fcntl(F(), fcntl.F_GETFD))
class I:
    def __index__(self):
        return 0
print(fcntl.fcntl(r, fcntl.F_SETFD, I()), fcntl.fcntl(r, fcntl.F_GETFD))
print(fcntl.fcntl(r, fcntl.F_SETFD, True), fcntl.fcntl(r, fcntl.F_GETFD))
print(fcntl.fcntl(r, fcntl.F_SETFD, 2**32 + 1), fcntl.fcntl(r, fcntl.F_GETFD))
print(fcntl.fcntl(r, fcntl.F_SETFD, -2**32), fcntl.fcntl(r, fcntl.F_GETFD))
n = fcntl.fcntl(r, fcntl.F_DUPFD, 500)
print(n >= 500, fcntl.fcntl(n, fcntl.F_GETFD))
os.close(n)
n = fcntl.fcntl(r, fcntl.F_DUPFD_CLOEXEC, 500)
print(n >= 500, fcntl.fcntl(n, fcntl.F_GETFD))
os.close(n)

# The kernel ignores the argument of F_GETFD: fcntl returns the buffer.
print(fcntl.fcntl(r, fcntl.F_GETFD, b'abc'))
print(fcntl.fcntl(r, fcntl.F_GETFD, 'abc€'))
print(fcntl.fcntl(r, fcntl.F_GETFD, bytearray(b'xy')))
print(fcntl.fcntl(r, fcntl.F_GETFD, memoryview(b'xyz')))
print(fcntl.fcntl(r, fcntl.F_GETFD, b''))
print(len(fcntl.fcntl(r, fcntl.F_GETFD, bytes(1024))))
check(fcntl.fcntl, r, fcntl.F_GETFD, bytes(1025))
check(fcntl.fcntl, r, fcntl.F_GETFD, 'x' * 1025)
check(fcntl.fcntl, r, fcntl.F_GETFD, memoryview(b'abcd')[::2])
check(fcntl.fcntl, r, fcntl.F_GETFD, 'a\udc80')
check(fcntl.fcntl, r, fcntl.F_GETFD, 1.5)
check(fcntl.fcntl, r, fcntl.F_GETFD, None)
check(fcntl.fcntl, r, fcntl.F_GETFD, [])

check(fcntl.fcntl)
check(fcntl.fcntl, r)
check(fcntl.fcntl, r, 1, 2, 3)
check(fcntl.fcntl, r, cmd=1)
check(fcntl.fcntl, 'x', fcntl.F_GETFD)
check(fcntl.fcntl, -1, fcntl.F_GETFD)
check(fcntl.fcntl, 2**31, fcntl.F_GETFD)
check(fcntl.fcntl, 100000, fcntl.F_GETFD)
check(fcntl.fcntl, 100000, fcntl.F_GETFD, b'ab')
check(fcntl.fcntl, r, 'x')
check(fcntl.fcntl, r, 2**31)
check(fcntl.fcntl, r, 1.0)
check(fcntl.fcntl, r, 12345)
check(fcntl.fcntl, r, 12345, b'ab')
check(fcntl.fcntl, w, fcntl.F_GETLK, b'')
os.close(r)
os.close(w)
`)
}

// TestFcntlFile checks fcntl.fcntl on a file: F_GETLK with a struct
// flock in a buffer, and on darwin F_GETPATH and F_NOCACHE.
func TestFcntlFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	checkSameAsCPython(t, fcntlPrelude+fmt.Sprintf("path = %q\n", path)+`
import _struct
fd = os.open(path, os.O_RDWR | os.O_CREAT, 0o600)
os.write(fd, b'hello')
if sys.platform == 'darwin':
    # struct flock: l_start, l_len, l_pid, l_type, l_whence
    fmt = 'qqihh'
    lk = _struct.pack(fmt, 0, 0, 0, fcntl.F_WRLCK, 0)
    res = fcntl.fcntl(fd, fcntl.F_GETLK, lk)
    print(_struct.unpack(fmt, res)[3] == fcntl.F_UNLCK)
    res = fcntl.fcntl(fd, fcntl.F_GETPATH, bytes(1024))
    print(len(res), res.rstrip(b'\0') == os.fsencode(os.path.realpath(path)))
    check(fcntl.fcntl, fd, fcntl.F_GETPATH, bytes(10))
    print(fcntl.fcntl(fd, fcntl.F_NOCACHE, 1), fcntl.fcntl(fd, fcntl.F_NOCACHE, 0))
else:
    # struct flock: l_type, l_whence, l_start, l_len, l_pid
    fmt = 'hhqqi4x'
    lk = _struct.pack(fmt, fcntl.F_WRLCK, 0, 0, 0, 0)
    res = fcntl.fcntl(fd, fcntl.F_GETLK, lk)
    print(_struct.unpack(fmt, res)[0] == fcntl.F_UNLCK)
print(fcntl.fcntl(fd, fcntl.F_GETFL) & os.O_ACCMODE == os.O_RDWR)
os.close(fd)
`)
}

// TestFcntlIoctl checks fcntl.ioctl with FIONREAD on a pipe: the mutable
// buffer form (copied to a buffer of 1024 bytes or passed in place), the
// immutable forms, the integer form, and the errors.
func TestFcntlIoctl(t *testing.T) {
	checkSameAsCPython(t, fcntlPrelude+`
import _io
r, w = os.pipe()
os.write(w, b'hello')
def n(b):
    return int.from_bytes(bytes(b)[:4], sys.byteorder)
buf = bytearray(4)
print(fcntl.ioctl(r, FIONREAD, buf), n(buf))
buf = bytearray(4)
res = fcntl.ioctl(r, FIONREAD, buf, False)
print(type(res).__name__, n(res), buf)
check(fcntl.ioctl, r, FIONREAD, buf, mutate_flag=True)
print(n(fcntl.ioctl(r, FIONREAD, b'\0\0\0\0')))
print(n(fcntl.ioctl(r, FIONREAD, '\0\0\0\0')))
print(n(fcntl.ioctl(r, FIONREAD, memoryview(b'\0\0\0\0'))))
big = bytearray(2000)
print(fcntl.ioctl(r, FIONREAD, big), n(big), big[4:] == bytes(1996))
exact = bytearray(1024)
print(fcntl.ioctl(r, FIONREAD, exact), n(exact), exact[4:] == bytes(1020))
m = memoryview(bytearray(8))[2:6]
print(fcntl.ioctl(r, FIONREAD, m), n(m), m.obj)
b = _io.BytesIO(bytes(4))
print(fcntl.ioctl(r, FIONREAD, b.getbuffer()), n(b.getvalue()))
check(fcntl.ioctl, r, FIONREAD, bytearray(2000), 0)
print(n(fcntl.ioctl(r, FIONREAD, bytearray(1024), False)))
check(fcntl.ioctl, r, FIONREAD, bytearray(1025), False)
check(fcntl.ioctl, r, FIONREAD, b'x' * 1025)
check(fcntl.ioctl, r, FIONREAD, memoryview(bytearray(8))[::2])
check(fcntl.ioctl, r, FIONREAD, memoryview(b'abcdefgh')[::2])
check(fcntl.ioctl, r, FIONREAD, 'a\udc80')
check(fcntl.ioctl, r, FIONREAD, 1.5)
check(fcntl.ioctl, r, FIONREAD, None)
check(fcntl.ioctl, r, FIONREAD)
check(fcntl.ioctl, r, FIONREAD, 0)
check(fcntl.ioctl, r, FIONREAD, 2**31)
check(fcntl.ioctl, r, FIONREAD, -2**31 - 1)
check(fcntl.ioctl, r, FIONREAD + 2**64, bytearray(4))
check(fcntl.ioctl, r, -1, bytearray(4))
check(fcntl.ioctl, r, 0, 0)
check(fcntl.ioctl, r, 'x')
check(fcntl.ioctl, r, 1.5)
check(fcntl.ioctl, 100000, FIONREAD, bytearray(4))
check(fcntl.ioctl, 100000, FIONREAD, bytearray(2000))
check(fcntl.ioctl, 100000, FIONREAD, b'1234')
check(fcntl.ioctl, -5, FIONREAD)
check(fcntl.ioctl, 'x', FIONREAD)
check(fcntl.ioctl)
check(fcntl.ioctl, r)
check(fcntl.ioctl, r, 1, 2, 3, 4)
check(fcntl.ioctl, r, FIONREAD, bytearray(4), [])
class B:
    def __bool__(self):
        raise RuntimeError('bool')
check(fcntl.ioctl, r, FIONREAD, bytearray(4), B())
os.close(r)
os.close(w)
`)
}

// TestFcntlFlockLockf checks fcntl.flock and fcntl.lockf on a temporary
// file: the locks taken, the conflicts of flock between two open file
// descriptions, and the errors.
func TestFcntlFlockLockf(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	checkSameAsCPython(t, fcntlPrelude+fmt.Sprintf("path = %q\n", path)+`
fd = os.open(path, os.O_RDWR | os.O_CREAT, 0o600)
fd2 = os.open(path, os.O_RDWR)
rdonly = os.open(path, os.O_RDONLY)
print(fcntl.flock(fd, fcntl.LOCK_EX))
check(fcntl.flock, fd2, fcntl.LOCK_EX | fcntl.LOCK_NB)
check(fcntl.flock, fd2, fcntl.LOCK_SH | fcntl.LOCK_NB)
print(fcntl.flock(fd, fcntl.LOCK_UN))
print(fcntl.flock(fd2, fcntl.LOCK_SH | fcntl.LOCK_NB))
print(fcntl.flock(fd, fcntl.LOCK_SH | fcntl.LOCK_NB))
check(fcntl.flock, fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
print(fcntl.flock(fd2, fcntl.LOCK_UN), fcntl.flock(fd, fcntl.LOCK_UN))
class F:
    def fileno(self):
        return fd
print(fcntl.flock(F(), fcntl.LOCK_EX | fcntl.LOCK_NB), fcntl.flock(F(), fcntl.LOCK_UN))
check(fcntl.flock, fd, 0)
check(fcntl.flock, fd, fcntl.LOCK_NB)
check(fcntl.flock, 100000, fcntl.LOCK_SH)
check(fcntl.flock, -1, fcntl.LOCK_SH)
check(fcntl.flock, 'x', fcntl.LOCK_SH)
check(fcntl.flock, fd, 'x')
check(fcntl.flock, fd, 2**31)
check(fcntl.flock, fd)
check(fcntl.flock, fd, 1, 2)
check(fcntl.flock)

print(fcntl.lockf(fd, fcntl.LOCK_EX))
print(fcntl.lockf(fd, fcntl.LOCK_UN))
print(fcntl.lockf(fd, fcntl.LOCK_SH | fcntl.LOCK_NB, 10, 5, os.SEEK_SET))
print(fcntl.lockf(fd, fcntl.LOCK_UN, 10, 5))
print(fcntl.lockf(fd, fcntl.LOCK_EX | fcntl.LOCK_NB, 0, 0, os.SEEK_END))
print(fcntl.lockf(fd, fcntl.LOCK_UN, 0, 0, os.SEEK_END))
print(fcntl.lockf(fd, fcntl.LOCK_EX | fcntl.LOCK_SH, 1))
check(fcntl.lockf, fd, fcntl.LOCK_UN | fcntl.LOCK_NB)
print(fcntl.lockf(F(), fcntl.LOCK_EX, 1, 2, 0), fcntl.lockf(F(), fcntl.LOCK_UN, 1, 2, 0))
check(fcntl.lockf, rdonly, fcntl.LOCK_EX)
check(fcntl.lockf, rdonly, fcntl.LOCK_SH)
check(fcntl.lockf, fd, 0)
check(fcntl.lockf, fd, fcntl.LOCK_NB)
check(fcntl.lockf, fd, fcntl.LOCK_SH, 0, 0, 99)
check(fcntl.lockf, fd, fcntl.LOCK_SH, -1)
check(fcntl.lockf, fd, fcntl.LOCK_SH, 1, -5)
check(fcntl.lockf, fd, fcntl.LOCK_SH, 1.5, 'y')
check(fcntl.lockf, fd, fcntl.LOCK_SH, 1.5)
check(fcntl.lockf, fd, fcntl.LOCK_SH, 2**70)
check(fcntl.lockf, fd, fcntl.LOCK_SH, 0, 2**70)
check(fcntl.lockf, fd, fcntl.LOCK_SH, 0, 0, 2**40)
check(fcntl.lockf, fd, fcntl.LOCK_SH, 0, 0, 'x')
check(fcntl.lockf, 100000, fcntl.LOCK_SH)
check(fcntl.lockf, -1, fcntl.LOCK_SH)
check(fcntl.lockf, fd)
check(fcntl.lockf, fd, 1, 2, 3, 4, 5)
check(fcntl.lockf)
os.close(fd)
os.close(fd2)
os.close(rdonly)
`)
}

// TestFcntlAudit checks the audit events of the fcntl module's functions.
func TestFcntlAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit")
	checkSameAsCPython(t, fcntlPrelude+fmt.Sprintf("path = %q\n", path)+`
fd = os.open(path, os.O_RDWR | os.O_CREAT, 0o600)
def hook(ev, args):
    if ev.startswith('fcntl.'):
        print(ev, args[0] == fd, args[1:])
sys.addaudithook(hook)
fcntl.fcntl(fd, fcntl.F_GETFD)
fcntl.fcntl(fd, fcntl.F_GETFD, 1)
fcntl.fcntl(fd, fcntl.F_GETFD, b'ab')
fcntl.ioctl(fd, FIONREAD, bytearray(4))
check(fcntl.ioctl, fd, 2**64 - 1)
check(fcntl.ioctl, fd, -1, 5)
fcntl.flock(fd, fcntl.LOCK_SH)
fcntl.flock(fd, fcntl.LOCK_UN)
fcntl.lockf(fd, fcntl.LOCK_SH)
fcntl.lockf(fd, fcntl.LOCK_UN, 3)
fcntl.lockf(fd, fcntl.LOCK_UN, 3, 4, 0)
check(fcntl.lockf, fd, 0, 1, 2, 3)
def deny(ev, args):
    if ev == 'fcntl.flock':
        raise RuntimeError('denied')
sys.addaudithook(deny)
check(fcntl.flock, fd, fcntl.LOCK_SH)
os.close(fd)
`)
}
