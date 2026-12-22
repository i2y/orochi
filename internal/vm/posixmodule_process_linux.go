//go:build linux

// The linux parts of posixmodule_process_unix.go and
// posixmodule_tty_unix.go: the C library functions that
// golang.org/x/sys/unix does not have or gives as the kernel does, written
// from POSIX and their manual pages, and the changes of all the threads of
// the process.

package vm

import (
	"math"
	"os"
	"slices"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// posix_syscall_err is the system call trap, for its error.
//
//go:uintptrescapes
func posix_syscall_err(trap, a1, a2, a3 uintptr) error {
	if _, _, e := unix.Syscall(trap, a1, a2, a3); e != 0 {
		return e
	}
	return nil
}

// posix_all_threads calls set, a system call that changes an attribute of
// the thread of a number, for the process pid: with pid when it is another
// process, and with every thread of this one when pid is 0 or its own
// (posixmodule_process_unix.go). A thread that starts meanwhile has the
// attributes of the one that makes it, so the threads are listed again
// until none is new. Without /proc, only the thread that C changes is
// changed.
func posix_all_threads(pid int, set func(tid int) error) error {
	self := unix.Getpid()
	if pid != 0 && pid != self {
		return set(pid)
	}
	// The main thread first: its error is the call's.
	if err := set(self); err != nil {
		return err
	}
	done := map[string]bool{strconv.Itoa(self): true}
	for again := true; again; {
		again = false
		dir, err := os.Open("/proc/self/task")
		if err != nil {
			return set(pid)
		}
		names, err := dir.Readdirnames(-1)
		dir.Close()
		if err != nil {
			return err
		}
		for _, name := range names {
			tid, err := strconv.Atoi(name)
			if err != nil || done[name] {
				continue
			}
			done[name] = true
			again = true
			if err := set(tid); err != nil && err != unix.ESRCH {
				return err
			}
		}
	}
	return nil
}

// posix_killpg is killpg(3), which is kill of -pgid; and of 0 for the
// calling process's group. orochi: a negative pgid, whose result POSIX leaves
// open, is EINVAL, so that the signal does not go to the process -pgid.
func posix_killpg(pgid int, sig int) error {
	if pgid < 0 {
		return unix.EINVAL
	}
	return unix.Kill(-pgid, syscall.Signal(int32(sig)))
}

// posix_getpriority is getpriority(2): the priority, and errno or 0. The
// system call gives the priorities 19 to -20 as 1 to 40, as the manual page
// says.
func posix_getpriority(which int, who int) (int, int) {
	prio, err := unix.Getpriority(which, who)
	if err != nil {
		return -1, posix_errno(err)
	}
	return 20 - prio, 0
}

// posix_setpriority is the C library's setpriority. orochi: for the
// calling process, it changes all the threads.
func posix_setpriority(which int, who int, priority int) error {
	if which != unix.PRIO_PROCESS {
		return unix.Setpriority(which, who, priority)
	}
	return posix_all_threads(who, func(tid int) error {
		return unix.Setpriority(which, tid, priority)
	})
}

// posix_nice is nice(2): the new priority and errno, which is 0 when a
// priority of -1 is no error. A priority out of the kernel's range becomes
// the nearest one, and to lower it without the privilege is EPERM, where
// setpriority(2) has EACCES.
func posix_nice(increment int) (int, int) {
	prio, errno := posix_getpriority(unix.PRIO_PROCESS, 0)
	if errno != 0 {
		return -1, errno
	}
	// The sum is an int of C, which wraps around, as an experiment shows.
	prio = int(int32(prio + increment))
	err := posix_setpriority(unix.PRIO_PROCESS, 0, max(-20, min(prio, 19)))
	switch err {
	case nil:
		return posix_getpriority(unix.PRIO_PROCESS, 0)
	case unix.EACCES:
		err = unix.EPERM
	}
	return -1, posix_errno(err)
}

// sched_get_priority_max is the C library's: its result and errno.
func sched_get_priority_max(policy int) (int, int) {
	r1, _, e := unix.Syscall(unix.SYS_SCHED_GET_PRIORITY_MAX, uintptr(policy), 0, 0)
	return int(int32(r1)), int(e)
}

// sched_get_priority_min is the C library's: its result and errno.
func sched_get_priority_min(policy int) (int, int) {
	r1, _, e := unix.Syscall(unix.SYS_SCHED_GET_PRIORITY_MIN, uintptr(policy), 0, 0)
	return int(int32(r1)), int(e)
}

// posix_seteuid is seteuid(2): the effective user id alone is changed. An id
// that is not valid, which -1 is not, is EINVAL; setresuid would keep the id
// for it.
func posix_seteuid(euid uint32) error {
	if euid == math.MaxUint32 {
		return unix.EINVAL
	}
	return syscall.Setresuid(-1, int(euid), -1)
}

// posix_setegid is setegid(2), as posix_seteuid.
func posix_setegid(egid uint32) error {
	if egid == math.MaxUint32 {
		return unix.EINVAL
	}
	return syscall.Setresgid(-1, int(egid), -1)
}

// posix_getgrouplist is getgrouplist(3) for os.getgrouplist, whose loop it
// does not need: basegid and the groups of the group database
// (grpmodule_linux.go) that name user as a member, each once.
func posix_getgrouplist(user string, basegid uint32, ngroups int) ([]uint32, bool) {
	groups := []uint32{basegid}
	for _, entry := range posix_getgrent_all() {
		if slices.Contains(entry.grMem, user) && !slices.Contains(groups, entry.grGid) {
			groups = append(groups, entry.grGid)
		}
	}
	return groups, true
}

// posix_initgroups is initgroups(3): the process gets the groups of
// getgrouplist, or the first {NGROUPS_MAX} of them, which setgroups(2)
// takes at most.
func posix_initgroups(user string, basegid uint32) error {
	groups, _ := posix_getgrouplist(user, basegid, 0)
	return posixSetgroups(groups[:min(len(groups), posixsubprocess_MAX_GROUPS)])
}

// posix_openpt is posix_openpt(3): it opens /dev/ptmx (pts(4)).
func posix_openpt(oflag int) (int, error) {
	fd, err := unix.Open("/dev/ptmx", oflag, 0)
	if err != nil {
		return -1, err
	}
	return fd, nil
}

// pty_error is the error of an ioctl of ioctl_tty(2) on a descriptor that
// should be a pseudo-terminal master: grantpt(3) and unlockpt(3) have EINVAL
// for another file, for which the kernel's is ENOTTY.
func pty_error(err error) error {
	if err == unix.ENOTTY {
		return unix.EINVAL
	}
	return err
}

// grantpt is grantpt(3). The kernel's devpts file system gives the slave to
// the user who opens the master, so there is only to check that fd is one:
// TIOCGPTN gives the number of its slave.
func grantpt(fd int) error {
	_, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	return pty_error(err)
}

// unlockpt is unlockpt(3): TIOCSPTLCK with 0 unlocks the slave.
func unlockpt(fd int) error {
	return pty_error(unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0))
}

