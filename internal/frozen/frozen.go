// Package frozen holds the sources of the modules that orochi freezes,
// where CPython's Python/frozen_modules/ holds their marshaled code: the
// import system's bootstrap (importlib._bootstrap,
// importlib._bootstrap_external, zipimport), the modules of start-up and of
// -m, and the test modules of Tools/build/freeze_modules.py. The files under
// lib/ are CPython 3.14.6's, copied by tools/gen-frozen.sh; lib/LICENSE is
// CPython's license, under which they are distributed.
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
