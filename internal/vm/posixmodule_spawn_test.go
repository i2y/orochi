//go:build darwin || linux

package vm

import (
	"fmt"
	"testing"
)

// The tests of posixmodule_spawn_unix.go. The new program has the signal
// state of the process, so each program runs in a child of the test binary
// (checkSignalProgram).

// posixSpawnPrelude has spawn, which runs a program with posix_spawn or
// posix_spawnp and prints how it ended.
const posixSpawnPrelude = posixProcessPrelude + `
env = dict(os.environ)
def spawn(label, f, *args, **kw):
    show(label, lambda: status(f(*args, **kw)))
def sh(label, script, **kw):
    spawn(label, os.posix_spawn, '/bin/sh', ['sh', '-c', script], env, **kw)
`

// TestPosixSpawnArguments compares posix_spawn's and posix_spawnp's checks
// of their arguments and the errors of programs that do not start.
func TestPosixSpawnArguments(t *testing.T) {
	signalChildCheck()
	for _, f := range []string{"posix_spawn", "posix_spawnp"} {
		checkSignalProgram(t, "program", posixSpawnPrelude+`
f = os.`+f+`
print(f.__text_signature__, repr(f.__doc__))
S = '/bin/sh'
X = ['sh', '-c', 'exit 4']
for args in [
        (S, X, env), (b'/bin/sh', tuple(X), env), ('/nonexistent', X, env), ('nonexistent-', X, env),
        ('', X, env), ('/etc/passwd', X, env), ('/etc/passwd/x', X, env), ('/', X, env),
        (S, [], env), (S, [''], env), (S, 'sh', env), (S, X, 5), (S, X, None), (S, ['x', 1], env),
        (S, X, {'a=b': 'c'}), (S, X, {1: 'c'}), (S, X, {'a': 1}), (S, ['a\0'], env),
        ('/b\0', X, env), (5, X, env), (S, X), (None, X, env)]:
    if len(args) == 3 and args[2] is env:
        spawn(args[:2], f, *args)
    else:
        spawn(args, f, *args)
O, C, D = os.POSIX_SPAWN_OPEN, os.POSIX_SPAWN_CLOSE, os.POSIX_SPAWN_DUP2
for kw in [
        dict(setpgroup='a'), dict(setpgroup=-5), dict(setpgroup=2**40), dict(setpgroup=None),
        dict(setsigmask=[0]), dict(setsigmask=[signal.NSIG]), dict(setsigmask=5), dict(setsigmask=['a']),
        dict(setsigdef=[signal.NSIG + 1000]), dict(setsigdef=['a']), dict(setsigdef=None),
        dict(scheduler=5), dict(scheduler=[None, 1]), dict(scheduler=None),
        dict(resetids=True), dict(resetids=False, setsid=0), dict(setsid=1, setpgroup=0),
        dict(setsigdef=[], setsigmask=[]), dict(unknown=1),
        dict(file_actions=None), dict(file_actions=[]), dict(file_actions=5),
        dict(file_actions=[5]), dict(file_actions=[()]), dict(file_actions=[[C, 0]]),
        dict(file_actions=[(None,)]), dict(file_actions=[(12,)]), dict(file_actions=[(-1, 3)]),
        dict(file_actions=[(O, 1)]), dict(file_actions=[(C,)]), dict(file_actions=[(D, 3)]),
        dict(file_actions=[(C, 'a')]), dict(file_actions=[(C, -1)]), dict(file_actions=[(C, 2**40)]),
        dict(file_actions=[(D, 1, -1)]), dict(file_actions=[(D, 99, 4)]), dict(file_actions=[(C, 99)]),
        dict(file_actions=[(D, 99, 99)]),
        dict(file_actions=[(O, 3, '/nonexistent', 0, 0)]), dict(file_actions=[(O, 3, '/etc\0', 0, 0)]),
        dict(file_actions=[(O, 3, 5, 0, 0)]), dict(file_actions=[(O, -1, '/etc/passwd', 0, 0)]),
        dict(file_actions=((C, 0),))]:
    spawn(kw, f, S, X, env, **kw)
`)
	}
}

