package orochi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// cancelWithFinalizers runs a program that calls D, a class or a function that
// src defines, n times, which drops what it makes, collects that, and cancels
// the Run while the finalizers and callbacks are queued: the first finalizer
// waits for the cancellation. It fails the test when the Run does not end.
func cancelWithFinalizers(t *testing.T, it *testInterpreter, src string, n int) {
	t.Helper()
	percent := debug.SetGCPercent(-1)
	defer func() { debug.SetGCPercent(percent) }()
	var pipes [4]*os.File
	for i := 0; i < len(pipes); i += 2 {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		defer w.Close()
		pipes[i], pipes[i+1] = r, w
	}
	r, w, goOn := pipes[0], pipes[1], pipes[3]
	src += fmt.Sprintf(`
import os, time
class First:
    def __del__(self): os.write(%[1]d, b"f"); time.sleep(3600)
First()
for i in range(%[2]d): D()
os.write(%[1]d, b"x")
os.read(%[3]d, 1) # until all of them are queued
while True: pass
`, w.Fd(), n, pipes[2].Fd())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- it.Run(ctx, func(th *Thread) error { return th.Exec(src) }) }()
	for _, collect := range []bool{true, false} {
		if _, err := r.Read(make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		if collect {
			runtime.GC()
			waitGoFinalizers(t)
			debug.SetGCPercent(percent)
			if _, err := goOn.Write([]byte{0}); err != nil {
				t.Fatal(err)
			}
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) && (err == nil || !strings.Contains(err.Error(), "KeyboardInterrupt")) {
			t.Fatalf("the Run returned %v", err)
		}
	case <-time.After(hangTime):
		t.Fatal("the Run does not end after its context")
	}
}

// waitGoFinalizers waits until Go has run the cleanups and finalizers that it
// has queued, which queue those of Python.
func waitGoFinalizers(t *testing.T) {
	t.Helper()
	s := []metrics.Sample{
		{Name: "/gc/cleanups/queued:cleanups"}, {Name: "/gc/cleanups/executed:cleanups"},
		{Name: "/gc/finalizers/queued:finalizers"}, {Name: "/gc/finalizers/executed:finalizers"},
	}
	for start := time.Now(); time.Since(start) < time.Minute; time.Sleep(time.Millisecond) {
		metrics.Read(s)
		if s[1].Value.Uint64() >= s[0].Value.Uint64() && s[3].Value.Uint64() >= s[2].Value.Uint64() {
			return
		}
	}
	t.Fatal("Go has not run the finalizers in a minute")
}

// TestCancelFinalizerQueue checks that the end of a Run does not wait for the
// finalizers and the callbacks of weak references that a collection has queued.
func TestCancelFinalizerQueue(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"finalizers", "class D:\n    def __del__(self): raise ValueError"},
		{"callbacks", `
import weakref
class Object: pass
refs = []
def callback(ref): raise ValueError
def D(): refs.append(weakref.ref(Object(), callback))`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it := startTestInterpreter(t, func(o *Options) { o.Stderr = nil })
			cancelWithFinalizers(t, it, tc.src, 200000)
		})
	}
}

// TestCancelGivesBuffersBack checks that a cancelled Run, which leaves out the methods
// __release_buffer__ of dropped views, leaves the object under them unlocked.
func TestCancelGivesBuffersBack(t *testing.T) {
	it := startTestInterpreter(t, nil)
	cancelWithFinalizers(t, it, `
calls = 0
class Buffer(bytearray):
    def __release_buffer__(self, view):
        global calls
        calls += 1
buffer = Buffer(4)
def D(): memoryview(buffer)`, 1000)
	runtime.GC()
	waitGoFinalizers(t)
	if err := it.Exec(context.Background(), "import gc; gc.collect(); buffer.append(1); assert calls < 1000, calls"); err != nil {
		t.Error(err)
	}
}

