package progfiles

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/stdlib"
)

// TestGoPackageVersions checks the version of goPackages.
func TestGoPackageVersions(t *testing.T) {
	repo := filepath.Join("..", "..")
	for name, version := range map[string]string{"pydantic_core": "pydantic/pydanticCoreVersion", "cryptography": "cryptography/packageVersion"} {
		dir, constant, _ := strings.Cut(version, "/")
		data, err := os.ReadFile(filepath.Join(repo, "internal", dir, "module.go"))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, p := range goPackages {
			if p.Name == name {
				found = regexp.MustCompile(constant + ` += "` + regexp.QuoteMeta(p.version) + `"`).Match(data)
			}
		}
		if !found {
			t.Errorf("goPackages has another version of %s than internal/%s", name, dir)
		}
	}
	for _, p := range goPackages {
		if p.Name == "greenlet" || p.Name == "asyncpg" || p.Name == "rpds" {
			info := strings.ReplaceAll(p.distribution(), "-", "_") + "-" + p.version + ".dist-info"
			if _, err := os.Stat(filepath.Join(repo, "internal", p.Name, "python", info)); err != nil {
				t.Error(err)
			}
		}
	}
}

// TestWithBytecode checks that the bytecode of the interpreters that compile at
// the same time is that of one that compiles the files one after the other,
// and that a file that does not compile has none, nor one with a null byte,
// which compile() refuses.
func TestWithBytecode(t *testing.T) {
	at := time.Unix(1700000001, 0)
	files := []stdlibzip.File{
		{Name: "broken.py", Data: []byte("def f(:\n"), ModTime: at},
		{Name: "data.txt", Data: []byte("text"), ModTime: at},
		{Name: "null.py", Data: []byte("x = 1\x00\n"), ModTime: at},
		{Name: "sjis.py", Data: []byte("# coding: shift_jis\ns = '\x93\xfa\x96\x7b'\n"), ModTime: at},
		{Name: "consts.py", Data: []byte("a = ('x y', 'x', 1.5, 10**30, frozenset({'p', 'q', 'r s'}))\nb = 'x y', a in {'p', 'q', 3, 'r s'}\n"), ModTime: at},
	}
	err := fs.WalkDir(stdlib.FS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(name) != ".py" {
			return err
		}
		if testing.Short() && !strings.HasPrefix(name, "json/") && !strings.HasPrefix(name, "asyncio/") {
			return nil
		}
		data, err := fs.ReadFile(stdlib.FS, name)
		files = append(files, stdlibzip.File{Name: name, Data: data, ModTime: at})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := stdlibzip.NewCompiler(stdlib.FS)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	want := make(map[string][]byte)
	for _, f := range files {
		if path.Ext(f.Name) == ".py" {
			if pyc, err := c.Pyc(f.Name, f.Data); err == nil {
				want[stdlibzip.PycName(f.Name)] = pyc
			}
		}
	}
	got, err := WithBytecode(t.Context(), files)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(files)+len(want) || len(want) != len(files)-3 {
		t.Errorf("%d files with the bytecode of %d, want %d", len(got), len(got)-len(files), len(files)-3)
	}
	for i, f := range got {
		if i < len(files) {
			if f.Name != files[i].Name {
				t.Fatalf("file %d is %s, want %s", i, f.Name, files[i].Name)
			}
		} else if !bytes.Equal(f.Data, want[f.Name]) || !f.Stored || !f.ModTime.Equal(at) {
			t.Errorf("%s: %d bytes, stored %v, time %v; want the %d bytes of one interpreter", f.Name, len(f.Data), f.Stored, f.ModTime, len(want[f.Name]))
		}
	}
}

// TestZip checks that two zips of the same files are equal, that data files
// have no bytecode, and what the zip of no files is.
func TestZip(t *testing.T) {
	var files []stdlibzip.File
	for i := range 40 {
		files = append(files, stdlibzip.File{Name: fmt.Sprintf("pkg/m%d.py", i), Data: []byte(strings.Repeat(fmt.Sprintf("def f%d(x): return x, 'a b', {'c', 'd', %d}\n", i, i), 1+i*20))})
	}
	data := []stdlibzip.File{{Name: "scripts/plugin.py", Data: []byte("x = 1\n")}}
	first, err := Zip(t.Context(), files, data)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if again, err := Zip(t.Context(), files, data); err != nil || !bytes.Equal(again, first) {
			t.Fatalf("another zip of the same files has other bytes (%v)", err)
		}
	}
	fsys, err := stdlib.OpenZip(string(first))
	if err != nil {
		t.Fatal(err)
	}
	pycs, _ := fs.Glob(fsys, "*/__pycache__/*")
	if len(pycs) != len(files) || strings.HasPrefix(pycs[len(pycs)-1], "scripts/") {
		t.Errorf("the zip has the bytecode %q", pycs)
	}
	if none, err := Zip(t.Context(), nil, nil); err != nil || len(none) == 0 {
		t.Errorf("the zip of no files: %d bytes, %v", len(none), err)
	}
}
