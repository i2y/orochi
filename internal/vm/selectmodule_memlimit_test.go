//go:build darwin || linux

package vm

import (
	"runtime"
	"testing"
)

// TestEventListMemoryLimit asks a kqueue or an epoll object for more events
// than the memory limit has room for: the list is not made.
func TestEventListMemoryLimit(t *testing.T) {
	runtime.GC()
	prev := PyMem_SetMemoryLimit(noMemoryLimit)
	t.Cleanup(func() { PyMem_SetMemoryLimit(prev) })
	PyMem_SetMemoryLimit(PyMem_GetMemoryInUse() + 64<<20)
	stdout, stderr, status := runOrochi(`
import select
if hasattr(select, 'kqueue'):
    q = select.kqueue()
    poll = lambda n: q.control(None, n, 0)
else:
    q = select.epoll()
    poll = lambda n: q.poll(0, n)
print(poll(8))
try:
    print(poll(1 << 23))
except MemoryError:
    print('MemoryError')
print(poll(8))
`)
	if stdout != "[]\nMemoryError\n[]\n" || stderr != "" || status != 0 {
		t.Errorf("status %d\nstdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
}
