package cryptography_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi"
	_ "github.com/i2y/orochi/cryptography"
	"github.com/i2y/orochi/stdlib"
)

// cacheDir keeps the compiled standard library for the interpreters of the
// tests.
var cacheDir string

func TestMain(m *testing.M) {
	cacheDir, _ = os.MkdirTemp("", "orochi-cryptography-")
	status := m.Run()
	os.RemoveAll(cacheDir)
	os.Exit(status)
}

func open(t *testing.T) (*orochi.Interpreter, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, StdlibCacheDir: cacheDir, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatal(err)
	}
	return it, &out
}

const roundTrip = `
from cryptography.hazmat.primitives import hashes, serialization as S
from cryptography.hazmat.primitives.asymmetric import padding, rsa
def pss(h): return padding.PSS(padding.MGF1(h), 20)
def oaep(h): return padding.OAEP(padding.MGF1(h), h, None)
h = hashes.SHA256()
key = rsa.generate_private_key(65537, 1024)
def check():
    for p in (padding.PKCS1v15(), pss(h)):
        key.public_key().verify(key.sign(b'message', p, h), b'message', p, h)
    for p in (padding.PKCS1v15(), oaep(h)):
        assert key.decrypt(key.public_key().encrypt(b'message', p), p) == b'message'
    for pw in (S.NoEncryption(), S.BestAvailableEncryption(b'pw')):
        data = key.private_bytes(S.Encoding.PEM, S.PrivateFormat.PKCS8, pw)
        assert S.load_pem_private_key(data, getattr(pw, 'password', None)).private_numbers() == key.private_numbers()
check()
`

// TestParallel uses the module in several interpreters at once, and in threads
// of each.
func TestParallel(t *testing.T) {
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			it, out := open(t)
			defer it.Close()
			err := it.Exec(context.Background(), roundTrip+`
import concurrent.futures as c
with c.ThreadPoolExecutor(4) as pool:
    for f in [pool.submit(check) for _ in range(12)]:
        f.result()
`)
			if err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
	wg.Wait()
}

// TestWheelFiles checks an interpreter whose path has the files of the wheel
// for CPython: its Python files run, and the extension module, beside which the
// wheel has a folder of stubs with the same name, is the one in Go.
func TestWheelFiles(t *testing.T) {
	site := t.TempDir()
	if err := os.CopyFS(site, os.DirFS(filepath.Join("..", "internal", "cryptography", "python"))); err != nil {
		t.Fatal(err)
	}
	bindings := filepath.Join(site, "cryptography", "hazmat", "bindings")
	if err := os.WriteFile(filepath.Join(bindings, "_rust.abi3.so"), []byte("machine code"), 0o644); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(bindings, "_rust")); err != nil || !info.IsDir() {
		t.Fatalf("no folder of stubs: %v", err)
	}
	var out bytes.Buffer
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, StdlibCacheDir: cacheDir, Path: []string{site}, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	if err := it.Exec(context.Background(), roundTrip+`
import cryptography, sys
from cryptography.hazmat.bindings import _rust
check()
print(cryptography.__file__.startswith(sys.path[0]) or cryptography.__file__, _rust, flush=True)
`); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	if got, want := out.String(), "True <module 'cryptography.hazmat.bindings._rust' (embedded)>\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestStop ends the context in the middle of calls that take long: the Run
// ends soon, and the interpreter works afterwards.
func TestStop(t *testing.T) {
	it, out := open(t)
	defer it.Close()
	setup := roundTrip + `
import sys
data = key.private_bytes(S.Encoding.DER, S.PrivateFormat.PKCS8, S.BestAvailableEncryption(b'pw'))
i = data.index(b'\x02\x02\x08\x00')
slow = data[:i] + b'\x02\x02\x7f\xff' + data[i + 4:]
xof = hashes.XOFHash(hashes.SHAKE128(sys.maxsize))
`
	if err := it.Exec(context.Background(), setup); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, src := range []string{
		"while True: rsa.generate_private_key(65537, 8192)",
		`
while True:
    try: S.load_der_private_key(slow, b'bad')
    except ValueError: pass`,
		"while True: xof.squeeze(300_000_000)",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		start := time.Now()
		err := it.Exec(ctx, src)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", src, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: ended after %v", src, d)
		}
		if err := it.Exec(context.Background(), "check()"); err != nil {
			t.Errorf("after %s: %v\n%s", src, err, out)
		}
	}
}
