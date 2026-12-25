package stdlib

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"unsafe"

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

// TestEmbeddedData: the bytes of a file of an embed.FS are found without a
// copy, which a change of package embed would end.
func TestEmbeddedData(t *testing.T) {
	const name = "bytecode/README.md"
	want, err := bytecode.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := bytecode.Open(name)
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
	if err := stdlibzip.Write(&b, []stdlibzip.File{{Name: ".p/a.pyc", Data: []byte("stored"), Stored: true}, {Name: ".p/a.py", Data: []byte("deflated")}}); err != nil {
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

// TestOwnsString: the library owns the strings that are parts of its zips, and
// no copy, no string of another zip and no file that is laid over it.
func TestOwnsString(t *testing.T) {
	type library interface {
		ReadString(string) (string, bool)
		OwnsString(string) bool
	}
	const name = "encodings/utf_8.py"
	own := FS.(library)
	s, ok := own.ReadString(name)
	if !ok || !own.OwnsString(s) || !own.OwnsString(s[16:]) || !own.OwnsString(s[len(s)-1:]) {
		t.Error("the library does not own a string that it has returned")
	}
	if own.OwnsString(strings.Clone(s)) || own.OwnsString(libZip+"x") || own.OwnsString("encodings") {
		t.Error("the library owns a string that is not of its memory")
	}
	if !own.OwnsString(libZip) {
		t.Error("the library does not own its zip")
	}
	host, err := OpenZip(strings.Clone(libZip))
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := host.(library).ReadString(name); !ok || host.(library).OwnsString(s) || own.OwnsString(s) {
		t.Error("the zip of a host counts as the library")
	}
	over := overlay{upper: host, lower: FS}
	if s, ok := over.ReadString(name); !ok || over.OwnsString(s) {
		t.Error("a file over the library counts as the library's")
	}
	if !over.OwnsString(s) {
		t.Error("a string of the library is not its own below other files")
	}
}
