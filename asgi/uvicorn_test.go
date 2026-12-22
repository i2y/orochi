package asgi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests of this file send the same bytes to an App and to uvicorn
// (0.38.0 with h11 0.16.0, on CPython), which runs the same application.
// What uvicorn answered is in testdata/uvicorn.txt;
//
//	OROCHI_ASGI_UVICORN=/path/to/python OROCHI_ASGI_SITE=/path/to/site-packages go test -run TestUvicorn ./asgi
//
// asks it again and writes the file. testdata/differences.txt has the answers
// of an App that are others on purpose, each with a line that says why.

// wireCase is a connection: what the client sends, and how many responses it
// waits for.
type wireCase struct {
	name string
	// send are the pieces that the client sends, with a pause between them.
	// The piece "\x00EOF" is the end of its side of the connection.
	send []string
	// n is the number of the responses, without 100 Continue. It is 1 if
	// it is 0.
	n int
}

const eof = "\x00EOF"

// request returns a GET request with more lines.
func request(target string, lines ...string) string {
	return "GET " + target + " HTTP/1.1\r\nHost: x\r\n" + strings.Join(append(lines, "", ""), "\r\n")
}

// post returns a POST request with more lines and a body.
func post(target, body string, lines ...string) string {
	return "POST " + target + " HTTP/1.1\r\nHost: x\r\n" + strings.Join(append(lines, "", ""), "\r\n") + body
}

// talk sends the pieces of c to addr and returns the text of the answers.
func talk(t *testing.T, addr string, c *wireCase) string {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	go func() {
		for i, piece := range c.send {
			if i > 0 {
				time.Sleep(50 * time.Millisecond)
			}
			if piece == eof {
				conn.(*net.TCPConn).CloseWrite()
			} else if _, err := io.WriteString(conn, piece); err != nil {
				return
			}
		}
	}()
	var out strings.Builder
	in := bufio.NewReader(conn)
	req := &http.Request{Method: "GET"}
	if strings.HasPrefix(c.send[0], "HEAD ") {
		req.Method = "HEAD"
	}
	for i := 0; i < max(c.n, 1); i++ {
		resp, err := http.ReadResponse(in, req)
		if err != nil {
			fmt.Fprintf(&out, "no response: %s\n", wireError(err))
			return out.String()
		}
		if resp.StatusCode == 100 {
			i--
		}
		writeResponse(&out, resp)
	}
	conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	rest, err := io.ReadAll(in)
	if len(rest) > 0 {
		fmt.Fprintf(&out, "more: %q\n", rest)
	}
	if err == nil || !errors.Is(err, os.ErrDeadlineExceeded) {
		out.WriteString("[closed]\n")
	} else {
		out.WriteString("[open]\n")
	}
	return out.String()
}

func wireError(err error) string {
	var op *net.OpError
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		return "none in time"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "the end of the connection"
	case errors.As(err, &op):
		return "the connection was reset"
	}
	return err.Error()
}

var addresses = regexp.MustCompile(`"(client|server)": \["127\.0\.0\.1", \d+\]`)

