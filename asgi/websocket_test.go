package asgi

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// wsClient is a client of websockets that can do what it should not.
type wsClient struct {
	t    testing.TB
	conn net.Conn
	r    *bufio.Reader
}

// handshake is the request for a websocket (RFC 6455, 1.3).
func handshake(path string, lines ...string) string {
	return "GET " + path + " HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: keep-alive, Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n" + strings.Join(append(lines, "", ""), "\r\n")
}

// ask sends text and returns the client with the response.
func askWS(t testing.TB, srv *httptest.Server, text string) (*wsClient, *http.Response) {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.WriteString(conn, text); err != nil {
		t.Fatal(err)
	}
	c := &wsClient{t, conn, bufio.NewReader(conn)}
	resp, err := http.ReadResponse(c.r, &http.Request{Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	return c, resp
}

// dialWS opens a websocket.
func dialWS(t testing.TB, srv *httptest.Server, path string, lines ...string) *wsClient {
	t.Helper()
	c, resp := askWS(t, srv, handshake(path, lines...))
	if resp.StatusCode != 101 || resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("%s: got %s %v", path, resp.Status, resp.Header)
	}
	return c
}

// frame returns a frame of a client: first is its first byte.
func frame(first byte, data string) string {
	b := []byte{first}
	switch n := len(data); {
	case n < 126:
		b = append(b, 0x80|byte(n))
	case n < 65536:
		b = binary.BigEndian.AppendUint16(append(b, 0x80|126), uint16(n))
	default:
		b = binary.BigEndian.AppendUint64(append(b, 0x80|127), uint64(n))
	}
	key := "\x12\x34\x56\x78"
	b = append(b, key...)
	for i := range len(data) {
		b = append(b, data[i]^key[i%4])
	}
	return string(b)
}

func (c *wsClient) send(text string) {
	if _, err := io.WriteString(c.conn, text); err != nil {
		c.t.Error(err)
	}
}

// next returns the next frame of the server as its first byte in hex and its
// payload, a Close frame with its code, or the end of the connection.
func (c *wsClient) next() string {
	var h [2]byte
	if _, err := io.ReadFull(c.r, h[:]); err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return "nothing in time"
		}
		return "end"
	}
	size := uint64(h[1])
	switch size {
	case 126:
		var b [2]byte
		io.ReadFull(c.r, b[:])
		size = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		io.ReadFull(c.r, b[:])
		size = binary.BigEndian.Uint64(b[:])
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(c.r, data); err != nil {
		return "a frame that is cut off"
	}
	if h[0] == 0x88 && len(data) >= 2 {
		return strings.TrimSpace(fmt.Sprintf("88 %d %s", binary.BigEndian.Uint16(data), data[2:]))
	}
	return strings.TrimSpace(fmt.Sprintf("%x %s", h[0], data))
}

func (c *wsClient) expect(want ...string) {
	c.t.Helper()
	for _, w := range want {
		if got := c.next(); got != w {
			c.t.Errorf("got %.200q, want %.200q", got, w)
			return
		}
	}
}

func closeFrame(code int, reason string) string {
	return frame(0x88, string(binary.BigEndian.AppendUint16(nil, uint16(code)))+reason)
}

