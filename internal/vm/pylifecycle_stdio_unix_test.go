//go:build darwin || linux

package vm

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// stdioTestEnv is the environment of the standard-stream tests: no
// variables of the locale, because the locale chooses the error handler
// of sys.stdin and sys.stdout (config_get_stdio_errors of initconfig.go:
// surrogateescape in the C and POSIX locales, strict otherwise), and the
// tests compare with CPython's output byte for byte.
func stdioTestEnv() []string {
	return append(withoutLocale(cpytest.Env()), testPythonpathEnv())
}

// TestStdioEmbeddedStreams checks the real _io standard streams over an
// embedded Go reader and writer: their raw stream is orochi's duck-typed
// stdioRawIO, because there is no file descriptor for _io.FileIO.
func TestStdioEmbeddedStreams(t *testing.T) {
	var stdout, stderr bytes.Buffer
	const src = `import io, sys
for stream in (sys.stdin, sys.stdout, sys.stderr):
    raw = stream.buffer.raw
    print(stream.name, type(stream).__name__, type(stream.buffer).__name__, type(raw).__name__,
          isinstance(raw, io.RawIOBase), stream.mode, stream.buffer.mode,
          stream.encoding, stream.errors, stream.line_buffering, stream.write_through,
          raw.readable(), raw.writable(), raw.seekable(), raw.isatty())
print("input", repr(sys.stdin.read()))
try:
    sys.stdout.fileno()
except io.UnsupportedOperation as exc:
    print("fileno", type(exc).__name__, str(exc))
print("buffered", hasattr(sys.stdout.buffer, "raw"), sys.stdout.buffer.readable(), sys.stdout.buffer.writable())
`
	status := py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src},
		strings.NewReader("abc\n"), &stdout, &stderr, stdioTestEnv())
	want := `<stdin> TextIOWrapper BufferedReader stdioRawIO True r rb utf-8 surrogateescape False False True False False False
<stdout> TextIOWrapper BufferedWriter stdioRawIO True w wb utf-8 surrogateescape False False False True False False
<stderr> TextIOWrapper BufferedWriter stdioRawIO True w wb utf-8 backslashreplace True False False True False False
input 'abc\n'
fileno UnsupportedOperation fileno
buffered True False True
`
	if status != 0 || stdout.String() != want || stderr.String() != "" {
		t.Errorf("got status %d, stdout %q, stderr %q; want 0, %q, \"\"", status, stdout.String(), stderr.String(), want)
	}
}

// TestStdioEmbeddedStartupImports checks that embedded streams do not make
// the start-up import io: CPython's start-up without site imports neither
// io nor _collections_abc, and io.RawIOBase knows stdioRawIO once io.py
// registers FileIO.
func TestStdioEmbeddedStartupImports(t *testing.T) {
	var stdout, stderr bytes.Buffer
	const src = `import sys
print('io' in sys.modules, 'abc' in sys.modules, '_collections_abc' in sys.modules)
import io
print(isinstance(sys.stdout.buffer.raw, io.RawIOBase), issubclass(type(sys.stdin.buffer.raw), io.RawIOBase))
`
	status := py_BytesMain([]string{"orochi", "-I", "-S", "-B", "-c", src},
		strings.NewReader(""), &stdout, &stderr, stdioTestEnv())
	const want = "False False False\nTrue True\n"
	if status != 0 || stdout.String() != want || stderr.String() != "" {
		t.Errorf("got status %d, stdout %q, stderr %q; want 0, %q, \"\"", status, stdout.String(), stderr.String(), want)
	}
}

