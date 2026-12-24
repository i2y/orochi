//go:build darwin || linux

package vm

import (
	"fmt"
	"os/exec"
	"runtime"
	"testing"
)

// The tests of os.execv, os.execve, os.system and the wait functions
// (posixmodule_exec_unix.go). A program that execs replaces its process,
// and the signal state of the new program is the process's, so each
// program runs in a child of the test binary as the signal tests run
// theirs (checkSignalProgram), and CPython runs the same program.

// posixExecPerl returns the path of perl, which the tests run as the new
// program that prints its signal state: unlike a Python program, it shows
// whether SIGPIPE and SIGXFSZ were ignored when it started.
func posixExecPerl(t *testing.T) string {
	t.Helper()
	perl, err := exec.LookPath("perl")
	if err != nil {
		t.Skip("no perl")
	}
	return perl
}

// posixExecSigprobe is a perl program that prints the signals that it
// ignored when it started, the signals its thread blocks, and those
// pending.
const posixExecSigprobe = `use POSIX ();
my @ign;
for my $n (sort keys %SIG) { push @ign, $n if defined $SIG{$n} && $SIG{$n} eq 'IGNORE'; }
my $old = POSIX::SigSet->new;
POSIX::sigprocmask(POSIX::SIG_BLOCK(), POSIX::SigSet->new, $old);
my $pend = POSIX::SigSet->new; POSIX::sigpending($pend);
my (@blk, @pend);
for my $i (1..64) { push @blk, $i if $old->ismember($i); push @pend, $i if $pend->ismember($i); }
print "ignored: @ign\nblocked: @blk\npending: @pend\n";
`

// posixExecSignalSetup sets up the signal state that the probes look at:
// a blocked signal with an instance pending, a blocked signal that Python
// ignores (the hub catches it, but the new program must ignore it), an
// ignored signal, a signal with a Python handler, and SIGPIPE and SIGXFSZ,
// which CPython ignores at start-up.
const posixExecSignalSetup = `
import os, signal as S
S.pthread_sigmask(S.SIG_BLOCK, [S.SIGUSR1])
S.signal(S.SIGUSR2, S.SIG_IGN)
S.signal(S.SIGTERM, lambda *a: None)
S.pthread_sigmask(S.SIG_BLOCK, [S.SIGHUP])
S.signal(S.SIGHUP, S.SIG_IGN)
os.kill(os.getpid(), S.SIGUSR1)
print(sorted(S.sigpending()), flush=True)
`

// TestPosixExecv compares execv and the functions of os.py over it: the
// new program's arguments, the PATH search of execvp, execle's
// environment, and that the program's output written before exec is
// there when it was flushed.
func TestPosixExecv(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, pathlib
print('before', flush=True)
os.execv(pathlib.Path('/bin/sh'), ['sh', '-c', 'echo "$0" "$@"', b'zero', 'one', b'two'])
`)
	checkSignalProgram(t, "program", `
import os
print('kept in the buffer')
os.execvp('echo', ['echo', 'from', 'execvp'])
`)
	checkSignalProgram(t, "program", `
import os
os.execle('/bin/sh', 'sh', '-c', 'echo "$FRUIT" "${OTHER-unset}"', {'FRUIT': 'apple'})
`)
	checkSignalProgram(t, "program", `
import os
os.environ['FRUIT'] = 'banana'
os.execl('/bin/sh', 'sh', '-c', 'echo "$FRUIT"')
`)
}

// TestPosixExecErrors compares the argument errors of execv and execve,
// their audit events and the errors of an exec that fails, after which
// the process's signals still work.
func TestPosixExecErrors(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, sys
def hook(event, args):
    if event == 'os.exec':
        print('audit', event, args)
sys.addaudithook(hook)
def exc(e):
    return '%s %s %r' % (type(e).__name__, e, getattr(e, 'filename', None))
def check(label, f, *args, **kw):
    try:
        f(*args, **kw)
    except BaseException as e:
        print(label, exc(e))
    else:
        print(label, 'no error')
check('execv tuple', posix.execv, '/bin/echo', ())
check('execv list', posix.execv, '/bin/echo', [])
check('execv empty', posix.execv, '/bin/echo', [''])
check('execv str', posix.execv, '/bin/echo', 'echo')
check('execv int', posix.execv, '/bin/echo', [1])
check('execv null', posix.execv, '/bin/echo', ['a\0b'])
check('execv path', posix.execv, 1, ['a'])
check('execv kw', posix.execv, path='/bin/echo', argv=['a'])
check('execv nargs', posix.execv, '/bin/echo')
check('execv missing', posix.execv, '/nonexistent/prog', ['prog'])
check('execv dir', posix.execv, '/', ['prog'])
check('execve argv', posix.execve, '/bin/echo', None, {})
check('execve empty', posix.execve, '/bin/echo', (), {})
check('execve env', posix.execve, '/bin/echo', ['a'], None)
check('execve first', posix.execve, '/bin/echo', [''], {})
check('execve name', posix.execve, '/bin/echo', ['a'], {'': 'x'})
check('execve eq', posix.execve, '/bin/echo', ['a'], {'A=B': 'x'})
check('execve null', posix.execve, '/bin/echo', ['a'], {'A': 'x\0y'})
check('execve keys', posix.execve, '/bin/echo', ['a'], {1: 'x'})
check('execve missing', posix.execve, '/nonexistent/prog', ['prog'], {})
check('execve kw', posix.execve, path=b'/nonexistent/prog', argv=['prog'], env={'A': 'B'})
class Env:
    def __len__(self): return 2
    def keys(self): return ['A']
    def values(self): return ['B']
check('execve short', posix.execve, '/nonexistent/prog', ['prog'], Env())
class Env2:
    def __len__(self): return 1
    def keys(self): return ('A',)
    def values(self): return ('B',)
check('execve tuple keys', posix.execve, '/nonexistent/prog', ['prog'], Env2())
check('execvpe', os.execvpe, 'no such app-', ['no such app-'], {'PATH': '/nonexistent:/also/not'})
# the state is back: handlers, ignored SIGPIPE
import signal as S
got = []
S.signal(S.SIGUSR1, lambda *a: got.append(a[0]))
os.kill(os.getpid(), S.SIGUSR1)
print('handled', got, S.getsignal(S.SIGPIPE))
`)
	if runtime.GOOS == "darwin" {
		checkSignalProgram(t, "program", `
try:
    posix.execve(0, ['a'], {})
except BaseException as e:
    print(type(e).__name__, e)
print(posix.execve in __import__('os').supports_fd)
`)
	}
}

