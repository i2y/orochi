package wsgi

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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi"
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

// testHost is the module testhost of an application, which tells the test which
// requests have begun.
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

// wait waits until a request of path has begun.
func (h *testHost) wait(t testing.TB, path string) {
	t.Helper()
	if !comesTrue(func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.said[path] > 0 }) {
		t.Fatalf("no request of %s has begun", path)
	}
}

// waitLine waits for the log, which can come after the response, and returns
// its last line. It empties the log.
func (l *logs) waitLine() string {
	var s string
	comesTrue(func() bool { s = l.take(); return s != "" })
	return s[strings.LastIndexByte(s, '\n')+1:]
}

// cacheDir keeps the compiled standard library for all interpreters of the
// tests.
var cacheDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "wsgi")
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

// serve starts an App behind a server of net/http.
func serve(t testing.TB, cfg Config) (*App, *httptest.Server) {
	t.Helper()
	app, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		app.Shutdown(ctx)
	})
	return app, srv
}

func get(t testing.TB, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Errorf("%s: %v (after %q)", url, err, body)
	}
	return resp.StatusCode, string(body)
}

func postBody(t testing.TB, url string, body io.Reader) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "text/plain", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s: %v (after %q)", url, err, got)
	}
	return resp.StatusCode, string(got)
}

// postUnread is postBody for an application that does not read all of body:
// the server can answer and close the connection while the client still
// writes, which http.Client can report as the error of its write instead of
// the response. This client takes the response, which must be whole, and
// checks that the server closes the connection exactly when it says so.
func postUnread(t testing.TB, srv *httptest.Server, path, body string) string {
	t.Helper()
	conn := dial(t, srv, fmt.Sprintf("POST %s HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", path, len(body)))
	defer conn.Close()
	written := make(chan error, 1)
	go func() {
		_, err := io.WriteString(conn, body)
		written <- err
	}()
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%s: %s, %v (after %q)", path, resp.Status, err, got)
	}
	if resp.Close {
		return string(got)
	}
	if err := <-written; err != nil {
		t.Errorf("%s: %d bytes: the connection closes, but the response does not say so: %v", path, len(body), err)
		return string(got)
	}
	io.WriteString(conn, "GET /some HTTP/1.1\r\nHost: x\r\n\r\n")
	if resp, err = http.ReadResponse(r, nil); err != nil || resp.StatusCode != 200 {
		t.Errorf("%s: %d bytes: the next request on the connection: %v", path, len(body), err)
	}
	return string(got)
}

// waitEvents returns the events of the application once there is one.
func waitEvents(t testing.TB, url string) string {
	t.Helper()
	var events string
	comesTrue(func() bool { _, events = get(t, url+"/take_events"); return events != "[]" })
	return events
}

// dial opens a connection to srv and sends text.
func dial(t testing.TB, srv *httptest.Server, text string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(time.Minute))
	if _, err := io.WriteString(conn, text); err != nil {
		t.Fatal(err)
	}
	return conn
}

// TestEnviron looks at what wsgiref does not have, or has in another way.
func TestEnviron(t *testing.T) {
	cfg, _ := testConfig(t, "more:environ")
	cfg.ScriptName = "/shop"
	app, _ := serve(t, cfg)
	srv := httptest.NewServer(http.StripPrefix("/shop", app))
	defer srv.Close()
	conn := dial(t, srv, "POST /shop/a%2Fb?q HTTP/1.1\r\nHost: example.com:81\r\nTransfer-Encoding: chunked\r\n"+
		"Connection: close\r\n\r\n3\r\nabc\r\n0\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	var env map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	_, clientPort, _ := net.SplitHostPort(conn.LocalAddr().String())
	for key, want := range map[string]any{
		"SCRIPT_NAME": "/shop", "PATH_INFO": "/a/b", "QUERY_STRING": "q", "REQUEST_URI": "/shop/a%2Fb?q",
		"SERVER_NAME": host, "SERVER_PORT": port, "REMOTE_ADDR": "127.0.0.1", "REMOTE_PORT": clientPort,
		"HTTP_HOST": "example.com:81", "HTTP_TRANSFER_ENCODING": "chunked", "HTTP_CONNECTION": "close",
		"CONTENT_LENGTH": nil, "CONTENT_TYPE": nil, "SERVER_SOFTWARE": "orochi", "wsgi.input_terminated": true,
		"wsgi.multithread": false, "wsgi.multiprocess": false, "wsgi.run_once": false, "wsgi.url_scheme": "http",
		"wsgi.version": []any{1.0, 0.0}, "wsgi.input": "abc", "type": "dict",
	} {
		if got := env[key]; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", key, got, want)
		}
	}
}

