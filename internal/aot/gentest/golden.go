// Package gentest tests the Go that internal/aot.Generate writes. The
// corpus is the program in ../testdata: its modules gen/*.py, whose
// accepted functions the package compiled (in compiled/zz_generated.go,
// which go generate writes) translates. The tests run programs that import
// the modules from a directory gen, whose code objects bind to the Go, and
// from a directory geni, whose code objects do not, and compare what the
// two print.
package gentest

//go:generate go run ./regen

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/vm"
)

// The paths of the corpus and of the standard library, relative to this
// package's directory, and of the generated file.
const (
	RootDir   = "../testdata"
	CorpusDir = "gen"
	LibDir    = "../../../third_party/cpython-src/Lib"
	Generated = "compiled/zz_generated.go"
)

// Module is a module of the corpus.
type Module struct {
	Name string // the module's name as the tests import it
	Path string // its path in the program, gen/<name>.py
	Src  []byte
}

// Corpus returns the modules of the corpus in root, sorted by name.
func Corpus(root string) ([]Module, error) {
	files, err := filepath.Glob(filepath.Join(root, CorpusDir, "*.py"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var mods []Module
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(file), ".py")
		mods = append(mods, Module{Name: name, Path: CorpusDir + "/" + name + ".py", Src: src})
	}
	if len(mods) == 0 {
		return nil, fmt.Errorf("no modules in %s", filepath.Join(root, CorpusDir))
	}
	return mods, nil
}

// Program picks the modules of the corpus and computes the hashes of
// their code objects, with an interpreter that finds the standard library
// in lib, as orochi-compile does: the input of aot.Generate.
func Program(mods []Module, lib string) ([]aot.GenModule, error) {
	ts, err := newThreadState(lib)
	if err != nil {
		return nil, err
	}
	defer vm.Py_FinalizeEx(ts)
	var gen []aot.GenModule
	for _, m := range mods {
		report, err := aot.Pick(m.Path, m.Src)
		if err != nil {
			return nil, fmt.Errorf("picking %s: %v", m.Path, err)
		}
		hashes, err := vm.AOTModuleHashes(ts, m.Src, m.Path)
		if err != nil {
			return nil, err
		}
		keyed := make(map[aot.FuncKey][32]byte, len(hashes))
		for k, h := range hashes {
			keyed[aot.FuncKey{QualName: k.Qualname, FirstLineNo: k.Firstlineno}] = h
		}
		gen = append(gen, aot.GenModule{Name: m.Name, Path: m.Path, Report: report, Hashes: keyed})
	}
	return gen, nil
}

// Golden returns the generated Go of the corpus in root: package compiled,
// with the counters.
func Golden(root, lib string) ([]byte, error) {
	mods, err := Corpus(root)
	if err != nil {
		return nil, err
	}
	prog, err := Program(mods, lib)
	if err != nil {
		return nil, err
	}
	return aot.Generate(prog, aot.GenOptions{Package: "compiled", Counters: true})
}

// newThreadState starts an interpreter for the compiler: isolated, with the
// standard library lib as its path.
func newThreadState(lib string) (*vm.ThreadState, error) {
	var out strings.Builder
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = &out
	config.WriteBytecode = 0
	config.SiteImport = 0
	config.ModuleSearchPaths = []string{lib}
	config.ModuleSearchPathsSet = 1
	ts, status := vm.Py_InitializeFromConfig(&config)
	if status.Type != 0 || ts == nil {
		return nil, fmt.Errorf("starting the interpreter: %s: %s\n%s", status.Func, status.ErrMsg, out.String())
	}
	return ts, nil
}
