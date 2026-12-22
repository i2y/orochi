//go:build darwin || linux

package vm

import (
	"fmt"
	"testing"
)

// TestRuntimeDescriptorsInChildren checks that a descriptor of the Go
// runtime is not open for the pass_fds of subprocess.
func TestRuntimeDescriptorsInChildren(t *testing.T) {
	var fds []int
	for fd := range 1024 {
		if runtime_owns_fd(fd) {
			fds = append(fds, fd)
		}
	}
	if len(fds) == 0 {
		t.Fatal("the runtime has no descriptors")
	}
	for _, fd := range fds {
		out, errOut, _ := runOrochi(fmt.Sprintf(`
import subprocess
try:
    print(subprocess.call(['/bin/sh', '-c', 'exit 4'], pass_fds=[%d]))
except OSError as e:
    print(e.errno)
`, fd))
		if want := "9\n"; out != want || errOut != "" {
			t.Errorf("descriptor %d: %q and %q, want %q", fd, out, errOut, want)
		}
	}
}
