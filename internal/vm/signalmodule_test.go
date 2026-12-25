//go:build darwin || linux

package vm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"golang.org/x/sys/unix"
)

// The signals are the process's, so each program of the signal tests runs
// in a child process of the test binary (signalChild), and CPython runs
// the same program as python3 -P -s -B -c program; the tests compare what
// they print and how they end.

// signalModeEnv names the variable that makes the test binary a child of
// the signal tests: "program" runs the program of signalProgramEnv as -c
// does, "main" runs it through Py_BytesMain, and the other modes run the
// Go checks of signalChildModes.
const (
	signalModeEnv    = "OROCHI_SIGNAL_MODE"
	signalProgramEnv = "OROCHI_SIGNAL_PROGRAM"
)

// signalChildModes are the checks that a child runs in Go.
var signalChildModes = map[string]func(){
	"fini":    signalFiniChild,
	"runs":    signalRunsChild,
	"setting": signalSettingChild,
	"detach":  signalDetachChild,
	"queued":  signalQueuedChild,
	"taken":   signalTakenChild,
}

// signalChildCheck runs the child's work when the test binary is a child
// of the signal tests, and exits; it returns otherwise.
func signalChildCheck() {
	mode := os.Getenv(signalModeEnv)
	switch mode {
	case "":
		return
	case "program":
		signalChild(os.Getenv(signalProgramEnv))
	case "command":
		UseCSignalDefaults() // as the orochi command does
		signalChild(os.Getenv(signalProgramEnv))
	case "main":
		args := []string{"orochi", "-P", "-s", "-B", "-c", os.Getenv(signalProgramEnv)}
		os.Exit(Py_BytesMain(args, os.Stdin, os.Stdout, os.Stderr))
	default:
		signalChildModes[mode]()
	}
	os.Exit(0)
}

// signalStart starts a run as python3 -P -s -B does, with its signals
// initialized: the start-up initializes them (_PySignal_Init in
// init_interp_main); a run whose start-up does not is given them here.
func signalStart() *ThreadState {
	var config PyConfig
	PyConfig_InitPythonConfig(&config)
	config.Stdin = os.Stdin
	config.Stdout = os.Stdout
	config.Stderr = os.Stderr
	config.SafePath = 1
	config.UserSiteDirectory = 0
	config.WriteBytecode = 0
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		fmt.Fprintf(os.Stderr, "start-up: %s: %s\n", status.Func, status.ErrMsg)
		os.Exit(3)
	}
	if sighub_state(ts.interp) == nil && _PySignal_Init(ts, config.InstallSignalHandlers) < 0 {
		fmt.Fprintf(os.Stderr, "_PySignal_Init: %s\n", formatExceptionForPanic(ts))
		os.Exit(3)
	}
	return ts
}

// signalChild runs the program src in a run of this child process as
// python3 -c runs it, and exits with its status.
func signalChild(src string) {
	ts := signalStart()
	exitcode := pymain_run_command(ts, src)
	if Py_FinalizeEx(ts) < 0 {
		exitcode = 120
	}
	os.Exit(exitcode)
}

// signalEnd describes how a process ended: "exit N" or "signal NAME".
func signalEnd(err error) string {
	if err == nil {
		return "exit 0"
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return err.Error()
	}
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return "signal " + unix.SignalName(ws.Signal())
	}
	return fmt.Sprintf("exit %d", exitErr.ExitCode())
}

// signalRunMax is how long a program of the signal tests may take: one that
// waits for something that does not happen ends then.
const signalRunMax = 3 * time.Minute

