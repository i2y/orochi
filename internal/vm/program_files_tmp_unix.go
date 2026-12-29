//go:build darwin || linux

package vm

import (
	"errors"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// unlinkedFile returns a descriptor for reading of a new file in the directory
// dir, "" for that for temporary files, which holds data and has no name
// anymore.
func unlinkedFile(dir string, data []byte, modTime time.Time) (int, error) {
	f, err := os.CreateTemp(dir, programTempName)
	if err != nil {
		return -1, errnoOf(err)
	}
	defer f.Close()
	name := f.Name()
	removed := false
	defer func() {
		if !removed {
			os.Remove(name)
		}
	}()
	if err := writeAll(int(f.Fd()), data); err != nil {
		return -1, err
	}
	fd := -1
	for {
		fd, err = unix.Open(name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return -1, err
	}
	// The name is the file's only if nobody can rename in the directory.
	var a, b unix.Stat_t
	if unix.Fstat(int(f.Fd()), &a) != nil || unix.Fstat(fd, &b) != nil || a.Dev != b.Dev || a.Ino != b.Ino {
		unix.Close(fd)
		return -1, unix.EIO
	}
	os.Remove(name)
	removed = true
	f.Chmod(0o644)
	tv := unix.NsecToTimeval(modTime.UnixNano())
	unix.Futimes(int(f.Fd()), []unix.Timeval{tv, tv})
	return fd, nil
}

// fdInherits reports whether the descriptor fd is open and stays so in a program
// that this process executes.
func fdInherits(fd int) bool {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	return err == nil && flags&unix.FD_CLOEXEC == 0
}

// errnoOf returns the error number in err, or EIO.
func errnoOf(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return unix.EIO
}
