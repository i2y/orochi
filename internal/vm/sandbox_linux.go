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

// sandbox_open_flags are the flags of os.open that a sandbox allows, those of
// open(2): Sandbox.openWith decides about each.
const sandbox_open_flags = unix.O_ACCMODE | unix.O_APPEND | unix.O_CLOEXEC | unix.O_CREAT | unix.O_DIRECT |
	unix.O_DIRECTORY | unix.O_DSYNC | unix.O_EXCL | unix.O_LARGEFILE | unix.O_NOATIME | unix.O_NOCTTY |
	unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_PATH | unix.O_SYNC | unix.O_TMPFILE | unix.O_TRUNC

// sandbox_pipe_flags are the flags of os.pipe2 that a sandbox allows: pipe(2),
// without O_NOTIFICATION_PIPE, which has the number of O_EXCL.
const sandbox_pipe_flags = unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_DIRECT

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

// sbFcntlCommands are the fcntl commands that a sandbox allows
// (sandboxFcntl), all of them in the manual page.
var sbFcntlCommands = map[int]sbCommand{
	unix.F_DUPFD:            {sbFdAllowed, sbArgNumber},
	unix.F_DUPFD_CLOEXEC:    {sbFdAllowed, sbArgNumber},
	unix.F_GETFD:            {sbFdAllowed, sbArgNumber},
	unix.F_SETFD:            {sbFdAllowed, sbArgNumber},
	unix.F_GETFL:            {sbFdAllowed, sbArgNumber},
	unix.F_SETFL:            {sbFdAllowed, sbArgNumber},
	unix.F_GETLK:            {sbFdAllowed, sbFlock},
	unix.F_SETLK:            {sbFdAllowed, sbFlock},
	unix.F_SETLKW:           {sbFdAllowed, sbFlock},
	unix.F_OFD_GETLK:        {sbFdAllowed, sbFlock},
	unix.F_OFD_SETLK:        {sbFdAllowed, sbFlock},
	unix.F_OFD_SETLKW:       {sbFdAllowed, sbFlock},
	unix.F_GETOWN:           {sbFdAllowed, sbArgNumber},
	unix.F_GETOWN_EX:        {sbFdAllowed, 8}, // struct f_owner_ex
	unix.F_GETSIG:           {sbFdAllowed, sbArgNumber},
	unix.F_GETLEASE:         {sbFdAllowed, sbArgNumber},
	unix.F_GETPIPE_SZ:       {sbFdAllowed, sbArgNumber},
	unix.F_GET_SEALS:        {sbFdAllowed, sbArgNumber},
	unix.F_GET_RW_HINT:      {sbFdAllowed, 8},
	unix.F_GET_FILE_RW_HINT: {sbFdAllowed, 8},
}

// sbFlock is the size of struct flock without the padding at its end, which
// the example of fcntl's documentation leaves out.
const sbFlock = 28

// sbIoctlCommands are the ioctl requests that a sandbox allows
// (sandboxIoctl): the changes are those of the termios module, and FICLONE,
// with which pathlib.Path.copy copies a file.
var sbIoctlCommands = map[uint32]sbCommand{
	0x541b:          {sbFdAllowed, 4},           // FIONREAD (TIOCINQ)
	0x5421:          {sbFdAllowed, 4},           // FIONBIO
	0x5451:          {sbFdAllowed, sbArgNumber}, // FIOCLEX
	0x5450:          {sbFdAllowed, sbArgNumber}, // FIONCLEX
	unix.TIOCGWINSZ: {sbFdAllowed, 8},
	unix.TIOCGPGRP:  {sbFdAllowed, 4},
	unix.TIOCOUTQ:   {sbFdAllowed, 4},
	unix.TIOCGETD:   {sbFdAllowed, 4},
	unix.TIOCMGET:   {sbFdAllowed, 4},
	unix.TCGETS:     {sbFdAllowed, 36}, // struct termios of the kernel
	unix.TCSETS:     {sbFdChange, 36},
	unix.TCSETSW:    {sbFdChange, 36},
	unix.TCSETSF:    {sbFdChange, 36},
	unix.TIOCSWINSZ: {sbFdChange, 8},
	unix.TCSBRK:     {sbFdChange, sbArgNumber},
	unix.TCSBRKP:    {sbFdChange, sbArgNumber},
	unix.TCXONC:     {sbFdChange, sbArgNumber},
	unix.TCFLSH:     {sbFdChange, sbArgNumber},
	unix.FICLONE:    {sbFdChange, sbArgFd},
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