// TestInput reads wsgi.input in all ways, beside an io.BytesIO, which does
// the same, with and without a Content-Length.
func TestInput(t *testing.T) {
	cfg, _ := testConfig(t, "more:reads")
	_, srv := serve(t, cfg)
	long := strings.Repeat("0123456789", 30000)
	for _, body := range []string{"", "a", "one\ntwo\n\nthree", "\n", "ab\ncdefg\nhi\r\njk\nlmn\nop\n", long, "x\n" + long + "\n" + long + "\ny"} {
		_, n := postBody(t, srv.URL+"/keep", strings.NewReader(body))
		ways, err := strconv.Atoi(n)
		if err != nil || ways == 0 {
			t.Fatalf("the application has %q ways", n)
		}
		for way := range ways {
			for _, known := range []bool{true, false} {
				reader := io.Reader(strings.NewReader(body))
				if !known {
					reader = struct{ io.Reader }{reader}
				}
				if _, got := postBody(t, fmt.Sprintf("%s/?%d", srv.URL, way), reader); got != "same" {
					t.Errorf("%.20q (%d bytes, length known: %v), way %d:\n%s", body, len(body), known, way, got)
				}
			}
		}
		// The application reads some of it only.
		if got := postUnread(t, srv, "/some", body); got != body[:min(3, len(body))] {
			t.Errorf("%.20q: read(3) gave %q", body, got)
		}
	}
}

// TestUnread has bodies that the application does not read: net/http takes the
// rest of a small one, and closes the connection of a large one.
func TestUnread(t *testing.T) {
	cfg, _ := testConfig(t, "more:reads")
	_, srv := serve(t, cfg)
	for _, size := range []int{10, 100_000, 250_000, 300_000, 5_000_000} {
		if got := postUnread(t, srv, "/some", strings.Repeat("a", size)); got != "aaa" {
			t.Errorf("%d bytes: got %q", size, got)
		}
	}
}

// TestValidator runs the checks of wsgiref.validate on both sides.
func TestValidator(t *testing.T) {
	cfg, l := testConfig(t, "apps:valid")
	_, srv := serve(t, cfg)
	_, body := postBody(t, srv.URL+"/a?b=c", strings.NewReader("abcdef\nghijk\nl\nm"))
	if want := `[b'abc', b'def\n', b'gh', [b'ijk\n', b'l\n', b'm'], []]`; body != want {
		t.Errorf("got  %s\nwant %s\nlog: %s", body, want, l.take())
	}
}

