package orochi

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// waitingThreads are what the daemon threads of TestCloseWaitingThreads wait
// for, which never comes.
var waitingThreads = []struct{ name, wait string }{
	{"Lock", "lock.acquire()"},
	{"Lock with a timeout", "lock.acquire(timeout=1000)"},
	{"RLock", "rlock.acquire()"},
	{"with Lock", "with lock: pass"},
	{"Condition", "c = threading.Condition(); c.acquire(); c.wait()"},
	{"Condition with a timeout", "c = threading.Condition(); c.acquire(); c.wait(1000)"},
	{"Event", "threading.Event().wait()"},
	{"Semaphore", "threading.Semaphore(0).acquire()"},
	{"Barrier", "threading.Barrier(2).wait()"},
	{"SimpleQueue", "queue.SimpleQueue().get()"},
	{"Queue", "queue.Queue().get()"},
	{"join", "sleeper.join()"},
	{"sleep", "time.sleep(1000)"},
	{"read of a pipe", "os.read(os.pipe()[0], 1)"},
	{"file of a pipe", "open(os.pipe()[0], 'rb').read()"},
	{"unbuffered file of a pipe", "open(os.pipe()[0], 'rb', buffering=0).read()"},
	{"output of a child", "subprocess.Popen('sleep 1', shell=True, stdout=subprocess.PIPE).stdout.read()"},
	{"write to a pipe", "os.write(os.pipe()[1], bytes(1 << 20))"},
	{"recv", "a, b = socket.socketpair(); a.recv(1)"},
	{"recv with a timeout", "a, b = socket.socketpair(); a.settimeout(1000); a.recv(1)"},
	{"sendall", "a, b = socket.socketpair(); a.sendall(bytes(1 << 24))"},
	{"accept", "s = socket.create_server(('127.0.0.1', 0)); s.accept()"},
	{"select", "select.select([os.pipe()[0]], [], [])"},
	{"poll", "p = select.poll(); p.register(os.pipe()[0], select.POLLIN); p.poll()"},
	{"open of a FIFO", "p = os.path.join(tempfile.mkdtemp(dir=folder), 'f'); os.mkfifo(p); os.open(p, os.O_RDONLY)"},
	{"flock", "p = os.path.join(folder, 'l'); a, b = open(p, 'w'), open(p, 'w'); fcntl.flock(a, 2); fcntl.flock(b, 2)"},
	{"recv of all", "a, b = socket.socketpair(); b.send(b'x'); a.recv(2, socket.MSG_WAITALL)"},
	{"selectors", "s = selectors.DefaultSelector(); s.register(os.pipe()[0], 1); s.select()"},
	{"asyncio", "asyncio.run(asyncio.sleep(1000))"},
	{"swallows all", "while True:\n        try: lock.acquire()\n        except BaseException: print('swallowed')"},
}

func newWaitingInterpreter(t *testing.T, cache string, out *bytes.Buffer) *Interpreter {
	t.Helper()
	it, err := New(Options{Stdlib: stdlib.FS, StdlibCacheDir: cache, Stdout: out, Stderr: out})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

const waitingSetup = `
import asyncio, fcntl, os, queue, select, selectors, socket, subprocess, tempfile, threading, time
lock = threading.Lock(); lock.acquire()
rlock = threading.RLock()
rlock.acquire()
class Del:
    def __del__(self): print('__del__')
def start(wait):
    def run():
        kept = Del()
        ready.set()
        try:
            wait()
        except BaseException as e:
            print('raised', repr(e))
        finally:
            print('finally')
        print('went on')
    ready = threading.Event()
    t = threading.Thread(target=run, daemon=True)
    t.start()
    ready.wait()
    return t
sleeper = start(lambda: time.sleep(1000))
`

func waitingSource(folder string, waits ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "folder = %q\n", folder)
	b.WriteString(waitingSetup)
	for _, w := range waits {
		b.WriteString("def wait():\n    " + w + "\nstart(wait)\n")
	}
	b.WriteString("time.sleep(0.02)\n")
	return b.String()
}

// interpreterThreads returns the stacks of the goroutines that run threads of
// interpreters, by their ids.
func interpreterThreads() map[string]string {
	stacks := make([]byte, 1<<20)
	threads := map[string]string{}
	for _, stack := range strings.Split(string(stacks[:runtime.Stack(stacks, true)]), "\n\n") {
		if strings.Contains(stack, "internal/vm.thread_run") {
			id, _, _ := strings.Cut(strings.TrimPrefix(stack, "goroutine "), " ")
			threads[id] = stack
		}
	}
	return threads
}

