package progfiles

// The packages of --path: the folders of installed packages (site-packages)
// whose files go into the executable behind the program's own.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/pyimports"
	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/version"
)

// packagesDir is the directory of the program's files that holds the packages
// of the first folder; the others have a number behind it. No directory of the
// program's own has such a name in the executable: those that start with "." are
// not embedded.
const packagesDir = ".site-packages"

// A GoPackage is a module of orochi that a Go program has only when it imports
// a Go package for it, which the binary of orochi-compile does when the program
// imports the module, and the orochi command unless it is built with the tag.
// One with a version is the module of a distribution whose extension
// module cannot be loaded: the executable takes its Python files from orochi too,
// in place of those of a folder.
type GoPackage struct {
	Name       string // the module, also the name of the distribution unless dist is set
	ImportPath string // what a Go program imports for it
	Tag        string // the build tag that leaves it out of the orochi command
	dist       string // the name of the distribution
	version    string // of the distribution, or ""
	anyVersion bool   // it takes the place of every version: no package needs an exact one
}

var goPackages = []GoPackage{
	{Name: "pydantic_core", version: "2.50.5", ImportPath: version.Module + "/pydantic", Tag: "orochi_nopydantic"},
	{Name: "cryptography", version: "46.0.3", ImportPath: version.Module + "/cryptography", Tag: "orochi_nocryptography"},
	{Name: "asyncpg", version: "0.32.0", ImportPath: version.Module + "/asyncpg", Tag: "orochi_noasyncpg"},
	{Name: "greenlet", version: "3.5.6", ImportPath: version.Module + "/greenlet", Tag: "orochi_nogreenlet", anyVersion: true},
	{Name: "rpds", dist: "rpds-py", version: "2026.12.2", ImportPath: version.Module + "/rpds", Tag: "orochi_norpds", anyVersion: true},
	{Name: "orochi.serve", ImportPath: version.Module + "/serve", Tag: "orochi_noserve"},
}

func (p *GoPackage) distribution() string {
	if p.dist != "" {
		return p.dist
	}
	return p.Name
}

// goPackageOf returns the package of goPackages that has the entry name of a
// folder of packages, as its module or its .dist-info directory, or nil. For
// the latter, version is that in the name.
func goPackageOf(name string) (p *GoPackage, version string) {
	stem, isInfo := strings.CutSuffix(name, ".dist-info")
	if isInfo {
		stem, version, _ = strings.Cut(stem, "-")
	}
	for i := range goPackages {
		p := &goPackages[i]
		name := p.Name
		if isInfo {
			name = strings.ReplaceAll(p.distribution(), "-", "_")
		}
		if p.version != "" && name == stem {
			return p, version
		}
	}
	return nil, ""
}

// A Folder is what the executable takes of one folder of packages.
type Folder struct {
	Source     string // the folder
	Dir        string // its directory in the executable
	Files      []stdlibzip.File
	size       int
	extensions []string // the extension modules, which are left out
	// goPackages are the packages of goPackages that the folder has. The
	// executable has them even if no file imports them: SQLAlchemy imports the
	// driver that the URL of a database names.
	goPackages []*GoPackage
	links      []string // the .pth files, which are not followed
	replaced   []string // the packages of another version than orochi's own

	environment bool // one of Collector.Environment
}

// Folders reads the folders of packages: those of c.Environment, and paths, the
// values of --path. root is the program's root.
func (c *Collector) Folders(ctx context.Context, paths []string, root string) ([]*Folder, error) {
	var folders []*Folder
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	add := func(f *Folder) error {
		f.Dir = packagesDir
		if n := len(folders); n > 0 {
			f.Dir = fmt.Sprintf("%s-%d", packagesDir, n+1)
		}
		if err := f.read(ctx); err != nil {
			return err
		}
		if !f.environment || len(f.Files) != 0 || len(f.goPackages) != 0 || len(f.links) != 0 {
			folders = append(folders, f)
		}
		return nil
	}
	for _, p := range c.Environment {
		source, err := filepath.EvalSymlinks(p)
		if err != nil || source == realRoot || slices.ContainsFunc(folders, func(f *Folder) bool { return f.Source == source }) {
			continue
		}
		if err := add(&Folder{Source: source, environment: true}); err != nil {
			return nil, fmt.Errorf("the packages of this environment: %w", err)
		}
	}
	for _, p := range paths {
		source, err := absPath(p)
		if err != nil {
			return nil, err
		}
		if source, err = filepath.EvalSymlinks(source); err != nil {
			return nil, fmt.Errorf("%spath %s: %w", c.Dash, p, err)
		}
		if isVirtualEnv(source) {
			message := fmt.Sprintf("%spath %s: this is a virtual environment", c.Dash, p)
			if found, _ := filepath.Glob(filepath.Join(source, "lib", "python3.*", "site-packages")); len(found) != 0 {
				message += ": give its folder of packages, " + filepath.Join(p, strings.TrimPrefix(found[0], source))
			}
			return nil, errors.New(message)
		}
		if realRoot == source {
			return nil, fmt.Errorf("%spath %s: this is the program's own directory, which is in the binary already", c.Dash, p)
		}
		if slices.ContainsFunc(folders, func(f *Folder) bool { return f.environment && f.Source == source }) {
			continue
		}
		if err := add(&Folder{Source: source}); err != nil {
			return nil, fmt.Errorf("%spath %s: %w", c.Dash, p, err)
		}
	}
	return folders, nil
}

