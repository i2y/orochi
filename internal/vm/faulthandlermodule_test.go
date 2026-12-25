//go:build darwin || linux

package vm

// Tests of the faulthandler module (faulthandlermodule.go) that run a
// program with orochi and with CPython 3.15 (checkSameAsCPython) and
// compare what they print: the dumps of the traceback of the threads
// (_Py_DumpTracebackThreads, dump_traceback of traceback_dump.go), the
// errors of the arguments, the watchdog thread of dump_traceback_later and
// the handlers of register(). The dumps go to temporary files that the
// program reads back, with the thread identifiers (which are addresses in
// CPython) and the names of the main thread (the process's on Linux)
// taken out. Fatal signals end the process: Lib/test/test_faulthandler.py,
// run as a program, tests them.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// faulthandlerPrelude defines show(label), which prints what the program
// dumped into the file f, and tryit(label, fn, *args, **kwargs), which
// prints the result or the exception of a call. wait_for() returns once
// cond() is true, or after a minute, and written() once a dump is complete in
// f, which ends with the outermost frame of a thread.
const faulthandlerPrelude = `
import faulthandler, os, re, signal, sys, tempfile, threading, time

f = tempfile.TemporaryFile("w+")

def show(label):
    f.flush()
    f.seek(0)
    out = f.read()
    f.seek(0)
    f.truncate()
    out = re.sub(r"0x[0-9a-f]+", "0xTID", out)
    out = re.sub(r'File "[^"]*/(threading\.py)"', r'File "\1"', out)
    out = re.sub(r"(Current thread 0xTID) \[[^\]]*\]", r"\1", out)
    print(label, "=>")
    print(out, end="")

def wait_for(cond):
    end = time.monotonic() + 60
    while not cond() and time.monotonic() < end:
        time.sleep(0.001)
def written():
    wait_for(lambda: re.search(rb" in (<module>|_bootstrap)\n\Z", os.pread(f.fileno(), 1000000, 0)))

def tryit(label, fn, *args, **kwargs):
    try:
        print(label, "->", repr(fn(*args, **kwargs)))
    except BaseException as e:
        print(label, type(e).__name__, e)
`

func TestFaulthandlerDumpTraceback(t *testing.T) {
	checkSameAsCPython(t, faulthandlerPrelude+`
def c():
    faulthandler.dump_traceback(f, all_threads=False)
class K:
    def m(self):
        c()
    @classmethod
    def cm(cls):
        return (lambda: K().m())()
def gen():
    yield K.cm()
for _ in gen():
    pass
show("nested")

faulthandler.dump_traceback(f.fileno(), False)
show("fd")
faulthandler.dump_traceback(file=f)
show("all threads")
sys.stderr = f
faulthandler.dump_traceback()
faulthandler.dump_traceback(all_threads=False)
sys.stderr = sys.__stderr__
show("sys.stderr")

def g():
    faulthandler.dump_traceback(f, all_threads=False)
g.__code__ = g.__code__.replace(co_name='fé€\U0001f600\x01\n')
g()
show("escaped name")
g.__code__ = g.__code__.replace(co_name='x' * 600)
g()
show("long name")
g.__code__ = g.__code__.replace(co_name='a' * 499 + '€')
g()
show("name at the limit")
exec(compile("faulthandler.dump_traceback(f, all_threads=False)", "a\nb\tcé.py", "exec"))
show("escaped file name")

def deep(n):
    if n:
        deep(n - 1)
    else:
        faulthandler.dump_traceback(f, all_threads=False)
deep(150)
show("deep")
`)
}

func TestFaulthandlerThreads(t *testing.T) {
	checkSameAsCPython(t, faulthandlerPrelude+`
import _thread
import linecache
def waits(thread, line):
    # Returns once the thread waits in a line of the source.
    def there():
        frame = sys._current_frames().get(thread)
        return frame and linecache.getline(frame.f_code.co_filename, frame.f_lineno).strip() == line
    wait_for(there)
stop = threading.Event()
def worker():
    stop.wait()
w = threading.Thread(target=worker, name="w1")
w.start()
waits(w.ident, "waiter.acquire()")
faulthandler.dump_traceback(f)
show("threading")
faulthandler.dump_traceback(f, all_threads=False)
show("current only")

lock = _thread.allocate_lock()
lock.acquire()
def raw():
    _thread.set_name("raw-thread")
    lock.acquire()
waits_at = raw.__code__.co_firstlineno + 2
ident = _thread.start_new_thread(raw, ())
def there():
    frame = sys._current_frames().get(ident)
    return frame and frame.f_code is raw.__code__ and frame.f_lineno == waits_at
wait_for(there)
faulthandler.dump_traceback(f)
show("raw thread")
lock.release()
stop.set()
w.join()
# The threads are gone.
wait_for(lambda: not _thread._count())
faulthandler.dump_traceback(f)
show("after")
`)
}

