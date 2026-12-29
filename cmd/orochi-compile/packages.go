package main

// The packages of -path: the folders of installed packages (site-packages)
// whose files go into the binary behind the program's own.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/stdlib"
)

// packagesDir is the directory of the program's files that holds the packages
// of the first -path; the others have a number behind it. No directory of the
// program's own has such a name in the binary: those that start with "." are
// not embedded.
const packagesDir = ".site-packages"

// A goPackage is a module of orochi that a Go program has only when it imports
// a Go package for it, which the binary does when the program imports the
// module. One with a version is the module of a distribution whose extension
// module cannot be loaded: the binary takes its Python files from orochi too,
// in place of those of a -path.
type goPackage struct {
	name       string // the module, also the name of the distribution unless dist is set
	dist       string // the name of the distribution
	version    string // of the distribution, or ""
	importPath string // what the binary imports for it
	anyVersion bool   // it takes the place of every version: no package needs an exact one
}

var goPackages = []goPackage{
	{name: "pydantic_core", version: "2.50.5", importPath: orochiModule + "/pydantic"},
	{name: "cryptography", version: "46.0.3", importPath: orochiModule + "/cryptography"},
	{name: "asyncpg", version: "0.32.0", importPath: orochiModule + "/asyncpg"},
	{name: "greenlet", version: "3.5.6", importPath: orochiModule + "/greenlet", anyVersion: true},
	{name: "rpds", dist: "rpds-py", version: "2026.12.2", importPath: orochiModule + "/rpds", anyVersion: true},
	{name: "orochi.serve", importPath: orochiModule + "/serve"},
}

func (p *goPackage) distribution() string {
	if p.dist != "" {
		return p.dist
	}
	return p.name
}

// goPackageOf returns the package of goPackages that has the entry name of a
// folder of packages, as its module or its .dist-info directory, or nil. For
// the latter, version is that in the name.
func goPackageOf(name string) (p *goPackage, version string) {
	stem, isInfo := strings.CutSuffix(name, ".dist-info")
	if isInfo {
		stem, version, _ = strings.Cut(stem, "-")
	}
	for i := range goPackages {
		p := &goPackages[i]
		name := p.name
		if isInfo {
			name = strings.ReplaceAll(p.distribution(), "-", "_")
		}
		if p.version != "" && name == stem {
			return p, version
		}
	}
	return nil, ""
}

// packageFolder is what the binary takes of one -path.
type packageFolder struct {
	source     string // the folder
	dir        string // its directory in the binary
	files      []stdlibzip.File
	size       int
	extensions []string // the extension modules, which are left out
	// goPackages are the packages of goPackages that the folder has. The
	// binary has them even if no file imports them: SQLAlchemy imports the
	// driver that the URL of a database names.
	goPackages []*goPackage
	links      []string // the .pth files, which are not followed
	replaced   []string // the packages of another version than orochi's own
}

// packageFolders reads the folders of -path. root is the program's root.
func packageFolders(paths []string, root string) ([]*packageFolder, error) {
	var folders []*packageFolder
	for i, p := range paths {
		source, err := absPath(p)
		if err != nil {
			return nil, err
		}
		if source, err = filepath.EvalSymlinks(source); err != nil {
			return nil, fmt.Errorf("-path %s: %w", p, err)
		}
		if isVirtualEnv(source) {
			message := fmt.Sprintf("-path %s: this is a virtual environment", p)
			if found, _ := filepath.Glob(filepath.Join(source, "lib", "python3.*", "site-packages")); len(found) != 0 {
				message += ": give its folder of packages, " + filepath.Join(p, strings.TrimPrefix(found[0], source))
			}
			return nil, errors.New(message)
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil && resolved == source {
			return nil, fmt.Errorf("-path %s: this is the program's own directory, which is in the binary already", p)
		}
		f := &packageFolder{source: source, dir: packagesDir}
		if i > 0 {
			f.dir = fmt.Sprintf("%s-%d", packagesDir, i+1)
		}
		if err := f.read(); err != nil {
			return nil, fmt.Errorf("-path %s: %w", p, err)
		}
		folders = append(folders, f)
	}
	return folders, nil
}

// isVirtualEnv reports whether dir is the root of a virtual environment.
func isVirtualEnv(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "pyvenv.cfg"))
	return err == nil && info.Mode().IsRegular()
}