// TestCancelFinalizersDropped checks that the finalizers and callbacks that wait
// when a Run is cancelled do not run afterwards: not in its finally blocks,
// which have their grace, not in the next Run and not when the interpreter ends.
// File objects are closed, and weakref.finalize keeps its promise. The interrupt
// comes in the first of the finalizers and in a wait for a lock.
func TestCancelFinalizersDropped(t *testing.T) {
	for _, tc := range []struct{ name, inFinalizer string }{{"finalizer", "True"}, {"wait", "False"}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ready := make(chan struct{}, 2)
			host := NewModule("host", Members{"ready": Func("ready", func(*Thread, Args) (Object, error) {
				ready <- struct{}{}
				return None, nil
			})})
			it := startTestInterpreter(t, func(o *Options) { o.CancelGrace, o.Modules = time.Hour, []*Module{host} })
			percent := debug.SetGCPercent(-1)
			defer debug.SetGCPercent(percent)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			started := make(chan *vm.ThreadState, 1)
			go func() {
				done <- it.Run(ctx, func(th *Thread) error {
					started <- th.ts
					return th.Exec(fmt.Sprintf(`
import _thread, gc, host, io, os, tempfile, time, weakref
folder = %[1]q
path = lambda name: os.path.join(folder, name)
log = os.open(path("log"), os.O_WRONLY | os.O_CREAT | os.O_APPEND)
class D:
    write, log = os.write, log
    def __del__(self): self.write(self.log, b"D")
class First:
    def __del__(self):
        host.ready()
        time.sleep(3600)
class Text(io.TextIOWrapper): pass
def generator():
    try: yield
    finally: os.write(log, b"G")
def callback(ref): os.write(log, b"C")
refs = []
lock = _thread.allocate_lock()
lock.acquire()
def make():
    objects = [First()] if %[2]s else []
    for i in range(100):
        o = D()
        refs.append(weakref.ref(o, callback))
        o.generator = generator()
        next(o.generator)
        objects.append(o)
    for name, file in ("text", open(path("text"), "w")), ("sub", Text(open(path("sub"), "wb"))):
        file.write(name)
        objects.append(file)
    objects.append(tempfile.TemporaryDirectory(dir=folder, prefix="temporary"))
    objects.append(objects)
    return objects
def stop():
    for i in range(3): time.sleep(0.01)
    os.mkdir(path("cleaned up"))
objects = make()
gc.collect() # they are no longer new
try:
    objects = None
    if %[2]s: gc.collect()
    host.ready()
    lock.acquire()
finally:
    stop()
`, dir, tc.inFinalizer))
				})
			}()
			select {
			case <-ready:
			case err := <-done:
				t.Fatalf("the Run ended before its wait: %v", err)
			case <-time.After(hangTime):
				cancel()
				t.Fatalf("the program does not get to its wait: %v", <-done)
			}
			// The call of ready has kept the GIL, so the thread gives it up in the
			// wait and not before.
			ts := <-started
			waitDetached(ts)
			// One collection can leave some of the objects D for the next one: those
			// that the look of the idle interpreter at its objects meets while Go marks.
			for start := time.Now(); ; {
				runtime.GC()
				waitGoFinalizers(t)
				if tc.name == "finalizer" || vm.FinalizersQueued(ts) >= 100 {
					break
				}
				if time.Since(start) > hangTime {
					cancel()
					t.Fatalf("%d finalizers are queued, want 100: %v", vm.FinalizersQueued(ts), <-done)
				}
			}
			cancel()
			var err error
			mustReturn(t, "the Run", func() { err = <-done })
			if !errors.Is(err, context.Canceled) {
				t.Errorf("the Run returned %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "cleaned up")); err != nil {
				t.Errorf("the finally block did not run to its end: %v", err)
			}
			if err := it.Exec(context.Background(), "import gc\ngc.collect()\nfor i in range(1000): pass"); err != nil {
				t.Error(err)
			}
			closeTestInterpreter(t, it)
			data, err := os.ReadFile(filepath.Join(dir, "log"))
			if err != nil {
				t.Error(err)
			}
			// In the wait, only the objects D are queued. What they hold, and
			// that they are gone, a later collection finds, which gc.collect()
			// makes at once.
			if len(data) != 0 && tc.name == "finalizer" || bytes.ContainsRune(data, 'D') {
				t.Errorf("these ran after the interrupt: %q", data)
			}
			for _, name := range []string{"text", "sub"} {
				if data, err := os.ReadFile(filepath.Join(dir, name)); string(data) != name {
					t.Errorf("the file %s has %q, %v", name, data, err)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(dir, "temporary*")); len(left) != 0 {
				t.Errorf("the temporary directory is still there: %q", left)
			}
		})
	}
}

