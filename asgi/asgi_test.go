package asgi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi"
	impl "github.com/i2y/orochi/internal/web/asgi"
	"github.com/i2y/orochi/internal/web/embed"
	"github.com/i2y/orochi/stdlib"
)

// logs collects the log of an App.
type logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *logs) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

// take returns the log and empties it.
func (l *logs) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := strings.Join(l.lines, "\n")
	l.lines = nil
	return s
}

// cacheDir keeps the compiled standard library for all interpreters of the
// tests.
var cacheDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "asgi")
	if err != nil {
		panic(err)
	}
	cacheDir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func testConfig(t testing.TB, app string) (Config, *logs) {
	t.Helper()
	dir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	l := new(logs)
	return Config{
		App:          app,
		Interpreters: 1,
		Options:      orochi.Options{Stdlib: stdlib.FS, StdlibCacheDir: cacheDir, Path: []string{dir}},
		Logf:         l.logf,
	}, l
}

// serve starts app of testdata/apps.py behind a server of net/http.
func serve(t testing.TB, cfg Config) (*App, *httptest.Server) {
	t.Helper()
	app, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return app, serveApp(t, app)
}

// times are the times of the server that a test sets; 0 is that of the server.
type times struct{ linger, hurried, write time.Duration }

// serveTimes is serve for a server with other times.
func serveTimes(t testing.TB, cfg Config, set times) (*App, *httptest.Server) {
	t.Helper()
	app, err := impl.New(context.Background(), impl.Config{
		App: cfg.App, Lifespan: "auto", Logf: cfg.Logf, New: embed.New(cfg.Options),
		LingerTime: set.linger, HurriedTime: set.hurried, WriteTime: set.write,
	})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{app}
	return a, serveApp(t, a)
}

func serveApp(t testing.TB, app *App) *httptest.Server {
	srv := httptest.NewServer(app)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		app.Shutdown(ctx)
	})
	return srv
}

// testHost is the module testhost of an application, which tells the test where
// its requests are.
type testHost struct {
	released atomic.Bool // the requests of /held go on
	mu       sync.Mutex
	said     map[string]int
}

// hear gives the application of cfg a testHost.
func hear(cfg *Config) *testHost {
	h := &testHost{said: make(map[string]int)}
	cfg.Options.Modules = append(cfg.Options.Modules, orochi.NewModule("testhost", orochi.Members{
		"released": orochi.FuncOf("released", h.released.Load),
		"tell": orochi.FuncOf("tell", func(what string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.said[what]++
		}),
	}))
	return h
}

// wait waits until the application has said what n times more.
func (h *testHost) wait(t testing.TB, what string, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d times %q of the application", n, what), func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.said[what] < n {
			return false
		}
		h.said[what] -= n
		return true
	})
}

func get(t testing.TB, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s: %v (after %q)", url, err, body)
	}
	return resp.StatusCode, string(body)
}

// waitEvents returns the events of the application once there are n.
func waitEvents(t testing.TB, url string, n int) string {
	t.Helper()
	var all []any
	for end := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		_, body := get(t, url+"/take_events")
		var events []any
		if err := json.Unmarshal([]byte(body), &events); err != nil {
			t.Fatal(err)
		}
		all = append(all, events...)
		if len(all) >= n || time.Now().After(end) {
			break
		}
	}
	text, _ := json.Marshal(all)
	return string(text)
}

func TestPlain(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for range 3 {
		if status, body := get(t, srv.URL+"/plain"); status != 200 || body != "Hello, World!" {
			t.Fatalf("got %d %q", status, body)
		}
	}
	if status, body := get(t, srv.URL+"/nowhere"); status != 404 || body != "no route /nowhere" {
		t.Errorf("got %d %q", status, body)
	}
	resp, err := http.Head(srv.URL + "/plain")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength != 13 {
		t.Errorf("HEAD: %d, Content-Length %d", resp.StatusCode, resp.ContentLength)
	}
	for path, want := range map[string]string{
		"/threads":         "True",
		"/sockets":         "10",
		"/sleep?0.02":      "slept",
		"/context?a":       "unset a Task True",
		"/context?b":       "unset b Task True",
		"/kinds":           "abcd",
		"/state":           `{"shared": ["from startup"], "plain": "text"}`,
		"/returns_nothing": "Internal Server Error",
	} {
		if _, body := get(t, srv.URL+path); body != want {
			t.Errorf("%s: got %q, want %q", path, body, want)
		}
	}
	// The copy of the state is a shallow one.
	if _, body := get(t, srv.URL+"/state"); body != `{"shared": ["from startup", 1], "plain": "text"}` {
		t.Errorf("second /state: got %q", body)
	}
	if got := l.take(); got != "ASGI callable returned without starting response." {
		t.Errorf("log: %q", got)
	}
}

