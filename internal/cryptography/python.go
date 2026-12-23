package cryptography

import (
	"embed"
	"io/fs"

	"github.com/i2y/orochi/internal/vm"
)

// pythonFiles are the Python files of the wheel of cryptography 46.0.3 and its
// metadata. The files are verbatim. Left out are the parts whose Rust side is
// not here at all: cryptography.x509, hazmat.asn1 and the modules pkcs7 and
// pkcs12 of hazmat.primitives.serialization. METADATA does not ask for cffi,
// which only the original's module needs. INSTALLER is orochi's, and RECORD
// and WHEEL are left out: no installer put these files where they are, and pip
// must not try to remove them.
//
//go:embed all:python
var pythonFiles embed.FS

func init() {
	files, err := fs.Sub(pythonFiles, "python")
	if err != nil {
		panic("cryptography: " + err.Error())
	}
	vm.AppendEmbeddedPackages("orochi-cryptography", files, "cryptography")
}
