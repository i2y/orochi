//go:build darwin || linux

package orochi

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestRunCancelSubprocess checks that the clean-up of subprocess.run runs
// when the cancellation interrupts its wait: it kills the child, within the
// default grace.
func TestRunCancelSubprocess(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	waiting := filepath.Join(dir, "waiting")
	// The code marks when subprocess.run calls communicate, inside the try
	// statement whose handler kills the child. A cancel before that, while
	// Popen still starts the child, leaves the child running, as
	// KeyboardInterrupt does there in CPython.
	src := "import subprocess\n" +
		"class Popen(subprocess.Popen):\n" +
		"    def communicate(self, *args, **kwargs):\n" +
		"        open('" + waiting + "', 'w').close()\n" +
		"        return super().communicate(*args, **kwargs)\n" +
		"subprocess.Popen = Popen\n" +
		"subprocess.run(['/bin/sh', '-c', 'echo $$ > " + pidFile + "; exec /bin/sleep 60'])\n"
	// Cancel once the child has written its pid and the code waits for
	// it, so that the cancel interrupts the wait of subprocess.run.
	err, after := runInterruptedWhen(t, it, src, func() bool {
		data, err := os.ReadFile(pidFile)
		if err != nil || !strings.HasSuffix(string(data), "\n") {
			return false
		}
		_, err = os.Stat(waiting)
		return err == nil
	})
	checkInterrupted(t, err, context.Canceled)
	if after > 2*time.Second {
		t.Fatalf("Run returned %v after the cancel", after)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	// The child was killed: it is a zombie, or Python reaped it.
	for deadline := time.Now().Add(5 * time.Second); ; {
		var status syscall.WaitStatus
		got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
		if err == syscall.ECHILD || (got == pid && status.Signaled()) {
			return
		}
		if got == pid {
			t.Fatalf("the child ended with %v, not killed", status)
		}
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the child was not killed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRunCancelSystem checks that the cancellation ends os.system: it kills
// the shell and reaps it.
func TestRunCancelSystem(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	pidFile := filepath.Join(t.TempDir(), "pid")
	src := "import os\nos.system('echo $$ > " + pidFile + "; exec /bin/sleep 60')\n"
	var pid int
	err, after := runInterruptedWhen(t, it, src, func() bool {
		data, _ := os.ReadFile(pidFile)
		if !strings.HasSuffix(string(data), "\n") {
			return false
		}
		var err error
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	})
	checkInterrupted(t, err, context.Canceled)
	if after > 2*time.Second {
		t.Errorf("Run returned %v after the cancel", after)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Errorf("the shell is still there: %v", err)
	}
}

// TestRunCancelHandlerWaits checks that the waits of the handlers of the
// interrupt wait, within the grace, until they end, without spinning: the
// cancellation woke the waits of the thread once, when the context ended. It
// runs in a child, since it measures the CPU time of the process: that of a
// collection counts too, which a wait may start, and the heap that the other
// tests leave is large.
func TestRunCancelHandlerWaits(t *testing.T) {
	const env = "OROCHI_TEST_HANDLER_WAITS"
	if os.Getenv(env) == "" {
		cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestRunCancelHandlerWaits$", "-test.timeout=60s", "-test.v")
		cmd.Env = append(os.Environ(), env+"=1")
		cmd.WaitDelay = 5 * time.Second
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Count(string(out), "--- PASS: ") != 6 {
			t.Fatalf("the child ended with %v\n%s", err, out)
		}
		return
	}

	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 5 * time.Second })
	defer closeTestInterpreter(t, it)
	for _, test := range []struct{ name, wait string }{
		{"select", "select.select([r], [], [], 0.3)"},
		{"poll", "p = select.poll(); p.register(r, select.POLLIN); p.poll(300)"},
		{"socket", "a.settimeout(0.3)\n    try:\n        a.recv(1)\n    except TimeoutError:\n        pass"},
		{"lock", "lock.acquire(timeout=0.3)"},
		{"sleep", "time.sleep(0.3)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// The code marks when it runs the try statement whose finally
			// block is the handler. Cancel once it does: a cancel after a
			// fixed delay can come while the code still imports the modules
			// (on a loaded machine the first imports of the interpreter take
			// longer), before there is a handler to run. The mark is made
			// with os.open, which imports nothing, so that the cancel does
			// not land in the import system, which open enters to look up
			// its codec.
			inTry := filepath.Join(t.TempDir(), "in-try")
			src := "import os, select, socket, threading, time\n" +
				"r, w = os.pipe()\na, b = socket.socketpair()\nlock = threading.Lock(); lock.acquire()\n" +
				"try:\n    os.close(os.open('" + inTry + "', os.O_WRONLY | os.O_CREAT, 0o600))\n    while True:\n        pass\nfinally:\n" +
				"    cpu0, wall0 = time.process_time(), time.monotonic()\n" +
				"    " + test.wait + "\n" +
				"    cpu, wall = time.process_time() - cpu0, time.monotonic() - wall0\n"
			err, _ := runInterruptedWhen(t, it, src, func() bool {
				_, err := os.Stat(inTry)
				return err == nil
			})
			checkInterrupted(t, err, context.Canceled)
			wall, err := strconv.ParseFloat(evalString(t, it, "str(wall)"), 64)
			if err != nil {
				t.Fatal(err)
			}
			cpu, err := strconv.ParseFloat(evalString(t, it, "str(cpu)"), 64)
			if err != nil {
				t.Fatal(err)
			}
			if wall < 0.25 {
				t.Fatalf("the wait of the handler ended after %.3fs, before its timeout", wall)
			}
			if cpu > 0.15 {
				t.Fatalf("the wait of the handler took %.3fs of CPU in %.3fs: it spins", cpu, wall)
			}
		})
	}
}