// TestPosixSpawnState compares the state in which the program starts: the
// signals, as posix_spawn's attributes change them, the session and the
// process group, the environment, and the limit of descriptors.
func TestPosixSpawnState(t *testing.T) {
	signalChildCheck()
	perl := posixExecPerl(t)
	probe := posixExecSigprobe + `
print "group: ", getpgrp() == $$ ? 1 : 0, "\n";
`
	checkSignalProgram(t, "program", posixSpawnPrelude+fmt.Sprintf("perl, probe = %q, %q", perl, probe)+`
def run(label, **kw):
    spawn(label, os.posix_spawn, perl, ['perl', '-e', probe], env, **kw)
run('plain')
run('group', setpgroup=0)
run('session', setsid=True)
signal.signal(signal.SIGUSR2, signal.SIG_IGN)
signal.signal(signal.SIGTERM, lambda *a: None)
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGHUP])
run('state')
run('mask', setsigmask=[signal.SIGUSR1, signal.SIGTERM])
run('empty mask', setsigmask=[])
run('default', setsigdef=[signal.SIGUSR2, signal.SIGPIPE])
run('all default', setsigdef=signal.valid_signals())
def spawnv():
    return os.spawnv(os.P_WAIT, perl, ['perl', '-e', probe])
show('spawnv', spawnv)
# The process's own state is as it was.
print(signal.getsignal(signal.SIGUSR2), signal.pthread_sigmask(signal.SIG_BLOCK, []))
`)
	checkSignalProgram(t, "program", posixSpawnPrelude+`
sh('limit', 'ulimit -Sn; ulimit -Hn')
show('limit', os.spawnv, os.P_WAIT, '/bin/sh', ['sh', '-c', 'ulimit -Sn; ulimit -Hn'])
import resource
resource.setrlimit(resource.RLIMIT_NOFILE, (77, resource.getrlimit(resource.RLIMIT_NOFILE)[1]))
sh('limit', 'ulimit -Sn')
show('limit', os.spawnv, os.P_WAIT, '/bin/sh', ['sh', '-c', 'ulimit -Sn'])
os.environ['FRUIT'] = 'apple'
spawn('environ', os.posix_spawn, '/bin/sh', ['sh', '-c', 'echo $FRUIT'], None)
spawn('env', os.posix_spawn, '/bin/sh', ['sh', '-c', 'echo $FRUIT'], {b'FRUIT': 'pear'})
show('arguments', os.spawnv, os.P_WAIT, b'/bin/sh', ('sh', '-c', 'echo "$0" "$@"', b'a', 'b c', ''))
`)
}

// TestPosixSpawnFileActions compares the descriptors that file actions give
// the program, those that are close-on-exec included.
func TestPosixSpawnFileActions(t *testing.T) {
	signalChildCheck()
	// A program that prints which of its descriptors 0 to 2 and 40 to 69 are
	// open. The runs themselves have others of low numbers.
	see := `use POSIX ();
print join(' ', grep { defined((POSIX::fstat($_))[0]) } (0, 1, 2, 40..69)), "\n";`
	checkSignalProgram(t, "program", posixSpawnPrelude+fmt.Sprintf("perl, SEE = %q, %q", posixExecPerl(t), see)+`
O, C, D = os.POSIX_SPAWN_OPEN, os.POSIX_SPAWN_CLOSE, os.POSIX_SPAWN_DUP2
import tempfile
name = os.path.join(tempfile.mkdtemp(), 'file')
fd = os.open('/etc/passwd', os.O_RDONLY)
os.dup2(fd, 41, inheritable=True)
os.dup2(fd, 42, inheritable=False)
def see(label, actions):
    spawn(label, os.posix_spawn, perl, ['perl', '-e', SEE], {}, file_actions=actions)
see('none', [])
see('close', [(C, 41)])
see('close cloexec', [(C, 42)])
see('dup2', [(D, 41, 43)])
see('dup2 cloexec', [(D, 42, 43)])
see('dup2 same', [(D, 41, 41)])
see('dup2 same cloexec', [(D, 42, 42)])
see('dup2 not open', [(D, 43, 44)])
see('close not open', [(C, 43)])
see('dup2 of dup2', [(D, 42, 43), (D, 43, 44), (C, 43)])
see('open', [(O, 44, '/etc/passwd', os.O_RDONLY, 0), (D, 44, 45)])
see('open over', [(O, 41, '/dev/null', os.O_RDONLY, 0), (O, 0, '/dev/null', os.O_RDONLY, 0)])
see('open many', [(O, i, '/dev/null', os.O_RDONLY, 0) for i in range(3, 70)])
see('fail', [(C, 41), (O, 41, '/nonexistent', os.O_RDONLY, 0)])
old = os.umask(0o022)
sh('write', 'echo text; echo error >&2', file_actions=[
    (O, 1, name, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o666), (D, 1, 2)])
with open(name) as f:
    print(oct(os.stat(name).st_mode), f.read())
os.umask(old)
# A dup2 below 3, with its source closed after.
read, write = os.pipe()
sh('pipe', 'echo through the pipe', file_actions=[(D, write, 1), (C, write), (C, read)])
os.close(write)
print(os.read(read, 100))
sh('closed', 'exit 5', file_actions=[(C, 0), (C, 1), (C, 2)])
`)
}

