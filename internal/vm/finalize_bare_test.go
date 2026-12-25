//go:build darwin || linux

package vm

import (
	"context"
	"testing"
	"time"
)

// afterCancelledRun makes objects with src, whose function drop drops n of them or whose
// list kept holds them, and has a cancelled Run leave out their finalizers at each place
// that does so. Then check runs, a statement of Python: no Python code of a finalizer
// has noted a call in calls, neither then nor later.
func afterCancelledRun(t *testing.T, src string, n int, check string) {
	for _, c := range []struct {
		name string
		kept bool
		at   func(ts *ThreadState, fs *finalizerState)
	}{
		{"interrupt", false, func(ts *ThreadState, fs *finalizerState) { fs.dropInterrupted(ts) }},
		{"interrupt after a pass", false, func(ts *ThreadState, fs *finalizerState) {
			fs.mergeQueue(ts, true)
			fs.dropInterrupted(ts)
		}},
		{"idle after an interrupt", false, func(ts *ThreadState, fs *finalizerState) {
			for fs.runQueueNative(ts) != 0 {
			}
			// The last call has found nothing, and remembers that.
			fs.dropInterrupted(ts)
			if fs.runQueueNative(ts) == 0 {
				t.Error("the collector of an idle run does not see what is left")
			}
		}},
		{"pass", false, func(ts *ThreadState, fs *finalizerState) { runPendingFinalizers(ts) }},
		{"walk", false, func(ts *ThreadState, fs *finalizerState) {
			fs.runQueueWhere(ts, func(q *finQueued) bool { return true }, nil)
		}},
		{"exit", true, func(ts *ThreadState, fs *finalizerState) { finalizeLiveObjects(ts, fs.stdioSeq) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newGILTest(t)
			fs := &g.ts.interp.fin
			g.must("calls = []\n" + src)
			g.nothingWaits()
			if c.kept {
				g.must("kept = made()")
			} else {
				g.must("def drop(): made()\ndrop()")
				if !comesTrue(func() bool {
					python_sweep_all_frames(g.ts)
					collectGoGarbage()
					return fs.finalizerQueueLen() >= n
				}) {
					t.Fatalf("%d of %d objects are found", fs.finalizerQueueLen(), n)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			PyThreadState_WatchContext(g.ts, ctx, time.Hour)
			cancel()
			if !comesTrue(func() bool { return PyThreadState_CancelPending(g.ts) }) {
				t.Fatal("the interrupt is not due")
			}
			c.at(g.ts, fs)
			PyThreadState_Cancellation(g.ts).Release()
			PyThreadState_UnwatchContext(g.ts)
			runPendingFinalizers(g.ts)
			if n := fs.finalizerQueueLen(); n != 0 {
				t.Errorf("%d finalizers wait", n)
			}
			g.must(check + "\nassert not calls, calls")
		})
	}
}

// TestCancelledViews: a cancelled Run leaves out the method __release_buffer__ of a
// dropped view, and the object under it is not locked any more.
func TestCancelledViews(t *testing.T) {
	afterCancelledRun(t, `
class B(bytearray):
    def __release_buffer__(self, view): calls.append("B")
class W:
    def __init__(self): self.data = bytearray(4)
    def __buffer__(self, flags): return memoryview(self.data)
    def __release_buffer__(self, view): calls.append("W")
class S(bytearray):
    def __buffer__(self, flags): return super().__buffer__(flags)
    def __release_buffer__(self, view): calls.append("S")
class D:
    def __del__(self): calls.append("D")
b = B(4); w = W(); s = S(4)
def made(): return [f() for _ in range(3) for f in (lambda: memoryview(b), D, lambda: memoryview(w), lambda: memoryview(s))]
`, 12, "b.append(1); s.append(1)")
}

// TestCancelledDescriptors: a cancelled Run leaves out the __del__ method of a dropped
// file object or socket, and does not let the method close() of a class run, and the
// descriptors are closed.
func TestCancelledDescriptors(t *testing.T) {
	afterCancelledRun(t, `
import io, os, socket
class F(io.FileIO):
    def __del__(self): calls.append("F"); super().__del__()
class S(socket.socket):
    def __del__(self): calls.append("S"); super().__del__()
class C(io.FileIO):
    def close(self): super().close()
r, w = os.pipe(); os.set_blocking(r, False)
r2, w2 = os.pipe(); os.set_blocking(r2, False)
a, b = socket.socketpair(); a, b = a.detach(), b.detach(); os.set_blocking(b, False)
def made():
    global w, w2, a
    objs = [F(w, "w"), S(fileno=a), C(w2, "w")]; w = w2 = a = None
    return objs
`, 3, `
assert os.read(r, 1) == os.read(b, 1) == os.read(r2, 1) == b"" # the other ends are closed
os.close(r); os.close(b); os.close(r2)`)
}
