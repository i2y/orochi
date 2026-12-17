//go:build darwin || linux

// The sandbox of subinterpreters (sandbox.go, new_interpreter): a
// subinterpreter shares the sandbox of the interpreter it is made from,
// with its table of descriptors.

package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// sandboxSubinterpProbe is code that a test runs in an interpreter of a
// run, after HOST (a descriptor of the host), RO, RW and OUT are set: the
// results of the operations that a sandbox checks, in results.
const sandboxSubinterpProbe = `
import os, socket
def t(f, *a):
    try:
        f(*a)
        return 'ok'
    except OSError as e:
        return '%s %s' % (type(e).__name__, e.errno)
def write(path):
    with open(path, 'w') as f:
        f.write('x')
def connect():
    with socket.socket() as s:
        s.settimeout(0.5)
        s.connect(('192.0.2.1', 9))
results = ' '.join([
    t(lambda: open(RO + '/a.txt').read()),
    t(lambda: open(OUT + '/secret').read()),
    t(write, RW + '/w'),
    t(write, RO + '/w'),
    t(connect),
    t(os.fstat, HOST),
    t(os.read, HOST, 1),
])
`

// sandboxSubinterpWant is the results of sandboxSubinterpProbe in a
// sandbox with Read: RO and Write: RW.
const sandboxSubinterpWant = "ok PermissionError 13 ok PermissionError 13 PermissionError 13 OSError 9 OSError 9"