// TestCloseWritesQueuedFiles checks that the end of an Executor whose grace is
// over still writes what the file objects hold that wait for their finalizers,
// also those that Python code can be under, and that it does not begin the
// __del__ methods.
func TestCloseWritesQueuedFiles(t *testing.T) {
	percent := debug.SetGCPercent(-1) // no collection queues them earlier
	defer debug.SetGCPercent(percent)
	for _, file := range []string{
		"open(path, 'w')", "Text(open(path, 'wb'))", "io.TextIOWrapper(Buffer(io.FileIO(path, 'wb')))", "io.TextIOWrapper(io.BufferedWriter(Raw(path, 'wb')))",
	} {
		it := startTestInterpreter(t, nil)
		dir := t.TempDir()
		path := filepath.Join(dir, "file")
		if err := it.Exec(context.Background(), fmt.Sprintf(`
import gc, io, os, time
class Text(io.TextIOWrapper): pass
class Buffer(io.BufferedWriter): pass
class Raw(io.FileIO): pass
class First:
    sleep = time.sleep
    def __del__(self): self.sleep(3600) # until the grace is over
class Del:
    mkdir = os.mkdir
    def __del__(self): self.mkdir(%q)
def drop(path):
    cycle = [First()]
    file = %s
    file.write("data")
    cycle += [file, Del()]
    cycle.append(cycle)
gc.disable()
drop(%q)
`, filepath.Join(dir, "ran"), file, path)); err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		waitGoFinalizers(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := it.closeContext(ctx, 0); err != nil {
			t.Error(err)
		}
		if data, err := os.ReadFile(path); string(data) != "data" {
			t.Errorf("%s: the file has %q, %v", file, data, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
			t.Errorf("%s: a __del__ method ran after the grace", file)
		}
	}
}

// TestExecutorFinalizersLeft checks that finalizers without end that a stopped
// Execute dropped delay neither the description of its exception nor the next
// Execute.
func TestExecutorFinalizersLeft(t *testing.T) {
	ctx := newEndableContext()
	end := func(context.Context, string) (string, error) {
		time.AfterFunc(10*time.Millisecond, func() { ctx.end(context.DeadlineExceeded) })
		return "", nil
	}
	e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, Limits: Limits{Timeout: -1}, CancelGrace: time.Hour, Tools: []Tool{{Name: "end", Call: end}}})
	if err != nil {
		t.Fatal(err)
	}
	var res *Result
	mustReturn(t, "Execute", func() {
		res, err = e.Execute(ctx, `
import gc, time, tools
class D:
    def __del__(self): time.sleep(3600)
def make():
    cycle = [D() for i in range(3)]
    cycle.append(cycle)
make()
tools.end()
gc.collect()
while True: pass
`)
	})
	if err != nil || res.Stop != "time" {
		t.Errorf("Execute returned %+v, %v", res, err)
	}
	mustReturn(t, "the next Execute", func() { res, err = e.Execute(context.Background(), "print(1)") })
	if err != nil || res.Stdout != "1\n" {
		t.Errorf("the next Execute returned %+v, %v", res, err)
	}
	if err := e.Close(); err != nil {
		t.Error(err)
	}
}
