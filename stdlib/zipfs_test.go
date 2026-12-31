package stdlib

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/i2y/orochi/internal/stdlibzip"
)

// errText describes an error by what a caller can tell of it.
func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	s := fmt.Sprintf("%T %v notexist=%v invalid=%v eof=%v", err, err,
		errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrInvalid), err == io.EOF)
	var pe *fs.PathError
	if errors.As(err, &pe) {
		s += fmt.Sprintf(" op=%q path=%q", pe.Op, pe.Path)
	}
	return s
}

func sameTime(a, b time.Time) bool {
	_, ao := a.Zone()
	_, bo := b.Zone()
	return a.Equal(b) && ao == bo && a.Location().String() == b.Location().String()
}

func compareInfo(t *testing.T, what string, got, want fs.FileInfo) {
	t.Helper()
	if got.Name() != want.Name() || got.Size() != want.Size() || got.Mode() != want.Mode() ||
		got.IsDir() != want.IsDir() || !sameTime(got.ModTime(), want.ModTime()) {
		t.Errorf("%s: info %v, want %v", what, got, want)
		return
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: info string %v, want %v", what, got, want)
	}
	gh, ok1 := got.Sys().(*zip.FileHeader)
	wh, ok2 := want.Sys().(*zip.FileHeader)
	if ok1 != ok2 || got.Sys() != nil && !ok1 {
		t.Errorf("%s: Sys %T, want %T", what, got.Sys(), want.Sys())
		return
	}
	if ok1 {
		g, w := *gh, *wh
		if !sameTime(g.Modified, w.Modified) {
			t.Errorf("%s: header modified %v, want %v", what, g.Modified, w.Modified)
		}
		g.Modified, w.Modified = time.Time{}, time.Time{}
		if len(g.Extra) == 0 && len(w.Extra) == 0 {
			g.Extra, w.Extra = nil, nil
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: header %+v, want %+v", what, g, w)
		}
	}
}

func compareEntry(t *testing.T, what string, got, want fs.DirEntry) {
	t.Helper()
	if got.Name() != want.Name() || got.IsDir() != want.IsDir() || got.Type() != want.Type() {
		t.Errorf("%s: entry %v, want %v", what, got, want)
		return
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: entry string %v, want %v", what, got, want)
	}
	gi, gerr := got.Info()
	wi, werr := want.Info()
	if errText(gerr) != errText(werr) {
		t.Errorf("%s: entry Info error %v, want %v", what, gerr, werr)
		return
	}
	if gerr == nil {
		compareInfo(t, what+" entry info", gi, wi)
	}
}

func compareEntries(t *testing.T, what string, got, want []fs.DirEntry) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d entries, want %d", what, len(got), len(want))
		return
	}
	if (got == nil) != (want == nil) {
		t.Errorf("%s: nil %v, want %v", what, got == nil, want == nil)
	}
	for i := range got {
		compareEntry(t, what+"/"+want[i].Name(), got[i], want[i])
	}
}

