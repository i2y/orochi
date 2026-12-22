//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// The end of an interpreter whose code uses memory of a mapped file that is
// no longer there (runtime_end.go in internal/vm). Without it the signal
// ends the test process.

// faultPrelude defines cut(keep), a mapping of 8 pages whose file has been
// cut to keep pages, and wait(f), which waits until f() is true.
const faultPrelude = `
import mmap, os, sys, threading, time
P = mmap.PAGESIZE
def mapped(pages=8):
    path = os.path.join(RW, f'map{time.monotonic_ns()}')
    f = open(path, 'w+b', buffering=0)
    f.truncate(pages * P)
    return f, mmap.mmap(f.fileno(), pages * P)
def cut(keep=0):
    f, m = mapped()
    f.truncate(keep * P)
    return m
def wait(f):
    while not f():
        time.sleep(0.001)
`

// startFaultInterpreter starts an interpreter in a sandbox that may write
// to a directory of its own, RW in the code, with faultPrelude.
func startFaultInterpreter(t testing.TB, configure func(*Options)) *testInterpreter {
	t.Helper()
	rw := t.TempDir()
	it := startTestInterpreter(t, func(o *Options) {
		o.Path, o.Stdlib = nil, stdlib.FS
		o.Sandbox = &Sandbox{Write: []string{rw}}
		if configure != nil {
			configure(o)
		}
	})
	if err := it.Exec(context.Background(), "RW = "+pyStr(rw)+faultPrelude); err != nil {
		t.Fatal(err)
	}
	return it
}

// checkEnded checks that err is that of an ended interpreter, that a later
// Run gets it too, and that Close returns.
func checkEnded(t testing.TB, it *testInterpreter, err error) {
	t.Helper()
	if !errors.Is(err, ErrInterpreterEnded) {
		t.Errorf("error %v, want ErrInterpreterEnded\nstderr:\n%s", err, it.stderr.String())
	}
	if err := it.Exec(context.Background(), "pass"); !errors.Is(err, ErrInterpreterEnded) {
		t.Errorf("a later Run: %v", err)
	}
	closeSoon(t, it)
}

// closeSoon closes it and fails when that takes long.
func closeSoon(t testing.TB, it *testInterpreter) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- it.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close: %v", err)
		}
	case <-time.After(30 * time.Second):
		buf := make([]byte, 1<<20)
		t.Fatalf("Close does not return\n%s", buf[:runtime.Stack(buf, true)])
	}
}