func TestScope(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	cfg.RootPath = "/api"
	app, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/scope" {
			// The route is found by the path, which the test varies.
			r.Header.Set("X-Path", r.URL.EscapedPath())
		}
		app.ServeHTTP(w, r)
	}))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "POST /sc%6fpe?a=%20b&c HTTP/1.1\r\nhost: example\r\nx-b: 2\r\nX-A: 1\r\nx-b: 1\r\nx_c: \xe9\r\n"+
		"content-type: text/plain\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n0\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	// The root path is in the way of apps.py's routes: the answer is its 404.
	if resp.StatusCode != 404 || string(body) != "no route /api/scope" {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}
}

func TestScopeKeys(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "POST /sc%6fpe?a=%20b&c HTTP/1.1\r\nhost: example\r\nx-b: 2\r\nX-A: 1\r\nx-b: 1\r\nx_c: \xe9\r\n"+
		"content-type: text/plain\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n0\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("%v: %q", err, body)
	}
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	chost, cport, _ := net.SplitHostPort(conn.LocalAddr().String())
	want := fmt.Sprintf(`{"asgi":{"spec_version":"2.5","version":"3.0"},"client":[%q,%s],`+
		`"extensions":{"http.response.trailers":{}},`+
		`"headers":[["connection","close"],["content-type","text/plain"],["host","example"],["transfer-encoding","chunked"],`+
		`["x-a","1"],["x-b","2"],["x-b","1"],["x_c","é"]],`+
		`"http_version":"1.1","method":"POST","path":"/scope","query_string":"a=%%20b\u0026c","raw_path":"/sc%%6fpe",`+
		`"root_path":"","scheme":"http","server":[%q,%s],"type":"http"}`, chost, cport, host, port)
	text, _ := json.Marshal(got)
	if string(text) != want {
		t.Errorf("got  %s\nwant %s", text, want)
	}
}

