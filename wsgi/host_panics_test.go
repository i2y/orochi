package wsgi

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// duplexPanics, unwrapPanics and deadlinePanics are ResponseWriters of the host's whose
// method of http.ResponseController panics.
type duplexPanics struct{ http.ResponseWriter }

func (w duplexPanics) EnableFullDuplex() error { PanicOfHost("mine"); return nil }

type unwrapPanics struct{ http.ResponseWriter }

func (w unwrapPanics) Unwrap() http.ResponseWriter { PanicOfHost("mine"); return nil }

type deadlinePanics struct{ http.ResponseWriter }

func (w deadlinePanics) EnableFullDuplex() error { return nil }

func (w deadlinePanics) SetReadDeadline(time.Time) error { PanicOfHost("mine"); return nil }

// valuePanics is a context, and addrPanics an address in one, whose methods panic.
type valuePanics struct{ context.Context }

func (c valuePanics) Value(key any) any {
	if key == http.LocalAddrContextKey {
		PanicOfHost("mine")
	}
	return c.Context.Value(key)
}

type addrPanics struct{ net.Addr }

func (addrPanics) String() string { PanicOfHost("mine"); return "" }

// callsApp calls the module testcalls of the test.
const callsApp = `
import testcalls, threading
lock, served = threading.Lock(), 0
def app(environ, start_response):
    global served
    served += 1
    path = environ['PATH_INFO']
    if path == '/function':
        with lock: testcalls.panics()
    if path == '/print':
        with lock: print('to a Writer', flush=True)
    if path == '/raises': raise ValueError
    if path == '/writes':
        write = start_response('200 OK', [])
        try:
            write(b'1')
        finally:
            try: write(b'2')
            finally: testcalls.after()
    with lock: start_response('200 OK', [])
    environ['wsgi.input'].read()
    return [b'%d' % served]
`

// callsConfig has the function after of testcalls too, when it is given.
func callsConfig(t *testing.T, after ...func()) (Config, *logs) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "calls.py"), []byte(callsApp), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, l := testConfig(t, "calls:app")
	cfg.Options.Path = append(cfg.Options.Path, dir)
	cfg.Options.Stdout = writerPanics{}
	members := orochi.Members{"panics": orochi.FuncOf("panics", func() { PanicOfHost("mine") })}
	for _, f := range after {
		members["after"] = orochi.FuncOf("after", f)
	}
	cfg.Options.Modules = []*orochi.Module{orochi.NewModule("testcalls", members)}
	return cfg, l
}

type writerPanics struct{}

func (writerPanics) Write([]byte) (int, error) { PanicOfHost("mine"); return 0, nil }

// TestHostPanicsOfRequest: the panic of any code of the host's that a request comes to goes
// out of ServeHTTP, and costs neither the interpreter nor its only place for a request.
func TestHostPanicsOfRequest(t *testing.T) {
	for _, threads := range []int{1, 2} {
		cfg, l := callsConfig(t)
		cfg.Threads = threads
		app, _ := serve(t, cfg)
		served := 0
		for _, c := range []struct {
			name, path, log string
			wrap            func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request)
		}{
			{"EnableFullDuplex", "/", "", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
				return duplexPanics{w}, r
			}},
			{"Unwrap", "/", "", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
				return unwrapPanics{w}, r
			}},
			{"Value", "/", "", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
				return w, r.WithContext(valuePanics{r.Context()})
			}},
			{"Addr", "/", "", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
				return w, r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(addrPanics{})))
			}},
			{"function", "/function", "A WSGI application called code that panicked: mine\ngoroutine ", nil},
			{"Stdout", "/print", "A WSGI application called code that panicked: mine\ngoroutine ", nil},
		} {
			for range threads + 1 {
				rec := httptest.NewRecorder()
				r := httptest.NewRequest("POST", c.path, strings.NewReader("text"))
				w := http.ResponseWriter(rec)
				if c.wrap != nil {
					w, r = c.wrap(w, r)
				} else {
					served++
				}
				func() {
					defer func() {
						if r := recover(); r != "mine" {
							t.Errorf("%s: ServeHTTP panics with %v", c.name, r)
						}
					}()
					app.ServeHTTP(w, r)
				}()
				if got := l.take(); c.log == "" && got != "" || strings.Count(got, c.log) != 1 && c.log != "" || c.log != "" && !strings.Contains(got, "reads_host_test.go") {
					t.Errorf("%s: log: %s", c.name, got)
				}
			}
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
			served++
			if got := rec.Body.String(); rec.Code != 200 || got != fmt.Sprint(served) {
				t.Errorf("after %s: status %d %q, want %d requests in this interpreter", c.name, rec.Code, got, served)
			}
		}
	}
}

// blockedBody is a body whose first Read says that it has begun, waits, and gives one byte.
type blockedBody struct {
	begun, goesOn chan struct{}
	reads         atomic.Int32
}