// TestPosixFexecve compares execve with a file descriptor (linux's
// fexecve), and its error.
func TestPosixFexecve(t *testing.T) {
	signalChildCheck()
	if runtime.GOOS != "linux" {
		t.Skip("fexecve is linux's")
	}
	checkSignalProgram(t, "program", `
import os
print(os.execve in os.supports_fd)
# a number of its own: the descriptors of each process differ
fd = os.dup2(os.open('/bin/sh', os.O_RDONLY), 50)
for bad in (1000, -1):
    try:
        os.execve(bad, ['sh'], {})
    except OSError as e:
        print(type(e).__name__, e.errno, e.filename)
try:
    os.execve(fd, ['sh', '-c', 'echo fexecve "$X"'], {'X': 'ok'})
except OSError as e:
    # an emulator (binfmt_misc) cannot run a close-on-exec descriptor
    print(type(e).__name__, e.errno, e.filename == fd)
`)
}

// TestPosixExecSignals compares the signal state of the new program:
// the actions, the mask and the pending signals.
func TestPosixExecSignals(t *testing.T) {
	signalChildCheck()
	perl := posixExecPerl(t)
	checkSignalProgram(t, "program", posixExecSignalSetup+fmt.Sprintf(`
os.execv(%q, ['perl', '-e', %q])
`, perl, posixExecSigprobe))
}

