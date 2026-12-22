//go:build darwin || linux

package orochi

import (
	"runtime"
	"testing"
)

// The programs of these tests pass only what the manual pages document for
// each call, so that a sandbox that lets something through does no harm.

// TestSandboxKnownArguments checks that a sandbox refuses the flags and
// options of system calls that it does not know, where the system would take
// them, and lets the ordinary ones through.
func TestSandboxKnownArguments(t *testing.T) {
	_, rw, _ := sandboxDirs(t)
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil, map[string]string{"RW": rw}, `
import time
t('clock', lambda: time.clock_gettime(time.CLOCK_MONOTONIC) > 0)
t('clock ns', lambda: time.clock_gettime_ns(time.CLOCK_PROCESS_CPUTIME_ID) > 0)
t('resolution', lambda: time.clock_getres(time.CLOCK_REALTIME) > 0)
t('open', lambda: os.close(os.open(RW + '/f', os.O_RDWR | os.O_CREAT | os.O_TRUNC | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)))
t('open async', os.open, RW + '/f', os.O_RDONLY | os.O_ASYNC)
t('access', os.access, RW + '/f', os.R_OK | os.W_OK)
t('sysconf', lambda: os.sysconf('SC_PAGESIZE') > 0)
os.sysconf_names['MINE'] = 12345
t('sysconf unknown', os.sysconf, 'MINE')
`)
	checkLines(t, got, `
		clock: ok True
		clock ns: ok True
		resolution: ok True
		open: ok None
		open async: PermissionError 1
		access: ok True
		sysconf: ok True
		sysconf unknown: OSError 22
	`)
}

// TestSandboxKnownArgumentsLinux is TestSandboxKnownArguments for the
// functions of Linux. The strerror tells a refusal of the sandbox from one of
// the system.
func TestSandboxKnownArgumentsLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the functions of linux")
	}
	_, rw, _ := sandboxDirs(t)
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil, map[string]string{"RW": rw}, `
import shutil, time
def refused(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except PermissionError as e:
        return 'sandbox' in e.strerror
    return r
def closes(f, *args, **kwargs):
    fds = f(*args, **kwargs)
    for fd in fds if isinstance(fds, tuple) else (fds,):
        os.close(fd)
t('pipe2', closes, os.pipe2, os.O_NONBLOCK | os.O_CLOEXEC)
t('coarse clock', refused, time.clock_gettime, 5) # CLOCK_REALTIME_COARSE
with open(RW + '/f', 'w') as f:
    f.write('x')
t('copy2', lambda: shutil.copy2(RW + '/f', RW + '/g') == RW + '/g')
`)
	checkLines(t, got, `
		pipe2: ok None
		coarse clock: ok True
		copy2: ok True
	`)
}
