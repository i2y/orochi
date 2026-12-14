// Package stdlib embeds CPython 3.14.6's pure-Python standard library for
// orochi embedders. The files under lib/ are copies of CPython's Lib/ made by
// tools/gen-stdlib.sh, committed so that go get users need neither CPython's
// source tree nor a network fetch; lib/LICENSE is CPython's license, under
// which they are distributed.
//
// FS may also carry orochi's compiled bytecode, in the __pycache__
// directories (NAME.orochi-314.pyc). go generate makes it, but it is ignored
// by git and committed only in a release commit: during development the
// importer compiles the embedded sources on first import and, when the
// embedder gives a cache directory, keeps the result there. See "Making a
// release" in docs/go-api.md.
//
//go:generate go run -buildvcs=false ../tools/gen-stdlib-code

package stdlib

import (
	"embed"
	"io/fs"
)

// lib holds the library (all: file and directory names may start with _).
//
//go:embed all:lib
var lib embed.FS

// FS is CPython 3.14.6's pure-Python standard library, rooted as Lib is:
// "os.py", "encodings/__init__.py" and so on. It does not include the test
// suites, idlelib, tkinter, turtledemo or ensurepip's bundled wheels.
var FS fs.FS = func() fs.FS {
	f, err := fs.Sub(lib, "lib")
	if err != nil {
		panic(err)
	}
	return f
}()