// TestPosixExecState compares the descriptors that the new program has
// open (PEP 446) and its soft limit of open files, which Go raises at
// start-up, as it is and once Python has set it.
func TestPosixExecState(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os
# numbers of their own, above those of the process (an emulator such as
# Rosetta keeps descriptors of its own in the new program)
a = os.dup2(os.open('/dev/null', os.O_RDONLY), 40, inheritable=False)
b = os.dup2(os.open('/dev/null', os.O_RDONLY), 41)
r, w = os.pipe()
r = os.dup2(r, 42, inheritable=False)
w = os.dup2(w, 43)
args = ['a:%d' % a, 'b:%d' % b, 'r:%d' % r, 'w:%d' % w]
os.execv('/bin/sh', ['sh', '-c', '''
for x; do
    if (: <&"${x#*:}") 2>/dev/null; then echo "${x%%:*} open"; else echo "${x%%:*} closed"; fi
done
ulimit -n''', 'sh'] + args)
`)
	checkSignalProgram(t, "program", `
import os, resource
soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
resource.setrlimit(resource.RLIMIT_NOFILE, (200, hard))
os.execv('/bin/sh', ['sh', '-c', 'ulimit -n'])
`)
}

// TestPosixSystem compares os.system: the wait status of the shell, an
// empty command, a shell that a signal kills, its arguments, audit
// event and environment, and the signals of the caller and of the shell.
func TestPosixSystem(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, sys, pathlib
def hook(event, args):
    if event == 'os.system':
        print('audit', event, args, flush=True)
sys.addaudithook(hook)
def check(label, f, *args, **kw):
    try:
        r = f(*args, **kw)
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, r)
    sys.stdout.flush()
check('exit 0', os.system, 'exit 0')
check('exit 3', os.system, 'exit 3')
check('exit 255', os.system, 'exit 255')
check('empty', os.system, '')
check('not found', os.system, 'nonexistent-command-xyz 2>/dev/null')
check('TERM', os.system, 'kill -TERM $$')
check('KILL', os.system, 'kill -KILL $$')
check('INT', os.system, 'kill -INT $$')
check('bytes', os.system, b'echo bytes')
check('path', os.system, pathlib.Path('true'))
check('kw', os.system, command='echo keyword')
check('dash', os.system, '-x 2>/dev/null; echo dash')
check('int', os.system, 1)
check('null', os.system, 'echo \0')
check('none', os.system)
check('two', os.system, 'a', 'b')
os.environ['FRUIT'] = 'cherry'
check('environ', os.system, 'echo "$FRUIT"')
print('status', os.waitstatus_to_exitcode(os.system('exit 7')))
`)
	// While system waits, the caller ignores SIGINT and SIGQUIT; the
	// shell has them as they were (SIG_IGN stays).
	checkSignalProgram(t, "program", `
import os, signal as S
print('int', os.system('kill -INT $PPID; echo after'), flush=True)
print('quit', os.system('kill -QUIT $PPID; echo after'), flush=True)
print(S.getsignal(S.SIGINT) is S.default_int_handler, S.getsignal(S.SIGQUIT))
try:
    os.kill(os.getpid(), S.SIGINT)
    for i in range(100000): pass
except KeyboardInterrupt:
    print('KeyboardInterrupt after system')
S.signal(S.SIGINT, S.SIG_IGN)
print('ignored', os.system('kill -INT $$; echo shell lives'), flush=True)
print(S.getsignal(S.SIGINT))
`)
}

// TestPosixSystemSignals compares the signal state of the shell of
// os.system.
func TestPosixSystemSignals(t *testing.T) {
	signalChildCheck()
	perl := posixExecPerl(t)
	checkSignalProgram(t, "program", posixExecSignalSetup+fmt.Sprintf(`
import shlex
print(os.system(shlex.join([%q, '-e', %q])), flush=True)
print(sorted(S.sigpending()))
`, perl, posixExecSigprobe))
}

// TestPosixWait compares wait, wait3, wait4 and waitid on children that
// subprocess starts: their results, the types of the resource usage, the
// argument errors, WNOHANG and WNOWAIT.
func TestPosixWait(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, subprocess, resource, time
def check(label, f, *args, **kw):
    try:
        r = f(*args, **kw)
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, r)
procs = []
def start(code):
    # kept, and marked as waited for, so that subprocess never reaps it
    p = subprocess.Popen(['/bin/sh', '-c', 'exit %d' % code])
    p.returncode = 0
    procs.append(p)
    return p.pid
def rusage(ru):
    print(type(ru).__name__, type(ru).__module__, len(ru),
          [type(x).__name__ for x in ru], ru.ru_utime >= 0, ru.ru_maxrss >= 0)
pid = start(3)
r = os.wait()
print('wait', r[0] == pid, r[1], os.waitstatus_to_exitcode(r[1]))
pid = start(4)
r = os.wait3(0)
print('wait3', r[0] == pid, r[1], len(r))
rusage(r[2])
pid = start(5)
r = os.wait4(pid, 0)
print('wait4', r[0] == pid, r[1])
rusage(r[2])
pid = start(6)
r = os.wait4(pid=pid, options=0)
print('wait4 kw', r[0] == pid, r[1])
p = subprocess.Popen(['/bin/sh', '-c', 'read x; exit 0'], stdin=subprocess.PIPE)
print('wait3 nohang', os.wait3(os.WNOHANG)[:2])
r = os.wait4(p.pid, os.WNOHANG)
print('wait4 nohang', r[:2], tuple(r[2]) == (0.0, 0.0) + (0,) * 14)
print('waitid nohang', os.waitid(os.P_PID, p.pid, os.WEXITED | os.WNOHANG))
p.stdin.close() # it ends
r = os.waitid(os.P_PID, p.pid, os.WEXITED | os.WNOWAIT)
print('waitid nowait', r.si_pid == p.pid, r.si_uid == os.getuid(), r.si_signo, r.si_status, r.si_code == os.CLD_EXITED)
r = os.waitid(os.P_ALL, 0, os.WEXITED)
print('waitid', type(r).__name__, r.si_pid == p.pid, r.si_status, r.si_code == os.CLD_EXITED)
p.returncode = 0
p = subprocess.Popen(['/bin/sh', '-c', 'kill -TERM $$'])
r = os.waitid(os.P_PID, p.pid, os.WEXITED)
print('waitid killed', r.si_status, r.si_code == os.CLD_KILLED)
p.returncode = 0
check('wait none', os.wait)
check('wait3 none', os.wait3, 0)
check('wait4 none', os.wait4, -1, 0)
check('waitid none', os.waitid, os.P_ALL, 0, os.WEXITED)
check('waitid einval', os.waitid, os.P_ALL, 0, 0)
check('wait args', os.wait, 1)
check('wait3 args', os.wait3)
check('wait3 str', os.wait3, 'x')
check('wait3 kw', os.wait3, flags=0)
check('wait4 args', os.wait4, 1)
check('wait4 float', os.wait4, 1.5, 0)
check('waitid args', os.waitid, os.P_ALL, 0)
check('waitid kw', os.waitid, idtype=os.P_ALL, id=0, options=os.WEXITED)
check('waitid str', os.waitid, 'x', 0, 0)
print(os.wait.__doc__ == posix.wait.__doc__, posix.wait3.__text_signature__, posix.wait4.__text_signature__,
      posix.waitid.__text_signature__, posix.system.__text_signature__, posix.execv.__text_signature__,
      posix.execve.__text_signature__)
