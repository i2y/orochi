//go:build (darwin || linux) && !orochi_noserve

package main

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// serveApp has an ASGI application, a WSGI application and a factory, and is
// a program that serves.
const serveApp = `
import asyncio, os, sys, time, threading

async def app(scope, receive, send):
    if scope["type"] == "lifespan":
        await receive()
        print("starts", flush=True)
        await send({"type": "lifespan.startup.complete"})
        await receive()
        print("stops", flush=True)
        return await send({"type": "lifespan.shutdown.complete"})
    if scope["type"] == "websocket":
        await receive()
        await send({"type": "websocket.accept"})
        print("websocket", (await receive())["code"], flush=True)
        return
    path = scope["path"].removeprefix(scope["root_path"])
    if path == "/slow":
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": b"begin ", "more_body": True})
        await asyncio.sleep(float(scope["query_string"]))
        return await send({"type": "http.response.body", "body": b"end"})
    if path == "/hold":
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": b"begin ", "more_body": True})
        if __name__ == "__main__":
            threading.Thread(target=watch, daemon=True).start()
        time.sleep(1000)
    body = {
        "/": lambda: "Hello",
        "/scope": lambda: f"{scope['scheme']} {scope['client'][0]} {scope['http_version']} {scope['root_path']!r}",
        "/python": lambda: "\n".join(map(str, [
            sys.path, sys.prefix, sys.executable, sys.flags.optimize, sys.flags.utf8_mode, sys.warnoptions,
            sys.argv[1:], os.environ.get("ADDED"), __name__, threading.current_thread() is threading.main_thread()])),
        "/id": lambda: str(id(app)),
    }[path]()
    await send({"type": "http.response.start", "status": 200, "headers": [(b"content-length", str(len(body)).encode())]})
    await send({"type": "http.response.body", "body": body.encode()})

def watch():
    import signal
    handler = signal.getsignal(signal.SIGINT).__self__
    while handler.interrupts < 2:
        time.sleep(0.001)
    print("interrupted twice", file=sys.stderr, flush=True)

def wsgi(environ, start_response):
    start_response("200 OK", [("Content-Type", "text/plain")])
    return [f"{environ['SCRIPT_NAME']} {environ['PATH_INFO']} {environ['wsgi.multithread']}".encode()]

def make():
    return app

def fails():
    raise RuntimeError("no application today")

if __name__ == "__main__":
    import orochi.serve
    sys.path.append("/added")
    os.environ["ADDED"] = "yes"
    how = sys.argv[1]
    orochi.serve.run({"object": app, "wsgi": wsgi}.get(how, how), port=0, wsgi=how == "wsgi", timeout_graceful_shutdown=3600)
    print("after", flush=True)
`

// served is a process that serves.
type served struct {
	t    *testing.T
	cmd  *exec.Cmd
	url  string
	addr string

	stdin  io.WriteCloser
	out    bytes.Buffer // stdout, after wait
	errOut bytes.Buffer // stderr
	mu     sync.Mutex
	copied sync.WaitGroup
}

var greeting = regexp.MustCompile(`orochi\.serve: .* at (https?://(\S+)) \(Ctrl-C ends it\)`)

func serveDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.py"), []byte(serveApp), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// startServe starts the command in dir and waits until it serves.
func startServe(t *testing.T, dir string, args ...string) *served {
	t.Helper()
	return startServeWith(t, os.Args[0], dir, args...)
}

