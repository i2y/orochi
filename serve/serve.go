// Package serve adds the module orochi.serve, a web server for ASGI and WSGI
// applications, to the interpreters of a program that orochi-compile builds
// or that is like the orochi command. Import it for its effect:
//
//	import _ "github.com/i2y/orochi/serve"
//
// The orochi command imports this package, unless it is built with the tag
// orochi_noserve: python -m orochi.serve main:app is its command line.
//
// A Go program that has a server of its own does not need it: packages asgi
// and wsgi give it the applications as http.Handlers.
package serve

import (
	// It makes the interpreters of the server (internal/hostapi), and a
	// program that orochi-compile builds does not have it otherwise.
	_ "github.com/i2y/orochi"
	_ "github.com/i2y/orochi/internal/web/serve"
)
