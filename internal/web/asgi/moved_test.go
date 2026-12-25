package asgi

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web/embed"
	"github.com/i2y/orochi/stdlib"
)

// PanicOfHost panics with value in the package asgi_test: a panic of this one is a mistake
// of orochi's.
var PanicOfHost func(value any)

type bodyFunc func([]byte) (int, error)

func (f bodyFunc) Read(p []byte) (int, error) { return f(p) }

// TestBodyOfMovedRequest: a read of the body that began in one worker panics while the
// request moves to another one, which has not taken it. The panic is no event for that one:
// the reader does not touch h.w, which serveHTTP sets at that time.
func TestBodyOfMovedRequest(t *testing.T) {
	interp, err := embed.New(orochi.Options{Stdlib: stdlib.FS})()
	if err != nil {
		t.Fatal(err)
	}
	defer interp.Close(context.Background())
	var thread *vm.ThreadState
	if err := interp.Main(context.Background(), func(ts *vm.ThreadState) error { thread = ts; return nil }); err != nil {
		t.Fatal(err)
	}
	app := &App{cfg: Config{Logf: t.Logf}}
	first, second := &worker{app: app, ts: thread}, &worker{app: app, ts: thread}
	reads, goesOn, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h := &httpSession{notify: make(chan struct{}, 1)}
	h.r = httptest.NewRequest("POST", "/", io.NopCloser(bodyFunc(func([]byte) (int, error) {
		close(reads)
		<-goesOn
		PanicOfHost("mine")
		return 0, nil
	})))
	h.room.L = &h.mu
	h.w = first
	go h.readBody(first, done)
	<-reads
	close(goesOn)
	h.w = second // under the race detector, a use of h.w by the reader is found also here
	<-done
	if len(first.inbox) != 0 || len(second.inbox) != 0 {
		t.Errorf("events %v and %v", first.inbox, second.inbox)
	}
	if h.panicked != "mine" || h.bodyErr != errBodyPanic || len(h.notify) != 1 {
		t.Errorf("panicked %v, error %v, %d", h.panicked, h.bodyErr, len(h.notify))
	}
}