func TestFaulthandlerArguments(t *testing.T) {
	checkSameAsCPython(t, faulthandlerPrelude+`
sys.stderr = f
for i, (args, kw) in enumerate([((1, 2, 3), {}), ((), {"x": 1}), (("a",), {}), ((-1,), {}),
                 ((f, "x"), {}), ((object(),), {}), ((10**20,), {}),
                 ((f,), {"file": f}), ((), {"all_threads": "x"})]):
    tryit("dump_traceback case %d" % i, faulthandler.dump_traceback, *args, **kw)
import warnings
with warnings.catch_warnings():
    warnings.simplefilter("error")
    tryit("bool fd", faulthandler.dump_traceback, True)

for fn in ("enable", "disable", "is_enabled", "dump_traceback", "dump_c_stack",
           "dump_traceback_later", "cancel_dump_traceback_later", "register",
           "unregister", "_sigsegv", "_fatal_error_c_thread",
           "_sigabrt", "_sigfpe", "_stack_overflow"):
    o = getattr(faulthandler, fn)
    print(fn, repr(o.__doc__), o.__text_signature__, o.__module__, type(o).__name__)
print(faulthandler.__doc__, faulthandler.__name__)
print(sorted(n for n in dir(faulthandler) if not n.startswith("__")))

class Bad:
    def fileno(self): return "x"
class Bad2:
    def fileno(self): return -1
class Bad3:
    def fileno(self): raise OSError("nope")
for b in (Bad(), Bad2(), Bad3()):
    tryit("fileno", faulthandler.dump_traceback, b)
tryit("file is str", faulthandler.enable, "x")
tryit("negative fd", faulthandler.enable, -5)
tryit("too many", faulthandler.enable, 1, 2, 3, 4)
tryit("dump_c_stack too many", faulthandler.dump_c_stack, 1, 2)
tryit("unregister type", faulthandler.unregister, "x")
tryit("unregister kw", faulthandler.unregister, signum=1)

saved = sys.stderr
f.seek(0)
f.truncate()
sys.stderr = None
for label, fn in (("enable", faulthandler.enable), ("dump_traceback", faulthandler.dump_traceback),
                  ("later", lambda: faulthandler.dump_traceback_later(1e-3)),
                  ("register", lambda: faulthandler.register(signal.SIGUSR1)),
                  ("dump_c_stack", faulthandler.dump_c_stack)):
    tryit("stderr None " + label, fn)
del sys.stderr
tryit("no stderr enable", faulthandler.enable)
tryit("no stderr dump", faulthandler.dump_traceback)
sys.stderr = sys.__stderr__
f.close()
`)
}

func TestFaulthandlerEnable(t *testing.T) {
	checkSameAsCPython(t, faulthandlerPrelude+`
print(faulthandler.is_enabled(), faulthandler.disable())
tryit("enable", faulthandler.enable, f)
print(faulthandler.is_enabled())
tryit("enable again", faulthandler.enable, f, False, False)
tryit("disable", faulthandler.disable)
print(faulthandler.is_enabled())
tryit("disable again", faulthandler.disable)
tryit("keywords", faulthandler.enable, all_threads=0, c_stack=0, file=f)
print(faulthandler.is_enabled())
faulthandler.disable()
tryit("fd", faulthandler.enable, f.fileno())
faulthandler.disable()
tryit("dump_c_stack", faulthandler.dump_c_stack, f)
f.flush()
f.seek(0)
print(f.read().splitlines()[0])
`)
}

