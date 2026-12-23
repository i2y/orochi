package asyncpg

import (
	"embed"
	"io/fs"

	"github.com/i2y/orochi/internal/vm"
)

// pythonFiles are the Python files of the wheel of asyncpg 0.32.0, without its
// tests' helpers (asyncpg/_testbase), and its metadata, verbatim but for
// asyncpg/connect_utils.py, whose head says what is changed, and with
// asyncpg/protocol/protocol.py added. INSTALLER is orochi's, and RECORD and
// WHEEL are left out: no installer put these files where they are, and pip must
// not try to remove them.
//
//go:embed all:python
var pythonFiles embed.FS

func init() {
	files, err := fs.Sub(pythonFiles, "python")
	if err != nil {
		panic("asyncpg: " + err.Error())
	}
	vm.AppendEmbeddedPackages("orochi-asyncpg", files, "asyncpg")
}
