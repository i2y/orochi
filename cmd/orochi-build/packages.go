package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/gobuild"
)

// extensionFile is the name of the file in a Python package that names the Go
// package of its extension module.
const extensionFile = "orochi-extension.toml"

// packageExtension is the extension module that a distribution of an environment
// names.
type packageExtension struct {
	dist string // its name and version, for the messages
	file string // the extensionFile
	ext  *gobuild.Extension
}

// packageExtensions returns the extension modules that the distributions installed
// in the virtual environment venv name, in the order of the names of these.
func packageExtensions(venv string) ([]packageExtension, error) {
	site := filepath.Join(venv, "lib", "python"+pythonVersion, "site-packages")
	records, err := filepath.Glob(filepath.Join(globQuote(site), "*.dist-info", "RECORD"))
	if err != nil {
		return nil, err
	}
	var list []packageExtension
	for _, record := range records {
		files, err := recordFiles(record)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(filepath.Dir(record)), ".dist-info")
		dist := strings.Replace(name, "-", " ", 1)
		for _, rel := range files {
			if path.Base(rel) != extensionFile || !filepath.IsLocal(filepath.FromSlash(rel)) {
				continue
			}
			file := filepath.Join(site, filepath.FromSlash(rel))
			data, err := os.ReadFile(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue // removed by hand
			}
			if err != nil {
				return nil, err
			}
			ext, err := parseExtensionFile(string(data))
			if err != nil {
				return nil, fmt.Errorf("%s: %v", file, err)
			}
			list = append(list, packageExtension{dist: dist, file: file, ext: ext})
		}
	}
	return list, nil
}

// globQuote returns the pattern of filepath.Glob for the path name alone.
func globQuote(name string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(name)
}

// recordFiles returns the files that the RECORD of a distribution lists.
func recordFiles(record string) ([]string, error) {
	f, err := os.Open(record)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %v", record, err)
	}
	files := make([]string, len(rows))
	for i, row := range rows {
		files[i] = filepath.ToSlash(row[0])
	}
	return files, nil
}

// extensionLine is a line of an extensionFile: a key with a string that has no
// escapes, which neither an import path nor a version needs, and a comment.
var extensionLine = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*=\s*(?:"([^"\\]*)"|'([^']*)')\s*(?:#.*)?$`)

// extensionVersion is a version that names one state of a module for good, unlike
// latest or the name of a branch.
var extensionVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+incompatible)?$`)

// parseExtensionFile reads the text of an extensionFile, which is TOML with the keys
// package and version.
func parseExtensionFile(text string) (*gobuild.Extension, error) {
	values := map[string]string{}
	n := 0
	for line := range strings.Lines(text) {
		n++
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		m := extensionLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d: want package = \"example.com/fastgeo\" or version = \"v1.2.0\", not %s", n, line)
		}
		key := m[1]
		if key != "package" && key != "version" {
			return nil, fmt.Errorf("line %d: unknown key %s: the keys are package and version", n, key)
		}
		if _, twice := values[key]; twice {
			return nil, fmt.Errorf("line %d: %s is given twice", n, key)
		}
		values[key] = m[2] + m[3]
	}
	pkg, version := values["package"], values["version"]
	if !extensionVersion.MatchString(version) {
		return nil, fmt.Errorf("version is %q: give the version of the Go module, as v1.2.0", version)
	}
	ext, err := gobuild.ParseExtension(pkg + "@" + version)
	if err != nil || ext.Dir != "" || ext.Path != pkg {
		return nil, fmt.Errorf("package is %q: give the import path of the Go package, as example.com/fastgeo", pkg)
	}
	return ext, nil
}

// addPackages adds the extension modules of the packages in the environment to those
// of -with, and says which. One that -with gives too is the one of -with.
func (cfg *config) addPackages() error {
	list, err := packageExtensions(cfg.venv)
	if err != nil {
		return err
	}
	given := len(cfg.with)
	from := map[string]packageExtension{}
	for _, p := range list {
		if k := slices.IndexFunc(cfg.with[:given], func(e *gobuild.Extension) bool { return e.Path == p.ext.Path }); k >= 0 {
			fmt.Fprintf(cfg.stderr, "orochi-build: %s asks for %s: -with %s takes its place\n", p.dist, p.ext.Arg, gobuild.ShellQuote(cfg.with[k].Arg))
			continue
		}
		if other, ok := from[p.ext.Path]; ok {
			if other.ext.Version != p.ext.Version {
				return fmt.Errorf("%s asks for %s, and %s for %s: choose one with -with", other.dist, other.ext.Arg, p.dist, p.ext.Arg)
			}
			continue
		}
		from[p.ext.Path] = p
		fmt.Fprintf(cfg.stderr, "orochi-build: %s asks for %s\n", p.dist, p.ext.Arg)
		cfg.with = append(cfg.with, p.ext)
	}
	if len(list) == 0 {
		none := fmt.Sprintf("-from-packages: no package in %s has a file %s, which names an extension module", cfg.venv, extensionFile)
		if given == 0 {
			return errors.New(none)
		}
		fmt.Fprintf(cfg.stderr, "orochi-build: %s\n", none)
	}
	return nil
}
