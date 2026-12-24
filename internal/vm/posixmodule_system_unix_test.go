//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestPosixSystemStatus checks the wait statuses of posix_system, as a C
// program saw system(3) return them on both systems.
func TestPosixSystemStatus(t *testing.T) {
	ts := newTestThreadState(t)
	for _, c := range []struct {
		command string
		want    int
	}{
		{"", 0}, {"exit 3", 0x300}, {"exit 255", 0xff00}, {"kill -TERM $$", 15}, {"kill -INT $$", 2},
		{"kill -INT $PPID; sleep 0.1; kill -QUIT $PPID; exit 4", 0x400},
		{strings.Repeat("x", 3000000), 0x7f00}, // execve: E2BIG
	} {
		if got := posix_system(ts, c.command, posix_environ(ts)); got != c.want {
			t.Errorf("%.40q: status %#x errno %d, want %#x", c.command, got, ts.errno, c.want)
		}
	}
}

// TestPosixSystemThreads runs several calls at once, which end in another
// order than they began: SIGINT stays ignored until the last ends, then the
// process has the actions it had. Each shell runs until it finds its file.
func TestPosixSystemThreads(t *testing.T) {
	actions := func() (acts [2]uintptr) {
		for i, sig := range []unix.Signal{unix.SIGINT, unix.SIGQUIT} {
			var act sigaction_t
			var errno int
			sigaction(int(sig), nil, &act, &errno)
			acts[i] = sigaction_handler(&act)
		}
		return acts
	}
	before := actions()
	dir := t.TempDir()
	const n = 8
	var ended [n]chan struct{}
	for i := range n {
		ended[i] = make(chan struct{})
		ts := newTestThreadState(t)
		go func() {
			defer close(ended[i])
			command := fmt.Sprintf("cd %s; : > %d; until [ -e end%d ]; do sleep 0.01; done; kill -INT $PPID; exit %d", dir, i, i, i)
			if got := posix_system(ts, command, posix_environ(ts)); got != i<<8 {
				t.Errorf("call %d: status %#x errno %d", i, got, ts.errno)
			}
		}()
	}
	for {
		if names, _ := filepath.Glob(dir + "/*"); len(names) == n {
			break
		}
		time.Sleep(time.Millisecond)
	}
	ignored := func() {
		if got, ign := actions(), uintptr(SIG_IGN); got != [2]uintptr{ign, ign} {
			t.Errorf("actions while system runs: %#x", got)
		}
	}
	ignored()
	// os.kill does not wait for a signal that nobody gets.
	sighub.mu.Lock()
	caught := sighub_caught(int(unix.SIGINT))
	sighub.mu.Unlock()
	if err := _PyOS_Kill(unix.Getpid(), int(unix.SIGINT)); err != nil || caught {
		t.Errorf("kill: %v; it waits for the signal: %v", err, caught)
	}
	for k, i := range []int{3, 0, 7, 1, 6, 2, 5, 4} {
		if k > 0 {
			ignored()
		}
		if err := os.WriteFile(fmt.Sprintf("%s/end%d", dir, i), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		<-ended[i]
	}
	if got := actions(); got != before {
		t.Errorf("actions after system: %#x, before: %#x", got, before)
	}
}

// TestPosixSystemChildSignals checks that the shell starts with no blocked
// signals and ignores those that the process does, and not SIGINT and
// SIGQUIT, which the process ignores for the call only.
func TestPosixSystemChildSignals(t *testing.T) {
	status := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Skip("no /proc: ", err)
		}
		var s []string
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "SigIgn:") {
				s = append(s, line)
			}
		}
		return strings.Join(append(s, "SigBlk:\t0000000000000000"), "\n")
	}
	want := status("/proc/self/status")
	path := filepath.Join(t.TempDir(), "status")
	ts := newTestThreadState(t)
	if got := posix_system(ts, "exec cat /proc/self/status > '"+path+"'", posix_environ(ts)); got != 0 {
		t.Fatalf("status %#x", got)
	}
	data, _ := os.ReadFile(path)
	for _, line := range strings.Split(want, "\n") {
		if !strings.Contains(string(data), line) {
			t.Errorf("the shell does not have %q:\n%s", line, data)
		}
	}
}

// TestPosixSystemEnvironment checks that the shell has the environment of the
// time of the call while another thread changes it: the variables that keep
// their values are all there.
func TestPosixSystemEnvironment(t *testing.T) {
	const n = 3000
	value := strings.Repeat("v", 150)
	var out strings.Builder
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin, config.Stdout, config.Stderr = strings.NewReader(""), &out, &out
	config.WriteBytecode = 0
	config.Environ = []string{"PATH=/usr/bin:/bin"}
	for i := range n {
		config.Environ = append(config.Environ, fmt.Sprintf("V%d=%s", i, value))
	}
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	// Each step takes the first variable away and puts it at the end.
	src := fmt.Sprintf(`import _thread, posix
stop = False
ended = _thread.allocate_lock()
ended.acquire()
def change():
    i = 0
    while not stop:
        name = b'V%%d' %% (i %% %d)
        posix.unsetenv(name)
        posix.putenv(name, b'%s')
        i += 1
    ended.release()
_thread.start_new_thread(change, ())
for _ in range(40):
    # One of them may be away.
    r = posix.system('[ $(env | grep -c "^V[0-9]*=v*$") -ge %d ]')
    if r:
        print('variables are missing', r)
        break
stop = True
ended.acquire()
`, n, value, n-1)
	failed := PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0
	Py_FinalizeEx(ts) // flushes the output
	if failed || out.Len() != 0 {
		t.Error(out.String())
	}
}

// TestPosixSystemSigchld checks when the handler of SIGCHLD runs for the
// shell: on darwin not when the main thread calls os.system and the process
// has no other child.
func TestPosixSystemSigchld(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "main", `import subprocess
hits = []
signal.signal(signal.SIGCHLD, lambda n, f: hits.append(n))
linux = sys.platform == 'linux'
def pending():
    return signal.SIGCHLD in signal.sigpending()
def settle(comes):
    # Waits for the signal, or gives one that must not come some time.
    if comes:
        wait_for(lambda: hits or pending())
    else:
        time.sleep(0.1)
def run(label, command, comes):
    status = posix.system(command)
    settle(comes)
    print(label, status, len(hits), pending(), flush=True)
    hits.clear()
run('no other child', 'exit 3', linux)
run('again', 'sleep 0.05', linux)
child = subprocess.Popen(['/bin/cat'], stdin=subprocess.PIPE)
run('another child', 'exit 3', True)
child.stdin.close()
child.wait()
settle(True)
print('its end', len(hits), flush=True)
hits.clear()
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGCHLD])
run('blocked', 'exit 3', linux)
signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGCHLD])
settle(linux)
print('unblocked', len(hits), flush=True)
`)
}