// compareName checks that a and b answer alike for name: Open, Stat of the
// file, the paging of a directory, the data of a file.
func compareName(t *testing.T, a, b fs.FS, name string, pages []int) {
	t.Helper()
	af, aerr := a.Open(name)
	bf, berr := b.Open(name)
	if errText(aerr) != errText(berr) {
		t.Errorf("Open(%q): %s, want %s", name, errText(aerr), errText(berr))
		return
	}
	ai, aserr := fs.Stat(a, name)
	bi, bserr := fs.Stat(b, name)
	if errText(aserr) != errText(bserr) {
		t.Errorf("fs.Stat(%q): %s, want %s", name, errText(aserr), errText(bserr))
	}
	if aserr == nil && bserr == nil {
		compareInfo(t, "fs.Stat("+name+")", ai, bi)
	}
	if aerr != nil {
		return
	}
	defer af.Close()
	defer bf.Close()
	afi, err1 := af.Stat()
	bfi, err2 := bf.Stat()
	if errText(err1) != errText(err2) {
		t.Errorf("file Stat(%q): %v, want %v", name, err1, err2)
		return
	}
	compareInfo(t, "Stat of opened "+name, afi, bfi)
	_, aIsDir := af.(fs.ReadDirFile)
	_, bIsDir := bf.(fs.ReadDirFile)
	if aIsDir != bIsDir {
		t.Errorf("%q: ReadDirFile %v, want %v", name, aIsDir, bIsDir)
		return
	}
	if !bfi.IsDir() {
		for _, iface := range []any{(*io.Seeker)(nil), (*io.ReaderAt)(nil), (*io.WriterTo)(nil)} {
			it := reflect.TypeOf(iface).Elem()
			if reflect.TypeOf(af).Implements(it) != reflect.TypeOf(bf).Implements(it) {
				t.Errorf("%q: implements %v differs", name, it)
			}
		}
		adata, aerr := io.ReadAll(af)
		bdata, berr := io.ReadAll(bf)
		if errText(aerr) != errText(berr) || !bytes.Equal(adata, bdata) {
			t.Errorf("%q: read %d bytes, %v; want %d bytes, %v", name, len(adata), aerr, len(bdata), berr)
		}
		n, aerr := af.Read(make([]byte, 4))
		m, berr := bf.Read(make([]byte, 4))
		if n != m || errText(aerr) != errText(berr) {
			t.Errorf("%q: read after the end: %d, %v; want %d, %v", name, n, aerr, m, berr)
		}
		if got, want := bytes.Equal(adata, bdata), true; got != want {
			return
		}
		return
	}
	// A directory.
	_, aerr = af.Read(make([]byte, 1))
	_, berr = bf.Read(make([]byte, 1))
	if errText(aerr) != errText(berr) {
		t.Errorf("%q: Read of a directory: %v, want %v", name, aerr, berr)
	}
	aall, aerr := af.(fs.ReadDirFile).ReadDir(-1)
	ball, berr := bf.(fs.ReadDirFile).ReadDir(-1)
	if errText(aerr) != errText(berr) {
		t.Errorf("%q: ReadDir(-1): %v, want %v", name, aerr, berr)
	}
	compareEntries(t, name+" ReadDir(-1)", aall, ball)
	aall, aerr = af.(fs.ReadDirFile).ReadDir(-1)
	ball, berr = bf.(fs.ReadDirFile).ReadDir(-1)
	if errText(aerr) != errText(berr) || len(aall) != len(ball) || (aall == nil) != (ball == nil) {
		t.Errorf("%q: second ReadDir(-1): %v %v, want %v %v", name, aall, aerr, ball, berr)
	}
	for _, n := range pages {
		ad, _ := a.Open(name)
		bd, _ := b.Open(name)
		for step := 0; step < 1000; step++ {
			ae, aerr := ad.(fs.ReadDirFile).ReadDir(n)
			be, berr := bd.(fs.ReadDirFile).ReadDir(n)
			if errText(aerr) != errText(berr) {
				t.Errorf("%q: ReadDir(%d) step %d: %v, want %v", name, n, step, aerr, berr)
				break
			}
			compareEntries(t, fmt.Sprintf("%s ReadDir(%d) step %d", name, n, step), ae, be)
			if berr != nil || len(be) == 0 {
				break
			}
		}
		ad.Close()
		bd.Close()
	}
}

