package asgi

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// PanicOfHost panics with value, or makes a mistake in the code of internal/vm when that
// is nil. It is in the package asgi_test, as a panic of this one is a mistake of orochi's.
var PanicOfHost func(value any)

// panicBody is a body, and a connection, whose Read panics with value, or makes a mistake
// in the code of internal/vm when that is nil.
type panicBody struct {
	net.Conn
	body  io.ReadCloser
	value any
}

func (b *panicBody) Read(p []byte) (int, error) {
	if b.Conn != nil {
		if n, err := b.Conn.Read(p); err != nil {
			return n, err
		}
	}
	PanicOfHost(b.value)
	return 0, nil
}

func (b *panicBody) Close() error {
	if b.Conn != nil {
		return b.Conn.Close()
	}
	return b.body.Close()
}

type panicHijacker struct {
	http.ResponseWriter
	value any
}

func (w *panicHijacker) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *panicHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	return &panicBody{Conn: conn, value: w.value}, rw, err
}

// TestReadPanics: the panic of a body or a connection of the host's, which goroutines of
// the server read, goes on in the goroutine of the handler, with its value.
func TestReadPanics(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	sockets, sl := testConfig(t, "sockets:app")
	ws, _ := serve(t, sockets)
	for _, value := range []any{"mine", http.ErrAbortHandler} {
		panics := make(chan any, 1)
		handler := func(app *App, wrap func(w http.ResponseWriter, r *http.Request) http.ResponseWriter) *httptest.Server {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer func() {
					panics <- recover()
					panic(http.ErrAbortHandler)
				}()
				app.ServeHTTP(wrap(w, r), r)
			}))
			t.Cleanup(srv.Close)
			return srv
		}
		srv := handler(app, func(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
			r.Body = &panicBody{body: r.Body, value: value}
			return w
		})
		for range 3 {
			if resp, err := http.Post(srv.URL+"/echo", "text/plain", strings.NewReader("text")); err == nil {
				t.Errorf("the client gets %s", resp.Status)
				resp.Body.Close()
			}
			if r := <-panics; r != value {
				t.Errorf("the handler panics with %v, want %v", r, value)
			}
		}
		srv = handler(ws, func(w http.ResponseWriter, r *http.Request) http.ResponseWriter { return &panicHijacker{w, value} })
		for range 3 {
			c := dialWS(t, srv, "/echo")
			c.send(frame(0x81, "text"))
			for got := ""; got != "end" && got != "nothing in time"; got = c.next() {
			}
			if r := <-panics; r != value {
				t.Errorf("the handler of the websocket panics with %v, want %v", r, value)
			}
		}
		for _, l := range []*logs{l, sl} {
			got, want := l.take(), 3
			if value == http.ErrAbortHandler {
				want = 0
			}
			if strings.Count(got, "a read of the request panicked: mine\ngoroutine ") != want || strings.Count(got, "reads_host_test.go") < want {
				t.Errorf("log: %s", got)
			}
		}
	}
}

// TestReadInternalError: a mistake of orochi's own in the goroutine that reads a body or
// the frames of a websocket ends the interpreter of the request. Its client gets 500 or a
// Close frame, and a new interpreter serves the next one.
func TestReadInternalError(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	sockets, sl := testConfig(t, "sockets:app")
	ws, _ := serve(t, sockets)
	bad := func(app *App, wrap func(w http.ResponseWriter, r *http.Request) http.ResponseWriter) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Good") == "" && r.URL.Path == "/echo" {
				w = wrap(w, r)
			}
			app.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	srv := bad(app, func(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
		r.Body = &panicBody{body: r.Body}
		return w
	})
	wsrv := bad(ws, func(w http.ResponseWriter, r *http.Request) http.ResponseWriter { return &panicHijacker{w, nil} })
	for range 3 {
		resp, err := http.Post(srv.URL+"/echo", "text/plain", strings.NewReader("text"))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Body.Close(); resp.StatusCode != 500 {
			t.Errorf("the client gets %s", resp.Status)
		}
		req, _ := http.NewRequest("POST", srv.URL+"/echo", strings.NewReader("text"))
		req.Header.Set("Good", "1")
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || !strings.Contains(string(body), "text") {
			t.Errorf("the next request gets %s %q", resp.Status, body)
		}
		resp.Body.Close()

		c := dialWS(t, wsrv, "/echo")
		c.send(frame(0x81, "text"))
		last := ""
		for got := ""; got != "end" && got != "nothing in time"; got = c.next() {
			last = got
		}
		if !strings.Contains(last, "1011") {
			t.Errorf("the websocket ends with %q", last)
		}
		c = dialWS(t, wsrv, "/echo", "Good: 1") // a new interpreter has it: the log is written
		c.send(frame(0x81, "text"))
		if got := c.next(); !strings.Contains(got, "text") {
			t.Errorf("the next websocket gets %q", got)
		}
		for _, l := range []*logs{l, sl} {
			if got := l.take(); strings.Count(got, "a new one starts") != 1 || !strings.Contains(got, "an internal error in vm.") {
				t.Errorf("log: %s", got)
			}
		}
	}
}
