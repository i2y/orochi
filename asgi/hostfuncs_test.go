package asgi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// hostFuncs is the module host of testdata/hostfuncs.py.
type hostFuncs struct {
	begun, running atomic.Int64 // the works of forever
	// gate ends the work of the same name, and block the function, which tells
	// blocks that it has begun.
	gate, block, blocks chan struct{}

	mu       sync.Mutex
	notes    []string
	meetings map[int]*meeting // by the number of the calls that they want
}

// meeting is what the calls of meet for one number wait for.
type meeting struct {
	came int
	all  chan struct{} // closed when all have come, or failed is set
	// failed says that a minute was not enough, which only ends a test that would
	// hang.
	failed bool
}

// meet returns when n calls of meet(n) run at once.
func (h *hostFuncs) meet(ctx context.Context, n int) (string, error) {
	h.mu.Lock()
	m := h.meetings[n]
	if m == nil {
		if h.meetings == nil {
			h.meetings = make(map[int]*meeting)
		}
		m = &meeting{all: make(chan struct{})}
		h.meetings[n] = m
	}
	if m.came++; m.came == n && !m.failed {
		close(m.all)
		delete(h.meetings, n)
	}
	h.mu.Unlock()
	late := time.AfterFunc(time.Minute, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.meetings[n] == m && !m.failed {
			m.failed = true
			close(m.all)
		}
	})
	defer late.Stop()
	select {
	case <-m.all:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if m.failed {
		return "", fmt.Errorf("%d calls of meet(%d) run at once", m.came, n)
	}
	return "met", nil
}

func (h *hostFuncs) config(t testing.TB) (Config, *logs) {
	cfg, l := testConfig(t, "hostfuncs:app")
	cfg.Options.Modules = []*orochi.Module{orochi.NewModule("host", orochi.Members{
		"double": orochi.AsyncFuncOf("double", func(n int) int { return 2 * n }),
		"meet":   orochi.AsyncFuncOf("meet", h.meet),
		"forever": orochi.AsyncFuncOf("forever", func(ctx context.Context) {
			h.running.Add(1) // first: see waitRunning
			h.begun.Add(1)
			defer h.running.Add(-1)
			<-ctx.Done()
		}),
		"gate":         orochi.AsyncFuncOf("gate", func() { <-h.gate }),
		"block":        orochi.FuncOf("block", func() { close(h.blocks); <-h.block }),
		"nothing":      orochi.AsyncFuncOf("nothing", func() {}),
		"nothing_sync": orochi.FuncOf("nothing_sync", func() {}),
		"note": orochi.FuncOf("note", func(s string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.notes = append(h.notes, s)
		}),
	})}
	return cfg, l
}

// waitFor waits until ok returns true. The minute only ends a test that would
// hang.
func waitFor(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Minute); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			buf := make([]byte, 1<<20)
			t.Fatalf("no %s; the goroutines:\n%s", what, buf[:runtime.Stack(buf, true)])
		}
	}
}

// waitRunning waits until begun works of forever have begun, of which running
// still run.
func (h *hostFuncs) waitRunning(t testing.TB, begun, running int64) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d works, %d of them running", begun, running), func() bool {
		return h.begun.Load() == begun && h.running.Load() == running
	})
}

// hostWorks returns the number of the goroutines of works. That of a work ends
// after the event loop has been told that the work has returned.
func hostWorks() int {
	buf := make([]byte, 1<<20)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), "\ncreated by github.com/i2y/orochi/internal/vm.(*hostCall).begin")
}

// doneContext tells asked that somebody asks for its Done.
type doneContext struct {
	context.Context
	once  *sync.Once
	asked chan struct{}
}

func (c doneContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.asked) })
	return c.Context.Done()
}

