package pydantic

import (
	"embed"
	"io/fs"

	"github.com/i2y/orochi/internal/vm"
)

// pythonFiles are the Python files of the wheel of pydantic_core 2.50.5 and
// its metadata, verbatim. INSTALLER is orochi's, and RECORD and WHEEL are left
// out: no installer put these files where they are, and pip must not try to
// remove them.
//
//go:embed all:python
var pythonFiles embed.FS

func init() {
	files, err := fs.Sub(pythonFiles, "python")
	if err != nil {
		panic("pydantic: " + err.Error())
	}
	vm.AppendEmbeddedPackages("orochi-packages", files, "pydantic_core")
}