// signalRun runs cmd for at most signalRunMax and returns its standard output
// and error and how it ended.
func signalRun(t *testing.T, cmd *exec.Cmd) (string, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// The processes that the program started may keep its output open.
	cmd.WaitDelay = time.Minute
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(signalRunMax):
		cmd.Process.Kill()
		<-done
		t.Fatalf("%s did not end in %v\nstdout:\n%s\nstderr:\n%s", cmd.Path, signalRunMax, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String(), signalEnd(err)
}

// signalRunChild runs a child of the test binary in mode, with program
// src, from the test t (whose name is the -test.run pattern).
func signalRunChild(t *testing.T, mode, src string) (string, string, string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(cpytest.Env(), signalModeEnv+"="+mode, signalProgramEnv+"="+src)
	return signalRun(t, cmd)
}

// checkSignalProgram runs src (after signalPrelude) with CPython and in a
// child of the test binary, and compares what they print and how they
// end. It runs them once: what a program prints must not depend on when its
// signals come (see signalPrelude). A program that ends with an exception is
// wrong itself: the two would agree without the rest of it.
func checkSignalProgram(t *testing.T, mode, src string) {
	t.Helper()
	src = signalPrelude + src
	want, wantErr, wantEnd := signalRun(t, cpytest.Command(t, "-c", src))
	if wantEnd == "exit 1" && strings.Contains(wantErr, "Traceback (most recent call last)") {
		t.Fatalf("the program fails with CPython:\n%s", wantErr)
	}
	got, gotErr, gotEnd := signalRunChild(t, mode, src)
	if gotEnd != wantEnd {
		t.Errorf("%s, want %s", gotEnd, wantEnd)
	}
	if got != want {
		t.Errorf("stdout differs:\n%s", lineDiff(got, want))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// signalPrelude is the start of the programs of the signal tests: show
// prints the result of a call, or its exception; wait_for runs Python code
// until cond() is true, or for at most limit seconds.
//
// A signal that has to find the main thread in a call that waits does not
// come after a time, but once the thread is there: the main thread calls
// begin() in the line before the call, which has a line of its own, and
// inside tells whether it is in the call. A call to a function in C is seen
// exactly: a thread gives up the GIL, and runs the handlers of signals, only
// within a call or as it returns, so what another thread, or a handler, finds
// in that line waits. In a function in Python the thread is taken to wait
// where it is found twice in a row.
//
// That the thread waits for the kernel cannot be seen, and in C a signal that
// comes just before the system call does not interrupt it. So send sends its
// signal again until the call is over, and a handler made by within does
// nothing when it runs outside of the call: it does not matter then when
// a signal comes. A program whose signal does not end the call waits until
// signalRunMax.
const signalPrelude = `import _signal as signal, posix, _thread, time, sys
def show(label, f, *args, **kw):
    try:
        r = f(*args, **kw)
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, e)
    else:
        print(label, repr(r))
def wait_for(cond, limit=60):
    t0 = time.monotonic()
    while not cond():
        if time.monotonic() - t0 > limit:
            return False
    return True
main = _thread.get_ident()
class call:
    # The call of the main thread that the others wait for: the frame that
    # makes it and its line there.
    number, frame, line = 0, None, None
def begin():
    # The next line of the caller, the main thread, is the call.
    frame = sys._getframe(1)
    call.number, call.frame, call.line = call.number + 1, frame, frame.f_lineno + 1
def inside(frame, last):
    # Whether the main thread, which is in frame, waits in the call. last is
    # a list that the caller keeps for the next look.
    if call.frame is None or call.frame.f_lineno != call.line:
        return False
    if frame is call.frame:
        return True
    before = last[:]
    last[:] = frame, frame.f_lasti
    return before == last
def when_inside(f, *args):
    # Calls f(*args) in a thread once the main thread is in the next call.
    number = call.number + 1
    def run():
        last = []
        while not (call.number == number and inside(sys._current_frames()[main], last)):
            time.sleep(0.001)
        f(*args)
    _thread.start_new_thread(run, ())
def send(f, *args):
    # Calls f(*args) in a thread once the main thread is in the next call,
    # and again until that call is over.
    def run():
        number = call.number
        while call.number == number and call.frame.f_lineno == call.line:
            f(*args)
            time.sleep(0.01)
    when_inside(run)
def within(f):
    # A handler that calls f when it runs in the call.
    last = []
    return lambda signum, frame: inside(frame, last) and f(signum, frame)
`

// TestSignalModule compares the names, constants and documentation of
// the module, its initial handlers and the errors of its functions.
func TestSignalModule(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
names = sorted(n for n in vars(signal) if not n.startswith('__'))
print(names)
print([(n, v) for n, v in vars(signal).items() if n.isupper()])
print(signal.__doc__)
for n in names:
    f = getattr(signal, n)
    if callable(f) and not isinstance(f, type):
        print(n, f.__text_signature__, repr(f.__doc__))
print(signal.ItimerError.__mro__, signal.ItimerError.__module__, signal.ItimerError.__qualname__)
print(sorted(signal.valid_signals()))
print([(i, signal.strsignal(i)) for i in range(1, signal.NSIG)])
def kind(h):
    if h is signal.default_int_handler:
        return 'int'
    if h is None:
        return None
    if h == signal.SIG_DFL:
        return 'DFL'
    if h == signal.SIG_IGN:
        return 'IGN'
    return repr(h)
print([(i, kind(signal.getsignal(i))) for i in range(1, signal.NSIG)])

show('signal0', signal.signal)
show('signal1', signal.signal, 0, signal.SIG_DFL)
show('signal2', signal.signal, signal.NSIG, signal.SIG_DFL)
show('signal3', signal.signal, signal.SIGUSR1, 5)
show('signal4', signal.signal, 'x', signal.SIG_DFL)
show('signal5', signal.signal, signal.SIGKILL, signal.SIG_IGN)
show('signal6', signal.signal, signal.SIGSTOP, signal.SIG_DFL)
show('signal7', signal.signal, 2**40, signal.SIG_DFL)
show('signal8', signal.signal, signal.SIGUSR1, None)
show('signal9', signal.signal, signal.SIGUSR1, signal.SIG_DFL, 3)
show('signal10', signal.signal, -1, signal.SIG_DFL)
show('getsignal0', signal.getsignal)
show('getsignal1', signal.getsignal, 0)
show('getsignal2', signal.getsignal, signal.NSIG)
show('getsignal3', signal.getsignal, 1.5)
show('getsignal4', signal.getsignal, signal.SIGKILL)
show('strsignal0', signal.strsignal, 0)
show('strsignal1', signal.strsignal, signal.NSIG)
show('strsignal2', signal.strsignal, 'x')
show('raise0', signal.raise_signal, -1)
show('raise1', signal.raise_signal, signal.NSIG)
show('raise2', signal.raise_signal, 0)
show('raise3', signal.raise_signal)
show('raise4', signal.raise_signal, None)
show('siginterrupt0', signal.siginterrupt, 0, 1)
show('siginterrupt1', signal.siginterrupt, signal.SIGUSR1, 1)
show('siginterrupt2', signal.siginterrupt, signal.SIGUSR1, 0)
show('siginterrupt3', signal.siginterrupt, signal.SIGKILL, 1)
show('siginterrupt4', signal.siginterrupt, signal.SIGUSR1)
show('siginterrupt5', signal.siginterrupt, signal.SIGUSR1, 'x')
show('siginterrupt6', signal.siginterrupt, signal.NSIG, 0)
show('alarm0', signal.alarm, 'x')
show('alarm1', signal.alarm)
show('alarm2', signal.alarm, 0)
show('alarm3', signal.alarm, 2**40)
show('pause0', signal.pause, 1)
show('setitimer0', signal.setitimer)
show('setitimer1', signal.setitimer, signal.ITIMER_REAL, 1, 2, 3)
show('setitimer2', signal.setitimer, 99, 1)
show('setitimer3', signal.setitimer, signal.ITIMER_REAL, 'x')
show('setitimer4', signal.setitimer, signal.ITIMER_REAL, -1)
show('setitimer5', signal.setitimer, 'x', 1)
show('setitimer6', signal.setitimer, signal.ITIMER_REAL, 1e300)
show('setitimer7', signal.setitimer, signal.ITIMER_REAL, 0, 'x')
show('setitimer8', signal.setitimer, -1, 0)
show('getitimer0', signal.getitimer, 99)
show('getitimer1', signal.getitimer, 'x')
show('getitimer2', signal.getitimer)
show('set_wakeup_fd0', signal.set_wakeup_fd)
show('set_wakeup_fd1', signal.set_wakeup_fd, 'x')
show('set_wakeup_fd2', signal.set_wakeup_fd, -1, -1)
show('set_wakeup_fd3', signal.set_wakeup_fd, -1, foo=1)
show('set_wakeup_fd4', signal.set_wakeup_fd, 9999)
show('set_wakeup_fd5', signal.set_wakeup_fd, 2**40)
show('set_wakeup_fd6', signal.set_wakeup_fd, -5)
show('set_wakeup_fd7', signal.set_wakeup_fd, fd=-1)
show('set_wakeup_fd8', signal.set_wakeup_fd, -1, warn_on_full_buffer=[])
show('pthread_kill0', signal.pthread_kill)
show('pthread_kill1', signal.pthread_kill, 'x', 0)
show('pthread_kill2', signal.pthread_kill, _thread.get_ident(), -1)
show('pthread_kill3', signal.pthread_kill, _thread.get_ident(), signal.NSIG)
show('pthread_kill4', signal.pthread_kill, _thread.get_ident(), 0)
show('pthread_kill5', signal.pthread_kill, _thread.get_ident(), 'x')
show('pthread_kill6', signal.pthread_kill, 1.5, 0)
show('pthread_sigmask0', signal.pthread_sigmask)
show('pthread_sigmask1', signal.pthread_sigmask, 99, [])
show('pthread_sigmask2', signal.pthread_sigmask, signal.SIG_BLOCK, 5)
show('pthread_sigmask3', signal.pthread_sigmask, signal.SIG_BLOCK, [0])
show('pthread_sigmask4', signal.pthread_sigmask, signal.SIG_BLOCK, [signal.NSIG])
show('pthread_sigmask5', signal.pthread_sigmask, signal.SIG_BLOCK, ['x'])
show('pthread_sigmask6', signal.pthread_sigmask, signal.SIG_BLOCK, [2**70])
show('pthread_sigmask7', signal.pthread_sigmask, signal.SIG_BLOCK, [-2**70])
show('pthread_sigmask8', signal.pthread_sigmask, signal.SIG_BLOCK, [1.5])
show('pthread_sigmask9', signal.pthread_sigmask, 'x', [])
show('pthread_sigmask10', signal.pthread_sigmask, signal.SIG_BLOCK, [-1])
show('pthread_sigmask11', signal.pthread_sigmask, signal.SIG_BLOCK, [signal.SIGUSR1, 0])
show('pthread_sigmask12', signal.pthread_sigmask, signal.SIG_BLOCK, [])
show('sigpending0', signal.sigpending, 1)
show('sigpending1', signal.sigpending)
show('sigwait0', signal.sigwait, 5)
show('sigwait1', signal.sigwait, [0])
show('sigwait2', signal.sigwait)
show('valid_signals0', signal.valid_signals, 1)
show('default_int_handler0', signal.default_int_handler)
show('default_int_handler1', signal.default_int_handler, 2, None)
show('default_int_handler2', signal.default_int_handler, 'x', None)
show('default_int_handler3', signal.default_int_handler, 2, None, 3)
print([(i, kind(signal.getsignal(i))) for i in range(1, signal.NSIG)])
`)
}

// TestSignalHandlers checks Python handlers of signals that raise_signal
// sends: their arguments, SIG_IGN, a handler that raises, the
// KeyboardInterrupt of SIGINT's default handler.
func TestSignalHandlers(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
log = []
def h(signum, frame):
    log.append((signum, type(frame).__name__, frame.f_code.co_name, frame.f_lineno > 0))
print(signal.signal(signal.SIGUSR1, h) == signal.SIG_DFL)
print(signal.getsignal(signal.SIGUSR1) is h)
signal.raise_signal(signal.SIGUSR1)
print(log)
def f():
    signal.raise_signal(signal.SIGUSR1)
    return len(log)
print(f(), log[-1])
print(signal.signal(signal.SIGALRM, h) == signal.SIG_DFL)
signal.raise_signal(signal.SIGALRM)
print(log[-1])
print(signal.signal(signal.SIGUSR1, signal.SIG_IGN) is h)
signal.raise_signal(signal.SIGUSR1)
print(len(log), signal.getsignal(signal.SIGUSR1))
print(signal.signal(signal.SIGUSR1, h) == signal.SIG_IGN)
signal.raise_signal(signal.SIGUSR1)
print(len(log))
def boom(signum, frame):
    raise ZeroDivisionError('boom %d' % signum)
signal.signal(signal.SIGUSR2, boom)
try:
    signal.raise_signal(signal.SIGUSR2)
except ZeroDivisionError as e:
    print('caught', e)
signal.signal(signal.SIGALRM, boom)
try:
    for i in range(10):
        if i == 3:
            signal.raise_signal(signal.SIGALRM)
        print('i', i)
except ZeroDivisionError as e:
    print('caught in loop', e, i)
try:
    signal.raise_signal(signal.SIGINT)
except KeyboardInterrupt as e:
    print('KeyboardInterrupt', repr(e))
for sig in (signal.SIGCHLD, signal.SIGWINCH, signal.SIGURG, signal.SIGCONT):
    signal.raise_signal(sig)
signal.signal(signal.SIGTERM, signal.SIG_IGN)
signal.raise_signal(signal.SIGTERM)
print('ignored')
def nested(signum, frame):
    log.append('nested %d' % signum)
    if signum == signal.SIGUSR1:
        signal.raise_signal(signal.SIGUSR2)
    log.append('end %d' % signum)
signal.signal(signal.SIGUSR1, nested)
signal.signal(signal.SIGUSR2, nested)
signal.raise_signal(signal.SIGUSR1)
print(log[-4:])
def replace(signum, frame):
    log.append('replace')
    signal.signal(signal.SIGUSR1, h)
signal.signal(signal.SIGUSR1, replace)
signal.raise_signal(signal.SIGUSR1)
signal.raise_signal(signal.SIGUSR1)
print(log[-2:])
print(signal.signal(signal.SIGUSR1, signal.SIG_DFL) is h, signal.getsignal(signal.SIGUSR1))
`)
}

// TestSignalDefaultAction checks the default actions of signals: the
// process dies by the signal, and SIG_IGN keeps it alive.
func TestSignalDefaultAction(t *testing.T) {
	signalChildCheck()
	t.Run("never set", func(t *testing.T) {
		signalChildCheck()
		checkSignalProgram(t, "program", `
print('before', flush=True)
signal.raise_signal(signal.SIGUSR2)
print('not reached', flush=True)
`)
	})
	t.Run("SIG_DFL", func(t *testing.T) {
		signalChildCheck()
		checkSignalProgram(t, "program", `
signal.signal(signal.SIGTERM, lambda n, f: print('handled', n, flush=True))
signal.raise_signal(signal.SIGTERM)
signal.signal(signal.SIGTERM, signal.SIG_IGN)
signal.raise_signal(signal.SIGTERM)
print('ignored', flush=True)
signal.signal(signal.SIGTERM, signal.SIG_DFL)
signal.raise_signal(signal.SIGTERM)
print('not reached', flush=True)
`)
	})
	t.Run("unblocked", func(t *testing.T) {
		signalChildCheck()
		checkSignalProgram(t, "program", `
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGALRM])
signal.raise_signal(signal.SIGALRM)
print(sorted(signal.sigpending()), flush=True)
signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGALRM])
print('not reached', flush=True)
`)
	})
}

// TestSignalMask checks pthread_sigmask, sigpending and sigwait.
func TestSignalMask(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
log = []
def h(signum, frame):
    log.append(signum)
signal.signal(signal.SIGUSR1, h)
print(sorted(signal.pthread_sigmask(signal.SIG_BLOCK, [])))
print(sorted(signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR1, signal.SIGKILL, signal.SIGSTOP])))
print(sorted(signal.pthread_sigmask(signal.SIG_BLOCK, [])))
signal.raise_signal(signal.SIGUSR1)
print(log, sorted(signal.sigpending()))
signal.raise_signal(signal.SIGUSR1)
print(sorted(signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGUSR1])))
print(log, sorted(signal.sigpending()))
signal.pthread_sigmask(signal.SIG_SETMASK, [signal.SIGUSR2, signal.SIGALRM])
print(sorted(signal.pthread_sigmask(signal.SIG_SETMASK, [])))
old = signal.pthread_sigmask(signal.SIG_BLOCK, range(1, signal.NSIG))
print(sorted(old), sorted(signal.pthread_sigmask(signal.SIG_SETMASK, old)), sorted(signal.sigpending()))

signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR2])
signal.raise_signal(signal.SIGUSR2)
print(sorted(signal.sigpending()))
print(signal.sigwait([signal.SIGUSR2, signal.SIGUSR1]))
print(sorted(signal.sigpending()))
when_inside(signal.pthread_kill, main, signal.SIGUSR2)
begin()
print(signal.sigwait([signal.SIGUSR2]))
signal.raise_signal(signal.SIGUSR2)
signal.raise_signal(signal.SIGUSR1)
print(log, sorted(signal.sigpending()))
print(signal.sigwait([signal.SIGUSR1, signal.SIGUSR2]))
print(log, sorted(signal.sigpending()))

# A blocked signal that its action ignores, and the pending signals that a
# new action discards.
sigs = (signal.SIGUSR1, signal.SIGWINCH, signal.SIGCONT, signal.SIGUSR2, signal.SIGCHLD)
signal.signal(signal.SIGUSR2, h)
signal.pthread_sigmask(signal.SIG_BLOCK, sigs)
signal.signal(signal.SIGALRM, signal.SIG_IGN)
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGALRM])
for sig in sigs + (signal.SIGALRM,):
    signal.raise_signal(sig)
print(sorted(signal.sigpending()))
for sig in sigs:
    signal.signal(sig, h)
for sig in sigs:
    signal.raise_signal(sig)
print(sorted(signal.sigpending()))
signal.signal(signal.SIGUSR1, signal.SIG_IGN)
signal.signal(signal.SIGWINCH, signal.SIG_DFL)
signal.signal(signal.SIGCONT, signal.SIG_DFL)
signal.signal(signal.SIGUSR2, signal.SIG_DFL)
print(sorted(signal.sigpending()))
signal.signal(signal.SIGUSR2, h)
signal.signal(signal.SIGCONT, h)
signal.signal(signal.SIGALRM, h)
del log[:]
signal.pthread_sigmask(signal.SIG_SETMASK, [])
print(sorted(log), sorted(signal.sigpending()))
`)
}

// TestSignalSetitimer checks setitimer, getitimer and alarm, and the
// signals of their timers.
func TestSignalSetitimer(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
print(signal.getitimer(signal.ITIMER_REAL))
def remains(d):
    # Whether d is what remains of a timer of 1000 s that began after t0.
    return 1000 - (time.monotonic() - t0) - 0.1 <= d <= 1000
t0 = time.monotonic()
print(signal.setitimer(signal.ITIMER_REAL, 1000, 5))
d, i = signal.getitimer(signal.ITIMER_REAL)
print(remains(d), i)
d, i = signal.setitimer(signal.ITIMER_REAL, 0)
print(remains(d), i)
print(signal.getitimer(signal.ITIMER_REAL))
print(signal.getitimer(signal.ITIMER_VIRTUAL), signal.getitimer(signal.ITIMER_PROF))
# The timer of a microsecond can expire before the next call stops it, and
# SIGALRM's default action would end the program then.
signal.signal(signal.SIGALRM, signal.SIG_IGN)
print(signal.setitimer(signal.ITIMER_REAL, 0.000001), signal.setitimer(signal.ITIMER_REAL, 0)[1])
got = []
signal.signal(signal.SIGALRM, lambda s, f: got.append(s))
signal.setitimer(signal.ITIMER_REAL, 0.05)
print(wait_for(lambda: got), got)
signal.setitimer(signal.ITIMER_REAL, 0.02, 0.02)
print(wait_for(lambda: len(got) >= 4))
signal.setitimer(signal.ITIMER_REAL, 0)
print(signal.alarm(0))
t0 = time.monotonic()
print(signal.alarm(1000))
d = signal.alarm(0)
print(remains(d) or remains(d + 1)) # rounded
del got[:]
signal.alarm(1)
print(wait_for(lambda: got), got)
signal.signal(signal.SIGVTALRM, lambda s, f: got.append(s))
signal.setitimer(signal.ITIMER_VIRTUAL, 0.05)
print(wait_for(lambda: signal.SIGVTALRM in got), got)
def boom(s, f):
    raise ZeroDivisionError('timer %d' % s)
signal.signal(signal.SIGALRM, boom)
try:
    signal.setitimer(signal.ITIMER_REAL, 0.05)
    wait_for(lambda: False)
except ZeroDivisionError as e:
    print('caught', e)
`)
}