// TestStdioFileStreams checks create_stdio's ordinary path: an *os.File
// becomes io.open(fd, closefd=False), so the binary and raw streams are
// _io.BufferedReader/Writer and _io.FileIO.
func TestStdioFileStreams(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "input")
	if err := os.WriteFile(inputPath, []byte("abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	input, err := os.Open(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := os.Create(filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	errout, err := os.Create(filepath.Join(dir, "errout"))
	if err != nil {
		t.Fatal(err)
	}
	defer errout.Close()

	const src = `import sys
for stream in (sys.stdin, sys.stdout, sys.stderr):
    raw = stream.buffer.raw
    print(stream.name, type(stream).__name__, type(stream.buffer).__name__, type(raw).__name__,
          stream.mode, stream.buffer.mode, raw.closefd, raw.name,
          stream.encoding, stream.errors, stream.line_buffering, stream.write_through,
          raw.readable(), raw.writable(), raw.seekable(), raw.isatty(), raw.fileno() >= 0)
print("input", repr(sys.stdin.read()))
`
	status := py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src},
		input, output, errout, stdioTestEnv())
	if status != 0 {
		t.Fatalf("status %d; stderr file follows", status)
	}
	for _, file := range []*os.File{output, errout} {
		if err := file.Sync(); err != nil {
			t.Fatal(err)
		}
		if _, err := file.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
	}
	outBytes, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	errBytes, err := os.ReadFile(errout.Name())
	if err != nil {
		t.Fatal(err)
	}
	want := `<stdin> TextIOWrapper BufferedReader FileIO r rb False <stdin> utf-8 surrogateescape False False True False True False True
<stdout> TextIOWrapper BufferedWriter FileIO w wb False <stdout> utf-8 surrogateescape False False False True True False True
<stderr> TextIOWrapper BufferedWriter FileIO w wb False <stderr> utf-8 backslashreplace True False False True True False True
input 'abc\n'
`
	if string(outBytes) != want || string(errBytes) != "" {
		t.Errorf("got stdout %q, stderr %q; want %q, \"\"", outBytes, errBytes, want)
	}

	// closefd is false: finalization closing the Python streams does not
	// close the embedding's files.
	if _, err := output.WriteString("still open\n"); err != nil {
		t.Errorf("the stdout file is closed: %v", err)
	}
}

// TestStdioUnbuffered checks that -u uses the raw stream without a
// BufferedWriter and makes the text stream write-through, as CPython's
// create_stdio does.
func TestStdioUnbuffered(t *testing.T) {
	var stdout, stderr bytes.Buffer
	const src = `import sys
print(type(sys.stdout.buffer).__name__, type(sys.stdout.buffer.raw).__name__ if hasattr(sys.stdout.buffer, "raw") else None,
      sys.stdout.write_through, sys.stdout.line_buffering)
print(type(sys.stderr.buffer).__name__, sys.stderr.write_through, sys.stderr.line_buffering)
print(type(sys.stdin.buffer).__name__, sys.stdin.write_through)
`
	status := py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-u", "-c", src},
		strings.NewReader(""), &stdout, &stderr, stdioTestEnv())
	want := "stdioRawIO None True False\nstdioRawIO True False\nBufferedReader True\n"
	if status != 0 || stdout.String() != want || stderr.String() != "" {
		t.Errorf("got status %d, stdout %q, stderr %q; want 0, %q, \"\"", status, stdout.String(), stderr.String(), want)
	}
}

// TestStdioOpen checks that init_set_builtins_open has made builtins.open
// the _io open and that the standard streams coexist with real file I/O.
func TestStdioOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.txt")
	if err := os.WriteFile(path, []byte("héllo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	src := `import _io, sys
print(open is _io.open, type(sys.stdout).__name__)
with open(` + strconvQuote(path) + `, encoding="utf-8") as f:
    print(f.read(), end="")
with open(` + strconvQuote(filepath.Join(dir, "out.txt")) + `, "w", encoding="utf-8") as f:
    f.write("written\n")
`
	status := py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src},
		strings.NewReader(""), &stdout, &stderr, stdioTestEnv())
	if status != 0 || stdout.String() != "True TextIOWrapper\nhéllo\n" || stderr.String() != "" {
		t.Fatalf("got status %d, stdout %q, stderr %q", status, stdout.String(), stderr.String())
	}
	written, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil || string(written) != "written\n" {
		t.Errorf("written file: %q, %v", written, err)
	}
}

// strconvQuote returns a Python string literal of s for the test sources
// (the paths of macOS's temporary directories have no quotes or escapes).
func strconvQuote(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `\'`) + "'"
}