func TestFaulthandlerDumpTracebackLater(t *testing.T) {
	if faulthandlerRace {
		t.Skip("the watchdog thread reads the frames of running threads without the GIL")
	}
	checkSameAsCPython(t, faulthandlerPrelude+`
def func():
    faulthandler.dump_traceback_later(0.2, file=f)
    # In a line of its own, which the dump names, until the dump is complete.
    while not os.pread(fd, 100000, 0).endswith(b"<module>\n") and time.monotonic() < end: time.sleep(0.05)
fd, end = f.fileno(), time.monotonic() + 60
func()
faulthandler.cancel_dump_traceback_later() # waits until the dump is complete
show("later")

def repeated():
    faulthandler.dump_traceback_later(0.3, repeat=True, file=f)
    wait_for(lambda: os.pread(fd, 1000000, 0).count(b"Timeout") >= 2)
    faulthandler.cancel_dump_traceback_later()
repeated()
f.flush()
f.seek(0)
out = f.read()
print("repeated at least twice:", out.count("Timeout (0:00:00.300000)!\n") >= 2)
f.seek(0)
f.truncate()

def cancelled(cancel):
    # Makes a dump for after a time, and cancels it before that time is over.
    seconds = 0.2
    while True:
        t0 = time.monotonic()
        faulthandler.dump_traceback_later(seconds, file=f)
        cancel()
        if time.monotonic() - t0 < seconds:
            return seconds
        faulthandler.cancel_dump_traceback_later()
        f.seek(0)
        f.truncate()
        seconds *= 2
time.sleep(2 * cancelled(faulthandler.cancel_dump_traceback_later))
show("cancelled")
faulthandler.cancel_dump_traceback_later()

# a second call cancels the first
def second():
    faulthandler.dump_traceback_later(3600, file=f)
time.sleep(2 * cancelled(second))
show("before the second")
faulthandler.dump_traceback_later(0.5, file=f)
end = time.monotonic() + 60
while not os.pread(fd, 100000, 0).endswith(b"<module>\n") and time.monotonic() < end: time.sleep(0.05)
faulthandler.cancel_dump_traceback_later()
show("second")

tryit("0", faulthandler.dump_traceback_later, 0)
tryit("-1", faulthandler.dump_traceback_later, -1)
tryit("huge", faulthandler.dump_traceback_later, 1e30)
tryit("str", faulthandler.dump_traceback_later, "x")
tryit("none", faulthandler.dump_traceback_later)
tryit("timeout too small", faulthandler.dump_traceback_later, 1e-9, file=f)
faulthandler.cancel_dump_traceback_later()
for secs in (3661.5, 86400, 0.25, 3600):
    faulthandler.dump_traceback_later(secs, file=f)
    faulthandler.cancel_dump_traceback_later()
tryit("cancel", faulthandler.cancel_dump_traceback_later)
`)
}

func TestFaulthandlerRegister(t *testing.T) {
	checkSameAsCPython(t, faulthandlerPrelude+`
def handler(sig, frame):
    print("python handler", sig)

for sig in (signal.SIGUSR1, signal.SIGSEGV, signal.SIGABRT, signal.SIGFPE, 0, 1000, -1):
    tryit("register %s" % sig, faulthandler.register, sig, file=f)
print("unregister registered", faulthandler.unregister(signal.SIGUSR1))
print("unregister again", faulthandler.unregister(signal.SIGUSR1))
tryit("unregister segv", faulthandler.unregister, signal.SIGSEGV)
tryit("unregister range", faulthandler.unregister, 1000)

faulthandler.register(signal.SIGUSR1, file=f, all_threads=False)
os.kill(os.getpid(), signal.SIGUSR1)
show("current thread")
faulthandler.register(signal.SIGUSR1, file=f, all_threads=True)
os.kill(os.getpid(), signal.SIGUSR1)
show("all threads")
faulthandler.unregister(signal.SIGUSR1)

signal.signal(signal.SIGUSR2, handler)
faulthandler.register(signal.SIGUSR2, file=f, chain=True)
os.kill(os.getpid(), signal.SIGUSR2)
written()
show("chain")
faulthandler.register(signal.SIGUSR2, file=f, chain=False)
os.kill(os.getpid(), signal.SIGUSR2)
written()
show("no chain")
faulthandler.unregister(signal.SIGUSR2)
print(signal.getsignal(signal.SIGUSR2) is handler)

# from a thread, while the main thread waits for it
main = threading.get_ident()
def thread_kill():
    wait_for(lambda: sys._current_frames()[main].f_code.co_name == "join")
    os.kill(os.getpid(), signal.SIGUSR1)
faulthandler.register(signal.SIGUSR1, file=f, all_threads=False)
t = threading.Thread(target=thread_kill)
t.start()
t.join()
written()
f.flush()
f.seek(0)
out = f.read()
print(out.startswith("Stack (most recent call first):\n"), out.count("File "))
faulthandler.unregister(signal.SIGUSR1)
`)
}