// TestSignalWakeupFd checks set_wakeup_fd with a pipe, and the report of
// a write that fails.
func TestSignalWakeupFd(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
r, w = posix.pipe()
def norm(e):
    return str(e).replace(str(r), 'R').replace(str(w), 'W')
try:
    signal.set_wakeup_fd(w)
except ValueError as e:
    print('blocking', norm(e))
posix.set_blocking(w, False)
print(signal.set_wakeup_fd(w))
log = []
signal.signal(signal.SIGUSR1, lambda n, f: log.append(n))
signal.signal(signal.SIGUSR2, lambda n, f: log.append(n))
signal.raise_signal(signal.SIGUSR1)
signal.raise_signal(signal.SIGUSR2)
print(posix.read(r, 10) == bytes([signal.SIGUSR1, signal.SIGUSR2]), log)
signal.signal(signal.SIGUSR2, signal.SIG_IGN)
signal.raise_signal(signal.SIGUSR2)
signal.raise_signal(signal.SIGWINCH)
signal.raise_signal(signal.SIGUSR1)
print(posix.read(r, 10) == bytes([signal.SIGUSR1]), log)
print(signal.set_wakeup_fd(w, warn_on_full_buffer=False) == w)
try:
    while True:
        posix.write(w, b'x' * 4096)
except BlockingIOError:
    pass
signal.raise_signal(signal.SIGUSR1)
for i in range(3):
    pass
print('full, no warning', log, flush=True)
print(signal.set_wakeup_fd(w) == w)
signal.raise_signal(signal.SIGUSR1)
for i in range(3):
    pass
print('full, warned', log, flush=True)
print(signal.set_wakeup_fd(-1) == w)
print(signal.set_wakeup_fd(-1))
posix.close(r)
posix.close(w)
def other():
    try:
        signal.set_wakeup_fd(-1)
    except ValueError as e:
        print('thread', e)
    try:
        signal.signal(signal.SIGUSR1, signal.SIG_DFL)
    except ValueError as e:
        print('thread', e)
    print('thread getsignal', signal.getsignal(signal.SIGUSR2))
    done.append(1)
done = []
_thread.start_new_thread(other, ())
print(wait_for(lambda: done))
`)
}

// TestSignalInterruptMainAtExit checks that _thread.interrupt_main() in a
// finalizer that runs after the signals are finalized is reported as a race.
// orochi's finalizer runs while the modules are there, so its report has the
// source line and CPython's has none: the last line is compared.
func TestSignalInterruptMainAtExit(t *testing.T) {
	signalChildCheck()
	const src = `if 1:
    import _thread
    class Foo:
        def __del__(self):
            print(_thread.interrupt_main())
    x = Foo()
`
	last := func(s string) string {
		lines := strings.Split(strings.TrimSpace(s), "\n")
		return lines[0] + "\n" + lines[len(lines)-1]
	}
	want, wantErr, wantEnd := signalRun(t, cpytest.Command(t, "-c", src))
	got, gotErr, gotEnd := signalRunChild(t, "main", src)
	if got != want || last(gotErr) != last(wantErr) || gotEnd != wantEnd {
		t.Errorf("got %q, %q, %s, want %q, %q, %s", got, gotErr, gotEnd, want, wantErr, wantEnd)
	}
}

// TestSignalKill checks the handlers of signals that posix.kill sends the
// process, which run before kill returns.
func TestSignalKill(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
log = []
signal.signal(signal.SIGUSR1, lambda n, f: log.append(n))
posix.kill(posix.getpid(), signal.SIGUSR1)
print(log)
def boom(signum, frame):
    raise ZeroDivisionError('boom')
signal.signal(signal.SIGUSR2, boom)
try:
    posix.kill(posix.getpid(), signal.SIGUSR2)
except ZeroDivisionError as e:
    print('caught', e)
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR1])
posix.kill(posix.getpid(), signal.SIGUSR1)
print(log, sorted(signal.sigpending()))
signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGUSR1])
print(log, sorted(signal.sigpending()))
try:
    posix.kill(posix.getpid(), signal.SIGINT)
except KeyboardInterrupt as e:
    print('KeyboardInterrupt', repr(e))
signal.signal(signal.SIGUSR1, signal.SIG_IGN)
posix.kill(posix.getpid(), signal.SIGUSR1)
print('ignored', log)
print('before', flush=True)
signal.signal(signal.SIGUSR1, signal.SIG_DFL)
posix.kill(posix.getpid(), signal.SIGUSR1)
wait_for(lambda: False)
print('not reached', flush=True)
`)
}

// TestSignalKeyboardInterrupt checks the KeyboardInterrupt that SIGINT
// raises in the main thread, sent by another thread, in a loop, and
// signals that other threads send.
func TestSignalKeyboardInterrupt(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
when_inside(posix.kill, posix.getpid(), signal.SIGINT)
try:
    begin()
    while True: pass
except KeyboardInterrupt as e:
    print('loop', repr(e))
ran = []
signal.signal(signal.SIGUSR1, lambda n, f: ran.append(_thread.get_ident() == main))
_thread.start_new_thread(signal.raise_signal, (signal.SIGUSR1,))
print(wait_for(lambda: ran), ran)
_thread.start_new_thread(signal.pthread_kill, (main, signal.SIGUSR1))
print(wait_for(lambda: len(ran) == 2), ran)
def boom(n, f):
    raise KeyboardInterrupt('from a handler')
signal.signal(signal.SIGUSR2, boom)
when_inside(posix.kill, posix.getpid(), signal.SIGUSR2)
try:
    begin()
    while True: pass
except KeyboardInterrupt as e:
    print('loop', repr(e))
`)
}

// TestSignalSleep checks that a signal interrupts time.sleep in the main
// thread, as EINTR does in C: a handler that raises ends the sleep, one
// that returns lets it go on (PEP 475).
func TestSignalSleep(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
signal.signal(signal.SIGINT, within(signal.default_int_handler))
send(posix.kill, posix.getpid(), signal.SIGINT)
try:
    begin()
    time.sleep(3600)
except KeyboardInterrupt as e:
    print('sleep', repr(e))
# Signals come all the time, so a sleep that began again after each would not
# end. It takes longer until one comes in it.
got = []
signal.signal(signal.SIGUSR1, within(lambda n, f: got.append(n)))
seconds = 0.1
while not got:
    send(posix.kill, posix.getpid(), signal.SIGUSR1)
    t0 = time.monotonic()
    begin()
    time.sleep(seconds)
    if time.monotonic() - t0 < seconds:
        print('the sleep ended early')
    seconds *= 2
print(set(got))
def boom(n, f):
    raise ZeroDivisionError('alarm')
signal.signal(signal.SIGALRM, within(boom))
signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
try:
    begin()
    time.sleep(3600)
except ZeroDivisionError as e:
    print('sleep', e)
signal.setitimer(signal.ITIMER_REAL, 0)
`)
}

// TestSignalSleepThread checks that signal.pthread_kill interrupts the
// time.sleep of another thread, as EINTR does in C: the exception that
// PyThreadState_SetAsyncExc asked that thread for is raised then, and
// without one the sleep goes on.
func TestSignalSleepThread(t *testing.T) {
	g := newGILTest(t)
	if sighub_state(g.ts.interp) == nil && _PySignal_Init(g.ts, 0) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	setup := "import signal, time\nclass Stop(Exception):\n    pass\n" +
		"old = signal.signal(signal.SIGUSR1, lambda n, f: None)\nstarted = False\ncaught = slept = None\n"
	if e := g.run(g.ts, setup); e != "" {
		t.Fatal(e)
	}
	defer func() {
		if e := g.run(g.ts, "signal.signal(signal.SIGUSR1, old)\n"); e != "" {
			t.Error(e)
		}
	}()
	tstate, done := g.startThread(func(ts *ThreadState) {
		src := "started = True\nt0 = time.monotonic()\ntime.sleep(0.5)\nslept = time.monotonic() - t0\n" +
			"started = False\ntry:\n    time.sleep(120)\nexcept Stop as e:\n    caught = e\n"
		if e := g.run(ts, src); e != "" {
			t.Error(e)
		}
	})
	if e := g.run(g.ts, "while not started:\n    time.sleep(0.001)\n"); e != "" {
		t.Fatal(e)
	}
	if PyDict_SetItemString(g.ts, g.globals, "ident", PyLong_FromUnsignedLong(tstate.threadId)) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	// The signals of the first sleep do not end it.
	kill := "while started:\n    signal.pthread_kill(ident, signal.SIGUSR1)\n    time.sleep(0.05)\n"
	if e := g.run(g.ts, kill); e != "" {
		t.Fatal(e)
	}
	if e := g.run(g.ts, "assert slept >= 0.5, slept\n"); e != "" {
		t.Fatal(e)
	}
	stop := g.get("Stop")
	if n := PyThreadState_SetAsyncExc(g.ts, tstate.threadId, stop); n != 1 {
		t.Fatalf("SetAsyncExc = %d", n)
	}
	kill = "end = time.monotonic() + 60\nwhile caught is None and time.monotonic() < end:\n" +
		"    try:\n        signal.pthread_kill(ident, signal.SIGUSR1)\n    except ProcessLookupError:\n        break\n" +
		"    time.sleep(0.05)\n"
	if e := g.run(g.ts, kill); e != "" {
		t.Fatal(e)
	}
	if caught := g.get("caught"); !PyObject_TypeCheck(caught, asType(stop)) {
		t.Fatal("the signal did not interrupt the sleep of the thread")
	}
	g.wait(done)
}

// TestSignalPause checks pause, which returns when a handler has run.
func TestSignalPause(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
got = set()
signal.signal(signal.SIGUSR1, within(lambda n, f: got.add(n)))
send(posix.kill, posix.getpid(), signal.SIGUSR1)
begin()
r = signal.pause()
print(r, got)
got.clear()
signal.signal(signal.SIGALRM, within(lambda n, f: got.add(n)))
signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
while signal.SIGALRM not in got:
    # The last SIGUSR1 can come in this call.
    begin()
    r = signal.pause()
signal.setitimer(signal.ITIMER_REAL, 0)
print(r, signal.SIGALRM in got)
def boom(n, f):
    raise ZeroDivisionError('pause')
signal.signal(signal.SIGUSR2, within(boom))
try:
    while True:
        send(posix.kill, posix.getpid(), signal.SIGUSR2)
        begin()
        signal.pause()
except ZeroDivisionError as e:
    print('pause', e)
`)
}

// TestSignalInterruptMain checks _thread.interrupt_main, which trips a
// signal as if it came.
func TestSignalInterruptMain(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
when_inside(_thread.interrupt_main)
try:
    begin()
    while True: pass
except KeyboardInterrupt as e:
    print('interrupted', repr(e))
got = []
signal.signal(signal.SIGUSR1, lambda n, f: got.append(n))
_thread.start_new_thread(_thread.interrupt_main, (signal.SIGUSR1,))
print(wait_for(lambda: got), got)
signal.signal(signal.SIGUSR1, signal.SIG_IGN)
_thread.interrupt_main(signal.SIGUSR1)
signal.signal(signal.SIGUSR1, signal.SIG_DFL)
_thread.interrupt_main(signal.SIGUSR1)
# It has tripped before the call returned.
for i in range(1000):
    pass
show('range', _thread.interrupt_main, 0)
show('range', _thread.interrupt_main, signal.NSIG)
print('end')
`)
}

