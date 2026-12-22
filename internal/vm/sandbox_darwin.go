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

// sandbox_open_flags are the flags of os.open that a sandbox allows, those of
// open(2): Sandbox.openWith decides about each.
const sandbox_open_flags = unix.O_ACCMODE | unix.O_APPEND | unix.O_CLOEXEC | unix.O_CREAT | unix.O_DIRECTORY |
	unix.O_DSYNC | unix.O_EVTONLY | unix.O_EXCL | unix.O_EXEC | unix.O_EXLOCK | unix.O_NOCTTY | unix.O_NOFOLLOW |
	unix.O_NOFOLLOW_ANY | unix.O_NONBLOCK | unix.O_SEARCH | unix.O_SHLOCK | unix.O_SYMLINK | unix.O_SYNC | unix.O_TRUNC

// sandbox_pipe_flags are the flags of os.pipe2, which darwin does not have.
const sandbox_pipe_flags = 0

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

// sbFcntlCommands are the fcntl commands that a sandbox allows
// (sandboxFcntl), all of them in the manual page.
var sbFcntlCommands = map[int]sbCommand{
	unix.F_DUPFD:         {sbFdAllowed, sbArgNumber},
	unix.F_DUPFD_CLOEXEC: {sbFdAllowed, sbArgNumber},
	unix.F_GETFD:         {sbFdAllowed, sbArgNumber},
	unix.F_SETFD:         {sbFdAllowed, sbArgNumber},
	unix.F_GETFL:         {sbFdAllowed, sbArgNumber},
	unix.F_SETFL:         {sbFdAllowed, sbArgNumber},
	unix.F_GETLK:         {sbFdAllowed, 24}, // struct flock
	unix.F_SETLK:         {sbFdAllowed, 24},
	unix.F_SETLKW:        {sbFdAllowed, 24},
	92:                   {sbFdAllowed, 24}, // F_OFD_GETLK
	90:                   {sbFdAllowed, 24}, // F_OFD_SETLK
	91:                   {sbFdAllowed, 24}, // F_OFD_SETLKW
	unix.F_GETOWN:        {sbFdAllowed, sbArgNumber},
	unix.F_GETPATH:       {sbFdAllowed, 1024}, // MAXPATHLEN
	102:                  {sbFdAllowed, 1024}, // F_GETPATH_NOFIRMLINK
	unix.F_FULLFSYNC:     {sbFdAllowed, sbArgNumber},
	85:                   {sbFdAllowed, sbArgNumber}, // F_BARRIERFSYNC
	unix.F_NOCACHE:       {sbFdAllowed, sbArgNumber},
	unix.F_RDAHEAD:       {sbFdAllowed, sbArgNumber},
	unix.F_RDADVISE:      {sbFdAllowed, 16},          // struct radvisory
	74:                   {sbFdAllowed, sbArgNumber}, // F_GETNOSIGPIPE
	73:                   {sbFdAllowed, sbArgNumber}, // F_SETNOSIGPIPE
	unix.F_PREALLOCATE:   {sbFdChange, 32},           // fstore_t
}

// sbIoctlCommands are the ioctl requests that a sandbox allows
// (sandboxIoctl): the changes are those of the termios module.
var sbIoctlCommands = map[uint32]sbCommand{
	0x4004667f:      {sbFdAllowed, 4},           // FIONREAD
	0x8004667e:      {sbFdAllowed, 4},           // FIONBIO
	0x20006601:      {sbFdAllowed, sbArgNumber}, // FIOCLEX
	0x20006602:      {sbFdAllowed, sbArgNumber}, // FIONCLEX
	unix.TIOCGWINSZ: {sbFdAllowed, 8},
	unix.TIOCGPGRP:  {sbFdAllowed, 4},
	unix.TIOCOUTQ:   {sbFdAllowed, 4},
	unix.TIOCGETD:   {sbFdAllowed, 4},
	unix.TIOCMGET:   {sbFdAllowed, 4},
	unix.TIOCGETA:   {sbFdAllowed, 72}, // struct termios
	unix.TIOCSETA:   {sbFdChange, 72},
	unix.TIOCSETAW:  {sbFdChange, 72},
	unix.TIOCSETAF:  {sbFdChange, 72},
	unix.TIOCSWINSZ: {sbFdChange, 8},
	unix.TIOCFLUSH:  {sbFdChange, 4},
	unix.TIOCDRAIN:  {sbFdChange, sbArgNumber},
	unix.TIOCSTOP:   {sbFdChange, sbArgNumber},
	unix.TIOCSTART:  {sbFdChange, sbArgNumber},
	unix.TIOCSBRK:   {sbFdChange, sbArgNumber},
	unix.TIOCCBRK:   {sbFdChange, sbArgNumber},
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
