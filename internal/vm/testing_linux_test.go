//go:build linux

package vm

import "os"

// nameTestProcess gives the test process the comm "python".
//
// The tests compare orochi, which runs in the test process or in a child
// of it that runs the test binary, with the CPython process of the
// reference, and on Linux the name of a thread (_thread._get_name, and the
// "[name]" of faulthandler's dump of the threads) is the comm of the
// process, the basename of its executable: "python" for the reference,
// "vm.test" for the test binary. orochi's own name does not matter to what
// the tests check, only that the same name is shown, so the process is
// named as the reference's. Writing /proc/self/comm sets the comm of the
// main thread, the one that orochi reports (threadname_linux.go).
func nameTestProcess() {
	os.WriteFile("/proc/self/comm", []byte("python"), 0)
}