// TestSignalSiginfo checks what the system has of sigwaitinfo,
// sigtimedwait, struct_siginfo and pidfd_send_signal (linux), and the
// warning of an invalid signal number in a set.
func TestSignalSiginfo(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
print(hasattr(signal, 'sigwaitinfo'), hasattr(signal, 'sigtimedwait'), hasattr(signal, 'struct_siginfo'), hasattr(signal, 'pidfd_send_signal'))
if hasattr(signal, 'sigtimedwait'):
    st = signal.struct_siginfo
    print(st.__name__, st.__module__, st.n_sequence_fields, st.n_fields, repr(st.__doc__))
    print([(n, getattr(st, n).__doc__) for n in ('si_signo', 'si_code', 'si_errno', 'si_pid', 'si_uid', 'si_status', 'si_band')])
    signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR1])
    print(signal.sigtimedwait([signal.SIGUSR1], 0))
    print(signal.sigtimedwait([signal.SIGUSR1], 0.05))
    signal.raise_signal(signal.SIGUSR1)
    info = signal.sigtimedwait([signal.SIGUSR1], 1)
    # si_band is 0, or on linux the bytes of si_pid and si_uid (a union).
    band = info.si_band and (info.si_band & 0xffffffff == posix.getpid(), info.si_band >> 32 == posix.getuid())
    print(type(info).__name__, info[0], info.si_signo, info.si_code, info.si_pid == posix.getpid(), info.si_uid == posix.getuid(), info.si_status, info.si_errno, band, len(info))
    signal.raise_signal(signal.SIGUSR1)
    info = signal.sigwaitinfo([signal.SIGUSR1])
    print(info.si_signo, info.si_code)
    signal.pthread_kill(_thread.get_ident(), signal.SIGUSR1)
    info = signal.sigwaitinfo([signal.SIGUSR1])
    print(info.si_code, info.si_errno, info.si_pid == posix.getpid(), info.si_uid == posix.getuid(), info.si_status)
    own = lambda i: (i.si_code, i.si_errno, i.si_pid == posix.getpid(), i.si_uid == posix.getuid(), i.si_status, i.si_band & 0xffffffff == posix.getpid())
    def pending():
        return wait_for(lambda: signal.SIGUSR1 in signal.sigpending())
    def kill(signum):
        posix.kill(posix.getpid(), signum)
    posix.kill(posix.getpid(), signal.SIGUSR1)
    print(own(signal.sigwaitinfo([signal.SIGUSR1])))
    fd = posix.open('/proc/%d' % posix.getpid(), posix.O_RDONLY)
    signal.pidfd_send_signal(fd, signal.SIGUSR1)
    print(own(signal.sigwaitinfo([signal.SIGUSR1])))
    when_inside(kill, signal.SIGUSR1)
    begin()
    info = signal.sigwaitinfo([signal.SIGUSR1])
    print(own(info))
    # A signal of another process is not this one's, and the first of two
    # pending ones counts.
    other = 'kill -USR1 %d' % posix.getpid()
    posix.system(other)
    print(pending(), signal.sigwaitinfo([signal.SIGUSR1]).si_pid == posix.getpid())
    posix.system(other)
    print(pending())
    posix.kill(posix.getpid(), signal.SIGUSR1)
    print(signal.sigwaitinfo([signal.SIGUSR1]).si_pid == posix.getpid())
    posix.kill(posix.getpid(), signal.SIGUSR1)
    posix.system(other)
    # The other one has time to take the place of the first. It may also come
    # only later: no wait after this one is for SIGUSR1.
    time.sleep(0.05)
    print(own(signal.sigwaitinfo([signal.SIGUSR1])))
    signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGTERM])
    show('sigtimedwait0', signal.sigtimedwait, [signal.SIGUSR1], -1)
    show('sigtimedwait1', signal.sigtimedwait, [signal.SIGUSR1], 'x')
    show('sigtimedwait2', signal.sigtimedwait, [signal.SIGUSR1])
    show('sigtimedwait3', signal.sigtimedwait, 5, 0)
    show('sigwaitinfo0', signal.sigwaitinfo, [0])
    show('sigwaitinfo1', signal.sigwaitinfo)
    got = set()
    signal.signal(signal.SIGUSR2, within(lambda n, f: got.add(n)))
    seconds = 0.1
    info = None
    # It returns a struct without a signal when its time passes in the handler.
    while not got or info is not None:
        send(kill, signal.SIGUSR2)
        begin()
        info = signal.sigtimedwait([signal.SIGTERM], seconds)
        seconds *= 2
    print(info, got)
    def boom(n, f):
        raise ZeroDivisionError('waiting')
    signal.signal(signal.SIGUSR2, within(boom))
    send(kill, signal.SIGUSR2)
    try:
        begin()
        signal.sigwaitinfo([signal.SIGTERM])
    except ZeroDivisionError as e:
        print('interrupted', e)
    show('pidfd0', signal.pidfd_send_signal, -1, 0)
    show('pidfd1', signal.pidfd_send_signal, 0, 0, 1)
    show('pidfd2', signal.pidfd_send_signal)
    show('pidfd3', signal.pidfd_send_signal, 0, 0, None, 0, 5)
    signal.signal(signal.SIGUSR1, signal.SIG_IGN)
    signal.pthread_sigmask(signal.SIG_SETMASK, [])
old = signal.pthread_sigmask(signal.SIG_BLOCK, range(1, signal.NSIG))
print(sorted(signal.pthread_sigmask(signal.SIG_SETMASK, old)))
`)
}

// TestSignalStartup checks the handlers that the start-up installs
// (Py_BytesMain, as python3 -c): SIGINT's default_int_handler, SIGPIPE
// and SIGXFSZ ignored.
func TestSignalStartup(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "main", `
print(signal.getsignal(signal.SIGINT) is signal.default_int_handler, signal.getsignal(signal.SIGPIPE), signal.getsignal(signal.SIGXFSZ))
try:
    signal.raise_signal(signal.SIGINT)
except KeyboardInterrupt as e:
    print('KeyboardInterrupt', repr(e))