func TestBodies(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for _, n := range []int{0, 1, 5000, 64 << 10, 64<<10 + 1, 1 << 20, 5 << 20} {
		want := strings.Repeat("0123456789abcdef", n/16+1)[:n]
		for _, path := range []string{"/echo", "/parts"} {
			for _, chunked := range []bool{false, true} {
				var body io.Reader = strings.NewReader(want)
				if chunked {
					body = io.MultiReader(body) // hides the length
				}
				resp, err := http.Post(srv.URL+path, "text/plain", body)
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || resp.StatusCode != 200 || string(got) != want {
					t.Errorf("%s of %d bytes, chunked %v: status %d, %d bytes, %v", path, n, chunked, resp.StatusCode, len(got), err)
				}
			}
		}
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

// TestInterleaved sends a part of a body only after the answer to the one
// before.
func TestInterleaved(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	r, w := io.Pipe()
	req, _ := http.NewRequest("POST", srv.URL+"/parts", r)
	go io.WriteString(w, "part 0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 100)
	for i := range 5 {
		if i > 0 {
			fmt.Fprintf(w, "part %d", i)
		}
		n, err := io.ReadFull(resp.Body, buf[:6])
		if err != nil || string(buf[:n]) != fmt.Sprintf("part %d", i) {
			t.Fatalf("got %q, %v", buf[:n], err)
		}
	}
	w.Close()
	if rest, err := io.ReadAll(resp.Body); err != nil || len(rest) != 0 {
		t.Errorf("rest %q, %v", rest, err)
	}
}

// TestStream looks that the headers go out before the first part, and each
// part when it is sent.
func TestStream(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	resp, err := http.Get(srv.URL + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type %q", ct)
	}
	get(t, srv.URL+"/open_gate")
	buf := make([]byte, 27)
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != "data: 0\n\ndata: 1\n\ndata: 2\n\n" {
		t.Errorf("got %q, %v", buf, err)
	}
	get(t, srv.URL+"/open_gate")
	if rest, err := io.ReadAll(resp.Body); err != nil || string(rest) != "end" {
		t.Errorf("rest %q, %v", rest, err)
	}
}

// TestBusyLoop looks that the start of a response goes out while the loop
// never sleeps.
func TestBusyLoop(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	resp, err := http.Get(srv.URL + "/busy") // returns with the headers
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	get(t, srv.URL+"/open_gate")
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "late" {
		t.Errorf("got %q, %v", body, err)
	}
}

// TestSelect calls the select of the loop from a task that runs while the
// loop selects, and from another thread.
func TestSelect(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	_, body := get(t, srv.URL+"/selects")
	if want := "selected\nselect() is the event loop's, in its thread"; body != want {
		t.Errorf("got  %q\nwant %q", body, want)
	}
	if _, body := get(t, srv.URL+"/plain"); body != "Hello, World!" {
		t.Errorf("then got %q", body)
	}
}

func TestDisconnect(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/wait_gone", nil)
	done := make(chan error)
	go func() {
		_, err := http.DefaultClient.Do(req)
		done <- err
	}()
	if got := waitEvents(t, srv.URL, 1); got != `["waiting"]` {
		t.Fatalf("events %s", got)
	}
	cancel()
	<-done
	if got := waitEvents(t, srv.URL, 2); got != `["http.disconnect","ClientDisconnected"]` {
		t.Errorf("events %s", got)
	}
	get(t, srv.URL+"/after_complete")
	if got := waitEvents(t, srv.URL, 2); got != `["http.disconnect","RuntimeError: Unexpected ASGI message 'http.response.body' sent, after response already completed."]` {
		t.Errorf("events %s", got)
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

func TestErrors(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for path, want := range map[string]string{
		"/raises":         "ValueError: before the start",
		"/raises_between": "ValueError: between start and body",
	} {
		if status, body := get(t, srv.URL+path); status != 500 || body != "Internal Server Error" {
			t.Errorf("%s: got %d %q", path, status, body)
		}
		if got := l.take(); !strings.HasPrefix(got, "Exception in ASGI application\nTraceback (most recent call last):\n") || !strings.HasSuffix(got, "\n"+want) {
			t.Errorf("%s: log %s", path, got)
		}
	}
	for path, want := range map[string]string{
		"/raises_late": "ValueError: after the start",
		"/incomplete":  "ASGI callable returned without completing response.",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%s: got %d %q, %v", path, resp.StatusCode, body, err)
		}
		if got := l.take(); !strings.HasSuffix(got, want) {
			t.Errorf("%s: log %s", path, got)
		}
	}
	if status, body := get(t, srv.URL+"/returns_value"); status != 200 || body != "x" {
		t.Errorf("got %d %q", status, body)
	}
	get(t, srv.URL+"/plain")
	if got := l.take(); got != "ASGI callable should return None, but returned '5'." {
		t.Errorf("log %s", got)
	}
}

func TestBadMessages(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for name, want := range map[string]string{
		"body_first":   "RuntimeError: Expected ASGI message 'http.response.start', but got 'http.response.body'.",
		"no_type":      "KeyError: 'type'",
		"unknown":      "RuntimeError: Expected ASGI message 'http.response.start', but got 'http.unknown'.",
		"two_starts":   "RuntimeError: Expected ASGI message 'http.response.body', but got 'http.response.start'.",
		"no_status":    "KeyError: 'status'",
		"status_text":  "TypeError: 'str' object cannot be interpreted as an integer",
		"status_small": "ValueError: the status of a response must be from 200 to 999, not 99",
		"status_big":   "ValueError: the status of a response must be from 200 to 999, not 1000",
		"header_name":  "RuntimeError: Invalid HTTP header name.",
		"header_empty": "RuntimeError: Invalid HTTP header name.",
		"header_value": "RuntimeError: Invalid HTTP header value.",
		"header_one":   "ValueError: a header must be a pair of a name and a value, not 1 items",
		"header_str":   "TypeError: a bytes-like object is required, not 'str'",
		"headers_int":  "TypeError: 'int' object is not iterable",
		"body_str":     "TypeError: a bytes-like object is required, not 'str'",
		"message_none": "TypeError: 'NoneType' object is not subscriptable",
		"message_int":  "TypeError: 'int' object is not subscriptable",
		"length_long":  "RuntimeError: Response content longer than Content-Length",
		"length_short": "RuntimeError: Response content shorter than Content-Length",
		"length_bad":   "ValueError: invalid Content-Length header",
		"length_sign":  "ValueError: invalid Content-Length header",
		"length_two":   "ValueError: conflicting Content-Length headers",
		"coding":       "ValueError: a Transfer-Encoding other than chunked is not supported",
		"no_content":   "RuntimeError: a response with this status has no body",
	} {
		resp, err := http.Get(srv.URL + "/bad?" + name)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		status, wantBody := 500, "Internal Server Error"
		if name == "no_content" {
			status, wantBody = 204, ""
		}
		if resp.StatusCode != status || string(body) != wantBody {
			t.Errorf("%s: got %d %q", name, resp.StatusCode, body)
		}
		if got := waitEvents(t, srv.URL, 1); got != fmt.Sprintf("[%q]", want) {
			t.Errorf("%s: got  %s\nwant %s", name, got, want)
		}
		if got := l.take(); !strings.HasSuffix(got, "\n"+want) {
			t.Errorf("%s: log %s", name, got)
		}
	}
}

func TestTrailers(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	resp, err := http.Get(srv.URL + "/trailers")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "abc" || resp.Trailer.Get("X-Sum") != "3" || resp.Trailer.Get("X-More") != "4" {
		t.Errorf("got %q, %v, trailers %v", body, err, resp.Trailer)
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

// TestBackpressure looks that an application does not send faster than its
// client reads.
func TestBackpressure(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	const parts = 1000
	fmt.Fprintf(conn, "GET /big?%d HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n", parts)
	// Between two requests, an application that need not wait sends more.
	sent := 0
	for more := waitEvents(t, srv.URL, 1); more != "[]"; _, more = get(t, srv.URL+"/take_events") {
		sent += strings.Count(more, ",") + 1
	}
	if sent > parts/2 {
		t.Errorf("%d of %d parts were sent before the client read", sent, parts)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := io.Copy(io.Discard, resp.Body); err != nil || n != parts<<16 {
		t.Errorf("%d bytes, %v", n, err)
	}
}

func TestAwaitables(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	want := `[true, "cannot reuse already awaited coroutine", "http.request", "timeout", "cancelled"]`
	if _, body := get(t, srv.URL+"/awaitables"); body != want {
		t.Errorf("got  %s\nwant %s", body, want)
	}
	if got := waitEvents(t, srv.URL, 1); got != `[["http.disconnect","http.disconnect"]]` {
		t.Errorf("events %s", got)
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

func TestExpectContinue(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for path, want := range map[string]string{
		"/echo":  "HTTP/1.1 100 Continue", // the application reads the body
		"/plain": "HTTP/1.1 200 OK",       // it does not
	} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: x\r\nContent-Length: 3\r\nExpect: 100-continue\r\n\r\n", path)
		line, err := bufio.NewReader(conn).ReadString('\n')
		if strings.TrimSpace(line) != want {
			t.Errorf("%s: got %q, %v", path, line, err)
		}
		conn.Close()
	}
}

// TestFraming looks how the end of a response is told.
func TestFraming(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for request, want := range map[string]string{
		"GET /plain":        "Content-Length: 13", // complete before the headers went out
		"HEAD /plain":       "Content-Length: 13",
		"GET /resp?empty":   "Content-Length: 0",
		"HEAD /resp?empty":  "", // the application says nothing about GET's
		"GET /resp?length":  "Content-Length: 4",
		"GET /resp?stream":  "Transfer-Encoding: chunked",
		"GET /resp?lengths": "Content-Length: 4",
		"GET /resp?both":    "Transfer-Encoding: chunked",
		"GET /status?204":   "",
		"GET /status?304":   "",
	} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n", request)
		answer, err := io.ReadAll(conn)
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		head, _, _ := strings.Cut(string(answer), "\r\n\r\n")
		var got []string
		for _, line := range strings.Split(head, "\r\n") {
			if strings.HasPrefix(line, "Content-Length") || strings.HasPrefix(line, "Transfer-Encoding") {
				got = append(got, line)
			}
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s: got %q, want %q", request, got, want)
		}
	}
}

// TestStalledBody has clients that stop in the middle of their body.
func TestStalledBody(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	_, patient := serveTimes(t, cfg, times{linger: time.Hour})
	dial := func(srv *httptest.Server, path string) (net.Conn, *bufio.Reader) {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(time.Minute))
		fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc", path)
		return conn, bufio.NewReader(conn)
	}
	// The application reads a part and answers. The client gets the answer,
	// and the connection ends, as nothing can follow on it.
	conn, in := dial(srv, "/first_part")
	resp, err := http.ReadResponse(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "abc" {
		t.Errorf("got %q, %v", body, err)
	}
	if _, err := in.ReadByte(); err != io.EOF {
		t.Errorf("the connection did not end: %v", err)
	}
	conn.Close()
	// One that sends the rest in time can go on. The answer comes before that
	// time is over.
	conn, in = dial(patient, "/first_part")
	if resp, err = http.ReadResponse(in, nil); err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	io.WriteString(conn, "defghij"+"GET /plain HTTP/1.1\r\nHost: x\r\n\r\n")
	if resp, err = http.ReadResponse(in, nil); err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(resp.Body); string(body) != "Hello, World!" {
		t.Errorf("the next request got %q", body)
	}
	conn.Close()
	// One that leaves while the application waits for the rest.
	conn, _ = dial(srv, "/wait_body")
	if got := waitEvents(t, srv.URL, 1); got != `["http.request 3"]` {
		t.Errorf("events %s", got)
	}
	conn.Close()
	if got := waitEvents(t, srv.URL, 1); got != `["http.disconnect 0"]` {
		t.Errorf("events %s", got)
	}
	// That it sends no response to a client that left is no error.
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

// TestBadBody has a client that is still there after http.disconnect: its
// body is not valid. The application is in the same position as with one that
// has left, and the server answers.
func TestBadBody(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for query, want := range map[string]string{
		"return": "",
		"send":   "", // ClientDisconnected is nobody's error
		"raise":  "ValueError: the body is broken",
	} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(time.Minute))
		fmt.Fprintf(conn, "POST /bad_body?%s HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\nxyz\r\n", query)
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 400 || !resp.Close {
			t.Errorf("%s: got %s, close %v", query, resp.Status, resp.Close)
		}
		conn.Close()
		if got := l.take(); want == "" && got != "" || !strings.HasSuffix(got, want) {
			t.Errorf("%s: log %q, want %q", query, got, want)
		}
	}
}

// TestWrappedWriter puts a ResponseWriter between that has no more than the
// interface, as some middleware does: a client that stops in its body gets its
// answer, and the connection is not used again.
func TestWrappedWriter(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		app.ServeHTTP(struct{ http.ResponseWriter }{rw}, r)
	}))
	defer srv.Close()
	for _, body := range []string{"abc", "abcdefghij"} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(time.Minute))
		fmt.Fprintf(conn, "POST /first_part HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\n%s", body)
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Errorf("%s: %v", body, err)
			conn.Close()
			continue
		}
		got, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 200 || len(body) < 10 && !resp.Close {
			t.Errorf("%s: got %s %q, %v, Close %v", body, resp.Status, got, err, resp.Close)
		}
		conn.Close()
	}
}

