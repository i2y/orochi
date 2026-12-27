// Package gentest tests the Go that internal/aot.Generate writes. It has
// two corpora in ../testdata:
//   - the modules gen/*.py, each picked on its own (aot.Pick), whose
//     accepted functions the package compiled translates, and two random ones
//     (package randgen);
//   - the program prog/, whose entry is prog/main.py, picked as a whole
//     (aot.PickProgram), whose accepted functions the package progcompiled
//     translates.
//
// In these two packages every function has a frame of the interpreter
// (aot.GenOptions.Framed). The packages mixed and progmixed are the same
// corpora with few frames (FramelessLoops) and every function that can have
// compiled code (aot.PickEvery), and can be made to stop at any test
// (aot.GenOptions.ForceStops); in looped and proglooped the interpreter enters
// only the loops.
//
// The generated Go is not in the repository: these packages have a stub in
// its place (Packages). TestMain generates the Go into a temporary directory
// and runs the tests in a binary built with it; go test ./internal/aot/gentest
// -args -generated=DIR leaves it in DIR to read.
//
// The tests run programs that import the modules from a directory gen (the
// program from a directory prog), whose code objects bind to the Go, from a
// directory mix (progm), whose code objects bind to that of the other two
// packages, and from a directory geni (progi), whose code objects do not
// bind, and compare what these print. Every program that runs with mix also runs
// with loop (progl), for the packages looped and proglooped.
package gentest

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest/randgen"
	"github.com/i2y/orochi/internal/vm"
)

// The paths of the corpus and of the standard library (stdlib/lib, the
// sources of the library that orochi embeds), relative to this package's
// directory.
const (
	RootDir   = "../testdata"
	CorpusDir = "gen"
	LibDir    = "../../../stdlib/lib"

	// MixedDir is the directory of the modules whose code objects bind to
	// package mixed.
	MixedDir = "mix"

	// ProgramDir is the directory of the program corpus in RootDir, and
	// ProgramEntry its entry script there. The registrations of its
	// functions have the paths ProgramDir/<path in the program>, so that
	// the program's copy in a directory prog binds and the one in progi
	// does not, as gen/<module>.py do for the other corpus.
	ProgramDir   = "prog"
	ProgramEntry = "main.py"

	// ProgramMixedDir is to package progmixed as ProgramDir is to
	// progcompiled.
	ProgramMixedDir = "progm"

	// LoopedDir and ProgramLoopedDir are to the packages looped and
	// proglooped as MixedDir and ProgramMixedDir are to mixed and progmixed.
	LoopedDir        = "loop"
	ProgramLoopedDir = "progl"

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

	// MethodsModule is the module of the calls of classes and methods, for
	// TestMethods.
	MethodsModule = "meths"

	// ClosuresModule is the module of the functions in functions that share
	// variables, for TestClosures.
	ClosuresModule = "closures"

	// OperatorsModule is the module of the operators of instances, for
	// TestOperators.
	OperatorsModule = "opers"

	// GettersModule is the module of the properties, for TestGetters.
	GettersModule = "getters"

	// DataModule is the module of the calls of data classes, for
	// TestDataClasses.
	DataModule = "datas"

	// SitesModule is the module of the functions whose parameters have the
	// types of the calls in the module, which TestCallSites calls with others.
	SitesModule = "sites"

	// NestModule is the module of the calls inside calls, for
	// TestNestedArguments.
	NestModule = "nest"

	// VarsModule is the module of the global variables, which TestGlobals
	// changes between the calls.
	VarsModule = "vars"
)

// Module is a module of the corpus.
type Module struct {
	Name string // the module's name as the tests import it
	Path string // its path in the program, gen/<name>.py
	Src  []byte
}

// Corpus returns the modules of the corpus in root and the random ones, sorted
// by name.
func Corpus(root string) ([]Module, error) {
	files, err := filepath.Glob(filepath.Join(root, CorpusDir, "*.py"))
	if err != nil {
		return nil, err
	}
	mods := []Module{
		{Name: RandomModule, Src: randgen.Module(randgen.Seed, randgen.N)},
		{Name: SequencesModule, Src: randgen.Sequences(randgen.SequencesSeed, randgen.SequencesN)},
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(file), ".py")
		mods = append(mods, Module{Name: name, Src: src})
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no modules in %s", filepath.Join(root, CorpusDir))
	}
	for i := range mods {
		mods[i].Path = CorpusDir + "/" + mods[i].Name + ".py"
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].Name < mods[j].Name })
	return mods, nil
}

// Program picks the modules of the corpus and computes the hashes of
// their code objects, with an interpreter that finds the standard library
// in lib, as orochi-compile does: the input of aot.Generate.
func Program(mods []Module, lib string) ([]aot.GenModule, error) {
	return program(mods, lib, aot.Pick)
}

