//go:build linux

// The linux shm_open and shm_unlink of _posixshmem, as glibc 2.39 has them
// (rt/shm_open.c, rt/shm_unlink.c and posix/shm-directory.c's
// __shm_get_name): the POSIX shared-memory namespace is the files of
// /dev/shm, and the kernel has no separate system calls for it.

package vm

import (
	"strings"

	"golang.org/x/sys/unix"
)

// posixshmemMaxName is the room for a name in struct shmdir_name, which is
// sizeof (SHMDIR) + 4 + NAME_MAX bytes: the part after SHMDIR is the "sem."
// prefix, NAME_MAX characters and the terminating NUL.
const posixshmemMaxName = 4 + 255 + 1

// posixshmemGetName is __shm_get_name: the file of a shared memory object.
// The leading slashes of the name are dropped; an empty name, or one with
// a slash after them, is EINVAL, and one that does not fit the buffer is
// ENAMETOOLONG (EINVAL up to NAME_MAX). It returns the file name and 0, or
// "" and the errno.
func posixshmemGetName(name string) (string, int) {
	name = strings.TrimLeft(name, "/")
	if name == "" || strings.IndexByte(name, '/') >= 0 {
		return "", int(unix.EINVAL)
	}
	if len(name)+1 > posixshmemMaxName {
		if len(name) > 255 {
			return "", int(unix.ENAMETOOLONG)
		}
		return "", int(unix.EINVAL)
	}
	return "/dev/shm/" + name, 0
}

// posixshmemShmOpen is shm_open: the file is opened with O_NOFOLLOW and
// O_CLOEXEC added to the flags, and EISDIR is reported as EINVAL.
func posixshmemShmOpen(name string, flags int, mode int) (int, int) {
	file, errno := posixshmemGetName(name)
	if errno != 0 {
		return -1, errno
	}
	fd, err := unix.Open(file, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(mode))
	if err != nil {
		errno := int(err.(unix.Errno))
		if errno == int(unix.EISDIR) {
			errno = int(unix.EINVAL)
		}
		return -1, errno
	}
	return fd, 0
}

// posixshmemShmUnlink is shm_unlink: a name that is not valid is ENOENT,
// and EPERM from unlink is EACCES.
func posixshmemShmUnlink(name string) (int, int) {
	file, errno := posixshmemGetName(name)
	if errno != 0 {
		return -1, int(unix.ENOENT)
	}
	if err := unix.Unlink(file); err != nil {
		errno := int(err.(unix.Errno))
		if errno == int(unix.EPERM) {
			errno = int(unix.EACCES)
		}
		return -1, errno
	}
	return 0, 0
}