// compareFS checks that a answers as b does, which is archive/zip's reader,
// for every entry of the zip, for every directory, and for some names that
// are invalid or absent.
func compareFS(t *testing.T, a, b fs.FS) {
	t.Helper()
	names := []string{".", "", "/", "a//b", "../x", "./os.py", "os.py/", "os.py/x", "nonexistent", "json/nonexistent.py",
		"json/", "json", "json/__init__.py/", "json/__init__.py/x", "ensurepip/_bundled", "ensurepip/_bundled/", "__pycache__",
		"__pycache__/", "\\", "a\\b", "os.py\\", " ", "Json", "zzz", "!", "-"}
	var dirs []string
	err := fs.WalkDir(b, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // archive/zip's reader lists a duplicate as an error
		}
		names = append(names, name)
		if d.IsDir() {
			dirs = append(dirs, name)
			if name != "." {
				names = append(names, name+"/")
			}
		} else {
			names = append(names, name+"/")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		pages := []int(nil)
		if len(names) < 200 || name == "." || name == "json" || name == "encodings" {
			pages = []int{0, 1, 3, 1000}
		} else if len(name)%7 == 0 {
			pages = []int{2}
		}
		compareName(t, a, b, name, pages)
	}
	// Walks and globs.
	type item struct {
		name  string
		isDir bool
		typ   fs.FileMode
	}
	walk := func(f fs.FS) (items []item) {
		fs.WalkDir(f, ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				items = append(items, item{name: "error " + err.Error()})
				return nil
			}
			items = append(items, item{name, d.IsDir(), d.Type()})
			return nil
		})
		return
	}
	if aw, bw := walk(a), walk(b); !reflect.DeepEqual(aw, bw) {
		t.Errorf("WalkDir differs: %d items, want %d", len(aw), len(bw))
	}
	for _, pattern := range []string{"ensurepip/_bundled/pip-*.whl", "*.py", "json/*", "*/__init__.py", "[", "*/*/*"} {
		ag, aerr := fs.Glob(a, pattern)
		bg, berr := fs.Glob(b, pattern)
		if errText(aerr) != errText(berr) || !reflect.DeepEqual(ag, bg) {
			t.Errorf("Glob(%q) = %v, %v; want %v, %v", pattern, ag, aerr, bg, berr)
		}
	}
	for _, dir := range dirs {
		ad, aerr := fs.ReadDir(a, dir)
		bd, berr := fs.ReadDir(b, dir)
		if errText(aerr) != errText(berr) {
			t.Errorf("fs.ReadDir(%q): %v, want %v", dir, aerr, berr)
		}
		compareEntries(t, "fs.ReadDir("+dir+")", ad, bd)
	}
}

// compareZip checks the zip of data: that zipFS accepts it, when mustIndex,
// and that openZip's answers are archive/zip's.
func compareZip(t *testing.T, data []byte, whole, mustIndex bool) fs.FS {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var w string
	if whole {
		w = string(data)
	}
	f, err := openZip(bytes.NewReader(data), int64(len(data)), w, false)
	if err != nil {
		t.Fatal(err)
	}
	_, indexed := f.(*zipFS)
	if indexed != mustIndex {
		_, err := newZipFS(bytes.NewReader(data), int64(len(data)), w, false)
		t.Fatalf("indexed %v, want %v (%v)", indexed, mustIndex, err)
	}
	compareFS(t, f, r)
	return f
}

func smallFiles() []stdlibzip.File {
	return []stdlibzip.File{
		{Name: "os.py", Data: []byte("import abc\n")},
		{Name: "json/decoder.py", Data: bytes.Repeat([]byte("decoder = 1\n"), 100)},
		{Name: "LICENSE", Data: []byte("license")},
		{Name: "json/__init__.py", Data: []byte("from .decoder import decoder\n"), Stored: true},
		{Name: "json/__pycache__/__init__.orochi-315.pyc", Data: []byte("pyc"), Stored: true},
		{Name: "encodings/__init__.py", Data: nil},
		{Name: "a/b/c/d/e.py", Data: []byte("deep"), Stored: true},
		{Name: "a/b/c.py", Data: []byte("c")},
		{Name: "a-b/x.py", Data: []byte("x")},
		{Name: "a.b", Data: []byte("x")},
	}
}

func TestZipFSSmall(t *testing.T) {
	var buf bytes.Buffer
	if err := stdlibzip.Write(t.Context(), &buf, smallFiles()); err != nil {
		t.Fatal(err)
	}
	for _, whole := range []bool{false, true} {
		compareZip(t, buf.Bytes(), whole, true)
	}
	if err := testFS(compareZip(t, buf.Bytes(), false, true)); err != nil {
		t.Fatal(err)
	}
}

