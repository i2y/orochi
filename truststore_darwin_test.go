//go:build !orochi_nossl

package orochi

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// certificateServer answers at the addresses that certificates name for what
// macOS can fetch: the issuer, and whether a certificate is revoked.
type certificateServer struct {
	dir  string        // cpytest.Truststore
	hold chan struct{} // an answer waits until it is closed, if not nil

	mu       sync.Mutex
	requests []string
	came     chan struct{} // gets a value for the first requests
}

func newCertificateServer(t *testing.T, hold chan struct{}) *certificateServer {
	t.Helper()
	s := &certificateServer{hold: hold, came: make(chan struct{}, 100)}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	// The system remembers what it fetched from an address: a new one each time.
	s.dir = cpytest.Truststore(t, srv.URL+"/"+rand.Text())
	return s
}

func (s *certificateServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	_, what, _ := strings.Cut(r.URL.Path[1:], "/")
	what, _, _ = strings.Cut(what, "/")
	s.requests = append(s.requests, what)
	s.mu.Unlock()
	select {
	case s.came <- struct{}{}:
	default:
	}
	if s.hold != nil {
		<-s.hold
	}
	if what == "issuer" {
		if der, err := os.ReadFile(filepath.Join(s.dir, "issuer.der")); err == nil {
			w.Header().Set("Content-Type", "application/pkix-cert")
			w.Write(der)
			return
		}
	}
	w.WriteHeader(http.StatusInternalServerError)
}

// asked returns the requests since the last call, each kind once.
func (s *certificateServer) asked() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var kinds []string
	for _, r := range s.requests {
		if !strings.Contains(strings.Join(kinds, " "), r) {
			kinds = append(kinds, r)
		}
	}
	s.requests = nil
	return strings.Join(kinds, " ")
}

// systemFetches reports whether macOS fetches the issuer that a chain lacks from a
// server on this machine, which truststore on CPython tells. macOS 27 does; on GitHub's
// machines with macOS 26 no request came.
func systemFetches(t *testing.T) bool {
	t.Helper()
	s := newCertificateServer(t, nil)
	out, err := cpytest.Command(t, "-c", "DIR = "+pyStr(s.dir)+truststoreSandboxPrelude+"print(ask('fetch'))").CombinedOutput()
	if err != nil {
		t.Fatalf("CPython: %v\n%s", err, out)
	}
	asked := s.asked()
	switch string(out) + asked {
	case "trusted\nissuer":
		return true
	case "untrusted\n":
		return false
	}
	t.Fatalf("CPython: %s, fetched %q", out, asked)
	return false
}

const truststoreSandboxPrelude = `
import json, ssl, sys
sys.path.insert(0, DIR)
import truststore
from truststore._macos import _verify_peercerts_impl as verify
CHAINS = {k: [bytes.fromhex(c) for c in v] for k, v in json.load(open(DIR + '/chains.json')).items()}
def ask(name, host='good.test', flags=0):
    c = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    c.load_verify_locations(cadata=CHAINS['root'][0])
    c.verify_flags |= flags
    try:
        verify(c, CHAINS[name], host)
    except ssl.SSLCertVerificationError as e:
        # errSecCreateChainFailed, errSecNotTrusted, errSecCertificateExpired, errSecHostNameMismatch
        return {-25318: 'untrusted', -67843: 'untrusted', -67818: 'expired', -67602: 'name'}.get(e.verify_code, e.verify_code)
    except OSError as e:
        return type(e).__name__ + ' ' + str(e.errno)
    return 'trusted'
`

// TestTruststoreFetch checks that the system fetches what a chain lacks for a
// program without a sandbox, as for CPython, and never for one with a sandbox,
// whatever network this allows: the address is in the certificate, and it is
// the system that goes there.
func TestTruststoreFetch(t *testing.T) {
	s := newCertificateServer(t, nil)
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	program := "DIR = " + pyStr(s.dir) + truststoreSandboxPrelude + `
print(ask('good'), ask('good', 'bad.test'), ask('unknown'), ask('expired'), ask('fetch'))
`
	revoked := `print(ask('good', flags=ssl.VERIFY_CRL_CHECK_LEAF), ask('fetch', flags=ssl.VERIFY_CRL_CHECK_CHAIN))
def size(n):
    try:
        return type(sys.modules['truststore._macos']._go.evaluate([bytes(n)], [], None, 0)[0]).__name__
    except OSError as e:
        return e.errno
print(size(1 << 20), size(5 << 20))
`
	for _, c := range []struct {
		name    string
		sandbox *Sandbox
		out     string
	}{
		{"any network", &Sandbox{Net: []string{"0.0.0.0/0", "::/0"}}, "trusted name untrusted expired untrusted\nPermissionError 1 PermissionError 1\nint 1\n"},
		{"another address", &Sandbox{Net: []string{"192.0.2.1:9"}}, "trusted name untrusted expired untrusted\nPermissionError 1 PermissionError 1\nint 1\n"},
		{"no network", &Sandbox{}, strings.Repeat("PermissionError 13 ", 4) + "PermissionError 13\nPermissionError 13 PermissionError 13\n13 13\n"},
	} {
		c.sandbox.Read = []string{s.dir}
		if out := runSandboxed(t, *c.sandbox, nil, nil, program+revoked); out != c.out {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, out, c.out)
		}
		// The confinement by the operating system leaves the answers alone.
		res := execute(t, newChildExecutor(t, ExecOptions{Sandbox: c.sandbox}), program+revoked)
		if res.Stop != StopFinished || res.Stdout != c.out {
			t.Errorf("%s, in a confined child:\n%s\nwant\n%s", c.name, resultJSON(res), c.out)
		}
		if asked := s.asked(); asked != "" {
			t.Errorf("%s: the system fetched %s", c.name, asked)
		}
	}
	// Last, as the system keeps what it fetched.
	want, fetched := "untrusted", ""
	if systemFetches(t) {
		want, fetched = "trusted", "issuer"
	}
	if err := it.Exec(context.Background(), program+"sys.stdout.flush()\n"); err != nil {
		t.Fatal(err)
	}
	if out, asked := it.stdout.String(), s.asked(); out != "trusted name untrusted expired "+want+"\n" || asked != fetched {
		t.Errorf("without a sandbox: %s, fetched %q; on CPython the last chain is %s, fetched %q", out, asked, want, fetched)
	}
}

// TestTruststoreCancel checks that the end of the context ends a Run while the
// system waits for an answer, and that other threads run meanwhile.
func TestTruststoreCancel(t *testing.T) {
	if !systemFetches(t) {
		t.Skip("macOS fetches nothing from this machine, also for CPython")
	}
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	s := newCertificateServer(t, hold)
	t.Cleanup(release) // before the server closes, which waits for its answers
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "DIR = "+pyStr(s.dir)+truststoreSandboxPrelude+"ask('good')"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- it.Exec(ctx, "print(ask('fetch'))") }()
	select {
	case <-s.came:
	case err := <-ran:
		t.Fatalf("the evaluation ended without a fetch: %v", err)
	case <-time.After(hangTime):
		t.Fatal("no fetch")
	}
	// The evaluation holds no lock of the interpreter.
	if err := it.Exec(context.Background(), "x = ask('good')\nassert x == 'trusted', x"); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-ran:
		checkInterrupted(t, err, context.Canceled)
	case <-time.After(hangTime):
		t.Fatal("the Run goes on after the end of its context")
	}
}