// TestIgnoredBody has an application that never asks for the body, and a client
// that is slow to send it: it gets its answer at once, and can go on with the
// connection after the body.
func TestIgnoredBody(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serveTimes(t, cfg, times{linger: 50 * time.Millisecond})
	conn := dialSend(t, srv, "POST /ignores_body HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc")
	defer conn.Close()
	in := bufio.NewReader(conn)
	resp, err := http.ReadResponse(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "answer" || resp.StatusCode != 200 {
		t.Errorf("got %s %q, %v", resp.Status, body, err)
	}
	// The connection of a later request, whose application reads its body, ends.
	other := dialSend(t, srv, "POST /first_part HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc")
	defer other.Close()
	if answer, err := io.ReadAll(other); err != nil || !strings.HasSuffix(string(answer), "abc") {
		t.Errorf("the other request: %q, %v", answer, err)
	}
	io.WriteString(conn, "defghij"+"GET /plain HTTP/1.1\r\nHost: x\r\n\r\n")
	if resp, err = http.ReadResponse(in, nil); err != nil || resp.StatusCode != 200 {
		t.Errorf("the next request: %v, %v", resp, err)
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

// TestLimitedBody answers while it reads a body that http.MaxBytesReader
// limits: when the body is too large, that sets a header of the response.
func TestLimitedBody(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	host := hear(&cfg)
	app, _ := serve(t, cfg)
	srv := httptest.NewServer(http.MaxBytesHandler(app, 5))
	defer srv.Close()
	// A client that sends more is in time, however slow it is.
	app, _ = serveTimes(t, cfg, times{linger: time.Hour})
	patient := httptest.NewServer(http.MaxBytesHandler(app, 5))
	defer patient.Close()
	for _, test := range []struct {
		name, path string
		size       int
		send       []string
		// The answer; one after the limit can be 413.
		status int
		body   string
	}{
		{"whole", "/first_part", 5, []string{"abcde"}, 200, "abcde"},
		{"stops", "/first_part", 10, []string{"abc"}, 200, "abc"},
		{"stops in a stream", "/first_part_streams", 10, []string{"abc"}, 200, "abc-=nothing"},
		{"goes on", "/first_part_streams?more", 10, []string{"abc", "d"}, 200, "abc-=d"},
		{"too large", "/first_part", 10, []string{"abc", "defghij"}, 200, "abc"},
		{"too large at once", "/bad_body?return", 10, []string{"abcdefghij"}, 413, ""},
	} {
		srv, more := srv, test.send[1:]
		if len(more) > 0 {
			srv = patient
		}
		conn := dialSend(t, srv, fmt.Sprintf("POST %s HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n%s", test.path, test.size, test.send[0]))
		defer conn.Close()
		if strings.HasPrefix(test.path, "/first_part") {
			host.wait(t, "answers", 1)
		}
		if len(more) > 0 {
			io.WriteString(conn, more[0]) // close to the start of the response
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		body := make([]byte, len(test.body))
		if test.name == "goes on" {
			// The end of the response waits for the rest of the body.
			_, err = io.ReadFull(resp.Body, body)
		} else {
			body, err = io.ReadAll(resp.Body)
		}
		right := resp.StatusCode == test.status && (test.status != 200 || string(body) == test.body)
		if test.name == "too large" && resp.StatusCode == 413 {
			right = true
		}
		if err != nil || !right || strings.HasPrefix(test.name, "stops") && !resp.Close {
			t.Errorf("%s: got %s %q, %v, Close %v", test.name, resp.Status, body, err, resp.Close)
		}
		conn.Close()
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

// slowHeader is a ResponseWriter that takes its time to give the headers.
type slowHeader struct {
	http.ResponseWriter
	asked chan struct{}
	once  sync.Once
}

func (w *slowHeader) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *slowHeader) Header() http.Header {
	w.once.Do(func() {
		close(w.asked)
		time.Sleep(200 * time.Millisecond)
	})
	return w.ResponseWriter.Header()
}

// TestLimitedBodyHeaders sends the rest of a body that is too large while the
// headers of the response are being set: a test for the race detector.
func TestLimitedBodyHeaders(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	asked := make(chan struct{})
	srv := httptest.NewServer(http.MaxBytesHandler(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		app.ServeHTTP(&slowHeader{ResponseWriter: rw, asked: asked}, r)
	}), 5))
	defer srv.Close()
	conn := dialSend(t, srv, "POST /first_part HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc")
	defer conn.Close()
	<-asked
	io.WriteString(conn, "defghij")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != 200 || string(body) != "abc" {
		t.Errorf("got %s %q, %v", resp.Status, body, err)
	}
}

// TestLimitedBodyLate has bodies that turn out to be too large about when the
// response starts, or later.
func TestLimitedBodyLate(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	srv := httptest.NewServer(http.MaxBytesHandler(app, 5))
	defer srv.Close()
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			conn := dialSend(t, srv, "POST /first_part_streams HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc")
			defer conn.Close()
			time.Sleep(time.Duration(40+i) * time.Millisecond)
			io.WriteString(conn, "d")
			time.Sleep(time.Duration(i%8) * 5 * time.Millisecond)
			io.WriteString(conn, "efghij")
			// The response has begun, and is cut off, or it is a 413.
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil || resp.StatusCode != 200 && resp.StatusCode != 413 {
				t.Errorf("got %v, %v", resp, err)
				return
			}
			io.Copy(io.Discard, resp.Body)
		})
	}
	wg.Wait()
	if log := l.take(); log != "" {
		t.Errorf("log: %.1000s", log)
	}
}