// TestRunCancelTLS checks that a cancel ends the waits of a TLS socket
// without a timeout: a handshake whose server never answers, or stops in the
// middle of its first record, and a read, a write and an unwrap whose peer
// does nothing.
func TestRunCancelTLS(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	cert, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib", "test", "certdata", "keycert3.pem"))
	if err != nil {
		t.Fatal(err)
	}
	connect := "server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)\nserver.load_cert_chain('" + cert + "')\n" +
		"y = server.wrap_socket(b, server_side=True, do_handshake_on_connect=False)\n" +
		"th = threading.Thread(target=y.do_handshake)\nth.start()\nx.do_handshake()\nth.join()\n"
	for _, test := range []struct{ name, before, call string }{
		{"silent", "", "x.do_handshake()"},
		{"part of a header", `b.sendall(b'\x15\x03')`, "x.do_handshake()"},
		{"part of an alert", `b.sendall(b'\x15\x03\x03\0\2\2')`, "x.do_handshake()"},
		{"recv", connect, "x.recv(1)"},
		{"send", connect, "x.sendall(bytes(50_000_000))"},
		{"unwrap", connect, "x.unwrap()"},
	} {
		t.Run(test.name, func(t *testing.T) {
			waiting := filepath.Join(t.TempDir(), "waiting")
			src := "import os, socket, ssl, threading\n" +
				"ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)\nctx.check_hostname = False\nctx.verify_mode = ssl.CERT_NONE\n" +
				"a, b = socket.socketpair()\nx = ctx.wrap_socket(a, do_handshake_on_connect=False)\n" +
				test.before + "\n" +
				"os.close(os.open('" + waiting + "', os.O_WRONLY | os.O_CREAT, 0o600))\n" +
				test.call + "\n"
			err, after := runInterruptedWhen(t, it, src, func() bool {
				_, err := os.Stat(waiting)
				return err == nil
			})
			checkInterrupted(t, err, context.Canceled)
			if after > 5*time.Second {
				t.Fatalf("Run returned %v after the cancel", after)
			}
		})
	}
}
