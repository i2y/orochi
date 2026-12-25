// Package web is the part of orochi's web servers that they share: a pool of
// interpreters that each have a copy of the application (this file), and the
// headers of requests and responses between net/http and Python
// (headers.go). Package internal/web/asgi is the ASGI server on it.
package web

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// Interp is an interpreter of a pool.
type Interp struct {
	// Main runs fn on the main thread state of the interpreter, holding its
	// GIL, until fn returns or the interpreter ends (hostapi.RunMain).
	Main func(ctx context.Context, fn func(ts *vm.ThreadState) error) error
	// Close finalizes the interpreter: it runs the atexit functions and
	// waits for the threads of the application. The end of ctx interrupts
	// them.
	Close func(ctx context.Context) error
}

// Config says what a pool runs.
type Config struct {
	// Name begins the texts of the pool's errors and log lines.
	Name string
	// Interpreters is their number; 0 is 1.
	Interpreters int
	// MaxRequests is the number of requests that run at once in one
	// interpreter; 0 is no limit. More requests wait.
	MaxRequests int
	// Once says that the end of an interpreter is the end of the pool: no
	// new one can take its place.
	Once bool
	// New makes an interpreter.
	New func() (*Interp, error)
	// Init sets w.Data, before the interpreter of w exists.
	Init func(w *Worker)
	// Serve runs in the interpreter of w, from its start to its end. It
	// calls w.Ready when requests can come, and returns after the pool told
	// it to stop (Stop), or because it cannot go on. The error of a start
	// that failed is Start's.
	Serve func(ts *vm.ThreadState, w *Worker) error
	// Stop tells Serve, on another goroutine, to end once its requests have
	// ended, and with force to end them. It can come at any time, and again.
	Stop func(w *Worker, force bool)
	// Logf logs a line.
	Logf func(format string, args ...any)
}

// StackError is the error of an interpreter that ended by an internal error, or by a
// panic of the host's, with the stack of its goroutine for the log.
type StackError struct {
	Err   error
	Stack []byte
}

func (e *StackError) Error() string { return e.Err.Error() }
func (e *StackError) Unwrap() error { return e.Err }

// stackText returns the stack of err for the end of a log line, or "".
func stackText(err error) string {
	if e := (*StackError)(nil); errors.As(err, &e) {
		return "\n" + strings.TrimRight(string(e.Stack), "\n")
	}
	return ""
}

// ErrClosed is the error of Acquire after the pool's Shutdown.
var ErrClosed = errors.New("the server is shutting down")

// A new interpreter takes the place of one that ended at once, unless that
// one had not lived for restartCalm: then after a delay that doubles from
// restartDelayMin to restartDelayMax.
const (
	restartDelayMin = 100 * time.Millisecond
	restartDelayMax = 10 * time.Second
	restartCalm     = 10 * time.Second
)

// Pool is a set of interpreters that run the same application.
type Pool struct {
	cfg    Config
	ctx    context.Context // of the code of the interpreters
	cancel context.CancelFunc

	// workers are the workers that take requests. The slice does not
	// change: a change makes a new one.
	workers atomic.Pointer[[]*Worker]
	next    atomic.Uint32

	mu      sync.Mutex
	closing chan struct{} // closed by Shutdown
	closed  bool
	all     map[*Worker]struct{} // those whose interpreter runs
	open    int                  // the interpreters that are not closed
	waiting []chan *Worker       // the requests that wait for a worker, the oldest first

	slots  sync.WaitGroup // the goroutines of the slots
	closes sync.WaitGroup // the interpreters that close
}

// Worker is an interpreter that serves.
type Worker struct {
	// Slot is the number of its place in the pool, from 0.
	Slot int
	// Data is what the server keeps with the worker.
	Data any

	pool    *Pool
	running atomic.Int64
	dead    chan struct{}

	// Of the goroutine that runs the interpreter.
	onReady func()
	isReady bool
	started time.Time
}