`)
}

// TestSignalFini checks that _PySignal_Fini gives the signals with Python
// handlers their default actions back in the command: the child dies by
// SIGUSR1 after the finalization. (TestHostSigintNotify of package orochi
// checks a program that embeds orochi.)
func TestSignalFini(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "fini", "")
	want := "handled [30]\nSIG_DFL\n"
	if unix.SIGUSR1 != 30 {
		want = fmt.Sprintf("handled [%d]\nSIG_DFL\n", unix.SIGUSR1)
	}
	if out != want || errOut != "" || end != "signal SIGUSR1" {
		t.Errorf("got %q, %q, %s; want %q, \"\", signal SIGUSR1", out, errOut, end, want)
	}
}

// signalFiniChild sets a handler of SIGUSR1, finalizes the run, then
// sends itself SIGUSR1.
func signalFiniChild() {
	UseCSignalDefaults()
	ts := signalStart()
	src := "import _signal as s, posix\ngot = []\ns.signal(s.SIGUSR1, lambda n, f: got.append(n))\nposix.kill(posix.getpid(), s.SIGUSR1)\nwhile not got: pass\nprint('handled', got, flush=True)\n"
	if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
		os.Exit(1)
	}
	// The finalization calls _PySignal_Fini; when it does not yet, the
	// run's signals are finalized here.
	if sighub_state(ts.interp) != nil {
		_PySignal_Fini(ts)
	}
	Py_FinalizeEx(ts)
	if PyOS_getsig(int(unix.SIGUSR1)) == SIG_DFL {
		fmt.Println("SIG_DFL")
	} else {
		fmt.Println("not SIG_DFL")
	}
	unix.Kill(unix.Getpid(), unix.SIGUSR1)
	time.Sleep(time.Minute)
	fmt.Println("still alive")
}

// TestSignalRuns checks two runs of a process: a signal reaches both, and
// the finalization of one leaves the other its handler.
func TestSignalRuns(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "runs", "")
	want := "a [1]\nb [1]\nb [1, 1] handler\nSIG_DFL\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalRunsChild runs two runs in this process, each with a handler of
// SIGUSR1, sends SIGUSR1, finalizes the first and sends it again.
func signalRunsChild() {
	run := func(ts *ThreadState, src string) {
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			os.Exit(1)
		}
	}
	handler := "import _signal as s\ngot = []\ns.signal(s.SIGUSR1, lambda n, f: got.append(1))\n"
	// pthread_sigmask checks the signals after it changes the mask.
	show := "s.pthread_sigmask(s.SIG_BLOCK, [])\nprint(%q, got, flush=True)\n"
	a := signalStart()
	run(a, handler)
	b := signalStart()
	run(b, handler)
	if err := _PyOS_Kill(unix.Getpid(), int(unix.SIGUSR1)); err != nil {
		fmt.Println(err)
	}
	run(a, fmt.Sprintf(show, "a"))
	run(b, fmt.Sprintf(show, "b"))
	if sighub_state(a.interp) != nil {
		_PySignal_Fini(a)
	}
	Py_FinalizeEx(a)
	if err := _PyOS_Kill(unix.Getpid(), int(unix.SIGUSR1)); err != nil {
		fmt.Println(err)
	}
	h := "other"
	if PyOS_getsig(int(unix.SIGUSR1)) == signal_handler {
		h = "handler"
	}
	run(b, fmt.Sprintf(strings.TrimSuffix(show, ", flush=True)\n")+", %q, flush=True)\n", "b", h))
	if sighub_state(b.interp) != nil {
		_PySignal_Fini(b)
	}
	Py_FinalizeEx(b)
	if PyOS_getsig(int(unix.SIGUSR1)) == SIG_DFL {
		fmt.Println("SIG_DFL")
	}
}

// TestSignalSetAsRunEnds: a run that ends gives a signal back that no run
// handles any more, but not one whose action another run has just set and
// whose handler it is about to set, as signal.signal does one after the other.
func TestSignalSetAsRunEnds(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "setting", "")
	want := "true\nfalse\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalSettingChild ends a run between the two halves of the signal.signal
// of another, and then that one.
func signalSettingChild() {
	a, b := signalStart(), signalStart()
	PyOS_setsig(a, int(unix.SIGUSR1), signal_handler)
	for _, ts := range []*ThreadState{b, a} {
		if sighub_state(ts.interp) != nil {
			_PySignal_Fini(ts)
		}
		Py_FinalizeEx(ts)
		fmt.Println(PyOS_getsig(int(unix.SIGUSR1)) == signal_handler)
	}
}

// TestSignalKillActionTakenAway: os.kill of the process returns once the Go
// function that is the action of the signal has returned, also when the
// function first gives the signal another action, as the handler of a fatal
// signal does (faulthandler): the program must not go on, and perhaps end
// with status 0, while the report is written.
func TestSignalKillActionTakenAway(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "taken", "")
	want := "<nil> true\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalTakenChild sends itself a signal whose Go function takes the action
// away before the sender begins to wait for the signal.
func signalTakenChild() {
	sig := int(unix.SIGUSR2)
	taken := make(chan struct{})
	var ended atomic.Bool
	var ts ThreadState
	sighub_setaction(&ts, sig, sighub_sigaction{disp: sig_chandler, fn: func(sig int, _ siginfo_t) {
		var ts ThreadState
		sighub_setaction(&ts, sig, sighub_sigaction{disp: SIG_IGN})
		close(taken)
		time.Sleep(100 * time.Millisecond)
		ended.Store(true)
	}})
	err := sighub_kill(sig, true, func() error {
		err := unix.Kill(unix.Getpid(), unix.SIGUSR2)
		<-taken
		return err
	})
	fmt.Println(err, ended.Load())
}

// TestSignalWhileDetached checks what the public API's Thread.Detach relies
// on: a signal that arrives while the main thread is detached (the thread
// state saved with PyEval_SaveThread, as a host function that blocks in Go
// does) runs its Python handler after PyEval_RestoreThread, at the next
// eval breaker check, which is when the call returns to Python code. The
// handler does not run in the detached region (no Python code can), and a
// handler that raises makes the call that was detached raise.
func TestSignalWhileDetached(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "detach", "")
	want := "['before', 'handler', 'after']\nKeyboardInterrupt ['handler raises'] False\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalDetachChild defines detached_kill, a function of the main thread
// that detaches, sends the process SIGUSR1, waits until the hub has tripped
// the signal (so that it is pending when the thread attaches again) and
// attaches again; and runs programs that call it.
func signalDetachChild() {
	ts := signalStart()
	ml := &PyMethodDef{MlName: "detached_kill", MlFlags: METH_NOARGS,
		MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
			state := sighub_state(ts.interp)
			if state == nil {
				fmt.Println("no signal state")
				os.Exit(1)
			}
			trips := state.trips.Load()
			saved := PyEval_SaveThread(ts)
			if err := _PyOS_Kill(unix.Getpid(), int(unix.SIGUSR1)); err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
			deadline := time.Now().Add(time.Minute)
			for state.trips.Load() == trips {
				if time.Now().After(deadline) {
					fmt.Println("the signal was never tripped")
					os.Exit(1)
				}
				time.Sleep(time.Millisecond)
			}
			PyEval_RestoreThread(saved)
			return Py_None
		})}
	main := PyImport_AddModule(ts, "__main__")
	if main.IsNULL() {
		fmt.Println(formatExceptionForPanic(ts))
		os.Exit(1)
	}
	globals := PyModule_GetDict(ts, main)
	if PyDict_SetItemString(ts, globals, ml.MlName, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
		fmt.Println(formatExceptionForPanic(ts))
		os.Exit(1)
	}
	run := func(src string) {
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			os.Exit(1)
		}
	}
	run(`import _signal as s
log = []
s.signal(s.SIGUSR1, lambda n, f: log.append('handler'))
log.append('before')
detached_kill()
log.append('after')
print(log, flush=True)
`)
	run(`log = []
def boom(n, f):
    log.append('handler raises')
    raise KeyboardInterrupt
s.signal(s.SIGUSR1, boom)
reached = False
raised = None
try:
    detached_kill()
    reached = True
except KeyboardInterrupt:
    raised = 'KeyboardInterrupt'
print(raised, log, reached, flush=True)
`)
	Py_FinalizeEx(ts)
}

// TestSignalBeforeQueuedCallbacks checks that the handlers of the signals
// that posix.kill sends the process are not run inside the finalizers and
// weak reference callbacks that Go's collector queued since the last
// eval-breaker check: a handler gets the frame of the code that called
// kill, and kill raises its exception, as in CPython, where reference
// counting ran those callbacks when the objects died, before the signal.
// Run inside a callback (at the eval-breaker check of its RESUME), the
// handler's exception ended the callback and was reported as unraisable;
// TestSignalKill failed so when Go queued the callback of a module lock of
// importlib just before a kill.
func TestSignalBeforeQueuedCallbacks(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "queued", "")
	want := "caught boom\n" +
		"[('handler', '<module>')] 1 1\n" +
		"KeyboardInterrupt\n" +
		"[] 1 1\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalQueuedChild defines kill_queued(d, r, signum), which queues d, an
// object with a __del__, and the list of the weak references of r, as
// Go's finalizer and cleanup queue them when Go finds the objects
// unreachable, and then calls posix.kill(posix.getpid(), signum), with no
// eval-breaker check between; it sends SIGUSR2, whose handler raises,
// and SIGINT.
func signalQueuedChild() {
	ts := signalStart()
	run := func(src string) {
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			os.Exit(1)
		}
	}
	posix := PyImport_ImportModule(ts, "posix")
	if posix.IsNULL() {
		fmt.Println(formatExceptionForPanic(ts))
		os.Exit(1)
	}
	ml := &PyMethodDef{MlName: "kill_queued", MlFlags: METH_FASTCALL,
		MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value {
			d, r := args[0], args[1]
			signum := PyLong_AsLong(ts, args[2])
			// Go's finalizer runs once; it has run.
			runtime.SetFinalizer(d.O, nil)
			finalizerEnqueue(interpreterWeakPointer(ts.interp), d.O, math.MaxUint64-1)
			weakrefListCleanup(_PyWeakref_CAST(r).wrList)
			return os_kill_impl(ts, posix, unix.Getpid(), int(signum))
		})}
	main := PyImport_AddModule(ts, "__main__")
	if main.IsNULL() {
		fmt.Println(formatExceptionForPanic(ts))
		os.Exit(1)
	}
	globals := PyModule_GetDict(ts, main)
	if PyDict_SetItemString(ts, globals, ml.MlName, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
		fmt.Println(formatExceptionForPanic(ts))
		os.Exit(1)
	}
	run(`import _signal as signal, _weakref
class W:
    pass
class D:
    def __del__(self):
        log.append('__del__')
def boom(n, f):
    log.append(('handler', f.f_code.co_name))
    raise ZeroDivisionError('boom')
signal.signal(signal.SIGUSR2, boom)
log = []
o = W()
r = _weakref.ref(o, lambda r: log.append('callback'))
try:
    kill_queued(D(), r, signal.SIGUSR2)
except ZeroDivisionError as e:
    print('caught', e)
for i in range(3):
    pass
print([x for x in log if x not in ('__del__', 'callback')], log.count('__del__'), log.count('callback'), flush=True)
log = []
o = W()
r = _weakref.ref(o, lambda r: log.append('callback'))
try:
    kill_queued(D(), r, signal.SIGINT)
except KeyboardInterrupt:
    print('KeyboardInterrupt')
for i in range(3):
    pass
