// The darwin parts of posixmodule_vectorio_unix.go: preadv and pwritev,
// which take no flags.

package vm

import "golang.org/x/sys/unix"

// darwin has no preadv2 and no pwritev2 (pyconfig.h).
const (
	HAVE_PREADV2  = false
	HAVE_PWRITEV2 = false
)

// RWF_NOWAIT is a flag of preadv2 and pwritev2.
const RWF_NOWAIT = 0

// sandbox_rwf_flags are linux's flags of preadv2 and pwritev2.
const sandbox_rwf_flags = 0

// preadv2 is preadv: flags is 0.
func preadv2(fd int, iov [][]byte, offset int64, flags int) (int, error) {
	return unix.Preadv(fd, iov, offset)
}

// pwritev2 is pwritev: flags is 0.
func pwritev2(fd int, iov [][]byte, offset int64, flags int) (int, error) {
	return unix.Pwritev(fd, iov, offset)
}
