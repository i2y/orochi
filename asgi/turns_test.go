package asgi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
)

// TestTurns: with one processor, goroutines that are ready to run get their turn while
// requests come without a pause. Go keeps some of them, as those of connections that it has
// found ready after a while, in a queue of all processors, and looks there only at
// every 61st goroutine that it starts as long as the processor's own queue has one.
// Here the requests are such ones: each wakes the interpreter, which wakes the next.
func TestTurns(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	cfg, l := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	const requests = 2000
	var turns atomic.Int64
	var over atomic.Bool
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for !over.Load() {
			turns.Add(1)
			runtime.Gosched() // to the end of that queue
		}
	}()
	for range requests {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/plain", nil))
		if rec.Code != http.StatusOK {
			body, _ := io.ReadAll(rec.Body)
			t.Fatalf("status %d: %s", rec.Code, body)
		}
	}
	over.Store(true)
	<-ended
	if n := turns.Load(); n < requests/2 {
		t.Errorf("%d turns of another goroutine in %d requests", n, requests)
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}
