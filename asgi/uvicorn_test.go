package asgi

import (
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/web/webtest"
)

// The tests of this file send the same bytes to an App and to uvicorn
// (0.38.0 with h11 0.16.0, on CPython), which runs the same application.
// What uvicorn answered is in testdata/uvicorn.txt;
//
//	OROCHI_ASGI_UVICORN=/path/to/python OROCHI_ASGI_SITE=/path/to/site-packages go test -run TestUvicorn ./asgi
//
// asks it again and writes the file. testdata/differences.txt has the answers
// of an App that are others on purpose, each with a line that says why.

var request, post = webtest.Request, webtest.Post

// checkUvicorn compares the answers of an App to cases with those of
// uvicorn, in the file golden.
func checkUvicorn(t *testing.T, app, golden string, cases []webtest.Case) {
	ref := webtest.Reference{Name: "uvicorn", Answers: golden, Differences: "testdata/differences.txt"}
	if python := os.Getenv("OROCHI_ASGI_UVICORN"); python != "" {
		ref.Start = func() string {
			cmd := cpytest.Child(t, python, "-B", "-m", "uvicorn", app, "--host", "127.0.0.1", "--port", "0", "--no-server-header",
				"--no-date-header", "--no-access-log", "--app-dir", "testdata")
			cmd.Env = []string{"PATH=/usr/bin:/bin", "PYTHONPATH=" + os.Getenv("OROCHI_ASGI_SITE"), "HOME=" + t.TempDir()}
			return webtest.StartCommand(t, cmd)
		}
	}
	cfg, l := testConfig(t, app)
	_, srv := serve(t, cfg)
	webtest.Check(t, ref, srv.Listener.Addr().String(), cases)
	if t.Failed() {
		t.Logf("log:\n%s", l.take())
	}
}

