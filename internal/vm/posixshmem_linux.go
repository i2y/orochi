//go:build linux

// The linux shm_open and shm_unlink of _posixshmem. glibc implements the
// POSIX shared-memory namespace as files under /dev/shm; the kernel has no
// separate system calls for it.

package vm

import (
	"strings"

	"golang.org/x/sys/unix"
)

func posixshmemShmOpen(name string, flags int, mode int) (int, int) {
	if !strings.HasPrefix(name, "/") {
		return -1, int(unix.EINVAL)
	}
	fd, err := unix.Open("/dev/shm"+name, flags, uint32(mode))
	if err != nil {
		return -1, int(err.(unix.Errno))
	}
	return fd, 0
}

func posixshmemShmUnlink(name string) (int, int) {
	if !strings.HasPrefix(name, "/") {
		return -1, int(unix.EINVAL)
	}
	if err := unix.Unlink("/dev/shm" + name); err != nil {
		return -1, int(err.(unix.Errno))
	}
	return 0, 0
}
