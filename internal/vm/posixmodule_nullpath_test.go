package vm

import "testing"

// TestPosixNullPath calls the functions that take a path or a descriptor
// with the int -1, which path_converter turns into no descriptor and no
// string: C passes a NULL path to the system call, which answers EFAULT
// (statvfs, pathconf and the xattr functions are not in orochi). The
// functions with a nullable path are called with None.
func TestPosixNullPath(t *testing.T) {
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
