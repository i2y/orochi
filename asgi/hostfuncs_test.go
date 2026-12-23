package asgi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	running atomic.Int64 // the works of forever

	mu    sync.Mutex
	notes []string
}

func (h *hostFuncs) config(t testing.TB) (Config, *logs) {
	cfg, l := testConfig(t, "hostfuncs:app")
	cfg.Options.Modules = []*orochi.Module{orochi.NewModule("host", orochi.Members{
		"double": orochi.AsyncFuncOf("double", func(n int) int { return 2 * n }),
		"sleep": orochi.AsyncFuncOf("sleep", func(ctx context.Context, ms int) (string, error) {
			select {
			case <-time.After(time.Duration(ms) * time.Millisecond):
				return "slept", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}),
		"forever": orochi.AsyncFuncOf("forever", func(ctx context.Context) {
			h.running.Add(1)
			defer h.running.Add(-1)
			<-ctx.Done()
		}),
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

// waitRunning waits until n works of forever run.
func (h *hostFuncs) waitRunning(t testing.TB, n int64) {
	t.Helper()
	for range 1000 {
		if h.running.Load() == n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("%d works run, want %d", h.running.Load(), n)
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
		"/sleep?1":     "slept",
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
	h.waitRunning(t, 0) // that of the timeout

	// Many requests wait for works at once.
	start := time.Now()
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if status, body := get(t, srv.URL+"/sleep?250"); status != 200 || body != "slept" {
				t.Errorf("/sleep: got %d %q", status, body)
			}
			if _, body := get(t, fmt.Sprintf("%s/double?%d", srv.URL, i)); body != fmt.Sprint(2*i) {
				t.Errorf("/double?%d: got %q", i, body)
			}
		})
	}
	wg.Wait()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("40 requests that wait 0.25 s took %v", d)
	}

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
	h.waitRunning(t, 2)
	if status, _ := get(t, srv.URL+"/leave"); status != 500 {
		t.Errorf("/leave: status %d", status)
	}
	if a, b := <-first, <-second; a != 500 || b != 500 {
		t.Errorf("the requests got %d and %d", a, b)
	}
	h.waitRunning(t, 0)

	if status, body := get(t, srv.URL+"/double?7"); status != 200 || body != "14" {
		t.Errorf("the next interpreter: %d %q", status, body)
	}
	third := ask()
	h.waitRunning(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := app.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Shutdown: %v", err)
	}
	if status := <-third; status != 500 {
		t.Errorf("the request got %d", status)
	}
	h.waitRunning(t, 0)
	if got := l.take(); strings.Count(got, "a new one starts") != 1 {
		t.Errorf("log: %s", got)
	}
	srv.Close()
	http.DefaultClient.CloseIdleConnections()
	for range 200 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	buf := make([]byte, 1<<20)
	t.Errorf("%d goroutines, %d before:\n%s", runtime.NumGoroutine(), before, buf[:runtime.Stack(buf, true)])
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