// TestBad looks at the exceptions for what an application does wrong.
func TestBad(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	const noList = "TypeError: Headers must be a list of name/value tuples"
	for query, want := range map[string]string{
		"status_int":       "AssertionError: Status must be of type str (got 200)",
		"status_short":     "AssertionError: Status must be at least 4 characters",
		"status_text":      "AssertionError: Status message must begin w/3-digit code",
		"status_space":     "AssertionError: Status message must have a space after code",
		"status_line":      "ValueError: Control characters are not allowed in status",
		"status_small":     "AssertionError: the status of a response must be from 200 to 999, not 100",
		"headers_tuple":    noList,
		"headers_none":     noList,
		"header_one":       noList,
		"header_bytes":     "AssertionError: Header name must be of type str (got b'a')",
		"header_value_int": "AssertionError: Header value must be of type str (got 5)",
		"header_name":      `ValueError: invalid header "a b: c"`,
		"header_lines":     `ValueError: invalid header "a: b\r\nc: d"`,
		"header_wide":      `UnicodeEncodeError: 'latin-1' codec can't encode character '\u3042' in position 0: ordinal not in range(256)`,
		"length":           "ValueError: invalid Content-Length header",
		"no_arguments":     "TypeError: start_response() takes the status, the headers and exc_info=None",
	} {
		if _, got := get(t, srv.URL+"/bad?"+query); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", query, got, want)
		}
	}
	const noBytes = "AssertionError: write() argument must be a bytes instance"
	if _, got := get(t, srv.URL+"/bad_write"); got != noBytes+"\n"+noBytes+"\n"+noBytes {
		t.Errorf("write: got %s", got)
	}
	const noInfo = "TypeError: exc_info must be the tuple of sys.exc_info()"
	if _, got := get(t, srv.URL+"/exc_info_bad"); got != "x"+noInfo+"\nTypeError: exc_info must be a tuple\n"+noInfo+"\n"+noInfo {
		t.Errorf("exc_info: got %s", got)
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
	for path, want := range map[string]string{
		"/raises":       "ValueError: before the start",
		"/raises_first": "ValueError: before the first block",
		"/exits":        "SystemExit: bye",
		"/nothing":      "AssertionError: the application did not call start_response()",
		"/none":         "TypeError: 'NoneType' object is not iterable",
		"/bad_twice":    "AssertionError: Headers already set!",
		"/bad_block":    "TypeError: a WSGI application must yield bytes, not str",
	} {
		status, _ := get(t, srv.URL+path)
		if log := l.waitLine(); status != 500 || log != want {
			t.Errorf("%s: got %d and the log %q, want %q", path, status, log, want)
		}
	}
}

// TestCutOff looks that a response that does not come to its end does not
// look complete.
func TestCutOff(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for path, want := range map[string]string{
		"/raises_late":   "ValueError: after the first block",
		"/exc_info_late": "ValueError: too late",
		"/short":         "RuntimeError: the body of the response is shorter than its Content-Length",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "12345" || err == nil {
			t.Errorf("%s: got %q, %v", path, body, err)
		}
		if log := l.waitLine(); log != want {
			t.Errorf("%s: got the log %q, want %q", path, log, want)
		}
	}
	// What is too long ends where it said that it ends.
	if _, body := get(t, srv.URL+"/long"); body != "123" {
		t.Errorf("/long: got %q", body)
	}
	if log := l.waitLine(); log != "The body of a WSGI application's response is longer than its Content-Length" {
		t.Errorf("/long: got the log %q", log)
	}
}

// TestClose looks that close() is called once, whatever happens.
func TestClose(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for path, want := range map[string]string{
		"/closing": "", "/closing_raises": "ValueError: in close", "/raises_first": "ValueError: before the first block",
	} {
		get(t, srv.URL+path)
		if events := waitEvents(t, srv.URL); events != `["closed"]` {
			t.Errorf("%s: got %s", path, events)
		}
		if want == "" {
			if log := l.take(); log != "" {
				t.Errorf("%s: got the log %q", path, log)
			}
		} else if log := l.waitLine(); log != want {
			t.Errorf("%s: got the log %q, want %q", path, log, want)
		}
	}
}

// TestStream looks that a client sees each block when the application yields
// it.
func TestStream(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	cfg.Threads = 2
	_, srv := serve(t, cfg)
	resp, err := http.Get(srv.URL + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 100)
	if n, err := resp.Body.Read(buf); string(buf[:n]) != "first" {
		t.Fatalf("got %q, %v", buf[:n], err)
	}
	get(t, srv.URL+"/open_gate")
	if rest, err := io.ReadAll(resp.Body); string(rest) != "last" || err != nil {
		t.Errorf("got %q, %v", rest, err)
	}
}

