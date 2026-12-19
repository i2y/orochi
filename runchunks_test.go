package orochi

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
	"testing"
	"time"
)

// runChunksSource defines the functions of the tests of the chunks of the
// frames that Runs reuse.
const runChunksSource = `
import gc, sys, weakref

def down(n):
    return down(n - 1) + 1 if n else 0

class C:
    pass

refs = []

def leaf():
    o = C()
    refs.append(weakref.ref(o))

def make(n):
    if n:
        return make(n - 1)
    def inner():
        leaf()
    refs.append(weakref.ref(inner))
    inner()

def raises(n):
    if n:
        return raises(n - 1)
    raise ValueError('deep')

def spins(n):
    if n:
        return spins(n - 1)
    while True:
        pass

keep = []

def panics(n):
    if n:
        return panics(n - 1)
    keep.append(sys._getframe())
    x = 'first'
    __import__('chunkhost').boom()

def overwrites(n):
    if n:
        return overwrites(n - 1)
    x = 'second'
    return x
`

// startRunChunks returns an interpreter with runChunksSource run in its
// __main__.
func startRunChunks(t *testing.T) *Interpreter {
	t.Helper()
	host := NewModule("chunkhost", Members{
		"boom": FuncOf("boom", func() { panic("boom") }),
	})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host} })
	t.Cleanup(func() { closeTestInterpreter(t, it) })
	in := it.Interpreter
	if err := in.Run(context.Background(), func(th *Thread) error {
		return th.Exec(runChunksSource)
	}); err != nil {
		t.Fatal(err)
	}
	return in
}

// callDown is a Run that calls down(n) and checks its result.
func callDown(in *Interpreter, n int) error {
	return in.Run(context.Background(), func(th *Thread) error {
		r, err := th.Eval(fmt.Sprintf("down(%d)", n))
		if err != nil {
			return err
		}
		got, err := th.Int(r)
		if err == nil && got != int64(n) {
			err = fmt.Errorf("down(%d) = %d", n, got)
		}
		return err
	})
}

// TestRunChunksReused checks that a Run that calls Python code takes the
// chunks of the frames that an earlier Run gave back, instead of
// allocating a chunk of the data stack (256 KiB) of its own.
func TestRunChunksReused(t *testing.T) {
	in := startRunChunks(t)
	// A sync.Pool keeps what it is given in the pool of the P that gives
	// it, whose private slot no other P takes from, and the collector
	// empties the pools at each of its cycles: a Run that starts on
	// another P than the one the last Run ended on, or after a cycle,
	// would allocate a chunk for a reason other than the one tested. So
	// the Runs are counted on one P, with the collector off.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	runtime.GC()
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	// Deeper than a chunk of frame structs.
	if err := callDown(in, 100); err != nil {
		t.Fatal(err)
	}
	// A Run that allocates a chunk of the data stack (256 KiB) allocates
	// more than half of one. The rest of a Run allocates much less: under
	// the race detector, about 50 KiB.
	const halfChunk = 128 << 10
	const runs = 50
	allocated := 0
	for range runs {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if err := callDown(in, 100); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		if after.TotalAlloc-before.TotalAlloc > halfChunk {
			allocated++
		}
	}
	// Under the race detector sync.Pool drops a quarter of what it is
	// given, so that a quarter of the Runs allocate a chunk on average:
	// more than half do with a probability of about 3e-5.
	limit := 0
	if raceEnabled {
		limit = runs / 2
	}
	if allocated > limit {
		t.Errorf("%d of %d Runs that call Python code allocated a chunk of the data stack, want at most %d", allocated, runs, limit)
	}
}

// TestRunChunksCleared checks that the chunks that a Run gives back keep
// nothing of it alive, after it returned, raised, or was interrupted.
func TestRunChunksCleared(t *testing.T) {
	in := startRunChunks(t)
	run := func(src string) error {
		return in.Run(context.Background(), func(th *Thread) error { return th.Exec(src) })
	}
	for _, end := range []string{"returns", "raises", "is interrupted"} {
		if err := run("refs.clear()\nmake(30)"); err != nil {
			t.Fatal(err)
		}
		switch end {
		case "raises":
			err := run("raises(40)")
			var exc *Exception
			if !errors.As(err, &exc) {
				t.Fatalf("raises(40): %v, want the ValueError", err)
			}
		case "is interrupted":
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			err := in.Run(ctx, func(th *Thread) error { return th.Exec("spins(40)") })
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("spins(40): %v, want the deadline", err)
			}
		}
		// The functions left references to inner and to the C in the
		// registers and frame structs of their frames, which nothing
		// clears on a return; the next Run reuses those chunks.
		if err := run("gc.collect()\nassert [r() for r in refs] == [None, None], refs"); err != nil {
			t.Errorf("after a Run that %s: %v", end, err)
		}
	}
}

// TestRunChunksPanic checks that the chunks of a Run that a Go panic ends,
// with its frames still pushed, are not reused: a frame object of such a
// frame keeps what the frame held.
func TestRunChunksPanic(t *testing.T) {
	in := startRunChunks(t)
	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Fatalf("the Run recovered %v, want the panic boom", r)
			}
		}()
		in.Run(context.Background(), func(th *Thread) error { return th.Exec("panics(20)") })
	}()
	for range 3 {
		if err := in.Run(context.Background(), func(th *Thread) error {
			return th.Exec("assert overwrites(20) == 'second'")
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := in.Run(context.Background(), func(th *Thread) error {
		return th.Exec("assert keep[0].f_locals['x'] == 'first', keep[0].f_locals")
	}); err != nil {
		t.Error(err)
	}
}

// TestRunChunksConcurrent runs Runs at once, which take and give back
// chunks on several goroutines.
func TestRunChunksConcurrent(t *testing.T) {
	in := startRunChunks(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				if err := callDown(in, 60+g+i%10); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