// TestExpectStalled stops in the body that it was told to send.
func TestExpectStalled(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Minute))
	fmt.Fprint(conn, "POST /first_part HTTP/1.1\r\nHost: x\r\nExpect: 100-continue\r\nContent-Length: 10\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusContinue {
		t.Fatal(resp, err)
	}
	io.WriteString(conn, "abc")
	resp, err = http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "abc" || !resp.Close {
		t.Errorf("got %q, %v, Close %v", body, err, resp.Close)
	}
}

func TestLifespan(t *testing.T) {
	for _, test := range []struct{ app, mode, err, log string }{
		{"apps:app", "", "", ""},
		{"apps:Holder.app", "on", "", ""},
		{"apps:no_lifespan", "off", "", ""},
		{"apps:no_lifespan", "auto", "", "The application appears not to support the ASGI lifespan protocol: TypeError: only http"},
		{"apps:no_lifespan", "on", "TypeError: only http", ""},
		{"apps:failing_startup", "", "the startup of the application failed: no database", ""},
		{"apps:raising_startup", "on", "LookupError: in the startup", ""},
		{"apps:not_callable", "", "TypeError: the application 'apps:not_callable' is not callable", ""},
		{"apps:nothing", "", "AttributeError: module 'apps' has no attribute 'nothing'", ""},
		{"nothing:app", "", "ModuleNotFoundError: No module named 'nothing'", ""},
		{"apps", "", `ValueError: the application must be "<module>:<attribute>", not 'apps'`, ""},
	} {
		cfg, l := testConfig(t, test.app)
		cfg.Lifespan = test.mode
		app, err := New(context.Background(), cfg)
		if err != nil {
			if test.err == "" || !strings.Contains(err.Error(), test.err) {
				t.Errorf("%s %s: error %v, want %s", test.app, test.mode, err, test.err)
			}
			continue
		}
		if test.err != "" {
			t.Errorf("%s %s: no error, want %s", test.app, test.mode, test.err)
		}
		if err := app.Shutdown(context.Background()); err != nil {
			t.Errorf("%s: Shutdown: %v", test.app, err)
		}
		if got := l.take(); got != test.log {
			t.Errorf("%s %s: log %q, want %q", test.app, test.mode, got, test.log)
		}
	}
}

func TestFactory(t *testing.T) {
	cfg, _ := testConfig(t, "apps:factory")
	cfg.Factory = true
	_, srv := serve(t, cfg)
	if _, body := get(t, srv.URL+"/plain"); body != "Hello, World!" {
		t.Errorf("got %q", body)
	}
}

func TestConfigErrors(t *testing.T) {
	for want, change := range map[string]func(*Config){
		"asgi: Config.Lifespan is \"maybe\", not \"auto\", \"on\" or \"off\"": func(c *Config) { c.Lifespan = "maybe" },
		"asgi: Config.Options.MaxSteps must be 0":                             func(c *Config) { c.Options.MaxSteps = 5 },
		"asgi: negative Interpreters or MaxRequests":                          func(c *Config) { c.Interpreters = -1 },
	} {
		cfg, _ := testConfig(t, "apps:app")
		change(&cfg)
		if _, err := New(context.Background(), cfg); err == nil || err.Error() != want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
}
