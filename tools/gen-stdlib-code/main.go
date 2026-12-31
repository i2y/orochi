// Command gen-stdlib-code writes the zip files that package stdlib embeds,
// from stdlib/lib, the copy of CPython's Lib that tools/gen-stdlib.sh
// makes:
//
//   - stdlib/lib.zip holds the Python sources and CPython's LICENSE. It is
//     committed.
//   - stdlib/bytecode/lib-pyc.zip holds their unchecked hash-based pyc files
//     (PEP 552), named as the importer looks for them at optimization level
//     0, such as json/__pycache__/__init__.orochi-315.pyc. The bytecode is
//     orochi's, so the cache tag is orochi-315 rather than CPython's. git
//     ignores the file: only a release commit adds it (docs/go-api.md,
//     "Making a release").
//
// The sources are deflated at the best compression (internal/stdlibzip),
// except those of the modules that orochi -c pass imports, the encodings
// package, encodings.aliases, encodings.utf_8 and linecache: start-up was
// slower with the library zipped (16.9 to 18.3 ms for orochi -I -S -c pass,
// darwin/arm64, 2026-12-16), so these are stored uncompressed and start-up
// copies them instead of inflating them. The pyc files are all stored
// uncompressed: deflated, they took 6.9 MB less in the binary, but
// compress/flate inflates them at about 240 MB/s, which made import asyncio
// about a third slower with an empty cache. The same files make the same
// zip with the same Go version. go generate ./stdlib runs the command; with
// -pyc=false it writes lib.zip alone, as tools/gen-stdlib.sh does after it
// copies a new Lib.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/stdlibzip"
)

// startup holds the files of the modules that orochi -c pass imports from
// the library, with or without -I and -S: their sources are stored
// uncompressed, as all the pyc files are.
var startup = map[string]bool{
	"encodings/__init__.py": true,
	"encodings/aliases.py":  true,
	"encodings/utf_8.py":    true,
	"linecache.py":          true,
}

func repositoryRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if st, err := os.Stat(filepath.Join(dir, "third_party", "cpython-src", "Lib")); err == nil && st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("third_party/cpython-src/Lib not found above the working directory")
		}
		dir = parent
	}
}

// pipWheel reports whether rel is ensurepip's bundled pip wheel, the one
// file of lib/ that is not Python: it is stored in lib.zip and never compiled.
func pipWheel(rel string) bool {
	return strings.HasPrefix(rel, "ensurepip/_bundled/pip-") && strings.HasSuffix(rel, ".whl")
}

// librarySources returns the files of lib that lib.zip holds, the Python
// sources, the pip wheel and LICENSE, sorted by their slash-separated names. They are the
// files that tools/gen-stdlib.sh copies; __pycache__ directories, which an
// earlier layout of the package had, are skipped.
func librarySources(lib string) ([]stdlibzip.File, error) {
	var files []stdlibzip.File
	err := filepath.WalkDir(lib, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(lib, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !strings.HasSuffix(rel, ".py") && !pipWheel(rel) && rel != "LICENSE" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, stdlibzip.File{Name: rel, Data: data, Stored: startup[rel]})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, err
}

// compile compiles the Python sources of files into pyc files, in an
// interpreter whose standard library is CPython's Lib under root.
func compile(root string, files []stdlibzip.File) ([]stdlibzip.File, error) {
	compiler, err := stdlibzip.NewCompiler(os.DirFS(filepath.Join(root, "third_party", "cpython-src", "Lib")))
	if err != nil {
		return nil, err
	}
	defer compiler.Close()
	var pycs []stdlibzip.File
	for _, f := range files {
		if !strings.HasSuffix(f.Name, ".py") {
			continue
		}
		data, err := compiler.Pyc(f.Name, f.Data)
		if err != nil {
			return nil, err
		}
		pycs = append(pycs, stdlibzip.File{Name: stdlibzip.PycName(f.Name), Data: data, Stored: true})
	}
	return pycs, nil
}

// writeZip writes files as the zip name, through a temporary file in the
// same directory.
func writeZip(name string, files []stdlibzip.File) error {
	var buf bytes.Buffer
	if err := stdlibzip.Write(context.Background(), &buf, files); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), ".tmp-"+filepath.Base(name)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}

func main() {
	pyc := flag.Bool("pyc", true, "also write stdlib/bytecode/lib-pyc.zip, the compiled bytecode")
	flag.Parse()
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "gen-stdlib-code: "+format+"\n", args...)
		os.Exit(1)
	}
	root, err := repositoryRoot()
	if err != nil {
		fail("%v", err)
	}
	lib := filepath.Join(root, "stdlib", "lib")
	files, err := librarySources(lib)
	if err != nil {
		fail("reading %s: %v", lib, err)
	}
	sources := 0
	for _, f := range files {
		if strings.HasSuffix(f.Name, ".py") {
			sources++
		}
	}
	if sources == 0 {
		fail("no Python files in %s", lib)
	}
	if err := writeZip(filepath.Join(root, "stdlib", "lib.zip"), files); err != nil {
		fail("writing stdlib/lib.zip: %v", err)
	}
	fmt.Printf("wrote stdlib/lib.zip: %d Python files, the pip wheel and LICENSE\n", sources)
	if !*pyc {
		return
	}
	pycs, err := compile(root, files)
	if err != nil {
		fail("%v", err)
	}
	if err := writeZip(filepath.Join(root, "stdlib", "bytecode", "lib-pyc.zip"), pycs); err != nil {
		fail("writing stdlib/bytecode/lib-pyc.zip: %v", err)
	}
	fmt.Printf("wrote stdlib/bytecode/lib-pyc.zip: %d pyc files\n", len(pycs))
}