// Start starts the interpreters, all at once, and returns when all of them
// are ready, or with the error of one that failed, or of ctx, after it
// stopped and closed the others. When one of them could not be stopped
// (Shutdown), the error says so.
func Start(ctx context.Context, cfg Config) (*Pool, error) {
	if cfg.Interpreters < 0 || cfg.MaxRequests < 0 {
		return nil, fmt.Errorf("%s: negative Interpreters or MaxRequests", cfg.Name)
	}
	if cfg.Interpreters == 0 {
		cfg.Interpreters = 1
	}
	p := &Pool{cfg: cfg, closing: make(chan struct{}), all: make(map[*Worker]struct{})}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.workers.Store(new([]*Worker))

	first := make(chan error, cfg.Interpreters)
	p.slots.Add(cfg.Interpreters)
	for slot := range cfg.Interpreters {
		go p.slot(slot, first)
	}
	var err error
	for range cfg.Interpreters {
		select {
		case e := <-first:
			if err == nil {
				err = e
			}
		case <-ctx.Done():
			err = ctx.Err()
		}
		if err != nil {
			break
		}
	}
	if err != nil {
		// The others have not served a request: they get no time.
		done, cancel := context.WithCancel(context.Background())
		cancel()
		if p.Shutdown(done); p.Interpreters() > 0 {
			err = fmt.Errorf("%w (and %d interpreters could not be stopped)", err, p.Interpreters())
		}
		return nil, err
	}
	return p, nil
}

// slot runs the interpreters of a place of the pool, one after another. It
// sends the result of the first start.
func (p *Pool) slot(slot int, first chan<- error) {
	defer p.slots.Done()
	delay := time.Duration(0)
	for {
		w := &Worker{Slot: slot, pool: p, dead: make(chan struct{})}
		w.onReady = func() {
			if first != nil {
				first <- nil
				first = nil
			}
		}
		err := guard(func() error { return p.run(w) })
		closing := false
		select {
		case <-p.closing:
			closing = true
		default:
		}
		// The log has the reason before the requests of w learn of its end.
		switch {
		case first != nil: // the caller of Start gets it, without the stack
			if stack := stackText(err); stack != "" {
				p.cfg.Logf("%s: the interpreter ended while it started: %v%s", p.cfg.Name, err, stack)
			}
		case !closing:
			if err == nil {
				err = errors.New("it stopped serving")
			}
			if p.cfg.Once {
				p.close()
				closing = true
				p.cfg.Logf("%s: the interpreter ended: %v%s", p.cfg.Name, err, stackText(err))
				break
			}
			p.cfg.Logf("%s: interpreter %d ended: %v; a new one starts%s", p.cfg.Name, slot, err, stackText(err))
		case err != nil && err != ErrClosed && p.ctx.Err() == nil:
			// Not the pool ended it: it would have no error then.
			p.cfg.Logf("%s: interpreter %d ended: %v%s", p.cfg.Name, slot, err, stackText(err))
		}
		p.bury(w)
		if first != nil {
			if err == nil {
				err = fmt.Errorf("%s: the interpreter ended while it started", p.cfg.Name)
			}
			first <- err
			return
		}
		if closing {
			return
		}
		if w.isReady && time.Since(w.started) >= restartCalm {
			delay = 0
		} else {
			delay = min(max(2*delay, restartDelayMin), restartDelayMax)
		}
		select {
		case <-p.closing:
			return
		case <-time.After(delay):
		}
	}
}

// run runs w from the start of its interpreter to its end.
func (p *Pool) run(w *Worker) error {
	p.cfg.Init(w)
	if !p.register(w) {
		return ErrClosed
	}
	interp, err := p.start()
	if err != nil {
		return err
	}
	defer func() {
		p.remove(w)
		// The end of the interpreter runs code of the application (atexit), for
		// which its successor does not wait.
		p.closes.Add(1)
		go func() {
			defer p.closes.Done()
			defer p.count(-1)
			// The other errors are of the application's code and of a Shutdown that
			// does not wait.
			err := guard(func() error { return interp.Close(p.ctx) })
			if stack := stackText(err); stack != "" {
				p.cfg.Logf("%s: interpreter %d did not close: %v%s", p.cfg.Name, w.Slot, err, stack)
			}
		}()
	}()
	return interp.Main(p.ctx, func(ts *vm.ThreadState) error { return p.cfg.Serve(ts, w) })
}

