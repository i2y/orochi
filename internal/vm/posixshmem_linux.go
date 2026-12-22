//go:build linux

// The shm_open and shm_unlink of _posixshmem on linux: shm_overview(7) says
// that the shared memory objects are the files of the tmpfs mounted on
// /dev/shm, and shm_open(3) which names and errors there are.

package vm

import (
	"strings"

	"golang.org/x/sys/unix"
)

// posixshmemPath returns the path of the shared memory object name, or false
// for a name that no object can have. shm_open(3) asks for a slash and up to
// 255 other characters; the C library takes a name without the slash, or with
// several, too.
func posixshmemPath(name string) (string, bool) {
	name = strings.TrimLeft(name, "/")
	if name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return "/dev/shm/" + name, true
}

// posixshmemShmOpen behaves as shm_open: the file descriptor, closed on exec,
// or -1 and the errno.
func posixshmemShmOpen(name string, flags, mode int) (int, int) {
	path, ok := posixshmemPath(name)
	if !ok {
		return -1, int(unix.EINVAL)
	}
	// An object is a file of /dev/shm itself, so a symbolic link is refused.
	fd, err := unix.Open(path, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(mode))
	if err != nil {
		errno := err.(unix.Errno)
		if errno == unix.EISDIR {
			errno = unix.EINVAL // the name of a directory is not that of an object
		}
		return -1, int(errno)
	}
	return fd, 0
}

// posixshmemShmUnlink behaves as shm_unlink: 0, or -1 and the errno.
func posixshmemShmUnlink(name string) (int, int) {
	path, ok := posixshmemPath(name)
	if !ok {
		return -1, int(unix.ENOENT)
	}
	if err := unix.Unlink(path); err != nil {
		return -1, int(err.(unix.Errno))
	}
	return 0, 0
}