func startServeWith(t *testing.T, exe, dir string, args ...string) *served {
	t.Helper()
	cmd := cpytest.Child(t, exe, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1")
	return startServeCommand(t, cmd)
}

func startServeCommand(t *testing.T, cmd *exec.Cmd) *served {
	t.Helper()
	args := cmd.Args[1:]
	s := &served{t: t, cmd: cmd}
	s.cmd.Stdout = &s.out
	pipe, err := s.cmd.StderrPipe()
	if err == nil {
		s.stdin, err = s.cmd.StdinPipe()
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.cmd.Process.Kill() })
	ready := make(chan bool, 1)
	s.copied.Go(func() {
		lines := bufio.NewScanner(pipe)
		for lines.Scan() {
			s.mu.Lock()
			s.errOut.WriteString(lines.Text() + "\n")
			s.mu.Unlock()
			if m := greeting.FindStringSubmatch(lines.Text()); m != nil {
				s.url, s.addr = m[1], m[2]
				ready <- true
			}
		}
		close(ready)
	})
	select {
	case ok := <-ready:
		if !ok {
			t.Fatalf("%v does not serve:\n%s", args, s.stderr())
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("%v does not serve in time:\n%s", args, s.stderr())
	}
	return s
}

func (s *served) stderr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.errOut.String()
}

func (s *served) get(path string) string {
	s.t.Helper()
	resp, err := http.Get(s.url + path)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		s.t.Fatalf("%s: got %s %q %v\n%s", path, resp.Status, body, err, s.stderr())
	}
	return string(body)
}

func (s *served) signal(sig syscall.Signal) {
	if err := s.cmd.Process.Signal(sig); err != nil {
		s.t.Error(err)
	}
}

// until waits until ok returns true.
func (s *served) until(problem string, ok func() bool) {
	s.t.Helper()
	for start := time.Now(); !ok(); time.Sleep(time.Millisecond) {
		if time.Since(start) > time.Minute {
			s.t.Fatalf("%s:\n%s", problem, s.stderr())
		}
	}
}

// wait returns how the process ended, and its stdout.
func (s *served) wait() (string, string) {
	s.t.Helper()
	end := time.AfterFunc(60*time.Second, func() {
		s.t.Error("the process does not end")
		s.cmd.Process.Kill()
	})
	defer end.Stop()
	s.copied.Wait()
	s.cmd.Wait()
	return s.cmd.ProcessState.String(), s.out.String()
}

// TestServeProcessors: --interpreters 0 is one for each processor.
func TestServeProcessors(t *testing.T) {
	t.Setenv("GOMAXPROCS", "2")
	s := startServe(t, serveDir(t), "-m", "orochi.serve", "main:app", "--port", "0", "--interpreters", "0")
	s.signal(syscall.SIGINT)
	s.wait()
	if got := s.stderr(); !strings.Contains(got, "main:app runs in 2 interpreters at") {
		t.Errorf("got %q", got)
	}
}