// writeResponse writes the text of resp, whose header names are in lower
// case and sorted. What always differs is left out: net/http gives a short
// response, which is complete before its headers are sent, a Content-Length,
// where uvicorn sends one chunk (TestFraming looks at that); it answers HTTP/1.0 with
// HTTP/1.0; and the text of the servers' own errors is another.
func writeResponse(out *strings.Builder, resp *http.Response) {
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if ownText(resp, body) {
		fmt.Fprintf(out, "%d\n", resp.StatusCode)
	} else {
		fmt.Fprintf(out, "%s\n", resp.Status)
	}
	var lines []string
	for name, values := range resp.Header {
		if name == "Date" || name == "Content-Length" && resp.Request.Method != "HEAD" {
			continue
		}
		for _, value := range values {
			lines = append(lines, fmt.Sprintf("%s: %q", strings.ToLower(name), value))
		}
	}
	sort.Strings(lines)
	if resp.Close {
		lines = append(lines, "(close)")
	}
	for _, line := range lines {
		out.WriteString(line + "\n")
	}
	var scope map[string]any
	switch {
	case bytes.HasPrefix(body, []byte("{")) && json.Unmarshal(addresses.ReplaceAll(body, []byte(`"$1": "address"`)), &scope) == nil:
		// The order of different headers, the versions of the
		// specification and the extensions are not the same: TestScopeKeys
		// looks at them.
		delete(scope, "asgi")
		delete(scope, "extensions")
		if headers, ok := scope["headers"].([]any); ok {
			sort.SliceStable(headers, func(i, j int) bool {
				return headers[i].([]any)[0].(string) < headers[j].([]any)[0].(string)
			})
		}
		var text strings.Builder
		e := json.NewEncoder(&text)
		e.SetEscapeHTML(false)
		e.Encode(scope)
		out.WriteString("\n" + text.String())
	case ownText(resp, body):
		out.WriteString("\n(a text of the server's own)\n")
	case len(body) > 300:
		fmt.Fprintf(out, "\n%q... %d bytes\n", body[:20], len(body))
	default:
		fmt.Fprintf(out, "\n%q\n", body)
	}
	if err != nil {
		fmt.Fprintf(out, "body: %s\n", wireError(err))
	}
	if len(resp.Trailer) > 0 {
		fmt.Fprintf(out, "trailers: %v\n", resp.Trailer)
	}
}

// ownText reports whether body is what a server says about a request that it
// does not understand.
func ownText(resp *http.Response, body []byte) bool {
	switch resp.StatusCode {
	case 400, 431, 501, 505:
		return string(body) == "Invalid HTTP request received." || string(body) == "Unsupported transfer encoding" ||
			string(body) == "Bad Request" || bytes.HasPrefix(body, []byte(resp.Status))
	}
	return false
}

// ask runs all cases against addr, eight at a time.
func ask(t *testing.T, addr string, cases []wireCase) map[string]string {
	t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	answers := make(map[string]string)
	running := make(chan struct{}, 8)
	for i := range cases {
		c := &cases[i]
		running <- struct{}{}
		wg.Go(func() {
			answer := talk(t, addr, c)
			mu.Lock()
			if _, ok := answers[c.name]; ok {
				t.Errorf("two cases with the name %q", c.name)
			}
			answers[c.name] = answer
			mu.Unlock()
			<-running
		})
	}
	wg.Wait()
	return answers
}

// readAnswers reads a file of answers: blocks that begin with "=== name".
func readAnswers(t *testing.T, name string) map[string]string {
	t.Helper()
	text, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	answers := make(map[string]string)
	for _, block := range strings.Split("\n"+string(text), "\n=== ")[1:] {
		name, answer, _ := strings.Cut(block, "\n")
		answers[name] = strings.TrimSuffix(answer, "\n") + "\n"
	}
	return answers
}

// startUvicorn runs the application under uvicorn on the CPython of
// OROCHI_ASGI_UVICORN and returns its address.
func startUvicorn(t *testing.T, app string, options ...string) string {
	t.Helper()
	args := append([]string{"-B", "-m", "uvicorn", app, "--host", "127.0.0.1", "--port", "0", "--no-server-header", "--no-date-header",
		"--no-access-log", "--app-dir", "testdata"}, options...)
	cmd := exec.Command(os.Getenv("OROCHI_ASGI_UVICORN"), args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "PYTHONPATH=" + os.Getenv("OROCHI_ASGI_SITE"), "HOME=" + t.TempDir()}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Signal(os.Interrupt)
		time.AfterFunc(5*time.Second, func() { cmd.Process.Kill() })
		cmd.Wait()
	})
	lines := bufio.NewScanner(stderr)
	running := regexp.MustCompile(`running on http://(127\.0\.0\.1:\d+)`)
	for lines.Scan() {
		if m := running.FindStringSubmatch(lines.Text()); m != nil {
			go io.Copy(io.Discard, stderr)
			return m[1]
		}
		t.Log(lines.Text())
	}
	t.Fatal("uvicorn did not start")
	return ""
}

