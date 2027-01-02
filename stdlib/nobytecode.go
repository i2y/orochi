//go:build orochi_nobytecode

package stdlib

import "embed"

// bytecode is empty: the importer compiles the embedded sources.
var bytecode embed.FS
