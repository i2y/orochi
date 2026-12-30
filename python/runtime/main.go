// Command runtime is the program in the wheels of the Python package
// orochi-sandbox: the orochi command, and with OROCHI_SANDBOX_SERVE=1 the
// process that holds the sessions of the Python client.
package main

import (
	"os"

	"github.com/i2y/orochi/command"
)

func main() {
	if os.Getenv("OROCHI_SANDBOX_SERVE") == "1" {
		os.Unsetenv("OROCHI_SANDBOX_SERVE")
		os.Exit(serve(os.Stdin, os.Stdout))
	}
	command.Main() // also the child of a session (it calls orochi.ChildMain)
}
