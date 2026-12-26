package gobuild

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestDefaultGoVersion checks that the go version of the module of a build
// without a checkout is that of orochi's go.mod, which the version of orochi
// that the module requires has: a lower one is refused by the go command
// ("requires go >= ...").
func TestDefaultGoVersion(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if got := GoDirective(data); got != defaultGoVersion {
		t.Errorf("defaultGoVersion is %q, and the go version of go.mod is %q", defaultGoVersion, got)
	}
}

// writeFiles writes files, by their slash-separated paths, under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		name = filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestParseExtension checks what the arguments of -with name.
func TestParseExtension(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// The directory by the name that the working directory has.
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"geo/go.mod":           "module \"example.com/geo\" // quoted\n",
		"geo/fastgeo/fast.go":  "package fastgeo\n",
		"nameless/go.mod":      "go 1.27\n",
		"file":                 "",
		"example.com/x/x.go":   "package x\n",
		"geo/fastgeo/sub/s.go": "package sub\n",
	})
	geo := filepath.Join(dir, "geo")
	for _, c := range []struct {
		arg  string
		want Extension
	}{
		{"example.com/geo/fastgeo", Extension{Path: "example.com/geo/fastgeo"}},
		{"example.com/geo@v1.2.0", Extension{Path: "example.com/geo", Version: "v1.2.0"}},
		{"example.com/geo@latest", Extension{Path: "example.com/geo", Version: "latest"}},
		// A name without ./ is an import path, also when there is such a directory.
		{"example.com/x", Extension{Path: "example.com/x"}},
		{"./geo", Extension{Path: "example.com/geo", Dir: geo, module: "example.com/geo"}},
		{"./geo/fastgeo/", Extension{Path: "example.com/geo/fastgeo", Dir: geo, module: "example.com/geo"}},
		{filepath.Join(geo, "fastgeo", "sub"), Extension{Path: "example.com/geo/fastgeo/sub", Dir: geo, module: "example.com/geo"}},
	} {
		c.want.Arg = c.arg
		got, err := ParseExtension(c.arg)
		if err != nil {
			t.Errorf("%s: %v", c.arg, err)
		} else if *got != c.want {
			t.Errorf("%s: %+v, want %+v", c.arg, *got, c.want)
		}
	}
	for arg, want := range map[string]string{
		"":                       "import path",
		"example.com/geo@":       "import path",
		"@v1.2.0":                "import path",
		"-x.com/geo":             "import path",
		"example.com/../geo":     "import path",
		"example.com/geo\n\tx":   "import path",
		"example.com/\"geo":      "import path",
		"geo":                    "starts with ./",
		"./missing":              "missing",
		"./file":                 "not a directory",
		"./nameless":             "names no module",
		filepath.Dir(dir) + "/.": "has a go.mod",
	} {
		if e, err := ParseExtension(arg); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %+v, error %v, want one with %q", arg, e, err, want)
		}
	}
	if _, err := ParseExtensions([]string{"./geo", "example.com/geo@v1.0.0"}); err == nil || !strings.Contains(err.Error(), "given twice") {
		t.Errorf("one package twice: %v", err)
	}
}

// TestModuleFiles checks the go.mod and go.sum of the module of a build, and
// its links to directories, whose paths go.mod does not have.
func TestModuleFiles(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"orochi/go.mod":     "module github.com/i2y/orochi\n\ngo 1.99\n",
		"orochi/go.sum":     "a v1 h1:1\nb v1 h1:2\n",
		"orochi/ext/ext.go": "package ext\n",
		"other/go.mod":      "module github.com/i2y/orochi\n",
		"geo/go.mod":        "module example.com/geo\n",
		"geo/go.sum":        "b v1 h1:2\nc v1 h1:3",
		"geo/a/a.go":        "package a\n",
		"geo/b/b.go":        "package b\n",
		"geo2/go.mod":       "module example.com/geo\n",
		"geo2/c/c.go":       "package c\n",
	})
	orochi := filepath.Join(dir, "orochi")
	parse := func(names ...string) []*Extension {
		var args []string
		for _, name := range names {
			if !strings.Contains(name, ".") {
				name = filepath.Join(dir, filepath.FromSlash(name))
			}
			args = append(args, name)
		}
		list, err := ParseExtensions(args)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	head := "// The module of the build of app, which orochi-test wrote.\n\nmodule app\n\ngo "
	replace := func(module, link string) string {
		return "require " + module + " " + noVersion + "\n\nreplace " + module + " => ./" + link + "\n"
	}
	for _, c := range []struct {
		name, checkout, goMod, goSum string
		with                         []*Extension
		links                        map[string]string
	}{
		{name: "release", goMod: head + defaultGoVersion + "\n\nrequire github.com/i2y/orochi v1.0.0\n", with: parse("example.com/geo@v1.0.0")},
		{name: "checkout", checkout: orochi, with: parse("orochi/ext"),
			goMod: head + "1.99\n\n" + replace(Module, "orochi"), goSum: "a v1 h1:1\nb v1 h1:2\n",
			links: map[string]string{"orochi": orochi}},
		{name: "directories", checkout: orochi, with: parse("geo/a", "geo/b"),
			goMod: head + "1.99\n\n" + replace(Module, "orochi") + replace("example.com/geo", "with2"), goSum: "a v1 h1:1\nb v1 h1:2\nc v1 h1:3\n",
			links: map[string]string{"orochi": orochi, "with2": filepath.Join(dir, "geo")}},
	} {
		b := &Build{Tool: "orochi-test", Version: "v1.0.0", Checkout: c.checkout, Extensions: c.with, Out: "/x/app"}
		goMod, goSum, err := b.moduleFiles()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if string(goMod) != c.goMod {
			t.Errorf("%s: go.mod\n%s\nwant\n%s", c.name, goMod, c.goMod)
		}
		if string(goSum) != c.goSum {
			t.Errorf("%s: go.sum\n%s\nwant\n%s", c.name, goSum, c.goSum)
		}
		if bytes.Contains(goMod, []byte(dir)) {
			t.Errorf("%s: go.mod has the path of a directory:\n%s", c.name, goMod)
		}
		if runtime.GOOS == "windows" {
			continue // where a link needs a privilege
		}
		work := t.TempDir()
		if err := b.linkDirs(work, goMod); err != nil {
			t.Fatal(err)
		}
		for link, want := range c.links {
			if got, err := os.Readlink(filepath.Join(work, link)); got != want {
				t.Errorf("%s: the link %s leads to %q, %v, want %q", c.name, link, got, err, want)
			}
		}
	}
	for _, c := range []struct {
		checkout, want string
		with           []*Extension
	}{
		{"", "-orochi", parse("orochi/ext")},
		{filepath.Join(dir, "other"), "-orochi", parse("orochi/ext")},
		{"", "is in " + filepath.Join(dir, "geo") + " too", parse("geo/a", "geo2/c")},
	} {
		b := &Build{Version: "v1.0.0", Checkout: c.checkout, Extensions: c.with, Out: "/x/app"}
		if _, _, err := b.moduleFiles(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("checkout %q, %s: error %v, want one with %q", c.checkout, c.with[0].Arg, err, c.want)
		}
	}
}
