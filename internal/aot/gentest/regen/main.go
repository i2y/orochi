// Command regen writes the generated Go of the two corpora of package
// gentest (go generate in internal/aot/gentest runs it there). With -overlay it
// writes that of the packages which have stubs (gentest.Overlay).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/randgen"
)

func main() {
	overlay := flag.String("overlay", "", "write the Go of the packages mixed and progmixed and overlay.json to this directory, and nothing else")
	flag.Parse()
	if *overlay != "" {
		if err := gentest.Overlay(*overlay); err != nil {
			fmt.Fprintln(os.Stderr, "regen:", err)
			os.Exit(1)
		}
		return
	}
	for name, src := range map[string][]byte{
		gentest.RandomModule:    randgen.Module(randgen.Seed, randgen.N),
		gentest.SequencesModule: randgen.Sequences(randgen.SequencesSeed, randgen.SequencesN),
	} {
		file := filepath.Join(gentest.RootDir, gentest.CorpusDir, name+".py")
		if err := os.WriteFile(file, src, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "regen:", err)
			os.Exit(1)
		}
	}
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
