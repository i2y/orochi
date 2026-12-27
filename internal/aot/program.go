package aot

// Whole-program discovery. This file follows imports statically, in the
// order of orochi's import system (CPython 3.15's BuiltinImporter,
// FrozenImporter and PathFinder), without executing any of the program.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/i2y/orochi/internal/aotprofile"
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/compiler"
	"github.com/i2y/orochi/internal/parser"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

// ProgramOptions are the import-system facts that PickProgram needs.
// internal/aot does not import internal/vm, so the caller supplies them.
type ProgramOptions struct {
	// BuiltinModules are the names of the built-in modules
	// (sys.builtin_module_names).
	BuiltinModules []string
	// FrozenModules are the names of the frozen modules, including frozen
	// aliases, exactly as the import system knows them.
	FrozenModules []string
	// StdlibModules are the standard-library top-level module names
	// (sys.stdlib_module_names). They decide whether a root namespace
	// package loses to the standard library, as a namespace package does to
	// a module later on sys.path.
	StdlibModules []string
	// Codecs decodes the sources whose coding cookie names an encoding
	// other than UTF-8, latin-1 and ASCII. Without it such a source does
	// not compile.
	Codecs tokenizer.Codecs
	// Types is the profile of a run of the program (orochi-compile -record),
	// or nil, and CodeHashes gives the hashes that it has of the code objects
	// of a file (vm.AOTProfileHashes).
	Types      *aotprofile.Profile
	CodeHashes func(path string, src []byte) (map[FuncKey][]string, error)
	// Refused are functions of the program that the interpreter runs, since
	// Generate has no code for them.
	Refused []*NotGenerated
	// Every accepts the functions that PickEvery does. For tests.
	Every bool
}

// ImportReason is why discovery did not follow an import.
type ImportReason string

const (
	// ImportBuiltin: the name is a built-in module.
	ImportBuiltin ImportReason = "builtin"
	// ImportFrozen: the name is a frozen module.
	ImportFrozen ImportReason = "frozen"
	// ImportStdlib: the name is a standard-library module (including a
	// namespace package that loses to one).
	ImportStdlib ImportReason = "standard-library"
	// ImportNotFound: no module of the name exists in the root.
	ImportNotFound ImportReason = "not-found"
	// ImportRelativeInScript: the importing module is the script __main__,
	// which has no package.
	ImportRelativeInScript ImportReason = "relative-in-script"
	// ImportRelativeNoPackage: the importing module is not the script but
	// has no package either (a top-level module rather than a package).
	ImportRelativeNoPackage ImportReason = "relative-without-package"
	// ImportRelativeBeyondTop: the relative import ascends beyond the
	// top-level package.
	ImportRelativeBeyondTop ImportReason = "relative-beyond-top-level"
	// ImportOutsideRoot: resolving the import would pick a file outside the
	// root (for example through a symbolic link).
	ImportOutsideRoot ImportReason = "outside-root"
	// ImportSyntaxError: the source of the name's module, or of one of its
	// packages, does not compile. The import raises the error when it runs.
	ImportSyntaxError ImportReason = "syntax-error"
	// ImportNonConstant: the ImportName instruction's operands are not the
	// compiler's constant level and fromlist. This is not expected of the
	// current compiler; it is recorded rather than guessed.
	ImportNonConstant ImportReason = "non-constant"
)

// UnfollowedImport is one import statement that discovery did not follow.
type UnfollowedImport struct {
	// Module is the importing module's display name (moduleDisplayName).
	Module string
	// Path is the importing file's path relative to the root.
	Path string
	// Line is the import statement's line in that file.
	Line int
	// Name is the absolute name whose resolution failed when one is known;
	// otherwise it is the source's dotted name (possibly empty for a bare
	// relative from-import).
	Name string
	// Reason is why the import was not followed.
	Reason ImportReason
}

