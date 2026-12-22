package installer_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi"
	_ "github.com/i2y/orochi/internal/installer" // _orochi_install
)

// TestInstallInInterpreters runs orochi.install in several interpreters at
// once, each with its own GIL, on a wheel of standard-library sources: the
// downloads, unpacking and the compiling without the GIL of each run go on
// together, and every run writes the same pyc files. Under -race it finds
// state that the runs share.
func TestInstallInInterpreters(t *testing.T) {
	// The tree of third_party/cpython-src is the one being ported to, which
	// the runtime does not yet start with; boot with the embedded library.
	// The email sources the wheel packs are read from the tree itself.
	lib, err := filepath.Abs(filepath.Join("..", "..", "stdlib", "lib"))
	if err != nil {
		t.Fatal(err)
	}
	sources, _ := filepath.Glob(filepath.Join("..", "..", "third_party", "cpython-src", "Lib", "email", "*.py"))
	if len(sources) < 10 {
		t.Skip("third_party/cpython-src is not fetched")
	}
	dir := t.TempDir()
	wheel := filepath.Join(dir, "mail-1.0-py3-none-any.whl")
	writeWheel(t, wheel, sources)
	data, _ := os.ReadFile(wheel)
	sum := sha256.Sum256(data)
	lock := filepath.Join(dir, "pylock.toml")
	os.WriteFile(lock, []byte(fmt.Sprintf("lock-version = \"1.0\"\ncreated-by = \"test\"\n\n[[packages]]\nname = \"mail\"\nversion = \"1.0\"\n"+
		"wheels = [{ path = %q, hashes = { sha256 = %q } }]\n", filepath.Base(wheel), hex.EncodeToString(sum[:]))), 0o644)

	const n = 3
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out bytes.Buffer
			interp, err := orochi.New(orochi.Options{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Path: []string{lib}})
			if err != nil {
				errs[i] = err
				return
			}
			defer interp.Close()
			target := filepath.Join(dir, fmt.Sprint("t", i))
			// An interpreter of the Go API may not know its executable
			// (sys.executable is empty on Linux), which the shebangs need.
			src := fmt.Sprintf("import sys\nsys.executable = sys.executable or '/usr/bin/python3'\nfrom orochi.install import main\nassert main(['-q', '--no-cache', '--target', %q, %q]) == 0\n", target, lock)
			if err := interp.Exec(context.Background(), src); err != nil {
				errs[i] = fmt.Errorf("%v\n%s", err, out.String())
			}
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("interpreter %d: %v", i, err)
		}
	}
	// The pyc files of the runs are equal after their headers, which hold
	// the modification time of each run's source, but for the name of the
	// target in co_filename (of the same length).
	pycs := func(target string) map[string]string {
		m := map[string]string{}
		filepath.Walk(target, func(p string, info os.FileInfo, err error) error {
			if err == nil && strings.HasSuffix(p, ".pyc") {
				data, _ := os.ReadFile(p)
				rel, _ := filepath.Rel(target, p)
				m[rel] = strings.ReplaceAll(string(data[16:]), target, "TARGET")
			}
			return nil
		})
		return m
	}
	first := pycs(filepath.Join(dir, "t0"))
	if len(first) != len(sources) {
		t.Fatalf("%d pyc files for %d sources", len(first), len(sources))
	}
	for i := 1; i < n; i++ {
		other := pycs(filepath.Join(dir, fmt.Sprint("t", i)))
		var differ []string
		for k, v := range first {
			if other[k] != v {
				differ = append(differ, k)
			}
		}
		sort.Strings(differ)
		if len(differ) > 0 {
			t.Errorf("the pyc files of interpreter %d differ from those of interpreter 0: %v", i, differ)
		}
	}
}

// writeWheel writes a wheel of the package mail with the sources.
func writeWheel(t *testing.T, path string, sources []string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var record strings.Builder
	add := func(name string, data []byte) {
		w, _ := zw.Create(name)
		w.Write(data)
		h := sha256.Sum256(data)
		fmt.Fprintf(&record, "%s,sha256=%s,%d\n", name, base64.RawURLEncoding.EncodeToString(h[:]), len(data))
	}
	for _, s := range sources {
		data, err := os.ReadFile(s)
		if err != nil {
			t.Fatal(err)
		}
		add("mail/"+filepath.Base(s), data)
	}
	add("mail-1.0.dist-info/METADATA", []byte("Metadata-Version: 2.1\nName: mail\nVersion: 1.0\n"))
	add("mail-1.0.dist-info/WHEEL", []byte("Wheel-Version: 1.0\nRoot-Is-Purelib: true\nTag: py3-none-any\n"))
	record.WriteString("mail-1.0.dist-info/RECORD,,\n")
	w, _ := zw.Create("mail-1.0.dist-info/RECORD")
	w.Write([]byte(record.String()))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