// threadsLeft waits until no goroutine runs a thread of an interpreter but those
// of before, and returns the stacks of the ones that go on.
func threadsLeft(before map[string]string) string {
	for start := time.Now(); ; {
		var left strings.Builder
		for id, stack := range interpreterThreads() {
			if _, ok := before[id]; !ok {
				left.WriteString(stack + "\n\n")
			}
		}
		if left.Len() == 0 || time.Since(start) > hangTime {
			return left.String()
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestCloseWaitingThreads checks that Close ends the daemon threads that wait
// for something, which would keep the interpreter in memory, and that they run
// no Python code then, as those of CPython, which stay where they are.
func TestCloseWaitingThreads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nothing interrupts the waits")
	}
	cache := t.TempDir()
	for _, w := range waitingThreads {
		t.Run(w.name, func(t *testing.T) {
			var out bytes.Buffer
			threads := interpreterThreads()
			it := newWaitingInterpreter(t, cache, &out)
			if err := it.Exec(context.Background(), waitingSource(t.TempDir(), w.wait)); err != nil {
				t.Fatalf("%v\n%s", err, &out)
			}
			closeWithin(t, it.Close)
			if left := threadsLeft(threads); left != "" {
				t.Errorf("a thread is left:\n%s", left)
			}
			// orochi: the finalization finds the task of asyncio and says that it
			// was pending, which CPython does not.
			if text := out.String(); text != "" && (w.name != "asyncio" || !strings.HasPrefix(text, "Task was destroyed") || strings.Contains(text, "finally")) {
				t.Errorf("the threads wrote %q", text)
			}
		})
	}
}

// TestCloseWaitingThreadsMemory opens and closes interpreters with waiting
// threads: neither goroutines nor memory are left.
func TestCloseWaitingThreadsMemory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nothing interrupts the waits")
	}
	cache := t.TempDir()
	threads := interpreterThreads()
	n := 40
	if testing.Short() {
		n = 10
	}
	src := waitingSource("", "lock.acquire()", "time.sleep(1000)", "queue.SimpleQueue().get()", "a, b = socket.socketpair(); a.recv(1)",
		"select.select([os.pipe()[0]], [], [])")
	round := func() {
		var out bytes.Buffer
		it := newWaitingInterpreter(t, cache, &out)
		if err := it.Exec(context.Background(), src); err != nil {
			t.Fatalf("%v\n%s", err, &out)
		}
		if err := it.Close(); err != nil {
			t.Fatal(err)
		}
	}
	heap := func() int64 {
		if left := threadsLeft(threads); left != "" {
			t.Fatalf("a thread is left:\n%s", left)
		}
		var m runtime.MemStats
		for range 4 {
			runtime.GC()
			time.Sleep(10 * time.Millisecond)
		}
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	for range 3 {
		round()
	}
	before, goroutines := heap(), runtime.NumGoroutine()
	for range n {
		round()
	}
	after := heap()
	t.Logf("%d interpreters: %d KiB before, %d KiB after; %d goroutines before, %d after", n, before>>10, after>>10, goroutines, runtime.NumGoroutine())
	if after-before > int64(n)*(200<<10) {
		t.Errorf("each interpreter leaves %d KiB", (after-before)/int64(n)>>10)
	}
}

// shellThatWaits is a command of the shell that ends when the test says so, and
// at the latest with the test.
type shellThatWaits struct {
	command            string
	began, goes, ended string // files that say how far it is
}

func newShellThatWaits(t *testing.T) *shellThatWaits {
	dir := t.TempDir()
	s := &shellThatWaits{began: filepath.Join(dir, "began"), goes: filepath.Join(dir, "goes"), ended: filepath.Join(dir, "ended")}
	s.command = fmt.Sprintf(": > '%s'; while [ -e '%[1]s' ] && ! [ -e '%s' ]; do sleep 0.01; done; : > '%s'", s.began, s.goes, s.ended)
	return s
}

// end lets the command go on and waits for its last step.
func (s *shellThatWaits) end(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(s.ended); err == nil {
		t.Error("the shell has ended before")
	}
	if err := os.WriteFile(s.goes, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !comesTrue(func() bool { _, err := os.Stat(s.ended); return err == nil }) {
		t.Fatal("the shell did not end")
	}
}

// TestCloseLeavesChildren checks that Close leaves the child processes alone
// that daemon threads wait for, as those of CPython outlive the process, and
// that each thread ends with its child.
func TestCloseLeavesChildren(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell of darwin and linux")
	}
	cache := t.TempDir()
	for name, wait := range map[string]string{
		"system":  "os.system(command)",
		"run":     "subprocess.run(command, shell=True)",
		"waitpid": "os.waitpid(subprocess.Popen(command, shell=True).pid, 0)",
		"waitid":  "os.waitid(os.P_PID, subprocess.Popen(command, shell=True).pid, os.WEXITED)",
		"wait4":   "os.wait4(subprocess.Popen(command, shell=True).pid, 0)",
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			threads := interpreterThreads()
			shell := newShellThatWaits(t)
			it := newWaitingInterpreter(t, cache, &out)
			if err := it.Exec(context.Background(), fmt.Sprintf("import os, subprocess, threading, time\ncommand = %q\n"+
				"threading.Thread(target=lambda: %s, daemon=True).start()\n"+
				"while not os.path.exists(%q): time.sleep(0.001)\n"+
				"time.sleep(0.02)  # mostly the thread waits then", shell.command, wait, shell.began)); err != nil {
				t.Fatalf("%v\n%s", err, &out)
			}
			closeWithin(t, it.Close) // the child does not end before it
			shell.end(t)
			if left := threadsLeft(threads); left != "" {
				t.Errorf("a thread is left:\n%s", left)
			}
			if out.Len() != 0 {
				t.Errorf("output %q", &out)
			}
		})
	}
}
