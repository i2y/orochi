//go:build darwin || linux

package vm

import (
	"os"
	"runtime"
	"testing"
)

// TestSyslogModule compares the module with CPython's. No message reaches
// the log: the mask lets none of them pass.
func TestSyslogModule(t *testing.T) {
	if runtime.GOOS == "darwin" {
		// The mask that a process starts with is the C library's.
		checkChildSameAsCPython(t, "import syslog\nprint([syslog.setlogmask(n) for n in (0, 7, 0, 8, -1, 0, 1 << 32, 1)])\n")
	}
	checkSameAsCPython(t, `
import syslog, sys
print({k: v for k, v in vars(syslog).items() if k.isupper() and k.startswith("LOG_") and isinstance(v, int)})
print(sorted(vars(syslog).keys() - {"__file__"}), syslog.__doc__)
for f in "openlog", "closelog", "syslog", "setlogmask", "LOG_MASK", "LOG_UPTO":
    f = getattr(syslog, f)
    print(f.__doc__, f.__text_signature__)
for p in 0, 1, 7, 8, 30, 31, 32, 33, 62, 63, 64, 1 << 40:
    print(p, syslog.LOG_MASK(p), syslog.LOG_UPTO(p))
syslog.setlogmask(syslog.LOG_MASK(0))
print(syslog.setlogmask(0))

events = []
def hook(event, args):
    if event.startswith("syslog."):
        events.append((event, args))
sys.addaudithook(hook)
sys.argv = ["/a/b/prog"]
def call(f, *args, **kwargs):
    try:
        print(f.__name__, args, kwargs, f(*args, **kwargs))
    except Exception as e:
        print(f.__name__, args, kwargs, type(e), e)
for args in ((), (1,), ("a", "b"), (1, 2), (1, b"x"), ("a\0b",), (1 << 40, "x"), (1, 2, 3), ("m",), (7, "m"), (7, "\ud800")):
    call(syslog.syslog, *args)
call(syslog.closelog)
call(syslog.closelog)
call(syslog.closelog, 1)
for args in ((), ("i",), ("i", 1), ("i", 1, 8), ("i", 1, 8, 1), (1,), (None,), ("\ud800",), ("i\0j",), ("i", "x"), ("i", 1, 1 << 70)):
    call(syslog.openlog, *args)
for argv in [], [1], [""], ["x"], ["/"], None, ["\ud800"]:
    sys.argv = argv
    call(syslog.openlog)
call(syslog.openlog, facility=syslog.LOG_MAIL)
call(syslog.openlog, logoption=syslog.LOG_PID, ident="z")
call(syslog.openlog, x=1)
for f in syslog.setlogmask, syslog.LOG_MASK, syslog.LOG_UPTO:
    for arg in "1", 1.5, 1 << 70:
        call(f, arg)
syslog.closelog()
print(events)

import _interpreters
def sub(code):
    i = _interpreters.create()
    print(_interpreters.exec(i, "import syslog\ntry:\n    " + code + "\n    print('ok')\nexcept RuntimeError as e:\n    print(e)"))
    _interpreters.destroy(i)
sub("syslog.openlog()"); sub("syslog.closelog()"); sub("syslog.syslog('x')")
syslog.openlog("i")
sub("syslog.syslog('x')")
syslog.closelog()
`)
}

// TestSyslogNoArguments checks openlog() in a Go program that was started
// with no arguments, not even its name.
func TestSyslogNoArguments(t *testing.T) {
	args := os.Args
	defer func() { os.Args = args }()
	os.Args = nil
	out, errs, _ := runOrochi("import sys, syslog; del sys.argv; syslog.openlog(); syslog.closelog(); print('ok')")
	if out != "ok\n" {
		t.Errorf("got %q\n%s", out, errs)
	}
}
