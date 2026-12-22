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

for n in ('RemoteUnwinder', 'GCMonitor', 'zstd_available', 'get_child_pids', 'is_python_process', 'get_gc_stats'):
    f = getattr(r, n)
    print(n, f.__doc__, f.__text_signature__, f.__module__)
for n in dir(r):
    v = getattr(r, n)
    if n.startswith('THREAD_STATUS'):
        print(n, v)
    if hasattr(v, 'n_fields'):
        print(n, v, v.__doc__, v.n_fields, v.n_sequence_fields, v.n_unnamed_fields, v.__match_args__, v.__flags__)
        print([getattr(v, f).__doc__ for f in v.__match_args__])
        print(v(range(v.n_fields)))
print(r.TaskInfo((1, 'n', [], [])).is_future)

def bad(f, *args, **kwds):
    try:
        print(f(*args, **kwds))
    except (TypeError, ValueError, OverflowError) as e:
        print(type(e).__name__, e)

class B:
    def __bool__(self):
        raise ValueError('bool')

for f in (r.RemoteUnwinder, r.GCMonitor, r.get_child_pids, r.is_python_process, r.get_gc_stats):
    bad(f)
    bad(f, 1, 2)
    bad(f, 'a')
    bad(f, 1 << 40)
    bad(f, 1.5)
    bad(f, 1, nothing=1)
    bad(f, pid='x')
bad(r.zstd_available, 1)
bad(r.RemoteUnwinder, 1, debug=B())
bad(r.RemoteUnwinder, 1, mode='a')
bad(r.RemoteUnwinder, 1, stats=B())
bad(r.RemoteUnwinder, 1, all_threads=True, only_active_thread=True)
bad(r.GCMonitor, 1, debug=B())
bad(r.get_child_pids, 1, recursive=B())
bad(r.get_gc_stats, 1, all_interpreters=B())
for t in (r.RemoteUnwinder, r.GCMonitor):
    try:
        t.x = 1
    except TypeError as e:
        print(e)
    try:
        class C(t): pass
    except TypeError as e:
        print(e)

# What imports it.
import asyncio.__main__ as m, asyncio.tools
print(asyncio.tools._index([]))
`)
}

// orochi is a system on which CPython cannot read another process.
func TestRemoteDebuggingUnsupported(t *testing.T) {
	const want = `RuntimeError Reading the PyRuntime section is not supported on this platform
RuntimeError Failed to read debug offsets
RuntimeError Reading the PyRuntime section is not supported on this platform
RuntimeError Reading the PyRuntime section is not supported on this platform
RuntimeError Failed to read debug offsets
RuntimeError Reading the PyRuntime section is not supported on this platform
NotImplementedError Subprocess enumeration not supported on this platform
False False
`
	got, stderr, status := runOrochi(`
import os, _remote_debugging as r
def chain(f, *args, **kwds):
    try:
        print(f(*args, **kwds))
    except Exception as e:
        while e:
            print(type(e).__name__, e)
            e = e.__cause__
chain(r.RemoteUnwinder, os.getpid())
chain(r.RemoteUnwinder, os.getpid(), debug=True)
chain(r.GCMonitor, os.getpid())
chain(r.get_gc_stats, os.getpid())
chain(r.get_child_pids, os.getpid())
print(r.is_python_process(os.getpid()), r.zstd_available())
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