// PickProgram discovers the modules of the program whose entry script is
// entry, following every ImportName instruction with constant operands in
// every code object of every discovered file, and picks the functions of
// the whole program. The root is entry's directory, as sys.path[0] is when
// orochi runs the script; the entry itself is the module __main__.
//
// Discovery never runs program code and never picks a file outside the
// root. A file reached under two import names appears once in
// Program.Modules.
func PickProgram(entry string, opts ProgramOptions) (*Program, error) {
	d, err := newProgramDiscovery(entry, opts)
	if err != nil {
		return nil, err
	}
	if err := d.discover(); err != nil {
		return nil, err
	}
	return d.pick()
}

// Format writes the report of every module of the program, then the imports
// that discovery did not follow and the modules that do not compile.
func (p *Program) Format(w io.Writer) {
	for _, m := range p.Modules {
		m.Report.Format(w)
	}
	if len(p.Unfollowed) != 0 {
		fmt.Fprintln(w, "unfollowed imports:")
	}
	for _, u := range p.Unfollowed {
		fmt.Fprintf(w, "%s:%d: %s: import %s not followed (%s)\n", u.Path, u.Line, u.Module, u.Name, u.Reason)
	}
	if len(p.Broken) != 0 {
		fmt.Fprintln(w, "modules that raise when the program imports them:")
	}
	for _, m := range p.Broken {
		fmt.Fprintf(w, "%s: %v\n", m.Path, m.Err)
	}
	if len(p.Stale) != 0 {
		fmt.Fprintln(w, "functions that changed since their types were recorded:")
	}
	for _, f := range p.Stale {
		fmt.Fprintf(w, "%s:%d: %s\n", f.Path, f.Line, f.Name)
	}
}

// String is the formatted report of the program.
func (p *Program) String() string {
	var b strings.Builder
	p.Format(&b)
	return b.String()
}

type programFile struct {
	abs        string
	path       string
	pathIsInit bool
	module     *ProgramModule
	src        []byte
	ast        *ast.Module
	code       *bytecode.Code
	imports    []importUse
	unit       *pickUnit
	scope      *classScope // made by programPick.scopeOf
	processed  map[string]bool
}

func moduleDisplayName(names []string) string {
	for _, name := range names {
		if name != "__main__" {
			return name
		}
	}
	if len(names) != 0 {
		return names[0]
	}
	return ""
}

func (f *programFile) displayName() string { return moduleDisplayName(f.module.Names) }

func (f *programFile) packageName() string {
	name := f.displayName()
	if name == "__main__" {
		return ""
	}
	return packageOfModule(name, f.pathIsInit)
}

type resolution struct {
	external       ImportReason // "" when the name resolves in the program
	files          []*programFile
	final          *programFile // nil for a namespace package
	finalIsPackage bool         // regular or namespace package
}

type childKind uint8

const (
	childNone childKind = iota
	childModule
	childPackage
	childNamespace
)

var errOutsideRoot = errors.New("aot: file outside the program root")

type programDiscovery struct {
	root     string
	entry    string
	opts     ProgramOptions
	builtins map[string]bool
	frozen   map[string]bool
	stdlib   map[string]bool

	byPath map[string]*programFile
	byName map[string]*programFile
	order  []*programFile
	queue  []*programFile

	unfollowed []UnfollowedImport
	seenBad    map[string]bool

	// broken are the modules whose source does not compile, by path, and
	// brokenOrder the same in the order in which discovery found them.
	broken      map[string]*BrokenModule
	brokenOrder []*BrokenModule
}