// faulthandlerCrashPrograms are programs that end the process with a fatal
// signal that faulthandler reports. goPanic marks those where orochi's
// process ends by a Go panic, which prints the Go stack after the report
// (see the top of faulthandlermodule.go), with exit status 2.
var faulthandlerCrashPrograms = []struct {
	name     string
	src      string
	signal   syscall.Signal // the signal that ends CPython's process
	goPanic  bool
	noCStack bool // the report has no C stack (not written by a signal handler)
	anySig   bool // CPython's process is killed by a signal that varies
}{
	{name: "sigsegv", src: "import faulthandler\nfaulthandler.enable()\nfaulthandler._sigsegv()\n",
		signal: syscall.SIGSEGV},
	{name: "sigsegv_release_gil", src: "import faulthandler\nfaulthandler.enable()\nfaulthandler._sigsegv(True)\n",
		signal: syscall.SIGSEGV},
	{name: "sigabrt", src: "import faulthandler\nfaulthandler.enable()\nfaulthandler._sigabrt()\n",
		signal: syscall.SIGABRT},
	{name: "sigfpe", src: "import faulthandler\nfaulthandler.enable()\nfaulthandler._sigfpe()\n",
		signal: syscall.SIGFPE},
	{name: "raise_sigbus", src: "import faulthandler, signal\nfaulthandler.enable()\nsignal.raise_signal(signal.SIGBUS)\n",
		signal: syscall.SIGBUS},
	{name: "raise_sigill", src: "import faulthandler, signal\nfaulthandler.enable()\nsignal.raise_signal(signal.SIGILL)\n",
		signal: syscall.SIGILL},
	{name: "kill_sigsegv", src: "import faulthandler, os, signal\nfaulthandler.enable()\nos.kill(os.getpid(), signal.SIGSEGV)\n",
		signal: syscall.SIGSEGV},
	{name: "kill_sigabrt", src: "import faulthandler, os, signal\nfaulthandler.enable()\nos.kill(os.getpid(), signal.SIGABRT)\n",
		signal: syscall.SIGABRT},
	{name: "thread", src: "import faulthandler, threading\nfaulthandler.enable()\n" +
		"def f():\n    faulthandler._sigsegv()\n" +
		"t = threading.Thread(target=f, name='crash')\nt.start()\nt.join()\n",
		signal: syscall.SIGSEGV},
	{name: "single_thread", src: "import faulthandler\nfaulthandler.enable(all_threads=False)\nfaulthandler._sigsegv()\n",
		signal: syscall.SIGSEGV},
	{name: "no_c_stack", src: "import faulthandler\nfaulthandler.enable(c_stack=False)\nfaulthandler._sigsegv()\n",
		signal: syscall.SIGSEGV},
	{name: "extension_modules", src: "import faulthandler, math, signal, sys\nfaulthandler.enable(c_stack=False)\n" +
		"for n in 'math.foo', 'mathx', 'q.r', '', 'time.':\n    sys.modules[n] = math\nsignal.raise_signal(signal.SIGABRT)\n",
		signal: syscall.SIGABRT, noCStack: true},
	{name: "extension_modules_names", src: "import faulthandler, math, signal, sys\nfaulthandler.enable(c_stack=False)\n" +
		"sys.stdlib_module_names = frozenset(['ma', 'math.f', 3, 'sys', 'builtins'])\n" +
		"for n in 'math.f', 'math.f.g', 'math.fg', 'ma.':\n    sys.modules[n] = math\nsignal.raise_signal(signal.SIGABRT)\n",
		signal: syscall.SIGABRT, noCStack: true},
	{name: "fatal_error_c_thread", src: "import faulthandler\nfaulthandler.enable()\nfaulthandler._fatal_error_c_thread()\n",
		signal: syscall.SIGABRT, noCStack: true, anySig: true},
	// The collection runs the callbacks of importlib for the locks of the
	// imported modules, one of which could be in the report otherwise.
	{name: "dump_traceback_later_exit", src: "import faulthandler, gc, time\ngc.collect()\nfaulthandler.dump_traceback_later(0.2, exit=True); time.sleep(60)\n",
		signal: 0, noCStack: true},
}