print([x for x in log if x not in ('__del__', 'callback')], log.count('__del__'), log.count('callback'), flush=True)
`)
	Py_FinalizeEx(ts)
}

// TestSignalNativeThreadID checks that _thread.get_native_id() tells a
// thread from the others, and from those of other processes.
func TestSignalNativeThreadID(t *testing.T) {
	signalChildCheck()
	const src = `import _thread, os, sys
ids = [_thread.get_native_id()]
done = _thread.allocate_lock()
done.acquire()
def f():
    ids.append(_thread.get_native_id())
    done.release()
for i in range(2):
    _thread.start_new_thread(f, ())
    done.acquire()
print(ids[0] == _thread.get_native_id(), len(set(ids)))
print(ids, file=sys.stderr)
if sys.platform == 'linux':
    print(ids[0] == os.getpid())
`
	want, _, _ := signalRun(t, cpytest.Command(t, "-c", src))
	seen := map[string]bool{}
	for range 2 {
		got, ids, _ := signalRunChild(t, "program", src)
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		for _, id := range strings.Split(strings.Trim(ids, "[]\n"), ", ") {
			if seen[id] {
				t.Errorf("two threads of two processes have the native identifier %s", id)
			}
			seen[id] = true
		}
	}
}

// TestSignalProfile checks the handlers of SIGPROF, which Go's runtime
// keeps for its profiler: the timer of ITIMER_PROF and os.kill call them.
func TestSignalProfile(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
calls = []
def handler(n, f):
    calls.append((n, f is not None))
print(signal.signal(signal.SIGPROF, handler) is signal.SIG_DFL)
signal.setitimer(signal.ITIMER_PROF, 0.01, 0.01)
print(wait_for(lambda: len(calls) >= 3), set(calls) == {(signal.SIGPROF, True)})
print(signal.setitimer(signal.ITIMER_PROF, 0)[1] > 0, signal.getitimer(signal.ITIMER_PROF))
del calls[:]
posix.kill(posix.getpid(), signal.SIGPROF)
print(calls)
signal.raise_signal(signal.SIGPROF)
print(calls)
del calls[:]
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGPROF])
posix.kill(posix.getpid(), signal.SIGPROF)
print(calls, signal.sigpending() == {signal.SIGPROF})
signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGPROF])
print(calls, signal.sigpending())
del calls[:]
print(signal.signal(signal.SIGPROF, signal.SIG_IGN) is handler)
posix.kill(posix.getpid(), signal.SIGPROF)
print(calls)
signal.signal(signal.SIGPROF, handler)
posix.kill(posix.getpid(), signal.SIGPROF)
print(calls, signal.getsignal(signal.SIGPROF) is handler)
def boom(n, f):
    raise ZeroDivisionError('profile')
signal.signal(signal.SIGPROF, within(boom))
send(posix.kill, posix.getpid(), signal.SIGPROF)
try:
    begin()
    time.sleep(3600)
except ZeroDivisionError as e:
    print(e)
`)
}

