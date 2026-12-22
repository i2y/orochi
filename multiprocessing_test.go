//go:build darwin || linux

package orochi_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// TestMultiprocessingInHost checks that multiprocessing does not start the
// Go program that embeds orochi, sys.executable, in place of an interpreter:
// the program would run its Python code again, and start the next process.
func TestMultiprocessingInHost(t *testing.T) {
	var stdout, stderr strings.Builder
	interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, Env: os.Environ(), Stdout: &stdout, Stderr: &stderr})
	if err != nil {
		t.Fatal(err)
	}
	defer interp.Close()
	err = interp.Exec(context.Background(), `
import os, sys
if sys.platform == 'linux':
    # There it is the python3 that PATH finds.
    sys.executable = os.readlink('/proc/self/exe')
import multiprocessing, subprocess
from concurrent.futures import ProcessPoolExecutor
from multiprocessing import resource_tracker
def attempt(f):
    try:
        f()
    except RuntimeError as e:
        print(e)
for method in 'spawn', 'forkserver':
    context = multiprocessing.get_context(method)
    attempt(lambda: context.Process(target=len, args=('',)).start())
    attempt(lambda: ProcessPoolExecutor(1, mp_context=context).submit(len, ''))
attempt(resource_tracker.ensure_running)
sys.frozen = True
command = multiprocessing.spawn.get_command_line(pipe_handle=3)
attempt(lambda: subprocess.run(command))
attempt(lambda: subprocess.run(command, close_fds=False))
attempt(lambda: os.posix_spawn(command[0], command, os.environ))
attempt(lambda: os.posix_spawnp(command[0], command, os.environ))
attempt(lambda: os.spawnv(os.P_WAIT, command[0], command))
attempt(lambda: os.spawnvpe(os.P_WAIT, command[0], command, os.environ))
# Another program with these arguments, and the host with others, run.
print(subprocess.run(['echo', *command[1:]], capture_output=True, text=True).stdout, end='')
print(subprocess.run([sys.executable, '-test.run=^$'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode, flush=True)
`)
	if err != nil {
		t.Fatalf("%v\nstdout:\n%s", err, &stdout)
	}
	const message = "multiprocessing cannot start processes with sys.executable, which is the Go program that runs this code " +
		"and not a Python interpreter: give the path of an interpreter to multiprocessing.set_executable()\n"
	if want := strings.Repeat(message, 11) + "--multiprocessing-fork pipe_handle=3\n0\n"; stdout.String() != want || stderr.Len() != 0 {
		t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", &stdout, want, &stderr)
	}
}
