package asgi

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i2y/orochi/internal/web"
)

// pipeWriter is the ResponseWriter of a handshake whose connection is a pipe.
type pipeWriter struct {
	http.ResponseWriter
	conn net.Conn
}

func (w pipeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

// TestPing has a client that answers the pings of the server late, but in time,
// and then no more. The clock of the test goes on only when everything waits, so
// each frame comes at its exact time.
func TestPing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ping = 20 * time.Second
		conn, client := net.Pipe()
		app := &App{cfg: Config{WebSocketPing: ping, WebSocketMaxSize: 100, WriteTime: writeTime, HurriedTime: hurriedTime}}
		h := &wsSession{notify: make(chan struct{}, 1)}
		h.w = &worker{app: app, base: new(web.Worker)}
		h.room.L = &h.mu
		served := make(chan bool)
		go func() {
			h.upgrade(pipeWriter{conn: conn}, &wsPart{kind: partAccept}, nil)
			close(served)
		}()
		in := bufio.NewReader(client)
		if resp, err := http.ReadResponse(in, nil); err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatal(resp, err)
		}
		// expect reads a frame, which comes after d.
		expect := func(want string, d time.Duration) {
			t.Helper()
			start := time.Now()
			got := make([]byte, len(want))
			if _, err := io.ReadFull(in, got); err != nil || string(got) != want {
				t.Fatalf("got %q, %v, want %q", got, err, want)
			}
			if took := time.Since(start); took != d {
				t.Errorf("%q came after %v, want %v", want, took, d)
			}
		}
		const pinged = "\x89\x00"
		expect(pinged, ping)
		for _, answer := range []string{"\x8a\x80\x00\x00\x00\x00", "\x8a\x80\x00\x00\x00\x00", "\x81\x81\x00\x00\x00\x00a"} {
			time.Sleep(ping - 1)
			io.WriteString(client, answer)
			expect(pinged, ping)
		}
		expect("\x88\x18\x03\xf3keepalive ping timeout", ping)
		<-served
		if len(h.in) != 1 || string(h.in[0].data) != "a" || h.code != closeAbnormal || h.reason != "the client did not answer a ping" {
			t.Errorf("the application gets %q, %d %q", h.in, h.code, h.reason)
		}
	})
}