// sandboxSubinterpDirs makes the directories ro (with a.txt), rw and out
// (with secret and host, which the returned descriptor of the host has
// open), and the Python code that sets RO, RW, OUT and HOST.
func sandboxSubinterpDirs(t *testing.T) (ro, rw string, hostfd int, setup string) {
	t.Helper()
	dir := t.TempDir()
	ro, rw, out := filepath.Join(dir, "ro"), filepath.Join(dir, "rw"), filepath.Join(dir, "out")
	for _, d := range []string{ro, rw, out} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, data := range map[string]string{
		filepath.Join(ro, "a.txt"):     "hello",
		filepath.Join(out, "secret"):   "SECRET",
		filepath.Join(out, "host.txt"): "host",
	} {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	host, err := os.Open(filepath.Join(out, "host.txt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	hostfd = int(host.Fd())
	setup = fmt.Sprintf("RO, RW, OUT, HOST = %s, %s, %s, %d\n",
		strconv.Quote(ro), strconv.Quote(rw), strconv.Quote(out), hostfd)
	return ro, rw, hostfd, setup
}

// sandboxSubinterpRun runs the probe in the interpreter of ts and returns
// its results.
func sandboxSubinterpRun(t *testing.T, ts *ThreadState, setup string) string {
	t.Helper()
	if e := subinterpExec(ts, setup+sandboxSubinterpProbe); e != "" {
		t.Fatal(e)
	}
	return subinterpEval(t, ts, "results")
}

// TestSubinterpSandbox checks that a subinterpreter of a sandboxed run,
// made by a caller that runs the main interpreter, by one that runs a
// subinterpreter, or by one that runs none, is refused the same paths,
// hosts and descriptors of the host as the main interpreter, and shares
// its table of descriptors; and that the sandbox lives until the last of
// them ends.
func TestSubinterpSandbox(t *testing.T) {
	ro, rw, _, setup := sandboxSubinterpDirs(t)
	sb, err := NewSandbox(SandboxConfig{
		// The standard library of the tests (setupTestPythonhome).
		Read:  []string{ro, testStdlibDir, PREFIX},
		Write: []string{rw},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The run's use, which the run's owner ends after the finalization
	// (interpreter.go): this cleanup runs after newSubinterpRunWith's.
	t.Cleanup(func() {
		sb.Release()
		if n := sb.refs.Load(); n != 0 {
			t.Errorf("the sandbox has %d uses after the run", n)
		}
	})
	out := &lockedBuffer{}
	main := newSubinterpRunWith(t, strings.NewReader(""), out, out.String, func(config *PyConfig) {
		config.Sandbox = sb
	})
	runtime := main.interp.runtime
	if got := sandboxSubinterpRun(t, main, setup); got != sandboxSubinterpWant {
		t.Fatalf("main interpreter: %s, want %s", got, sandboxSubinterpWant)
	}
	// A descriptor that the main interpreter's code opened.
	if e := subinterpExec(main, "MAINFD = os.open(RO + '/a.txt', os.O_RDONLY)"); e != "" {
		t.Fatal(e)
	}
	mainfd := subinterpEval(t, main, "MAINFD")

	// Made by a caller that runs the main interpreter.
	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	if sub.interp.sandbox != sb {
		t.Fatal("the subinterpreter does not have the sandbox of the main interpreter")
	}
	if n := sb.refs.Load(); n != 2 {
		t.Errorf("the sandbox has %d uses with a subinterpreter, want 2", n)
	}
	if got := sandboxSubinterpRun(t, sub, setup); got != sandboxSubinterpWant {
		t.Errorf("subinterpreter: %s, want %s", got, sandboxSubinterpWant)
	}
	// The table of descriptors is the sandbox's: the subinterpreter reads
	// the main interpreter's descriptor, and closes one that it opened
	// for both.
	if got := subinterpEval(t, sub, "os.pread("+mainfd+", 5, 0)"); got != "b'hello'" {
		t.Errorf("the main interpreter's descriptor in the subinterpreter: %s", got)
	}
	if e := subinterpExec(sub, "SUBFD = os.open(RO + '/a.txt', os.O_RDONLY)"); e != "" {
		t.Fatal(e)
	}
	subfd := subinterpEval(t, sub, "SUBFD")

	// Made by a caller that runs a subinterpreter.
	nested := newSubinterp(t, sub, _PyInterpreterConfig_INIT())
	if got := sandboxSubinterpRun(t, nested, setup); got != sandboxSubinterpWant {
		t.Errorf("subinterpreter of a subinterpreter: %s, want %s", got, sandboxSubinterpWant)
	}
	Py_EndInterpreter(nested)
	_PyThreadState_Swap(runtime, nil, sub)
	Py_EndInterpreter(sub)
	_PyThreadState_Swap(runtime, nil, main)
	if got := subinterpEval(t, main, "os.pread("+subfd+", 5, 0)"); got != "b'hello'" {
		t.Errorf("the subinterpreter's descriptor in the main interpreter: %s", got)
	}
	if e := subinterpExec(main, "os.close("+subfd+")\nos.close(MAINFD)"); e != "" {
		t.Error(e)
	}
	if n := sb.refs.Load(); n != 1 {
		t.Errorf("the sandbox has %d uses after the subinterpreters ended, want 1", n)
	}

	// Made by callers that run no interpreter: the configuration, and so
	// the sandbox, is the main interpreter's.
	_PyThreadState_Detach(main)
	var wg sync.WaitGroup
	results := make([]string, 2)
	for g := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			caller := PyThreadState_New(main.interp)
			var sub *ThreadState
			config := _PyInterpreterConfig_INIT()
			if status := Py_NewInterpreterFromConfig(caller, &sub, &config); _PyStatus_EXCEPTION(status) {
				results[g] = status.ErrMsg
			} else {
				// The results come back as the message of an exception,
				// without a t, which this goroutine may not use.
				e := subinterpExec(sub, setup+sandboxSubinterpProbe+"raise Exception(results)")
				results[g] = strings.TrimPrefix(e, "Exception: ")
				Py_EndInterpreter(sub)
			}
			_PyThreadState_Attach(caller)
			PyThreadState_Clear(caller)
			_PyThreadState_DeleteCurrent(caller)
		}()
	}
	wg.Wait()
	_PyThreadState_Attach(main)
	for g, got := range results {
		if got != sandboxSubinterpWant {
			t.Errorf("subinterpreter %d of a caller that runs no interpreter: %s, want %s", g, got, sandboxSubinterpWant)
		}
	}
	if n := sb.refs.Load(); n != 1 {
		t.Errorf("the sandbox has %d uses after the subinterpreters ended, want 1", n)
	}

	// A subinterpreter that the finalization ends releases it too.
	_PyThreadState_Swap(runtime, newSubinterp(t, main, _PyInterpreterConfig_INIT()), main)
	if n := sb.refs.Load(); n != 2 {
		t.Errorf("the sandbox has %d uses with a subinterpreter, want 2", n)
	}
}

// TestSubinterpNoSandbox checks that a subinterpreter of a run without a
// sandbox has none.
func TestSubinterpNoSandbox(t *testing.T) {
	_, _, _, setup := sandboxSubinterpDirs(t)
	main, _ := newSubinterpRun(t)
	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	defer func() {
		Py_EndInterpreter(sub)
		_PyThreadState_Swap(main.interp.runtime, nil, main)
	}()
	if sub.interp.sandbox != nil {
		t.Fatal("a subinterpreter of a run without a sandbox has one")
	}
	if e := subinterpExec(sub, setup+sandboxSubinterpProbe); e != "" {
		t.Fatal(e)
	}
	got := subinterpEval(t, sub, "results")
	// The connection to a documentation address (TEST-NET-1) is not
	// refused by a sandbox: it fails, or times out, or (on a network
	// that routes it) succeeds.
	fields := strings.Fields(got)
	want := []string{"ok", "ok", "ok", "ok"}
	if len(fields) < 4 || strings.Join(fields[:4], " ") != strings.Join(want, " ") ||
		strings.Contains(got, "PermissionError") || !strings.HasSuffix(got, "ok ok") {
		t.Errorf("subinterpreter of a run without a sandbox: %s", got)
	}
}
