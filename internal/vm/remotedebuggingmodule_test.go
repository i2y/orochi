package vm

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// The names, the types and the argument errors of _remote_debugging are
// CPython's. What needs another process is in TestRemoteDebuggingUnsupported.
func TestRemoteDebuggingModuleSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import _remote_debugging as r

print([n for n in dir(r) if n[0] != '_'])
f = r.RemoteUnwinder
print(f, f.__doc__, f.__text_signature__, f.__module__)
for n in dir(r):
    v = getattr(r, n)
    if hasattr(v, 'n_fields'):
        print(n, v, v.__doc__, v.n_fields, v.n_sequence_fields, v.n_unnamed_fields, v.__match_args__, v.__flags__)
        print([getattr(v, f).__doc__ for f in v.__match_args__])
        print(v(range(v.n_fields)))

def bad(f, *args, **kwds):
    try:
        print(f(*args, **kwds))
    except (TypeError, ValueError, OverflowError) as e:
        print(type(e).__name__, e)

class B:
    def __bool__(self):
        raise ValueError('bool')

bad(f)
bad(f, 1, 2)
bad(f, 'a')
bad(f, 1 << 40)
bad(f, 1.5)
bad(f, 1, nothing=1)
bad(f, pid='x')
for n in ('all_threads', 'only_active_thread', 'debug'):
    bad(f, 1, **{n: B()})
bad(f, 1, all_threads=True, only_active_thread=True)

# What imports it.
import asyncio.__main__ as m, asyncio.tools
print(asyncio.tools._index([]))
`)
}

// orochi cannot read another process.
func TestRemoteDebuggingUnsupported(t *testing.T) {
	const want = `RuntimeError Reading the PyRuntime section is not supported on this platform
RuntimeError Failed to get Python runtime address
RuntimeError Reading the PyRuntime section is not supported on this platform
`
	got, stderr, status := runOrochi(`
import os, _remote_debugging as r
for debug in (False, True):
    try:
        r.RemoteUnwinder(os.getpid(), debug=debug)
    except Exception as e:
        while e:
            print(type(e).__name__, e)
            e = e.__cause__
`)
	if got != want || stderr != "" || status != 0 {
		t.Errorf("exit status %d, stderr %q, stdout:\n%s", status, stderr, lineDiff(got, want))
	}
}

// python -m asyncio runs what awaits at its prompt.
func TestAsyncioREPL(t *testing.T) {
	var stdout, stderr strings.Builder
	status := py_BytesMain([]string{"orochi", "-m", "asyncio"},
		strings.NewReader("await asyncio.sleep(0, 'slept')\nx = await asyncio.sleep(0, 5)\nx + 1\n"), &stdout, &stderr, cpytest.Env())
	if status != 0 || !strings.Contains(stdout.String(), "'slept'") || !strings.Contains(stdout.String(), "6") {
		t.Errorf("exit status %d, stdout %q, stderr %q", status, stdout.String(), stderr.String())
	}
}
