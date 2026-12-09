// Command orochi runs Python programs as the python3 command does
// (Programs/python.c of CPython 3.14.6).
package main

import (
	"os"

	"github.com/i2y/orochi/internal/vm"
)

func main() {
	os.Exit(vm.Py_BytesMain(os.Args, os.Stdin, os.Stdout, os.Stderr))
}
