//go:build darwin || linux

package main

import (
	"crypto/tls"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestBundleSandboxTLS makes executables of orochi.serve that run in the
// sandbox. The server has its certificate from the command line of the
// executable, or from that of orochi.bundle, and the application cannot read
// the key.
func TestBundleSandboxTLS(t *testing.T) {
	t.Parallel()
	const app = `
async def app(scope, receive, send):
    if scope["type"] != "http":
        return
    try:
        seen = open("../private/key.pem").read()
    except OSError as e:
        seen = type(e).__name__
    await send({"type": "http.response.start", "status": 200, "headers": []})
    await send({"type": "http.response.body", "body": f"{scope['scheme']} {scope['http_version']} {seen}".encode()})
`
	sandboxedServeModes(t, func(t *testing.T, web string, flags ...string) {
		if err := os.WriteFile(filepath.Join(web, "secure.py"), []byte(app), 0o644); err != nil {
			t.Fatal(err)
		}
		cert := []string{"--certfile", "../private/cert.pem", "--keyfile=../private/key.pem"}
		for i, inside := range []bool{false, true} {
			exe := filepath.Join(web, []string{"outside", "inside"}[i])
			args := append([]string{"-m", "orochi.bundle", "-o", exe, "--allow-net", "127.0.0.1"}, flags...)
			args = append(args, "-m", "orochi.serve", "secure:app", "--port", "0")
			outside := slices.Clone(cert)
			if inside {
				args, outside = append(args, cert...), nil
			}
			if out, status := runSandboxed(t, web, args...); status != 0 {
				t.Fatalf("orochi.bundle: status %d, %s", status, out)
			}
			cmd := cpytest.Child(t, exe, outside...)
			cmd.Dir, cmd.Env = web, sandboxedEnviron(web)
			s := startServeCommand(t, cmd)
			client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true, DisableKeepAlives: true}}
			resp, err := client.Get(s.url)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if want := "https 2 PermissionError"; string(body) != want {
				t.Errorf("the certificate inside %v: got %q, want %q", inside, body, want)
			}
			s.signal(syscall.SIGTERM)
			if end, _ := s.wait(); end != "signal: terminated" {
				t.Errorf("SIGTERM: %s\n%s", end, s.stderr())
			}
		}
	})
}
