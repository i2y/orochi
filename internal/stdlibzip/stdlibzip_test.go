package stdlibzip

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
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
	if err := Write(&first, files); err != nil {
		t.Fatal(err)
	}
	reversed := make([]File, len(files))
	for i, f := range files {
		reversed[len(files)-1-i] = f
	}
	if err := Write(&second, reversed); err != nil {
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
		if err := Write(&bytes.Buffer{}, bad); err == nil {
			t.Errorf("Write(%v) succeeded", bad)
		}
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