// read reads the files of the folder.
func (f *packageFolder) read() error {
	entries, err := os.ReadDir(f.source)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "pip" || strings.HasPrefix(name, "pip-") && strings.HasSuffix(name, ".dist-info") {
			// pip installs packages into a folder, and a binary has none.
			continue
		}
		if p, version := goPackageOf(name); p != nil {
			if version != "" && version != p.version {
				if !p.anyVersion {
					return fmt.Errorf("%s has %s %s, and orochi has %s: install the version that goes with it", f.source, p.distribution(), version, p.version)
				}
				f.replaced = append(f.replaced, fmt.Sprintf("%s %s: %s %s is a part of orochi and takes its place", p.distribution(), version, p.distribution(), p.version))
			}
			if !slices.Contains(f.goPackages, p) {
				f.goPackages = append(f.goPackages, p)
			}
			continue
		}
		if strings.HasSuffix(name, ".pth") {
			f.links = append(f.links, name)
			continue
		}
		// An installer may make links to the packages, or to their files, in a
		// cache of its own.
		source := filepath.Join(f.source, name)
		info, err := os.Stat(source)
		if err != nil {
			return err
		}
		if (name == "bin" || name == "Scripts") && info.IsDir() {
			if _, err := os.Stat(filepath.Join(source, "__init__.py")); err != nil {
				continue // the commands of the packages
			}
		}
		if source, err = filepath.EvalSymlinks(source); err != nil {
			return err
		}
		err = filepath.WalkDir(source, func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(source, file)
			if err != nil {
				return err
			}
			return f.add(path.Join(name, filepath.ToSlash(rel)), file, d)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// add adds the file or directory at file, whose path in the folder is name.
func (f *packageFolder) add(name, file string, d fs.DirEntry) error {
	base := path.Base(name)
	if d.IsDir() {
		if base == "__pycache__" {
			return filepath.SkipDir
		}
		return nil
	}
	if isExtension(base) {
		f.extensions = append(f.extensions, name)
		return nil
	}
	if leftOut(name) {
		return nil
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	f.files = append(f.files, stdlibzip.File{Name: f.dir + "/" + name, Data: data, ModTime: info.ModTime()})
	f.size += len(data)
	return nil
}

// isExtension reports whether a file is a library of machine code.
func isExtension(base string) bool {
	switch path.Ext(base) {
	case ".so", ".pyd", ".dylib", ".dll":
		return true
	}
	return strings.Contains(base, ".so.") // libz.so.1
}

// leftOut reports whether no program reads the file name of a folder of
// packages when it runs: what is for type checkers, compilers and installers.
// direct_url.json and uv's files can also have paths of this machine.
func leftOut(name string) bool {
	base := path.Base(name)
	switch path.Ext(base) {
	case ".pyc", ".pyo", ".pyi", ".a", ".o", ".lib":
		return true
	}
	switch base {
	case "py.typed", ".DS_Store":
		return true
	}
	if strings.HasSuffix(path.Dir(name), ".dist-info") {
		switch base {
		case "INSTALLER", "REQUESTED", "direct_url.json", "uv_cache.json", "uv_build.json":
			return true
		}
	}
	return false
}

// writeFolders writes a line for each folder and for what it lacks.
func writeFolders(w io.Writer, folders []*packageFolder) {
	for _, f := range folders {
		fmt.Fprintf(w, "orochi-compile: embedded %d files of packages under %s, %d bytes\n", len(f.files), f.source, f.size)
		if len(f.extensions) != 0 {
			fmt.Fprintf(w, "orochi-compile: left out %d extension modules, which orochi cannot load; an import of one raises ModuleNotFoundError: %s\n",
				len(f.extensions), strings.Join(f.extensions, ", "))
		}
		for _, s := range f.replaced {
			fmt.Fprintf(w, "orochi-compile: left out %s\n", s)
		}
		if len(f.links) != 0 {
			fmt.Fprintf(w, "orochi-compile: did not follow %s: give the folders of packages that are installed in place (editable) with a -path of their own\n",
				strings.Join(f.links, ", "))
		}
	}
}

// withBytecode returns files and the bytecode of the .py files among them,
// which the importer runs in place of compiling them at each start. A file
// that does not compile has none: its import raises the SyntaxError. The
// bytecode is stored without compression: the binary is larger, but its
// interpreters share the strs and tables in it (stdlib.OpenZip).
func withBytecode(files []stdlibzip.File) ([]stdlibzip.File, error) {
	c, err := stdlibzip.NewCompiler(stdlib.FS)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	out := slices.Clone(files)
	for _, f := range files {
		if !strings.HasSuffix(f.Name, ".py") {
			continue
		}
		if pyc, err := c.Pyc(f.Name, f.Data); err == nil {
			out = append(out, stdlibzip.File{Name: stdlibzip.PycName(f.Name), Data: pyc, Stored: true, ModTime: f.ModTime})
		}
	}
	return out, nil
}

// neededGoPackages returns the packages of goPackages that a file imports or
// that one of the folders has.
func neededGoPackages(files []stdlibzip.File, folders []*packageFolder) []*goPackage {
	needed := importedGoPackages(files)
	for _, f := range folders {
		for _, p := range f.goPackages {
			if !slices.Contains(needed, p) {
				needed = append(needed, p)
			}
		}
	}
	return needed
}

// importedGoPackages returns the packages of goPackages that a file imports.
func importedGoPackages(files []stdlibzip.File) []*goPackage {
	var found []*goPackage
	for i := range goPackages {
		p := &goPackages[i]
		parts := strings.Split(p.name, ".")
		if slices.ContainsFunc(files, func(f stdlibzip.File) bool {
			// The parts of the name may be apart: from orochi import serve.
			for _, part := range parts {
				if !bytes.Contains(f.Data, []byte(part)) {
					return false
				}
			}
			return strings.HasSuffix(f.Name, ".py") && aot.ImportsModule(f.Name, f.Data, p.name)
		}) {
			found = append(found, p)
		}
	}
	return found
}
