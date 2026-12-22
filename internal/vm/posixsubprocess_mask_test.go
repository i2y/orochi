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
	cmd := cpytest.Command(t, "-c", `
import os, signal, sys
pid = os.posix_spawn(sys.argv[1], sys.argv[1:], os.environ, setsigmask=[signal.SIGUSR1])
sys.exit(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]))
`, os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(cmd.Env, signalModeEnv+"=program", signalProgramEnv+"="+src)
	out, errOut, end := signalRun(t, cmd)
	usr1 := "[<Signals.SIGUSR1: 30>]\n"
	both := "[<Signals.SIGUSR1: 30>, <Signals.SIGUSR2: 31>]\n"
	if !__APPLE__ {
		usr1 = strings.ReplaceAll(usr1, "30", "10")
		both = strings.NewReplacer("30", "10", "31", "12").Replace(both)
	}
	want := usr1 + usr1 + "0\n" + usr1 + both + both + "0\n" + both + both
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("%s, stderr %q, output:\n%swant:\n%s", end, errOut, out, want)
	}
}
