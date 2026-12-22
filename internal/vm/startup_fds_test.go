//go:build darwin || linux

package vm

import (
	"fmt"
	"testing"
)

// TestRuntimeDescriptorsInChildren checks that a descriptor of the Go
// runtime is not open for the file actions of posix_spawn, for the pass_fds
// of subprocess and for the functions of terminals.
func TestRuntimeDescriptorsInChildren(t *testing.T) {
	var fds []int
	for fd := range 4096 {
		if runtime_owns_fd(fd) {
			fds = append(fds, fd)
		}
	}
	if len(fds) == 0 {
		t.Fatal("the runtime has no descriptors")
	}
	for _, fd := range fds {
		out, errOut, _ := runOrochi(fmt.Sprintf(`
import os, subprocess
fd = %d
def spawn(action):
    pid = os.posix_spawn('/bin/sh', ['sh', '-c', 'exit 3'], {}, file_actions=[action])
    return os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
for f in [lambda: spawn((os.POSIX_SPAWN_DUP2, fd, 40)),
          lambda: subprocess.call(['/bin/sh', '-c', 'exit 4'], pass_fds=[fd]),
          lambda: os.tcsetpgrp(fd, 1), lambda: os.tcgetpgrp(fd), lambda: os.ttyname(fd), lambda: os.login_tty(fd)]:
    try:
        print(f())
    except OSError as e:
        print(e.errno)
print(spawn((os.POSIX_SPAWN_OPEN, fd, '/dev/null', os.O_RDONLY, 0)))
`, fd))
		if want := "9\n9\n9\n9\n9\n9\n3\n"; out != want || errOut != "" {
			t.Errorf("descriptor %d: %q and %q, want %q", fd, out, errOut, want)
		}
	}
}
