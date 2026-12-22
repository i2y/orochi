//go:build linux

package vm

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestPosixLinuxProcesses compares the functions of
// posixmodule_sched_linux.go.
func TestPosixLinuxProcesses(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
for name in ('sched_getscheduler sched_setscheduler sched_getparam sched_setparam '
             'sched_rr_get_interval sched_setaffinity sched_getaffinity setresuid '
             'setresgid getresuid getresgid pidfd_open setns unshare').split():
    f = getattr(os, name)
    print(name, f.__text_signature__, repr(f.__doc__))
    show(name, f, 'a', 'b', 'c', 'd', 'e')
    if f.__text_signature__ != '($module, /)':
        show(name, f)
        show(name, f, 'x')
        show(name, f, 1.5, 2.5)
`)
	checkSignalProgram(t, "program", posixProcessPrelude+`
import copy, pickle
T = os.sched_param
print(T.__name__, T.__module__, repr(T.__doc__), T.n_fields, T.n_sequence_fields, T.__match_args__)
p = T(sched_priority=5)
print(p, p.sched_priority, tuple(p), copy.copy(p) == p, pickle.loads(pickle.dumps(p)), p.__reduce__())
show('new', T)
show('new', T, 1, 2)
show('new', T, 'x')
show('getscheduler', os.sched_getscheduler, 0)
show('getparam', os.sched_getparam, 0)
for f in os.sched_getscheduler, os.sched_getparam, os.sched_rr_get_interval, os.sched_getaffinity:
    show(f.__name__, f, -1)
    show(f.__name__, f, 99999999)
print(type(os.sched_rr_get_interval(0)))
show('setscheduler', os.sched_setscheduler, 0, os.SCHED_OTHER, T(0))
show('setscheduler', os.sched_setscheduler, 0, os.SCHED_OTHER, T(5))
show('setscheduler', os.sched_setscheduler, 0, os.SCHED_OTHER, (0,))
show('setscheduler', os.sched_setscheduler, 0, os.SCHED_OTHER, T('x'))
show('setscheduler', os.sched_setscheduler, 0, os.SCHED_OTHER, T(2**31))
show('setscheduler', os.sched_setscheduler, 0, os.SCHED_OTHER, T(2**70))
show('setscheduler', os.sched_setscheduler, 0, 99, T(0))
show('setparam', os.sched_setparam, 0, T(0))
show('setparam', os.sched_setparam, 0, T(-1))
show('setparam', os.sched_setparam, 0, 0)
show('batch', os.sched_setscheduler, 0, os.SCHED_BATCH, T(0))
show('batch', os.sched_getscheduler, 0)
import threading
def thread():
    show('thread', os.sched_getscheduler, 0)
t = threading.Thread(target=thread); t.start(); t.join()
`)
	checkSignalProgram(t, "program", posixProcessPrelude+`
import threading
cpus = os.sched_getaffinity(0)
print(type(cpus), cpus == os.sched_getaffinity(os.getpid()), os.process_cpu_count() == len(cpus))
one = {min(cpus)}
def thread():
    print(os.sched_getaffinity(0) == one, os.process_cpu_count())
show('setaffinity', os.sched_setaffinity, 0, one)
print(os.sched_getaffinity(0) == one)
t = threading.Thread(target=thread); t.start(); t.join()
pid = start('exec sleep 60')
print(os.sched_getaffinity(pid) == one)
os.kill(pid, signal.SIGKILL)
print(status(pid))
show('setaffinity', os.sched_setaffinity, 0, iter(cpus))
print(os.sched_getaffinity(0) == cpus)
for mask in [], [-10], [2**40], [2**70], map(int, '0A'), None, ['1'], [1.0]:
    show('setaffinity', os.sched_setaffinity, 0, mask)
show('setaffinity', os.sched_setaffinity, 99999999, cpus)
`)
	checkSignalProgram(t, "program", posixProcessPrelude+`
print(os.getresuid() == (os.getuid(), os.geteuid(), os.getresuid()[2]))
print(os.getresgid() == (os.getgid(), os.getegid(), os.getresgid()[2]))
show('setresuid', os.setresuid, *os.getresuid())
show('setresgid', os.setresgid, *os.getresgid())
show('setresuid', os.setresuid, -1, -1, -1)
show('setresuid', os.setresuid, -2, -1, -1)
show('setresgid', os.setresgid, -1, -1, 2**32)
if os.getuid() != 0:
    show('setresuid', os.setresuid, 0, 0, 0)
    show('setresgid', os.setresgid, 0, 0, 0)
show('seteuid', os.seteuid, -1)
show('setegid', os.setegid, -1)
pid = start('exit 7')
fd = os.pidfd_open(pid)
print(os.get_inheritable(fd))
r = os.waitid(os.P_PIDFD, fd, os.WEXITED)
print(r.si_pid == pid, r.si_status)
show('pidfd_open', os.pidfd_open, pid=99999999)
show('pidfd_open', os.pidfd_open, os.getpid(), flags=1)
show('pidfd_open', os.pidfd_open, os.getpid(), -1)
show('unshare', os.unshare, 0)
show('unshare', os.unshare, os.CLONE_FS | os.CLONE_FILES)
show('setns', os.setns, -1)
`)
}

// TestPosixSetnsBadFile checks the error of setns in all the threads, which
// a program built with cgo cannot call, and which the policy of a container
// may refuse.
func TestPosixSetnsBadFile(t *testing.T) {
	if err := posix_setns_all(9999, 0); err != unix.EBADF && err != unix.ENOTSUP && err != unix.EPERM {
		t.Errorf("setns: %v", err)
	}
}
