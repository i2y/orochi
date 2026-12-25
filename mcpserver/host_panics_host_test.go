package mcpserver_test

import "github.com/i2y/orochi/mcpserver"

func init() { mcpserver.PanicOfHost = func(value any) { panic(value) } }
