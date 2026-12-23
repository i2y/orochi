// Package greenlet is the package greenlet 3.5.6 for the interpreters of
// internal/vm: the module greenlet._greenlet, which is
// internal/vm/greenletmodule.go, as a greenlet takes over the state of its
// thread, and the Python files of the package.
package greenlet

import (
	"embed"
	"io/fs"

	"github.com/i2y/orochi/internal/vm"
)

// pythonFiles are the file __init__.py of the wheel of greenlet 3.5.6 and its
// metadata, verbatim. INSTALLER is orochi's, and RECORD and WHEEL are left out:
// no installer put these files where they are, and pip must not try to remove
// them. LICENSE.PSF is left out too, as it is for the C files that switch
// stacks, of which nothing is here.
//
//go:embed all:python
var pythonFiles embed.FS

func init() {
	vm.AppendEmbeddedExtension("greenlet._greenlet", vm.PyInit__greenlet)
	files, err := fs.Sub(pythonFiles, "python")
	if err != nil {
		panic("greenlet: " + err.Error())
	}
	vm.AppendEmbeddedPackages("orochi-greenlet", files, "greenlet")
}
