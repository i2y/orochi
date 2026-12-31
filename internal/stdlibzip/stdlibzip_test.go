package stdlibzip

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// TestWrite checks that Write's zip holds the files, stored or deflated as
// asked, with an entry for every directory in the order archive/zip's
// fs.FS sorts them, and that the same files make the same bytes.
func TestWrite(t *testing.T) {
	files := []File{
		{Name: "os.py", Data: []byte("import abc\n")},
		{Name: "json/decoder.py", Data: []byte(strings.Repeat("decoder = 1\n", 100))},
		{Name: "LICENSE", Data: []byte("license")},
		{Name: "json/__init__.py", Data: []byte("from .decoder import decoder\n"), Stored: true},
		{Name: "json/__pycache__/__init__.orochi-315.pyc", Data: []byte("pyc")},
		{Name: "encodings/__init__.py", Data: nil},
	}
	var first, second bytes.Buffer
	if err := Write(t.Context(), &first, files); err != nil {
		t.Fatal(err)
	}
	reversed := make([]File, len(files))
	for i, f := range files {
		reversed[len(files)-1-i] = f
	}
	if err := Write(t.Context(), &second, reversed); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("the same files in another order make another zip")
	}
	r, err := zip.NewReader(bytes.NewReader(first.Bytes()), int64(first.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
		if !f.Modified.Equal(modTime) {
			t.Errorf("%s: modified %v, want %v", f.Name, f.Modified, modTime)
		}
		stored := strings.HasSuffix(f.Name, "/") || f.Name == "json/__init__.py"
		if want := map[bool]uint16{true: zip.Store, false: zip.Deflate}[stored]; f.Method != want {
			t.Errorf("%s: method %d, want %d", f.Name, f.Method, want)
		}
	}
	want := "LICENSE encodings/ json/ os.py encodings/__init__.py json/__init__.py json/__pycache__/ json/decoder.py json/__pycache__/__init__.orochi-315.pyc"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("entries\n%s\nwant\n%s", got, want)
	}
	if err := fstest.TestFS(r, "LICENSE", "os.py", "json/__init__.py", "json/decoder.py", "encodings/__init__.py",
		"json/__pycache__/__init__.orochi-315.pyc"); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := fs.ReadFile(r, f.Name)
		if err != nil || !bytes.Equal(data, f.Data) {
			t.Errorf("%s: %q, %v; want %q", f.Name, data, err, f.Data)
		}
	}
	for _, bad := range [][]File{
		{{Name: "a.py"}, {Name: "a.py"}},
		{{Name: "a"}, {Name: "a/b.py"}},
		{{Name: "/a.py"}},
		{{Name: "../a.py"}},
	} {
		if err := Write(t.Context(), &bytes.Buffer{}, bad); err == nil {
			t.Errorf("Write(%v) succeeded", bad)
		}
	}
}

// serialWrite is Write without its goroutines: the zip whose bytes Write makes.
func serialWrite(t *testing.T, files []File) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestCompression)
	})
	for _, f := range files {
		header := &zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.zipTime()}
		header.SetMode(0o644)
		if f.Stored {
			header.Method = zip.Store
		}
		if strings.HasSuffix(f.Name, "/") {
			header.Method = zip.Store
			header.SetMode(fs.ModeDir | 0o755)
		}
		fw, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(f.Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestWriteParallel checks that the data that several goroutines deflate gives
// the bytes that a zip.Writer writes when it deflates one file after the other.
func TestWriteParallel(t *testing.T) {
	at := time.Date(2026, time.December, 31, 10, 20, 31, 0, time.UTC)
	entries := []File{{Name: "a/", ModTime: at}, {Name: "b/", ModTime: at}, {Name: "empty"}}
	for i := range 50 {
		entries = append(entries, File{Name: fmt.Sprintf("a/%02d.py", i), Data: []byte(strings.Repeat(fmt.Sprintf("x%d = %d\n", i, i*i), i*i)), ModTime: at})
	}
	entries = append(entries, File{Name: "b/stored", Data: []byte("stored stored stored"), Stored: true, ModTime: at})
	var files []File
	for _, f := range entries {
		if !strings.HasSuffix(f.Name, "/") {
			files = append(files, f)
		}
	}
	var got bytes.Buffer
	if err := Write(t.Context(), &got, files); err != nil {
		t.Fatal(err)
	}
	if want := serialWrite(t, entries); !bytes.Equal(got.Bytes(), want) {
		t.Errorf("Write wrote %d bytes that are not the %d bytes of a zip.Writer", got.Len(), len(want))
	}
}

func TestPycName(t *testing.T) {
	for name, want := range map[string]string{
		"os.py":              "__pycache__/os.orochi-315.pyc",
		"json/__init__.py":   "json/__pycache__/__init__.orochi-315.pyc",
		"email/mime/text.py": "email/mime/__pycache__/text.orochi-315.pyc",
	} {
		if got := PycName(name); got != want {
			t.Errorf("PycName(%q) = %q, want %q", name, got, want)
		}
	}
}
