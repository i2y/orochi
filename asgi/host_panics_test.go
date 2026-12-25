package asgi

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// duplexPanics and unwrapPanics are ResponseWriters of the host's whose method of
// http.ResponseController panics.
type duplexPanics struct{ http.ResponseWriter }

func (w duplexPanics) EnableFullDuplex() error { PanicOfHost("mine"); return nil }

type unwrapPanics struct{ http.ResponseWriter }

func (w unwrapPanics) Unwrap() http.ResponseWriter { PanicOfHost("mine"); return nil }

// contextPanics is a context, and addrPanics an address in one, whose methods panic.
type contextPanics struct {
	context.Context
	done bool
}

func (c contextPanics) Value(key any) any {
	if key == http.LocalAddrContextKey && !c.done {
		PanicOfHost("mine")
	}
	return c.Context.Value(key)
}

func (c contextPanics) Done() <-chan struct{} {
	if c.done {
		PanicOfHost("mine")
	}
	return c.Context.Done()
}

type addrPanics struct{ net.Addr }

func (addrPanics) String() string { PanicOfHost("mine"); return "" }

// callsApp calls the module testcalls of the test.
const callsApp = `
import testcalls
served = 0
async def app(scope, receive, send):
    global served
    if scope['type'] == 'lifespan': raise NotImplementedError
    if scope['type'] == 'websocket':
        await receive()
        await send({'type': 'websocket.accept'})
        while (await receive())['type'] != 'websocket.disconnect': pass
        return
    served += 1
    path = scope['path']
    if path == '/function': testcalls.panics()
    if path == '/print': print('to a Writer', flush=True)
    if path == '/raises': raise ValueError
    if path == '/wait':
        while (await receive())['type'] != 'http.disconnect': pass
        return
    await send({'type': 'http.response.start', 'status': 200, 'headers': []})
    await send({'type': 'http.response.body', 'body': b'%d' % served})
`

type writerPanics struct{}

func (writerPanics) Write([]byte) (int, error) { PanicOfHost("mine"); return 0, nil }

func callsConfig(t *testing.T) (Config, *logs) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "calls.py"), []byte(callsApp), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, l := testConfig(t, "calls:app")
	cfg.Options.Path = append(cfg.Options.Path, dir)
	cfg.Lifespan = "off"
	cfg.Options.Stdout = writerPanics{}
	cfg.Options.Modules = []*orochi.Module{orochi.NewModule("testcalls", orochi.Members{
		"panics": orochi.FuncOf("panics", func() { PanicOfHost("mine") }),
	})}
	return cfg, l
}

// TestHostPanicsOfRequest: the panic of a ResponseWriter or a context of the host's goes out
// of ServeHTTP, and costs neither the interpreter nor its only place for a request. That
// of a function that the application calls costs the interpreter, whose loop it leaves.
func TestHostPanicsOfRequest(t *testing.T) {
	cfg, l := callsConfig(t)
	cfg.MaxRequests = 1
	app, srv := serve(t, cfg)
	served := 0
	for _, c := range []struct {
		name, path string
		wrap       func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request)
	}{
		{"EnableFullDuplex", "/", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
			return duplexPanics{w}, r
		}},
		{"Unwrap", "/", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
			return unwrapPanics{w}, r
		}},
		{"Value", "/", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
			return w, r.WithContext(contextPanics{r.Context(), false})
		}},
		{"Addr", "/", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
			return w, r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(addrPanics{})))
		}},
		{"Done", "/wait", func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
			return w, r.WithContext(contextPanics{r.Context(), true})
		}},
	} {
		for range 2 {
			w, r := c.wrap(httptest.NewRecorder(), httptest.NewRequest("POST", c.path, strings.NewReader("text")))
			func() {
				defer func() {
					if r := recover(); r != "mine" {
						t.Errorf("%s: ServeHTTP panics with %v", c.name, r)
					}
				}()
				app.ServeHTTP(w, r)
			}()
		}
		status, body := get(t, srv.URL+"/")
		last := served
		served, _ = strconv.Atoi(body)
		// Done can panic before the application gets the request, when it waits for a place.
		if status != 200 || served <= last || served > last+3 || c.path != "/wait" && served != last+1 {
			t.Errorf("after %s: status %d %q, after %d requests in this interpreter", c.name, status, body, last)
		}
		if got := l.take(); got != "" {
			t.Errorf("%s: log: %s", c.name, got)
		}
	}
	for _, path := range []string{"/function", "/print"} {
		for range 2 {
			if status, body := get(t, srv.URL+path); status != 500 {
				t.Errorf("%s: status %d %q", path, status, body)
			}
			if status, body := get(t, srv.URL+"/"); status != 200 || body != "1" {
				t.Errorf("after %s: status %d %q", path, status, body)
			}
			if got := l.take(); strings.Count(got, "asgi: interpreter 0 ended: a panic of the program's own code: mine; a new one starts\ngoroutine ") != 1 ||
				!strings.Contains(got, "reads_host_test.go") {
				t.Errorf("%s: log: %s", path, got)
			}
		}
	}
}

// TestHostPanicOfStart: a panic of the host's while an interpreter starts is an error of New.
func TestHostPanicOfStart(t *testing.T) {
	cfg, l := callsConfig(t)
	cfg.App = "testcalls:panics"
	cfg.Factory = true
	app, err := New(context.Background(), cfg)
	if err == nil || err.Error() != "a panic of the program's own code: mine" {
		t.Errorf("New: %v %v", app, err)
	}
	if got := l.take(); strings.Count(got, "asgi: the interpreter ended while it started: a panic of the program's own code: mine\ngoroutine ") != 1 {
		t.Errorf("log: %s", got)
	}
}

// deadlineHijacker gives a connection whose SetWriteDeadline panics once armed is closed.
type deadlineHijacker struct {
	http.ResponseWriter
	armed chan struct{}
}

func (w deadlineHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	return deadlineConn{conn, w.armed}, rw, err
}

type deadlineConn struct {
	net.Conn
	armed chan struct{}
}

func (c deadlineConn) SetWriteDeadline(at time.Time) error {
	select {
	case <-c.armed:
		PanicOfHost("mine")
	default:
	}
	return c.Conn.SetWriteDeadline(at)
}

// TestHostPanicsOfShutdown: a connection of the host's that panics in the Shutdown ends
// itself in its handler, and Shutdown goes on.
func TestHostPanicsOfShutdown(t *testing.T) {
	cfg, l := callsConfig(t)
	app, _ := serve(t, cfg)
	armed, ends := make(chan struct{}), make(chan any, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { ends <- recover() }()
		app.ServeHTTP(deadlineHijacker{w, armed}, r)
	}))
	defer srv.Close()
	for range 2 {
		dialWS(t, srv, "/")
	}
	close(armed)
	if err := app.Shutdown(context.Background()); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	for range 2 {
		if r := <-ends; r != "mine" {
			t.Errorf("ServeHTTP panics with %v", r)
		}
	}
	if got := l.take(); strings.Count(got, "The deadline of a connection panicked: mine\ngoroutine ") != 2 {
		t.Errorf("log: %s", got)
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