// TestMappedFileCutAccess uses the lost memory in many ways: each ends its
// interpreter with an error, and another interpreter goes on meanwhile.
func TestMappedFileCutAccess(t *testing.T) {
	other := startFaultInterpreter(t, nil)
	defer closeSoon(t, other)
	stop := make(chan struct{})
	otherDone := make(chan error, 1)
	var rounds atomic.Int64
	go func() {
		for {
			select {
			case <-stop:
				otherDone <- nil
				return
			default:
			}
			if err := other.Exec(context.Background(), `
f, m = mapped(1)
m[:5] = b'hello'
assert sorted([bytes(m[:5]), b'a']) == [b'a', b'hello']
import hashlib, sqlite3
hashlib.sha256(m).digest()
c = sqlite3.connect(':memory:'); c.execute('select 1').fetchall(); c.close()
m.close(); f.close(); os.unlink(f.name)
`); err != nil {
				otherDone <- err
				return
			}
			rounds.Add(1)
		}
	}()

	for _, c := range []struct{ name, code string }{
		{"index", "cut()[5]"},
		{"last page", "m = cut(1); m[5]; m[-1]"},
		{"store", "cut()[5] = 1"},
		{"slice", "cut()[:]"},
		{"step", "cut()[::7]"},
		{"store slice", "m = cut(); m[:] = bytes(len(m))"},
		{"read", "cut().read()"},
		{"readline", "cut().readline()"},
		{"write", "cut().write(b'x' * 100)"},
		{"move", "cut().move(0, 100, 100)"},
		{"find", "cut().find(b'abc')"},
		{"rfind", "cut().rfind(b'abc')"},
		{"iterate", "for x in memoryview(cut()): pass"},
		{"bytes", "bytes(cut())"},
		{"bytearray", "bytearray(cut())"},
		{"extend", "bytearray().extend(memoryview(cut()))"},
		{"join", "b''.join([b'x', memoryview(cut())])"},
		{"concat", "b'x' + memoryview(cut())"},
		{"compare", "memoryview(cut()) == bytes(8 * P)"},
		{"tolist", "memoryview(cut()).tolist()"},
		{"cast", "memoryview(cut()).cast('d')[3]"},
		{"hash", "hash(memoryview(cut()).toreadonly())"},
		{"hex", "memoryview(cut()).hex()"},
		{"decode", "str(cut(), 'utf-8')"},
		{"int", "int.from_bytes(memoryview(cut())[:8])"},
		{"float", "float(memoryview(cut()))"},
		{"struct", "import struct; struct.unpack_from('d', cut())"},
		{"pack_into", "import struct; struct.pack_into('d', cut(), 0, 1.5)"},
		{"array", "import array; array.array('B').frombytes(cut())"},
		{"re", "import re; re.search(b'a.c', cut())"},
		{"hashlib", "import hashlib; hashlib.sha256(cut())"},
		{"md5 update", "import hashlib; h = hashlib.md5(); h.update(cut())"},
		{"hmac", "import hmac; hmac.digest(b'k', cut(), 'sha256')"},
		{"crc32", "import zlib; zlib.crc32(cut())"},
		{"compress", "import zlib; zlib.compress(cut())"},
		{"compressobj", "import zlib; zlib.compressobj().compress(cut())"},
		{"bz2", "import bz2; bz2.compress(cut())"},
		{"lzma", "import lzma; lzma.compress(cut())"},
		{"zstd", "from compression import zstd; zstd.compress(cut())"},
		{"base64", "import base64; base64.b64encode(cut())"},
		{"inet_ntop", "import socket; socket.inet_ntop(socket.AF_INET6, memoryview(cut())[:16])"},
		{"BytesIO", "import io; io.BytesIO().write(cut())"},
		{"BytesIO readinto", "import io; io.BytesIO(bytes(100)).readinto(cut())"},
		{"buffered write", "f = open(os.path.join(RW, 'w'), 'wb'); f.write(memoryview(cut())[:100])"},
		{"buffered readinto", "f = open(os.path.join(RW, 'w'), 'w+b'); f.write(bytes(999)); f.seek(0); f.read(1); f.readinto(memoryview(cut())[:100])"},
		{"sort key", "[3, 1, 2].sort(key=lambda x: cut()[0])"},
		{"sort compare", "class K:\n    def __lt__(self, o): return cut()[0]\nsorted([K(), K(), K()])"},
		{"__hash__", "class K:\n    def __hash__(self): return cut()[0]\n{K(): 1}"},
		{"__eq__", "class K:\n    def __hash__(self): return 1\n    def __eq__(self, o): return cut()[0]\n{K(): 1, K(): 2}"},
		{"__del__", "import gc\nclass K:\n    def __del__(self): cut()[0]\nfor _ in range(1000): K(); gc.collect(); time.sleep(0.01)"},
		{"generator", "def g():\n    try: yield cut()[0]\n    finally: print('no')\nnext(g())"},
		{"except", "try: cut()[0]\nexcept BaseException: print('no')\nfinally: print('no')"},
		{"import", "import sys\nclass F:\n    def find_spec(self, *a): return cut()[0]\nsys.meta_path.insert(0, F()); import nothing"},
		{"marshal", "import marshal; marshal.loads(cut())"},
		{"pickle", "import pickle; pickle.loads(memoryview(cut()))"},
		{"exec", "exec(bytes(cut()))"},
		{"sqlite", "import sqlite3; sqlite3.connect(':memory:').execute('select ?', (memoryview(cut()),))"},
		{"sqlite function", "import sqlite3; c = sqlite3.connect(os.path.join(RW, 'db')); c.create_function('f', 0, lambda: cut()[0]); c.execute('select f()').fetchall()"},
		{"sqlite step", "import sqlite3; c = sqlite3.connect(os.path.join(RW, 'db'))\nclass A:\n    def step(self, x): cut()[0]\n    def finalize(self): return 1\nc.create_aggregate('f', 1, A); c.execute('select f(1)').fetchall()"},
		{"tls bio", "import ssl; ssl.MemoryBIO().write(cut())"},
		{"stdout", "sys.stdout.write('x'); sys.stdout.write(str(memoryview(cut())[:9], 'latin-1'))"},
		{"release_buffer", "class B:\n    def __buffer__(self, f): return memoryview(b'x')\n    def __release_buffer__(self, v): print('no')\nmemoryview(cut()) == memoryview(B()); b''.join([B(), cut()])"},
		{"thread", "t = threading.Thread(target=lambda: cut()[0]); t.start(); t.join(); print('no')"},
		{"daemon thread", "t = threading.Thread(target=lambda: cut()[0], daemon=True); t.start()\nwhile True: pass"},
		{"thread with lock", "l = threading.Lock()\ndef f():\n    with l:\n        time.sleep(0.05); cut()[0]\nthreading.Thread(target=f).start(); time.sleep(0.01)\nl.acquire(); print('no')"},
		{"thread, sleep", "threading.Thread(target=lambda: cut()[0]).start(); time.sleep(60); print('no')"},
		{"thread, event", "threading.Thread(target=lambda: cut()[0]).start(); threading.Event().wait(); print('no')"},
		{"thread, queue", "import queue; threading.Thread(target=lambda: cut()[0]).start(); queue.SimpleQueue().get(); print('no')"},
		{"thread, long loop", "threading.Thread(target=lambda: cut()[0]).start(); sum(x for x in iter(int, 1)); print('no')"},
		{"thread, query", "import sqlite3; threading.Thread(target=lambda: cut()[0]).start(); sqlite3.connect(':memory:').execute('with recursive t(x) as (select 1 union all select x+1 from t) select count(*) from t').fetchall(); print('no')"},
		{"subinterpreter", "from concurrent import interpreters; i = interpreters.create(); i.exec('RW = ' + repr(RW) + '\\n' + PRELUDE + 'cut()[0]'); print('no')"},
		{"subinterpreter thread", "from concurrent import interpreters; i = interpreters.create(); i.call_in_thread(exec, 'RW = ' + repr(RW) + '\\n' + PRELUDE + 'cut()[0]')\ntime.sleep(60); print('no')"},
	} {
		t.Run(c.name, func(t *testing.T) {
			it := startFaultInterpreter(t, nil)
			if err := it.Exec(context.Background(), "PRELUDE = "+pyStr(faultPrelude)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			start := time.Now()
			err := it.Exec(ctx, c.code)
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("the Run ended after %v", d)
			}
			checkEnded(t, it, err)
			if got := it.stdout.String(); strings.Contains(got, "no") {
				t.Errorf("the code went on: %q", got)
			}
		})
	}
	n := rounds.Load()
	for i := 0; i < 1000 && rounds.Load() == n; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if rounds.Load() == n {
		t.Errorf("the other interpreter does not go on")
	}
	close(stop)
	if err := <-otherDone; err != nil {
		t.Errorf("the other interpreter: %v", err)
	}
}

