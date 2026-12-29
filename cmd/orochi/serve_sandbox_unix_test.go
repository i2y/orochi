//go:build (darwin || linux) && !orochi_noserve

package main

import (
	"bytes"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// sandboxedApp has applications that try what the sandbox refuses, and is a
// program that serves.
const sandboxedApp = `
import asyncio, os, socket, subprocess, sys

HERE = os.path.dirname(os.path.abspath(__file__))

def attempt(f):
    try:
        return f()
    except OSError as e:
        return f"{type(e).__name__} {e.errno}"
    except BaseException as e:
        return type(e).__name__

def read(*path):
    with open(os.path.join(HERE, *path)) as f:
        return f.read()

def listen(port):
    with socket.socket() as s:
        s.bind(("127.0.0.1", port))

def tries():
    return "\n".join(f"{name}: {attempt(f)}" for name, f in {
        "env file": lambda: read(".env"),
        "key": lambda: read("..", "private", "key.pem"),
        "home": lambda: os.listdir(os.path.expanduser("~/.ssh")),
        "variable": lambda: os.environ["SECRET_KEY"],
        "variables of orochi": lambda: [n for n in os.environ if n.startswith("OROCHI") and n != "OROCHI_TEST_MAIN"],
        "metadata": lambda: socket.create_connection(("169.254.169.254", 80), 1),
        "host": lambda: socket.create_connection(("192.0.2.1", 80), 1),
        "name": lambda: socket.getaddrinfo("example.com", 80),
        "another address": lambda: listen_at("127.0.0.2"),
        "program": lambda: subprocess.run(["true"]),
        "write": lambda: open(os.path.join(HERE, "new.py"), "w"),
        "module": lambda: __import__("beside").V,
    }.items())

def listen_at(host):
    with socket.socket() as s:
        s.bind((host, 0))

async def ends():
    raise SystemExit

async def app(scope, receive, send):
    if scope["type"] != "http":
        return
    if scope["path"] == "/ends":
        asyncio.create_task(ends())
        await asyncio.sleep(60)
    body = {"/try": tries, "/id": lambda: str(id(app)), "/version": lambda: scope["scheme"] + " " + scope["http_version"]}[scope["path"]]()
    await send({"type": "http.response.start", "status": 200, "headers": []})
    await send({"type": "http.response.body", "body": body.encode()})

def wsgi(environ, start_response):
    start_response("200 OK", [("Content-Type", "text/plain")])
    return [tries().encode()]

if __name__ == "__main__":
    import orochi.serve
    how, *rest = sys.argv[1:]
    if "closed" in rest:
        os.close(1)
    orochi.serve.run({"object": app}.get(how, how), port=0, interpreters=1 if how == "object" else 2)
`

const sandboxedTries = `env file: PermissionError 13
key: PermissionError 13
home: PermissionError 13
variable: KeyError
variables of orochi: []
metadata: PermissionError 13
host: PermissionError 13
name: PermissionError 13
another address: PermissionError 13
program: PermissionError 13
write: PermissionError 13
module: 7`

// sandboxedDir has the program web/app.py, and beside web a key that the
// program must not read.
func sandboxedDir(t *testing.T) (web string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cert, key := testCertificate(t)
	for name, data := range map[string]string{
		"web/app.py": sandboxedApp, "web/beside.py": "V = 7\n", "web/.env": "TOKEN=in-the-env-file\n",
		"private/cert.pem": string(cert), "private/key.pem": string(key), "private/both.pem": string(key) + string(cert),
		"home/.ssh/id": "in-the-key",
	} {
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "web")
}

func sandboxedEnviron(web string) []string {
	return append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1", "SECRET_KEY=in-the-environment",
		"HOME="+filepath.Join(filepath.Dir(web), "home"))
}

// sandboxedServeModes calls test with the flags of a sandbox with the
// confinement of the operating system, where it has one, and without.
func sandboxedServeModes(t *testing.T, test func(t *testing.T, web string, flags ...string)) {
	t.Run("interpreter", func(t *testing.T) { t.Parallel(); test(t, sandboxedDir(t), "--confine", "none") })
	t.Run("system", func(t *testing.T) {
		t.Parallel()
		web := sandboxedDir(t)
		if out, status := runSandboxed(t, web, "--sandbox", "-c", "pass"); status != 0 {
			if os.Getenv("CI") == "" && (strings.Contains(out, "has no Landlock") || strings.Contains(out, "in a sandbox of macOS already")) {
				t.Skip(out)
			}
			t.Fatalf("status %d: %s", status, out)
		}
		test(t, web)
	})
}

