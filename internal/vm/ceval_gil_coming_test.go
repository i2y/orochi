package vm

import (
	"runtime"
	"testing"
)

// TestGILComing: the number of the threads that are about to take the GIL is 0
// again when threads have been woken, have waited in vain and have waited for the
// GIL; a thread that sleeps in a lock does not count, and one that was woken does.
func TestGILComing(t *testing.T) {
	a := newAttrTest(t)
	gil := a.ts.interp.ceval.gil
	a.run(`
import queue, sys, threading, time
sys.setswitchinterval(1e-5)

def work(n):
    for i in range(n):
        tasks.get()()
        done.put(i)

def busy():
    for i in range(3000):
        pass

def times_out():
    try:
        nothing.get(timeout=1e-5)
    except queue.Empty:
        pass
    lock.acquire(timeout=1e-5)

lock = threading.Lock()
lock.acquire()
nothing, tasks, done = queue.Queue(), queue.SimpleQueue(), queue.Queue()
threads = [threading.Thread(target=work, args=(150,)) for i in range(4)]
for t in threads:
    t.start()
for i in range(600):
    tasks.put([busy, times_out, int][i % 3])
for i in range(600):
    done.get()
for t in threads:
    t.join()

ready = threading.Lock()
ready.acquire()
sleeper = threading.Thread(target=ready.acquire)
sleeper.start()
`)
	ready := a.eval("ready")
	save := PyEval_SaveThread(a.ts)
	waitParked(t, &cast[lockobject](ready.O).lock)
	PyEval_RestoreThread(save) // the sleeper has released the GIL
	if n := gil.coming.Load(); n != 0 {
		t.Errorf("%d threads come, when one sleeps in a lock", n)
	}
	save = PyEval_SaveThread(a.ts)
	if gil_lets_others_run(a.ts) {
		t.Error("a thread that sleeps in a lock is to run")
	}
	PyEval_RestoreThread(save)
	a.run("ready.release()")
	save = PyEval_SaveThread(a.ts)
	gil_lets_others_run(a.ts)
	PyEval_RestoreThread(save)
	a.run("sleeper.join()")
	if n := gil.coming.Load(); n != 0 {
		t.Errorf("%d threads come, when none is there", n)
	}
}

// TestEventWaitBesideThreads: an event loop beside a thread that computes waits as
// long as it is told, and gets the answers of a thread that it gives work, also
// when goroutines of the host are always ready to run.
func TestEventWaitBesideThreads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("select takes sockets only")
	}
	a := newAttrTest(t)
	a.run(`
import os, queue, selectors, threading, time
r, w = os.pipe()
sel = selectors.DefaultSelector()
sel.register(r, selectors.EVENT_READ)
running, tasks = True, queue.SimpleQueue()

def busy():
    while running:
        pass

def answers():
    while tasks.get():
        os.write(w, b"x")

def times_out():
    for timeout in 0.001, 0.01, 0.03:
        start = time.monotonic()
        assert sel.select(timeout) == []
        # epoll's timeout is one of milliseconds
        assert time.monotonic() - start >= timeout - 0.001

def asks(n, timeout=None):
    for i in range(n):
        tasks.put(1)
        while not (found := sel.select(timeout)):
            assert timeout
        assert len(found) == 1 and os.read(r, 10) == b"x"

worker = threading.Thread(target=answers)
worker.start()
times_out()
asks(200)
asks(200, 0.001)
thread = threading.Thread(target=busy)
thread.start()
times_out()
asks(20)
asks(20, 0.001)
running = False
thread.join()
`)
	stop := make(chan struct{})
	defer close(stop)
	for range 2 * runtime.GOMAXPROCS(0) {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					runtime.Gosched()
				}
			}
		}()
	}
	a.run(`
times_out()
asks(200)
asks(200, 0.001)
tasks.put(0)
worker.join()
sel.close()
os.close(r)
os.close(w)
`)
}
