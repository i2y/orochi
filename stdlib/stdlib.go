// Package stdlib embeds CPython 3.15.3's pure-Python standard library for
// orochi embedders. The files under lib/ are copies of CPython's Lib/ made by
// tools/gen-stdlib.sh, committed so that go get users need neither CPython's
// source tree nor a network fetch; lib/LICENSE is CPython's license, under
// which they are distributed. The package embeds them as lib.zip, deflated,
// which go generate writes from lib/ and which is committed too.
//
// FS may also carry orochi's compiled bytecode, stored uncompressed in
// bytecode/lib-pyc.zip, whose files have the names of the __pycache__
// directories (NAME.orochi-315.pyc). go generate makes it, but it is
// ignored by git and committed only in a release commit: during
// development the importer compiles the embedded sources on first import
// and, when the embedder gives a cache directory, keeps the result there.
// See "Making a release" in docs/go-api.md.
//
//go:generate go run -buildvcs=false ../tools/gen-stdlib-code

package stdlib

import (
	"embed"
	"errors"
	"io"
	"io/fs"
	"reflect"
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

// FS is CPython 3.15.3's pure-Python standard library, rooted as Lib is:
// "os.py", "encodings/__init__.py" and so on. It does not include the test
// suites, idlelib, tkinter or turtledemo. Its one file that is not Python
// is ensurepip's bundled pip wheel, which ensurepip reads as a resource.
var FS fs.FS = newFS()

// newFS returns lib.zip's files, with those of lib-pyc.zip over them when
// the package has it.
func newFS() fs.FS {
	sources, err := openZip(strings.NewReader(libZip), int64(len(libZip)), libZip, true)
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
	pycs, err := openZip(f.(io.ReaderAt), info.Size(), embeddedData(f, info.Size()), true)
	if err != nil {
		panic("stdlib: bytecode/lib-pyc.zip: " + err.Error())
	}
	return overlay{upper: pycs, lower: sources}
}

// embeddedData returns the size bytes of f, a file of an embed.FS, which are
// part of the executable, without a copy, which embed gives no way to do: it
// reads the string that embed's file has in its fields f and data. It returns
// "" when there are no such fields (the caller then reads f at offsets).
func embeddedData(f fs.File, size int64) string {
	v := reflect.ValueOf(f)
	for _, name := range [...]string{"f", "data"} {
		if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return ""
		}
		if v = v.Elem().FieldByName(name); !v.IsValid() {
			return ""
		}
	}
	if v.Kind() != reflect.String || int64(v.Len()) != size {
		return ""
	}
	return v.String()
}
