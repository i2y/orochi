//go:build !orochi_nobytecode

package stdlib

import "embed"

// bytecode holds bytecode/lib-pyc.zip in release commits, and a README,
// which the pattern needs when the zip is absent.
//
//go:embed all:bytecode
var bytecode embed.FS
