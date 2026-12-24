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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// TestInterpreters sends many requests to several interpreters at once.
func TestInterpreters(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	cfg.Interpreters = 4
	_, srv := serve(t, cfg)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			client := &http.Client{Transport: new(http.Transport)}
			defer client.CloseIdleConnections()
			for j := range 50 {
				path, body, want := "/plain", io.Reader(nil), "Hello, World!"
				if j%2 == 1 {
					want = strings.Repeat(fmt.Sprintf("%d %d ", i, j), 100*j)
					path, body = "/echo", strings.NewReader(want)
				}
				resp, err := client.Post(srv.URL+path, "text/plain", body)
				if err != nil {
					t.Error(err)
					return
				}
				got, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || string(got) != want {
					t.Errorf("%s: %d bytes, want %d; %v", path, len(got), len(want), err)
				}
			}
		})
	}
	wg.Wait()
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

// TestReplacement stops the event loop of an interpreter: its requests get
// 500 and the next ones a new interpreter.
func TestReplacement(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	running := make(chan string)
	go func() {
		status, body := 0, ""
		if resp, err := http.Get(srv.URL + "/forever"); err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			status, body = resp.StatusCode, string(b)
		}
		running <- fmt.Sprint(status, " ", body)
	}()
	if got := waitEvents(t, srv.URL, 1); got != `["forever"]` {
		t.Fatalf("events %s", got)
	}
	if status, body := get(t, srv.URL+"/leave"); status != 500 || body != "Internal Server Error" {
		t.Errorf("/leave: got %d %q", status, body)
	}
	if got := <-running; got != "500 Internal Server Error" {
		t.Errorf("/forever: got %q", got)
	}
	// The old loop still runs while its tasks end: it takes no request.
	for range 5 {
		if status, body := get(t, srv.URL+"/plain"); status != 200 || body != "Hello, World!" {
			t.Errorf("after the replacement: got %d %q", status, body)
		}
	}
	if got := l.take(); !strings.HasPrefix(got, "asgi: interpreter 0 ended: Traceback") ||
		!strings.HasSuffix(got, "\nRuntimeError: Event loop stopped before Future completed.; a new one starts") {
		t.Errorf("log: %s", got)
	}
}

// endsWell looks that the interpreters of app end: with the time of ctx, code
// that nothing ends would end the wait.
func endsWell(t testing.TB, name string, app *App) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := app.Shutdown(ctx); err != nil {
		t.Errorf("%s: the interpreters do not end: %v", name, err)
	}
}

// TestShutdown ends an App while requests run, which get their answers.
func TestShutdown(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	host := hear(&cfg)
	cfg.Interpreters = 2
	app, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	results := make(chan string)
	for range 4 {
		go func() {
			_, body := get(t, srv.URL+"/held")
			results <- body
		}()
	}
	host.wait(t, "/held", 4)
	ended := make(chan error, 1)
	go func() { ended <- app.Shutdown(context.Background()) }()
	<-app.impl.Closed()
	refused := func(when string) {
		if status, body := get(t, srv.URL+"/plain"); status != 503 || body != "Service Unavailable" {
			t.Errorf("%s Shutdown: got %d %q", when, status, body)
		}
	}
	refused("during")
	select {
	case err := <-ended:
		t.Fatalf("Shutdown did not wait for the requests: %v", err)
	default:
	}
	host.released.Store(true)
	for range 4 {
		if got := <-results; got != "released" {
			t.Errorf("a request that ran got %q", got)
		}
	}
	if err := <-ended; err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	refused("after")
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

// TestShutdownTime ends requests that do not end by themselves: one that
// waits is cancelled, one that computes is interrupted.
func TestShutdownTime(t *testing.T) {
	for path, want := range map[string]string{
		"/forever": "Cancelled 1 running request(s) at the end of the shutdown's time",
		"/spin":    "KeyboardInterrupt",
	} {
		cfg, l := testConfig(t, "apps:app")
		host := hear(&cfg)
		app, err := New(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(app)
		result := make(chan int)
		go func() {
			status, _ := get(t, srv.URL+path)
			result <- status
		}()
		host.wait(t, path, 1)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		if err := app.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: Shutdown: %v", path, err)
		}
		cancel()
		endsWell(t, path, app)
		if status := <-result; status != 500 {
			t.Errorf("%s: status %d", path, status)
		}
		srv.Close()
		if got := l.take(); !strings.Contains(got, want) {
			t.Errorf("%s: log %s", path, got)
		}
	}
}

// TestNewContext ends a start that takes long by its context.
func TestNewContext(t *testing.T) {
	cfg, _ := testConfig(t, "apps:slow_startup")
	host := hear(&cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := New(ctx, cfg)
		ended <- err
	}()
	host.wait(t, "startup", 1)
	cancel()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	case <-time.After(time.Minute):
		t.Error("the start goes on")
	}
}

// TestSandbox runs an application in a sandbox: it cannot reach files, hosts
// and the descriptors of the program, and serves all the same.
func TestSandbox(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f, err := ln.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	cfg, l := testConfig(t, "apps:app")
	cfg.Options.Sandbox = &orochi.Sandbox{Read: cfg.Options.Path}
	_, srv := serve(t, cfg)
	if _, body := get(t, srv.URL+"/plain"); body != "Hello, World!" {
		t.Errorf("got %q", body)
	}
	_, body := get(t, fmt.Sprintf("%s/reach?%s,%s,%d", srv.URL, secret, ln.Addr(), f.Fd()))
	want := "open: PermissionError\nconnect: PermissionError\nadd_reader: OSError\npair: ok"
	if body != want {
		t.Errorf("got\n%s\nwant\n%s", body, want)
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}