// guard calls f, a part of the work of the pool, and returns its error, or the mistake
// of orochi's that ended it: that ends an interpreter, and not the program of the host. So
// does a panic of the host's, in a function that the application calls, or in a Writer or
// an fs.FS of the interpreter: the goroutine is the pool's, where the host cannot recover it.
func guard(f func() error) (err error) {
	fault, panicked, stack := vm.PyRuntime_GuardHost(func() { err = f() })
	switch {
	case fault != nil:
		return &StackError{Err: fmt.Errorf("an internal error in %s: %v", fault.Where, fault.Value), Stack: fault.Stack}
	case panicked != nil:
		return &StackError{Err: fmt.Errorf("a panic of the program's own code: %v", panicked), Stack: stack}
	}
	return err
}

// Logf returns logf for the goroutines of a server. Nobody could recover a panic of the
// host's logf there, and it would end the program: what was to be logged goes to standard
// error then.
func Logf(logf func(format string, args ...any)) func(format string, args ...any) {
	return func(format string, args ...any) {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "%s\nThe Logf of the server panicked: %v\n%s", fmt.Sprintf(format, args...), r, debug.Stack())
			}
		}()
		logf(format, args...)
	}
}

// register adds w to the workers, unless the pool is closed.
func (p *Pool) register(w *Worker) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.all[w] = struct{}{}
	}
	return !p.closed
}

// start makes an interpreter, which counts until it is closed.
func (p *Pool) start() (interp *Interp, err error) {
	p.count(1)
	defer func() {
		if interp == nil {
			p.count(-1)
		}
	}()
	return p.cfg.New()
}

// bury tells the requests of w, whose run has returned, that nobody answers
// them.
func (p *Pool) bury(w *Worker) {
	close(w.dead)
	p.mu.Lock()
	delete(p.all, w)
	p.mu.Unlock()
}

func (p *Pool) count(n int) {
	p.mu.Lock()
	p.open += n
	p.mu.Unlock()
}

// Interpreters returns the number of the interpreters that are not closed.
// After Shutdown it is not 0 when code of the application could not be
// interrupted: Go code that it called did not return.
func (p *Pool) Interpreters() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open
}

// Ready says that w takes requests. Serve calls it, once and on its own
// goroutine.
func (w *Worker) Ready() {
	if !w.isReady {
		w.isReady = true
		w.started = time.Now()
		w.pool.add(w)
		w.onReady()
	}
}

// Retire says that w takes no requests any more: it ends. Serve can call it
// before it returns.
func (w *Worker) Retire() { w.pool.remove(w) }

// Dead returns the channel that closes when the interpreter of w runs no
// code any more: its requests get no answer from it.
func (w *Worker) Dead() <-chan struct{} { return w.dead }

// Running returns the number of the requests of w.
func (w *Worker) Running() int { return int(w.running.Load()) }

// add lets w take requests.
func (p *Pool) add(w *Worker) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	old := *p.workers.Load()
	workers := append(append(make([]*Worker, 0, len(old)+1), old...), w)
	p.workers.Store(&workers)
	p.wakeWaiting()
}

// remove takes w out of the workers that take requests.
func (p *Pool) remove(w *Worker) {
	p.mu.Lock()
	defer p.mu.Unlock()
	old := *p.workers.Load()
	workers := make([]*Worker, 0, len(old))
	for _, o := range old {
		if o != w {
			workers = append(workers, o)
		}
	}
	p.workers.Store(&workers)
}

