// Package stdlib embeds CPython 3.14.6's pure-Python standard library for
// orochi embedders. The files under lib/ are copies of CPython's Lib/ made by
// tools/gen-stdlib.sh, committed so that go get users need neither CPython's
// source tree nor a network fetch; lib/LICENSE is CPython's license, under
// which they are distributed. The package embeds them as lib.zip, deflated,
// which go generate writes from lib/ and which is committed too.
//
// FS may also carry orochi's compiled bytecode, stored uncompressed in
// bytecode/lib-pyc.zip, whose files have the names of the __pycache__
// directories (NAME.orochi-314.pyc). go generate makes it, but it is
// ignored by git and committed only in a release commit: during
// development the importer compiles the embedded sources on first import
// and, when the embedder gives a cache directory, keeps the result there.
// See "Making a release" in docs/go-api.md.
//
//go:generate go run -buildvcs=false ../tools/gen-stdlib-code

package stdlib

import (
	"archive/zip"
	"embed"
	"errors"
	"io"
	"io/fs"
	"strings"
)

// libZip is lib.zip, the Python sources of lib/, ensurepip's pip wheel and
// the LICENSE.
//
//go:embed lib.zip
var libZip string

// bytecode holds bytecode/lib-pyc.zip in release commits, and a README,
// which the pattern needs when the zip is absent.
//
//go:embed all:bytecode
var bytecode embed.FS

// FS is CPython 3.14.6's pure-Python standard library, rooted as Lib is:
// "os.py", "encodings/__init__.py" and so on. It does not include the test
// suites, idlelib, tkinter or turtledemo. Its one file that is not Python
// is ensurepip's bundled pip wheel, which ensurepip reads as a resource.
var FS fs.FS = newFS()

// newFS returns lib.zip's files, with those of lib-pyc.zip over them when
// the package has it.
func newFS() fs.FS {
	sources, err := zip.NewReader(strings.NewReader(libZip), int64(len(libZip)))
	if err != nil {
		panic("stdlib: lib.zip: " + err.Error())
	}
	f, err := bytecode.Open("bytecode/lib-pyc.zip")
	if errors.Is(err, fs.ErrNotExist) {
		return sources
	}
	if err != nil {
		panic("stdlib: " + err.Error())
	}
	info, err := f.Stat()
	if err != nil {
		panic("stdlib: " + err.Error())
	}
	// The files of an embed.FS read at an offset without a copy.
	pycs, err := zip.NewReader(f.(io.ReaderAt), info.Size())
	if err != nil {
		panic("stdlib: bytecode/lib-pyc.zip: " + err.Error())
	}
	return overlay{upper: pycs, lower: sources}
}
