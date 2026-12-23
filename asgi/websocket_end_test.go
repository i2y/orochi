package asgi

import (
	"context"
	"io"
	"math/rand/v2"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

// socketGoroutines returns the stacks of the goroutines of websockets, after
// at most limit.
func socketGoroutines(limit time.Duration) string {
	stacks := make([]byte, 4<<20)
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		var left strings.Builder
		for _, s := range strings.Split(string(stacks[:runtime.Stack(stacks, true)]), "\n\n") {
			if strings.Contains(s, "asgi.(*wsSession)") {
				left.WriteString(s + "\n\n")
			}
		}
		if left.Len() == 0 || time.Since(start) > limit {
			return left.String()
		}
	}
}

// TestWebSocketShutdownClosed ends an App with a websocket whose application
// has returned, and whose client reads nothing.
func TestWebSocketShutdownClosed(t *testing.T) {
	cfg, _ := testConfig(t, "sockets:app")
	app, srv := serve(t, cfg)
	dialWS(t, srv, "/stuffs")
	if events := wsEvents(t, srv, 1); events != `["stuffed"]` {
		t.Fatalf("got %s", events)
	}
	start := time.Now()
	if err := app.Shutdown(context.Background()); err != nil {
		t.Error(err)
	}
	if d := time.Since(start); d > 2900*time.Millisecond {
		t.Errorf("the shutdown took %v", d)
	}
	if left := socketGoroutines(0); left != "" {
		t.Errorf("left after the shutdown:\n%s", left)
	}
}

// TestWebSocketShutdownSlow ends an App while the server waits for clients
// that do not read: those that read soon get the Close frame.
func TestWebSocketShutdownSlow(t *testing.T) {
	cfg, _ := testConfig(t, "sockets:app")
	app, srv := serve(t, cfg)
	var clients []*wsClient
	for range 12 {
		clients = append(clients, dialWS(t, srv, "/floods"))
	}
	time.Sleep(300 * time.Millisecond)
	ended := make(chan error, 1)
	go func() { ended <- app.Shutdown(context.Background()) }()
	time.Sleep(400 * time.Millisecond)
	last := make(chan string, len(clients))
	for _, c := range clients {
		go func() {
			before := ""
			for {
				got := c.next()
				if got == "end" || got == "nothing in time" {
					last <- before
					return
				}
				before = got
			}
		}()
	}
	for range clients {
		if got := <-last; got != "88 1012" {
			t.Errorf("the last frame is %.40q", got)
		}
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

// TestWebSocketVanish has clients that leave in all states: nothing of them
// stays.
func TestWebSocketVanish(t *testing.T) {
	cfg, _ := testConfig(t, "sockets:app")
	cfg.WebSocketPing = 500 * time.Millisecond // for a reset that the system loses among so many
	_, srv := serve(t, cfg)
	long := frame(0x82, strings.Repeat("a", 100_000))
	kinds := []struct{ path, text string }{
		{"/echo", ""},
		{"/echo", frame(0x81, "a") + "\x81"}, // in a header
		{"/echo", long + long[:50_000]},      // in a message
		{"/echo", frame(0x01, "a") + strings.Repeat(frame(0x00, ""), 5000)}, // in fragments
		{"/echo", strings.Repeat(frame(0x89, "p"), 5000)},                   // and reads no pong
		{"/echo", closeFrame(1000, "")},
		{"/closes?{}", closeFrame(1001, "")}, // both close at once
		{"/deaf", strings.Repeat(frame(0x81, "a"), 200)},
		{"/deaf", strings.Repeat(long, 3)},
		{"/floods", ""},
		{"/floods", closeFrame(1000, "")},
		{"/returns_open", ""},
		{"/raises_open", long},
		{"/rejects", ""},
	}
	round := func(n int) {
		done, running := make(chan bool), make(chan bool, 50)
		for i := range n {
			go func() {
				running <- true
				defer func() { <-running; done <- true }()
				kind := kinds[i%len(kinds)]
				conn, err := net.Dial("tcp", srv.Listener.Addr().String())
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(300 * time.Millisecond))
				io.WriteString(conn, handshake(kind.path)+kind.text)
				time.Sleep(time.Duration(rand.IntN(30)) * time.Millisecond)
				if i%3 == 0 {
					conn.(*net.TCPConn).SetLinger(0) // a reset
				}
			}()
		}
		for range n {
			<-done
		}
		if left := socketGoroutines(5 * time.Second); left != "" {
			t.Fatalf("left:\n%.5000s", left)
		}
	}
	heap := func() (kib int) {
		var m runtime.MemStats
		get(t, srv.URL+"/events") // empties the list
		for range 3 {
			runtime.GC()
			time.Sleep(20 * time.Millisecond)
		}
		runtime.ReadMemStats(&m)
		return int(m.HeapAlloc >> 10)
	}
	round(280)
	before := heap()
	for range 4 {
		round(280)
	}
	after := heap()
	t.Logf("%d KiB before, %d KiB after", before, after)
	if after > before+4096 {
		t.Errorf("the heap grew from %d to %d KiB", before, after)
	}
}
