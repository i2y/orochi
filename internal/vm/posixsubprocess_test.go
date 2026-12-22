//go:build darwin || linux

package vm

import (
	"fmt"
	"testing"
)

// subprocessTestProgram returns the differential subprocess program, with
// python as the interpreter that the children run. Every exception is
// caught and printed, so stdout, stderr and the exit status are stable.
func subprocessTestProgram(python string) string {
	return fmt.Sprintf(`import asyncio
import hashlib
import grp
import os
import pwd
import signal
import subprocess
import sys

py = %q

def showexc(label, fn):
    try:
        fn()
    except BaseException as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e), repr(getattr(e, 'filename', None)))
    else:
        print(label, 'NOERROR')

showexc('missing-exe', lambda: subprocess.run([py + '-missing-orochi-test'], stdout=subprocess.PIPE, stderr=subprocess.PIPE))
showexc('missing-cwd', lambda: subprocess.run([py, '-c', 'pass'], cwd='/definitely/no/such/orochi-test-cwd'))
showexc('bad-pass-fd', lambda: subprocess.run([py, '-c', 'pass'], pass_fds=(999999,)))

r = subprocess.run([py, '-c', 'import sys; sys.exit(7)'])
print('nonzero', r.returncode)
try:
    subprocess.run([py, '-c', 'import time; time.sleep(5)'], timeout=0.05)
except subprocess.TimeoutExpired as e:
    print('timeout', type(e).__name__, e.timeout, e.cmd[0] == py)

data = (b'abc123XYZ\n' * 40000)
child = "import sys; d=sys.stdin.buffer.read(); sys.stdout.buffer.write(d.upper()); sys.stderr.buffer.write(b'err'+str(len(d)).encode())"
p = subprocess.Popen([py, '-c', child], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
out, err = p.communicate(data)
print('large', p.returncode, len(data), len(out), hashlib.sha256(out).hexdigest(), err)

async def amain():
    proc = await asyncio.create_subprocess_exec(py, '-c', 'print("async-child")', stdout=subprocess.PIPE)
    out, _ = await proc.communicate()
    return out, proc.returncode
print('asyncio', asyncio.run(amain()))

rfd, wfd = os.pipe()
child = 'import os; os.write(%%d, b"passed")' %% wfd
p = subprocess.Popen([py, '-c', child], pass_fds=(wfd,))
os.close(wfd)
p.wait()
print('pass-fds', os.read(rfd, 20), p.returncode)
os.close(rfd)

child = 'import os; print(os.getcwd(), os.getsid(0) == os.getpid(), os.getpgrp() == os.getpid(), oct(os.umask(0)))'
for label, kw in [
    ('cwd-umask', dict(cwd='/', umask=0o027)),
    ('session', dict(cwd='/', umask=0o027, start_new_session=True)),
    ('group', dict(cwd='/', umask=0o027, process_group=0)),
]:
    try:
        r = subprocess.run([py, '-c', child], stdout=subprocess.PIPE, stderr=subprocess.PIPE, **kw)
        print(label, r.returncode, r.stdout.decode().strip(), r.stderr)
    except BaseException as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e))

def sigchild(restore):
    code = 'import signal; print(signal.getsignal(signal.SIGINT) is signal.default_int_handler)'
    return subprocess.check_output([py, '-c', code], restore_signals=restore).strip()
signal.signal(signal.SIGINT, lambda signum, frame: None)
print('restore-signals', sigchild(True), sigchild(False))

signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR1, signal.SIGCHLD])
maskchild = 'import signal; print(sorted(signal.pthread_sigmask(signal.SIG_BLOCK, [])))'
for kw in dict(cwd='/'), dict(close_fds=False), dict(restore_signals=False):
    print('mask', subprocess.check_output([py, '-c', maskchild], **kw).decode().strip())
signal.pthread_sigmask(signal.SIG_SETMASK, [])
print('mask', subprocess.check_output([py, '-c', maskchild], cwd='/').decode().strip())

r = subprocess.run([py, '-c', 'import os; print(os.getenv("OROCHI_MARK"), os.getcwd())'], env={'OROCHI_MARK': 'yes'}, cwd='/', stdout=subprocess.PIPE)
print('env', r.stdout.decode().strip())

idschild = 'import os; print(os.getuid(), os.getgid(), os.getgroups())'
username = pwd.getpwuid(os.getuid()).pw_name
groupname = grp.getgrgid(os.getgid()).gr_name
for label, kw in [
    ('user', dict(user=os.getuid())),
    ('group', dict(group=os.getgid())),
    ('extra-groups', dict(extra_groups=[])),
    ('user-str', dict(user=username)),
    ('group-str', dict(group=groupname)),
    ('extra-groups-str', dict(extra_groups=[groupname])),
]:
    try:
        r = subprocess.run([py, '-c', idschild], stdout=subprocess.PIPE, stderr=subprocess.PIPE, **kw)
        print(label, r.returncode, r.stdout.decode().strip(), r.stderr)
    except BaseException as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e), repr(getattr(e, 'filename', None)))
`, python)
}

// TestPosixsubprocessDifferential compares subprocess, including its
// error-pipe failures, timeouts, large pipes and asyncio's use of it,
// with CPython 3.15.
func TestPosixsubprocessDifferential(t *testing.T) {
	checkSameAsCPython(t, subprocessTestProgram(cpython(t)))
}

