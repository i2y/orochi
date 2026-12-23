// Package webtest compares what an App of package asgi or wsgi sends on the
// wire with what a reference server sent for the same requests to the same
// application. Only tests import it.
package webtest

import (
	"bufio"
	"bytes"
	"compress/gzip"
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

// Case is a connection: what the client sends, and how many responses it
// waits for.
type Case struct {
	Name string
	// Send are the pieces that the client sends, with a pause between them.
	// The piece EOF is the end of its side of the connection.
	Send []string
	// N is the number of the responses, without 100 Continue. It is 1 if
	// it is 0.
	N int
}

// EOF is the piece of a Case that closes the client's side.
const EOF = "\x00EOF"

// Request returns a GET request with more lines.
func Request(target string, lines ...string) string {
	return "GET " + target + " HTTP/1.1\r\nHost: x\r\n" + strings.Join(append(lines, "", ""), "\r\n")
}

// Post returns a POST request with more lines and a body.
func Post(target, body string, lines ...string) string {
	return "POST " + target + " HTTP/1.1\r\nHost: x\r\n" + strings.Join(append(lines, "", ""), "\r\n") + body
}

// Talk sends the pieces of c to addr and returns the text of the answers.
// With once, it leaves out what becomes of the connection.
func Talk(t *testing.T, addr string, c *Case, once bool) string {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	go func() {
		for i, piece := range c.Send {
			if i > 0 {
				time.Sleep(50 * time.Millisecond)
			}
			if piece == EOF {
				conn.(*net.TCPConn).CloseWrite()
			} else if _, err := io.WriteString(conn, piece); err != nil {
				return
			}
		}
	}()
	var out strings.Builder
	in := bufio.NewReader(conn)
	req := &http.Request{Method: "GET"}
	if strings.HasPrefix(c.Send[0], "HEAD ") {
		req.Method = "HEAD"
	}
	for i := 0; i < max(c.N, 1); i++ {
		resp, err := http.ReadResponse(in, req)
		if err != nil {
			fmt.Fprintf(&out, "no response: %s\n", wireError(err))
			return out.String()
		}
		if resp.StatusCode == 100 {
			i--
		}
		writeResponse(&out, resp, once)
	}
	if once {
		return out.String()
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
// where others send one chunk; it answers HTTP/1.0 with HTTP/1.0; and the text
// of the servers' own errors is another.
func writeResponse(out *strings.Builder, resp *http.Response, once bool) {
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if ownText(resp, body) || renamed[resp.StatusCode] {
		fmt.Fprintf(out, "%d\n", resp.StatusCode)
	} else {
		fmt.Fprintf(out, "%s\n", resp.Status)
	}
	var lines []string
	for name, values := range resp.Header {
		if name == "Date" || name == "Server" || name == "Content-Length" && resp.Request.Method != "HEAD" {
			continue
		}
		for _, value := range values {
			lines = append(lines, fmt.Sprintf("%s: %q", strings.ToLower(name), value))
		}
	}
	sort.Strings(lines)
	if resp.Close && !once {
		lines = append(lines, "(close)")
	}
	for _, line := range lines {
		out.WriteString(line + "\n")
	}
	if resp.Header.Get("Content-Encoding") == "gzip" {
		// It has the time.
		if r, e := gzip.NewReader(bytes.NewReader(body)); e == nil {
			body, _ = io.ReadAll(r)
		}
	}
	var scope map[string]any
	isScope := bytes.HasPrefix(body, []byte("{")) && json.Unmarshal(addresses.ReplaceAll(body, []byte(`"$1": "address"`)), &scope) == nil &&
		(scope["http_version"] != nil || scope["REQUEST_METHOD"] != nil)
	switch {
	case isScope:
		// A scope of ASGI. The order of different headers, the versions of
		// the specification and the extensions are not the same.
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
	case len(body) > 300 && resp.Header.Get("Content-Type") != "application/json":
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

// renamed has the status codes to which Go and Python give different names:
// RFC 9110 has new ones for 413, 414, 416 and 422, which Go does not use, and
// the case of 418 is not the same.
var renamed = map[int]bool{413: true, 414: true, 416: true, 418: true, 422: true}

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

// Ask runs all cases against addr, eight at a time.
func Ask(t *testing.T, addr string, cases []Case, once bool) map[string]string {
	t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	answers := make(map[string]string)
	running := make(chan struct{}, 8)
	for i := range cases {
		c := &cases[i]
		running <- struct{}{}
		wg.Go(func() {
			answer := Talk(t, addr, c, once)
			mu.Lock()
			if _, ok := answers[c.Name]; ok {
				t.Errorf("two cases with the name %q", c.Name)
			}
			answers[c.Name] = answer
			mu.Unlock()
			<-running
		})
	}
	wg.Wait()
	return answers
}

// ReadAnswers reads a file of answers: blocks that begin with "=== name".
func ReadAnswers(t *testing.T, name string) map[string]string {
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

// Reference is a server whose answers a test expects.
type Reference struct {
	Name string
	// Answers is the file with its answers, and Differences that with the
	// answers of an App that are others on purpose, each with a line that
	// says why.
	Answers, Differences string
	// Start, if not nil, starts the server and returns its address: Check
	// asks it again and writes Answers.
	Start func() string
	// Once says that it closes each connection after a response: what
	// becomes of the connection is not compared.
	Once bool
}

// Check compares the answers of the App at addr to cases with those of ref.
func Check(t *testing.T, ref Reference, addr string, cases []Case) {
	t.Helper()
	if ref.Start != nil {
		answers := Ask(t, ref.Start(), cases, ref.Once)
		var out strings.Builder
		for _, c := range cases {
			fmt.Fprintf(&out, "=== %s\n%s", c.Name, answers[c.Name])
		}
		if err := os.WriteFile(ref.Answers, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	theirs := ReadAnswers(t, ref.Answers)
	differences := ReadAnswers(t, ref.Differences)
	answers := Ask(t, addr, cases, ref.Once)
	for _, c := range cases {
		want, ok := theirs[c.Name]
		if !ok {
			t.Errorf("%s: %s was not asked", c.Name, ref.Name)
		}
		if ours, ok := differences[c.Name]; ok {
			_, ours, _ = strings.Cut(ours, "\n") // the reason
			if ours == want {
				t.Errorf("%s: this is no difference to %s", c.Name, ref.Name)
			}
			want = ours
		}
		if got := answers[c.Name]; got != want {
			t.Errorf("%s\n--- got\n%s--- want\n%s", c.Name, got, want)
		}
	}
}

// StartCommand starts cmd, the reference server, and returns the address that
// it says it is running on. It ends with the test.
func StartCommand(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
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
	t.Fatal("the reference server did not start")
	return ""
}