// checkUvicorn compares the answers of an App to cases with those of
// uvicorn, in the file golden.
func checkUvicorn(t *testing.T, app, golden string, cases []wireCase) {
	if os.Getenv("OROCHI_ASGI_UVICORN") != "" {
		answers := ask(t, startUvicorn(t, app), cases)
		var out strings.Builder
		for _, c := range cases {
			fmt.Fprintf(&out, "=== %s\n%s", c.name, answers[c.name])
		}
		if err := os.WriteFile(golden, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	uvicorn := readAnswers(t, golden)
	differences := readAnswers(t, "testdata/differences.txt")
	cfg, l := testConfig(t, app)
	_, srv := serve(t, cfg)
	answers := ask(t, srv.Listener.Addr().String(), cases)
	for _, c := range cases {
		want, ok := uvicorn[c.name]
		if !ok {
			t.Errorf("%s: uvicorn was not asked", c.name)
		}
		if ours, ok := differences[c.name]; ok {
			_, ours, _ = strings.Cut(ours, "\n") // the reason
			if ours == want {
				t.Errorf("%s: this is no difference to uvicorn", c.name)
			}
			want = ours
		}
		if got := answers[c.name]; got != want {
			t.Errorf("%s\n--- got\n%s--- want\n%s", c.name, got, want)
		}
	}
	if t.Failed() {
		t.Logf("log:\n%s", l.take())
	}
}

func TestUvicornHTTP(t *testing.T) {
	big := strings.Repeat("0123456789", 20000)
	checkUvicorn(t, "apps:app", "testdata/uvicorn.txt", []wireCase{
		// Versions and connections.
		{name: "get", send: []string{request("/plain")}},
		{name: "get 1.0", send: []string{"GET /plain HTTP/1.0\r\n\r\n"}},
		{name: "get 1.0 keep-alive", send: []string{"GET /plain HTTP/1.0\r\nConnection: keep-alive\r\n\r\n"}},
		{name: "get close", send: []string{request("/plain", "Connection: close")}},
		{name: "head", send: []string{"HEAD /plain HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{name: "head length", send: []string{"HEAD /resp?length HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{name: "head stream", send: []string{"HEAD /resp?stream HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{name: "pipelined", send: []string{request("/plain") + request("/nowhere") + request("/plain")}, n: 3},
		{name: "one after another", send: []string{request("/plain"), request("/nowhere"), post("/echo", "abc", "Content-Length: 3")}, n: 3},
		{name: "in pieces", send: []string{"GET /pl", "ain HTTP/1.1\r\nHo", "st: x\r", "\n\r\n"}},
		{name: "half closed", send: []string{request("/plain"), eof}},
		{name: "http 1.2", send: []string{"GET /plain HTTP/1.2\r\nHost: x\r\n\r\n"}},
		{name: "http 2.0", send: []string{"GET /plain HTTP/2.0\r\nHost: x\r\n\r\n"}},
		{name: "http 0.9", send: []string{"GET /plain\r\n\r\n"}},
		{name: "empty lines first", send: []string{"\r\n" + request("/plain")}},
		{name: "bare line feeds", send: []string{"GET /plain HTTP/1.1\nHost: x\n\n"}},

		// Targets.
		{name: "scope", send: []string{request("/scope?a=1&b=%20&&c", "X-B: 2", "x-a: 1", "X-B: 1", "Accept: */*")}},
		{name: "scope 1.0", send: []string{"GET /scope HTTP/1.0\r\n\r\n"}},
		{name: "escapes", send: []string{request("/sc%6fpe?%6f")}},
		{name: "escaped slash", send: []string{request("/scope%2F..%2f")}},
		{name: "escape and other bytes", send: []string{request("/scope/..%2Fscope|x[1]\"{}^`")}},
		{name: "escape not utf-8", send: []string{request("/x%ff%C3%A9")}},
		{name: "bad escape", send: []string{request("/x%zz")}},
		{name: "bad escape in the query", send: []string{request("/scope?%zz")}},
		{name: "raw bytes", send: []string{request("/x\xc3\xa9")}},
		{name: "raw bytes in the query", send: []string{request("/scope?\xc3\xa9")}},
		{name: "two slashes", send: []string{request("//scope//x")}},
		{name: "dots", send: []string{request("/a/../scope")}},
		{name: "fragment", send: []string{request("/scope#x")}},
		{name: "question marks", send: []string{request("/scope?a?b")}},
		{name: "empty query", send: []string{request("/scope?")}},
		{name: "absolute", send: []string{request("http://y/scope")}},
		{name: "options star", send: []string{"OPTIONS * HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{name: "no slash", send: []string{request("scope")}},
		{name: "space in target", send: []string{request("/a b")}},
		{name: "long target", send: []string{request("/scope" + strings.Repeat("a", 5000))}},

		// Methods.
		{name: "own method", send: []string{"BREW /scope HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{name: "small method", send: []string{"get /scope HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{name: "bad method", send: []string{"G(T /scope HTTP/1.1\r\nHost: x\r\n\r\n"}},

		// Headers of requests.
		{name: "no host", send: []string{"GET /plain HTTP/1.1\r\n\r\n"}},
		{name: "two hosts", send: []string{request("/plain", "Host: y")}},
		{name: "empty host", send: []string{"GET /scope HTTP/1.1\r\nHost:\r\n\r\n"}},
		{name: "header values", send: []string{request("/scope", "a:  1 2\t ", "b:", "c: \xe9\xff", "d: a:b")}},
		{name: "space before the colon", send: []string{request("/plain", "a : 1")}},
		{name: "folded header", send: []string{request("/scope", "a: 1", " 2")}},
		{name: "no colon", send: []string{request("/plain", "abc")}},
		{name: "bad header name", send: []string{request("/plain", "a(b: 1")}},
		{name: "empty header name", send: []string{request("/plain", ": 1")}},
		{name: "control byte in a header", send: []string{request("/plain", "a: 1\x012")}},
		{name: "nul in a header", send: []string{request("/plain", "a: 1\x002")}},
		{name: "underscore", send: []string{request("/scope", "a_b: 1", "a-b: 2")}},
		{name: "many headers", send: []string{request("/plain", strings.Repeat("a: b\r\n", 2000)+"c: d")}},
		{name: "large header", send: []string{request("/plain", "a: "+strings.Repeat("b", 60000))}},

		// Bodies of requests.
		{name: "echo", send: []string{post("/echo", "hello", "Content-Length: 5")}},
		{name: "echo empty", send: []string{post("/echo", "", "Content-Length: 0")}},
		{name: "echo without length", send: []string{post("/echo", "")}},
		{name: "echo big", send: []string{post("/echo", big, "Content-Length: 200000")}},
		{name: "echo in pieces", send: []string{post("/echo", "he", "Content-Length: 5"), "l", "lo"}},
		{name: "echo chunked", send: []string{post("/echo", "3\r\nabc\r\n2;ext=1\r\nde\r\n0\r\n\r\n", "Transfer-Encoding: chunked")}},
		{name: "echo chunked in pieces", send: []string{post("/echo", "3\r\nab", "Transfer-Encoding: chunked"), "c\r\n0", "\r\n\r\n"}},
		{name: "echo chunked with trailers", send: []string{post("/echo", "3\r\nabc\r\n0\r\nX-T: 1\r\n\r\n", "Transfer-Encoding: chunked"), request("/plain")}, n: 2},
		{name: "get with a body", send: []string{request("/echo", "Content-Length: 3") + "abc"}},
		{name: "body not read", send: []string{post("/plain", "abc", "Content-Length: 3") + request("/plain")}, n: 2},
		{name: "body not read, late", send: []string{post("/plain", "a", "Content-Length: 3"), "bc" + request("/plain")}, n: 2},
		{name: "body cut off", send: []string{post("/echo", "abc", "Content-Length: 5"), eof}},
		{name: "chunks cut off", send: []string{post("/echo", "3\r\nab", "Transfer-Encoding: chunked"), eof}},
		{name: "bad chunk", send: []string{post("/echo", "xyz\r\nabc\r\n", "Transfer-Encoding: chunked")}},
		{name: "bad chunk end", send: []string{post("/echo", "3\r\nabcd\r\n0\r\n\r\n", "Transfer-Encoding: chunked")}},
		{name: "two equal lengths", send: []string{post("/echo", "abc", "Content-Length: 3", "Content-Length: 3")}},
		{name: "two lengths", send: []string{post("/echo", "abc", "Content-Length: 3", "Content-Length: 2")}},
		{name: "length list", send: []string{post("/echo", "abc", "Content-Length: 3, 3")}},
		{name: "bad length", send: []string{post("/echo", "abc", "Content-Length: x")}},
		{name: "negative length", send: []string{post("/echo", "abc", "Content-Length: -3")}},
		{name: "signed length", send: []string{post("/echo", "abc", "Content-Length: +3")}},
		{name: "length and chunked", send: []string{post("/scope", "3\r\nabc\r\n0\r\n\r\n", "Content-Length: 3", "Transfer-Encoding: chunked")}},
		{name: "unknown coding", send: []string{post("/echo", "abc", "Transfer-Encoding: gzip")}},
		{name: "chunked twice", send: []string{post("/echo", "0\r\n\r\n", "Transfer-Encoding: chunked, chunked")}},
		{name: "chunked in 1.0", send: []string{"POST /echo HTTP/1.0\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n"}},
		{name: "expect continue", send: []string{post("/echo", "", "Content-Length: 3", "Expect: 100-continue"), "abc"}},
		{name: "expect continue, not read", send: []string{post("/plain", "", "Content-Length: 3", "Expect: 100-continue")}},
		{name: "expect something", send: []string{request("/plain", "Expect: something")}},

		// Responses.
		{name: "status 204", send: []string{request("/status?204"), request("/plain")}, n: 2},
		{name: "status 304", send: []string{request("/status?304"), request("/plain")}, n: 2},
		{name: "status 201", send: []string{request("/status?201")}},
		{name: "status 299", send: []string{request("/status?299")}},
		{name: "status 404", send: []string{request("/status?404")}},
		{name: "status 418", send: []string{request("/status?418")}},
		{name: "status 599", send: []string{request("/status?599")}},
		{name: "length given", send: []string{request("/resp?length"), request("/plain")}, n: 2},
		{name: "one body, no length", send: []string{request("/resp?one")}},
		{name: "stream", send: []string{request("/resp?stream")}},
		{name: "stream 1.0", send: []string{"GET /resp?stream HTTP/1.0\r\n\r\n"}},
		{name: "stream 1.0 keep-alive", send: []string{"GET /resp?stream HTTP/1.0\r\nConnection: keep-alive\r\n\r\n"}},
		{name: "empty body", send: []string{request("/resp?empty")}},
		{name: "chunked by the application", send: []string{request("/resp?chunked")}},
		{name: "closed by the application", send: []string{request("/resp?close")}},
		{name: "equal lengths", send: []string{request("/resp?lengths")}},
		{name: "headers of a response", send: []string{request("/resp?headers")}},
		{name: "kinds", send: []string{request("/kinds")}},
		{name: "big response", send: []string{request("/big?20")}},

		// Errors of the application.
		{name: "raises", send: []string{request("/raises")}},
		{name: "raises between", send: []string{request("/raises_between")}},
		{name: "raises late", send: []string{request("/raises_late")}},
		{name: "returns nothing", send: []string{request("/returns_nothing")}},
		{name: "returns a value", send: []string{request("/returns_value")}},
		{name: "incomplete", send: []string{request("/incomplete")}},
		{name: "raises, post", send: []string{post("/raises", "abc", "Content-Length: 3")}},
	})
}
