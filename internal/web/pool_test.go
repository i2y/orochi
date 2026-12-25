package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// fake is what a test pool runs: servers without interpreters, which end
// when they are told to, or when the test ends them.
type fake struct {
	mu     sync.Mutex
	starts int
	log    []string
	made   atomic.Int32 // interpreters
	closed atomic.Int32
	// hang is the interpreter, from 0, whose code nothing ends but release.
	hang    int
	release chan struct{}
	// startErr is the error of the start with that number, from 0.
	startErr map[int]error
	slow     bool  // Serve ends only by the end of its context
	endErr   error // what Serve returns when it is told to stop
}

type fakeServer struct {
	stop chan bool
	end  chan error
}

func (f *fake) config(n int) Config {
	return Config{
		Name:         "test",
		Interpreters: n,
		Init:         func(w *Worker) { w.Data = &fakeServer{stop: make(chan bool, 10), end: make(chan error, 1)} },
		New: func() (*Interp, error) {
			number := int(f.made.Add(1)) - 1
			var ctx context.Context
			return &Interp{
				Main: func(c context.Context, fn func(ts *vm.ThreadState) error) error {
					ctx = c
					if f.release != nil && number == f.hang {
						<-f.release
					}
					err := fn(nil)
					if f.slow {
						<-ctx.Done()
					}
					return err
				},
				Close: func(context.Context) error { f.closed.Add(1); return nil },
			}, nil
		},
		Serve: func(_ *vm.ThreadState, w *Worker) error {
			f.mu.Lock()
			start := f.starts
			f.starts++
			f.mu.Unlock()
			if err := f.startErr[start]; err != nil {
				return err
			}
			w.Ready()
			s := w.Data.(*fakeServer)
			for {
				select {
				case force := <-s.stop:
					for !force && w.Running() > 0 {
						select {
						case force = <-s.stop:
						case <-time.After(time.Millisecond):
						}
					}
					return f.endErr
				case err := <-s.end:
					return err
				}
			}
		},
		Stop: func(w *Worker, force bool) { w.Data.(*fakeServer).stop <- force },
		Logf: func(format string, args ...any) {
			f.mu.Lock()
			f.log = append(f.log, fmt.Sprintf(format, args...))
			f.mu.Unlock()
		},
	}
}

func startPool(t *testing.T, cfg Config) *Pool {
	t.Helper()
	p, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Shutdown(context.Background()) })
	return p
}

func acquire(t *testing.T, p *Pool) *Worker {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	w, err := p.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// comesTrue waits until ok returns true. The minute only ends a test that would
// hang.
func comesTrue(ok func() bool) bool {
	for end := time.Now().Add(time.Minute); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// waitQueued waits until n requests wait for a worker.
func waitQueued(t *testing.T, p *Pool, n int) {
	t.Helper()
	if !comesTrue(func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.waiting) == n }) {
		t.Fatalf("there are not %d requests that wait", n)
	}
}

func TestPoolLeastBusy(t *testing.T) {
	f := new(fake)
	p := startPool(t, f.config(3))
	var got []*Worker
	for range 9 {
		got = append(got, acquire(t, p))
	}
	for _, w := range got {
		if w.Running() != 3 {
			t.Errorf("worker %d runs %d of 9 requests", w.Slot, w.Running())
		}
	}
	free := got[4]
	for _, w := range got {
		if w == free {
			w.Release()
		}
	}
	for range 3 {
		if w := acquire(t, p); w != free {
			t.Errorf("got worker %d, want %d, which has the fewest requests", w.Slot, free.Slot)
		}
	}
	for _, w := range got {
		w.Release()
	}
}

func TestPoolMaxRequests(t *testing.T) {
	f := new(fake)
	cfg := f.config(2)
	cfg.MaxRequests = 2
	p := startPool(t, cfg)
	var held []*Worker
	for range 4 {
		held = append(held, acquire(t, p))
	}
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := p.Acquire(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a fifth request: %v", err)
	}
	next := make(chan *Worker)
	go func() {
		w, _ := p.Acquire(context.Background())
		next <- w
	}()
	waitQueued(t, p, 1) // it does not run
	held[0].Release()
	if w := <-next; w != held[0] {
		t.Error("the waiting request did not get the worker that became free")
	}
	for _, w := range append(held[1:], held[0]) {
		w.Release()
	}
}

