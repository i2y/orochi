// Package asyncpg adds asyncpg, the PostgreSQL driver for asyncio, to the
// interpreters of a Go program that embeds orochi. Import it for its effect:
//
//	import _ "github.com/i2y/orochi/asyncpg"
//
// Every interpreter that the program opens after that can import asyncpg
// 0.32.0, whose compiled modules are written in Go and whose Python files are
// part of the program.
//
// The orochi command imports this package, unless it is built with the tag
// orochi_noasyncpg. A program that does not import it holds nothing of it.
package asyncpg

import (
	_ "github.com/i2y/orochi/internal/asyncpg"
)
