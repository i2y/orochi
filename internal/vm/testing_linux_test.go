//go:build linux

package vm

import (
	"os"
	"path/filepath"

	"github.com/i2y/orochi/internal/cpytest"
)

// nameTestProcess gives the test process the comm of the reference CPython.
//
// The tests compare orochi, which runs in the test process or in a child
// of it that runs the test binary, with the CPython process of the
// reference, and on Linux the name of a thread (_thread._get_name, and the
// "[name]" of faulthandler's dump of the threads) is the comm of the
// process: the basename of the path that execve ran, truncated to 15
// bytes. That is "vm.test" for the test binary and, for the reference,
// "python" or "python3" as the path cpytest found ends. orochi's own name
// does not matter to what the tests check, only that the same name is
// shown, so the process is named as the reference's (the kernel truncates
// the name as execve does). Writing /proc/self/comm sets the comm of the
// main thread, the one that orochi reports (threadname_linux.go).
func nameTestProcess() {
	if path, ok := cpytest.Lookup(); ok {
		os.WriteFile("/proc/self/comm", []byte(filepath.Base(path)), 0)
	}
}