// TestAsyncFunc awaits functions of the program in an application, whose event
// loop needs no descriptor for them.
func TestAsyncFunc(t *testing.T) {
	h := new(hostFuncs)
	cfg, l := h.config(t)
	app, srv := serve(t, cfg)
	for path, want := range map[string]string{
		"/startup":     "[42]",
		"/double?4":    "8",
		"/meet?1":      "met",
		"/descriptors": "0",
		"/timeout":     "timeout",
		"/other_loop":  "10",
		"/attach":      "attach() is the driver's, which calls it once",
		"/repeat?1000": "done",
	} {
		if status, body := get(t, srv.URL+path); status != 200 || body != want {
			t.Errorf("%s: got %d %q, want %q", path, status, body, want)
		}
	}
	h.waitRunning(t, 1, 0) // that of the timeout

	// Many requests wait for works at once: none returns before all have come.
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if status, body := get(t, srv.URL+"/meet?40"); status != 200 || body != "met" {
				t.Errorf("/meet: got %d %q", status, body)
			}
			if _, body := get(t, fmt.Sprintf("%s/double?%d", srv.URL, i)); body != fmt.Sprint(2*i) {
				t.Errorf("/double?%d: got %q", i, body)
			}
		})
	}
	wg.Wait()

	// The end of the serving waits for the works of the application's shutdown.
	if err := app.Shutdown(context.Background()); err != nil {
		t.Error(err)
	}
	if got := strings.Join(h.notes, ","); got != "shutdown 8" {
		t.Errorf("notes: %s", got)
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

// TestAsyncFuncEnds: the works of requests that do not end are cancelled when
// the time of the shutdown is over, and when the event loop of
// an interpreter ends, whose successor serves the next requests.
func TestAsyncFuncEnds(t *testing.T) {
	h := new(hostFuncs)
	cfg, l := h.config(t)
	// The goroutine of os/signal, which the first interpreter of a program starts,
	// stays: it is to be there before the count.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	signal.Stop(signals)
	before := runtime.NumGoroutine()
	app, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	ask := func() chan int {
		status := make(chan int, 1)
		go func() {
			resp, err := http.Get(srv.URL + "/forever")
			if err != nil {
				status <- 0
				return
			}
			resp.Body.Close()
			status <- resp.StatusCode
		}()
		return status
	}

	first, second := ask(), ask()
	h.waitRunning(t, 2, 2)
	if status, _ := get(t, srv.URL+"/leave"); status != 500 {
		t.Errorf("/leave: status %d", status)
	}
	if a, b := <-first, <-second; a != 500 || b != 500 {
		t.Errorf("the requests got %d and %d", a, b)
	}
	h.waitRunning(t, 2, 0)

	if status, body := get(t, srv.URL+"/double?7"); status != 200 || body != "14" {
		t.Errorf("the next interpreter: %d %q", status, body)
	}
	third := ask()
	h.waitRunning(t, 3, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := app.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Shutdown: %v", err)
	}
	if status := <-third; status != 500 {
		t.Errorf("the request got %d", status)
	}
	h.waitRunning(t, 3, 0)
	if got := l.take(); strings.Count(got, "a new one starts") != 1 {
		t.Errorf("log: %s", got)
	}
	srv.Close()
	waitFor(t, fmt.Sprintf("end of the goroutines but %d", before), func() bool {
		http.DefaultClient.CloseIdleConnections()
		return runtime.NumGoroutine() <= before
	})
}

// TestAsyncFuncLoopLeft: the exception of an event leaves the loop, and the news
// of a work came with that event. The cleanup of the application, which the end
// of the loop runs, can await functions of the program all the same.
func TestAsyncFuncLoopLeft(t *testing.T) {
	h := &hostFuncs{gate: make(chan struct{}), block: make(chan struct{}), blocks: make(chan struct{})}
	cfg, l := h.config(t)
	app, srv := serve(t, cfg)
	client := &http.Client{Timeout: time.Minute} // only ends a test that would hang
	ask := func(path string) chan int {
		status := make(chan int, 1)
		go func() {
			resp, err := client.Get(srv.URL + path)
			if err != nil {
				t.Error(err)
				status <- 0
				return
			}
			resp.Body.Close()
			status <- resp.StatusCode
		}()
		return status
	}

	first := ask("/no_task")
	select {
	case <-h.blocks: // the loop does not look at its events any more
	case <-first:
		t.Fatal("the application did not call block")
	}
	// The second request, whose task cannot be made, is an event of the loop when
	// its goroutine waits for the answer, and with it for the end of its client.
	posted, second := make(chan struct{}), make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/double?1", nil)
		app.ServeHTTP(w, r.WithContext(doneContext{r.Context(), new(sync.Once), posted}))
		second <- w.Code
	}()
	<-posted
	// The end of the work of gate is the next event.
	if n := hostWorks(); n != 1 {
		t.Errorf("%d works run, want that of gate", n)
	}
	close(h.gate)
	waitFor(t, "end of the work of gate", func() bool { return hostWorks() == 0 })
	close(h.block)
	if a, b := <-first, <-second; a != 500 || b != 500 {
		t.Errorf("the requests got %d and %d, want 500", a, b)
	}
	if status := <-ask("/double?7"); status != 200 {
		t.Errorf("the next interpreter: %d", status)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := strings.Join(h.notes, ","); got != "cleaned up" {
		t.Errorf("notes: %q", got)
	}
	if got := l.take(); strings.Count(got, "a new one starts") != 1 {
		t.Errorf("log: %s", got)
	}
}

// BenchmarkAsyncFunc measures awaits of a function that returns at once, in one
// request.
func BenchmarkAsyncFunc(b *testing.B) {
	for _, path := range []string{"repeat", "repeat_many", "repeat_sync"} {
		b.Run(path, func(b *testing.B) {
			cfg, _ := new(hostFuncs).config(b)
			_, srv := serve(b, cfg)
			ask := func(n int) {
				if status, body := get(b, fmt.Sprintf("%s/%s?%d", srv.URL, path, n)); status != 200 {
					b.Fatal(status, body)
				}
			}
			ask(1000)
			b.ReportAllocs()
			b.ResetTimer()
			ask(b.N)
		})
	}
}
