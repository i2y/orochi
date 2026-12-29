//go:build darwin || linux

package orochi

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// secretPipe returns the read end of a pipe that has data and nothing more, for
// the process that this one executes next.
func secretPipe(data []byte) (int, error) {
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		return 0, fmt.Errorf("pipe: %w", err)
	}
	defer unix.Close(p[1])
	// Nobody reads it yet: what does not fit would wait for ever.
	if err := unix.SetNonblock(p[1], true); err != nil {
		return 0, fmt.Errorf("pipe: %w", err)
	}
	for len(data) > 0 {
		n, err := unix.Write(p[1], data)
		if err == unix.EINTR {
			continue
		}
		if err == unix.EAGAIN {
			return 0, errors.New("the files that the server reads are too large")
		}
		if err != nil {
			return 0, fmt.Errorf("pipe: %w", err)
		}
		data = data[n:]
	}
	if p[0] > 2 {
		return p[0], nil
	}
	// The number of a standard stream that is closed.
	defer unix.Close(p[0])
	return unix.FcntlInt(uintptr(p[0]), unix.F_DUPFD, 3)
}

// readSecretPipe reads what secretPipe has written, and closes the pipe.
func readSecretPipe(fd int) ([]byte, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || fd < 3 || st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return nil, fmt.Errorf("descriptor %d is not the pipe of the first process", fd)
	}
	f := os.NewFile(uintptr(fd), "pipe")
	defer f.Close()
	return io.ReadAll(f)
}