func newProgramDiscovery(entry string, opts ProgramOptions) (*programDiscovery, error) {
	abs, err := filepath.Abs(entry)
	if err != nil {
		return nil, fmt.Errorf("aot: entry %q: %w", entry, err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("aot: entry %q: %w", entry, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("aot: entry %q is not a regular file", entry)
	}
	d := &programDiscovery{
		root:     filepath.Dir(abs),
		entry:    abs,
		opts:     opts,
		builtins: nameSet(opts.BuiltinModules),
		frozen:   nameSet(opts.FrozenModules),
		stdlib:   nameSet(opts.StdlibModules),
		byPath:   map[string]*programFile{},
		byName:   map[string]*programFile{},
		seenBad:  map[string]bool{},
		broken:   map[string]*BrokenModule{},
	}
	return d, nil
}

func nameSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

func (d *programDiscovery) discover() error {
	if _, err := d.addFile(d.entry, "__main__"); err != nil {
		// The program cannot run without its entry.
		if broken := (*BrokenModule)(nil); errors.As(err, &broken) {
			return broken.Err
		}
		return err
	}
	for head := 0; head < len(d.queue); head++ {
		f := d.queue[head]
		pkg := f.packageName()
		if f.processed[pkg] {
			continue
		}
		f.processed[pkg] = true
		for _, u := range f.imports {
			if err := d.follow(f, pkg, u); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *programDiscovery) follow(f *programFile, packageName string, u importUse) error {
	display := f.displayName()
	if !u.Constant {
		d.recordUnfollowed(f, display, u, u.Name, ImportNonConstant)
		return nil
	}
	name, ok := resolveAbsoluteName(u.Name, packageName, u.Level)
	if !ok {
		reason := ImportRelativeNoPackage
		if display == "__main__" {
			reason = ImportRelativeInScript
		} else if packageName != "" {
			reason = ImportRelativeBeyondTop
		}
		d.recordUnfollowed(f, display, u, u.Name, reason)
		return nil
	}
	res, err := d.resolve(name)
	if err != nil {
		return err
	}
	if res.external != "" {
		d.recordUnfollowed(f, display, u, name, res.external)
		return nil
	}
	// _handle_fromlist imports a submodule P.x for `from P import x` when P
	// is a package without an attribute x. Attribute existence is dynamic,
	// so discovery treats every non-star fromlist item as a potential
	// submodule. Extra files this adds are still files the program can
	// import; no program code is run.
	if res.finalIsPackage {
		for _, item := range u.Fromlist {
			if item == "*" {
				continue
			}
			if _, err := d.resolve(name + "." + item); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *programDiscovery) recordUnfollowed(f *programFile, display string, u importUse, name string, reason ImportReason) {
	key := f.path + "\x00" + fmt.Sprint(u.Line) + "\x00" + name + "\x00" + string(reason)
	if d.seenBad[key] {
		return
	}
	d.seenBad[key] = true
	d.unfollowed = append(d.unfollowed, UnfollowedImport{
		Module: display, Path: f.path, Line: u.Line, Name: name, Reason: reason,
	})
}

// resolve resolves an absolute dotted name as CPython's meta path does for
// a program whose only known path entry is the root: built-in and frozen
// modules first, then the root's FileFinder. Every intermediate package or
// module file is added to the program before the next part is resolved.
func (d *programDiscovery) resolve(name string) (resolution, error) {
	var res resolution
	if name == "__main__" {
		if f := d.byName["__main__"]; f != nil {
			res.files = append(res.files, f)
			res.final = f
			res.finalIsPackage = f.pathIsInit
			return res, nil
		}
	}
	if strings.HasPrefix(name, "__main__.") {
		res.external = ImportNotFound
		return res, nil
	}
	parts := strings.Split(name, ".")
	dir := d.root
	for i, part := range parts {
		prefix := strings.Join(parts[:i+1], ".")
		if d.builtins[prefix] {
			res.external = ImportBuiltin
			return res, nil
		}
		if d.frozen[prefix] {
			res.external = ImportFrozen
			return res, nil
		}
		childPath, kind := findImportChild(dir, part)
		if kind == childNone {
			if i == 0 && d.stdlib[part] {
				res.external = ImportStdlib
			} else {
				res.external = ImportNotFound
			}
			return res, nil
		}
		if kind == childNamespace && i == 0 && d.stdlib[part] {
			res.external = ImportStdlib
			return res, nil
		}
		last := i == len(parts)-1
		switch kind {
		case childModule, childPackage:
			f, err := d.addFile(childPath, prefix)
			if errors.Is(err, errOutsideRoot) {
				res.external = ImportOutsideRoot
				return res, nil
			}
			if broken := (*BrokenModule)(nil); errors.As(err, &broken) {
				res.external = ImportSyntaxError
				return res, nil
			}
			if err != nil {
				return res, err
			}
			res.files = append(res.files, f)
			if last {
				res.final = f
				res.finalIsPackage = kind == childPackage
			} else {
				if kind != childPackage {
					res.external = ImportNotFound
					return res, nil
				}
				dir = filepath.Join(dir, part)
			}
		case childNamespace:
			if last {
				res.finalIsPackage = true
			}
			dir = filepath.Join(dir, part)
		}
	}
	return res, nil
}

// findImportChild applies the root FileFinder's ordering in one directory:
// a regular package (name/__init__.py) before a module (name.py), and a
// namespace directory only when neither exists.
func findImportChild(dir, part string) (string, childKind) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", childNone
	}
	var haveDir, haveModule bool
	for _, ent := range entries {
		if ent.Name() != part && ent.Name() != part+".py" {
			continue
		}
		full := filepath.Join(dir, ent.Name())
		info, err := os.Stat(full)
		if err != nil {
			continue
		}
		if ent.Name() == part && info.IsDir() {
			haveDir = true
		}
		if ent.Name() == part+".py" && info.Mode().IsRegular() {
			haveModule = true
		}
	}
	if haveDir {
		pkg := filepath.Join(dir, part)
		if info, err := os.Stat(filepath.Join(pkg, "__init__.py")); err == nil && info.Mode().IsRegular() {
			return filepath.Join(pkg, "__init__.py"), childPackage
		}
	}
	if haveModule {
		return filepath.Join(dir, part+".py"), childModule
	}
	if haveDir {
		return filepath.Join(dir, part), childNamespace
	}
	return "", childNone
}

func (d *programDiscovery) addFile(path, moduleName string) (*programFile, error) {
	abs := filepath.Clean(path)
	if !filepath.IsAbs(abs) {
		var err error
		abs, err = filepath.Abs(abs)
		if err != nil {
			return nil, err
		}
	}
	key := abs
	if f := d.byPath[key]; f != nil {
		seen := false
		for _, name := range f.module.Names {
			seen = seen || name == moduleName
		}
		if !seen {
			f.module.Names = append(f.module.Names, moduleName)
			if d.byName[moduleName] == nil {
				d.byName[moduleName] = f
			}
			// The same file can execute under names with different packages.
			// Queue it again; process skips a package context it has seen.
			d.queue = append(d.queue, f)
		}
		return f, nil
	}
	if broken := d.broken[key]; broken != nil {
		return nil, broken
	}
	rel, err := filepath.Rel(d.root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, errOutsideRoot
	}
	// A symbolic link inside the root can point outside it. Such a file is
	// never picked.
	if realRoot, err1 := filepath.EvalSymlinks(d.root); err1 == nil {
		if realFile, err2 := filepath.EvalSymlinks(abs); err2 == nil {
			rrel, err3 := filepath.Rel(realRoot, realFile)
			if err3 != nil || rrel == ".." || strings.HasPrefix(rrel, ".."+string(filepath.Separator)) || filepath.IsAbs(rrel) {
				return nil, errOutsideRoot
			}
		}
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("aot: %s: %w", abs, err)
	}
	rel = filepath.ToSlash(rel)
	mod, code, err := compileModuleSource(rel, src, d.opts.Codecs)
	if err != nil {
		broken := &BrokenModule{Path: rel, Err: err}
		d.broken[key] = broken
		d.brokenOrder = append(d.brokenOrder, broken)
		return nil, broken
	}
	f := &programFile{
		abs:        abs,
		path:       rel,
		pathIsInit: filepath.Base(abs) == "__init__.py",
		module:     &ProgramModule{Names: []string{moduleName}, Path: rel},
		src:        src,
		ast:        mod,
		code:       code,
		processed:  map[string]bool{},
	}
	f.imports = scanImportUses(code, true)
	d.byPath[key] = f
	if d.byName[moduleName] == nil {
		d.byName[moduleName] = f
	}
	d.order = append(d.order, f)
	d.queue = append(d.queue, f)
	return f, nil
}

// compileModuleSource parses and compiles source exactly as Pick does.
func compileModuleSource(filename string, src []byte, codecs tokenizer.Codecs) (*ast.Module, *bytecode.Code, error) {
	if bytes.IndexByte(src, 0) >= 0 {
		// compile() and importlib refuse such a source; the parser reads up
		// to the first null byte.
		return nil, nil, pyerr.New("SyntaxError", "source code string cannot contain null bytes")
	}
	flags := parser.PyCF_SOURCE_IS_UTF8
	mod, exc := parser.ParseString(src, filename, parser.Py_file_input,
		&parser.PyCompilerFlags{CfFlags: flags, CfFeatureVersion: parser.PY_MINOR_VERSION},
		&parser.ParserOptions{Codecs: codecs})
	if exc != nil {
		return nil, nil, exc
	}
	code, exc := compiler.Compile(mod, filename, "exec", &flags, 0, nil, nil)
	if exc != nil {
		return nil, nil, exc
	}
	m, ok := mod.(*ast.Module)
	if !ok {
		return nil, nil, fmt.Errorf("aot: %s: the parser returned %T, not a module", filename, mod)
	}
	return m, code, nil
}

func (d *programDiscovery) pick() (*Program, error) {
	pp := &programPick{files: d.order, byName: map[string]*programFile{}}
	for _, f := range d.order {
		for _, name := range f.module.Names {
			if pp.byName[name] == nil {
				pp.byName[name] = f
			}
		}
	}
	var units []*pickUnit
	for _, f := range d.order {
		unit := preparePickUnit(f.path, f.ast, f.code, pp, f)
		f.unit = unit
		units = append(units, unit)
		pp.units = append(pp.units, unit)
	}
	for _, r := range d.opts.Refused {
		for _, unit := range units {
			for _, c := range unit.cands {
				if c.refused == nil && unit.file.module.Path == r.Path && (FuncKey{c.code.QualName, c.code.FirstLineNo}) == r.Key {
					c.refused = &rejection{reason: ReasonNotGenerated, msg: r.Err.Error(), pc: -1, line: c.def.line}
				}
			}
		}
	}
	classes := linkClasses(units)
	var profile *types
	if d.opts.Types != nil {
		var err error
		if profile, err = newTypes(d.opts.Types, pp, d.opts.CodeHashes); err != nil {
			return nil, err
		}
		if err := guessParams(units, profile); err != nil {
			return nil, err
		}
	}
	analyzeLinked(units, classes)
	choose(units, classes, func(units []*pickUnit) { acceptMixed(units, d.opts.Every) })
	for _, f := range d.order {
		f.module.Report = f.unit.rep
	}
	mods := make([]*ProgramModule, len(d.order))
	for i, f := range d.order {
		mods[i] = f.module
	}
	entryRel, err := filepath.Rel(d.root, d.entry)
	if err != nil {
		return nil, err
	}
	prog := &Program{
		Root:       d.root,
		Entry:      filepath.ToSlash(entryRel),
		Modules:    mods,
		Unfollowed: append([]UnfollowedImport(nil), d.unfollowed...),
		Broken:     d.brokenOrder,
	}
	if profile != nil {
		prog.Stale = profile.stale
	}
	return prog, nil
}
