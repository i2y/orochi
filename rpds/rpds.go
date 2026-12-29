// Package rpds adds rpds-py, the persistent collections that jsonschema and
// referencing are built on, to the interpreters of a Go program that embeds
// orochi. Import it for its effect:
//
//	import _ "github.com/i2y/orochi/rpds"
//
// Every interpreter that the program opens after that can import rpds, of
// rpds-py 2026.12.2, whose module is written in Go and whose Python file is part
// of the program. An rpds that is on Options.Path comes first.
//
// The orochi command imports this package, unless it is built with the tag
// orochi_norpds. A program that does not import it holds nothing of it.
package rpds

import (
	_ "github.com/i2y/orochi/internal/rpds"
)