// ptsname_r is ptsname_r(3): the name of the slave of the pseudo-terminal
// fd, /dev/pts/ and its number (pts(4)), or an error number.
func ptsname_r(fd int) (string, int) {
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return "", posix_errno(err)
	}
	return "/dev/pts/" + strconv.Itoa(n), 0
}

// login_tty is login_tty(3): it makes a new session, makes the terminal fd
// its controlling terminal and its standard input, output and error, and
// closes fd. Only the ioctl decides about its success, as the manual page
// says: a process that leads a session already stays in it.
func login_tty(fd int) error {
	unix.Setsid()
	if err := unix.IoctlSetInt(fd, unix.TIOCSCTTY, 0); err != nil {
		return err
	}
	for std := 0; std < 3; std++ {
		if std != fd {
			if err := unix.Dup3(fd, std, 0); err != nil {
				return err
			}
		}
	}
	if fd >= 3 {
		return unix.Close(fd)
	}
	return nil
}

// tcgetpgrp is tcgetpgrp(3), the ioctl TIOCGPGRP.
func tcgetpgrp(fd int) (int, error) {
	return unix.IoctlGetInt(fd, unix.TIOCGPGRP)
}

// tcsetpgrp is tcsetpgrp(3), the ioctl TIOCSPGRP.
func tcsetpgrp(fd int, pgrp int) error {
	return unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, pgrp)
}