func testFS(f fs.FS) error {
	return fstest.TestFS(f, "os.py", "json/__init__.py", "json/decoder.py", "a/b/c/d/e.py", "encodings/__init__.py")
}

// TestZipFSChecksum checks that damaged data fails as archive/zip's does.
func TestZipFSChecksum(t *testing.T) {
	var buf bytes.Buffer
	if err := stdlibzip.Write(t.Context(), &buf, smallFiles()); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"decoder = 1", "from .decoder", "deep"} {
		data := bytes.Clone(buf.Bytes())
		i := bytes.Index(data, []byte(needle))
		if i < 0 {
			continue // deflated
		}
		data[i] ^= 0x20
		compareZip(t, data, false, true)
	}
	// Damage in the deflated data, and a damaged local header.
	for _, at := range []int{40, 60, 100, 200} {
		data := bytes.Clone(buf.Bytes())
		data[at] ^= 0x55
		r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		f, err := openZip(bytes.NewReader(data), int64(len(data)), "", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"os.py", "json/decoder.py", "LICENSE", "json/__init__.py"} {
			a, aerr := fs.ReadFile(f, name)
			b, berr := fs.ReadFile(r, name)
			if errText(aerr) != errText(berr) || !bytes.Equal(a, b) {
				t.Errorf("damage at %d, %s: %q %v; want %q %v", at, name, a, aerr, b, berr)
			}
			ai, aerr := fs.Stat(f, name)
			bi, berr := fs.Stat(r, name)
			if errText(aerr) != errText(berr) || (aerr == nil && ai.Size() != bi.Size()) {
				t.Errorf("damage at %d, Stat %s: %v; want %v", at, name, aerr, berr)
			}
		}
	}
}

// TestZipFSFallback checks that a zip that is not of stdlibzip's form is
// read by archive/zip, and answers alike.
func TestZipFSFallback(t *testing.T) {
	build := func(entries func(w *zip.Writer)) []byte {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		entries(w)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	add := func(w *zip.Writer, name string, method uint16, extended bool) {
		h := &zip.FileHeader{Name: name, Method: method}
		if extended {
			h.Modified = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		fw, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "/") {
			fw.Write([]byte("data of " + name))
		}
	}
	for name, data := range map[string][]byte{
		"unsorted": build(func(w *zip.Writer) {
			add(w, "b.py", zip.Deflate, true)
			add(w, "a.py", zip.Deflate, true)
		}),
		"implied directory": build(func(w *zip.Writer) {
			add(w, "d/a.py", zip.Deflate, true)
		}),
		"duplicate": build(func(w *zip.Writer) {
			add(w, "a.py", zip.Store, true)
			add(w, "a.py", zip.Store, true)
		}),
		"file and directory": build(func(w *zip.Writer) {
			add(w, "a", zip.Store, true)
			add(w, "a/", zip.Store, true)
		}),
		"file in a file": build(func(w *zip.Writer) {
			add(w, "a", zip.Store, true)
			add(w, "a/b", zip.Store, true)
		}),
		"backslash": build(func(w *zip.Writer) { add(w, "a\\b.py", zip.Store, true) }),
		"not clean": build(func(w *zip.Writer) { add(w, "a//b.py", zip.Store, true) }),
		"non-ASCII": build(func(w *zip.Writer) { add(w, "é.py", zip.Store, true) }),
		"other method": build(func(w *zip.Writer) {
			add(w, "a.py", zip.Store, true)
			fw, err := w.CreateRaw(&zip.FileHeader{Name: "b.py", Method: 9, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)})
			if err != nil {
				t.Fatal(err)
			}
			fw.Write([]byte("raw"))
		}),
		"comment": build(func(w *zip.Writer) {
			w.SetComment("hello")
			add(w, "a.py", zip.Store, true)
		}),
	} {
		t.Run(name, func(t *testing.T) {
			compareZip(t, data, false, false)
		})
	}
	// A zip without timestamps has no extra fields, and is indexed.
	compareZip(t, build(func(w *zip.Writer) { add(w, "a.py", zip.Deflate, false) }), false, true)
	// An empty zip has no entries, which zipFS answers.
	compareZip(t, build(func(w *zip.Writer) {}), false, true)
}