// TestPosixSpawnp compares the search of PATH: files that cannot be
// executed, scripts without an interpreter line, interpreters that are
// missing, empty directories of PATH and none.
func TestPosixSpawnp(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixSpawnPrelude+`
import tempfile, sys
base = os.path.realpath(tempfile.mkdtemp())
def make(name, text, mode):
    path = os.path.join(base, name)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, 'w') as f:
        f.write(text)
    os.chmod(path, mode)
make('a/one', '#!/bin/sh\nexit 21\n', 0o644)
make('b/one', '#!/bin/sh\nexit 22\n', 0o755)
make('a/two', 'x', 0o600)
if sys.platform == 'darwin':
    make('c/three', 'test "$*" = "1 2" && exit 23', 0o755)
make('d/five', '#!/nonexistent/x\n', 0o755)
make('e/five', '#!/bin/sh\nexit 25\n', 0o755)
make('e/one', '#!/bin/sh\nexit 26\n', 0o755)
os.mkdir(os.path.join(base, 'a/four'))
os.environ['PATH'] = '/nowhere'
null = [(os.POSIX_SPAWN_OPEN, i, '/dev/null', os.O_RDWR, 0) for i in (0, 1, 2)]
os.chdir(base + '/b')
for path in ['a:b:c:d', 'd:e', 'a:one:e:b', 'c', '', 'none:a', 'none:a:none', 'd', ':none', None]:
    if path is None:
        del os.environ['PATH']
    else:
        os.environ['PATH'] = ':'.join(p and os.path.join(base, p) for p in path.split(':'))
    for name in 'one', 'two', 'three', 'four', 'five', 'sh', 'x' * 260, './one', './none', './one/x', '/etc/passwd':
        args = ['sh', '-c', 'exit 24'] if name == 'sh' else ['zero', '1', '2']
        spawn((path, name[:9]), os.posix_spawnp, name, args, {'PATH': '/bin'}, file_actions=null)
        show((path, name[:9]), os.spawnvp, os.P_WAIT, name, args)
`)
}

// TestPosixSpawnAudit compares the audit events. orochi: the parent raises
// the os.exec event of a spawn function, whose child runs no Python code; in
// CPython the child does, and what it appends is lost with it.
func TestPosixSpawnAudit(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixSpawnPrelude+`
import sys
events = []
sys.addaudithook(lambda name, args: events.append((name, args)) if name.startswith('os.') and name != 'os.exec' else None)
env = {'A': 'B'}
true = '/usr/bin/true'
for f, args in [
        (os.posix_spawn, (true, ['true'], env)), (os.posix_spawnp, ('true', ('true',), env)),
        (os.posix_spawn, ('/nonexistent', ['x'], None)), (os.posix_spawn, (true, [5], env)),
        (os.posix_spawn, (true, ['true'], {1: 2}))]:
    events.clear()
    show(f.__name__, lambda: status(f(*args)))
    print(events)
events.clear()
print(os.spawnv(os.P_WAIT, true, ['true']), events)
def refuse(name, args):
    if name in ('os.posix_spawn', 'os.fork'):
        raise RuntimeError('refused ' + name)
sys.addaudithook(refuse)
show('posix_spawn', os.posix_spawn, true, ['true'], env)
show('spawnv', os.spawnv, os.P_WAIT, true, ['true'])
`)
}