func TestPoolStartFails(t *testing.T) {
	f := &fake{startErr: map[int]error{1: errors.New("no application")}}
	if _, err := Start(context.Background(), f.config(3)); err == nil || err.Error() != "no application" {
		t.Errorf("got %v", err)
	}
	// The third may not have been made any more; what was made is closed when
	// Start returns.
	if made, closed := f.made.Load(), f.closed.Load(); made < 2 || closed != made {
		t.Errorf("%d interpreters were made and %d closed", made, closed)
	}
}

// TestPoolStartHangs has a start that fails while another one cannot be
// stopped: the error says that it still runs.
func TestPoolStartHangs(t *testing.T) {
	f := &fake{startErr: map[int]error{0: errors.New("no application")}, hang: 0, release: make(chan struct{})}
	p := make(chan error)
	go func() {
		_, err := Start(context.Background(), f.config(2))
		p <- err
	}()
	if err := <-p; err == nil || err.Error() != "no application (and 1 interpreters could not be stopped)" {
		t.Errorf("got %v", err)
	}
	close(f.release)
	if !comesTrue(func() bool { return f.closed.Load() == 2 }) {
		t.Error("the interpreter was not closed at its end")
	}
}

func TestPoolReplaces(t *testing.T) {
	f := &fake{startErr: map[int]error{2: errors.New("not yet")}}
	p := startPool(t, f.config(1))
	w := acquire(t, p)
	w.Data.(*fakeServer).end <- errors.New("broken")
	<-w.Dead()
	other := acquire(t, p) // waits for the new one
	if other == w {
		t.Error("got the worker that has ended")
	}
	other.Data.(*fakeServer).end <- nil
	<-other.Dead()        // until then a request can still get it
	other = acquire(t, p) // after a start that fails
	other.Release()
	f.mu.Lock()
	defer f.mu.Unlock()
	log := strings.Join(f.log, "\n")
	want := "test: interpreter 0 ended: broken; a new one starts\n" +
		"test: interpreter 0 ended: it stopped serving; a new one starts\n" +
		"test: interpreter 0 ended: not yet; a new one starts"
	if log != want {
		t.Errorf("log:\n%s\nwant:\n%s", log, want)
	}
}

// TestPoolSaysWhy looks that the reason of an interpreter's end is in the log
// when its requests learn of the end, and also when that comes during a
// shutdown.
func TestPoolSaysWhy(t *testing.T) {
	broken := errors.New("broken")
	f := &fake{endErr: broken}
	cfg := f.config(1)
	logf := cfg.Logf
	cfg.Logf = func(format string, args ...any) {
		time.Sleep(20 * time.Millisecond)
		logf(format, args...)
	}
	p := startPool(t, cfg)
	log := func() string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return strings.Join(f.log, "\n")
	}
	w := acquire(t, p)
	w.Data.(*fakeServer).end <- broken
	<-w.Dead()
	want := "test: interpreter 0 ended: broken; a new one starts"
	if got := log(); got != want {
		t.Errorf("got the log %q, want %q", got, want)
	}
	acquire(t, p).Release()
	p.Shutdown(context.Background())
	want += "\ntest: interpreter 0 ended: broken"
	if got := log(); got != want {
		t.Errorf("after the shutdown: got the log %q, want %q", got, want)
	}
}

