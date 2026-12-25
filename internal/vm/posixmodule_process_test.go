//go:build darwin || linux

package vm

import "testing"

// The tests of posixmodule_process_unix.go and posixmodule_tty_unix.go. The
// functions change the process, or the terminal of a session, so each
// program runs in a child of the test binary (checkSignalProgram), and
// signals go only to processes that the program itself has started.

// posixProcessPrelude has show, which prints the result or the exception of
// a call, start, which starts a shell script and returns the pid, and
// status, which waits for a child.
const posixProcessPrelude = `
import os, signal
def show(label, f, *args, **kw):
    try:
        r = f(*args, **kw)
    except BaseException as e:
        print(label, type(e).__name__, e, getattr(e, 'filename', None), flush=True)
    else:
        print(label, '->', r, flush=True)
def start(script, **kw):
    import subprocess
    child = subprocess.Popen(['/bin/sh', '-c', script], **kw)
    child.returncode = 0  # the caller waits for it
    return child.pid
def status(pid):
    return os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
`

// TestPosixProcessArguments compares the signatures, the documentation and
// the argument errors of the functions.
func TestPosixProcessArguments(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
for name in ('abort killpg getpgid getpgrp setpgrp setpgid getsid setsid '
             'tcgetpgrp tcsetpgrp nice getpriority setpriority '
             'sched_get_priority_max sched_get_priority_min sched_yield '
             'setuid seteuid setgid setegid getgrouplist initgroups ttyname '
             'ctermid posix_openpt grantpt unlockpt ptsname login_tty').split():
    f = getattr(os, name)
    print(name, f.__text_signature__, repr(f.__doc__))
    # Too many, wrong and missing arguments: nothing is changed.
    show(name, f, 'a', 'b', 'c', 'd', 'e')
    if f.__text_signature__ != '($module, /)':
        show(name, f)
        show(name, f, 'x')
        show(name, f, 1.5, 2.5)
        show(name, f, None)
    show(name, f, nokeyword=1)
for f in os.getpgid, os.getsid, os.nice, os.sched_get_priority_max:
    show(f.__name__, f, 2**31)
    show(f.__name__, f, -2**31 - 1)
for f in os.setuid, os.seteuid, os.setgid, os.setegid:
    show(f.__name__, f, -2)
    show(f.__name__, f, 2**32)
show('getpriority', os.getpriority, which=2**40, who=0)
show('setpriority', os.setpriority, 0, 0, 'x')
show('getgrouplist', os.getgrouplist, b'root', 0)
show('getgrouplist', os.getgrouplist, 'a\0b', 0)
show('getgrouplist', os.getgrouplist, 'root', 'x')
show('initgroups', os.initgroups, 'a\0b', 0)
show('initgroups', os.initgroups, 'root', 2**40)
`)
}

// TestPosixProcessGroups compares the functions of process groups and
// sessions, and killpg on the group of a child.
func TestPosixProcessGroups(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
pid = os.getpid()
print(os.getpgid(0) == os.getpgrp() == os.getpgid(pid) == os.getpgid(pid=pid))
print(os.getsid(0) == os.getsid(pid))
show('getpgid', os.getpgid, 99999999)
show('getsid', os.getsid, 99999999)
show('getpgid', os.getpgid, -5)
show('setpgid', os.setpgid, 99999999, 0)
show('setpgid', os.setpgid, 0, -5)
show('setpgrp', os.setpgrp)
print(os.getpgrp() == pid)
show('setsid leader', os.setsid)
show('killpg', os.killpg, 99999999, 0)

# A child in a group of its own.
child = start('exec sleep 60', process_group=0)
print(os.getpgid(child) == child, os.getsid(child) == os.getsid(0))
show('killpg 0', os.killpg, child, 0)
show('killpg signal', os.killpg, child, 9999)
show('killpg', os.killpg, child, signal.SIGTERM)
print(status(child))
# The system can have the group for a moment longer than the child.
while True:
    try: os.killpg(child, 0)
    except PermissionError: pass
    except ProcessLookupError: break
show('killpg', os.killpg, child, 0)
`)
	checkSignalProgram(t, "program", posixProcessPrelude+`
import sys
events = []
sys.addaudithook(lambda name, args: events.append((name, args)) if name == 'os.killpg' else None)
show('setsid', os.setsid)
print(os.getsid(0) == os.getpgrp() == os.getpid())
show('setsid', os.setsid)
show('killpg', os.killpg, 99999999, 0)
print(events)
`)
}