// TestPosixSpawnFamily compares the spawn functions with those of CPython's
// os.py: their documentation, results, modes and errors, most of which are
// the child's exit status 127.
func TestPosixSpawnFamily(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixProcessPrelude+`
import inspect, warnings
warnings.simplefilter('ignore')
W = os.P_WAIT
null = os.open('/dev/null', os.O_RDWR)
for i in 0, 2:
    os.dup2(null, i)
for name in 'spawnv spawnve spawnvp spawnvpe spawnl spawnle spawnlp spawnlpe'.split():
    f = getattr(os, name)
    print(name, inspect.signature(f), repr(f.__doc__), name in os.__all__)
for name in 'P_WAIT', 'P_NOWAIT', 'P_NOWAITO':
    print(name, getattr(os, name), name in os.__all__)
S = '/bin/sh'
A = ['sh', '-c', 'exit ${XX:-3}']
env = {'XX': '5', 'PATH': '/bin'}
print(os.spawnv(W, S, A), os.spawnve(W, S, A, env), os.spawnvp(W, 'sh', A), os.spawnvpe(W, 'sh', A, env),
      os.spawnl(W, S, *A), os.spawnle(W, S, *A, env), os.spawnlp(W, 'sh', *A), os.spawnlpe(W, 'sh', *A, env))
print(os.spawnv(W, S, ['sh', '-c', 'kill -9 $$']), os.spawnv(W, S, ['sh', '-c', 'kill -TERM $$']))
print(os.spawnv(mode=W, file=S, args=A), os.spawnve(mode=W, file=S, args=A, env=env))
for mode in 1, 1.0, True:
    pid = os.spawnv(mode, S, A)
    print(type(pid), pid > 5, status(pid))
for mode in 2, 'x', None:
    show(mode, os.spawnv, mode, S, A)
for file, args in [
        (S, ()), (S, []), (S, ['']), (S, 'abc'), (S, 5), (S, [5]), (S, ['a', 5]), (S, [None]),
        ('/nonexistent', ['a']), ('', ['a']), (5, ['a']), (None, ['a']), ('/etc/passwd', ['a']),
        ('a\0b', ['a']), (S, ['a\0b']), (b'/bin/sh', [b'sh', '-c', 'exit 9'])]:
    show((file, args), os.spawnv, W, file, args)
    show((file, args), os.spawnvp, W, file, args)
    show((file, args), os.spawnve, W, file, args, env)
    show((file, args), os.spawnvpe, W, file, args, env)
for e in [None, 5, {}, {'a=b': '1'}, {'': 'x'}, {1: 2}, {'XX': 7}, {b'XX': b'8'}, [('XX', '1')], {'XX': 'a\0'}]:
    show(e, os.spawnve, W, S, A, e)
    show(e, os.spawnvpe, W, S, A, e)
show('missing', os.spawnl, W, S)
`)
	// A process that stops is still waited for.
	checkSignalProgram(t, "program", posixProcessPrelude+`
print(os.spawnv(os.P_WAIT, '/bin/sh', ['sh', '-c', '(sleep 0.3; kill -CONT $$) & kill -STOP $$; exit 6']))
`)
}

// TestPosixSpawnAtFork documents the one thing that a spawn function does
// not do: it does not call the callables of os.register_at_fork, for its
// child runs no Python code.
func TestPosixSpawnAtFork(t *testing.T) {
	src := `import os
os.register_at_fork(before=lambda: print('before'), after_in_parent=lambda: print('after'))
print(os.spawnv(os.P_WAIT, '/usr/bin/true', ['true']))
`
	want, _, _ := runCPythonFull(t, src)
	got, gotErr, _ := runOrochi(src)
	if want != "before\nafter\n0\n" || got != "0\n" || gotErr != "" {
		t.Errorf("CPython printed %q, orochi %q and %q", want, got, gotErr)
	}
}