// TestZipFSLibrary checks lib.zip and, in a release checkout, lib-pyc.zip.
func TestZipFSLibrary(t *testing.T) {
	check := func(t *testing.T, data string, readerAt io.ReaderAt, size int64, whole string) {
		r, err := zip.NewReader(readerAt, size)
		if err != nil {
			t.Fatal(err)
		}
		f, err := openZip(readerAt, size, whole, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := f.(*zipFS); !ok {
			t.Fatalf("%s is read by %T, not zipFS", data, f)
		}
		compareFS(t, f, r)
	}
	t.Run("lib.zip", func(t *testing.T) {
		check(t, "lib.zip", strings.NewReader(libZip), int64(len(libZip)), libZip)
	})
	data, err := os.ReadFile("bytecode/lib-pyc.zip")
	if err != nil {
		t.Skip("no lib-pyc.zip")
	}
	t.Run("lib-pyc.zip", func(t *testing.T) {
		check(t, "lib-pyc.zip", bytes.NewReader(data), int64(len(data)), "")
	})
	t.Run("newFS", func(t *testing.T) {
		// The overlay's Stat answers as Open and Stat do.
		o := newFS()
		for _, name := range []string{"os.py", "__pycache__/os.orochi-315.pyc", "json", ".", "nonexistent", "", "os.py/", "__pycache__"} {
			f, oerr := o.Open(name)
			var want fs.FileInfo
			if oerr == nil {
				want, oerr = f.Stat()
				f.Close()
			}
			got, err := fs.Stat(o, name)
			if errText(err) != errText(oerr) {
				t.Errorf("Stat(%q): %v, want %v", name, err, oerr)
			} else if err == nil {
				compareInfo(t, name, got, want)
			}
		}
	})
}

// TestEmbeddedZipsTrusted checks the zips that FS opens without the checks of
// newZipFS: they pass them, and the index is the same.
func TestEmbeddedZipsTrusted(t *testing.T) {
	zips := map[string]string{"lib.zip": libZip}
	if data, err := bytecode.ReadFile("bytecode/lib-pyc.zip"); err == nil {
		zips["lib-pyc.zip"] = string(data)
	}
	for name, data := range zips {
		checked, err := newZipFS(strings.NewReader(data), int64(len(data)), data, false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		trusted, err := newZipFS(strings.NewReader(data), int64(len(data)), data, true)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if trusted.cd != checked.cd || !slices.Equal(trusted.offs, checked.offs) {
			t.Errorf("%s: the index made without the checks differs", name)
		}
	}
}

// TestEmbeddedKind checks EmbeddedKind against Stat, for every name of FS and
// names that it does not have.
func TestEmbeddedKind(t *testing.T) {
	kinds, ok := FS.(interface{ EmbeddedKind(string) int })
	if !ok {
		t.Fatalf("%T has no EmbeddedKind", FS)
	}
	names := []string{"", ".", "/", "/os.py", "os.py/", "os.pyc", "json/", "json//decoder.py", "../os.py", "nothing", "json/nothing.py", "os.py/x", "a\x00b"}
	if err := fs.WalkDir(FS, ".", func(name string, d fs.DirEntry, err error) error {
		names = append(names, name, name+"x", strings.TrimSuffix(name, "y"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		want := 0
		if info, err := fs.Stat(FS, name); err == nil && info.IsDir() {
			want = 2
		} else if err == nil {
			want = 1
		}
		if got := kinds.EmbeddedKind(name); got != want {
			t.Errorf("EmbeddedKind(%q) = %d, want %d", name, got, want)
		}
	}
}
