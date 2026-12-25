//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"weak"

	"github.com/i2y/orochi/internal/vm"
)

// racePrelude defines race(use), which calls use(m) for a mapping whose file
// another thread cuts meanwhile, until that ends the interpreter or raises
// OSError, as the kernel refuses the memory (EFAULT). PRELUDE is
// faultPrelude, for a subinterpreter.
const racePrelude = `
def race(use, data=b'', size=8 << 20):
    f, m = mapped(max(size, len(data)) // P + 1)
    m[:len(data)] = data
    threading.Thread(target=lambda: (time.sleep(0.004), f.truncate(0)), daemon=True).start()
    try:
        while True:
            use(m)
    except OSError as e:
        print('OSError', e.errno, flush=True)
SUB = 'RW = ' + repr(RW) + '\n' + PRELUDE
`

// tlsPair makes c and s, a client and a server over memory BIOs.
const tlsPair = `
import ssl
sctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); sctx.load_cert_chain(CERT)
cctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); cctx.check_hostname = False; cctx.verify_mode = ssl.CERT_NONE
i, o = ssl.MemoryBIO(), ssl.MemoryBIO()
c = cctx.wrap_bio(i, o, server_hostname='x'); s = sctx.wrap_bio(o, i, server_side=True)
def shake():
    done = set()
    while len(done) < 2:
        for x in (c, s):
            try: x.do_handshake(); done.add(x)
            except ssl.SSLWantReadError: pass
`

