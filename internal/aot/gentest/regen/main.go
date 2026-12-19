// Command regen writes the generated Go of the two corpora of package
// gentest (go generate in internal/aot/gentest runs it there).
package main

import (
	"fmt"
	"os"

	"github.com/i2y/orochi/internal/aot/gentest"
)

func main() {
	for _, out := range []struct {
		file string
		gen  func(root, lib string) ([]byte, error)
	}{
		{gentest.Generated, gentest.Golden},
		{gentest.ProgramGenerated, gentest.ProgramGolden},
	} {
		src, err := out.gen(gentest.RootDir, gentest.LibDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "regen:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(out.file, src, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "regen:", err)
			os.Exit(1)
		}
	}
}
