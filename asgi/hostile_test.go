package asgi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests of this file run applications and clients that do what they
// should not.

// dialSend sends text on a new connection.
func dialSend(t testing.TB, srv *httptest.Server, text string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(time.Minute))
	io.WriteString(conn, text)
	return conn
}

// steady returns the number of goroutines once it does not change.
func steady() int {
	n, same := runtime.NumGoroutine(), 0
	for range 300 {
		time.Sleep(10 * time.Millisecond)
		if got := runtime.NumGoroutine(); got != n {
			n, same = got, 0
		} else if same++; same == 10 {
			break
		}
	}
	return n
}

// settle waits until there are at most n goroutines and returns how many
// there are.
func settle(n int) int {
	for end := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if got := runtime.NumGoroutine(); got <= n || time.Now().After(end) {
			return got
		}
	}
}

// TestCutClients has clients that leave in the body of their request, before
// the response and in the middle of it. Nothing is left of them.
func TestCutClients(t *testing.T) {
	cfg, l := testConfig(t, "hostile:app")
	_, srv := serve(t, cfg)
	get(t, srv.URL+"/ok")
	http.DefaultClient.CloseIdleConnections()
	before := steady()
	for _, c := range []struct{ text, event string }{
		{"POST /gone HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\nabc", "gone"},
		{"POST /gone HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n", "gone"},
		{"POST /gone HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\nExpect: 100-continue\r\n\r\n", "gone"},
		{"GET /gone HTTP/1.1\r\nHost: x\r\n\r\n", "gone"},
		{"GET /endless HTTP/1.1\r\nHost: x\r\n\r\n", "endless"},
		{"POST /endless HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\nabc", "endless"},
	} {
		const n = 50
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				conn := dialSend(t, srv, c.text)
				defer conn.Close()
				if c.event == "endless" {
					io.CopyN(io.Discard, conn, int64(1+i*7000))
				} else {
					time.Sleep(time.Duration(i) * time.Millisecond)
				}
			})
		}
		wg.Wait()
		if got := waitEvents(t, srv.URL, n); strings.Count(got, c.event) != n {
			t.Errorf("%.40q: events %s", c.text, got)
		}
	}
	http.DefaultClient.CloseIdleConnections()
	if after := settle(before); after > before {
		buf := make([]byte, 1<<20)
		t.Errorf("%d goroutines, %d before\n%s", after, before, buf[:runtime.Stack(buf, true)])
	}
	l.take()
}

// TestHostile looks at applications that end or go on in an odd way: the
// response, the events and what the log has.
func TestHostile(t *testing.T) {
	cfg, l := testConfig(t, "hostile:app")
	_, srv := serve(t, cfg)
	for _, c := range []struct {
		path, status, body, log string
		events                  string
	}{
		{"/after_end", "200", "end", "", "after_end"},
		{"/kept", "200", "kept", "", "kept"},
		{"/raises?exit", "500", "Internal Server Error", "SystemExit: 3", ""},
		{"/raises?odd", "500", "Internal Server Error", "hostile.Odd: odd", ""},
		{"/raises?interrupt", "500", "Internal Server Error", "KeyboardInterrupt", ""},
		{"/raises?generator", "500", "Internal Server Error", "GeneratorExit", ""},
		{"/raises?cancelled", "500", "Internal Server Error", "CancelledError", ""},
		{"/raises?memory", "500", "Internal Server Error", "MemoryError", ""},
		{"/raises?huge", "500", "Internal Server Error", "MemoryError", ""},
		{"/raises?deep", "500", "Internal Server Error", "RecursionError", ""},
		{"/raises?stop", "500", "Internal Server Error", "RuntimeError: coroutine raised StopIteration", ""},
		{"/raises?group", "500", "Internal Server Error", "hostile.Odd: 1", ""},
		{"/raises?str", "500", "Internal Server Error", "<exception str() failed>", ""},
		{"/thread_left", "200", "threads", "", ""},
		{"/reentered", "200", "http.request RuntimeError ValueError RuntimeError RuntimeError returned TypeError", "", ""},
	} {
		status, body := get(t, srv.URL+c.path)
		if fmt.Sprint(status) != c.status || body != c.body {
			t.Errorf("%s: got %d %q", c.path, status, body)
		}
		if c.events != "" {
			if got := waitEvents(t, srv.URL, 1); !strings.Contains(got, c.events) {
				t.Errorf("%s: events %s", c.path, got)
			}
		}
		if got := l.take(); !strings.Contains(got, c.log) || c.log == "" && got != "" {
			t.Errorf("%s: log %s", c.path, got)
		}
		if status, body := get(t, srv.URL+"/ok"); status != 200 || body != "ok" {
			t.Errorf("%s: the next request got %d %q", c.path, status, body)
		}
	}
}

