// Package gentest tests the Go that internal/aot.Generate writes. It has
// two corpora in ../testdata:
//   - the modules gen/*.py, each picked on its own (aot.Pick), whose
//     accepted functions the package compiled (in compiled/zz_generated.go,
//     which go generate writes) translates;
//   - the program prog/, whose entry is prog/main.py, picked as a whole
//     (aot.PickProgram), whose accepted functions the package progcompiled
//     translates.
//
// In these two packages every function has a frame of the interpreter
// (aot.GenOptions.Framed). The packages mixed and progmixed are the same
// corpora in the form that the compiler chooses for each function, and can be
// made to stop at any test (aot.GenOptions.ForceStops). Their Go is not in the
// repository, which has stubs in its place. Their tests run, in this directory,
// with
//
//	go run ./regen -overlay DIR
//	go test -overlay DIR/overlay.json .
//
// and are skipped without it.
//
// The tests run programs that import the modules from a directory gen (the
// program from a directory prog), whose code objects bind to the Go, from a
// directory mix (progm), whose code objects bind to that of the other two
// packages, and from a directory geni (progi), whose code objects do not
// bind, and compare what these print.
package gentest

//go:generate go run ./regen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/vm"
)

// The paths of the corpus and of the standard library (stdlib/lib, the
// sources of the library that orochi embeds), relative to this package's
// directory, and of the generated file.
const (
	RootDir   = "../testdata"
	CorpusDir = "gen"
	LibDir    = "../../../stdlib/lib"
	Generated = "compiled/zz_generated.go"

	// MixedDir is the directory of the modules whose code objects bind to
	// package mixed.
	MixedDir = "mix"

	// ProgramDir is the directory of the program corpus in RootDir, and
	// ProgramEntry its entry script there. The registrations of its
	// functions have the paths ProgramDir/<path in the program>, so that
	// the program's copy in a directory prog binds and the one in progi
	// does not, as gen/<module>.py do for the other corpus.
	ProgramDir       = "prog"
	ProgramEntry     = "main.py"
	ProgramGenerated = "progcompiled/zz_generated.go"

	// ProgramMixedDir is to package progmixed as ProgramDir is to
	// progcompiled.
	ProgramMixedDir = "progm"

	// RandomModule is the module of the seeded random corpus, which may
	// have rejected functions; the hand-written corpus is accepted in full.
	RandomModule = "rand"

	// SequencesModule is the module of the seeded random functions of lists
	// and tuples.
	SequencesModule = "randseq"

	// DefsModule is the module of the defs of every form, which TestDefs
	// calls: methods, defs in functions, defaults. It has rejected defs too.
	DefsModule = "defs"

	// ArgsModule is the module of the calls with defaults, keywords, *args
	// and **kwargs, which TestArguments makes. Those that raise are rejected.
	ArgsModule = "args"
	// ObjectsModule is the module of the attributes of objects, for
	// TestObjects.
	ObjectsModule = "objs"

	// SitesModule is the module of the functions whose parameters have the
	// types of the calls in the module, which TestCallSites calls with others.
	SitesModule = "sites"
)

// Overlay writes the generated Go of the packages mixed and progmixed to the
// directory dir, and overlay.json there, with which the go command takes it in
// place of their stubs. The working directory has to be this package's.
func Overlay(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	replace := map[string]string{}
	for name, gen := range map[string]func(root, lib string) ([]byte, error){"mixed": Mixed, "progmixed": ProgramMixed} {
		src, err := gen(RootDir, LibDir)
		if err != nil {
			return err
		}
		stub, err := filepath.Abs(filepath.Join(name, "stub.go"))
		if err != nil {
			return err
		}
		replace[stub] = filepath.Join(dir, name+".go")
		if err := os.WriteFile(replace[stub], src, 0o644); err != nil {
			return err
		}
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "overlay.json"), data, 0o644)
}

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
	return aot.Generate(prog, aot.GenOptions{Package: "compiled", Counters: true, Framed: true})
}

// Mixed returns the generated Go of the corpus in root with the forms that
// the compiler chooses: package mixed, whose functions have the paths
// mix/<module>.py.
func Mixed(root, lib string) ([]byte, error) {
	mods, err := Corpus(root)
	if err != nil {
		return nil, err
	}
	for i := range mods {
		mods[i].Path = MixedDir + "/" + mods[i].Name + ".py"
	}
	prog, err := Program(mods, lib)
	if err != nil {
		return nil, err
	}
	return aot.Generate(prog, aot.GenOptions{Package: "mixed", Counters: true, ForceStops: true})
}