func TestUvicornHTTP(t *testing.T) {
	big := strings.Repeat("0123456789", 20000)
	checkUvicorn(t, "apps:app", "testdata/uvicorn.txt", []webtest.Case{
		// Versions and connections.
		{Name: "get", Send: []string{request("/plain")}},
		{Name: "get 1.0", Send: []string{"GET /plain HTTP/1.0\r\n\r\n"}},
		{Name: "get 1.0 keep-alive", Send: []string{"GET /plain HTTP/1.0\r\nConnection: keep-alive\r\n\r\n"}},
		{Name: "get close", Send: []string{request("/plain", "Connection: close")}},
		{Name: "head", Send: []string{"HEAD /plain HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "head length", Send: []string{"HEAD /resp?length HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "head stream", Send: []string{"HEAD /resp?stream HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "pipelined", Send: []string{request("/plain") + request("/nowhere") + request("/plain")}, N: 3},
		{Name: "one after another", Send: []string{request("/plain"), request("/nowhere"), post("/echo", "abc", "Content-Length: 3")}, N: 3},
		{Name: "in pieces", Send: []string{"GET /pl", "ain HTTP/1.1\r\nHo", "st: x\r", "\n\r\n"}},
		{Name: "half closed", Send: []string{request("/plain"), webtest.EOF}},
		{Name: "http 1.2", Send: []string{"GET /plain HTTP/1.2\r\nHost: x\r\n\r\n"}},
		{Name: "http 2.0", Send: []string{"GET /plain HTTP/2.0\r\nHost: x\r\n\r\n"}},
		{Name: "http 0.9", Send: []string{"GET /plain\r\n\r\n"}},
		{Name: "empty lines first", Send: []string{"\r\n" + request("/plain")}},
		{Name: "bare line feeds", Send: []string{"GET /plain HTTP/1.1\nHost: x\n\n"}},

		// Targets.
		{Name: "scope", Send: []string{request("/scope?a=1&b=%20&&c", "X-B: 2", "x-a: 1", "X-B: 1", "Accept: */*")}},
		{Name: "scope 1.0", Send: []string{"GET /scope HTTP/1.0\r\n\r\n"}},
		{Name: "escapes", Send: []string{request("/sc%6fpe?%6f")}},
		{Name: "escaped slash", Send: []string{request("/scope%2F..%2f")}},
		{Name: "escape and other bytes", Send: []string{request("/scope/..%2Fscope|x[1]\"{}^`")}},
		{Name: "escape not utf-8", Send: []string{request("/x%ff%C3%A9")}},
		{Name: "bad escape", Send: []string{request("/x%zz")}},
		{Name: "bad escape in the query", Send: []string{request("/scope?%zz")}},
		{Name: "raw bytes", Send: []string{request("/x\xc3\xa9")}},
		{Name: "raw bytes in the query", Send: []string{request("/scope?\xc3\xa9")}},
		{Name: "two slashes", Send: []string{request("//scope//x")}},
		{Name: "dots", Send: []string{request("/a/../scope")}},
		{Name: "fragment", Send: []string{request("/scope#x")}},
		{Name: "question marks", Send: []string{request("/scope?a?b")}},
		{Name: "empty query", Send: []string{request("/scope?")}},
		{Name: "absolute", Send: []string{request("http://y/scope")}},
		{Name: "options star", Send: []string{"OPTIONS * HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "no slash", Send: []string{request("scope")}},
		{Name: "space in target", Send: []string{request("/a b")}},
		{Name: "long target", Send: []string{request("/scope" + strings.Repeat("a", 5000))}},

		// Methods.
		{Name: "own method", Send: []string{"BREW /scope HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "small method", Send: []string{"get /scope HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "bad method", Send: []string{"G(T /scope HTTP/1.1\r\nHost: x\r\n\r\n"}},

		// Headers of requests.
		{Name: "no host", Send: []string{"GET /plain HTTP/1.1\r\n\r\n"}},
		{Name: "two hosts", Send: []string{request("/plain", "Host: y")}},
		{Name: "empty host", Send: []string{"GET /scope HTTP/1.1\r\nHost:\r\n\r\n"}},
		{Name: "header values", Send: []string{request("/scope", "a:  1 2\t ", "b:", "c: \xe9\xff", "d: a:b")}},
		{Name: "space before the colon", Send: []string{request("/plain", "a : 1")}},
		{Name: "folded header", Send: []string{request("/scope", "a: 1", " 2")}},
		{Name: "no colon", Send: []string{request("/plain", "abc")}},
		{Name: "bad header name", Send: []string{request("/plain", "a(b: 1")}},
		{Name: "empty header name", Send: []string{request("/plain", ": 1")}},
		{Name: "control byte in a header", Send: []string{request("/plain", "a: 1\x012")}},
		{Name: "nul in a header", Send: []string{request("/plain", "a: 1\x002")}},
		{Name: "underscore", Send: []string{request("/scope", "a_b: 1", "a-b: 2")}},
		{Name: "many headers", Send: []string{request("/plain", strings.Repeat("a: b\r\n", 2000)+"c: d")}},
		{Name: "large header", Send: []string{request("/plain", "a: "+strings.Repeat("b", 60000))}},

		// Bodies of requests.
		{Name: "echo", Send: []string{post("/echo", "hello", "Content-Length: 5")}},
		{Name: "echo empty", Send: []string{post("/echo", "", "Content-Length: 0")}},
		{Name: "echo without length", Send: []string{post("/echo", "")}},
		{Name: "echo big", Send: []string{post("/echo", big, "Content-Length: 200000")}},
		{Name: "echo in pieces", Send: []string{post("/echo", "he", "Content-Length: 5"), "l", "lo"}},
		{Name: "echo chunked", Send: []string{post("/echo", "3\r\nabc\r\n2;ext=1\r\nde\r\n0\r\n\r\n", "Transfer-Encoding: chunked")}},
		{Name: "echo chunked in pieces", Send: []string{post("/echo", "3\r\nab", "Transfer-Encoding: chunked"), "c\r\n0", "\r\n\r\n"}},
		{Name: "echo chunked with trailers", Send: []string{post("/echo", "3\r\nabc\r\n0\r\nX-T: 1\r\n\r\n", "Transfer-Encoding: chunked"), request("/plain")}, N: 2},
		{Name: "get with a body", Send: []string{request("/echo", "Content-Length: 3") + "abc"}},
		{Name: "body not read", Send: []string{post("/plain", "abc", "Content-Length: 3") + request("/plain")}, N: 2},
		{Name: "body not read, late", Send: []string{post("/plain", "a", "Content-Length: 3"), "bc" + request("/plain")}, N: 2},
		{Name: "body cut off", Send: []string{post("/echo", "abc", "Content-Length: 5"), webtest.EOF}},
		{Name: "chunks cut off", Send: []string{post("/echo", "3\r\nab", "Transfer-Encoding: chunked"), webtest.EOF}},
		{Name: "bad chunk", Send: []string{post("/echo", "xyz\r\nabc\r\n", "Transfer-Encoding: chunked")}},
		{Name: "bad chunk end", Send: []string{post("/echo", "3\r\nabcd\r\n0\r\n\r\n", "Transfer-Encoding: chunked")}},
		{Name: "two equal lengths", Send: []string{post("/echo", "abc", "Content-Length: 3", "Content-Length: 3")}},
		{Name: "two lengths", Send: []string{post("/echo", "abc", "Content-Length: 3", "Content-Length: 2")}},
		{Name: "length list", Send: []string{post("/echo", "abc", "Content-Length: 3, 3")}},
		{Name: "bad length", Send: []string{post("/echo", "abc", "Content-Length: x")}},
		{Name: "negative length", Send: []string{post("/echo", "abc", "Content-Length: -3")}},
		{Name: "signed length", Send: []string{post("/echo", "abc", "Content-Length: +3")}},
		{Name: "length and chunked", Send: []string{post("/scope", "3\r\nabc\r\n0\r\n\r\n", "Content-Length: 3", "Transfer-Encoding: chunked")}},
		{Name: "unknown coding", Send: []string{post("/echo", "abc", "Transfer-Encoding: gzip")}},
		{Name: "chunked twice", Send: []string{post("/echo", "0\r\n\r\n", "Transfer-Encoding: chunked, chunked")}},
		{Name: "chunked in 1.0", Send: []string{"POST /echo HTTP/1.0\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n"}},
		{Name: "expect continue", Send: []string{post("/echo", "", "Content-Length: 3", "Expect: 100-continue"), "abc"}},
		{Name: "expect continue, not read", Send: []string{post("/plain", "", "Content-Length: 3", "Expect: 100-continue")}},
		{Name: "expect something", Send: []string{request("/plain", "Expect: something")}},

		// Responses.
		{Name: "status 204", Send: []string{request("/status?204"), request("/plain")}, N: 2},
		{Name: "status 304", Send: []string{request("/status?304"), request("/plain")}, N: 2},
		{Name: "status 201", Send: []string{request("/status?201")}},
		{Name: "status 299", Send: []string{request("/status?299")}},
		{Name: "status 404", Send: []string{request("/status?404")}},
		{Name: "status 418", Send: []string{request("/status?418")}},
		{Name: "status 599", Send: []string{request("/status?599")}},
		{Name: "length given", Send: []string{request("/resp?length"), request("/plain")}, N: 2},
		{Name: "one body, no length", Send: []string{request("/resp?one")}},
		{Name: "stream", Send: []string{request("/resp?stream")}},
		{Name: "stream 1.0", Send: []string{"GET /resp?stream HTTP/1.0\r\n\r\n"}},
		{Name: "stream 1.0 keep-alive", Send: []string{"GET /resp?stream HTTP/1.0\r\nConnection: keep-alive\r\n\r\n"}},
		{Name: "empty body", Send: []string{request("/resp?empty")}},
		{Name: "chunked by the application", Send: []string{request("/resp?chunked")}},
		{Name: "closed by the application", Send: []string{request("/resp?close")}},
		{Name: "equal lengths", Send: []string{request("/resp?lengths")}},
		{Name: "headers of a response", Send: []string{request("/resp?headers")}},
		{Name: "kinds", Send: []string{request("/kinds")}},
		{Name: "big response", Send: []string{request("/big?20")}},

		// Errors of the application.
		{Name: "raises", Send: []string{request("/raises")}},
		{Name: "raises between", Send: []string{request("/raises_between")}},
		{Name: "raises late", Send: []string{request("/raises_late")}},
		{Name: "returns nothing", Send: []string{request("/returns_nothing")}},
		{Name: "returns a value", Send: []string{request("/returns_value")}},
		{Name: "incomplete", Send: []string{request("/incomplete")}},
		{Name: "raises, post", Send: []string{post("/raises", "abc", "Content-Length: 3")}},
	})
}
