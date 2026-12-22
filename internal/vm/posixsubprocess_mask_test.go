//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestEmbeddedSignalMask checks that the programs that Python code starts in
// a Go program with orochi block the signals that the Go program inherited
// blocked, as the children of a C program with CPython do.
func TestEmbeddedSignalMask(t *testing.T) {
	signalChildCheck()
	src := fmt.Sprintf(`
import os, signal, subprocess
python, probe = %q, 'import signal; print(sorted(signal.pthread_sigmask(signal.SIG_BLOCK, [])), flush=True)'
def spawn(f):
    print(os.waitstatus_to_exitcode(os.waitpid(f(python, [python, '-c', probe], os.environ), 0)[1]), flush=True)
for i in range(2):
    subprocess.run([python, '-c', probe], cwd='/')
    spawn(os.posix_spawn)
    os.system(python + " -c '" + probe + "'")
    signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR2])
os.execv(python, [python, '-c', probe])
`, cpytest.Path(t))
	run := func(args ...string) string {
		cmd := cpytest.Command(t, append([]string{"-c", `
import os, signal, sys
print(os.waitstatus_to_exitcode(os.waitpid(os.posix_spawn(sys.argv[1], sys.argv[1:], os.environ, setsigmask=[signal.SIGUSR1]), 0)[1]))
`}, args...)...)
		cmd.Env = append(cmd.Env, signalModeEnv+"=program", signalProgramEnv+"="+src)
		out, errOut, end := signalRun(t, cmd)
		return out + errOut + end
	}
	// The shell of os.system may start its command with an empty mask, as
	// Debian's does, so what CPython prints is not the same everywhere.
	want := run(cpytest.Path(t), "-c", src)
	if got := run(os.Args[0], "-test.run=^"+t.Name()+"$"); got != want || !strings.Contains(want, "SIGUSR1") {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
