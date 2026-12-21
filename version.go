package orochi

import "github.com/i2y/orochi/internal/version"

// Version returns the version of orochi that the program was built with,
// from the build information that the go command records in the program: a
// release such as "v0.10.4", a pseudo-version for a commit between releases,
// or "(devel)" for a build in orochi's own module without version control
// information. When the program's go.mod replaces orochi's module, the
// replacement follows: "v0.10.4 replaced by a directory". The interpreter's
// sys.version names it too, as "3.14.6 (orochi v0.10.4) [Go go1.27.5]".
func Version() string { return version.String() }
