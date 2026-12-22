// The linux parts of posixmodule_vectorio_unix.go: preadv2 and pwritev2.

package vm

import "golang.org/x/sys/unix"

// linux has preadv2 and pwritev2 (pyconfig.h).
const (
	HAVE_PREADV2  = true
	HAVE_PWRITEV2 = true
)

// RWF_NOWAIT is the flag of a call that does not wait (<linux/fs.h>).
const RWF_NOWAIT = unix.RWF_NOWAIT

// sandbox_rwf_flags are the flags of preadv2 and pwritev2 that a sandbox
// allows: those that the module has names for.
const sandbox_rwf_flags = unix.RWF_DSYNC | unix.RWF_HIPRI | unix.RWF_SYNC | unix.RWF_NOWAIT | unix.RWF_APPEND

// preadv2 is preadv2(2), the system call. orochi: without flags it is
// preadv, which each kernel has, but for an offset of -1, the position of
// the file for preadv2 only (readv(2)).
func preadv2(fd int, iov [][]byte, offset int64, flags int) (int, error) {
	if flags == 0 && offset != -1 {
		return unix.Preadv(fd, iov, offset)
	}
	return unix.Preadv2(fd, iov, offset, flags)
}

// pwritev2 is pwritev2(2), as preadv2 is preadv2(2).
func pwritev2(fd int, iov [][]byte, offset int64, flags int) (int, error) {
	if flags == 0 && offset != -1 {
		return unix.Pwritev(fd, iov, offset)
	}
	return unix.Pwritev2(fd, iov, offset, flags)
}
