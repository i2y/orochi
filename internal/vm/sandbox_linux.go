// The linux parts of the files of the sandbox (sandbox_unix.go).

package vm

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// sbSearchFlags open a directory that may be searched but not read
// (O_PATH, which *at functions accept as their directory).
const sbSearchFlags = unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// sbOpenNoFollowFlags are the flags of open that do not follow a link in
// the last component.
const sbOpenNoFollowFlags = unix.O_NOFOLLOW

// sbOpenPathFlag is O_PATH: with O_NOFOLLOW it opens a link itself.
const sbOpenPathFlag = unix.O_PATH

// sbOpenLinkFlags are the flags of open that open a symbolic link itself.
const sbOpenLinkFlags = unix.O_PATH | unix.O_NOFOLLOW

// sbMkdirNoTerminalSlash: linux's mkdir does not follow a link named with
// a slash at its end (Go's rootMkdir).
const sbMkdirNoTerminalSlash = true

// sbChmodNoFollow changes the mode of name in dirfd, and fails with
// EOPNOTSUPP when name is a link, whose mode linux cannot change: fchmodat2
// with AT_SYMLINK_NOFOLLOW, or chmod_nofollow, which does not follow a link
// either, where unix.Fchmodat finds no fchmodat2 (EOPNOTSUPP too) or a seccomp
// filter may have refused a system call that it does not know (EPERM).
func sbChmodNoFollow(dirfd int, name string, mode uint32) error {
	return sbRetry(func() error {
		err := unix.Fchmodat(dirfd, name, mode, unix.AT_SYMLINK_NOFOLLOW)
		if err == unix.EOPNOTSUPP || err == unix.EPERM {
			err = chmod_nofollow(dirfd, name, mode)
		}
		return err
	})
}

// sbFdPath returns the current path of the file of fd (/proc/self/fd).
func sbFdPath(fd int) (string, bool) {
	target, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil || strings.HasSuffix(target, " (deleted)") {
		return "", false
	}
	return target, true
}

// sbFcntlClasses are the fcntl commands that are not changes of a file
// (sandboxFcntl).
var sbFcntlClasses = map[int]int{
	unix.F_DUPFD:            sbFdAllowed,
	unix.F_DUPFD_CLOEXEC:    sbFdAllowed,
	unix.F_GETFD:            sbFdAllowed,
	unix.F_SETFD:            sbFdAllowed,
	unix.F_GETFL:            sbFdAllowed,
	unix.F_SETFL:            sbFdAllowed,
	unix.F_GETLK:            sbFdAllowed,
	unix.F_SETLK:            sbFdAllowed,
	unix.F_SETLKW:           sbFdAllowed,
	unix.F_OFD_GETLK:        sbFdAllowed,
	unix.F_OFD_SETLK:        sbFdAllowed,
	unix.F_OFD_SETLKW:       sbFdAllowed,
	unix.F_GETOWN:           sbFdAllowed,
	unix.F_GETOWN_EX:        sbFdAllowed,
	unix.F_GETSIG:           sbFdAllowed,
	unix.F_GETLEASE:         sbFdAllowed,
	unix.F_GETPIPE_SZ:       sbFdAllowed,
	unix.F_GET_SEALS:        sbFdAllowed,
	unix.F_GET_RW_HINT:      sbFdAllowed,
	unix.F_GET_FILE_RW_HINT: sbFdAllowed,
	unix.F_SETOWN:           sbFdForbidden,
	unix.F_SETOWN_EX:        sbFdForbidden,
	unix.F_SETSIG:           sbFdForbidden,
	unix.F_NOTIFY:           sbFdForbidden,
}

// sbIoctlClasses are the ioctl requests that are not changes of a file
// (sandboxIoctl).
var sbIoctlClasses = map[uint32]int{
	0x541b:          sbFdAllowed, // FIONREAD (TIOCINQ)
	0x5421:          sbFdAllowed, // FIONBIO
	0x5451:          sbFdAllowed, // FIOCLEX
	0x5450:          sbFdAllowed, // FIONCLEX
	unix.TIOCGWINSZ: sbFdAllowed,
	unix.TIOCGPGRP:  sbFdAllowed,
	unix.TIOCOUTQ:   sbFdAllowed,
	unix.TCGETS:     sbFdAllowed,
	unix.TIOCMGET:   sbFdAllowed,
	unix.TIOCSTI:    sbFdForbidden,
	unix.TIOCLINUX:  sbFdForbidden,
	unix.TIOCSCTTY:  sbFdForbidden,
	unix.TIOCNOTTY:  sbFdForbidden,
	unix.TIOCSPGRP:  sbFdForbidden,
	unix.TIOCCONS:   sbFdForbidden,
}

// sbUnixPin opens the socket name in dirfd for connect with O_PATH, so
// that the call names the socket the walk found through /proc/self/fd
// (as systemd's connect_unix_path does): a link is followed in the
// sandbox (errSymlink); without /proc the call is refused.
func sbUnixPin(dirfd int, name string) (int, error) {
	fd, err := sbOpenat(dirfd, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		unix.Close(fd)
		return -1, sbCheckSymlink(dirfd, name, unix.ELOOP)
	}
	if unix.Access(sandbox_proc_fd_path(fd), unix.F_OK) != nil {
		unix.Close(fd)
		return -1, errSandboxDenied
	}
	return fd, nil
}
