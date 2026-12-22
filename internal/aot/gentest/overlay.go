package gentest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// A Package is a package of generated Go of a corpus. The repository has only
// its hand-written file and stubFile, which has the counters of the generated
// Go for no functions; the tests run in a binary built with the generated Go
// in place of the stub (WriteOverlay).
type Package struct {
	Dir string // in this package's directory
	// Generate returns the generated Go, from the corpus in root and the
	// standard library in lib.
	Generate func(root, lib string) ([]byte, error)
}

// Packages are the packages of generated Go.
var Packages = []Package{
	{"compiled", Golden},
	{"progcompiled", ProgramGolden},
	{"mixed", Mixed},
	{"progmixed", ProgramMixed},
	{"looped", Looped},
	{"proglooped", ProgramLooped},
}

const stubFile = "stub.go"

// GeneratedFile returns the file in dir where WriteOverlay writes the
// generated Go of p.
func (p Package) GeneratedFile(dir string) string { return filepath.Join(dir, p.Dir+".go") }

// WriteOverlay generates the Go of the packages, writes it to the directory
// dir and returns the file there that makes the go command take it in place
// of the stubs (go build -overlay). The working directory has to be this
// package's.
func WriteOverlay(dir string) (string, error) {
	replace := map[string]string{}
	errs := make([]error, len(Packages))
	var wg sync.WaitGroup
	for i, p := range Packages {
		stub, err := filepath.Abs(filepath.Join(p.Dir, stubFile))
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(stub); err != nil {
			return "", err
		}
		file := p.GeneratedFile(dir)
		replace[stub] = file
		wg.Go(func() {
			src, err := p.Generate(RootDir, LibDir)
			if err == nil {
				err = os.WriteFile(file, src, 0o644)
			}
			if err != nil {
				errs[i] = fmt.Errorf("generating package %s: %w", p.Dir, err)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return "", err
	}
	overlay := filepath.Join(dir, "overlay.json")
	return overlay, os.WriteFile(overlay, data, 0o644)
}
