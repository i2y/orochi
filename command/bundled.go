package command

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/progmain"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// runBundled runs the program p in this executable, which orochi.bundle put
// there, with the command's modules, and returns the exit status. err says that
// there is one that cannot be read.
func runBundled(p *embedprog.Program, err error, modules []hostapi.Module) int {
	program := &progmain.Program{
		Library: stdlib.FS,
		Modules: modules,
		Builder: "orochi.bundle",
		Dash:    "--",
	}
	if err == nil {
		program.AOTProgram = vm.AOTProgram{Entry: p.Entry, Module: p.Module, Args: p.Args, Packages: p.Packages}
		program.Files, err = stdlib.OpenZip(p.Zip)
	}
	if err != nil {
		name := "orochi"
		if len(os.Args) != 0 {
			name = filepath.Base(os.Args[0])
		}
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		return 2
	}
	if p.Sandbox != nil {
		program.Sandboxed = progmain.Sandboxed(p.Sandbox)
	}
	return progmain.Main(program)
}
