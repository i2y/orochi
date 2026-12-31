package aotrt

import (
	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/progmain"
	"github.com/i2y/orochi/internal/progsandbox"
	"github.com/i2y/orochi/internal/vm"
)

// Permissions are what the program of a binary may do, as orochi-compile got
// them: the flags of the same names of the orochi command. A path that is not
// absolute is one in the directory in which the binary is started, and one that
// begins with ~/ is in the home directory of the user who starts it.
type Permissions struct {
	Read, Write []string // -allow-read, -allow-write
	Net         []string // -allow-net
	Env         []string // -allow-env
	Exec        bool     // -allow-exec
	Log         bool     // -sandbox-log
	NoConfine   bool     // -confine none
}

// sandboxed starts the program in the sandbox after Sandbox, and is otherwise
// nil, so that the binary of a program without a sandbox does not have the code.
var sandboxed func(p *progmain.Program, cacheDir string) (*vm.Sandbox, *progsandbox.State, error)

// Sandbox makes Main run the program in a sandbox that allows p and nothing
// more but what each program needs: its own files, which are in the binary, and
// the variables of the environment that say where it runs. The binary must have
// package github.com/i2y/orochi, whose part it is to confine the process.
func Sandbox(p Permissions) {
	s := embedprog.Sandbox(p)
	sandboxed = progmain.Sandboxed(&s)
}