// Acquire returns the worker with the fewest requests, which has one more
// from then on, until Release. While there is none, or every worker runs
// MaxRequests, it waits, until ctx ends.
func (p *Pool) Acquire(ctx context.Context) (*Worker, error) {
	if w := p.tryAcquire(); w != nil {
		return w, nil
	}
	done := ctx.Done() // it can be the host's, and panic: not when a worker is on its way
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrClosed
	}
	if len(p.waiting) == 0 {
		if w := p.tryAcquire(); w != nil {
			p.mu.Unlock()
			return w, nil
		}
	}
	c := make(chan *Worker, 1)
	p.waiting = append(p.waiting, c)
	p.mu.Unlock()
	select {
	case w := <-c:
		if w == nil {
			return nil, ErrClosed
		}
		return w, nil
	case <-done:
	}
	p.mu.Lock()
	for i, o := range p.waiting {
		if o == c {
			p.waiting = append(p.waiting[:i:i], p.waiting[i+1:]...)
			break
		}
	}
	p.mu.Unlock()
	select {
	case w := <-c:
		if w != nil {
			w.Release()
		}
	default:
	}
	return nil, ctx.Err()
}

// tryAcquire is Acquire without a wait: nil when it would have to.
func (p *Pool) tryAcquire() *Worker {
	for {
		workers := *p.workers.Load()
		if len(workers) == 0 {
			return nil
		}
		// Among workers with as many requests, the turn goes round.
		start := 0
		if len(workers) > 1 {
			start = int(p.next.Add(1) % uint32(len(workers)))
		}
		best := workers[start]
		least := best.running.Load()
		for i := 1; i < len(workers) && least > 0; i++ {
			w := workers[(start+i)%len(workers)]
			if n := w.running.Load(); n < least {
				best, least = w, n
			}
		}
		if limit := int64(p.cfg.MaxRequests); limit > 0 {
			if least >= limit {
				return nil
			}
			if !best.running.CompareAndSwap(least, least+1) {
				continue
			}
			return best
		}
		best.running.Add(1)
		return best
	}
}

// Release says that a request that Acquire gave to w has ended.
func (w *Worker) Release() {
	w.running.Add(-1)
	if p := w.pool; p.cfg.MaxRequests > 0 {
		p.mu.Lock()
		p.wakeWaiting()
		p.mu.Unlock()
	}
}

// wakeWaiting gives workers to the requests that wait, while there are any.
// The caller holds p.mu.
func (p *Pool) wakeWaiting() {
	for len(p.waiting) > 0 {
		w := p.tryAcquire()
		if w == nil {
			return
		}
		p.waiting[0] <- w
		p.waiting[0] = nil
		p.waiting = p.waiting[1:]
	}
}

// Shutdown ends the pool: requests that wait for a worker get none, those
// that run have until the end of ctx, and then the servers are told to end
// them, and after a second the code of the interpreters is interrupted. It
// returns when the interpreters are closed, or, with the error of ctx, five
// seconds after the interruption.
func (p *Pool) Shutdown(ctx context.Context) error {
	p.close()
	p.stop(false)

	done := make(chan struct{})
	go func() {
		p.slots.Wait()
		p.closes.Wait()
		close(done)
	}()
	select {
	case <-done:
		p.cancel()
		return nil
	case <-ctx.Done():
	}
	p.stop(true)
	select {
	case <-done:
	case <-time.After(time.Second):
		p.cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return ctx.Err()
		}
	}
	p.cancel()
	return ctx.Err()
}

// close ends the taking of requests.
func (p *Pool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	close(p.closing)
	p.workers.Store(new([]*Worker))
	for _, c := range p.waiting {
		c <- nil
	}
	p.waiting = nil
}

// Closed returns the channel that closes when the pool takes no requests
// any more: with its Shutdown, or with the end of its interpreter (Once).
func (p *Pool) Closed() <-chan struct{} { return p.closing }

// Each calls f for each worker whose interpreter runs.
func (p *Pool) Each(f func(w *Worker)) {
	p.mu.Lock()
	workers := make([]*Worker, 0, len(p.all))
	for w := range p.all {
		workers = append(workers, w)
	}
	p.mu.Unlock()
	for _, w := range workers {
		f(w)
	}
}

// stop tells the servers of all workers to end.
func (p *Pool) stop(force bool) {
	p.Each(func(w *Worker) { p.cfg.Stop(w, force) })
}
