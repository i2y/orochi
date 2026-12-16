package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// A module is a module of the standard library.
type module struct {
	name string // "json.decoder"
	file string // "json/decoder.py", or "json/__init__.py" for package json
	pkg  bool
}

// A library is the standard library that the modules are chosen from: the
// Python files of a file system rooted as CPython's Lib is.
type library struct {
	fsys    fs.FS
	modules map[string]*module // by name
	files   map[string]*module // by file
}

func newLibrary(fsys fs.FS) (*library, error) {
	lib := &library{fsys: fsys, modules: make(map[string]*module), files: make(map[string]*module)}
	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "__pycache__" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".py") {
			return nil
		}
		m := &module{file: name}
		dotted := strings.TrimSuffix(name, ".py")
		if path.Base(dotted) == "__init__" {
			dotted, m.pkg = path.Dir(dotted), true
		}
		m.name = strings.ReplaceAll(dotted, "/", ".")
		lib.modules[m.name] = m
		lib.files[name] = m
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lib, nil
}

// submodules returns the modules of package pkg, at every depth, by name.
func (lib *library) submodules(pkg string) []string {
	var names []string
	for name := range lib.modules {
		if strings.HasPrefix(name, pkg+".") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// moduleNames returns the names of the modules of files, sorted, so that
// a package comes before its submodules: sys.modules, whose files these
// are, has a package after the submodules that it imports, as the import
// system moves a module to its end once it is loaded.
func (lib *library) moduleNames(files []string) []string {
	var names []string
	for _, file := range files {
		if m := lib.files[file]; m != nil {
			names = append(names, m.name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// A program file is a Python file given on the command line, or found under
// a directory given.
type programFile struct {
	name   string // as given, or the directory given joined with its path
	source []byte
}

// programFiles reads the files given and the .py files under the
// directories given, outside hidden directories and __pycache__.
func programFiles(paths []string) ([]programFile, error) {
	var files []programFile
	add := func(name string) error {
		source, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		files = append(files, programFile{filepath.ToSlash(name), source})
		return nil
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if err := add(p); err != nil {
				return nil, err
			}
			continue
		}
		err = filepath.WalkDir(p, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if name != p && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "__pycache__") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(name, ".py") {
				return add(name)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// A choice is a chosen module and why it was chosen.
type choice struct {
	*module
	why string
}

// A chooser chooses modules: the roots it is given, their packages and,
// with follow, their imports, transitively.
type chooser struct {
	lib     *library
	exclude []string
	chosen  map[string]*choice
	queue   []*module // chosen modules whose imports are not followed yet
	// mains are the modules that run as __main__, those that -m runs: the
	// bodies of their if __name__ == "__main__" blocks are followed too.
	mains map[string]bool
}

// excluded reports whether name is a module that -exclude leaves out: one
// of the list, or a submodule of one.
func (c *chooser) excluded(name string) string {
	for _, x := range c.exclude {
		if name == x || strings.HasPrefix(name, x+".") {
			return x
		}
	}
	return ""
}

// add chooses the module name for why, with the packages it is in, unless
// it is excluded or chosen already.
func (c *chooser) add(name, why string) {
	m := c.lib.modules[name]
	if m == nil || c.chosen[name] != nil || c.excluded(name) != "" {
		return
	}
	c.chosen[name] = &choice{m, why}
	c.queue = append(c.queue, m)
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		c.add(name[:i], "package of "+name)
	}
}

// addImport chooses what an import of name loads from the library, for
// why: the module name or, when name is not a module of the library, the
// package it is in, as import os.path and from json import loads import
// a package and then look for an attribute.
func (c *chooser) addImport(name, why string) {
	for name != "" {
		if c.lib.modules[name] != nil {
			c.add(name, why)
			return
		}
		i := strings.LastIndexByte(name, '.')
		if i < 0 {
			return
		}
		name = name[:i]
	}
}

// follow chooses the imports of the chosen modules, transitively, finding
// them with imports.
func (c *chooser) follow(imports func(source []byte, filename, module string, pkg, main bool) ([]string, error)) error {
	for len(c.queue) > 0 {
		m := c.queue[0]
		c.queue = c.queue[1:]
		source, err := fs.ReadFile(c.lib.fsys, m.file)
		if err != nil {
			return err
		}
		names, err := imports(source, m.file, m.name, m.pkg, c.mains[m.name])
		if err != nil {
			return fmt.Errorf("analyzing %s: %w", m.file, err)
		}
		for _, name := range names {
			c.addImport(name, "imported by "+m.name)
		}
	}
	return nil
}

// sorted returns the chosen modules sorted by name.
func (c *chooser) sorted() []*choice {
	choices := make([]*choice, 0, len(c.chosen))
	for _, ch := range c.chosen {
		choices = append(choices, ch)
	}
	slices.SortFunc(choices, func(a, b *choice) int { return strings.Compare(a.name, b.name) })
	return choices
}
