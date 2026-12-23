package asgi

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/web/webtest"
	_ "github.com/i2y/orochi/pydantic"
)

// TestUvicornFastAPI compares an application of FastAPI, its middleware,
// validation, errors, files and OpenAPI document, with uvicorn's answers. It
// needs FastAPI, Starlette, Pydantic and AnyIO in $OROCHI_ASGI_SITE, of which
// the interpreter does not use pydantic_core: it has its own.
func TestUvicornFastAPI(t *testing.T) {
	site := os.Getenv("OROCHI_ASGI_SITE")
	if site == "" {
		t.Skip("OROCHI_ASGI_SITE names no directory with FastAPI")
	}
	dir := t.TempDir()
	source, err := os.ReadFile("testdata/fastapi/fast.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "files", "a.txt")
	for name, data := range map[string][]byte{filepath.Join(dir, "fast.py"): source, file: []byte("A file of the tests.\nIts second line.\n")} {
		if err := os.WriteFile(name, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Unix(1_700_000_000, 0) // in Last-Modified and ETag
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}

	ref := webtest.Reference{Name: "uvicorn", Answers: "testdata/fastapi/uvicorn.txt", Differences: "testdata/fastapi/differences.txt"}
	if python := os.Getenv("OROCHI_ASGI_UVICORN"); python != "" {
		ref.Start = func() string {
			cmd := cpytest.Child(t, python, "-B", "-m", "uvicorn", "fast:app", "--host", "127.0.0.1", "--port", "0", "--no-server-header",
				"--no-date-header", "--no-access-log", "--app-dir", dir)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "PYTHONPATH=" + site, "HOME=" + t.TempDir()}
			return webtest.StartCommand(t, cmd)
		}
	}
	cfg, l := testConfig(t, "fast:app")
	cfg.Options.Path = []string{dir, site}
	cfg.Lifespan = "on"
	_, srv := serve(t, cfg)

	send := func(method, target, body string, lines ...string) []string {
		text := method + " " + target + " HTTP/1.1\r\nHost: x\r\n"
		if body != "" {
			lines = append(lines, "Content-Type: application/json", "Content-Length: "+strconv.Itoa(len(body)))
		}
		for _, line := range lines {
			text += line + "\r\n"
		}
		return []string{text + "\r\n" + body}
	}
	const id = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	webtest.Check(t, ref, srv.Listener.Addr().String(), []webtest.Case{
		{Name: "root", Send: send("GET", "/", "")},
		{Name: "async", Send: send("GET", "/async", "")},
		{Name: "head", Send: send("HEAD", "/", "")},
		{Name: "not found", Send: send("GET", "/nowhere", "")},
		{Name: "wrong method", Send: send("DELETE", "/", "")},
		{Name: "slash", Send: send("GET", "/async/", "")},
		{Name: "numbers", Send: send("GET", "/numbers/3?q=1&q=2&flag=yes", "")},
		{Name: "bad numbers", Send: send("GET", "/numbers/30?q=a&q=2&flag=x", "")},
		{Name: "no number", Send: send("GET", "/numbers/x", "")},
		{Name: "item", Send: send("POST", "/items", `{"id":"`+id+`","color":"red","made":"2026-12-23T01:02:03.5+09:00","parts":[{"name":"ab","weight":"1.50"}],"tags":["x"]}`)},
		{Name: "item, defaults", Send: send("POST", "/items", `{"id":"`+id+`","color":"blue","made":0}`)},
		{Name: "bad item", Send: send("POST", "/items", `{"id":"x","color":"green","made":"soon","parts":[{"name":"a"},3],"tags":["a","b","c"]}`)},
		{Name: "item, bad json", Send: send("POST", "/items", `{"id":`)},
		{Name: "item, no body", Send: send("POST", "/items", "")},
		{Name: "item, not json", Send: []string{post("/items", "abc", "Content-Length: 3", "Content-Type: text/plain")}},
		{Name: "many", Send: send("PUT", "/many", `{"items":[{"name":"ab"},{"name":"cd","weight":2}],"note":"n"}`)},
		{Name: "bad many", Send: send("PUT", "/many", `{"items":{"name":"ab"}}`)},
		{Name: "headers", Send: send("GET", "/headers", "", "User-Agent: me", "X-Token: a", "X-Token: b", "Cookie: session=s; other=1")},
		{Name: "no headers", Send: send("GET", "/headers", "")},
		{Name: "depends", Send: send("GET", "/depends", "")},
		{Name: "background", Send: send("GET", "/background", "")},
		{Name: "state", Send: send("GET", "/state?a=b", "")},
		{Name: "set", Send: send("GET", "/set", "")},
		{Name: "http exception", Send: send("GET", "/fails/http", "")},
		{Name: "handled exception", Send: send("GET", "/fails/handled", "")},
		{Name: "exception", Send: send("GET", "/fails/other", "")},
		{Name: "redirect", Send: send("GET", "/redirect", "")},
		{Name: "stream", Send: send("GET", "/stream", "")},
		{Name: "large", Send: send("GET", "/large", "")},
		{Name: "large, gzip", Send: send("GET", "/large", "", "Accept-Encoding: gzip")},
		{Name: "empty", Send: send("GET", "/empty", "")},
		{Name: "file", Send: send("GET", "/file", "")},
		{Name: "file, head", Send: send("HEAD", "/static/a.txt", "")},
		{Name: "file, range", Send: send("GET", "/file", "", "Range: bytes=2-5")},
		{Name: "file, ranges", Send: send("GET", "/file", "", "Range: bytes=100-")},
		{Name: "file, not modified", Send: send("GET", "/static/a.txt", "", "If-Modified-Since: Thu, 01 Jan 2026 00:00:00 GMT")},
		{Name: "no file", Send: send("GET", "/static/b.txt", "")},
		{Name: "file above", Send: send("GET", "/static/../fast.py", "")},
		{Name: "raw", Send: []string{post("/raw", "3\r\nabc\r\n2\r\nde\r\n0\r\n\r\n", "Transfer-Encoding: chunked")}},
		{Name: "cors", Send: send("GET", "/", "", "Origin: http://a.example")},
		{Name: "cors, preflight", Send: send("OPTIONS", "/", "", "Origin: http://a.example", "Access-Control-Request-Method: PUT")},
		{Name: "cors, refused", Send: send("OPTIONS", "/", "", "Origin: http://b.example", "Access-Control-Request-Method: POST")},
		{Name: "openapi", Send: send("GET", "/openapi.json", "")},
		{Name: "docs", Send: send("GET", "/docs", "")},
		{Name: "on one connection", Send: []string{request("/") + request("/numbers/1") + request("/async")}, N: 3},
	})
	if t.Failed() {
		t.Logf("log:\n%s", l.take())
	}
}
