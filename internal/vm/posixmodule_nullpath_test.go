//go:build darwin || linux

package vm

import "testing"

// TestPosixNullPath calls the functions that take a path or a descriptor
// with the int -1, which path_converter turns into no descriptor and no
// string: C passes a NULL path to the system call, which answers EFAULT
// (statvfs, pathconf and the xattr functions are not in orochi). The C
// library function utimensat of some Linux systems answers EINVAL itself,
// that of others leaves it to the system: the test takes both. The functions
// with a nullable path are called with None.
func TestPosixNullPath(t *testing.T) {
	checkPosixProgram(t, `
posix.chdir(D)
posix.close(posix.open('f', posix.O_WRONLY | posix.O_CREAT, 0o644))
posix.mkdir('d')
def utime(*args, **kw):
    try:
        posix.utime(*args, **kw)
    except OSError as e:
        if e.errno == 22:
            raise OSError(14, posix.strerror(14), e.filename) from None
        raise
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
show('utime', utime, -1)
show('utime None', utime, -1, None)
show('utime times', utime, -1, (1, 2))
show('utime ns', utime, -1, ns=(1, 2))
show('utime nofollow', utime, -1, None, follow_symlinks=False)
show('utime dir_fd', utime, -1, None, dir_fd=3)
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

// TestPosixMkfifoMknod calls mkfifo, mknod, major, minor and makedev as an
// ordinary user can: FIFOs, regular files where the system allows them,
// and the errors (no device node is made).
func TestPosixMkfifoMknod(t *testing.T) {
	checkPosixProgram(t, `
import stat
posix.chdir(D)
posix.mkdir('d')
dfd = posix.open('d', posix.O_RDONLY)
def kind(p, **kw):
    st = posix.stat(p, **kw)
    return oct(st.st_mode), stat.S_ISFIFO(st.st_mode)
show('have mkfifoat', lambda: 'HAVE_MKFIFOAT' in posix._have_functions)
show('have mknodat', lambda: 'HAVE_MKNODAT' in posix._have_functions)
show('mkfifo', posix.mkfifo, 'ff')
show('mkfifo kind', lambda: kind('ff'))
show('mkfifo again', posix.mkfifo, 'ff')
show('mkfifo mode', lambda: (posix.mkfifo('f2', 0o600), kind('f2')))
show('mkfifo mode keyword', lambda: (posix.mkfifo('f3', mode=0o640), kind('f3')))
show('mkfifo path keyword', lambda: (posix.mkfifo(path='f4'), kind('f4')))
show('mkfifo bytes', lambda: (posix.mkfifo(b'f5'), kind('f5')))
show('mkfifo dir_fd', lambda: (posix.mkfifo('g1', dir_fd=dfd), kind('d/g1')))
show('mkfifo dir_fd mode', lambda: (posix.mkfifo('g2', 0o600, dir_fd=dfd), kind('g2', dir_fd=dfd)))
show('mkfifo dir_fd exists', posix.mkfifo, 'g1', dir_fd=dfd)
show('mkfifo bad dir_fd', posix.mkfifo, 'g3', dir_fd=9999)
show('mkfifo dir_fd type', posix.mkfifo, 'g3', dir_fd='x')
show('mkfifo missing dir', posix.mkfifo, 'nodir/x')
show('mkfifo empty', posix.mkfifo, '')
show('mkfifo int', posix.mkfifo, -1)
show('mkfifo float', posix.mkfifo, 1.5)
show('mkfifo None', posix.mkfifo, None)
show('mkfifo nul', posix.mkfifo, 'a\0b')
show('mkfifo no args', posix.mkfifo)
show('mkfifo three', posix.mkfifo, 'h', 0o600, 1)
show('mkfifo bad keyword', posix.mkfifo, 'h', foo=1)
show('mkfifo mode type', posix.mkfifo, 'h', 'x')
show('mkfifo mode big', posix.mkfifo, 'h', 2**40)
show('mkfifo doc', lambda: posix.mkfifo.__doc__)
show('mkfifo sig', lambda: posix.mkfifo.__text_signature__)
show('mknod fifo', lambda: (posix.mknod('n2', 0o10600), kind('n2')))
show('mknod fifo keyword', lambda: (posix.mknod(path='n3', mode=0o10600, device=0), kind('n3')))
show('mknod fifo device', lambda: (posix.mknod('n4', 0o10600, 12345), kind('n4')))
show('mknod fifo dir_fd', lambda: (posix.mknod('n5', 0o10600, dir_fd=dfd), kind('d/n5')))
show('mknod fifo exists', posix.mknod, 'n2', 0o10600)
show('mknod regular', lambda: (posix.mknod('n1'), oct(posix.stat('n1').st_mode)))
show('mknod regular again', posix.mknod, 'n1')
show('mknod bad dir_fd', posix.mknod, 'n6', 0o10600, dir_fd=9999)
show('mknod missing dir', posix.mknod, 'nodir/x', 0o10600)
show('mknod int', posix.mknod, -1)
show('mknod None', posix.mknod, None)
show('mknod bytes', lambda: (posix.mknod(b'n7', 0o10600), kind('n7')))
show('mknod no args', posix.mknod)
show('mknod five', posix.mknod, 'n8', 0o10600, 0, 1, 2)
show('mknod bad keyword', posix.mknod, 'n8', foo=1)
show('mknod device str', posix.mknod, 'n8', 0o10600, 'x')
show('mknod device float', posix.mknod, 'n8', 0o10600, 1.5)
show('mknod device big', posix.mknod, 'n8', 0o10600, 2**70)
show('mknod device huge neg', posix.mknod, 'n8', 0o10600, -2**70)
show('mknod device neg', posix.mknod, 'n8', 0o10600, -2)
show('mknod device -1', lambda: (posix.mknod('n9', 0o10600, -1), kind('n9')))
show('mknod device 2**32', posix.mknod, 'n10', 0o10600, 2**32)
show('mknod device 2**64', posix.mknod, 'n10', 0o10600, 2**64)
show('mknod device 2**64-1', lambda: (posix.mknod('n11', 0o10600, 2**64 - 1), kind('n11')))
class Ix:
    def __index__(self):
        return 7
show('mknod device index', lambda: (posix.mknod('n12', 0o10600, Ix()), kind('n12')))
show('mknod mode type', posix.mknod, 'n8', 'x')
show('mknod doc', lambda: posix.mknod.__doc__)
show('mknod sig', lambda: posix.mknod.__text_signature__)
show('listing', lambda: sorted(posix.listdir('.')))
show('listing d', lambda: sorted(posix.listdir('d')))
show('makedev', lambda: posix.makedev(1, 3))
show('makedev 0', lambda: posix.makedev(0, 0))
show('makedev 255', lambda: posix.makedev(255, 255))
show('makedev 256', lambda: posix.makedev(256, 0))
show('makedev 4095', lambda: posix.makedev(4095, 1048575))
show('makedev round', lambda: [(posix.major(posix.makedev(a, b)), posix.minor(posix.makedev(a, b))) for a in (0, 1, 7, 100, 255) for b in (0, 1, 3, 255, 1000, 65535, 0xffffff)])
show('makedev -1', posix.makedev, -1, 1)
show('makedev 1 -1', posix.makedev, 1, -1)
show('makedev -2', posix.makedev, -2, 1)
show('makedev big', posix.makedev, 2**40, 1)
show('makedev 2**32', posix.makedev, 2**32, 1)
show('makedev 2**31', posix.makedev, 2**31, 1)
show('makedev huge', posix.makedev, 2**70, 1)
show('makedev str', posix.makedev, 'a', 1)
show('makedev float', posix.makedev, 1.0, 1)
show('makedev one arg', posix.makedev, 1)
show('makedev three', posix.makedev, 1, 2, 3)
show('makedev keyword', lambda: posix.makedev(major=1, minor=2))
show('makedev index', lambda: posix.makedev(Ix(), Ix()))
show('major', lambda: [posix.major(d) for d in (0, 1, 256, 0x1000003, 2**31 - 1, 2**32 - 1, 2**64 - 1, -1)])
show('minor', lambda: [posix.minor(d) for d in (0, 1, 256, 0x1000003, 2**31 - 1, 2**32 - 1, 2**64 - 1, -1)])
show('major 2**32', posix.major, 2**32)
show('major 2**63', posix.major, 2**63)
show('major 2**64', posix.major, 2**64)
show('major -2', posix.major, -2)
show('major huge neg', posix.major, -2**70)
show('major str', posix.major, 'a')
show('major None', posix.major, None)
show('major float', posix.major, 1.5)
show('major no args', posix.major)
show('major two', posix.major, 1, 2)
show('major index', posix.major, Ix())
show('minor 2**32', posix.minor, 2**32)
show('minor -2', posix.minor, -2)
show('minor str', posix.minor, 'a')
show('minor no args', posix.minor)
show('doc major', lambda: posix.major.__doc__)
show('doc minor', lambda: posix.minor.__doc__)
show('doc makedev', lambda: posix.makedev.__doc__)
show('sig makedev', lambda: posix.makedev.__text_signature__)
show('type', lambda: type(posix.major(0)).__name__)
posix.close(dfd)
`, nil)
}