// wsEvents returns the events of the application once there are n.
func wsEvents(t testing.TB, srv *httptest.Server, n int) string {
	t.Helper()
	all := []any{}
	for range 300 {
		_, body := get(t, srv.URL+"/events")
		var events []any
		if err := json.Unmarshal([]byte(body), &events); err != nil {
			t.Fatal(err)
		}
		if all = append(all, events...); len(all) >= n {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	text, _ := json.Marshal(all)
	return string(text)
}

func disconnected(code int, reason string) string {
	return fmt.Sprintf(`{"code":%d,"reason":%q,"type":"websocket.disconnect"}`, code, reason)
}

func TestWebSocketEcho(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	c := dialWS(t, srv, "/echo")
	for _, size := range []int{0, 1, 125, 126, 127, 65535, 65536, 1 << 20} {
		text := strings.Repeat("a", size)
		go c.send(frame(0x81, text) + frame(0x82, text))
		c.expect(strings.TrimSpace("81 "+text), strings.TrimSpace("82 "+text))
	}
	c.send(frame(0x81, "\u00e9\u3042\U0001f600"))
	c.expect("81 \u00e9\u3042\U0001f600")
	// Fragments, with a ping between them.
	c.send(frame(0x01, "one ") + frame(0x89, "p") + frame(0x00, "two ") + frame(0x80, "three"))
	got := []string{c.next(), c.next()}
	if got[0] != "8a p" || got[1] != "81 one two three" {
		t.Errorf("got %q", got)
	}
	c.send(closeFrame(4000, "bye"))
	c.expect("88 4000", "end")
	if events := wsEvents(t, srv, 1); events != "["+disconnected(4000, "bye")+"]" {
		t.Errorf("got %s", events)
	}

	// A client that does not wait for the answer to its handshake.
	c, resp := askWS(t, srv, handshake("/echo")+frame(0x81, "early"))
	if resp.StatusCode != 101 {
		t.Fatal(resp.Status)
	}
	c.expect("81 early")
	c.send(closeFrame(1000, ""))
	c.expect("88 1000", "end")
	if events := wsEvents(t, srv, 1); events != "["+disconnected(1000, "")+"]" {
		t.Errorf("got %s", events)
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

// TestWebSocketProtocol has clients that break the protocol, and all kinds
// of Close frames.
func TestWebSocketProtocol(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	cfg.WebSocketMaxSize = 1000
	_, srv := serve(t, cfg)
	for _, c := range []struct{ name, send, want, event string }{
		{"no mask", "\x81\x01a", "88 1002 a frame of the client is not masked", disconnected(1006, "a frame of the client is not masked")},
		{"reserved bit", frame(0xc1, "a"), "88 1002 a reserved bit is set", disconnected(1006, "a reserved bit is set")},
		{"not utf-8", frame(0x81, "\xff"), "88 1007 a text message is not UTF-8", disconnected(1006, "a text message is not UTF-8")},
		{"too large", "\x82\xff\x00\x00\x00\x00\x00\x00\x03\xe9\x00\x00\x00\x00", "88 1009 the message is too large", disconnected(1006, "the message is too large")},
		{"close", closeFrame(1000, ""), "88 1000", disconnected(1000, "")},
		{"close without a code", frame(0x88, ""), "88", disconnected(1005, "")},
		{"close, going away", closeFrame(1001, "\u3042"), "88 1001", disconnected(1001, "\u3042")},
		{"close 3000", closeFrame(3000, ""), "88 3000", disconnected(3000, "")},
		{"half a code", frame(0x88, "a"), "88 1002 half a code in a Close frame", disconnected(1006, "half a code in a Close frame")},
		{"close 1005", closeFrame(1005, ""), "88 1002 an invalid code in a Close frame", disconnected(1006, "an invalid code in a Close frame")},
		{"close 1006", closeFrame(1006, ""), "88 1002 an invalid code in a Close frame", disconnected(1006, "an invalid code in a Close frame")},
		{"close 999", closeFrame(999, ""), "88 1002 an invalid code in a Close frame", disconnected(1006, "an invalid code in a Close frame")},
		{"close 1015", closeFrame(1015, ""), "88 1002 an invalid code in a Close frame", disconnected(1006, "an invalid code in a Close frame")},
		{"close 2999", closeFrame(2999, ""), "88 1002 an invalid code in a Close frame", disconnected(1006, "an invalid code in a Close frame")},
		{"close 5000", closeFrame(5000, ""), "88 1002 an invalid code in a Close frame", disconnected(1006, "an invalid code in a Close frame")},
		{"bad reason", closeFrame(1000, "\xff"), "88 1007 the reason in a Close frame is not UTF-8", disconnected(1006, "the reason in a Close frame is not UTF-8")},
	} {
		client := dialWS(t, srv, "/echo")
		client.send(c.send)
		if got := client.next(); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if got := client.next(); got != "end" {
			t.Errorf("%s: then got %q", c.name, got)
		}
		if events := wsEvents(t, srv, 1); events != "["+c.event+"]" {
			t.Errorf("%s: got %s, want %s", c.name, events, c.event)
		}
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

func TestWebSocketScope(t *testing.T) {
	cfg, _ := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	c := dialWS(t, srv, "/scope?a=%20b", "Sec-WebSocket-Protocol: chat, superchat", "Sec-WebSocket-Protocol: v2", "Origin: http://y")
	var got map[string]string
	text, _ := strings.CutPrefix(c.next(), "81 ")
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err, text)
	}
	for key, want := range map[string]string{
		"type": "'websocket'", "asgi": "{'version': '3.0', 'spec_version': '2.5'}", "http_version": "'1.1'", "scheme": "'ws'",
		"path": "'/scope'", "raw_path": "b'/scope'", "query_string": "b'a=%20b'", "root_path": "''",
		"subprotocols": "['chat', 'superchat', 'v2']", "extensions": "{'websocket.http.response': {}}",
		"headers": "[(b'connection', b'keep-alive, Upgrade'), (b'host', b'x'), (b'origin', b'http://y'), " +
			"(b'sec-websocket-key', b'dGhlIHNhbXBsZSBub25jZQ=='), (b'sec-websocket-protocol', b'chat, superchat'), " +
			"(b'sec-websocket-protocol', b'v2'), (b'sec-websocket-version', b'13'), (b'upgrade', b'websocket')]",
	} {
		if got[key] != want {
			t.Errorf("%s: got  %s\nwant %s", key, got[key], want)
		}
		delete(got, key)
	}
	if len(got) != 0 {
		t.Errorf("more keys: %v", got)
	}
}

func TestWebSocketHandshake(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	c, resp := askWS(t, srv, handshake("/accept?v2"))
	want := http.Header{
		"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Accept": {"s3pPLMBiTxaQ9kYGzzhZRbK+xOo="},
		"Sec-Websocket-Protocol": {"v2"}, "X-A": {"1"}, "Set-Cookie": {"a=b"},
	}
	if got := fmt.Sprint(resp.Header); resp.StatusCode != 101 || got != fmt.Sprint(want) {
		t.Errorf("got  %s %s\nwant %v", resp.Status, got, want)
	}
	c.expect("88 1000")
	c.send(closeFrame(1000, ""))
	c.expect("end")
	if _, resp = askWS(t, srv, handshake("/accept")); resp.Header["Sec-Websocket-Protocol"] != nil {
		t.Errorf("got the subprotocol %q", resp.Header["Sec-Websocket-Protocol"])
	}

	plain := handshake("/echo")
	for name, c := range map[string]struct {
		send   string
		status int
	}{
		"version 8":        {strings.Replace(plain, ": 13", ": 8", 1), 426},
		"no version":       {strings.Replace(plain, "Sec-WebSocket-Version: 13\r\n", "", 1), 426},
		"no key":           {strings.Replace(plain, "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n", "", 1), 400},
		"short key":        {strings.Replace(plain, "dGhlIHNhbXBsZSBub25jZQ==", "dGhlIHNhbXBsZQ==", 1), 400},
		"another protocol": {strings.Replace(plain, "Upgrade: websocket", "Upgrade: h2c", 1), 200},
		"no connection":    {strings.Replace(plain, "keep-alive, Upgrade", "keep-alive", 1), 200},
		"http 1.0":         {strings.Replace(plain, "HTTP/1.1", "HTTP/1.0", 1), 200},
	} {
		_, resp := askWS(t, srv, c.send)
		if resp.StatusCode != c.status || (c.status == 426) != (resp.Header.Get("Sec-WebSocket-Version") == "13") {
			t.Errorf("%s: got %s %v", name, resp.Status, resp.Header)
		}
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

// TestWebSocketRefused has applications that do not accept.
func TestWebSocketRefused(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	const after = `"Unexpected ASGI message 'websocket.accept', after sending 'websocket.close' or response already completed."`
	for _, c := range []struct {
		path   string
		status int
		body   string
		events string
		log    string
	}{
		{"/rejects", 403, "", "[" + disconnected(1006, "") + "," + after + "]", ""},
		{"/responds", 401, "log in", "[" + disconnected(1006, "") + "]", ""},
		{"/returns", 500, "Internal Server Error", "", "ASGI callable returned without sending handshake."},
		{"/raises", 500, "Internal Server Error", "", "ValueError: before the accept"},
		{"/responds_half", 200, "half", "", "ASGI callable returned without completing response."},
	} {
		_, resp := askWS(t, srv, handshake(c.path))
		body, err := io.ReadAll(resp.Body)
		if resp.StatusCode != c.status || string(body) != c.body || (err != nil) != (c.path == "/responds_half") {
			t.Errorf("%s: got %s %q, %v", c.path, resp.Status, body, err)
		}
		if c.events != "" {
			if events := wsEvents(t, srv, strings.Count(c.events, "websocket.")-strings.Count(c.events, "after sending")); events != c.events {
				t.Errorf("%s: got %s\nwant %s", c.path, events, c.events)
			}
		}
		log := l.take()
		if log = log[strings.LastIndexByte(log, '\n')+1:]; log != c.log {
			t.Errorf("%s: got the log %q", c.path, log)
		}
	}
}

// TestWebSocketClose has applications that end the websocket.
func TestWebSocketClose(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	const after = `"Unexpected ASGI message 'websocket.send', after sending 'websocket.close' or response already completed."`
	for message, c := range map[string]struct {
		want   string
		code   int
		reason string
	}{
		`{}`:                                     {"88 1000", 1000, ""},
		`{"code":4001,"reason":"no more"}`:       {"88 4001 no more", 4001, "no more"},
		`{"code":1001,"reason":null}`:            {"88 1001", 1001, ""},
		`{"reason":"` + strings.Repeat("a", 130): {"88 1000 " + strings.Repeat("a", 123), 1000, strings.Repeat("a", 130)},
	} {
		if strings.HasSuffix(message, "a") {
			message += `"}`
		}
		client := dialWS(t, srv, "/closes?"+strings.NewReplacer(`"`, "%22", " ", "%20").Replace(message))
		client.expect("81 before", c.want)
		// What comes now is for nobody. The connection ends with the
		// client's Close.
		client.send(frame(0x81, "late") + closeFrame(c.code, ""))
		client.expect("end")
		gone := disconnected(c.code, c.reason)
		if events := wsEvents(t, srv, 3); events != "["+gone+","+gone+","+after+"]" {
			t.Errorf("%s: got %s", message, events)
		}
	}
	for path, c := range map[string]struct{ want, log string }{
		"/returns_open":  {"88 1000", ""},
		"/returns_value": {"88 1000", "ASGI callable should return None, but returned '5'."},
		"/raises_open":   {"88 1011", "ValueError: in the websocket"},
	} {
		client := dialWS(t, srv, path)
		client.expect(c.want)
		log := l.take()
		if log = log[strings.LastIndexByte(log, '\n')+1:]; log != c.log {
			t.Errorf("%s: got the log %q", path, log)
		}
		client.conn.Close() // without an answer
	}
}

func TestWebSocketBadMessages(t *testing.T) {
	cfg, _ := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	got, _ := strings.CutPrefix(dialWS(t, srv, "/bad").next(), "81 ")
	want := `send_first: RuntimeError: Expected ASGI message 'websocket.accept', 'websocket.close' or 'websocket.http.response.start', but got 'websocket.send'.
subprotocol: TypeError: the subprotocol must be a str, not bytes
subprotocol_line: ValueError: invalid subprotocol 'a\r\nb: c'
header_line: RuntimeError: Invalid HTTP header value.
status: ValueError: the status of a response must be from 200 to 999, not 101
no_type: KeyError: 'type'
unknown: RuntimeError: Expected ASGI message 'websocket.send' or 'websocket.close', but got 'websocket.nothing'.
accept_twice: RuntimeError: Expected ASGI message 'websocket.send' or 'websocket.close', but got 'websocket.accept'.
http: RuntimeError: Expected ASGI message 'websocket.send' or 'websocket.close', but got 'http.response.start'.
nothing: TypeError: a websocket.send message must have bytes, or text that is a str
nones: TypeError: a websocket.send message must have bytes, or text that is a str
text_bytes: TypeError: a websocket.send message must have bytes, or text that is a str
bytes_text: TypeError: a bytes-like object is required, not 'str'
surrogate: UnicodeEncodeError: 'utf-8' codec can't encode character '\ud800' in position 0: surrogates not allowed
code: ValueError: invalid close code 1005
code_text: TypeError: 'str' object cannot be interpreted as an integer
reason: TypeError: the reason must be a str, not bytes`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestWebSocketLeaves has clients that leave without a Close frame, and
// clients and applications that do not take what comes.
func TestWebSocketLeaves(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)

	c := dialWS(t, srv, "/echo")
	c.conn.Close()
	if events := wsEvents(t, srv, 1); events != "["+disconnected(1006, "")+"]" {
		t.Errorf("echo: got %s", events)
	}

	c = dialWS(t, srv, "/floods")
	time.Sleep(200 * time.Millisecond) // the application waits now
	c.conn.Close()
	if events := wsEvents(t, srv, 1); events != `[["ClientDisconnected",true]]` {
		t.Errorf("floods: got %s", events)
	}

	c = dialWS(t, srv, "/deaf")
	const n = 5000
	message := frame(0x81, strings.Repeat("a", 1000))
	c.send(strings.Repeat(message, n) + closeFrame(1000, ""))
	c.expect("88 1000", "end")
	if events := wsEvents(t, srv, 1); events != fmt.Sprintf("[[%d,1000]]", n) {
		t.Errorf("deaf: got %s", events)
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

func TestWebSocketPing(t *testing.T) {
	cfg, _ := testConfig(t, "sockets:app")
	cfg.WebSocketPing = 100 * time.Millisecond
	_, srv := serve(t, cfg)
	c := dialWS(t, srv, "/echo")
	for range 3 {
		c.expect("89")
		c.send(frame(0x8a, ""))
	}
	c.send(frame(0x81, "a"))
	for got := ""; got != "81 a"; {
		if got = c.next(); got != "89" && got != "81 a" {
			t.Fatalf("got %q", got)
		}
	}
	// Now it answers no more.
	for got := "89"; got == "89"; {
		if got = c.next(); got != "89" && got != "88 1011 keepalive ping timeout" {
			t.Errorf("got %q", got)
		}
	}
	if events := wsEvents(t, srv, 1); events != "["+disconnected(1006, "the client did not answer a ping")+"]" {
		t.Errorf("got %s", events)
	}
}

// TestWebSocketMany sends messages from each client to all, in two rounds.
func TestWebSocketMany(t *testing.T) {
	const n = 100
	cfg, l := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	var clients [n]*wsClient
	for i := range clients {
		clients[i] = dialWS(t, srv, "/chat")
		clients[i].expect("81 in")
	}
	var wg sync.WaitGroup
	for i, c := range clients {
		wg.Go(func() {
			c.send(frame(0x81, fmt.Sprint("a", i)) + frame(0x81, fmt.Sprint("b", i)))
			seen := map[string]int{}
			for range 2 * n {
				seen[c.next()]++
			}
			if len(seen) != 2*n {
				t.Errorf("client %d got %d different messages", i, len(seen))
			}
			c.send(closeFrame(1000, ""))
			c.expect("88 1000", "end")
		})
	}
	wg.Wait()
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
}

// TestWebSocketShutdown ends an App with websockets that are open.
func TestWebSocketShutdown(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	app, srv := serve(t, cfg)
	var clients []*wsClient
	for _, path := range []string{"/echo", "/echo", "/floods"} {
		clients = append(clients, dialWS(t, srv, path))
	}
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := app.Shutdown(ctx); err != nil {
		t.Error(err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("the shutdown took %v", d)
	}
	for _, c := range clients[:2] {
		c.expect("88 1012", "end")
	}
	for got := ""; got != "end"; { // of one that has read nothing
		got = clients[2].next()
		if !strings.HasPrefix(got, "82 x") && got != "88 1012" && got != "a frame that is cut off" && got != "end" {
			t.Fatalf("got %.100q", got)
		}
	}
	if log := l.take(); log != "" {
		t.Errorf("log: %s", log)
	}
	if _, resp := askWS(t, srv, handshake("/echo")); resp.StatusCode != 503 {
		t.Errorf("then got %s", resp.Status)
	}
}

// TestWebSocketDies ends the interpreter of a websocket.
func TestWebSocketDies(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	_, srv := serve(t, cfg)
	other, c := dialWS(t, srv, "/echo"), dialWS(t, srv, "/exits")
	c.expect("81 open")
	c.send(frame(0x81, "a"))
	for _, c := range []*wsClient{c, other} {
		if got := c.next(); !strings.HasPrefix(got, "88 1011") && !strings.HasPrefix(got, "88 1012") {
			t.Errorf("got %q", got)
		}
	}
	dialWS(t, srv, "/echo") // of the next interpreter
	if log := l.take(); !strings.Contains(log, "a new one starts") {
		t.Errorf("log: %s", log)
	}
}

// TestWebSocketWrapped puts a ResponseWriter between that cannot be hijacked.
func TestWebSocketWrapped(t *testing.T) {
	cfg, l := testConfig(t, "sockets:app")
	app, _ := serve(t, cfg)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		app.ServeHTTP(struct{ http.ResponseWriter }{rw}, r)
	}))
	defer srv.Close()
	if _, resp := askWS(t, srv, handshake("/echo")); resp.StatusCode != 500 {
		t.Errorf("got %s", resp.Status)
	}
	if log := l.take(); log != "The server cannot take over the connection of a websocket: feature not supported" {
		t.Errorf("log: %s", log)
	}
}