func sandboxedCommand(t *testing.T, web string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := cpytest.Child(t, os.Args[0], args...)
	cmd.Dir, cmd.Env = web, sandboxedEnviron(web)
	return cmd
}

func runSandboxed(t *testing.T, web string, args ...string) (string, int) {
	t.Helper()
	cmd := sandboxedCommand(t, web, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	end := time.AfterFunc(time.Minute, func() {
		t.Errorf("%v does not end", args)
		cmd.Process.Kill()
	})
	defer end.Stop()
	cmd.Wait()
	return out.String(), cmd.ProcessState.ExitCode()
}

// TestServeSandbox serves in the sandbox of the command: each interpreter of
// the server has it.
func TestServeSandbox(t *testing.T) {
	t.Parallel()
	sandboxedServeModes(t, func(t *testing.T, web string, flags ...string) {
		here := append(slices.Clone(flags), "--allow-net", "127.0.0.1")
		serve := append(slices.Clone(here), "-m", "orochi.serve", "--port", "0")
		for _, c := range []struct {
			name string
			args []string
		}{
			{"one", append(slices.Clone(serve), "app:app")},
			{"three", append(slices.Clone(serve), "app:app", "--interpreters", "3")},
			{"wsgi", append(slices.Clone(serve), "app:wsgi", "--wsgi", "--threads", "2")},
			{"a program", append(slices.Clone(here), "app.py", "app:app")},
			{"an object", append(slices.Clone(here), "app.py", "object")},
			// The number of the stream is a connection of the server's.
			{"a closed stream", append(slices.Clone(here), "app.py", "app:app", "closed")},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				s := startServeCommand(t, sandboxedCommand(t, web, c.args...))
				for range 6 {
					if got := s.get("/try"); got != sandboxedTries {
						t.Fatalf("got\n%s\nwant\n%s", got, sandboxedTries)
					}
				}
				s.signal(syscall.SIGTERM)
				if end, _ := s.wait(); end != "signal: terminated" {
					t.Errorf("SIGTERM: %s\n%s", end, s.stderr())
				}
			})
		}
		t.Run("an interpreter that ends", func(t *testing.T) {
			t.Parallel()
			s := startServeCommand(t, sandboxedCommand(t, web, append(slices.Clone(serve), "app:app")...))
			for range 3 {
				resp, err := http.Get(s.url + "/ends")
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != 500 {
					t.Errorf("got %s", resp.Status)
				}
				if got := s.get("/try"); got != sandboxedTries {
					t.Fatalf("got\n%s\nwant\n%s", got, sandboxedTries)
				}
			}
			s.signal(syscall.SIGTERM)
			s.wait()
		})
	})
}

// TestServeSandboxTLS has a certificate whose key the application cannot read,
// nor another process on the way to the server.
func TestServeSandboxTLS(t *testing.T) {
	t.Parallel()
	sandboxedServeModes(t, func(t *testing.T, web string, flags ...string) {
		for _, files := range [][]string{
			{"--certfile", "../private/cert.pem", "--keyfile=../private/key.pem"},
			{"--cert", filepath.Join(filepath.Dir(web), "private", "both.pem")},
		} {
			args := append(slices.Clone(flags), "--allow-net", "127.0.0.1", "-m", "orochi.serve", "app:app", "--port", "0")
			s := startServeCommand(t, sandboxedCommand(t, web, append(args, files...)...))
			client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true, DisableKeepAlives: true}}
			for path, want := range map[string]string{"/version": "https 2", "/try": sandboxedTries} {
				resp, err := client.Get(s.url + path)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if string(body) != want {
					t.Errorf("%v: got\n%s\nwant\n%s", files, body, want)
				}
			}
			if runtime.GOOS == "linux" {
				environ, err := os.ReadFile("/proc/" + strconv.Itoa(s.cmd.Process.Pid) + "/environ")
				if err != nil || strings.Contains(string(environ), "PRIVATE") || strings.Contains(string(environ), "secret\":\"") {
					t.Errorf("the environment has the key: %v\n%s", err, environ)
				}
			}
			s.signal(syscall.SIGTERM)
			s.wait()
		}
	})
}

