package wsgi

import (
	"os"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/web/webtest"
)

// TestWsgiref sends the same requests to an App and to wsgiref.simple_server
// of CPython 3.15, which run the same applications. What wsgiref answered is
// in testdata/wsgiref.txt;
//
//	OROCHI_WSGI_PYTHON=/path/to/python go test -run TestWsgiref ./wsgi
//
// asks it again and writes the file. testdata/differences.txt has the answers
// of an App that are others on purpose, each with a line that says why.
func TestWsgiref(t *testing.T) {
	ref := webtest.Reference{Name: "wsgiref", Answers: "testdata/wsgiref.txt", Differences: "testdata/differences.txt", Once: true}
	if python := os.Getenv("OROCHI_WSGI_PYTHON"); python != "" {
		ref.Start = func() string {
			cmd := cpytest.Child(t, python, "-B", "testdata/apps.py")
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
			return webtest.StartCommand(t, cmd)
		}
	}
	cfg, l := testConfig(t, "apps:app")
	_, srv := serve(t, cfg)
	request, post := webtest.Request, webtest.Post
	webtest.Check(t, ref, srv.Listener.Addr().String(), []webtest.Case{
		{Name: "plain", Send: []string{request("/plain")}},
		{Name: "head", Send: []string{"HEAD /plain HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "no route", Send: []string{request("/nowhere")}},

		{Name: "environ", Send: []string{request("/environ?a=1&b=%20&&c", "X-B: 2", "x-a: 1", "X-B: 1", "Accept: */*")}},
		{Name: "environ 1.0", Send: []string{"GET /environ HTTP/1.0\r\n\r\n"}},
		{Name: "environ, own method", Send: []string{"BREW /environ HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "environ, small method", Send: []string{"get /environ HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "environ, question marks", Send: []string{request("/environ?a?b#c")}},
		{Name: "environ, empty query", Send: []string{request("/environ?")}},
		{Name: "environ, escapes", Send: []string{request("/environ%2F%c3%a9%ff?%6f")}},
		{Name: "environ, raw bytes", Send: []string{request("/environ/\xc3\xa9?\xc3\xa9")}},
		{Name: "environ, two slashes", Send: []string{request("//environ")}},
		{Name: "environ, dots", Send: []string{request("/environ/../x//y")}},
		{Name: "environ, header values", Send: []string{request("/environ", "a:  1 2\t ", "b:", "c: \xe9\xff", "d: a:b")}},
		{Name: "environ, cookies", Send: []string{request("/environ", "Cookie: a=1", "Cookie: b=2")}},
		{Name: "environ, underscore", Send: []string{request("/environ", "a_b: 1", "a-b: 2")}},
		{Name: "environ, body", Send: []string{post("/environ", "abc", "Content-Length: 3", "Content-Type: a/b; c=d")}},

		{Name: "echo", Send: []string{post("/echo", "hello", "Content-Length: 5")}},
		{Name: "echo empty", Send: []string{post("/echo", "", "Content-Length: 0")}},
		{Name: "echo in pieces", Send: []string{post("/echo", "he", "Content-Length: 5"), "l", "lo"}},
		{Name: "body not read", Send: []string{post("/plain", "hello", "Content-Length: 5")}},

		{Name: "generator", Send: []string{request("/generator")}},
		{Name: "writes", Send: []string{request("/writes")}},
		{Name: "closing", Send: []string{request("/closing")}},
		{Name: "closing raises", Send: []string{request("/closing_raises")}},
		{Name: "file wrapper", Send: []string{request("/file")}},
		{Name: "headers", Send: []string{request("/headers")}},
		{Name: "headers changed later", Send: []string{request("/swap_header")}},
		{Name: "hop by hop", Send: []string{request("/hop_by_hop")}},
		{Name: "empty", Send: []string{request("/empty")}},
		{Name: "empty head", Send: []string{"HEAD /empty HTTP/1.1\r\nHost: x\r\n\r\n"}},
		{Name: "no content", Send: []string{request("/no_content")}},
		{Name: "status 201", Send: []string{request("/status?201+Made+it")}},
		{Name: "status 299", Send: []string{request("/status?299+")}},
		{Name: "status 404", Send: []string{request("/status?404+Not+Found")}},
		{Name: "status 599", Send: []string{request("/status?599+x")}},

		{Name: "raises", Send: []string{request("/raises")}},
		{Name: "raises first", Send: []string{request("/raises_first")}},
		{Name: "raises late", Send: []string{request("/raises_late")}},
		{Name: "exc_info", Send: []string{request("/exc_info")}},
		{Name: "exc_info late", Send: []string{request("/exc_info_late")}},
		{Name: "nothing", Send: []string{request("/nothing")}},
		{Name: "none", Send: []string{request("/none")}},
		{Name: "start twice", Send: []string{request("/bad_twice")}},
		{Name: "text block", Send: []string{request("/bad_block")}},
		{Name: "short", Send: []string{request("/short")}},
		{Name: "long", Send: []string{request("/long")}},
	})
	if t.Failed() {
		t.Logf("log:\n%s", l.take())
	}
}
