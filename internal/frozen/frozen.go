// Package frozen holds the sources of the modules that orochi freezes, and
// their marshaled code objects (frozen_code.go), the counterpart of CPython's
// Python/frozen_modules/. The frozen modules are the import system's
// bootstrap (importlib._bootstrap, importlib._bootstrap_external,
// zipimport), the modules of start-up, of the interactive loop and of -m,
// and the test modules of Tools/build/freeze_modules.py. The files under
// lib/ are CPython 3.15.3's, copied by tools/gen-frozen.sh; lib/LICENSE is
// CPython's license, under which they are distributed.
//
// The files under orochi/ are the package orochi, which exists only frozen
// (as __pypy__ exists only in PyPy): orochi.install, the installer of
// pylock.toml files, orochi.sync, which syncs the environment of a uv
// project with it, orochi.bundle, which makes one executable of a program,
// orochi.serve, the web server, and the drivers of
// packages asgi and wsgi are orochi's own code, and orochi/_packaging is
// packaging 26.2 (https://github.com/pypa/packaging, the release that pip
// 26.1.2 vendors), copied unchanged; its licenses are
// orochi/_packaging/LICENSE*.
//
// go generate regenerates frozen_code.go (tools/gen-frozen-code), and with it
// the marshaled bootstrap of the embedded standard-library importer
// (internal/vm/embedded_stdlib_code.go, tools/gen-embedded-bootstrap). Both
// are committed, because go build does not run go generate; a test of
// internal/vm fails, naming this command, when either no longer matches what
// the compiler produces. Run it after every change of the compiler's output
// or of PYC_MAGIC_NUMBER.
//
//go:generate go run -buildvcs=false ../../tools/gen-frozen-code
//go:generate go run -buildvcs=false ../../tools/gen-embedded-bootstrap

package frozen

import (
	"embed"
	"io/fs"
	"strings"
)

// lib holds the sources (all: the names of several start with _).
//
//go:embed all:lib
var lib embed.FS

// own holds the sources of the package orochi.
//
//go:embed all:orochi
var own embed.FS

// Source returns the source of the file path of lib/, such as
// "importlib/_bootstrap.py", or of the package orochi, such as
// "orochi/install.py", and whether there is one.
func Source(path string) ([]byte, bool) {
	fsys, name := locate(path)
	b, err := fsys.ReadFile(name)
	if err != nil {
		return nil, false
	}
	return b, true
}

// Has says whether Source has a source for path, without reading it, which
// copies it.
func Has(path string) bool {
	fsys, name := locate(path)
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}

// locate returns the file system and the name in it of path.
func locate(path string) (embed.FS, string) {
	if strings.HasPrefix(path, "orochi/") {
		return own, path
	}
	return lib, "lib/" + path
}