print(posix.wait3.__doc__)
print(posix.waitid.__doc__)
print(posix.execve.__doc__)
`)
}

// TestPosixWaitEINTR compares the waits that a signal interrupts (PEP
// 475): a handler that returns lets the wait go on, one that raises ends
// it with its exception.
func TestPosixWaitEINTR(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, subprocess, signal as S
calls = [('wait', os.wait, lambda p: ()), ('wait3', os.wait3, lambda p: (0,)),
         ('wait4', os.wait4, lambda p: (p, 0)),
         ('waitid', os.waitid, lambda p: (os.P_PID, p, os.WEXITED))]
def child():
    # Lives until its input is closed.
    return subprocess.Popen(['/bin/cat'], stdin=subprocess.PIPE)
got = []
S.signal(S.SIGALRM, within(lambda *a: got.append(a[0])))
def end(p):
    # Two alarms: the wait went on after the first.
    while len(got) < 2:
        time.sleep(0.001)
    p.stdin.close()
for name, f, args in calls:
    p = child()
    args = args(p.pid)
    when_inside(end, p)
    S.setitimer(S.ITIMER_REAL, 0.05, 0.05)
    begin()
    r = f(*args)
    S.setitimer(S.ITIMER_REAL, 0)
    p.returncode = 0
    print(name, 'returned', len(got) >= 2)
    got.clear()
def boom(*a):
    raise ZeroDivisionError('boom')
S.signal(S.SIGALRM, within(boom))
for name, f, args in calls:
    p = child()
    args = args(p.pid)
    S.setitimer(S.ITIMER_REAL, 0.05, 0.05)
    try:
        begin()
        f(*args)
    except ZeroDivisionError as e:
        print(name, 'raised', e)
    S.setitimer(S.ITIMER_REAL, 0)
    p.stdin.close()
    p.wait()
`)
}

// TestWaitpidOptions checks which options waitpid and wait4 refuse, before they
// wait for a child that still runs.
func TestWaitpidOptions(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, subprocess
def result(f, *args):
    try: return f(*args)
    except OSError as e: return e
for shift in range(31):
    for name, wait in ('waitpid', os.waitpid), ('wait4', lambda pid, options: os.wait4(pid, options)[:2]):
        options = 1 << shift
        r, w = os.pipe()
        child = subprocess.Popen(['/bin/sh', '-c', 'read x; exit 3'], stdin=r)
        os.close(r)
        first = result(wait, child.pid, options | os.WNOHANG)
        print(name, shift, first, flush=True)
        if isinstance(first, OSError):
            print(result(wait, child.pid, options), flush=True)
            os.close(w)
        else:
            os.close(w)
            if options != os.WNOHANG:
                print(result(wait, child.pid, options)[1], flush=True)
        child.returncode = 0
        result(os.waitpid, child.pid, 0)
`)
}

// TestExecveEnvironmentSize checks an environment whose len() is not that of
// its keys and values.
func TestExecveEnvironmentSize(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os
class Env:
    def __init__(self, size): self.size = size
    def __len__(self): return self.size
    def __getitem__(self, key): return '1'
    def keys(self): return ['A', 'B']
    def values(self): return ['1', '2']
for size in 3, 1000, 2**60, 2**62, 2**63 - 1, 2**63, -1:
    for f in os.execve, os.posix_spawn:
        try: f('/nonexistent/program', ['x'], Env(size))
        except Exception as e: print(size, type(e).__name__, e)
`)
}