func program(mods []Module, lib string, pick func(path string, src []byte) (*aot.Report, error)) ([]aot.GenModule, error) {
	ts, err := newThreadState(lib)
	if err != nil {
		return nil, err
	}
	defer vm.Py_FinalizeEx(ts)
	var gen []aot.GenModule
	for _, m := range mods {
		report, err := pick(m.Path, m.Src)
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
	return aot.Generate(prog, aot.GenOptions{Package: "compiled", Counters: true, Framed: true, NoLoops: true})
}

// Mixed returns the generated Go of the corpus in root with few frames: package
// mixed, whose functions have the paths mix/<module>.py.
func Mixed(root, lib string) ([]byte, error) {
	return corpusIn(MixedDir, root, lib, aot.GenOptions{Package: "mixed", Counters: true, ForceStops: true})
}

// Looped returns the generated Go of the corpus in root in which the
// interpreter runs all code but the loops: package looped, whose functions have
// the paths loop/<module>.py.
func Looped(root, lib string) ([]byte, error) {
	return corpusIn(LoopedDir, root, lib, aot.GenOptions{Package: "looped", Counters: true, ForceStops: true, AllLoops: true, OnlyLoops: true})
}

func corpusIn(dir, root, lib string, opts aot.GenOptions) ([]byte, error) {
	mods, err := Corpus(root)
	if err != nil {
		return nil, err
	}
	for i := range mods {
		mods[i].Path = dir + "/" + mods[i].Name + ".py"
	}
	pick := aot.PickEvery
	if opts.OnlyLoops {
		pick = aot.Pick
	}
	prog, err := program(mods, lib, pick)
	if err != nil {
		return nil, err
	}
	if !opts.OnlyLoops {
		framelessLoops(prog)
	}
	return aot.Generate(prog, opts)
}

// FramelessLoops chooses the forms of the functions of the packages mixed and
// progmixed, given the reports of their modules by name: a function with a loop
// needs no frame (aot.FramelessLoops), but for those of the modules calls, names
// and __main__, whose frames call frameless code.
func FramelessLoops(reports map[string]*aot.Report) {
	var taken []*aot.Report
	for name, r := range reports {
		if name != "calls" && name != "names" && name != "__main__" {
			taken = append(taken, r)
		}
	}
	aot.FramelessLoops(taken...)
}

func framelessLoops(mods []aot.GenModule) {
	reports := make(map[string]*aot.Report, len(mods))
	for _, m := range mods {
		reports[m.Name] = m.Report
	}
	FramelessLoops(reports)
}

// ProgramOf picks the program whose entry script is entry in the directory
// dir, as orochi-compile does: aot.PickProgram with the import system's
// lists of the names of the builtin, frozen and standard-library modules,
// which it takes from orochi itself (as program_integration_test.go of
// internal/aot does), and the hashes of the code objects of each module
// (vm.AOTModuleHashes, compiled as the module's path in the program names
// it, as Program does for one module). The interpreter finds the standard
// library in lib. It returns the program and the input of aot.Generate. every is
// aot.ProgramOptions.Every.
func ProgramOf(dir, entry, lib string, every bool) (*aot.Program, []aot.GenModule, error) {
	ts, err := newThreadState(lib)
	if err != nil {
		return nil, nil, err
	}
	defer vm.Py_FinalizeEx(ts)
	opts, err := programOptions(ts)
	if err != nil {
		return nil, nil, err
	}
	opts.Every = every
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
// of aot.Generate, with the paths of the registrations in ProgramDir. every is
// aot.ProgramOptions.Every, which the package progmixed has.
func TheProgram(root, lib string, every bool) (*aot.Program, []aot.GenModule, error) {
	prog, gen, err := ProgramOf(filepath.Join(root, ProgramDir), ProgramEntry, lib, every)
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
	_, gen, err := TheProgram(root, lib, false)
	if err != nil {
		return nil, err
	}
	return aot.Generate(gen, aot.GenOptions{Package: "progcompiled", Counters: true, Framed: true, NoLoops: true})
}

// ProgramMixed returns the generated Go of the program corpus in root with few
// frames: package progmixed.
func ProgramMixed(root, lib string) ([]byte, error) {
	return programIn(ProgramMixedDir, root, lib, aot.GenOptions{Package: "progmixed", Counters: true, ForceStops: true})
}

// ProgramLooped is to ProgramMixed what Looped is to Mixed: package proglooped.
func ProgramLooped(root, lib string) ([]byte, error) {
	return programIn(ProgramLoopedDir, root, lib, aot.GenOptions{Package: "proglooped", Counters: true, ForceStops: true, AllLoops: true, OnlyLoops: true})
}

func programIn(dir, root, lib string, opts aot.GenOptions) ([]byte, error) {
	_, gen, err := TheProgram(root, lib, !opts.OnlyLoops)
	if err != nil {
		return nil, err
	}
	for i := range gen {
		gen[i].Path = dir + strings.TrimPrefix(gen[i].Path, ProgramDir)
	}
	if !opts.OnlyLoops {
		framelessLoops(gen)
	}
	return aot.Generate(gen, opts)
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