// ProgramOf picks the program whose entry script is entry in the directory
// dir, as orochi-compile does: aot.PickProgram with the import system's
// lists of the names of the builtin, frozen and standard-library modules,
// which it takes from orochi itself (as program_integration_test.go of
// internal/aot does), and the hashes of the code objects of each module
// (vm.AOTModuleHashes, compiled as the module's path in the program names
// it, as Program does for one module). The interpreter finds the standard
// library in lib. It returns the program and the input of aot.Generate.
func ProgramOf(dir, entry, lib string) (*aot.Program, []aot.GenModule, error) {
	ts, err := newThreadState(lib)
	if err != nil {
		return nil, nil, err
	}
	defer vm.Py_FinalizeEx(ts)
	opts, err := programOptions(ts)
	if err != nil {
		return nil, nil, err
	}
	prog, err := aot.PickProgram(filepath.Join(dir, entry), opts)
	if err != nil {
		return nil, nil, err
	}
	gen, err := aot.GenModules(prog, func(m *aot.ProgramModule) (map[aot.FuncKey][32]byte, error) {
		src, err := os.ReadFile(filepath.Join(prog.Root, filepath.FromSlash(m.Path)))
		if err != nil {
			return nil, err
		}
		hashes, err := vm.AOTModuleHashes(ts, src, m.Path)
		if err != nil {
			return nil, err
		}
		keyed := make(map[aot.FuncKey][32]byte, len(hashes))
		for k, h := range hashes {
			keyed[aot.FuncKey{QualName: k.Qualname, FirstLineNo: k.Firstlineno}] = h
		}
		return keyed, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return prog, gen, nil
}

// programOptions returns the lists of module names of the interpreter of
// ts: sys.builtin_module_names, _imp._frozen_module_names() and
// sys.stdlib_module_names.
func programOptions(ts *vm.ThreadState) (aot.ProgramOptions, error) {
	main := vm.PyImport_AddModuleRef(ts, "__main__")
	if main.IsNULL() {
		vm.PyErr_Clear(ts)
		return aot.ProgramOptions{}, fmt.Errorf("listing the modules of the import system: no __main__")
	}
	globals := vm.PyModule_GetDict(ts, main)
	var lists [3][]string
	for i, expr := range []string{"__import__('sys').builtin_module_names", "__import__('_imp')._frozen_module_names()",
		"__import__('sys').stdlib_module_names"} {
		v := vm.PyRun_StringFlags(ts, []byte("'\\n'.join(sorted("+expr+"))"), vm.Py_eval_input, globals, globals, nil)
		if v.IsNULL() {
			vm.PyErr_Clear(ts)
			return aot.ProgramOptions{}, fmt.Errorf("listing the modules of the import system: %s raised", expr)
		}
		text, ok := vm.PyUnicode_AsGoString(v)
		if !ok {
			return aot.ProgramOptions{}, fmt.Errorf("listing the modules of the import system: %s is not a str", expr)
		}
		lists[i] = strings.Split(text, "\n")
	}
	return aot.ProgramOptions{BuiltinModules: lists[0], FrozenModules: lists[1], StdlibModules: lists[2], Codecs: vm.AOTCodecs(ts)}, nil
}

// TheProgram picks the program corpus in root and returns it and the input
// of aot.Generate, with the paths of the registrations in ProgramDir.
func TheProgram(root, lib string) (*aot.Program, []aot.GenModule, error) {
	prog, gen, err := ProgramOf(filepath.Join(root, ProgramDir), ProgramEntry, lib)
	if err != nil {
		return nil, nil, err
	}
	for i := range gen {
		gen[i].Path = ProgramDir + "/" + gen[i].Path
	}
	return prog, gen, nil
}

// ProgramGolden returns the generated Go of the program corpus in root:
// package progcompiled, with the counters.
func ProgramGolden(root, lib string) ([]byte, error) {
	_, gen, err := TheProgram(root, lib)
	if err != nil {
		return nil, err
	}
	return aot.Generate(gen, aot.GenOptions{Package: "progcompiled", Counters: true, Framed: true})
}

// ProgramMixed returns the generated Go of the program corpus in root with
// the forms that the compiler chooses: package progmixed.
func ProgramMixed(root, lib string) ([]byte, error) {
	_, gen, err := TheProgram(root, lib)
	if err != nil {
		return nil, err
	}
	for i := range gen {
		gen[i].Path = ProgramMixedDir + strings.TrimPrefix(gen[i].Path, ProgramDir)
	}
	return aot.Generate(gen, aot.GenOptions{Package: "progmixed", Counters: true, ForceStops: true})
}

// newThreadState starts an interpreter for the compiler: isolated, with the
// standard library lib as its path.
func newThreadState(lib string) (*vm.ThreadState, error) {
	var out strings.Builder
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.UseHashSeed = 1 // PYTHONHASHSEED=0, which an isolated configuration ignores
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