// Links returns the .pth files of the folder, which are not followed: those of
// packages that are installed in place, for example.
func (f *Folder) Links() []string { return f.links }

// isVirtualEnv reports whether dir is the root of a virtual environment.
func isVirtualEnv(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "pyvenv.cfg"))
	return err == nil && info.Mode().IsRegular()
}

// read reads the files of the folder.
func (f *Folder) read(ctx context.Context) error {
	entries, err := os.ReadDir(f.Source)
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
					return fmt.Errorf("%s has %s %s, and orochi has %s: install the version that goes with it", f.Source, p.distribution(), version, p.version)
				}
				f.replaced = append(f.replaced, fmt.Sprintf("%s %s: %s %s is a part of orochi and takes its place", p.distribution(), version, p.distribution(), p.version))
			}
			if !slices.Contains(f.goPackages, p) {
				f.goPackages = append(f.goPackages, p)
			}
			continue
		}
		if strings.HasSuffix(name, ".pth") {
			// These two name no folder: they start code of virtualenv and
			// setuptools, for the environment alone.
			if !f.environment || name != "_virtualenv.pth" && name != "distutils-precedence.pth" {
				f.links = append(f.links, name)
			}
			continue
		}
		// An installer may make links to the packages, or to their files, in a
		// cache of its own.
		source := filepath.Join(f.Source, name)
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
			return f.add(ctx, path.Join(name, filepath.ToSlash(rel)), file, d)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// add adds the file or directory at file, whose path in the folder is name.
func (f *Folder) add(ctx context.Context, name, file string, d fs.DirEntry) error {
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
	data, info, err := ReadFile(ctx, file)
	if errors.Is(err, errNotRegular) {
		return nil
	}
	if err != nil {
		return err
	}
	f.Files = append(f.Files, stdlibzip.File{Name: f.Dir + "/" + name, Data: data, ModTime: info.ModTime()})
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

// LogFolders writes a line for each folder and for what it lacks.
func (c *Collector) LogFolders(folders []*Folder) {
	for _, f := range folders {
		c.logf("embedded %d files of packages under %s, %d bytes", len(f.Files), f.Source, f.size)
		if len(f.extensions) != 0 {
			c.logf("left out %d extension modules, which orochi cannot load; an import of one raises ModuleNotFoundError: %s",
				len(f.extensions), strings.Join(f.extensions, ", "))
		}
		for _, s := range f.replaced {
			c.logf("left out %s", s)
		}
		if len(f.links) != 0 {
			c.logf("did not follow %s: give the folders of packages that are installed in place (editable) with a %spath of their own",
				strings.Join(f.links, ", "), c.Dash)
		}
	}
}

// NeededGoPackages returns the Go packages that a file imports or that one of
// the folders has.
func NeededGoPackages(files []stdlibzip.File, folders []*Folder) []*GoPackage {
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
func importedGoPackages(files []stdlibzip.File) []*GoPackage {
	var found []*GoPackage
	for i := range goPackages {
		p := &goPackages[i]
		parts := strings.Split(p.Name, ".")
		if slices.ContainsFunc(files, func(f stdlibzip.File) bool {
			// The parts of the name may be apart: from orochi import serve.
			for _, part := range parts {
				if !bytes.Contains(f.Data, []byte(part)) {
					return false
				}
			}
			return strings.HasSuffix(f.Name, ".py") && pyimports.Imports(f.Name, f.Data, p.Name)
		}) {
			found = append(found, p)
		}
	}
	return found
}
