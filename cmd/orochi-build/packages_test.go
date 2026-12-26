package main

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseExtensionFile(t *testing.T) {
	for _, c := range []struct{ text, want string }{ // the argument of -with, or the error after "error: "
		{"package = \"example.com/geo/fastgeo\"\nversion = \"v1.2.0\"\n", "example.com/geo/fastgeo@v1.2.0"},
		{"# Go\r\n\r\n  version='v0.1.0-rc.1' # the tag\r\npackage= 'example.com/geo'", "example.com/geo@v0.1.0-rc.1"},
		{"", `error: version is ""`},
		{"package = \"example.com/geo\"", `error: version is ""`},
		{"version = \"v1.2.0\"", `error: package is ""`},
		{"package = \"example.com/geo\"\nversion = \"latest\"", `error: version is "latest"`},
		{"package = \"example.com/geo\"\nversion = \"v1\"", `error: version is "v1"`},
		{"package = \"example.com/geo\"\nversion = \"1.2.0\"", `error: version is "1.2.0"`},
		{"package = \"example.com/geo@v1.0.0\"\nversion = \"v1.2.0\"", `error: package is "example.com/geo@v1.0.0"`},
		{"package = \"./geo\"\nversion = \"v1.2.0\"", `error: package is "./geo"`},
		{"package = \"/geo\"\nversion = \"v1.2.0\"", `error: package is "/geo"`},
		{"package = \"-exec=x\"\nversion = \"v1.2.0\"", `error: package is "-exec=x"`},
		{"package = \"geo\"\nversion = \"v1.2.0\"", `error: package is "geo"`},
		{"package = \"example.com/geo\"\npackage = \"example.com/geo\"", "error: line 2: package is given twice"},
		{"package = \"example.com/geo\"\nreplace = \"example.com/other\"", "error: line 2: unknown key replace"},
		{"[extension]", "error: line 1: want package = "},
		{"package = \"example.com\\\\geo\"", "error: line 1: want package = "},
		{"package = \"example.com/geo\" version", "error: line 1: want package = "},
	} {
		ext, err := parseExtensionFile(c.text)
		if want, isErr := strings.CutPrefix(c.want, "error: "); isErr {
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("%q: error %v, want %q", c.text, err, want)
			}
		} else if err != nil || ext.Arg != c.want {
			t.Errorf("%q: %+v, %v, want %s", c.text, ext, err, c.want)
		}
	}
}

// TestFromPackages builds the interpreter of an environment with the extension
// modules that its packages ask for, with a small module in the place of orochi.
func TestFromPackages(t *testing.T) {
	if testing.Short() {
		t.Skip("builds Go programs")
	}
	if runtime.GOOS == "windows" {
		t.Skip("-venv is not implemented on Windows")
	}
	env := moduleProxy(t, map[string]map[string]string{
		"github.com/i2y/orochi@v1.0.0": fakeOrochi("v1.0.0"),
		"example.com/geo@v0.1.0":       fakeExtension("example.com/geo", "v1.0.0", "geo-0.1.0"),
		"example.com/geo@v0.2.0":       fakeExtension("example.com/geo", "v1.0.0", "geo-0.2.0"),
		"example.com/maps@v0.1.0":      fakeExtension("example.com/maps", "v1.0.0", "maps-0.1.0"),
	})
	local := t.TempDir()
	for name, data := range fakeExtension("example.com/geo", "v1.0.0", "geo-local") {
		writeFile(t, local, name, data)
	}
	local = filepath.Join(local, "fastgeo")

	file := func(pkg, version string) string {
		return "package = \"" + pkg + "\"\nversion = \"" + version + "\"\n"
	}
	// installed is a distribution with the module pkg and the text of its
	// orochi-extension.toml, or none.
	installed := func(dist, pkg, text string) map[string]string {
		files := map[string]string{pkg + "/__init__.py": ""}
		record := pkg + "/__init__.py,,\n../../../bin/" + pkg + ",,\n\"" + pkg + "/a,b.txt\",,\n"
		if text != "" {
			files[pkg+"/"+extensionFile] = text
			record += pkg + "/" + extensionFile + ",sha256=x,1\n"
		}
		files[dist+".dist-info/RECORD"] = record
		return files
	}
	for _, c := range []struct {
		name  string
		dists []map[string]string
		with  []string
		want  string   // the output of the interpreter, or the error after "error: "
		says  []string // what orochi-build prints
	}{
		{"two packages", []map[string]string{
			installed("maps-3.1", "maps", file("example.com/maps/fastgeo", "v0.1.0")),
			installed("plain-1.0", "plain", ""),
			installed("fast_geo-2.0", "fastgeo", file("example.com/geo/fastgeo", "v0.1.0")),
		}, nil, "v1.0.0 geo-0.1.0 maps-0.1.0\n", []string{
			"orochi-build: fast_geo 2.0 asks for example.com/geo/fastgeo@v0.1.0\norochi-build: maps 3.1 asks for example.com/maps/fastgeo@v0.1.0\n"}},
		{"-with too", []map[string]string{installed("geo-2.0", "geo", file("example.com/geo/fastgeo", "v0.1.0"))}, []string{local},
			"v1.0.0 geo-local\n", []string{"geo 2.0 asks for example.com/geo/fastgeo@v0.1.0: -with " + local + " takes its place\n"}},
		{"one twice", []map[string]string{
			installed("a-1", "a", file("example.com/geo/fastgeo", "v0.2.0")), installed("b-1", "b", file("example.com/geo/fastgeo", "v0.2.0")),
		}, nil, "v1.0.0 geo-0.2.0\n", nil},
		{"two versions", []map[string]string{
			installed("a-1", "a", file("example.com/geo/fastgeo", "v0.1.0")), installed("b-1", "b", file("example.com/geo/fastgeo", "v0.2.0")),
		}, nil, "error: a 1 asks for example.com/geo/fastgeo@v0.1.0, and b 1 for example.com/geo/fastgeo@v0.2.0: choose one with -with", nil},
		{"none", []map[string]string{installed("plain-1.0", "plain", "")}, nil, "error: -from-packages: no package in ", nil},
		{"none but -with", []map[string]string{installed("plain-1.0", "plain", "")}, []string{local}, "v1.0.0 geo-local\n", []string{"orochi-build: -from-packages: no package in "}},
		{"a file that is wrong", []map[string]string{installed("a-1", "a", file("./geo", "v0.1.0"))}, nil, `error: package is "./geo"`, nil},
	} {
		// A name with the characters of a pattern.
		venv := filepath.Join(t.TempDir(), "[v]*")
		writeFile(t, venv, "pyvenv.cfg", "version = 3.15.3\n")
		python := writeFile(t, venv, "bin/python", "old")
		for _, files := range c.dists {
			for name, data := range files {
				writeFile(t, venv, "lib/python3.15/site-packages/"+name, data)
			}
		}
		var stderr bytes.Buffer
		cfg, err := parseArgs(append([]string{"-from-packages", "-venv", venv}, withFlags(c.with)...), &stderr)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		cfg.version, cfg.fetchable, cfg.env = "v1.0.0", true, env
		err = build(cfg)
		for _, want := range c.says {
			if !strings.Contains(stderr.String(), want) {
				t.Errorf("%s: orochi-build does not say %q:\n%s", c.name, want, stderr.String())
			}
		}
		if want, isErr := strings.CutPrefix(c.want, "error: "); isErr {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %v, want %q", c.name, err, want)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v\n%s", c.name, err, stderr.String())
			continue
		}
		out, err := exec.Command(python).CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s: the interpreter printed %q, %v, want %q", c.name, out, err, c.want)
		}
	}
}
