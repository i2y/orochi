package stdlib

import (
	"io/fs"
	"testing"
	"testing/fstest"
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
