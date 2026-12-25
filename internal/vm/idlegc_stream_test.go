//go:build darwin || linux

package vm

import (
	"testing"
	"time"
)

// TestIdleStreamInUse: all threads of an interpreter without signals wait, one of them in
// the finalizer of a file object that writes to a full pipe. The idle collector finds
// another file object over the same stream in the queue and leaves it, as it would close
// the stream. It is closed when the first one is done, and the reader sees the end.
func TestIdleStreamInUse(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	g.finalizesElsewhere("_io.BufferedWriter")
	g.def("left", func(ts *ThreadState) Value {
		// A look with the GIL now and then is no work that keeps the collector away.
		if !comesTrue(func() bool {
			fs.deferred = false
			save := PyEval_SaveThread(ts)
			time.Sleep(5 * idle_interval)
			PyEval_RestoreThread(save)
			return fs.deferred
		}) {
			t.Error("the idle collector does not find the file object")
		}
		return PyLong_FromLong(int64(fs.finalizerQueueLen()))
	})
	idle_start(g.ts, nil)
	defer idle_stop(g.ts)
	returns(t, func() {
		if err := g.run(g.ts, `
import gc, io, os, threading
r, w = os.pipe()
def drop():
    raw = io.FileIO(w, "w"); full = io.BufferedWriter(raw, 1 << 20); full.write(b"p" * 200000)
    io.BufferedWriter(raw)
def run(): main_waits(); drop(); gc.collect()
thread = threading.Thread(target=run); thread.start(); finalizer_runs()
assert left() >= 1
n = 0
while data := os.read(r, 100000): n += len(data)
thread.join(); os.close(r)
assert n == 200000, n
`); err != "" {
			t.Error(err)
		}
	})
}
