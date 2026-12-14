// Package frozen holds the sources of the modules that orochi freezes, and
// their marshaled code objects (frozen_code.go), the counterpart of CPython's
// Python/frozen_modules/. The frozen modules are the import system's
// bootstrap (importlib._bootstrap, importlib._bootstrap_external,
// zipimport), the modules of start-up and of -m, and the test modules of
// Tools/build/freeze_modules.py. The files under lib/ are CPython 3.14.6's,
// copied by tools/gen-frozen.sh; lib/LICENSE is CPython's license, under
// which they are distributed.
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

import "embed"

// lib holds the sources (all: the names of several start with _).
//
//go:embed all:lib
var lib embed.FS

// Source returns the source of the file path of lib/, such as
// "importlib/_bootstrap.py", and whether there is one.
func Source(path string) ([]byte, bool) {
	b, err := lib.ReadFile("lib/" + path)
	if err != nil {
		return nil, false
	}
	return b, true
}