// TestBusyLoop has a loop that never sleeps: the client of a stream gets the
// TestDyingInterpreter leaves the loop while requests run and wait.
func TestDyingInterpreter(t *testing.T) {
	for _, kind := range []string{"exit", "interrupt"} {
		cfg, l := testConfig(t, "hostile:app")
		cfg.MaxRequests = 2
		_, srv := serve(t, cfg)
		var wg sync.WaitGroup
		results := make(chan string, 40)
		ask := func(path string) {
			wg.Go(func() {
				status, body := get(t, srv.URL+path)
				results <- fmt.Sprint(path, " ", status, " ", body)
			})
		}
		ask("/never")
		waitEvents(t, srv.URL, 1) // it runs
		ask("/loop_exit?" + kind)
		for range 20 {
			ask("/ok") // those that wait get the next interpreter
		}
		wg.Wait()
		close(results)
		count := map[string]int{}
		for r := range results {
			count[r]++
		}
		if len(count) != 3 || count["/ok 200 ok"] != 20 || count["/never 500 Internal Server Error"] != 1 {
			t.Errorf("%s: got %v", kind, count)
		}
		// The loop answers the last requests before its interpreter has ended.
		got := ""
		waitFor(t, "end of the interpreter in the log", func() bool {
			got += l.take()
			return strings.Contains(got, "a new one starts")
		})
		if strings.Count(got, "a new one starts") != 1 {
			t.Errorf("%s: log %s", kind, got)
		}
	}
}

// TestTwoApps runs two applications in one process, of which one ends.
func TestTwoApps(t *testing.T) {
	cfg1, _ := testConfig(t, "hostile:app")
	cfg2, _ := testConfig(t, "apps:app")
	app1, srv1 := serve(t, cfg1)
	_, srv2 := serve(t, cfg2)
	for range 3 {
		if _, body := get(t, srv1.URL+"/ok"); body != "ok" {
			t.Errorf("got %q", body)
		}
		if _, body := get(t, srv2.URL+"/plain"); body != "Hello, World!" {
			t.Errorf("got %q", body)
		}
	}
	if err := app1.Shutdown(context.Background()); err != nil {
		t.Error(err)
	}
	if _, body := get(t, srv2.URL+"/plain"); body != "Hello, World!" {
		t.Errorf("after the other's end: got %q", body)
	}
}

// TestWrappedWriter serves behind a handler whose ResponseWriter has nothing
// TestHTTP2 serves many streams of one connection, of which some are cut.
func TestHTTP2(t *testing.T) {
	cfg, l := testConfig(t, "hostile:app")
	app, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown(context.Background())
	srv := httptest.NewUnstartedServer(app)
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	client := srv.Client()
	do := func(method, path string, body io.Reader, cut bool) (string, error) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, body)
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.ProtoMajor != 2 {
			t.Errorf("%s: %s", path, resp.Proto)
		}
		if cut {
			io.CopyN(io.Discard, resp.Body, 100000)
			return "", nil
		}
		b, err := io.ReadAll(resp.Body)
		return fmt.Sprint(resp.StatusCode, " ", string(b)), err
	}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			switch i % 4 {
			case 0:
				if got, err := do("GET", "/ok", nil, false); err != nil || got != "200 ok" {
					t.Errorf("/ok: %q %v", got, err)
				}
			case 1:
				do("GET", "/endless", nil, true)
			case 2:
				if got, err := do("POST", "/unread", strings.NewReader(strings.Repeat("x", 200000)), false); err != nil || got != "200 unread" {
					t.Errorf("/unread: %q %v", got, err)
				}
			case 3:
				if got, err := do("GET", "/raises?odd", nil, false); err != nil || got != "500 Internal Server Error" {
					t.Errorf("/raises: %q %v", got, err)
				}
			}
		})
	}
	wg.Wait()
	waitFor(t, "end of a stream that was cut", func() bool {
		got, _ := do("GET", "/take_events", nil, false)
		return strings.Contains(got, "endless")
	})
	if got := l.take(); strings.Count(got, "Exception in ASGI application") != 10 {
		t.Errorf("log: %s", got)
	}
}

