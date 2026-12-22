//go:build darwin || linux

package vm

import "testing"

// TestModuleConstants compares every integer constant of the modules
// that take them from the headers of the C library and of the kernel, name
// and value, with CPython 3.15. On linux, a CPython that was built with headers
// newer than those of glibc 2.39 and Linux 6.8, which orochi's linux
// modules follow (fcntlmodule_linux.go), has more names. orochi's posix has
// the constants of os.spawnv, which os takes from it
// (posixmodule_spawn_unix.go).
func TestModuleConstants(t *testing.T) {
	checkSameAsCPython(t, `
import errno, fcntl, mmap, posix, resource, select, stat, termios
import _signal, _socket
for m in (errno, fcntl, mmap, posix, resource, select, stat, termios, _signal, _socket):
    for name in sorted(dir(m)):
        value = getattr(m, name)
        if m is posix and name in ('P_NOWAIT', 'P_NOWAITO', 'P_WAIT'):
            continue
        if isinstance(value, int) and not name.startswith('__'):
            print(m.__name__, name, repr(value))
`)
}