// TestMappedFileCutRuns checks the other Runs of an interpreter that ends:
// one that computes, those that wait, and one that begins later.
func TestMappedFileCutRuns(t *testing.T) {
	it := startFaultInterpreter(t, nil)
	if err := it.Exec(context.Background(), "import threading; lock = threading.Lock(); lock.acquire(); started = []"); err != nil {
		t.Fatal(err)
	}
	codes := []string{"while True: pass", "lock.acquire()", "time.sleep(60)", "threading.Condition().acquire() and lock.acquire()"}
	errs := make(chan error, len(codes))
	for _, code := range codes {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			if err := it.Exec(ctx, "started.append(1); "+strings.ReplaceAll(code, "while", "\nwhile")); !errors.Is(err, ErrInterpreterEnded) {
				errs <- fmt.Errorf("%s: %v", code, err)
				return
			}
			errs <- nil
		}()
	}
	err := it.Exec(context.Background(), fmt.Sprintf("wait(lambda: len(started) == %d); time.sleep(0.05); cut()[0]", len(codes)))
	for range codes {
		select {
		case err := <-errs:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(20 * time.Second):
			buf := make([]byte, 1<<20)
			t.Fatalf("a Run does not end\n%s", buf[:runtime.Stack(buf, true)])
		}
	}
	checkEnded(t, it, err)
}

// TestMappedFileCutHostCall checks a fault under functions of the host: one
// that calls Python code and cleans up in a deferred call, one that
// recovers the panic, and one that runs without the GIL.
func TestMappedFileCutHostCall(t *testing.T) {
	var cleaned atomic.Int64
	module := NewModule("host", Members{
		"call": Func("call", func(th *Thread, args Args) (Object, error) {
			defer cleaned.Add(1)
			return th.Call(args.Arg(0))
		}),
		"swallow": Func("swallow", func(th *Thread, args Args) (res Object, err error) {
			defer func() {
				if recover() != nil {
					res, err = th.NewInt(1), nil
				}
			}()
			return th.Call(args.Arg(0))
		}),
	})
	for _, code := range []string{"import host; host.call(lambda: cut()[0])",
		"import host; threading.Thread(target=host.call, args=(lambda: cut()[0],)).start(); time.sleep(60)"} {
		cleaned.Store(0)
		it := startFaultInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		checkEnded(t, it, it.Exec(ctx, code))
		cancel()
		if cleaned.Load() != 1 {
			t.Errorf("%s: %d deferred calls of the host", code, cleaned.Load())
		}
	}
	it := startFaultInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	if err := it.Exec(context.Background(), "import host; assert host.swallow(lambda: cut()[0]) == 1; assert 1 + 1 == 2"); err != nil && !errors.Is(err, ErrInterpreterEnded) {
		t.Errorf("a host function that recovers: %v", err)
	}
	closeSoon(t, it)
}

