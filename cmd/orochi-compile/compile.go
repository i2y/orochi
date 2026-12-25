package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aotprofile"
	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// compile does what cfg asks for.
func compile(cfg *config) error {
	var types *aotprofile.Profile
	if cfg.types != "" {
		var err error
		if types, err = readTypes(cfg.types); err != nil {
			return err
		}
	}
	return withoutRefused(cfg.stderr, func(refused []*aot.NotGenerated) error {
		return compileProgram(cfg, types, refused)
	})
}

// withoutRefused calls compile, and while that fails because the generator has
// no code for a function, again with this one refused too: a fault of the
// generator costs the speed of one function and not the program.
func withoutRefused(stderr io.Writer, compile func(refused []*aot.NotGenerated) error) error {
	var refused []*aot.NotGenerated
	for {
		err := compile(refused)
		var fault *aot.NotGenerated
		if !errors.As(err, &fault) || slices.ContainsFunc(refused, func(r *aot.NotGenerated) bool { return r.Path == fault.Path && r.Key == fault.Key }) {
			return err
		}
		fmt.Fprintf(stderr, "orochi-compile: %s:%d: %s is left to the interpreter, by a fault of orochi-compile: %v\n", fault.Path, fault.Key.FirstLineNo, fault.Key.QualName, fault)
		refused = append(refused, fault)
	}
}

// compileProgram does what cfg asks for, with the functions refused left to the
// interpreter.
func compileProgram(cfg *config, types *aotprofile.Profile, refused []*aot.NotGenerated) error {
	prog, gen, err := pickProgram(cfg.entry, types, refused, cfg.report)
	if err != nil {
		return err
	}
	switch {
	case cfg.report:
		prog.Format(cfg.stdout)
		return nil
	case cfg.out != "":
		return writePackage(cfg, prog, gen)
	default:
		return buildBinary(cfg, prog, gen)
	}
}