// TestMappedFileCutLeavesNothing checks that nothing of an interpreter that
// a memory fault ended is left after Close: no goroutine, no descriptor and
// not the interpreter itself, whatever its threads were doing.
func TestMappedFileCutLeavesNothing(t *testing.T) {
	certs, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib", "test", "certdata"))
	if err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(certs); err == nil {
		certs = real
	}
	// The first use makes the pipe and the goroutine of os/signal.
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGWINCH)
	signal.Stop(c)

	for _, tt := range []struct {
		name, code string
	}{
		{"hash of threads", `
import hashlib; h = hashlib.sha256()
def more():
    while True: h.update(bytes(5000))
for _ in range(3): threading.Thread(target=more).start()
race(h.update)`},
		{"zstd workers", `
from compression import zstd
race(lambda m: zstd.compress(m, options={zstd.CompressionParameter.nb_workers: 4}))`},
		{"compile", `race(lambda m: compile(memoryview(m)[:6 * P], 'x', 'exec'), b'x = 1\n' * P)`},
		{"send", `
import socket; a, b = socket.socketpair()
def drain():
    while b.recv(1 << 20): pass
threading.Thread(target=drain).start()
race(a.sendall)`},
		{"send with timeout", `
import socket; a, b = socket.socketpair(); a.settimeout(3600)
def drain():
    while b.recv(1 << 20): pass
threading.Thread(target=drain).start()
race(lambda m: (a.sendall(m), a.sendmsg([m, m])))`},
		{"receive", `
import socket; a, b = socket.socketpair()
def fill():
    while True: b.sendall(bytes(1 << 16))
threading.Thread(target=fill).start()
race(lambda m: (a.recv_into(m), a.recvmsg_into([m]), a.recvfrom_into(memoryview(m)[P:])))`},
		{"waits", `
import select, socket, queue
a, b = socket.socketpair(); r, w = os.pipe()
for f in (lambda: a.recv(1), lambda: select.select([a, r], [], []), lambda: os.read(r, 1), queue.Queue().get,
          threading.Barrier(2).wait, threading.Semaphore(0).acquire, lambda: time.sleep(3600)):
    threading.Thread(target=f).start()
time.sleep(0.2); cut()[0]`},
		{"directories", "its = [os.scandir(RW) for _ in range(50)]; cut()[0]"},
		{"threads that open", `
import socket
def files():
    while True:
        os.close(os.open(RW, os.O_RDONLY)); os.listdir(RW); list(os.scandir(RW))
        for fd in os.pipe(): os.close(fd)
        open(os.path.join(RW, 'x'), 'w').close()
        with open(os.path.join(RW, 'y'), 'w+b') as f:
            f.truncate(P); mmap.mmap(f.fileno(), P).close()
def sockets():
    a, b = socket.socketpair()
    while True:
        socket.socket().close()
        for s in socket.socketpair(): s.close()
        socket.send_fds(a, [b'x'], [a.fileno()] * 3)
        for fd in socket.recv_fds(b, 1, 3)[1]: os.close(fd)
        a.dup().close()
for _ in range(6): threading.Thread(target=files).start(); threading.Thread(target=sockets).start()
time.sleep(0.05); cut()[0]`},
		{"sqlite backup", `
import sqlite3; c = sqlite3.connect(os.path.join(RW, 'db')); c.execute('create table t(x)')
c.backup(sqlite3.connect(os.path.join(RW, 'db2')), pages=1, progress=lambda *a: cut()[0])`},
		{"tls", tlsPair + `
shake(); c.write(b'x' * 100)
race(lambda m: (c.write(memoryview(m)[:16000]), s.read(5000, memoryview(m)[:5000]), s.read(16000)))`},
		{"tls callback", tlsPair + `
sctx.sni_callback = lambda *a: cut()[0]
shake()`},
		{"tls sockets", tlsPair + `
import socket; a, b = socket.socketpair()
def serve():
    s = sctx.wrap_socket(b, server_side=True)
    while True: s.sendall(s.recv(1 << 14))
threading.Thread(target=serve).start()
c = cctx.wrap_socket(a)
race(lambda m: (c.sendall(memoryview(m)[:1 << 14]), c.recv_into(memoryview(m)[1 << 14:1 << 15])))`},
		{"weakref callback", `
import gc, weakref
class A: pass
a = A(); w = weakref.ref(a, lambda r: cut()[0]); del a
while True: gc.collect(); time.sleep(0.01)`},
		{"async generator", `
import asyncio
async def g():
    try: yield 1
    finally: cut()[0]
async def main():
    async for x in g(): break
asyncio.run(main())`},
		{"asyncio thread", `
import asyncio
async def main(): await asyncio.gather(asyncio.to_thread(lambda: cut()[0]), asyncio.sleep(3600))
asyncio.run(main())`},
		{"asyncio wait", `
import asyncio
threading.Thread(target=lambda: (time.sleep(0.1), cut()[0])).start()
asyncio.run(asyncio.sleep(3600))`},
		{"pool", `
from concurrent.futures import ThreadPoolExecutor
with ThreadPoolExecutor(8) as p: list(p.map(lambda i: cut()[0], range(50)))`},
		{"pool of interpreters", `
from concurrent.futures import InterpreterPoolExecutor
with InterpreterPoolExecutor(3) as p: list(p.map(exec, [SUB + 'cut()[0]'] * 9, [{}] * 9))`},
		{"subinterpreter waits", `
from concurrent import interpreters; i = interpreters.create()
i.call_in_thread(exec, 'import time; time.sleep(3600)')
time.sleep(0.2); cut()[0]`},
		{"buffer of another interpreter", `
from concurrent import interpreters; i = interpreters.create(); m = cut()
i.prepare_main(v=memoryview(m)); i.exec('v[0]')`},
		{"queue of interpreters", `
from concurrent import interpreters; q = interpreters.create_queue()
q.put(memoryview(cut())); q.get()[0]`},
		{"import", `
open(os.path.join(RW, 'modx.py'), 'w').write('import sys, time; time.sleep(0.1); sys.cut()[0]')
sys.cut = cut; sys.path.insert(0, RW)
for _ in range(5): threading.Thread(target=__import__, args=('modx',)).start()
__import__('modx'); time.sleep(3600)`},
		{"buffered writer", `
import io
class R(io.RawIOBase):
    def writable(self): return True
    def write(self, b): return cut()[0]
w = io.BufferedWriter(R())
for _ in range(3): threading.Thread(target=w.write, args=(bytes(99999),)).start()
w.write(bytes(99999)); time.sleep(3600)`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fds, goroutines := openFDs(), runtime.NumGoroutine()
			interp := runUntilFault(t, tt.code, certs)
			left := func() bool { return interp.Value() != nil }
			if comesTrue(func() bool {
				runtime.GC()
				return !left() && openFDs() <= fds && runtime.NumGoroutine() <= goroutines
			}) {
				return
			}
			buf := make([]byte, 1<<20)
			t.Errorf("the interpreter is left: %v, %d descriptors, before %d, %d goroutines, before %d\n%s", left(),
				openFDs(), fds, runtime.NumGoroutine(), goroutines, buf[:runtime.Stack(buf, true)])
		})
	}
}