// TestMappedFileCutHostPanic checks that the panics of the host still reach
// it, with the setting of debug.SetPanicOnFault that it had.
func TestMappedFileCutHostPanic(t *testing.T) {
	it := startFaultInterpreter(t, nil)
	defer closeSoon(t, it)
	for _, want := range []any{"mine", (*int)(nil)} {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("the panic of the host is lost")
				}
			}()
			it.Run(context.Background(), func(*Thread) error {
				if p, ok := want.(*int); ok {
					*p = 1
				}
				panic(want)
			})
		}()
	}
	if err := it.Exec(context.Background(), "x = 1"); err != nil {
		t.Errorf("after the panics: %v", err)
	}
	for _, set := range []bool{true, false} {
		old := debug.SetPanicOnFault(set)
		it.Exec(context.Background(), "x = 1")
		if got := debug.SetPanicOnFault(old); got != set {
			t.Errorf("the host's SetPanicOnFault(%v) is %v after a Run", set, got)
		}
	}
}

// TestMappedFileCutHostPanicMeanwhile checks the panics of host functions that
// come while the interpreter ends, or through a call of SQLite.
func TestMappedFileCutHostPanicMeanwhile(t *testing.T) {
	var it *testInterpreter
	module := NewModule("host", Members{
		"wait": Func("wait", func(th *Thread, args Args) (Object, error) {
			th.Detach(func() {
				for !vm.PyInterpreterState_HasEnded(it.vmInterp) {
					time.Sleep(time.Millisecond)
				}
				panic("mine")
			})
			return None, nil
		}),
		"panic": Func("panic", func(*Thread, Args) (Object, error) { panic("mine") }),
	})
	run := func(code string) (r any, err error) {
		defer func() { r = recover() }()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return nil, it.Exec(ctx, code)
	}
	it = startFaultInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	if r, err := run("import host; threading.Thread(target=lambda: (time.sleep(0.05), cut()[0])).start(); host.wait()"); r != "mine" {
		t.Errorf("the panic of the host became %v, error %v", r, err)
	}
	checkEnded(t, it, it.Exec(context.Background(), "pass"))

	it = startFaultInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	if r, err := run("import host, sqlite3; c = sqlite3.connect(':memory:'); c.create_function('f', 0, host.panic); c.execute('select f()')"); r != "mine" {
		t.Errorf("the panic of the host through SQLite became %v, error %v", r, err)
	}
	if err := it.Exec(context.Background(), "x = 1"); err != nil {
		t.Errorf("after the panic: %v", err)
	}
	closeSoon(t, it)
}

// errorFunc is an error whose text a function of the host makes.
type errorFunc func() string

func (f errorFunc) Error() string { return f() }

// TestMappedFileCutHostRecovers checks functions of the host that recover a
// fault that came while the thread had released the GIL: the interpreter ends
// when they use it again, or return.
func TestMappedFileCutHostRecovers(t *testing.T) {
	var after atomic.Int64
	module := NewModule("host", Members{
		"after": Func("after", func(*Thread, Args) (Object, error) { after.Add(1); return None, nil }),
		"use": Func("use", func(th *Thread, args Args) (res Object, err error) {
			defer func() {
				if recover() != nil {
					res, err = th.NewInt(1), nil
				}
			}()
			return th.Call(args.Arg(0))
		}),
		"iter": Func("iter", func(th *Thread, args Args) (Object, error) {
			return None, th.Iter(args.Arg(1), func(Object) error {
				defer func() { recover() }()
				th.Call(args.Arg(0))
				return nil
			})
		}),
		"error": Func("error", func(th *Thread, args Args) (Object, error) {
			return None, errorFunc(func() string {
				defer func() { recover() }()
				th.Call(args.Arg(0))
				return ""
			})
		}),
	})
	for _, call := range []string{"host.use(fault)", "host.iter(fault, (host.after() for _ in range(3)))", "host.error(fault)"} {
		after.Store(0)
		it := startFaultInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
		var r any
		err := func() error {
			defer func() { r = recover() }()
			return it.Exec(context.Background(), "import hashlib, host; m = cut()\ndef fault(): hashlib.sha256(m)\n"+call+"\nhost.after()")
		}()
		if r != nil {
			t.Errorf("%s: panic %v", call, r)
		}
		if n := after.Load(); n > 1 || n == 1 && !strings.Contains(call, "iter") {
			t.Errorf("%s: the code went on", call)
		}
		checkEnded(t, it, err)
	}
}