// TestSignalInheritedMask compares a program that starts with signals
// blocked, one of them pending: its mask, what it gets when it unblocks
// them, and the default action of one after that. Go's runtime unblocks
// some signals before orochi runs (see the top of signalmodule_unix.go);
// these are not among them.
func TestSignalInheritedMask(t *testing.T) {
	signalChildCheck()
	perl := posixExecPerl(t)
	const start = `use POSIX ();
my $set = POSIX::SigSet->new(POSIX::SIGUSR1(), POSIX::SIGUSR2(), POSIX::SIGALRM());
POSIX::sigprocmask(POSIX::SIG_BLOCK(), $set) or die;
kill 'USR1', $$;
exec {$ARGV[0]} @ARGV or die;
`
	const src = signalPrelude + `
names = {signal.SIGUSR1: 'USR1', signal.SIGUSR2: 'USR2', signal.SIGALRM: 'ALRM'}
def blocked():
    return [names.get(s, s) for s in sorted(signal.pthread_sigmask(signal.SIG_BLOCK, []))]
print(sorted(blocked()))
print(wait_for(lambda: signal.SIGUSR1 in signal.sigpending()))
got = []
for s in signal.SIGUSR1, signal.SIGUSR2:
    signal.signal(s, lambda s, f: got.append(names[s]))
posix.kill(posix.getpid(), signal.SIGUSR2)
print(got, len(signal.sigpending()))
signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGUSR1, signal.SIGUSR2])
print(wait_for(lambda: len(got) == 2), sorted(got), blocked())
posix.kill(posix.getpid(), signal.SIGALRM)
print([names[s] for s in signal.sigpending()], flush=True)
signal.sigwait([signal.SIGALRM])
signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGALRM])
print(blocked(), flush=True)
posix.kill(posix.getpid(), signal.SIGALRM)
time.sleep(60)
print('alive')
`
	run := func(cmd *exec.Cmd) string {
		cmd.Args = append([]string{perl, "-e", start, cmd.Path}, cmd.Args[1:]...)
		cmd.Path = perl
		stdout, stderr, end := signalRun(t, cmd)
		return stdout + stderr + end
	}
	want := run(cpytest.Command(t, "-c", src))
	cmd := cpytest.Child(t, os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(cpytest.Env(), signalModeEnv+"=command", signalProgramEnv+"="+src)
	if got := run(cmd); got != want {
		t.Errorf("output differs:\n%s", lineDiff(got, want))
	}
}

// TestSignalThreadMask compares the masks of threads: which thread takes a
// signal that is sent to the process or to a thread, what is pending for
// which thread, sigwait in a thread, and the mask of a new thread and of a
// child. The two systems differ in what is pending for the process.
func TestSignalThreadMask(t *testing.T) {
	signalChildCheck()
	const head = `import _signal, os, signal, subprocess, sys, threading, time
S, S2 = signal.SIGUSR1, signal.SIGUSR2
got = []
signal.signal(S, lambda s, f: got.append(s))
def mask():
    return S in signal.pthread_sigmask(signal.SIG_BLOCK, [])
def pending():
    return S in signal.sigpending()
def wait(cond):
    end = time.monotonic() + 60
    while not cond():
        if time.monotonic() > end:
            return False
        time.sleep(0.001)
    return True
def took():
    # The handler runs.
    r = wait(lambda: got)
    got.clear()
    return r
def has_taken():
    # Whether the handler has run, for a signal that has come already.
    r = bool(got)
    got.clear()
    return r
class T(threading.Thread):
    # A thread that runs the functions that call gives it.
    def __init__(self):
        super().__init__(daemon=True)
        self.todo = threading.Semaphore(0)
        self.done = threading.Semaphore(0)
        self.start()
    def run(self):
        while True:
            self.todo.acquire()
            if self.f is None:
                return
            self.r = self.f()
            self.done.release()
    def begin(self, f):
        self.f, self.r = f, None
        self.todo.release()
    def end(self):
        self.done.acquire()
        return self.r
    def call(self, f):
        self.begin(f)
        return self.end()
    def stop(self):
        self.f = None
        self.todo.release()
        self.join()
def kill():
    os.kill(os.getpid(), S)
def block():
    return S in signal.pthread_sigmask(signal.SIG_BLOCK, [S])
def unblock():
    return S in signal.pthread_sigmask(signal.SIG_UNBLOCK, [S])
def sigwait():
    signals = [S]
    return _signal.sigwait(signals) == S # in C, unlike signal.sigwait
def in_sigwait(t):
    frame = sys._current_frames()[t.ident]
    return frame.f_code is sigwait.__code__ and frame.f_lineno == frame.f_code.co_firstlineno + 2
def begin_sigwait(t):
    # Returns when t waits in sigwait.
    t.begin(sigwait)
    wait(lambda: in_sigwait(t))
def end_sigwait(t, send):
    # Sends S until the sigwait of t, which does not block it, returns. A
    # signal that comes just before its system call calls the handler.
    while True:
        send()
        wait(lambda: got or t.r is not None)
        if t.r is not None:
            return t.end()
        got.clear()
`
	t.Run("take", func(t *testing.T) {
		checkSignalProgram(t, "program", head+`t = T()
print('the mask is the thread\'s', t.call(lambda: signal.pthread_sigmask(signal.SIG_BLOCK, signal.valid_signals())), mask(), t.call(mask))
kill()
print('main takes it', took(), pending(), t.call(pending))
t.call(lambda: signal.pthread_kill(t.ident, S))
print('sent to the thread', pending(), t.call(pending), got)
kill()
print('main takes another', took(), t.call(pending))
print('the thread unblocks it', t.call(unblock), t.call(pending), took())
print('raise in the thread', t.call(block), t.call(lambda: signal.raise_signal(S)), pending(), t.call(pending), got)
t.stop()
time.sleep(0.05)
print('gone with the thread', pending(), got)

print('a thread starts with the mask of its creator', block())
t, u = T(), T()
print(t.call(mask), u.call(mask))
print('its own from then on', t.call(unblock), mask(), t.call(mask), u.call(mask))
kill()
print('the thread that does not block it takes it', took(), pending())
t.stop()
kill()
print('all block it', pending(), u.call(pending), got)
print('a thread takes it', u.call(lambda: signal.sigwait([S]) == S), pending(), u.call(pending))
kill()
kill()
print('pending', pending(), u.call(pending), got)
print('a thread unblocks it', u.call(unblock), has_taken(), pending())
print('both unblock', unblock(), u.call(mask))

# A thread waits for a signal that main does not block.
begin_sigwait(u)
kill()
print('main before the wait', took(), u.done.acquire(timeout=0.05))
print('sent to the wait', end_sigwait(u, lambda: signal.pthread_kill(u.ident, S)), got)
block()
begin_sigwait(u)
print('the wait', end_sigwait(u, kill), got)
u.call(block)
begin_sigwait(u)
signal.pthread_kill(threading.main_thread().ident, S)
print('sent to main', pending())
signal.pthread_kill(u.ident, S)
print('sent to the wait', u.end(), pending(), u.call(pending))
print('main unblocks', unblock(), took(), pending())

# Another process sends the signal: a wait of main ends at once when the
# other threads block it, and goes on when main blocks it.
def outside():
    last = []
    while not inside(sys._current_frames()[main], last):
        time.sleep(0.001)
    return subprocess.run(['/bin/sh', '-c', 'kill -USR1 %d' % os.getpid()]).returncode
class Stop(Exception):
    pass
def stop(s, f):
    raise Stop
signal.signal(S, within(stop))
u.call(block)
# In C the handler of a signal that comes just before the system call of the
# sleep runs after it: once more then, with a longer sleep.
seconds, result = 5, None
while result is None:
    u.begin(outside)
    start = time.monotonic()
    try:
        begin()
        time.sleep(seconds)
    except Stop:
        if time.monotonic() - start < seconds:
            result = 'stopped'
    code = u.end()
    seconds *= 2
print('from outside, main takes it', result, code)
signal.signal(S, lambda s, f: got.append(s))
def main_sleeps(after):
    # Sleeps until the signal has come in the sleep, which it does not end.
    seconds = 0.5
    while True:
        u.begin(outside)
        start = time.monotonic()
        begin()
        time.sleep(seconds)
        r = 'slept' if time.monotonic() - start >= seconds else 'woke'
        came = u.r is not None
        code = u.end()
        if came:
            return r, code
        after()
        seconds *= 2
block()
print('from outside, all block it', main_sleeps(lambda: signal.sigwait([S])), wait(pending), got)
print('a thread unblocks it', u.call(unblock), has_taken(), pending())
print('from outside, a thread takes it', main_sleeps(took), took(), pending())
unblock()

# A child starts with the mask of the thread that starts it.
def child(name):
    p = subprocess.run(['/bin/sh', '-c', 'kill -%s $$; echo blocked' % name], stdout=subprocess.PIPE)
    return p.stdout, p.returncode
signal.pthread_sigmask(signal.SIG_BLOCK, [S2])
print('children', child('USR1'), child('USR2'), u.call(lambda: (child('USR1'), child('USR2'))))
u.stop()
print('end', got, pending())
`)
	})
	t.Run("wait", func(t *testing.T) {
		checkSignalProgram(t, "program", head+`block()
t, u = T(), T()
def taken():
    # Whether u, which waits, takes a signal that was sent to another thread:
    # on darwin it does.
    if sys.platform == 'darwin':
        return u.done.acquire(timeout=60)
    wait(lambda: in_sigwait(u))
    return u.done.acquire(timeout=0.1)
signal.pthread_kill(main, S)
u.begin(sigwait)
r = taken()
print('sent to main, a thread waits: taken', r, 'pending', pending(), t.call(pending))
if not r:
    signal.pthread_kill(u.ident, S)
    u.end()
    signal.sigwait([S])
print(pending(), got)
signal.pthread_kill(t.ident, S)
u.begin(sigwait)
r = taken()
print('sent to a thread, another waits: taken', r, 'pending', pending(), t.call(pending))
if not r:
    signal.pthread_kill(u.ident, S)
    u.end()
    t.call(sigwait)
signal.pthread_kill(t.ident, S)
print('sent to a thread, main: pending', pending(), t.call(pending))
print(t.call(sigwait), pending())
# process and thread pending at once
kill()
signal.pthread_kill(t.ident, S)
print('both', pending(), t.call(pending), u.call(pending), t.call(sigwait), pending(), t.call(pending), u.call(pending))
if pending():
    print(signal.sigwait([S]) == S, pending(), t.call(pending))
if t.call(pending):
    print('t', t.call(sigwait))
# the thread that has it pending unblocks it, main sends to the process
kill()
print('t unblocks', t.call(unblock), pending(), t.call(pending), len(got))
time.sleep(0.05)
print(pending(), len(got))
got.clear()
kill()
wait(lambda: got)
time.sleep(0.05)
print('again', pending(), len(got))
# a process signal is pending; its thread ends
got.clear()
t.call(block)
while pending():
    signal.sigwait([S])
kill()
t.stop(); u.stop()
print('threads ended', pending(), len(got))
print('unblocked by main', unblock(), pending(), took())
`)
	})
}

// TestFinalizerQueueSignal: a signal that arrives while the finalizers or
// the callbacks of weak references run has its handler called before the
// next one of them, from the frame of the program. Called from the next one,
// which reports the exceptions of its own code and goes on, the handler's
// exception would not reach the program.
func TestFinalizerQueueSignal(t *testing.T) {
	g := newGILTest(t)
	if sighub_state(g.ts.interp) == nil && _PySignal_Init(g.ts, 1) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	fs, gcstate := &g.ts.interp.fin, &g.ts.interp.gc
	functions := []*PyMethodDef{
		// No bytecode of its own runs the handler, as for a signal that
		// arrives between two finalizers.
		{MlName: "interrupt", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, self, arg Value) Value {
			PyErr_SetInterrupt(ts.interp)
			return Py_None
		})},
		{MlName: "finalizers", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
			wi := interpreterWeakPointer(ts.interp)
			finalizerEnqueue(wi, g.get("a").O, 1)
			fs.enqueue(ts.interp, finQueued{seq: 2, action: func(ts *ThreadState) { PyErr_SetInterrupt(ts.interp) }})
			finalizerEnqueue(wi, g.get("b").O, 3)
			finalizerEnqueue(wi, g.get("c").O, 4)
			return Py_None
		})},
		{MlName: "callbacks", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
			gcstate.weakrefMu.Lock()
			for _, name := range []string{"r1", "r2", "r3", "r4"} {
				gcstate.weakrefPending = append(gcstate.weakrefPending, _PyWeakref_CAST(g.get(name)).wrList)
			}
			gcstate.weakrefMu.Unlock()
			_Py_ScheduleGC(ts)
			return Py_None
		})},
	}
	for _, def := range functions {
		if PyDict_SetItemString(g.ts, g.globals, def.MlName, PyCFunction_NewEx(def, NULL, NULL)) < 0 {
			t.Fatal(formatExceptionForPanic(g.ts))
		}
	}
	if err := g.run(g.ts, `
import _signal, _weakref
def handler(s, f):
    raise ValueError
_signal.signal(_signal.SIGINT, handler)
class A:
    def __init__(self, n): self.n = n
    def __del__(self): log.append(self.n)
class C: pass
a, b, c = A(1), A(2), A(3)
o1, o2, o3, o4 = C(), C(), C(), C()
r1 = _weakref.ref(o1, lambda r: log.append(1))
r2 = _weakref.ref(o2, interrupt)
r3 = _weakref.ref(o3, lambda r: log.append(2))
r4 = _weakref.ref(o4, lambda r: log.append(3))
results = []
for fill in finalizers, callbacks:
    log = []
    try:
        fill()
        for i in range(100):
            pass
        raised = False
    except ValueError:
        raised = True
    for i in range(100):
        pass
    results.append((raised, log))
`); err != "" {
		t.Fatal(err)
	}
	if got, want := reprOf(t, g.ts, g.get("results")), "[(True, [1, 2, 3]), (True, [1, 2, 3])]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestSignalElementIter checks that a signal's handler interrupts the walk
// of iter() and itertext() over an ElementTree that has no match and never
// ends in practice, as each element is twice in the next one.
func TestSignalElementIter(t *testing.T) {
	signalChildCheck()
	got, gotErr, end := signalRunChild(t, "main", signalPrelude+`
import _elementtree
e = _elementtree.Element('a')
for i in range(60):
    p = _elementtree.Element('a')
    p.append(e)
    p.append(e)
    e = p
def handler(*args): raise TimeoutError('interrupted')
signal.signal(signal.SIGALRM, within(handler))
signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
for i in e.iter('b'), e.itertext():
    try:
        begin()
        print(next(i))
    except TimeoutError as error:
        print('walk', error)
`)
	if want := "walk interrupted\nwalk interrupted\n"; got != want || gotErr != "" || end != "exit 0" {
		t.Errorf("%s, stdout:\n%s\nstderr:\n%s", end, got, gotErr)
	}
}
