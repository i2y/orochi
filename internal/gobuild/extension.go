package gobuild

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Extension is a Go package of -with, whose variable Module is the
// *orochi.Module of an extension module.
type Extension struct {
	// Arg is the argument of -with.
	Arg string
	// Path is the import path of the package.
	Path string
	// Version is what the argument asks for after the @, "" for the latest
	// version. It is empty with Dir.
	Version string
	// Dir is the absolute path of the directory of the package's module, for
	// the argument that names a directory, and "" for one that names a package.
	Dir string
	// module is the path of the module in Dir.
	module string
}

// ParseExtension returns the extension of the argument arg of -with: the
// import path of a package, with @version or without, or, as for the go
// command, the directory of a package on this machine, which starts with ./ or
// ../ or is an absolute path.
func ParseExtension(arg string) (*Extension, error) {
	slashed := filepath.ToSlash(arg)
	if slashed == "." || slashed == ".." || strings.HasPrefix(slashed, "./") || strings.HasPrefix(slashed, "../") || filepath.IsAbs(arg) {
		return dirExtension(arg)
	}
	pkg, version, at := strings.Cut(arg, "@")
	first, _, _ := strings.Cut(pkg, "/")
	switch {
	case pkg == "" || at && version == "" || strings.ContainsAny(arg, " \t\n\"'`\\") || strings.HasPrefix(pkg, "-") || path.Clean(pkg) != pkg:
		return nil, fmt.Errorf("-with %s: give the import path of a Go package, as example.com/fastgeo or example.com/fastgeo@v1.2.0, or its directory, as ./fastgeo", ShellQuote(arg))
	case !strings.Contains(first, "."):
		return nil, fmt.Errorf("-with %s: the import path has no host name; the directory of a package starts with ./, ../ or /", ShellQuote(arg))
	}
	return &Extension{Arg: arg, Path: pkg, Version: version}, nil
}

// ParseExtensions returns the extensions of the arguments args of -with. It is
// an error when two are one package.
func ParseExtensions(args []string) ([]*Extension, error) {
	var list []*Extension
	for _, arg := range args {
		e, err := ParseExtension(arg)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(list, func(f *Extension) bool { return f.Path == e.Path }) {
			return nil, fmt.Errorf("-with %s: the package %s is given twice", ShellQuote(arg), e.Path)
		}
		list = append(list, e)
	}
	return list, nil
}

// dirExtension is ParseExtension for a directory.
func dirExtension(arg string) (*Extension, error) {
	dir, err := filepath.Abs(arg)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("-with %s: %v", ShellQuote(arg), err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("-with %s: not a directory", ShellQuote(arg))
	}
	for root := dir; ; root = filepath.Dir(root) {
		data, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err == nil {
			module := modulePath(data)
			if module == "" {
				return nil, fmt.Errorf("-with %s: %s names no module", ShellQuote(arg), filepath.Join(root, "go.mod"))
			}
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				return nil, err
			}
			return &Extension{Arg: arg, Path: path.Join(module, filepath.ToSlash(rel)), Dir: root, module: module}, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("-with %s: %v", ShellQuote(arg), err)
		}
		if filepath.Dir(root) == root {
			return nil, fmt.Errorf("-with %s: neither the directory nor one above it has a go.mod (go mod init makes one)", ShellQuote(arg))
		}
	}
}

// ExtensionName is the name that the main package of a build imports the k-th
// extension by. The expression ExtensionName(k) + ".Module" is its module.
func ExtensionName(k int) string { return fmt.Sprintf("%s%d", extensionLink, k+1) }

// ExtensionImports returns the lines of the import declaration for extensions.
func ExtensionImports(extensions []*Extension) string {
	var b strings.Builder
	for k, e := range extensions {
		fmt.Fprintf(&b, "\t%s %q\n", ExtensionName(k), e.Path)
	}
	return b.String()
}

// resolve adds the modules of the extensions to the go.mod of the build, and
// checks that the build then still has the version of orochi of b.
func (b *Build) resolve(run *goRunner) error {
	if len(b.Extensions) == 0 {
		return nil
	}
	b.noteReplaces(run)
	get := []string{"get"}
	for _, e := range b.Extensions {
		if e.Dir == "" {
			version := e.Version
			if version == "" {
				version = "latest"
			}
			get = append(get, e.Path+"@"+version)
		}
	}
	if len(get) > 1 {
		if _, err := run.stream(b.Log, get...); err != nil {
			return fmt.Errorf("go get: %v", err)
		}
	}
	// The packages are loaded as the build loads them, so that go.mod has the
	// versions that the build uses: go list -m knows the modules alone, of which
	// it leaves out the requirements of those that no package needs yet.
	out, err := run.stream(b.Log, "list", "-mod=mod", "-deps", "-f", `{{with .Module}}{{.Path}} {{.Version}}{{end}}`, ".")
	if err != nil {
		return fmt.Errorf("go list: %v", err)
	}
	if b.Checkout != "" {
		return nil // which replaces every version
	}
	selected := ""
	for line := range strings.Lines(string(out)) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == Module {
			selected = fields[1]
		}
	}
	if selected == b.Version {
		return nil
	}
	return b.otherVersion(run, selected)
}

// otherVersion returns the error for a build that would have the version
// selected of orochi, not that of b, as a module asks for it.
func (b *Build) otherVersion(run *goRunner, selected string) error {
	var askers []string
	if graph, err := run.output("mod", "graph"); err == nil {
		for line := range strings.Lines(string(graph)) {
			fields := strings.Fields(line)
			if len(fields) != 2 || fields[1] != Module+"@"+selected || fields[0] == "app" {
				continue
			}
			module, version, _ := strings.Cut(fields[0], "@")
			if version == noVersion {
				for _, e := range b.Extensions {
					if e.module == module {
						module = fmt.Sprintf("%s (-with %s)", module, ShellQuote(e.Arg))
						break
					}
				}
			} else {
				module = fields[0]
			}
			if !slices.Contains(askers, module) {
				askers = append(askers, module)
			}
		}
	}
	who := "an extension"
	if len(askers) != 0 {
		who = strings.Join(askers, " and ")
	}
	return fmt.Errorf("%s requires %s %s, and this %s builds with %s: use the %s of %s, or a version of the extension for %s",
		who, Module, selected, b.Tool, b.Version, b.Tool, selected, b.Version)
}

// noteReplaces says that the replace directives in the go.mod of an extension
// in a directory have no effect on the build: the go command reads those of the
// main module alone. One for orochi is left out, which -orochi is for.
func (b *Build) noteReplaces(run *goRunner) {
	noted := map[string]bool{}
	for _, e := range b.Extensions {
		if e.Dir == "" || noted[e.Dir] || e.Dir == b.Checkout {
			continue
		}
		noted[e.Dir] = true
		name := filepath.Join(e.Dir, "go.mod")
		out, err := run.output("mod", "edit", "-json", name)
		if err != nil {
			continue // the build says what is wrong with it
		}
		var mod struct {
			Replace []struct{ Old struct{ Path string } }
		}
		if json.Unmarshal(out, &mod) != nil {
			continue
		}
		var paths []string
		for _, r := range mod.Replace {
			if r.Old.Path != Module {
				paths = append(paths, r.Old.Path)
			}
		}
		if len(paths) != 0 {
			fmt.Fprintf(b.Log, "%s: the replace directives of %s do not apply to the build: %s\n", b.Tool, name, strings.Join(paths, ", "))
		}
	}
}
