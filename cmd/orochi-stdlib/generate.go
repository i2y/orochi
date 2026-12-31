package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// generate chooses the modules that cfg asks for and writes stdlib.zip,
// stdlib.go and modules.txt. It returns a line saying what it wrote.
func generate(cfg *config) (string, error) {
	pkg := cfg.pkg
	if pkg == "" {
		abs, err := filepath.Abs(cfg.out)
		if err != nil {
			return "", err
		}
		pkg = filepath.Base(abs)
		if !token.IsIdentifier(pkg) || pkg == "_" {
			return "", fmt.Errorf("the directory's name %q is not a package name: give one with -pkg", pkg)
		}
	} else if !token.IsIdentifier(pkg) || pkg == "_" {
		return "", fmt.Errorf("-pkg %s: not a package name", pkg)
	}
	lib, err := newLibrary(stdlib.FS)
	if err != nil {
		return "", err
	}
	c := &chooser{lib: lib, exclude: cfg.exclude, chosen: make(map[string]*choice), mains: make(map[string]bool)}
	if err := checkNames(cfg, c); err != nil {
		return "", err
	}
	files, err := programFiles(cfg.paths)
	if err != nil {
		return "", err
	}

	// The roots: the start-up modules, -m, -include and -run.
	startup, err := startupFiles(cfg.site, cfg.stderr)
	if err != nil {
		return "", fmt.Errorf("starting an interpreter: %w", err)
	}
	startupModules := make(map[string]bool)
	for _, name := range lib.moduleNames(startup) {
		if x := c.excluded(name); x != "" {
			return "", fmt.Errorf("-exclude %s: the interpreter imports %s at start-up", x, name)
		}
		startupModules[name] = true
		c.add(name, "start-up")
	}
	if !startupModules["encodings"] {
		return "", errors.New("found no encodings package among the modules imported at start-up")
	}
	for _, name := range cfg.modules {
		// As python -m does, -m runs a package's __main__ as __main__,
		// and another module itself.
		c.add(name, "-m "+name)
		main := name
		if lib.modules[name].pkg {
			main = name + ".__main__"
			c.add(main, "-m "+name)
		}
		c.mains[main] = true
	}
	for _, item := range cfg.include {
		if pkg, ok := strings.CutSuffix(item, ".*"); ok {
			c.add(pkg, "-include "+item)
			for _, name := range lib.submodules(pkg) {
				c.add(name, "-include "+item)
			}
		} else {
			c.add(item, "-include "+item)
		}
	}
	for _, r := range cfg.runs {
		recorded, err := runFiles(r, cfg)
		if err != nil {
			return "", err
		}
		for _, name := range lib.moduleNames(recorded) {
			c.add(name, "-run "+r.args[0])
		}
	}

	// The imports of the program's files and of the chosen modules.
	a, err := newAnalyzer(cfg.stderr)
	if err != nil {
		return "", fmt.Errorf("starting the analysis: %w", err)
	}
	for _, f := range files {
		names, err := a.importsOf(f.source, f.name, "", false, true)
		if err != nil {
			a.close()
			return "", fmt.Errorf("analyzing %s: %w", f.name, err)
		}
		for _, name := range names {
			c.addImport(name, "imported by "+f.name)
		}
	}
	err = c.follow(a.importsOf)
	if closeErr := a.close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	chosen := c.sorted()

	sizes, zipFiles, err := libraryFiles(chosen, startupModules, cfg.pyc)
	if err != nil {
		return "", err
	}
	var zipData bytes.Buffer
	if err := stdlibzip.Write(context.Background(), &zipData, zipFiles); err != nil {
		return "", err
	}
	goSource, err := packageSource(pkg, cfg)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(cfg.out, 0o755); err != nil {
		return "", err
	}
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"stdlib.zip", zipData.Bytes()},
		{"stdlib.go", goSource},
		{"modules.txt", modulesText(chosen, sizes, cfg.pyc, zipData.Len())},
	} {
		if err := writeFile(filepath.Join(cfg.out, f.name), f.data); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("wrote %s: %d modules, %d bytes", filepath.Join(cfg.out, "stdlib.zip"), len(chosen), zipData.Len()), nil
}

// checkNames checks that the modules of -m, -include and -exclude are
// modules of the library, and that -exclude leaves out none of the others.
func checkNames(cfg *config, c *chooser) error {
	for _, name := range cfg.exclude {
		if c.lib.modules[name] == nil {
			return fmt.Errorf("-exclude %s: no such module in the standard library", name)
		}
	}
	for _, name := range cfg.modules {
		if c.lib.modules[name] == nil {
			return fmt.Errorf("-m %s: no such module in the standard library", name)
		}
		if x := c.excluded(name); x != "" {
			return fmt.Errorf("-m %s: excluded by -exclude %s", name, x)
		}
	}
	for _, item := range cfg.include {
		name, all := strings.CutSuffix(item, ".*")
		m := c.lib.modules[name]
		switch {
		case m == nil:
			return fmt.Errorf("-include %s: no such module in the standard library", name)
		case all && !m.pkg:
			return fmt.Errorf("-include %s: %s is not a package", item, name)
		}
		if x := c.excluded(name); x != "" {
			return fmt.Errorf("-include %s: excluded by -exclude %s", item, x)
		}
	}
	return nil
}

// A size is the size of a module's source and pyc files.
type size struct{ source, pyc int }

