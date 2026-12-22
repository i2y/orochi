package asgi

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestManyClients has 500 connections open at once: ones that say nothing,
// ones that stop in the head or in the body of their request, ones that
// closed their half after it, and websockets. The application answers others
// meanwhile, and in the end nothing is left of them.
func TestManyClients(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	sockets, _ := testConfig(t, "sockets:app")
	_, wsSrv := serve(t, sockets)
	get(t, srv.URL+"/plain")
	http.DefaultClient.CloseIdleConnections()
	before := steady()

	const n = 100
	var conns []net.Conn
	open := func(text string) {
		for range n {
			conns = append(conns, dialSend(t, srv, text))
		}
	}
	open("")
	open("GET /plain HTTP/1.1\r\nHost: x\r\nX-A: ")
	open("POST /echo HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nabc")
	open("GET /plain HTTP/1.1\r\nHost: x\r\n\r\n")
	for _, c := range conns[3*n:] {
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		c.(*net.TCPConn).CloseWrite()
	}
	for range n {
		c := dialWS(t, wsSrv, "/echo")
		c.send(frame(0x81, "a"))
		c.expect("81 a")
		conns = append(conns, c.conn)
	}
	start := time.Now()
	for i := range 100 {
		if status, body := get(t, srv.URL+"/plain"); status != 200 || body != "Hello, World!" {
			t.Fatalf("request %d: got %d %q", i, status, body)
		}
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("100 requests took %v", d)
	}
	for _, c := range conns {
		c.Close()
	}
	http.DefaultClient.CloseIdleConnections()
	if after := settle(before + 5); after > before+5 {
		t.Errorf("%d goroutines, %d before", after, before)
	}
	if events := wsEvents(t, wsSrv, n); strings.Count(events, disconnected(1006, "")) != n {
		t.Errorf("got %.1000s, want %d times code 1006", events, n)
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %.1000s", log)
	}
}

// TestUnread has bodies that the application does not read: net/http takes the
// rest of a small one, and closes the connection of a large one, which the
// response says.
func TestUnread(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	for size, closes := range map[int]bool{10: false, 100_000: false, 250_000: false, 300_000: true, 5_000_000: true} {
		c := dialSend(t, srv, fmt.Sprintf("POST /plain HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", size))
		written := make(chan error, 1)
		go func() {
			_, err := io.WriteString(c, strings.Repeat("a", size))
			written <- err
		}()
		r := bufio.NewReader(c)
		resp, err := http.ReadResponse(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "Hello, World!" || resp.Close != closes {
			t.Errorf("%d bytes: got %q, %v, Connection: %q", size, body, err, resp.Header["Connection"])
		}
		if !closes {
			if err := <-written; err != nil {
				t.Errorf("%d bytes: %v", size, err)
			}
			io.WriteString(c, "GET /plain HTTP/1.1\r\nHost: x\r\n\r\n")
			if resp, err = http.ReadResponse(r, nil); err != nil || resp.StatusCode != 200 {
				t.Errorf("%d bytes: the next request on the connection: %v", size, err)
			}
		}
		c.Close()
	}
}

// TestSlowClient sends a request, and its body, byte by byte.
func TestSlowClient(t *testing.T) {
	cfg, _ := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	c := dialSend(t, srv, "")
	defer c.Close()
	for _, b := range []byte("POST /echo HTTP/1.1\r\nHost: x\r\nContent-Length: 20\r\n\r\n0123456789abcdefghij") {
		if _, err := c.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "0123456789abcdefghij" {
		t.Errorf("got %q, %v", body, err)
	}
}
