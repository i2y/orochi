package vm

import (
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// programWatchFlag is empty: inotify watches paths.
const programWatchFlag = 0

func setBirthtimespec(st *unix.Stat_t, t unix.Timespec) {}

// anonymousFile returns a descriptor for reading of a new file without a
// name, which holds data: one in memory, or, where the system refuses that
// (an old kernel, a seccomp filter), an unlinked temporary file. dir is
// unlinkedFile's.
func anonymousFile(dir string, data []byte, modTime time.Time) (int, error) {
	fd, err := memoryFile(data, modTime)
	if err == unix.EMFILE || err == unix.ENFILE || err == nil {
		return fd, err
	}
	return unlinkedFile(dir, data, modTime)
}

func memoryFile(data []byte, modTime time.Time) (int, error) {
	const flags = unix.MFD_CLOEXEC | unix.MFD_ALLOW_SEALING
	fd, err := unix.MemfdCreate("orochi", flags|unix.MFD_NOEXEC_SEAL)
	if err == unix.EINVAL { // before Linux 6.3
		fd, err = unix.MemfdCreate("orochi", flags)
	}
	if err != nil {
		return -1, err
	}
	if err := writeAll(fd, data); err != nil {
		unix.Close(fd)
		return -1, err
	}
	unix.Fchmod(fd, 0o644)
	tv := unix.NsecToTimeval(modTime.UnixNano())
	unix.Futimes(fd, []unix.Timeval{tv, tv})
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_GROW|unix.F_SEAL_SHRINK|unix.F_SEAL_SEAL); err != nil {
		unix.Close(fd)
		return -1, err
	}
	// A descriptor that only reads, with its own position. Without /proc,
	// the seals keep the data.
	if ro, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
		unix.Close(fd)
		return ro, nil
	}
	if _, err := unix.Seek(fd, 0, unix.SEEK_SET); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}