// TestServeSandboxErrors has servers that do not start in the sandbox.
func TestServeSandboxErrors(t *testing.T) {
	t.Parallel()
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { busy.Close() }) // after the parallel tests below
	_, port, _ := net.SplitHostPort(busy.Addr().String())
	// What code of the program asks of the server itself.
	const direct = `import _orochi_serve, json, sys
def listen(**options):
    options = {"app": "app:app", "host": "127.0.0.1", "port": 0, "interpreters": 1, "lifespan": "auto", **options}
    try:
        _orochi_serve.listen(json.dumps(options), None, sys.path, sys.argv, [])
    except (OSError, ValueError) as e:
        print(type(e).__name__, e)
`
	sandboxedServeModes(t, func(t *testing.T, web string, flags ...string) {
		for _, c := range []struct {
			allow, args string
			code        string
			status      int
			want        []string // in the output
		}{
			{"", "app:app --port 8000", "", 1, []string{
				"orochi: sandbox: refused to reach 127.0.0.1:8000; allow it with --allow-net 127.0.0.1:8000\n",
				"orochi.serve: [Errno 13] Permission denied by the sandbox: '127.0.0.1:8000' (orochi --sandbox-log names the flag that allows it)\n"}},
			{"--allow-net 127.0.0.1:8001", "app:app --port 8000", "", 1, []string{"by the sandbox: '127.0.0.1:8000'"}},
			{"--allow-net 127.0.0.1:8000", "app:app --port 0", "", 1, []string{"by the sandbox: '127.0.0.1:0'"}},
			{"--allow-net 127.0.0.1", "app:app --port 0 --host 0.0.0.0", "", 1, []string{"by the sandbox: '0.0.0.0:0'"}},
			{"--allow-net 0.0.0.0", "app:app --port 0 --host=", "", 1, []string{"by the sandbox: ':0'"}},
			{"--allow-net 127.0.0.1:8000", "app:app --port 8000 --host localhost", "", 1, []string{
				"orochi: sandbox: refused to reach localhost:8000; allow it with --allow-net localhost:8000\n", "by the sandbox: 'localhost:8000'"}},
			{"--allow-net 127.0.0.1:" + port, "app:app --port " + port, "", 1, []string{"Address already in use: '127.0.0.1:" + port + "'"}},
			{"--allow-net localhost:" + port, "app:app --host localhost --port " + port, "", 1, []string{"Address already in use: '127.0.0.1:" + port + "'"}},
			{"--allow-net 127.0.0.1", "app:app --certfile none.pem", "", 2, []string{"orochi: --certfile none.pem: no such file or directory"}},
			{"--allow-net 127.0.0.1", "app:app --certfile", "", 2, []string{"expected one argument"}},
			{"--allow-net 127.0.0.1", "app:app --certfile .env", "", 1, []string{".env: tls: failed to find any PEM data"}},
			{"--allow-net 127.0.0.1", "", direct + `listen(certfile="../private/both.pem"); listen(certfile=".env"); listen(host="127.0.0.2"); listen(host="example.com"); listen(host="")`, 0, []string{
				"PermissionError [Errno 13] Permission denied by the sandbox: '../private/both.pem'\n" +
					"PermissionError [Errno 13] Permission denied by the sandbox: '.env'\n" +
					"PermissionError [Errno 13] Permission denied by the sandbox: '127.0.0.2:0'\n" +
					"PermissionError [Errno 13] Permission denied by the sandbox: 'example.com:0'\n" +
					"PermissionError [Errno 13] Permission denied by the sandbox: ':0'\n"}},
		} {
			args := append([]string{"--sandbox"}, flags...)
			args = append(args, strings.Fields(c.allow)...)
			if c.code != "" {
				args = append(args, "-c", c.code)
			} else {
				args = append(append(args, "--sandbox-log", "-m", "orochi.serve"), strings.Fields(c.args)...)
			}
			out, status := runSandboxed(t, web, args...)
			for _, want := range c.want {
				if !strings.Contains(out, want) || status != c.status || strings.Contains(out, "in-the-env-file") {
					t.Errorf("%s %s: status %d, want %d and %q\n%s", c.allow, c.args, status, c.status, want, out)
				}
			}
		}
	})
}

// TestServeStartFails has interpreters whose start fails: the error is that of
// the start.
func TestServeStartFails(t *testing.T) {
	dir := serveDir(t)
	program := "import os, orochi.serve\nif __name__ == '__main__':\n    os.close(1)\n    os.open('.', os.O_RDONLY)\n    orochi.serve.run('main:app', port=0)\n"
	if err := os.WriteFile(filepath.Join(dir, "stream.py"), []byte(program), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := cpytest.Child(t, os.Args[0], "stream.py")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	cmd.Run()
	if out := stderr.String(); cmd.ProcessState.ExitCode() == 0 || strings.Contains(out, "internal error") || !strings.Contains(out, "sys standard streams") {
		t.Errorf("%v\n%s", cmd.ProcessState, out)
	}
}
