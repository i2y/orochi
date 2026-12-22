// Package pydantic adds pydantic_core, the compiled part of Pydantic, to the
// interpreters of a Go program that embeds orochi. Import it for its effect:
//
//	import _ "github.com/i2y/orochi/pydantic"
//
// Every interpreter that the program opens after that can import pydantic_core
// 2.50.5, whose module is written in Go and whose Python files are part of the
// program, and so the versions of Pydantic that ask for it. Pydantic itself is
// pure Python and comes from Options.Path.
//
// The orochi command imports this package, unless it is built with the tag
// orochi_nopydantic. A program that does not import it holds nothing of it.
package pydantic

import (
	_ "github.com/i2y/orochi/internal/pydantic"
)
