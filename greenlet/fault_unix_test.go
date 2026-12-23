//go:build darwin || linux

package greenlet_test

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// TestFaultEndsGreenlets: when the memory of a mapped file goes away under the
// interpreter, which ends its Run, the greenlets of all threads end without
// running their code, whichever goroutine finds it.
func TestFaultEndsGreenlets(t *testing.T) {
	const setup = `
import mmap, os, sqlite3, threading, time, greenlet, host
def cut():
    path = os.path.join(RW, f'map{time.monotonic_ns()}')
    f = open(path, 'w+b', buffering=0)
    f.truncate(8 * mmap.PAGESIZE)
    m = mmap.mmap(f.fileno(), 8 * mmap.PAGESIZE)
    f.truncate(0)
    return m
`
	const inSQLite = `
def in_sqlite():
    c = sqlite3.connect(":memory:")
    c.create_function("waits", 1, waits)
    c.execute("select waits('d')").fetchall()
g = greenlet.greenlet(in_sqlite)
g.switch()
gs.append(g)
`
	const thread = `
def thread(f):
    exec(source, dict(globals())) # the main thread keeps its gs
    f()
source = """` + waiting + inSQLite + `"""
`
	for _, test := range []struct{ name, code string }{
		{"in main", waiting + inSQLite + "cut()[5]"},
		{"in a greenlet", waiting + inSQLite + "greenlet.greenlet(lambda: cut()[5]).switch()"},
		{"in a greenlet in SQLite", waiting + `
def faults():
    c = sqlite3.connect(":memory:")
    c.create_function("f", 0, lambda: cut()[5])
    c.execute("select f()")
greenlet.greenlet(faults).switch()`},
		{"in a thread", thread + waiting + "t = threading.Thread(target=thread, args=(lambda: cut()[5],)); t.start(); t.join()"},
		{"in a greenlet of a thread", thread + waiting + `
t = threading.Thread(target=thread, args=(lambda: greenlet.greenlet(lambda: cut()[5]).switch(),)); t.start(); t.join()`},
		{"in main, with a thread", thread + `
ready = threading.Event()
def sleeps():
    ready.set()
    while True: time.sleep(0.01)
threading.Thread(target=thread, args=(lambda: greenlet.greenlet(sleeps).switch(),)).start()
ready.wait()
` + waiting + "cut()[5]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := runtime.NumGoroutine()
			rw := t.TempDir()
			h := newHost(t, orochi.Options{Sandbox: &orochi.Sandbox{Write: []string{rw}}})
			if err := h.it.Exec(context.Background(), "RW = "+strconv.Quote(rw)+setup); err != nil {
				t.Fatal(err)
			}
			err := h.it.Exec(context.Background(), test.code)
			if !errors.Is(err, orochi.ErrInterpreterEnded) {
				t.Errorf("error %v, want ErrInterpreterEnded", err)
			}
			done := make(chan error, 1)
			go func() { done <- h.it.Close() }()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(30 * time.Second):
				buf := make([]byte, 1<<20)
				t.Fatalf("Close does not return\n%s", buf[:runtime.Stack(buf, true)])
			}
			waitGoroutines(t, before)
			for _, s := range h.log {
				if s != "a b c" && s != "call ends" {
					t.Errorf("a greenlet has run: %s", s)
				}
			}
		})
	}
}