func TestPoolShutdown(t *testing.T) {
	f := new(fake)
	cfg := f.config(2)
	cfg.MaxRequests = 1
	p := startPool(t, cfg)
	a, _ := acquire(t, p), acquire(t, p)
	waiting := make(chan error)
	go func() {
		_, err := p.Acquire(context.Background())
		waiting <- err
	}()
	waitQueued(t, p, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer cancel()
		<-p.Closed()
		if a.Release(); !comesTrue(func() bool { return f.closed.Load() == 1 }) {
			t.Error("the interpreter whose request ended was not closed")
		}
	}()
	if err := p.Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("with a request that does not end: %v", err)
	}
	if err := <-waiting; err != ErrClosed {
		t.Errorf("a request that waited: %v", err)
	}
	if _, err := p.Acquire(context.Background()); err != ErrClosed {
		t.Errorf("a request after the shutdown: %v", err)
	}
	if n := f.closed.Load(); n != 2 {
		t.Errorf("%d of 2 interpreters were closed", n)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Errorf("a second shutdown: %v", err)
	}
}

// TestPoolShutdownInterrupts ends a server that does not hear: it has a second,
// and then it is interrupted.
func TestPoolShutdownInterrupts(t *testing.T) {
	f := &fake{slow: true}
	p, err := Start(context.Background(), f.config(1))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := p.Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("it was interrupted after %v, want a second", d)
	}
	if !comesTrue(func() bool { return p.Interpreters() == 0 }) {
		t.Error("the server was not interrupted")
	}
}

// TestDefault: without a number, there is one interpreter.
func TestDefault(t *testing.T) {
	f := &fake{}
	p, err := Start(context.Background(), f.config(0))
	if err != nil {
		t.Fatal(err)
	}
	if n := p.Interpreters(); n != 1 {
		t.Errorf("%d interpreters", n)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Error(err)
	}
}

// TestPoolInternalError: a mistake of orochi's own in what the pool does around the run of
// an interpreter costs that interpreter, and the pool starts another one.
func TestPoolInternalError(t *testing.T) {
	// From the first interpreter of a host on, a mistake does not end the process.
	interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	interp.Close()
	mistake := func() { *(*int)(nil) = 1 }
	for _, where := range []string{"Init", "New", "Main", "Serve", "Close", "the end"} {
		t.Run(where, func(t *testing.T) {
			f := &fake{}
			cfg := f.config(1)
			calls := map[string]int{} // of the goroutine of the slot
			bad := func(name string) {
				if calls[name]++; name == where && calls[name] == 2 {
					mistake()
				}
			}
			init, make, serve := cfg.Init, cfg.New, cfg.Serve
			cfg.Init = func(w *Worker) { bad("Init"); init(w) }
			cfg.New = func() (*Interp, error) {
				bad("New")
				i, err := make()
				main, end, number := i.Main, i.Close, calls["New"]
				i.Main = func(ctx context.Context, fn func(ts *vm.ThreadState) error) error {
					bad("Main")
					return main(ctx, fn)
				}
				i.Close = func(ctx context.Context) error {
					end(ctx)
					switch {
					case number != 2:
						return errors.New("the application's") // not for the log
					case where == "Close":
						mistake()
					case where == "the end":
						return &StackError{Err: errors.New("an internal error in web.end"), Stack: []byte("goroutine 1 [running]:\n")}
					}
					return nil
				}
				return i, err
			}
			cfg.Serve = func(ts *vm.ThreadState, w *Worker) error { bad("Serve"); return serve(ts, w) }
			p := startPool(t, cfg)
			ends := 1
			if where == "Close" || where == "the end" {
				ends = 2
			}
			for range ends {
				w := acquire(t, p)
				w.Data.(*fakeServer).end <- errors.New("ended")
				<-w.Dead()
				w.Release()
			}
			w := acquire(t, p)
			w.Release()
			if err := p.Shutdown(context.Background()); err != nil || p.Interpreters() != 0 {
				t.Errorf("Shutdown: %v, %d interpreters", err, p.Interpreters())
			}
			got := strings.Join(f.log, "\n")
			if strings.Count(got, "an internal error in web.") != 1 || strings.Count(got, "[running]") != 1 || strings.Count(got, "a new one starts") != 2 {
				t.Errorf("log: %s", got)
			}
		})
	}
}
