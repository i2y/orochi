package stdlib

import (
	"bytes"
	"embed"
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
	"unsafe"

	"github.com/i2y/orochi/internal/ownlib"
	"github.com/i2y/orochi/internal/stdlibzip"
)

// TestReadString: the string of a stored file is what fs.ReadFile reads; a
// deflated file, a directory and a missing name have none.
func TestReadString(t *testing.T) {
	r, ok := FS.(interface{ ReadString(string) (string, bool) })
	if !ok {
		t.Fatalf("the library's file system, %T, has no ReadString", FS)
	}
	n := 0
	err := fs.WalkDir(FS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		s, ok := r.ReadString(name)
		if d.IsDir() {
			if ok {
				t.Errorf("%s: a directory has a string", name)
			}
			return nil
		}
		if !ok {
			return nil
		}
		n++
		data, err := fs.ReadFile(FS, name)
		if err != nil || string(data) != s {
			t.Errorf("%s: the string is not the file's data (%v)", name, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 4 {
		t.Errorf("%d files have a string, want the stored ones", n)
	}
	for _, name := range []string{"", ".", "/os.py", "nothing.py", "encodings"} {
		if _, ok := r.ReadString(name); ok {
			t.Errorf("%q has a string", name)
		}
	}
}

// TestOverlayReadString: a file of the upper layer that has no string hides
// the lower layer's.
func TestOverlayReadString(t *testing.T) {
	o := overlay{upper: fstest.MapFS{"encodings/utf_8.py": {Data: []byte("upper")}}, lower: FS}
	if s, ok := o.ReadString("encodings/utf_8.py"); ok {
		t.Errorf("the string of a file of the lower layer: %.20q", s)
	}
	if _, ok := o.ReadString("encodings/aliases.py"); !ok {
		t.Error("no string of a file that only the lower layer has")
	}
}

//go:embed bytecode/README.md
var embeddedReadme embed.FS

// TestEmbeddedData: the bytes of a file of an embed.FS are found without a
// copy, which a change of package embed would end.
func TestEmbeddedData(t *testing.T) {
	const name = "bytecode/README.md"
	want, err := embeddedReadme.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := embeddedReadme.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	if got := embeddedData(f, int64(len(want))); got != string(want) {
		t.Errorf("embeddedData gives %d bytes, want %d", len(got), len(want))
	}
	if got := embeddedData(f, 1); got != "" {
		t.Errorf("embeddedData with another size gives %d bytes", len(got))
	}
	m, err := fstest.MapFS{"x": {Data: []byte("x")}}.Open("x")
	if err != nil {
		t.Fatal(err)
	}
	if got := embeddedData(m, 1); got != "" {
		t.Errorf("embeddedData of another file system gives %q", got)
	}
}

// TestOpenZip: the string of a stored file is a part of the zip, not a copy.
func TestOpenZip(t *testing.T) {
	var b bytes.Buffer
	if err := stdlibzip.Write(t.Context(), &b, []stdlibzip.File{{Name: ".p/a.pyc", Data: []byte("stored"), Stored: true}, {Name: ".p/a.py", Data: []byte("deflated")}}); err != nil {
		t.Fatal(err)
	}
	data := b.String()
	f, err := OpenZip(data)
	if err != nil {
		t.Fatal(err)
	}
	r := f.(interface{ ReadString(string) (string, bool) })
	s, ok := r.ReadString(".p/a.pyc")
	if !ok || s != "stored" {
		t.Fatalf("the string of the stored file: %q, %v", s, ok)
	}
	if off := uintptr(unsafe.Pointer(unsafe.StringData(s))) - uintptr(unsafe.Pointer(unsafe.StringData(data))); off >= uintptr(len(data)) {
		t.Error("the string is a copy")
	}
	if _, ok := r.ReadString(".p/a.py"); ok {
		t.Error("the deflated file has a string")
	}
	if got, err := fs.ReadFile(f, ".p/a.py"); err != nil || string(got) != "deflated" {
		t.Errorf("the deflated file: %q, %v", got, err)
	}
	if _, err := OpenZip("no zip"); err == nil {
		t.Error("no error for data that is not a zip")
	}
}

// TestOwnLibrary: FS is the library that is part of the executable, and neither a zip
// that a host opens, nor a file system over it or around it, is.
func TestOwnLibrary(t *testing.T) {
	if !ownlib.Is(FS) {
		t.Errorf("%T is not the library", FS)
	}
	host, err := OpenZip(libZip)
	if err != nil {
		t.Fatal(err)
	}
	for what, files := range map[string]fs.FS{
		"no file system":           nil,
		"a zip of a host's":        host,
		"a zip over the library":   overlay{upper: host, lower: FS},
		"the library over a zip":   overlay{upper: FS, lower: host},
		"a struct of the library":  struct{ fs.FS }{FS},
		"a file system in a map":   fstest.MapFS{},
		"a directory of a machine": os.DirFS("lib"),
	} {
		if ownlib.Is(files) {
			t.Errorf("%s is the library", what)
		}
	}
	if !ownlib.Is(overlay{upper: FS, lower: FS}) {
		t.Error("two zips of the package, one over the other, are not the library")
	}
}