// runUntilFault runs code, which ends its interpreter or prints OSError, and
// closes the interpreter.
func runUntilFault(t *testing.T, code, certs string) weak.Pointer[vm.Interpreter] {
	it := startFaultInterpreter(t, func(o *Options) { o.Sandbox.Read = append(o.Sandbox.Read, certs) })
	code = "PRELUDE = " + pyStr(faultPrelude) + "\nCERT = " + pyStr(filepath.Join(certs, "keycert3.pem")) + racePrelude + code
	ctx, cancel := context.WithTimeout(context.Background(), hangTime)
	defer cancel()
	err := it.Exec(ctx, code)
	if ctx.Err() != nil || !errors.Is(err, ErrInterpreterEnded) && !(err == nil && strings.HasPrefix(it.stdout.String(), "OSError ")) {
		t.Errorf("error %v, stdout %q\nstderr:\n%s", err, it.stdout.String(), it.stderr.String())
	}
	closeSoon(t, it)
	return weak.Make(it.vmInterp)
}

// residentMemory returns the memory of the process, in bytes.
func residentMemory(t *testing.T) int {
	debug.FreeOSMemory()
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Skip("no ps: ", err)
	}
	kb, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	return kb << 10
}

// TestMappedFileCutSQLiteMemory checks that a call of SQLite that the end of
// its interpreter interrupts gives back its copy of a big buffer or of a big
// text, which is not in Go's memory.
func TestMappedFileCutSQLiteMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector keeps memory for each address that was in use")
	}
	const (
		size  = 32 << 20
		times = 6
	)
	setup := `
import sqlite3
f, m = mapped(` + strconv.Itoa(size) + ` // P)
db = sqlite3.connect(':memory:', check_same_thread=False)
def meanwhile(use):
    threading.Thread(target=use, daemon=True).start()
    time.sleep(0.01)
    cut()[0]
`
	for _, tt := range []struct{ name, code string }{
		{"deserialize", "f.truncate(len(m) // P // 2 * P); db.deserialize(m)"},
		{"parameter", "f.truncate(len(m) // P // 2 * P); db.execute('SELECT length(?)', (m,))"},
		{"statement", "sql = 'SELECT 1 --' + 'x' * len(m); meanwhile(lambda: db.execute(sql))"},
		{"script", "sql = 'SELECT 1 --' + 'x' * len(m); meanwhile(lambda: db.executescript(sql))"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The interpreters are collected before the memory is read.
			run := func() {
				interp := runUntilFault(t, setup+tt.code, t.TempDir())
				if !comesTrue(func() bool { runtime.GC(); return interp.Value() == nil }) {
					t.Error("the interpreter stays in memory")
				}
			}
			run()
			// The memory of the process rises by a buffer or two in one of the
			// first runs and stays there; what a call keeps comes each time.
			var more [3]int
			for i := range more {
				before := residentMemory(t)
				for range times {
					run()
				}
				if more[i] = residentMemory(t) - before; more[i] <= times*size/4 {
					return
				}
			}
			t.Errorf("bytes more after %d interpreters, three times: %d", times, more)
		})
	}
}

// TestCloseTLSOutput ends an interpreter while one thread sends the output of a TLS
// connection, whose peer does not read, and another one waits until it has sent it:
// the wait, which is that of a goroutine of its own, ends with the interpreter.
func TestCloseTLSOutput(t *testing.T) {
	certs, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib", "test", "certdata"))
	if err != nil {
		t.Fatal(err)
	}
	waits := func() int { return strings.Count(goroutineStacks(), "vm.cancel_lock.func1(") }
	for _, end := range []string{"pass", "import _mistake; _mistake.pointer()"} {
		it := startTestInterpreter(t, noSandbox)
		mustExec(t, it, `
import select, socket, ssl, threading, time
a, b = socket.socketpair()
server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); server.load_cert_chain(`+pyStr(filepath.Join(certs, "keycert.pem"))+`)
client = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); client.check_hostname = False; client.verify_mode = ssl.CERT_NONE
peer = []
thread = threading.Thread(target=lambda: peer.append(server.wrap_socket(b, server_side=True)))
thread.start()
c = client.wrap_socket(a); thread.join()
threading.Thread(target=c.sendall, args=(bytes(1 << 24),), daemon=True).start()
while select.select([], [c], [], 0)[1]: time.sleep(0.001)
threading.Thread(target=c.unwrap, daemon=True).start()
`)
		if !comesTrue(func() bool { return waits() == 1 }) {
			t.Fatalf("no thread waits for the one that sends\n%s", goroutineStacks())
		}
		if err := it.Exec(context.Background(), end); (err != nil) != (end != "pass") {
			t.Errorf("%s: %v", end, err)
		}
		closeSoon(t, it)
		if !comesTrue(func() bool { return waits() == 0 }) {
			t.Fatalf("after %s and Close a goroutine still waits\n%s", end, goroutineStacks())
		}
	}
}