func (b *blockedBody) Read(p []byte) (int, error) {
	if b.reads.Add(1) > 1 {
		return 0, io.EOF
	}
	close(b.begun)
	<-b.goesOn
	p[0] = 'x'
	return 1, nil
}

func (b *blockedBody) Close() error { return nil }

// TestHostPanicsOfShutdown: a Shutdown whose time is over ends the reads and writes of the
// requests, and a ResponseWriter that panics then ends its own request only.
func TestHostPanicsOfShutdown(t *testing.T) {
	cfg, l := callsConfig(t)
	cfg.Threads = 2
	app, _ := serve(t, cfg)
	bodies := [2]*blockedBody{}
	writers := [2]*httptest.ResponseRecorder{}
	ends := make(chan any, 2)
	for i := range bodies {
		bodies[i] = &blockedBody{begun: make(chan struct{}), goesOn: make(chan struct{})}
		writers[i] = httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", nil)
		r.Body, r.ContentLength = bodies[i], 4
		go func() {
			defer func() { ends <- recover() }()
			app.ServeHTTP(deadlinePanics{writers[i]}, r)
		}()
		<-bodies[i].begun
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	down := make(chan error, 1)
	go func() { down <- app.Shutdown(ctx) }()
	// The handlers return while the reads still wait, as net/http closes the connection then.
	for range bodies {
		if r := <-ends; r != "mine" {
			t.Errorf("ServeHTTP panics with %v", r)
		}
	}
	for _, b := range bodies {
		close(b.goesOn)
	}
	if err := <-down; err != context.Canceled {
		t.Errorf("Shutdown: %v", err)
	}
	// The interpreter begins no other call of what the handlers have given back.
	for i, b := range bodies {
		if n := b.reads.Load(); n != 1 || writers[i].Body.Len() != 0 || len(writers[i].Header()) != 0 {
			t.Errorf("%d reads, response %q %v", n, writers[i].Body, writers[i].Header())
		}
	}
	if got := l.take(); strings.Count(got, "The deadlines of a request panicked: mine\ngoroutine ") != 2 {
		t.Errorf("log: %s", got)
	}
}

// blockedWriter is a ResponseWriter whose first Write says that it has begun, and waits.
// It has the names of the calls that begin.
type blockedWriter struct {
	begun, goesOn chan struct{}
	mu            sync.Mutex
	calls         []string
}

func (w *blockedWriter) call(name string) (first bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	first = !slices.Contains(w.calls, name)
	w.calls = append(w.calls, name)
	return first
}

func (w *blockedWriter) Header() http.Header { w.call("Header"); return http.Header{} }
func (w *blockedWriter) WriteHeader(int)     { w.call("WriteHeader") }
func (w *blockedWriter) Flush()              { w.call("Flush") }

func (w *blockedWriter) Write(p []byte) (int, error) {
	if w.call("Write") {
		close(w.begun)
		<-w.goesOn
	}
	return len(p), nil
}

// TestHostPanicWhileWriting: ServeHTTP returns by a panic while the interpreter is in a
// Write. That one ends later, and no other call of the ResponseWriter follows it.
func TestHostPanicWhileWriting(t *testing.T) {
	after := make(chan struct{})
	cfg, _ := callsConfig(t, func() { close(after) })
	app, _ := serve(t, cfg)
	w := &blockedWriter{begun: make(chan struct{}), goesOn: make(chan struct{})}
	end := make(chan any, 1)
	go func() {
		defer func() { end <- recover() }()
		app.ServeHTTP(deadlinePanics{w}, httptest.NewRequest("GET", "/writes", nil))
	}()
	<-w.begun
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	down := make(chan error, 1)
	go func() { down <- app.Shutdown(ctx) }()
	if r := <-end; r != "mine" {
		t.Errorf("ServeHTTP panics with %v", r)
	}
	close(w.goesOn)
	<-after // the application has written once more
	if err := <-down; err != context.Canceled {
		t.Errorf("Shutdown: %v", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if got := strings.Join(w.calls, " "); got != "Header WriteHeader Write" {
		t.Errorf("the calls of the ResponseWriter: %s", got)
	}
}

// TestHostPanicOfLogf: a Logf that panics changes nothing for the requests.
func TestHostPanicOfLogf(t *testing.T) {
	cfg, _ := callsConfig(t)
	cfg.Logf = func(string, ...any) { PanicOfHost("mine") }
	_, srv := serve(t, cfg)
	for i := range 3 {
		if status, _ := get(t, srv.URL+"/raises"); status != 500 {
			t.Errorf("status %d", status)
		}
		if status, body := get(t, srv.URL+"/"); status != 200 || body != fmt.Sprint(2*i+2) {
			t.Errorf("the next request gets %d %q", status, body)
		}
	}
}