// TestLate uses what a request gave to the application after its end.
func TestLate(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	get(t, srv.URL+"/keep")
	_, got := get(t, srv.URL+"/use_kept")
	const closed = "ValueError: I/O operation on closed file.\n"
	if want := closed + closed + closed + "RuntimeError: write() after the end of the request"; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// TestLeaves has clients that leave during their body and during the
// response.
func TestLeaves(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)

	conn := dial(t, srv, "POST /read_fails HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc")
	time.Sleep(20 * time.Millisecond)
	conn.Close()
	if events := waitEvents(t, srv.URL); events != `["ConnectionResetError"]` {
		t.Errorf("read_fails: got %s", events)
	}
	conn = dial(t, srv, "POST /read_caught HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc")
	conn.(*net.TCPConn).CloseWrite()
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 499 || string(body) != "ConnectionResetError" {
		t.Errorf("read_caught: got %s %q", resp.Status, body)
	}

	for path, want := range map[string]string{"/big?10000": `"end"]`, "/big_write?10000": `"BrokenPipeError"]`} {
		conn = dial(t, srv, "GET "+path+" HTTP/1.1\r\nHost: x\r\n\r\n")
		io.ReadFull(conn, make([]byte, 100000))
		conn.Close()
		if events := waitEvents(t, srv.URL); !strings.HasSuffix(events, want) || strings.Contains(events, "9999") {
			t.Errorf("%s: got the events ...%s", path, events[max(0, len(events)-200):])
		}
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

// TestTooLarge lets http.MaxBytesHandler limit the body.
func TestTooLarge(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	srv := httptest.NewServer(http.MaxBytesHandler(app, 5))
	defer srv.Close()
	if status, _ := postBody(t, srv.URL+"/read_all", strings.NewReader("123456")); status != 413 {
		t.Errorf("got %d", status)
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

// TestBothWays reads the body after the response has begun.
func TestBothWays(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	conn := dial(t, srv, "POST /read_late HTTP/1.1\r\nHost: x\r\nContent-Length: 6\r\n\r\nabc")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != "begun " {
		t.Fatalf("got %q, %v", buf, err)
	}
	io.WriteString(conn, "def")
	if rest, err := io.ReadAll(resp.Body); err != nil || string(rest) != "abcdef" {
		t.Errorf("got %q, %v", rest, err)
	}
}

// TestThreads runs requests at once in one interpreter, and no more than its
// threads.
func TestThreads(t *testing.T) {
	for _, threads := range []int{0, 3} {
		cfg, _ := testConfig(t, "apps:app")
		cfg.Threads = threads
		_, srv := serve(t, cfg)
		want := strconv.Itoa(max(threads, 1))
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(func() { get(t, srv.URL+"/in_threads?"+want) })
		}
		wg.Wait()
		if _, most := get(t, srv.URL+"/in_threads?"+want); most != want {
			t.Errorf("%d threads: %s requests at once", threads, most)
		}
		_, name := get(t, srv.URL+"/thread")
		if threads == 0 && name != "True MainThread" || threads > 0 && !strings.HasPrefix(name, "False wsgi_") {
			t.Errorf("%d threads: the request is in %s", threads, name)
		}
	}
}

// TestInterpreters looks that a slow request does not hold up others in
// another interpreter.
func TestInterpreters(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	cfg.Interpreters = 2
	host := hear(&cfg)
	_, srv := serve(t, cfg)
	done := make(chan struct{})
	go func() {
		defer close(done)
		get(t, srv.URL+"/held")
	}()
	host.wait(t, "/held")
	late := time.AfterFunc(time.Minute, func() {
		t.Error("20 requests waited for a slow one")
		host.released.Store(true)
	})
	for range 20 {
		if _, body := get(t, srv.URL+"/plain"); body != "Hello, World!" {
			t.Errorf("got %q", body)
		}
	}
	late.Stop()
	host.released.Store(true)
	<-done
}

// TestReplacement ends an interpreter with a KeyboardInterrupt of the
// application: a new one answers the next request. With several threads, the
// interpreter goes on.
func TestReplacement(t *testing.T) {
	for _, threads := range []int{1, 2} {
		cfg, l := testConfig(t, "apps:app")
		cfg.Threads = threads
		_, srv := serve(t, cfg)
		for range 3 {
			if status, _ := get(t, srv.URL+"/ends"); status != 500 {
				t.Errorf("got %d", status)
			}
		}
		if status, body := get(t, srv.URL+"/plain"); status != 200 {
			t.Errorf("then got %d %q", status, body)
		}
		if log := l.take(); strings.Contains(log, "a new one starts") != (threads == 1) {
			t.Errorf("%d threads: got the log %s", threads, log)
		}
	}
}

// TestShutdown ends an App while requests run: in Python code, in a sleep,
// and in waits for the client.
func TestShutdown(t *testing.T) {
	for _, threads := range []int{1, 3} {
		for _, path := range []string{"/spin", "/sleep?3600", "/big?1000000", "/read_all"} {
			cfg, _ := testConfig(t, "apps:app")
			cfg.Threads = threads
			host := hear(&cfg)
			app, srv := serve(t, cfg)
			dial(t, srv, "POST "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 5\r\n\r\nab")
			name, _, _ := strings.Cut(path, "?")
			host.wait(t, name)
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			err := app.Shutdown(ctx)
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%d threads, %s: got %v", threads, path, err)
			}
			// The request has ended: else this one would wait for it.
			ctx, cancel = context.WithTimeout(context.Background(), time.Minute)
			if err := app.Shutdown(ctx); err != nil {
				t.Errorf("%d threads, %s: the interpreter does not end: %v", threads, path, err)
			}
			cancel()
			if status, _ := get(t, srv.URL+"/plain"); status != 503 {
				t.Errorf("%s: then got %d", path, status)
			}
		}
	}

	// A request that ends in time has its response.
	cfg, _ := testConfig(t, "apps:app")
	host := hear(&cfg)
	app, srv := serve(t, cfg)
	done, ended := make(chan string), make(chan error, 1)
	go func() {
		_, body := get(t, srv.URL+"/held")
		done <- body
	}()
	host.wait(t, "/held")
	go func() { ended <- app.Shutdown(context.Background()) }()
	<-app.impl.Closed()
	if status, _ := get(t, srv.URL+"/plain"); status != 503 {
		t.Errorf("during the shutdown: got %d", status)
	}
	select {
	case err := <-ended:
		t.Fatalf("Shutdown did not wait for the request: %v", err)
	default:
	}
	host.released.Store(true)
	if body := <-done; body != "released" {
		t.Errorf("got %q", body)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

// TestErrors writes to wsgi.errors.
func TestErrors(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	var out strings.Builder
	cfg.Options.Stderr = &out
	app, srv := serve(t, cfg)
	get(t, srv.URL+"/errors")
	app.Shutdown(context.Background())
	if out.String() != "to wsgi.errors\n" {
		t.Errorf("got %q", out.String())
	}
}

func TestConfigErrors(t *testing.T) {
	for name, want := range map[string]string{
		"apps":              `ValueError: the application must be "<module>:<attribute>", not 'apps'`,
		"apps:missing":      "AttributeError: module 'apps' has no attribute 'missing'",
		"apps:not_callable": "TypeError: the application 'apps:not_callable' is not callable",
		"no_module:app":     "ModuleNotFoundError: No module named 'no_module'",
	} {
		cfg, _ := testConfig(t, name)
		app, err := New(context.Background(), cfg)
		if err == nil {
			app.Shutdown(context.Background())
		}
		if err == nil || !strings.Contains(err.Error(), "\n"+want) {
			t.Errorf("%s: got %v, want %s", name, err, want)
		}
	}
	cfg, _ := testConfig(t, "apps:factory")
	cfg.Factory = true
	_, srv := serve(t, cfg)
	if _, body := get(t, srv.URL+"/plain"); body != "Hello, World!" {
		t.Errorf("factory: got %q", body)
	}
	cfg.Threads = -1
	if _, err := New(context.Background(), cfg); err == nil {
		t.Error("no error for Threads = -1")
	}
	cfg.Threads, cfg.Options.MaxSteps = 0, 1
	if _, err := New(context.Background(), cfg); err == nil {
		t.Error("no error for MaxSteps")
	}
}