// libraryFiles returns the files of stdlib.zip: CPython's LICENSE and the
// chosen modules' sources, with their pyc files if pyc is true, and
// ensurepip's pip wheel if ensurepip is chosen. As in
// package stdlib, the sources of the start-up modules, which every
// interpreter reads, and all the pyc files are stored uncompressed: an
// import then copies them instead of inflating them (tools/gen-stdlib-code
// gives the times).
func libraryFiles(chosen []*choice, startup map[string]bool, pyc bool) (map[string]size, []stdlibzip.File, error) {
	license, err := fs.ReadFile(stdlib.FS, "LICENSE")
	if err != nil {
		return nil, nil, err
	}
	files := []stdlibzip.File{{Name: "LICENSE", Data: license}}
	sizes := make(map[string]size)
	var compiler *stdlibzip.Compiler
	defer func() {
		if compiler != nil {
			compiler.Close()
		}
	}()
	for _, ch := range chosen {
		source, err := fs.ReadFile(stdlib.FS, ch.file)
		if err != nil {
			return nil, nil, err
		}
		stored := startup[ch.name]
		files = append(files, stdlibzip.File{Name: ch.file, Data: source, Stored: stored})
		s := size{source: len(source)}
		if pyc {
			// A release's stdlib.FS has the pyc files of its sources,
			// which tools/gen-stdlib-code compiled: copying one saves
			// compiling its source. Without one, or with one whose
			// header holds the hash of another source, the source is
			// compiled as tools/gen-stdlib-code compiles it.
			pycName := stdlibzip.PycName(ch.file)
			data, err := fs.ReadFile(stdlib.FS, pycName)
			if err != nil || !bytes.HasPrefix(data, stdlibzip.Header(source)) {
				if compiler == nil {
					if compiler, err = stdlibzip.NewCompiler(stdlib.FS); err != nil {
						return nil, nil, err
					}
				}
				if data, err = compiler.Pyc(ch.file, source); err != nil {
					return nil, nil, err
				}
			}
			files = append(files, stdlibzip.File{Name: pycName, Data: data, Stored: true})
			s.pyc = len(data)
		}
		sizes[ch.name] = s
		if ch.name == "ensurepip" {
			// ensurepip reads its bundled pip wheel as a resource.
			wheels, err := fs.Glob(stdlib.FS, "ensurepip/_bundled/pip-*.whl")
			if err != nil {
				return nil, nil, err
			}
			for _, wheel := range wheels {
				data, err := fs.ReadFile(stdlib.FS, wheel)
				if err != nil {
					return nil, nil, err
				}
				files = append(files, stdlibzip.File{Name: wheel, Data: data})
			}
		}
	}
	return sizes, files, nil
}

// packageSource returns stdlib.go, the package named pkg.
func packageSource(pkg string, cfg *config) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, `// Code generated by orochi-stdlib; DO NOT EDIT.

// Package %[1]s embeds the modules of Python's standard library that a
// program needs, for orochi.Options.Stdlib: their sources and, unless
// orochi-stdlib was given -pyc=false, their compiled bytecode, in
// stdlib.zip. modules.txt lists them and why each was chosen.
//
// orochi-stdlib wrote it with
//
//	%[5]s
//
// for github.com/i2y/orochi %[2]s, whose pyc files have the magic number
// %[3]d (cache tag %[4]s). Run it again when orochi is upgraded: an orochi
// whose pyc files have another magic number compiles the sources instead
// of reading the bytecode.
package %[1]s

import (
	"archive/zip"
	_ "embed"
	"io/fs"
	"strings"
)

//go:embed stdlib.zip
var stdlibZip string

// FS holds the files of stdlib.zip, rooted as CPython's Lib is.
var FS fs.FS = newFS()

func newFS() fs.FS {
	r, err := zip.NewReader(strings.NewReader(stdlibZip), int64(len(stdlibZip)))
	if err != nil {
		panic("%[1]s: " + err.Error())
	}
	return r
}
`, pkg, cfg.version, vm.PYC_MAGIC_NUMBER, stdlibzip.CacheTag, cfg.command)
	return format.Source(b.Bytes())
}

// modulesText returns modules.txt: the chosen modules, their sizes, and
// why each was chosen.
func modulesText(chosen []*choice, sizes map[string]size, pyc bool, zipSize int) []byte {
	var b bytes.Buffer
	var sources, pycs int
	width := len("module")
	for _, ch := range chosen {
		sources += sizes[ch.name].source
		pycs += sizes[ch.name].pyc
		width = max(width, len(ch.name))
	}
	b.WriteString("# The modules of Python's standard library in stdlib.zip, which orochi-stdlib\n")
	b.WriteString("# chose, with the sizes in bytes of their files before compression.\n")
	if pyc {
		fmt.Fprintf(&b, "# %d modules: %d bytes of sources and %d of pyc files; stdlib.zip is %d bytes.\n\n",
			len(chosen), sources, pycs, zipSize)
		fmt.Fprintf(&b, "%-*s %8s %8s  %s\n", width, "module", "source", "pyc", "why")
	} else {
		fmt.Fprintf(&b, "# %d modules: %d bytes of sources; stdlib.zip is %d bytes.\n\n", len(chosen), sources, zipSize)
		fmt.Fprintf(&b, "%-*s %8s  %s\n", width, "module", "source", "why")
	}
	for _, ch := range chosen {
		s := sizes[ch.name]
		if pyc {
			fmt.Fprintf(&b, "%-*s %8d %8d  %s\n", width, ch.name, s.source, s.pyc, ch.why)
		} else {
			fmt.Fprintf(&b, "%-*s %8d  %s\n", width, ch.name, s.source, ch.why)
		}
	}
	return b.Bytes()
}

// writeFile writes data to name through a temporary file in its directory,
// so that name is never left half-written.
func writeFile(name string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".orochi-stdlib-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), name)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
