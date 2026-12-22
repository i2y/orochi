// The darwin parts of the files of the sandbox (sandbox_unix.go).

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// sbSearchFlags open a directory that may be searched but not read
// (O_SEARCH: O_EXEC|O_DIRECTORY).
const sbSearchFlags = unix.O_SEARCH | unix.O_NOFOLLOW | unix.O_CLOEXEC

// sbOpenNoFollowFlags are the flags of open that do not follow a link in
// the last component: O_NOFOLLOW, and O_SYMLINK, which opens the link.
const sbOpenNoFollowFlags = unix.O_NOFOLLOW | unix.O_SYMLINK

// sbOpenPathFlag is linux's O_PATH; darwin has none.
const sbOpenPathFlag = 0

// sbOpenLinkFlags are the flags of open that open a symbolic link itself.
const sbOpenLinkFlags = unix.O_SYMLINK

// sbMkdirNoTerminalSlash: darwin's mkdir follows a link named with a
// slash at its end (Go's rootMkdir).
const sbMkdirNoTerminalSlash = false

// sbChmodNoFollow changes the mode of name in dirfd, or of the link that
// name is: fchmodat with AT_SYMLINK_NOFOLLOW.
func sbChmodNoFollow(dirfd int, name string, mode uint32) error {
	return sbRetry(func() error { return unix.Fchmodat(dirfd, name, mode, unix.AT_SYMLINK_NOFOLLOW) })
}

// sbFdPath returns the current path of the file of fd (F_GETPATH).
func sbFdPath(fd int) (string, bool) {
	buf := make([]byte, unix.PathMax)
	r1, _, errno := posix_syscall(fcntl_fcntl_trampoline_addr, uintptr(fd), uintptr(unix.F_GETPATH), uintptr(unsafe.Pointer(&buf[0])))
	if int32(r1) == -1 || errno != 0 {
		return "", false
	}
	return charbuf_str(buf), true
}

// sbFcntlClasses are the fcntl commands that are not changes of a file
// (sandboxFcntl).
var sbFcntlClasses = map[int]int{
	unix.F_DUPFD:              sbFdAllowed,
	unix.F_DUPFD_CLOEXEC:      sbFdAllowed,
	unix.F_GETFD:              sbFdAllowed,
	unix.F_SETFD:              sbFdAllowed,
	unix.F_GETFL:              sbFdAllowed,
	unix.F_SETFL:              sbFdAllowed,
	unix.F_GETLK:              sbFdAllowed,
	unix.F_SETLK:              sbFdAllowed,
	unix.F_SETLKW:             sbFdAllowed,
	92:                        sbFdAllowed, // F_OFD_GETLK
	90:                        sbFdAllowed, // F_OFD_SETLK
	91:                        sbFdAllowed, // F_OFD_SETLKW
	unix.F_GETOWN:             sbFdAllowed,
	unix.F_GETPATH:            sbFdAllowed,
	107:                       sbFdAllowed, // F_GETLEASE
	unix.F_FULLFSYNC:          sbFdAllowed,
	85:                        sbFdAllowed, // F_BARRIERFSYNC
	unix.F_NOCACHE:            sbFdAllowed,
	unix.F_RDAHEAD:            sbFdAllowed,
	74:                        sbFdAllowed, // F_GETNOSIGPIPE
	73:                        sbFdAllowed, // F_SETNOSIGPIPE
	unix.F_GETPROTECTIONCLASS: sbFdAllowed,
	102:                       sbFdAllowed, // F_GETPATH_NOFIRMLINK
	unix.F_SETOWN:             sbFdForbidden,
}

// sbIoctlClasses are the ioctl requests that are not changes of a file
// (sandboxIoctl).
var sbIoctlClasses = map[uint32]int{
	0x4004667f:      sbFdAllowed, // FIONREAD
	0x8004667e:      sbFdAllowed, // FIONBIO
	0x20006601:      sbFdAllowed, // FIOCLEX
	0x20006602:      sbFdAllowed, // FIONCLEX
	unix.TIOCGWINSZ: sbFdAllowed,
	unix.TIOCGPGRP:  sbFdAllowed,
	unix.TIOCOUTQ:   sbFdAllowed,
	unix.TIOCGETA:   sbFdAllowed,
	unix.TIOCMGET:   sbFdAllowed,
	unix.TIOCSTI:    sbFdForbidden,
	unix.TIOCSCTTY:  sbFdForbidden,
	unix.TIOCNOTTY:  sbFdForbidden,
	unix.TIOCSPGRP:  sbFdForbidden,
	unix.TIOCCONS:   sbFdForbidden,
}

// sbUnixPin checks the socket name in dirfd for connect: a link is
// followed in the sandbox (errSymlink). darwin has no descriptor that
// names a socket: the call names the path (-1).
func sbUnixPin(dirfd int, name string) (int, error) {
	var st unix.Stat_t
	if err := sbRetry(func() error { return unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return -1, err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return -1, sbCheckSymlink(dirfd, name, unix.ELOOP)
	}
	return -1, nil
}