func TestServe(t *testing.T) {
	s := startServe(t, serveDir(t), "-O", "-X", "utf8=0", "-W", "error::ResourceWarning", "-m", "orochi.serve", "main:app",
		"--port", "0", "--interpreters", "2", "--access-log", "--root-path", "/api")
	if got := s.get("/"); got != "Hello" {
		t.Errorf("got %q", got)
	}
	if got := s.get("/scope"); got != "http 127.0.0.1 1.1 '/api'" {
		t.Errorf("got %q", got)
	}
	python := strings.Split(s.get("/python"), "\n")
	if want := []string{"1", "0", "['error::ResourceWarning']"}; strings.Join(python[3:6], " ") != strings.Join(want, " ") {
		t.Errorf("flags: got %q, want %q", python[3:6], want)
	}
	if python[7] != "None" || python[8] != "main" || python[9] != "True" {
		t.Errorf("got %q", python[7:])
	}
	ids := map[string]bool{}
	for range 4 {
		ids[s.get("/id")] = true
	}
	if len(ids) != 2 {
		t.Errorf("got %d copies of the application, want 2", len(ids))
	}

	// The proxy's client, from an address that is trusted.
	req, _ := http.NewRequest("GET", s.url+"/scope", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(resp.Body); string(body) != "https 203.0.113.7 1.1 '/api'" {
		t.Errorf("got %q", body)
	}

	s.signal(syscall.SIGTERM)
	end, out := s.wait()
	if end != "signal: terminated" {
		t.Errorf("SIGTERM: %s", end)
	}
	if strings.Count(out, "starts\n") != 2 || strings.Count(out, "stops\n") != 2 {
		t.Errorf("stdout:\n%s", out)
	}
	for _, line := range []string{
		`(?m)^127\.0\.0\.1 - - \[\d\d/\w{3}/\d{4}:\d\d:\d\d:\d\d [+-]\d{4}\] "GET / HTTP/1\.1" 200 5$`,
		`(?m)^203\.0\.113\.7 - - .* "GET /scope HTTP/1\.1" 200 \d+$`,
	} {
		if !regexp.MustCompile(line).MatchString(out) {
			t.Errorf("no line %s in\n%s", line, out)
		}
	}
	if n := strings.Count(s.stderr(), "\n"); n != 1 {
		t.Errorf("stderr:\n%s", s.stderr())
	}
}

// TestServeStops has requests that run when the signals come.
func TestServeStops(t *testing.T) {
	dir := serveDir(t)
	begin := func(s *served, path string) io.ReadCloser {
		t.Helper()
		resp, err := http.Get(s.url + path)
		if err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 6)
		if _, err := io.ReadFull(resp.Body, b); err != nil || string(b) != "begin " {
			t.Fatalf("got %q, %v", b, err)
		}
		return resp.Body
	}

	// SIGINT waits for the request. A websocket is closed at once.
	s := startServe(t, dir, "-m", "orochi.serve", "main:app", "--port", "0")
	conn, err := net.Dial("tcp", s.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	head := bufio.NewReader(conn)
	if line, _ := head.ReadString('\n'); !strings.Contains(line, " 101 ") {
		t.Fatalf("got %q", line)
	}
	body := begin(s, "/slow?1")
	s.signal(syscall.SIGINT)
	if rest, err := io.ReadAll(body); err != nil || string(rest) != "end" {
		t.Errorf("SIGINT: got %q, %v", rest, err)
	}
	if end, out := s.wait(); end != "exit status 0" || !strings.Contains(out, "websocket 1012\n") || !strings.HasSuffix(out, "stops\n") {
		t.Errorf("SIGINT: %s, stdout:\n%s", end, out)
	}

	// The second one does not, whatever the application does, in either
	// kind of interpreter; the third one interrupts code of the interpreter
	// that has the signals.
	for _, args := range [][]string{
		{"-m", "orochi.serve", "main:app", "--port", "0", "--timeout-graceful-shutdown", "3600"},
		{"main.py", "object"},
	} {
		for _, path := range []string{"/slow?1000", "/hold"} {
			s := startServe(t, dir, args...)
			body := begin(s, path)
			// The first one ends the listener.
			s.signal(syscall.SIGINT)
			s.until("the server does not take the first SIGINT", func() bool {
				conn, err := net.Dial("tcp", s.addr)
				if err == nil {
					conn.Close()
				}
				return err != nil
			})
			s.signal(syscall.SIGINT)
			if path == "/hold" {
				if args[0] == "main.py" {
					s.until("the server does not take the second SIGINT", func() bool {
						return strings.Contains(s.stderr(), "interrupted twice\n")
					})
				}
				s.signal(syscall.SIGINT)
			}
			hangs := time.AfterFunc(time.Minute, func() {
				t.Errorf("%v %s: the request does not end", args, path)
				s.cmd.Process.Kill()
			})
			if _, err := io.ReadAll(body); err == nil {
				t.Errorf("%v %s: got a complete response", args, path)
			}
			hangs.Stop()
			if end, _ := s.wait(); end != "exit status 0" {
				t.Errorf("%v %s: %s\n%s", args, path, end, s.stderr())
			}
		}
	}

	// The time of the shutdown.
	s = startServe(t, dir, "-m", "orochi.serve", "main:app", "--port", "0", "--timeout-graceful-shutdown", "0.3")
	body = begin(s, "/slow?1000")
	s.signal(syscall.SIGTERM)
	if _, err := io.ReadAll(body); err == nil {
		t.Errorf("got a complete response")
	}
	if end, _ := s.wait(); end != "signal: terminated" {
		t.Error(end)
	}
	if !strings.Contains(s.stderr(), "the time of the shutdown was over") {
		t.Errorf("stderr:\n%s", s.stderr())
	}
}

// TestServeProgram calls orochi.serve.run in a program.
func TestServeProgram(t *testing.T) {
	dir := serveDir(t)
	for _, how := range []string{"object", "main:app", "wsgi"} {
		s := startServe(t, dir, "main.py", how)
		if how == "wsgi" {
			if got := s.get("/a%20b"); got != " /a b False" {
				t.Errorf("wsgi: got %q", got)
			}
		} else {
			lines := strings.Split(s.get("/python"), "\n")
			name := map[string]string{"object": "__main__", "main:app": "main"}[how]
			if !strings.HasSuffix(lines[0], ", '/added']") || lines[6] != "['"+how+"']" || lines[7] != "yes" || lines[8] != name || lines[9] != "True" {
				t.Errorf("%s: got %q", how, lines)
			}
		}
		s.signal(syscall.SIGINT)
		if end, out := s.wait(); end != "exit status 0" || !strings.HasSuffix(out, "after\n") {
			t.Errorf("%s: %s, stdout:\n%s\nstderr:\n%s", how, end, out, s.stderr())
		}
	}
}

func TestServeWSGI(t *testing.T) {
	s := startServe(t, serveDir(t), "-m", "orochi.serve", "main:wsgi", "--wsgi", "--threads", "3", "--port", "0", "--root-path", "/r")
	if got := s.get("/x"); got != "/r /x True" {
		t.Errorf("got %q", got)
	}
	s.signal(syscall.SIGTERM)
	if end, _ := s.wait(); end != "signal: terminated" {
		t.Error(end)
	}
}

// TestServeVenv serves from an environment, whose packages the application
// imports.
func TestServeVenv(t *testing.T) {
	dir := serveDir(t)
	env := filepath.Join(dir, "env")
	if out, ok := runPython(t, os.Args[0], nil, "-m", "venv", "--without-pip", env); !ok {
		t.Fatal(out)
	}
	python := filepath.Join(env, "bin", "python")
	out, ok := runPython(t, python, nil, "-c", "import site; print(site.getsitepackages()[0])")
	if !ok {
		t.Fatal(out)
	}
	site := strings.TrimSpace(out)
	if err := os.WriteFile(filepath.Join(site, "installed.py"), []byte("from main import app, make\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := startServeWith(t, python, dir, "-m", "orochi.serve", "installed:make", "--factory", "--port", "0")
	lines := strings.Split(s.get("/python"), "\n")
	prefix, _ := filepath.EvalSymlinks(env)
	if got, _ := filepath.EvalSymlinks(lines[1]); got != prefix || lines[2] != python || strings.Count(lines[0], "site-packages") != 1 {
		t.Errorf("got %q", lines)
	}
	s.signal(syscall.SIGTERM)
	s.wait()
}

// TestServeErrors has servers that do not start.
func TestServeErrors(t *testing.T) {
	dir := serveDir(t)
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	_, port, _ := net.SplitHostPort(busy.Addr().String())
	for _, c := range []struct {
		args   []string
		status int
		want   string // in the output
	}{
		{[]string{"main:app", "--port", port}, 1, "Address already in use: '127.0.0.1:" + port + "'"},
		{[]string{"main"}, 1, `the application must be "module:attribute", not 'main'`},
		{[]string{"nothing:app", "--port", "0"}, 3, "ModuleNotFoundError: No module named 'nothing'"},
		{[]string{"main:nothing", "--port", "0", "--interpreters", "3"}, 3, "AttributeError: module 'main' has no attribute 'nothing'"},
		{[]string{"main:fails", "--factory", "--port", "0"}, 3, "RuntimeError: no application today"},
		{[]string{"main:app", "--port", "70000"}, 1, "port must be from 0 to 65535, not 70000"},
		{[]string{"main:app", "--port", "x"}, 2, "invalid int value: 'x'"},
		{[]string{"main:app", "--certfile", "none.pem"}, 1, "No such file or directory: 'none.pem'"},
		{[]string{"main:app", "--certfile", "main.py"}, 1, "main.py: tls: failed to find any PEM data"},
		{[]string{"main:app", "--keyfile", "main.py"}, 1, "a keyfile needs a certfile"},
		{[]string{"main:app", "--h2c", "--certfile", "main.py"}, 1, "h2c is HTTP/2 without TLS"},
		{[]string{"main:app", "--root-path", "a"}, 1, "root_path must begin with a slash"},
		{[]string{"main:app", "--forwarded-allow-ips", "x y"}, 1, `no address and no network: "x y"`},
	} {
		cmd := cpytest.Child(t, os.Args[0], append([]string{"-m", "orochi.serve"}, c.args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1")
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != c.status || !strings.Contains(string(out), c.want) {
			t.Errorf("%v: %v\n%s", c.args, cmd.ProcessState, out)
		}
	}

	// A program without the guard of __name__ serves in its import, too.
	program := "import orochi.serve\nasync def app(scope, receive, send): pass\norochi.serve.run('noguard:app', port=0)\n"
	if err := os.WriteFile(filepath.Join(dir, "noguard.py"), []byte(program), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := cpytest.Child(t, os.Args[0], "noguard.py")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1")
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 3 || !strings.Contains(string(out), `is the call of run() below`) {
		t.Errorf("no guard: %v\n%s", cmd.ProcessState, out)
	}
}

// testCertificate returns a certificate for 127.0.0.1 and its key, as PEM.
func testCertificate(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}

func TestServeTLS(t *testing.T) {
	dir := serveDir(t)
	cert, keyPEM := testCertificate(t)
	for name, data := range map[string][]byte{"cert.pem": cert, "key.pem": keyPEM, "both.pem": append(keyPEM, cert...)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(cert)
	for _, args := range [][]string{{"--certfile", "cert.pem", "--keyfile", "key.pem"}, {"--certfile", "both.pem"}} {
		s := startServe(t, dir, append([]string{"-m", "orochi.serve", "main:app", "--port", "0"}, args...)...)
		for _, h2 := range []bool{false, true} {
			client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: h2, DisableKeepAlives: true}}
			resp, err := client.Get(s.url + "/scope")
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			want := "https 127.0.0.1 1.1 ''"
			if h2 {
				want = "https 127.0.0.1 2 ''"
			}
			if string(body) != want {
				t.Errorf("got %q, want %q", body, want)
			}
		}
		s.signal(syscall.SIGTERM)
		s.wait()
	}
}

// TestServeH2C speaks HTTP/2 without TLS, which only a server with --h2c takes,
// and beside it HTTP/1.1.
func TestServeH2C(t *testing.T) {
	dir := serveDir(t)
	h2c := func() *http.Client {
		tr := &http.Transport{Protocols: new(http.Protocols)}
		tr.Protocols.SetUnencryptedHTTP2(true)
		t.Cleanup(tr.CloseIdleConnections)
		return &http.Client{Transport: tr}
	}
	get := func(c *http.Client, url string, header ...string) (string, error) {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		resp, err := c.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}

	s := startServe(t, dir, "-m", "orochi.serve", "main:app", "--port", "0")
	if got, err := get(h2c(), s.url+"/scope"); err == nil {
		t.Errorf("without --h2c: got %q", got)
	}
	s.signal(syscall.SIGTERM)
	s.wait()

	s = startServe(t, dir, "-m", "orochi.serve", "main:app", "--port", "0", "--h2c", "--access-log")
	client := h2c()
	for _, c := range []struct {
		client *http.Client
		header []string
		want   string
	}{
		{client, nil, "http 127.0.0.1 2 ''"},
		{client, []string{"X-Forwarded-For", "203.0.113.7", "X-Forwarded-Proto", "https"}, "https 203.0.113.7 2 ''"},
		{http.DefaultClient, nil, "http 127.0.0.1 1.1 ''"},
		// Go's server does not switch from HTTP/1.1.
		{http.DefaultClient, []string{"Connection", "Upgrade, HTTP2-Settings", "Upgrade", "h2c", "HTTP2-Settings", "AAMAAABkAAQAoAAAAAIAAAAA"}, "http 127.0.0.1 1.1 ''"},
	} {
		if got, err := get(c.client, s.url+"/scope", c.header...); got != c.want {
			t.Errorf("%q: got %q, %v, want %q", c.header, got, err, c.want)
		}
	}

	// The end of the server waits for the requests of a connection, and not
	// for a connection without one.
	idle := h2c()
	if got, err := get(idle, s.url+"/"); got != "Hello" {
		t.Errorf("got %q, %v", got, err)
	}
	var bodies []io.ReadCloser
	for range 5 {
		resp, err := client.Get(s.url + "/slow?1")
		if err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 6)
		if _, err := io.ReadFull(resp.Body, b); err != nil || string(b) != "begin " {
			t.Fatalf("got %q, %v", b, err)
		}
		bodies = append(bodies, resp.Body)
	}
	s.signal(syscall.SIGTERM)
	for _, body := range bodies {
		if rest, err := io.ReadAll(body); err != nil || string(rest) != "end" {
			t.Errorf("SIGTERM: got %q, %v", rest, err)
		}
	}
	end, out := s.wait()
	if end != "signal: terminated" || !strings.HasSuffix(out, "stops\n") {
		t.Errorf("SIGTERM: %s, stdout:\n%s", end, out)
	}
	if !strings.Contains(out, `"GET /scope HTTP/2.0" 200 `) || strings.Count(out, `"GET /slow?1 HTTP/2.0" 200 9`) != 5 {
		t.Errorf("the log:\n%s", out)
	}
	if n := strings.Count(s.stderr(), "\n"); n != 1 {
		t.Errorf("stderr:\n%s", s.stderr())
	}

	// It does not wait for longer than the time that they have.
	s = startServe(t, dir, "-m", "orochi.serve", "main:app", "--port", "0", "--h2c", "--timeout-graceful-shutdown", "0.3")
	resp, err := h2c().Get(s.url + "/slow?1000")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	s.signal(syscall.SIGTERM)
	if rest, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("a request without time: got %q", rest)
	}
	if end, _ := s.wait(); end != "signal: terminated" || !strings.Contains(s.stderr(), "the time of the shutdown was over") {
		t.Errorf("a request without time: %s, stderr:\n%s", end, s.stderr())
	}

	s = startServe(t, dir, "-m", "orochi.serve", "main:wsgi", "--wsgi", "--port", "0", "--h2c")
	if got, err := get(h2c(), s.url+"/x"); got != " /x False" {
		t.Errorf("wsgi: got %q, %v", got, err)
	}
	s.signal(syscall.SIGTERM)
	s.wait()
}

// TestServeRaise has programs that end the server from another thread, which
// takes the signal itself.
func TestServeRaise(t *testing.T) {
	dir := serveDir(t)
	program := `
import _thread, signal, sys, threading
import main, orochi.serve
def stop():
    sys.stdin.read() # until the test has seen that the server serves
    {"raise": lambda: signal.raise_signal(signal.SIGINT), "main": _thread.interrupt_main}[sys.argv[1]]()
threading.Thread(target=stop).start()
orochi.serve.run({"object": main.app, "wsgi": main.wsgi}.get(sys.argv[2], sys.argv[2]), port=0, wsgi=sys.argv[2] == "wsgi")
print("after")
`
	if err := os.WriteFile(filepath.Join(dir, "raises.py"), []byte(program), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"raise", "main"} {
		for _, app := range []string{"main:app", "object", "wsgi"} {
			s := startServe(t, dir, "raises.py", how, app)
			s.stdin.Close()
			if end, out := s.wait(); end != "exit status 0" || !strings.HasSuffix(out, "after\n") {
				t.Errorf("%s, %s: %s, stdout:\n%s", how, app, end, out)
			}
		}
	}
}