// TestPosixsubprocessArgumentsBeforePreexec checks that wrong arguments of
// fork_exec raise as in CPython when a preexec_fn is given too.
func TestPosixsubprocessArgumentsBeforePreexec(t *testing.T) {
	checkSameAsCPython(t, `import _posixsubprocess, sys
class Z1:
    def __len__(self):
        return 1
class Z2:
    def __len__(self):
        return sys.maxsize
    def __getitem__(self, i):
        return b'x'
class Z3:
    def __len__(self):
        return 2**22
    def __getitem__(self, i):
        raise IndexError('no items')
def t(args, execs, close=True, keep=(1, 2), cwd=5, env=6, gid=18, groups=19, uid=20):
    try:
        _posixsubprocess.fork_exec(args, execs, close, keep, cwd, env, 7, 8, 9, 10, 11, 12, 13, 14,
                                   True, True, 17, gid, groups, uid, 21, lambda: None)
    except Exception as e:
        print(type(e).__name__, e)
t(1, Z1())
t(1, Z2())
t([b'x'], [b'1'], env=Z2())
t([b'x'], [b'1'], env=Z3())
t(Z1(), [b'1'])
t(1, [b'1'])
t([b'x'], [b'1'], keep=(2, 1))
t([b'x'], [b'1'])
t([b'x'], [b'1'], env=[b'a=b'], cwd=None)
t([b'x'], [b'1'], env=[b'a=b'], cwd=None, groups=['a'])
t([b'x'], [b'1'], env=[b'a=b'], cwd=None, groups=None, gid='a')
t([b'x'], [b'1'], env=[b'a=b'], cwd=None, groups=None, gid=None, uid='a')
`)
}

// TestPosixsubprocessLongSequence checks fork_exec with a sequence whose
// length is more than the items that it has.
func TestPosixsubprocessLongSequence(t *testing.T) {
	checkSameAsCPython(t, `import _posixsubprocess, sys
class Z:
    def __init__(self, n):
        self.n = n
    def __len__(self):
        return self.n
    def __getitem__(self, i):
        raise IndexError('no items')
for n in sys.maxsize, 2**60, 2**60 - 1, 2**22, 1:
    for execs, env in (Z(n), None), ([b'1'], Z(n)):
        try:
            _posixsubprocess.fork_exec([b'x'], execs, True, (1, 2), None, env, 7, 8, 9, 10, 11, 12, 13, 14,
                                       True, True, 17, None, None, None, 21, None)
        except Exception as e:
            print(type(e).__name__, e)
`)
}

// TestPosixsubprocessPreexecRejected documents orochi's necessary
// deviation: a Python preexec_fn cannot run between fork and exec in a
// child of the multithreaded Go runtime, so it is rejected before forking
// with the RuntimeError CPython uses for subinterpreters.
func TestPosixsubprocessPreexecRejected(t *testing.T) {
	out, stderr, status := runOrochi(`import subprocess
try:
    subprocess.run(['/bin/true'], preexec_fn=lambda: None)
except RuntimeError as e:
    print(type(e).__name__, str(e))
else:
    print('NOERROR')
`)
	if status != 0 || stderr != "" {
		t.Fatalf("status %d, stderr:\n%s", status, stderr)
	}
	want := "RuntimeError preexec_fn not supported within subinterpreters\n"
	if out != want {
		t.Errorf("stdout %q, want %q", out, want)
	}
}

// TestPosixsubprocessForkExecValidation exercises the parent-side
// validation of fork_exec itself, before any child is forked.
func TestPosixsubprocessForkExecValidation(t *testing.T) {
	src := `import _posixsubprocess as ps
none = None
def call(label, pass_fds=(3,), close_fds=True, errpipe_write=5, preexec_fn=None):
    try:
        ps.fork_exec((b'/bin/true',), (b'/bin/true',), close_fds, pass_fds,
                     none, none, -1, -1, -1, -1, -1, -1, -1, errpipe_write,
                     True, False, -1, none, none, none, -1, preexec_fn)
    except BaseException as e:
        print(label, type(e).__name__, str(e))
    else:
        print(label, 'NOERROR')
call('low-errpipe', errpipe_write=2)
call('unsorted', pass_fds=(4, 3))
call('negative', pass_fds=(-1,))
call('nonint', pass_fds=('3',))
try:
    ps.fork_exec()
except TypeError as e:
    print('arity', str(e))
try:
    ps.fork_exec((b'/bin/true',), (b'/bin/true',), True, [3], none, none,
                 -1, -1, -1, -1, -1, -1, -1, 5, True, False, -1,
                 none, none, none, -1, none)
except TypeError as e:
    print('passfds-type', str(e))
`
	// Every call here fails in the parent before a child is forked.
	checkSameAsCPython(t, src)
}

// TestPosixsubprocessSignals compares the signal state of the programs
// that subprocess starts: the actions and the mask of the caller, and no
// pending signals.
func TestPosixsubprocessSignals(t *testing.T) {
	signalChildCheck()
	perl := posixExecPerl(t)
	checkSignalProgram(t, "program", posixExecSignalSetup+fmt.Sprintf(`
import subprocess
def probe(**kw):
    print(subprocess.run([%q, '-e', %q], stdout=subprocess.PIPE, text=True, **kw).stdout)
probe()
probe(restore_signals=False)
S.pthread_sigmask(S.SIG_SETMASK, [S.SIGINT, S.SIGTERM, S.SIGHUP])
S.signal(S.SIGUSR2, S.SIG_DFL)
probe()
S.pthread_sigmask(S.SIG_SETMASK, [])
S.signal(S.SIGHUP, S.SIG_DFL)
probe()
`, perl, posixExecSigprobe))
}