// faulthandlerReport takes the report of faulthandler out of the standard
// error of a crashed process: from "Fatal Python error" (or "Timeout") to
// the C stack trace, the thread identifiers replaced.
func faulthandlerReport(stderr string) (report, rest string) {
	start := strings.Index(stderr, "Fatal Python error")
	if start < 0 {
		start = strings.Index(stderr, "Timeout (")
	}
	if start < 0 {
		return "", stderr
	}
	stderr = stderr[start:]
	end := len(stderr)
	if i := strings.Index(stderr, "\nCurrent thread's C stack trace"); i >= 0 {
		end = i
		rest = stderr[i:]
	}
	report = regexp.MustCompile("0x[0-9a-f]+").ReplaceAllString(stderr[:end], "0xTID")
	report = regexp.MustCompile(`(thread 0xTID) \[[^\]]*\]`).ReplaceAllString(report, "$1")
	report = regexp.MustCompile(`File "[^"]*/(threading\.py)"`).ReplaceAllString(report, `File "$1"`)
	return report, rest
}

// TestFaulthandlerCrashChild runs the program that
// TestFaulthandlerCrash gives it in the environment, in a process that the
// program ends.
func TestFaulthandlerCrashChild(t *testing.T) {
	src := os.Getenv("OROCHI_FAULTHANDLER_CHILD")
	if src == "" {
		t.Skip("run by TestFaulthandlerCrash")
	}
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src}, os.Stdin, os.Stdout, os.Stderr)
	os.Exit(status)
}

// TestFaulthandlerCrash checks what faulthandler writes when a program
// ends with a fatal signal or with dump_traceback_later(exit=True), and how
// the process ends, against CPython: the same report, the process killed
// by the same signal.
func TestFaulthandlerCrash(t *testing.T) {
	python := cpython(t)
	for _, c := range faulthandlerCrashPrograms {
		t.Run(c.name, func(t *testing.T) {
			if faulthandlerRace && c.name == "dump_traceback_later_exit" {
				t.Skip("the watchdog thread reads the frames of running threads without the GIL")
			}
			run := func(cmd *exec.Cmd) (string, *os.ProcessState) {
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				if cmd.Env == nil {
					cmd.Env = cpytest.Env()
				}
				err := cmd.Run()
				var exitErr *exec.ExitError
				if err == nil || !errors.As(err, &exitErr) {
					t.Fatalf("%v: %v", cmd.Args[0], err)
				}
				return stderr.String(), exitErr.ProcessState
			}
			wantErr, wantState := run(cpytest.Child(t, python, "-P", "-s", "-B", "-c", c.src))
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestFaulthandlerCrashChild$")
			cmd.Env = append(os.Environ(), "OROCHI_FAULTHANDLER_CHILD="+c.src)
			gotErr, gotState := run(cmd)

			want, _ := faulthandlerReport(wantErr)
			got, rest := faulthandlerReport(gotErr)
			if got == "" || got != want {
				t.Errorf("report differs:\n%s", lineDiff(got, want))
			}
			if !c.noCStack && !c.goPanic && !strings.Contains(c.name, "no_c_stack") {
				if !strings.HasPrefix(rest, "\nCurrent thread's C stack trace (most recent call first):\n  <cannot get C stack on this system>\n") {
					t.Errorf("C stack: %q", rest)
				}
			}
			wsStatus := func(s *os.ProcessState) (syscall.Signal, int) {
				ws := s.Sys().(syscall.WaitStatus)
				if ws.Signaled() {
					return ws.Signal(), -1
				}
				return 0, ws.ExitStatus()
			}
			wantSig, wantExit := wsStatus(wantState)
			gotSig, gotExit := wsStatus(gotState)
			switch {
			case c.goPanic:
				if gotExit != 2 || !strings.Contains(gotErr, "panic: runtime error: invalid memory address") {
					t.Errorf("exit status %d, signal %v, want a Go panic", gotExit, gotSig)
				}
			case c.anySig:
				if gotSig == 0 {
					t.Errorf("not killed by a signal: status %d", gotExit)
				}
			case gotSig != wantSig || gotExit != wantExit:
				t.Errorf("ended by signal %v, status %d; CPython by signal %v, status %d",
					gotSig, gotExit, wantSig, wantExit)
			}
		})
	}
}