// pickProgram picks the program whose entry script is entry, as
// internal/aot/gentest.ProgramOf does: aot.PickProgram with the lists of
// the names of the built-in, frozen and standard-library modules of
// orochi's import system and, unless reportOnly, the hashes of the code
// objects of each module, compiled by orochi's compiler as the binary
// compiles them. The interpreter that lists the names and compiles the
// code runs none of the program's code. types is the profile of -types, or
// nil, and refused are the functions that do not compile.
func pickProgram(entry string, types *aotprofile.Profile, refused []*aot.NotGenerated, reportOnly bool) (*aot.Program, []aot.GenModule, error) {
	ts, out, err := newThreadState()
	if err != nil {
		return nil, nil, err
	}
	defer vm.Py_FinalizeEx(ts)
	opts, err := programOptions(ts)
	if err != nil {
		return nil, nil, fmt.Errorf("%v\n%s", err, out.String())
	}
	opts.Types, opts.Refused = types, refused
	opts.CodeHashes = func(path string, src []byte) (map[aot.FuncKey][]string, error) {
		hashes, err := vm.AOTProfileHashes(ts, src, path)
		if err != nil {
			return nil, err
		}
		keyed := make(map[aot.FuncKey][]string, len(hashes))
		for k, h := range hashes {
			keyed[aot.FuncKey{QualName: k.Qualname, FirstLineNo: k.Firstlineno}] = h
		}
		return keyed, nil
	}
	prog, err := aot.PickProgram(entry, opts)
	if err != nil {
		return nil, nil, err
	}
	if reportOnly {
		return prog, nil, nil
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

// newThreadState starts the interpreter of pickProgram: isolated, with
// the embedded standard library and without site, as
// internal/stdlibzip.NewCompiler starts its interpreter. It returns the
// interpreter's thread state and the buffer of what it prints.
func newThreadState() (*vm.ThreadState, *strings.Builder, error) {
	out := new(strings.Builder)
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = out
	config.Stderr = out
	config.WriteBytecode = 0
	config.SiteImport = 0
	config.UseHashSeed = 1
	config.HashSeed = 0
	config.ModuleSearchPathsSet = 1
	config.EmbeddedStdlib, config.EmbeddedStdlibTrusted = stdlib.FS, true
	ts, status := vm.Py_InitializeFromConfig(&config)
	if status.Type != 0 || ts == nil {
		return nil, nil, fmt.Errorf("starting the interpreter: %s: %s\n%s", status.Func, status.ErrMsg, out.String())
	}
	return ts, out, nil
}

// programOptions returns the lists of module names of the interpreter of
// ts: sys.builtin_module_names, _imp._frozen_module_names() and
// sys.stdlib_module_names.
func programOptions(ts *vm.ThreadState) (aot.ProgramOptions, error) {
	main := vm.PyImport_AddModuleRef(ts, "__main__")
	if main.IsNULL() {
		vm.PyErr_Clear(ts)
		return aot.ProgramOptions{}, errors.New("listing the modules of the import system: no __main__")
	}
	globals := vm.PyModule_GetDict(ts, main)
	var lists [3][]string
	for i, expr := range []string{"__import__('sys').builtin_module_names", "__import__('_imp')._frozen_module_names()",
		"__import__('sys').stdlib_module_names"} {
		v := vm.PyRun_StringFlags(ts, []byte("'\\n'.join(sorted("+expr+"))"), vm.Py_eval_input, globals, globals, nil)
		if v.IsNULL() {
			vm.PyErr_Print(ts)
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

// summary returns how many functions of the program compile.
func summary(prog *aot.Program) string {
	n, accepted := 0, 0
	for _, m := range prog.Modules {
		n += len(m.Report.Verdicts)
		accepted += len(m.Report.Accepted())
	}
	return fmt.Sprintf("compiled %d of the %d functions of the %d modules of %s (-report lists them)", accepted, n, len(prog.Modules), prog.Entry)
}

// The files that writePackage writes.
const (
	generatedFile = "zz_generated.go"
	docFile       = "doc.go"
	countsFile    = "counts.go"
)

// writePackage writes the package of -out.
func writePackage(cfg *config, prog *aot.Program, gen []aot.GenModule) error {
	dir, err := absPath(cfg.out)
	if err != nil {
		return err
	}
	pkg := cfg.pkg
	if pkg == "" {
		pkg = filepath.Base(dir)
		if !token.IsIdentifier(pkg) || pkg == "_" || pkg == "main" {
			return fmt.Errorf("the directory's name %q is not a package name: give one with -pkg", pkg)
		}
	} else if !token.IsIdentifier(pkg) || pkg == "_" || pkg == "main" {
		return fmt.Errorf("-pkg %s: not a package name", pkg)
	}
	files, err := packageFiles(cfg, prog, gen, pkg, packageDoc)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if !cfg.counters {
		// The counts of an earlier -counters run read the variables
		// that the new zz_generated.go does not have.
		if err := removeGenerated(filepath.Join(dir, countsFile)); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.name), f.data, 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(cfg.stderr, "orochi-compile: %s\n", summary(prog))
	writeBroken(cfg.stderr, prog)
	fmt.Fprintf(cfg.stderr, "orochi-compile: wrote the package %s to %s\n", pkg, dir)
	return nil
}

// removeGenerated removes the file name if orochi-compile generated it.
func removeGenerated(name string) error {
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(data, []byte(generatedHeader)) {
		return fmt.Errorf("%s is in the way: orochi-compile did not write it", name)
	}
	return os.Remove(name)
}

// generatedHeader starts the files of the package but zz_generated.go,
// which internal/aot.Generate writes with a header of its own.
const generatedHeader = "// Code generated by orochi-compile; DO NOT EDIT.\n"

// A file is a file of a generated package or module.
type file struct {
	name string
	data []byte
}

// packageFiles returns the files of the package pkg of the program's
// compiled functions: zz_generated.go, doc.go, whose doc comment doc
// returns, and with -counters counts.go.
func packageFiles(cfg *config, prog *aot.Program, gen []aot.GenModule, pkg string,
	doc func(cfg *config, prog *aot.Program, pkg string) string) ([]file, error) {
	src, err := aot.Generate(gen, aot.GenOptions{Package: pkg, Counters: cfg.counters})
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString(generatedHeader + "\n")
	b.WriteString(doc(cfg, prog, pkg))
	fmt.Fprintf(&b, "package %s\n", pkg)
	docSrc, err := format.Source(b.Bytes())
	if err != nil {
		return nil, err
	}
	files := []file{{generatedFile, src}, {docFile, docSrc}}
	if cfg.counters {
		counts, err := format.Source([]byte(fmt.Sprintf(countsSource, generatedHeader, pkg)))
		if err != nil {
			return nil, err
		}
		files = append(files, file{countsFile, counts})
	}
	return files, nil
}

// packageDoc returns the doc comment of the package of -out.
func packageDoc(cfg *config, prog *aot.Program, pkg string) string {
	return fmt.Sprintf(`// Package %[1]s is the Go that orochi-compile compiled from the functions
// of the Python program %[2]s. Importing it registers them with orochi's
// runtime (github.com/i2y/orochi/aotrt):
//
//	import _ "<module path>/%[1]s"
//
// An interpreter of the Go program that imports it then runs the compiled
// code of a function of the Python program when it loads the program's
// files, from any directory: each function is registered with the path of
// its file in the program, which the path of the file that the interpreter
// loads ends in, and with its qualified name, first line, arguments and a
// hash of its code object, so that only the code that it was compiled from
// binds to it. Functions of other files, and of files that are not the
// program's own, are interpreted.
//
// It must be built with github.com/i2y/orochi %[3]s, the version of
// orochi that orochi-compile was built from: package aotrt has no
// compatibility promise, and the Go of one version of orochi is not for
// another. Run orochi-compile of the new version again when orochi is
// upgraded.
//
// orochi-compile wrote it with
//
//	%[4]s
//
// for github.com/i2y/orochi %[3]s.
`, pkg, prog.Entry, cfg.version, cfg.command)
}

// countsSource is counts.go, the access to the counters of the compiled
// code of -counters, with the header and the package's name.
const countsSource = `%s
package %s

import (
	"fmt"
	"io"
)

// WriteCounts writes the counts of the compiled code of each function: a
// line with the function's module.qualname and how often its compiled code
// ran, stopped (continued in the interpreter) and unwound after a callee's
// error.
func WriteCounts(w io.Writer) error {
	for i, name := range aotCountNames {
		c := &aotCounts[i]
		if _, err := fmt.Fprintf(w, "%%s %%d %%d %%d\n", name, c[0].Load(), c[1].Load(), c[2].Load()); err != nil {
			return err
		}
	}
	return nil
}
`

// buildBinary builds the binary of -o.
func buildBinary(cfg *config, prog *aot.Program, gen []aot.GenModule) error {
	out, err := absPath(cfg.binary)
	if err != nil {
		return err
	}
	var checkout string
	if cfg.orochi != "" {
		if checkout, err = orochiCheckout(cfg.orochi); err != nil {
			return err
		}
	} else if !cfg.fetchable {
		return fmt.Errorf("this orochi-compile was built from github.com/i2y/orochi %s, which the go command cannot fetch: give the checkout of orochi that it was built from with -orochi", cfg.version)
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("building the binary needs the go command, which is not on PATH (%v): install Go from https://go.dev/dl/, or write a package with -out", err)
	}

	folders, err := packageFolders(cfg.paths, prog.Root)
	if err != nil {
		return err
	}
	embedded, size, err := programFiles(prog.Root, folders, cfg.stderr)
	if err != nil {
		return err
	}
	if err := checkEmbedded(prog, embedded); err != nil {
		return err
	}
	all := slices.Clone(embedded)
	for _, f := range folders {
		all = append(all, f.files...)
	}
	binary, err := absPath(cfg.binary)
	if err != nil {
		return err
	}
	data, dataSize, err := dataFiles(cfg.data, prog.Root, binary, embedded)
	if err != nil {
		return err
	}
	withPyc, err := withBytecode(all)
	if err != nil {
		return err
	}
	var zipData bytes.Buffer
	if err := stdlibzip.Write(&zipData, append(withPyc, data...)); err != nil {
		return err
	}
	fmt.Fprintf(cfg.stderr, "orochi-compile: embedded %d .py files under %s, %d bytes (program.zip: %d bytes)\n",
		len(embedded), prog.Root, size, zipData.Len())
	if cfg.data != nil {
		fmt.Fprintf(cfg.stderr, "orochi-compile: embedded %d data files, %d bytes\n", len(data), dataSize)
	}
	writeFolders(cfg.stderr, folders)
	fmt.Fprintf(cfg.stderr, "orochi-compile: %s\n", summary(prog))
	writeBroken(cfg.stderr, prog)

	pkgFiles, err := packageFiles(cfg, prog, gen, "compiled", binaryPackageDoc)
	if err != nil {
		return err
	}
	mainSrc, err := mainSource(cfg, prog, folders, neededGoPackages(all, folders))
	if err != nil {
		return err
	}
	goMod, goSum, err := moduleFiles(cfg, checkout)
	if err != nil {
		return err
	}

	work, err := os.MkdirTemp("", "orochi-compile-")
	if err != nil {
		return err
	}
	if cfg.work {
		fmt.Fprintf(cfg.stderr, "orochi-compile: the module of the build is in %s\n", work)
	} else {
		defer os.RemoveAll(work)
	}
	files := []file{{"go.mod", goMod}, {"main.go", mainSrc}, {"program.zip", zipData.Bytes()}}
	if goSum != nil {
		files = append(files, file{"go.sum", goSum})
	}
	for _, f := range pkgFiles {
		files = append(files, file{"compiled/" + f.name, f.data})
	}
	for _, f := range files {
		name := filepath.Join(work, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(name, f.data, 0o644); err != nil {
			return err
		}
	}
	// The analysis of a large program leaves a heap of a gigabyte, of which
	// nothing is needed any more. Go's compiler has a use for the memory.
	debug.FreeOSMemory()
	if checkout != "" {
		if err := linkCheckout(work, checkout, goMod); err != nil {
			return err
		}
	}
	env := cfg.env
	if env == nil {
		env = os.Environ()
	}
	// The module is a module of its own, not one of the go.work of a
	// workspace that the environment names.
	env = append(slices.Clip(env), "GOWORK=off")
	profile, err := orochiProfile(goTool, work, env, checkout, cfg.version)
	if err != nil {
		return err
	}
	if profile != nil {
		// go build uses the default.pgo of the main package's directory
		// (-pgo=auto), and records it as -pgo=default.pgo in the binary's
		// build information.
		if err := os.WriteFile(filepath.Join(work, "default.pgo"), profile, 0o644); err != nil {
			return err
		}
	}
	// With -mod=mod the go command adds to the module's go.mod and go.sum
	// the requirements and checksums that the build needs, and only those:
	// go mod tidy would load the tests of the dependencies as well, and
	// with them modules that the build does not need (those of the tests
	// of modernc.org/libc), which a machine without network access may
	// not have.
	cmd := exec.Command(goTool, "build", "-mod=mod", "-trimpath", "-o", out)
	cmd.Dir = work
	cmd.Env = env
	cmd.Stdout = cfg.stderr
	cmd.Stderr = cfg.stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build: %v", err)
	}
	fmt.Fprintf(cfg.stderr, "orochi-compile: wrote %s\n", out)
	return nil
}

// orochiProfile returns the profile that the orochi command is built with,
// cmd/orochi/default.pgo of the module github.com/i2y/orochi that the build
// uses: that of the checkout of -orochi, or that of the version that the
// go.mod of the build requires, which go mod download fetches as the build
// would. It returns nil where the module has none.
func orochiProfile(goTool, work string, env []string, checkout, version string) ([]byte, error) {
	dir := checkout
	if dir == "" {
		cmd := exec.Command(goTool, "mod", "download", "-json", orochiModule+"@"+version)
		cmd.Dir = work
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		var mod struct{ Dir, Error string }
		jsonErr := json.Unmarshal(out, &mod)
		if err != nil || jsonErr != nil || mod.Dir == "" {
			msg := strings.TrimSpace(mod.Error)
			if msg == "" {
				msg = strings.TrimSpace(stderr.String())
			}
			if msg == "" && err != nil {
				msg = err.Error()
			}
			return nil, fmt.Errorf("go mod download %s@%s: %s", orochiModule, version, msg)
		}
		dir = mod.Dir
	}
	data, err := os.ReadFile(filepath.Join(dir, "cmd", "orochi", "default.pgo"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// orochiCheckout returns the absolute path of the checkout of orochi in
// dir, the directory of a go.mod of the module github.com/i2y/orochi.
func orochiCheckout(dir string) (string, error) {
	abs, err := absPath(dir)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(abs, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("-orochi %s: %v", dir, err)
	}
	if goModModule(data) != orochiModule {
		return "", fmt.Errorf("-orochi %s: the go.mod there is not that of %s", dir, orochiModule)
	}
	return abs, nil
}

// goModModule returns the module path of the go.mod data, "" if it names
// none.
func goModModule(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			if path, err := strconv.Unquote(fields[1]); err == nil {
				return path
			}
			return fields[1]
		}
	}
	return ""
}

// goDirective returns the go version of the go.mod data, "" if it has
// none.
func goDirective(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "go" {
			return fields[1]
		}
	}
	return ""
}

// defaultGoVersion is the go version of the module of the build when no
// checkout gives one: that of orochi's go.mod (TestDefaultGoVersion), which
// the version of orochi that the module requires needs.
const defaultGoVersion = "1.27"

// checkoutLink is the name of the link to the checkout of -orochi in the
// module of the build, which the replace directive names, so that the path
// of the checkout is not in the binary's build information.
const checkoutLink = "orochi"

// moduleFiles returns the go.mod of the module of the build, and its
// go.sum, nil if the go command is to write it: with a checkout, the go.mod
// requires orochi at any version and replaces it with the checkout, whose
// go.sum the module starts from.
func moduleFiles(cfg *config, checkout string) (goMod, goSum []byte, err error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// The module of the build of %s, which orochi-compile wrote.\n\nmodule app\n\n", filepath.Base(cfg.binary))
	if checkout == "" {
		fmt.Fprintf(&b, "go %s\n\nrequire %s %s\n", defaultGoVersion, orochiModule, cfg.version)
		return b.Bytes(), nil, nil
	}
	checkoutMod, err := os.ReadFile(filepath.Join(checkout, "go.mod"))
	if err != nil {
		return nil, nil, err
	}
	goVersion := goDirective(checkoutMod)
	if goVersion == "" {
		goVersion = defaultGoVersion
	}
	fmt.Fprintf(&b, "go %s\n\nrequire %s v0.0.0-00010101000000-000000000000\n\nreplace %s => ./%s\n", goVersion, orochiModule, orochiModule, checkoutLink)
	goSum, err = os.ReadFile(filepath.Join(checkout, "go.sum"))
	if errors.Is(err, fs.ErrNotExist) {
		return b.Bytes(), nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return b.Bytes(), goSum, nil
}

// linkCheckout makes the link to the checkout in the module work. Where
// the system cannot make the link (Windows without the privilege), the
// replace directive of go.mod names the checkout's path instead.
func linkCheckout(work, checkout string, goMod []byte) error {
	if err := os.Symlink(checkout, filepath.Join(work, checkoutLink)); err == nil {
		return nil
	}
	replaced := bytes.Replace(goMod, []byte("=> ./"+checkoutLink+"\n"), []byte("=> "+strconv.Quote(checkout)+"\n"), 1)
	return os.WriteFile(filepath.Join(work, "go.mod"), replaced, 0o644)
}

// binaryPackageDoc returns the doc comment of the package of the binary's
// compiled functions.
func binaryPackageDoc(cfg *config, prog *aot.Program, pkg string) string {
	return fmt.Sprintf(`// Package %[1]s is the Go that orochi-compile compiled from the functions
// of the Python program %[2]s, which the binary registers with orochi's
// runtime (github.com/i2y/orochi/aotrt). It is for github.com/i2y/orochi
// %[3]s only, which orochi-compile was built from.
//
// orochi-compile wrote it with
//
//	%[4]s
`, pkg, prog.Entry, cfg.version, cfg.command)
}

// mainSource returns main.go of the binary.
func mainSource(cfg *config, prog *aot.Program, folders []*packageFolder, goPackages []*goPackage) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, `%[1]s
// The binary of the Python program %[2]s, which orochi-compile built with
//
//	%[3]s
//
// for github.com/i2y/orochi %[4]s. It runs %[2]s as orochi %[2]s runs
// it (aotrt.Main), with the program's .py files, which program.zip holds,
// and its compiled functions, which package compiled registers.
package main

import (
	_ "embed"
	"os"

	"github.com/i2y/orochi/aotrt"
	"github.com/i2y/orochi/stdlib"
`, generatedHeader, prog.Entry, cfg.command, cfg.version)
	if cfg.counters {
		b.WriteString("\n\t\"app/compiled\"\n")
	} else {
		b.WriteString("\n\t_ \"app/compiled\"\n")
	}
	for _, p := range goPackages {
		fmt.Fprintf(&b, "\n\t// The module %s, which the program imports.\n\t_ %q\n", p.name, p.importPath)
	}
	b.WriteString(")\n")
	args := strconv.Quote(prog.Entry)
	for _, f := range folders {
		args += ", " + strconv.Quote(f.dir)
	}
	fmt.Fprintf(&b, `
// program is program.zip: the program's .py files, rooted at the directory
// of its entry script, and the packages of -path.
//
//go:embed program.zip
var program string

func main() {
	files, err := stdlib.OpenZip(program)
	if err != nil {
		panic("program.zip: " + err.Error())
	}
	status := aotrt.Main(stdlib.FS, files, %s)
`, args)
	if cfg.counters {
		b.WriteString(`	if name := os.Getenv("OROCHI_COMPILE_COUNTS"); name != "" {
		f, err := os.Create(name)
		if err == nil {
			err = compiled.WriteCounts(f)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			os.Stderr.WriteString("OROCHI_COMPILE_COUNTS: " + err.Error() + "\n")
		}
	}
`)
	}
	b.WriteString("\tos.Exit(status)\n}\n")
	return format.Source(b.Bytes())
}

// programFiles returns the files that the binary embeds: every .py file
// under root, but none of a directory whose name starts with "." or is
// __pycache__, of a virtual environment or of one of folders, by its path
// relative to root, and the sum of their sizes. It writes the virtual
// environments that it leaves out to w.
// A symbolic link to a file is embedded as the file, as zipapp's
// create_archive adds it; a link to a directory is not followed, as
// create_archive does not follow it, and a .py name that is not a regular
// file (a FIFO, a device) is left out.
func programFiles(root string, folders []*packageFolder, w io.Writer) ([]stdlibzip.File, int, error) {
	var files []stdlibzip.File
	size := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			if path == root {
				return nil
			}
			if isVirtualEnv(path) {
				fmt.Fprintf(w, "orochi-compile: left out the virtual environment %s\n", path)
				return filepath.SkipDir
			}
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(folders, func(f *packageFolder) bool { return f.source == resolved }) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".py") {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, stdlibzip.File{Name: filepath.ToSlash(rel), Data: data, ModTime: info.ModTime()})
		size += len(data)
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return files, size, nil
}

// checkEmbedded checks that the binary embeds every module of the program
// (those under a link to a directory are not).
func checkEmbedded(prog *aot.Program, files []stdlibzip.File) error {
	names := make(map[string]bool, len(files))
	for _, f := range files {
		names[f.Name] = true
	}
	for _, m := range prog.Modules {
		if !names[m.Path] {
			return fmt.Errorf("the program's module %s (%s) is not among the files to embed: a file under a symbolic link to a directory is not embedded", m.Names[0], m.Path)
		}
	}
	return nil
}

// writeBroken writes a line for each module of the program that does not
// compile: importing it raises the exception when the program runs, as in
// the interpreter.
func writeBroken(w io.Writer, prog *aot.Program) {
	for _, m := range prog.Broken {
		fmt.Fprintf(w, "orochi-compile: importing %s will raise %v\n", m.Path, m.Err)
	}
}