// TestMappedFileCutClose checks what Close gives back: descriptors, locks of
// SQLite, goroutines and the memory of the interpreter. It runs no Python
// code.
func TestMappedFileCutClose(t *testing.T) {
	ends := func() (wp weak.Pointer[vm.Interpreter]) {
		it := startFaultInterpreter(t, nil)
		err := it.Exec(context.Background(), `
import atexit, socket, sqlite3, weakref
class D:
    def __del__(self): print('no')
d = D(); cycle = D(); cycle.c = cycle
weakref.finalize(d, print, 'no')
atexit.register(print, 'no')
w = open(os.path.join(RW, 'lost'), 'w'); w.write('no')
fds = [open(os.path.join(RW, 'f'), 'wb') for _ in range(20)] + list(socket.socketpair())
db = sqlite3.connect(os.path.join(RW, 'db'), isolation_level=None)
db.execute('create table t(x)'); db.execute('begin immediate'); db.execute('insert into t values (1)')
rows = db.execute('with recursive t(x) as (select 1 union all select x+1 from t) select x from t'); next(rows)
def later():
    db2 = sqlite3.connect(':memory:'); time.sleep(0.05); cut()[0]
threading.Thread(target=later).start()
threading.Event().wait()
`)
		wp = weak.Make(it.vmInterp)
		db := ""
		if m, e := filepath.Glob(filepath.Join(filepath.Dir(t.TempDir()), "*", "db")); e == nil && len(m) != 0 {
			db = m[len(m)-1]
		}
		checkEnded(t, it, err)
		if got := it.stdout.String(); got != "" {
			t.Errorf("Close ran Python code: %q", got)
		}
		if db != "" {
			second := startFaultInterpreter(t, func(o *Options) { o.Sandbox = nil })
			if err := second.Exec(context.Background(), "import sqlite3; c = sqlite3.connect("+pyStr(db)+", timeout=0); c.execute('insert into t values (2)'); c.commit(); assert c.execute('select x from t').fetchall() == [(2,)]; c.close()"); err != nil {
				t.Errorf("the database after the end: %v", err)
			}
			closeSoon(t, second)
		} else {
			t.Errorf("no database")
		}
		return wp
	}
	ends()
	runtime.GC()
	time.Sleep(100 * time.Millisecond)
	fds, goroutines := openFDs(), runtime.NumGoroutine()
	var alive []weak.Pointer[vm.Interpreter]
	for range 5 {
		alive = append(alive, ends())
	}
	left := 0
	for range 100 {
		runtime.GC()
		left = 0
		for _, wp := range alive {
			if wp.Value() != nil {
				left++
			}
		}
		if left == 0 && openFDs() <= fds && runtime.NumGoroutine() <= goroutines {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if left != 0 {
		t.Errorf("%d of %d ended interpreters stay in memory", left, len(alive))
	}
	if n := openFDs(); n > fds {
		t.Errorf("%d open descriptors, before %d", n, fds)
	}
	if n := runtime.NumGoroutine(); n > goroutines {
		buf := make([]byte, 1<<20)
		t.Errorf("%d goroutines, before %d\n%s", n, goroutines, buf[:runtime.Stack(buf, true)])
	}
}

// TestMappedFileCutInClose checks a fault in the finalization.
func TestMappedFileCutInClose(t *testing.T) {
	for _, code := range []string{
		"import atexit; atexit.register(lambda: cut()[0])",
		"threading.Thread(target=lambda: (time.sleep(0.05), cut()[0])).start()",
		"class D:\n    def __del__(self): cut()[0]\nd = D()",
	} {
		it := startFaultInterpreter(t, nil)
		if err := it.Exec(context.Background(), code); err != nil {
			t.Errorf("%s: %v", code, err)
		}
		closeSoon(t, it)
	}
}