// TestPosixAbort compares a process that abort ends.
func TestPosixAbort(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os
print('before', flush=True)
os.abort()
print('after')
`)
	// The handler of Python does not run.
	checkSignalProgram(t, "program", `
import os, signal
signal.signal(signal.SIGABRT, lambda *a: print('handler'))
os.abort()
`)
}

// TestPosixPriorities compares nice, getpriority, setpriority and the
// ranges of the scheduling priorities. A child has the priority of the
// process, whatever thread starts it.
func TestPosixPriorities(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
import threading
P = os.PRIO_PROCESS
show('getpriority', os.getpriority, P, 0)
show('getpriority', os.getpriority, 99, 0)
show('getpriority', os.getpriority, P, 99999999)
show('nice', os.nice, 0)
show('nice', os.nice, 3)
show('getpriority', os.getpriority, P, os.getpid())
show('setpriority', os.setpriority, P, 0, os.getpriority(P, 0) + 2)
show('setpriority', os.setpriority, P, os.getpid(), os.getpriority(P, 0) + 2)
show('setpriority', os.setpriority, which=99, who=0, priority=1)
show('setpriority', os.setpriority, P, 99999999, 1)
def child():
    show('getpriority', os.getpriority, P, 0)
    pid = start('exec sleep 60')
    show('child', os.getpriority, P, pid)
    show('child', os.setpriority, P, pid, 15)
    show('child', os.getpriority, P, pid)
    os.kill(pid, signal.SIGKILL)
    print(status(pid))
child()
for i in range(3):
    thread = threading.Thread(target=child)
    thread.start()
    thread.join()
show('nice', os.nice, 1000)
show('nice', os.nice, 2**31 - 1)
show('getpriority', os.getpriority, P, 0)
for policy in range(-1, 8):
    show(policy, os.sched_get_priority_max, policy)
    show(policy, os.sched_get_priority_min, policy=policy)
show('sched_yield', os.sched_yield)
`)
}

// TestPosixUserIDs compares the functions of user and group ids that change
// nothing, or fail without privileges.
func TestPosixUserIDs(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
uid, gid = os.getuid(), os.getgid()
show('setuid', os.setuid, uid)
show('seteuid', os.seteuid, uid)
show('setgid', os.setgid, gid)
show('setegid', os.setegid, gid)
if uid != 0:
    show('setuid', os.setuid, 0)
    show('seteuid', os.seteuid, 0)
    show('setgid', os.setgid, 0)
    show('setegid', os.setegid, 0)
    show('initgroups', os.initgroups, 'root', 0)
    show('initgroups', os.initgroups, b'root', 0)
print((os.getuid(), os.geteuid(), os.getgid(), os.getegid()) == (uid, uid, gid, gid))
for name in 'root', 'daemon', 'nobody', 'no such user':
    for group in 0, 7, gid:
        print(os.getgrouplist(name, group))
`)
}

// TestPosixTerminals compares the functions of terminals on a
// pseudo-terminal of the program, and login_tty in a child without one.
func TestPosixTerminals(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
print(os.ctermid())
master = os.posix_openpt(os.O_RDWR | os.O_NOCTTY)
print(os.get_inheritable(master), os.isatty(master))
show('grantpt', os.grantpt, master)
show('unlockpt', os.unlockpt, master)
name = os.ptsname(master)
slave = os.open(name, os.O_RDWR | os.O_NOCTTY)
print(os.ttyname(slave) == name, os.stat(name).st_rdev == os.fstat(slave).st_rdev)
show('tcgetpgrp', os.tcgetpgrp, slave)
show('tcsetpgrp', os.tcsetpgrp, slave, os.getpgrp())
class File:
    def __init__(self, fd): self.fd = fd
    def fileno(self): return self.fd
print(os.ptsname(File(master)) == name)
show('ttyname object', lambda: os.ttyname(File(slave)))
r, w = os.pipe()
for f in os.ttyname, os.ptsname, os.grantpt, os.unlockpt, os.tcgetpgrp:
    for what, x in ('pipe', r), ('slave', slave), ('closed', 9999), ('negative', -1):
        if what != 'slave' or f in (os.grantpt, os.unlockpt):
            show(f.__name__ + ' ' + what, f, x)
show('tcsetpgrp pipe', os.tcsetpgrp, r, 5)
show('tcsetpgrp closed', os.tcsetpgrp, 9999, 5)
show('login_tty closed', os.login_tty, 9999)
`)
	// The child of os.openpty and login_tty has the terminal, whose
	// foreground group it can change.
	checkSignalProgram(t, "program", posixProcessPrelude+`
master, slave = os.openpty()
name = os.ttyname(slave)
out = os.dup(1)
show('login_tty', lambda: os.login_tty(slave))
def say(*args):
    os.write(out, (' '.join(map(str, args)) + '\n').encode())
say(os.getsid(0) == os.getpid(), [os.ttyname(fd) == name for fd in (0, 1, 2)])
say(os.tcgetpgrp(0) == os.getpgrp())
signal.signal(signal.SIGTTOU, signal.SIG_IGN)
child = start('exec sleep 60', process_group=0)
say(os.tcsetpgrp(0, child), os.tcgetpgrp(0) == child)
say(os.tcsetpgrp(0, os.getpgrp()), os.tcgetpgrp(0) == os.getpgrp())
os.kill(child, signal.SIGKILL)
say(status(child))
signal.signal(signal.SIGHUP, signal.SIG_IGN)
`)
}

// TestTcgetpgrpErrors compares the errors for descriptors that are not a
// terminal.
func TestTcgetpgrpErrors(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
import socket
r, w = os.pipe()
s = socket.socket()
for name, fd in (('null', os.open('/dev/null', os.O_RDWR)), ('zero', os.open('/dev/zero', os.O_RDONLY)),
                 ('directory', os.open('/', os.O_RDONLY)), ('file', os.open('/etc/hosts', os.O_RDONLY)),
                 ('pipe', r), ('socket', s.fileno()), ('closed', 9999), ('negative', -1)):
    show(name, os.tcgetpgrp, fd)
    show(name, os.tcsetpgrp, fd, 1)
`)
}
