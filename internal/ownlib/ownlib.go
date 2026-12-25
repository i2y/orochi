// Package ownlib tells the file system of package stdlib, which is part of the
// executable, from every other one.
package ownlib

import "io/fs"

// Key is the type of the argument of OwnLibrary. No package of another module can
// name it, so no type of a host's has that method.
type Key struct{}

// Is reports whether files is the standard library of package stdlib itself, not
// one that a host lays over it or around it. Its bytecode was made with the
// executable, so the importer reads it as it reads the frozen modules, without the
// checks that marshal.loads makes for data that can come from anywhere.
func Is(files fs.FS) bool {
	l, ok := files.(interface{ OwnLibrary(Key) bool })
	return ok && l.OwnLibrary(Key{})
}
