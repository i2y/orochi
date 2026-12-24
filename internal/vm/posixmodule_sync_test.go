//go:build darwin || linux

package vm

import (
	"strconv"
	"testing"
)

// TestPosixSyncChroot compares sync, chroot and lockf with CPython's.
// chroot is called without the privileges for it, or on names that do not
// exist.
func TestPosixSyncChroot(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
posix.chdir(D)
docs('sync', 'chroot', 'lockf', 'fsync')
show('sync', posix.sync)
show('sync arg', posix.sync, 1)
if posix.geteuid() != 0:
    show('chroot', posix.chroot, D)
    show('chroot bytes', posix.chroot, D.encode())
    show('chroot keyword', lambda: posix.chroot(path=D))
    show('chroot missing', posix.chroot, 'nope')
show('chroot int', posix.chroot, 0)
show('chroot None', posix.chroot, None)
show('chroot nul', posix.chroot, 'a\0b')
show('chroot none', posix.chroot)
show('chroot two', posix.chroot, 'a', 'b')

fd = posix.open('f', posix.O_RDWR | posix.O_CREAT)
fd2 = posix.open('f', posix.O_RDWR)
ro = posix.open('f', posix.O_RDONLY)
posix.write(fd, b'x' * 100)
for command in ('F_LOCK', 'F_TLOCK', 'F_TEST', 'F_ULOCK'):
    c = getattr(posix, command)
    show(command, lambda: c)
    for length in (0, 10, -10, 1000, 2**62):
        show('%s %d' % (command, length), posix.lockf, fd, c, length)
        show('%s %d other descriptor' % (command, length), posix.lockf, fd2, c, length)
    show(command + ' before the start', posix.lockf, fd, c, -1000)
    show(command + ' bad fd', posix.lockf, 9999, c, 0)
    show(command + ' fd -1', posix.lockf, -1, c, 0)
show('read-only lock', posix.lockf, ro, posix.F_TLOCK, 0)
show('read-only unlock', posix.lockf, ro, posix.F_ULOCK, 0)
show('bad command', posix.lockf, fd, 4, 0)
show('bad command -1', posix.lockf, fd, -1, 0)
show('bad command and fd', posix.lockf, 9999, 77, 0)
show('two', posix.lockf, fd, 1)
show('four', posix.lockf, fd, 1, 0, 0)
show('fd str', posix.lockf, 'x', 1, 0)
show('command str', posix.lockf, fd, 'x', 0)
show('length str', posix.lockf, fd, 1, 'x')
show('length float', posix.lockf, fd, 1, 1.5)
show('length big', posix.lockf, fd, 1, 2**70)
show('keyword', lambda: posix.lockf(fd, 1, length=0))
`, nil)
}

// TestPosixLockfProcesses checks that a lock of another process is seen by
// os.lockf (F_TEST and F_TLOCK), and that F_LOCK waits for it.
func TestPosixLockfProcesses(t *testing.T) {
	checkSameAsCPython(t, `
import errno, os, subprocess, tempfile
CHILD = '''
import fcntl, os, sys
fd = os.open(sys.argv[1], os.O_RDWR)
fcntl.lockf(fd, fcntl.LOCK_EX, 10, 5)
print('locked', flush=True)
sys.stdin.readline()
'''
def attempt(label, *args):
    try:
        print(label, os.lockf(*args))
    except OSError as e:
        print(label, type(e).__name__, e.errno in (errno.EACCES, errno.EAGAIN))
with tempfile.TemporaryDirectory() as d:
    PYTHON = `+strconv.Quote(cpython(t))+`
    name = os.path.join(d, 'f')
    fd = os.open(name, os.O_RDWR | os.O_CREAT)
    os.write(fd, b'x' * 50)
    p = subprocess.Popen([PYTHON, '-c', CHILD, name], env={}, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    try:
        assert p.stdout.readline() == b'locked\n'
        os.lseek(fd, 0, 0)
        attempt('test before', fd, os.F_TEST, 5)
        attempt('test over', fd, os.F_TEST, 6)
        attempt('test all', fd, os.F_TEST, 0)
        attempt('trylock before', fd, os.F_TLOCK, 5)
        attempt('trylock over', fd, os.F_TLOCK, 0)
        os.lseek(fd, 15, 0)
        attempt('test after', fd, os.F_TEST, 0)
        attempt('test back', fd, os.F_TEST, -1)
        os.lseek(fd, 0, 0)
        p.stdin.write(b'\n')
        p.stdin.close()
        attempt('lock', fd, os.F_LOCK, 0)
        print(p.wait(60))
        attempt('unlock', fd, os.F_ULOCK, 0)
    finally:
        p.stdout.close()
        if p.poll() is None:
            p.kill()
            p.wait()
        os.close(fd)
`)
}

// TestPosixFileAudit compares the audit events of the functions for files
// with CPython's.
func TestPosixFileAudit(t *testing.T) {
	checkPosixProgram(t, `
import sys
posix.chdir(D)
# A number that no other argument below has.
f = posix.open('f', posix.O_RDWR | posix.O_CREAT)
fd = posix.dup2(f, 200)
on = False
def hook(event, args):
    if on and not event.startswith(('object.', 'sys.', 'code.', 'compile', 'import', 'exec')):
        args = tuple(norm(a) if not isinstance(a, int) or a != fd else 'FD' for a in args)
        print('  event', event, args)
sys.addaudithook(hook)
def audit(label, name, *args, **kw):
    global on
    f = getattr(posix, name, None)
    if f is None:
        return
    on = True
    try:
        try:
            result = f(*args, **kw)
        finally:
            on = False
    except OSError as e:
        print(label, type(e).__name__, e.errno)
    else:
        print(label, 'done')
        if name in ('memfd_create', 'eventfd', 'timerfd_create'):
            posix.close(result)
audit('lockf', 'lockf', fd, posix.F_TLOCK, 10)
audit('lockf bad', 'lockf', 9999, posix.F_TEST, -3)
audit('statvfs', 'statvfs', '.')
audit('fstatvfs', 'fstatvfs', fd)
audit('pathconf', 'pathconf', '.', 1)
audit('writev', 'writev', fd, [b'a'])
audit('readv', 'readv', fd, [bytearray(1)])
audit('pwrite', 'pwrite', fd, b'a', 0)
audit('chroot', 'chroot', 'nope')
audit('sync', 'sync')
audit('chflags', 'chflags', 'f', 0)
audit('chflags bytes', 'chflags', b'nope', 2**64 - 1)
audit('chflags link', 'chflags', 'f', 0, follow_symlinks=False)
audit('lchflags', 'lchflags', 'f', 0)
audit('posix_fallocate', 'posix_fallocate', fd, 0, 10)
audit('posix_fadvise', 'posix_fadvise', fd, 0, 10, 0)
audit('setxattr', 'setxattr', 'f', 'user.a', bytearray(b'v'), 0)
audit('getxattr', 'getxattr', 'f', b'user.a')
audit('listxattr', 'listxattr')
audit('listxattr path', 'listxattr', fd)
audit('removexattr', 'removexattr', b'f', 'user.a', follow_symlinks=False)
audit('memfd_create', 'memfd_create', 'x')
audit('eventfd', 'eventfd', 1)
audit('timerfd_create', 'timerfd_create', 1)
audit('getrandom', 'getrandom', 1)
audit('copy_file_range', 'copy_file_range', 9999, 9999, 1)
audit('splice', 'splice', 9999, 9999, 1)
audit('fdatasync', 'fdatasync', fd)
posix.close(f)
posix.close(fd)
`, nil)
}