// TestShutdownHostile ends an App, twice at once, while clients send half a
// body to applications that do not end by themselves.
func TestShutdownHostile(t *testing.T) {
	// The first interpreter starts a goroutine that stays with the process.
	cfg, _ := testConfig(t, "hostile:app")
	first, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/ok", "/never", "/gone", "/endless", "/after_end", "/blocks?3600", "/busy?3600", "/thread_stays?0.3"} {
		for _, wait := range []time.Duration{0, 200 * time.Millisecond} {
			before := steady()
			cfg, _ := testConfig(t, "hostile:app")
			host := hear(&cfg)
			app, err := New(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(app)
			var conns []net.Conn
			for range 3 {
				conns = append(conns, dialSend(t, srv, "POST "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nabc"))
			}
			if path == "/blocks?3600" {
				host.wait(t, "/blocks", 1) // the others do not get to run
			} else {
				name, _, _ := strings.Cut(path, "?")
				host.wait(t, name, 3)
			}
			var wg sync.WaitGroup
			for range 2 {
				wg.Go(func() {
					ctx, cancel := context.WithTimeout(context.Background(), wait)
					defer cancel()
					if err := app.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
						t.Errorf("%s: Shutdown: %v", path, err)
					}
				})
			}
			wg.Wait()
			endsWell(t, path, app)
			for _, c := range conns {
				c.Close()
			}
			srv.Close()
			if after := settle(before); after > before {
				t.Errorf("%s: %d goroutines, %d before", path, after, before)
			}
		}
	}
}

// TestFailingReplacement has an application that cannot be imported again:
// requests wait for an interpreter until one starts, or until Shutdown.
func TestFailingReplacement(t *testing.T) {
	for _, repaired := range []bool{true, false} {
		dir := t.TempDir()
		flag := filepath.Join(dir, "broken")
		os.WriteFile(filepath.Join(dir, "breaks.py"), []byte("import os\nfrom hostile import app\n"+
			"if os.path.exists("+fmt.Sprintf("%q", flag)+"):\n    raise ImportError('broken')\n"), 0o600)
		cfg, l := testConfig(t, "breaks:app")
		cfg.Options.Path = append(cfg.Options.Path, dir)
		app, err := New(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(app)
		if err := os.WriteFile(flag, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if status, _ := get(t, srv.URL+"/loop_exit?exit"); status != 500 {
			t.Errorf("/loop_exit: status %d", status)
		}
		var wg sync.WaitGroup
		results := make([]string, 5)
		for i := range results {
			wg.Go(func() {
				status, body := get(t, srv.URL+"/ok")
				results[i] = fmt.Sprint(status, " ", body)
			})
		}
		// A client that does not wait so long.
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/ok", nil)
		if _, err := http.DefaultClient.Do(req); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a request without an interpreter: %v", err)
		}
		cancel()
		var log string
		waitFor(t, "failed start in the log", func() bool {
			log += l.take()
			return strings.Contains(log, "ImportError: broken; a new one starts")
		})
		want := "200 ok"
		if repaired {
			os.Remove(flag)
		} else {
			want = "503 Service Unavailable"
			if err := app.Shutdown(context.Background()); err != nil {
				t.Error(err)
			}
		}
		wg.Wait()
		for _, got := range results {
			if got != want {
				t.Errorf("repaired %v: got %q, want %q", repaired, got, want)
			}
		}
		srv.Close()
		app.Shutdown(context.Background())
	}
}
