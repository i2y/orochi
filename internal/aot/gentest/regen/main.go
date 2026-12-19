// Command regen writes the generated Go of the corpus of package gentest
// (go generate in internal/aot/gentest runs it there).
package main

import (
	"fmt"
	"os"

	"github.com/i2y/orochi/internal/aot/gentest"
)

func main() {
	src, err := gentest.Golden(gentest.RootDir, gentest.LibDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "regen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(gentest.Generated, src, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "regen:", err)
		os.Exit(1)
	}
}
