package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// TestImports checks the static analysis of imports.py: the names that a
// source may import, in any order.
func TestImports(t *testing.T) {
	a, err := newAnalyzer(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	for _, tc := range []struct {
		name, source, module string
		pkg, main            bool
		want                 []string
	}{
		{
			name:   "statements anywhere",
			source: "import os, xml.dom as dom\ntry:\n    import _foo\nexcept ImportError:\n    import csv\nif 0:\n    import wave\ndef f():\n    import json.decoder\nclass C:\n    def m(self):\n        from email import message\n",
			want:   []string{"os", "xml.dom", "_foo", "csv", "wave", "json.decoder", "email", "email.message"},
		},
		{
			name:   "from-imports",
			source: "from email import message, utils as u\nfrom json import *\n",
			want:   []string{"email", "email.message", "email.utils", "json"},
		},
		{
			name:   "relative imports of a module",
			source: "from . import a\nfrom .b import c\nfrom .. import d\nfrom ...e import f\n",
			module: "pkg.sub.mod",
			want:   []string{"pkg.sub", "pkg.sub.a", "pkg.sub.b", "pkg.sub.b.c", "pkg", "pkg.d"},
		},
		{
			name:   "relative imports of a package",
			source: "from . import a\nfrom .b import c\n",
			module: "pkg.sub",
			pkg:    true,
			want:   []string{"pkg.sub", "pkg.sub.a", "pkg.sub.b", "pkg.sub.b.c"},
		},
		{
			name:   "relative imports of a program",
			source: "from . import a\nfrom .b import c\nimport d\n",
			want:   []string{"d"},
		},
		{
			name: "import_module and __import__",
			source: "import importlib\nfrom importlib import import_module\nimportlib.import_module('wave')\n" +
				"import_module(name='json.tool')\nimport_module('.x', __package__)\nimport_module('..y', 'a.b')\n" +
				"import_module(name)\nimport_module('.z')\n__import__('http.client', fromlist=['HTTPConnection'])\n" +
				"__import__('q', globals(), locals(), [], 1)\n__import__('r' + 's')\n",
			module: "pkg.mod",
			want: []string{"importlib", "importlib", "importlib.import_module", "wave", "json.tool", "pkg.x", "a.y",
				"http.client", "http.client.HTTPConnection", "pkg.q"},
		},
		{
			name:   "__main__ blocks of a module imported",
			source: mainBlocks,
			module: "mod",
			want:   []string{"os", "wave", "json", "tomllib"},
		},
		{
			name:   "__main__ blocks of a module run as __main__",
			source: mainBlocks,
			module: "mod",
			main:   true,
			want:   []string{"os", "doctest", "csv", "wave", "json", "pdb", "tomllib", "zipfile"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := a.importsOf([]byte(tc.source), "test.py", tc.module, tc.pkg, tc.main)
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(got)
			slices.Sort(tc.want)
			if !slices.Equal(got, tc.want) {
				t.Errorf("imports\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
	if _, err := a.importsOf([]byte("import\n"), "bad.py", "", false, true); err == nil || !strings.Contains(err.Error(), "SyntaxError") {
		t.Errorf("a syntax error: %v", err)
	}
}

// mainBlocks has if __name__ == "__main__" blocks, whose bodies run only
// when the module runs as __main__, and blocks that are not those.
const mainBlocks = `import os
if __name__ == '__main__':
    import doctest
    def f():
        import csv
elif os.name:
    import wave
else:
    import json
if '__main__' == __name__:
    import pdb
if __name__ == '__main__' and os.name:
    import tomllib
def g():
    if __name__ == "__main__":
        import zipfile
`

// dynSource imports the module that its first argument names, and exits
// with its second argument, as an int if it is one, when it has one.
const dynSource = `import sys

__import__(sys.argv[1])
print('imported', sys.argv[1])
if len(sys.argv) > 2:
    code = sys.argv[2]
    sys.exit(int(code) if code.isdigit() else code)
`

const programMain = `import importlib
import json
import sys
from email import message

import pkg


def table():
    import csv
    import io
    out = io.StringIO()
    csv.writer(out).writerow(["a", 1])
    return out.getvalue().strip()


wave = importlib.import_module("wave")
extra = importlib.import_module(sys.argv[1]).__name__ if len(sys.argv) > 1 else None
msg = message.Message()
msg["Subject"] = "hello"
print(json.dumps([msg["Subject"], table(), wave.__name__, extra, pkg.hue()]))
`

// writeProgram writes a small program to a new directory and returns it:
// main.py, its package, pkg, and tools/dyn.py, which imports the module
// named by its argument.
func writeProgram(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, source := range map[string]string{
		"main.py":            programMain,
		"pkg/__init__.py":    "from .colors import hue\n",
		"pkg/colors.py":      "import colorsys\n\n\ndef hue():\n    return colorsys.rgb_to_hsv(1, 0, 0)[0]\n",
		".hidden/ignored.py": "import sqlite3\n",
		"tools/dyn.py":       dynSource,
	} {
		name = filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// generateIn runs the command with args and -o out, and returns the files
// it wrote and what the programs of -run printed.
func generateIn(t *testing.T, out string, args ...string) (files map[string][]byte, output string) {
	t.Helper()
	cfg, err := parseArgs(append([]string{"-o", out}, args...), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	cfg.version = "v0.0.0-test"
	cfg.stdin, cfg.stdout, cfg.stderr = strings.NewReader(""), &stdout, &stdout
	if _, err := generate(cfg); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	files = make(map[string][]byte)
	for _, name := range []string{"stdlib.zip", "stdlib.go", "modules.txt"} {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	return files, stdout.String()
}

// reasons returns the modules of modules.txt and why each was chosen.
func reasons(t *testing.T, modulesTxt []byte) map[string]string {
	t.Helper()
	why := make(map[string]string)
	lines := strings.Split(strings.TrimSuffix(string(modulesTxt), "\n"), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "module ") })
	if start < 0 {
		t.Fatalf("modules.txt has no table:\n%s", modulesTxt)
	}
	for _, line := range lines[start+1:] {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			t.Fatalf("modules.txt: %q", line)
		}
		why[fields[0]] = strings.Join(fields[3:], " ")
	}
	return why
}

func openZip(t *testing.T, data []byte) *zip.Reader {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestSmallProgram makes the package of a small program and checks the
// modules chosen and why, the files of stdlib.zip, and that an interpreter
// made with it runs the program but cannot import a module left out.
func TestSmallProgram(t *testing.T) {
	dir := writeProgram(t)
	main := filepath.Join(dir, "main.py")
	dyn := filepath.Join(dir, "tools", "dyn.py")
	files, output := generateIn(t, filepath.Join(t.TempDir(), "pystdlib"),
		"-exclude", "doctest", "-include", "graphlib,zoneinfo.*", "-m", "venv",
		"-run", shellQuote(dyn)+" tomllib", dir)
	if want := "imported tomllib"; strings.TrimSpace(output) != want {
		t.Errorf("-run printed %q, want %q", output, want)
	}
	slashed := filepath.ToSlash(dir)
	why := reasons(t, files["modules.txt"])
	for name, want := range map[string]string{
		"encodings":         "start-up",
		"encodings.aliases": "start-up",
		"encodings.utf_8":   "start-up",
		"json":              "imported by " + slashed + "/main.py",
		"json.decoder":      "imported by json",                    // from .decoder import
		"email.message":     "imported by " + slashed + "/main.py", // from email import message
		"email":             "imported by " + slashed + "/main.py",
		"csv":               "imported by " + slashed + "/main.py", // in a function
		"wave":              "imported by " + slashed + "/main.py", // importlib.import_module
		"colorsys":          "imported by " + slashed + "/pkg/colors.py",
		"tomllib":           "-run " + dyn, // __import__(sys.argv[1])
		"tomllib._parser":   "-run " + dyn,
		"tomllib._types":    "imported by tomllib._parser", // under if TYPE_CHECKING
		"graphlib":          "-include graphlib",
		"zoneinfo":          "-include zoneinfo.*",
		"zoneinfo._tzpath":  "-include zoneinfo.*",
		"venv":              "-m venv",
		"venv.__main__":     "-m venv",
	} {
		if why[name] != want {
			t.Errorf("%s: chosen for %q, want %q", name, why[name], want)
		}
	}
	// -exclude doctest leaves out pdb, which only doctest imports, and
	// sqlite3 is imported only by the hidden directory's file.
	for _, name := range []string{"doctest", "pdb", "sqlite3", "pkg", "pkg.colors", "main"} {
		if why[name] != "" {
			t.Errorf("%s is chosen, for %q", name, why[name])
		}
	}

	// stdlib.zip holds LICENSE and the chosen modules' sources and pyc
	// files, and nothing else.
	r := openZip(t, files["stdlib.zip"])
	lib, err := newLibrary(stdlib.FS)
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := []string{"LICENSE"}
	for name := range why {
		m := lib.modules[name]
		if m == nil {
			t.Fatalf("modules.txt lists %s, which is not a module of the library", name)
		}
		wantFiles = append(wantFiles, m.file, stdlibzip.PycName(m.file))
	}
	// stdlib.FS built with the library's bytecode has the same pyc files;
	// otherwise they are compiled.
	_, err = fs.Stat(stdlib.FS, "json/__pycache__/__init__.orochi-315.pyc")
	stdlibPycs := err == nil
	var gotFiles []string
	for _, f := range r.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		gotFiles = append(gotFiles, f.Name)
		data, err := fs.ReadFile(r, f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f.Name, ".pyc") {
			if stdlibPycs {
				if want, err := fs.ReadFile(stdlib.FS, f.Name); err != nil || !bytes.Equal(data, want) {
					t.Errorf("%s differs from stdlib.FS's: %v", f.Name, err)
				}
				continue
			}
			source := path.Join(path.Dir(path.Dir(f.Name)), strings.TrimSuffix(path.Base(f.Name), ".orochi-315.pyc")+".py")
			want, err := fs.ReadFile(stdlib.FS, source)
			if err != nil {
				t.Fatal(err)
			}
			// An unchecked hash-based pyc file of the source, for this
			// orochi's magic number.
			if len(data) < 16 || binary.LittleEndian.Uint32(data) != vm.PYC_MAGIC_NUMBER_TOKEN ||
				binary.LittleEndian.Uint32(data[4:]) != 1 ||
				binary.LittleEndian.Uint64(data[8:]) != vm.PyKeyedHash(uint64(vm.PYC_MAGIC_NUMBER_TOKEN), string(want)) {
				t.Errorf("%s is not the unchecked hash-based pyc file of %s", f.Name, source)
			}
		} else if want, err := fs.ReadFile(stdlib.FS, f.Name); err != nil || !bytes.Equal(data, want) {
			t.Errorf("%s differs from stdlib.FS's: %v", f.Name, err)
		}
	}
	slices.Sort(wantFiles)
	slices.Sort(gotFiles)
	if !slices.Equal(gotFiles, wantFiles) {
		t.Errorf("stdlib.zip holds\n%q\nwant\n%q", gotFiles, wantFiles)
	}
	if err := fstest.TestFS(r, "LICENSE", "json/__init__.py", "json/__pycache__/__init__.orochi-315.pyc"); err != nil {
		t.Error(err)
	}

	// An interpreter made with it runs the program.
	var stdout bytes.Buffer
	interp, err := orochi.New(orochi.Options{Stdlib: r, Args: []string{main, "tomllib"}, Stdout: &stdout, Stderr: &stdout})
	if err != nil {
		t.Fatal(err)
	}
	defer interp.Close()
	ctx := context.Background()
	if err := interp.RunFile(ctx, main); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if got, want := strings.TrimSpace(stdout.String()), `["hello", "a,1", "wave", "tomllib", 0.0]`; got != want {
		t.Errorf("the program printed %q with the generated library, want %q", got, want)
	}
	var exc *orochi.Exception
	err = interp.Exec(ctx, "import sqlite3")
	if !errors.As(err, &exc) || exc.Type != "ModuleNotFoundError" || exc.Message != "No module named 'sqlite3'" {
		t.Errorf("import sqlite3: %v, want ModuleNotFoundError", err)
	}
}

// TestDeterminism checks that two runs write the same files.
func TestDeterminism(t *testing.T) {
	dir := writeProgram(t)
	out := filepath.Join(t.TempDir(), "pystdlib")
	first, _ := generateIn(t, out, "-exclude", "doctest", dir)
	second, _ := generateIn(t, out, "-exclude", "doctest", dir)
	for name, data := range first {
		if !bytes.Equal(data, second[name]) {
			t.Errorf("the second run wrote another %s", name)
		}
	}
}

// TestWrongMagic checks that a pyc file of another magic number, as an
// upgraded orochi finds in a package made for an earlier one, is not read:
// the importer compiles the source. A pyc of the right magic number, which
// the importer reads without the source, is the control.
func TestWrongMagic(t *testing.T) {
	files, _ := generateIn(t, filepath.Join(t.TempDir(), "pystdlib"), "-exclude", "doctest", "-pyc=false")
	r := openZip(t, files["stdlib.zip"])
	compiler, err := stdlibzip.NewCompiler(stdlib.FS)
	if err != nil {
		t.Fatal(err)
	}
	pyc, err := compiler.Pyc("json/__init__.py", []byte("WHICH = 'pyc'\n"))
	compiler.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		magic uint16
		want  string
	}{
		{vm.PYC_MAGIC_NUMBER, "pyc"},
		{vm.PYC_MAGIC_NUMBER - 1, "source"},
	} {
		library := fstest.MapFS{}
		if err := fs.WalkDir(r, ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(r, name)
			library[name] = &fstest.MapFile{Data: data}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		data := slices.Clone(pyc)
		binary.LittleEndian.PutUint16(data, tc.magic)
		library["json/__pycache__/__init__.orochi-315.pyc"] = &fstest.MapFile{Data: data}
		interp, err := orochi.New(orochi.Options{Stdlib: library})
		if err != nil {
			t.Fatal(err)
		}
		v, err := interp.Eval(context.Background(), "getattr(__import__('json'), 'WHICH', 'source')")
		var got string
		if err == nil {
			err = interp.Run(context.Background(), func(t *orochi.Thread) error {
				var err error
				got, err = t.String(v)
				return err
			})
		}
		interp.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("with a pyc of magic number %d, json came from the %s, want the %s", tc.magic, got, tc.want)
		}
	}
}

// TestGeneratedPackage builds the package that the command writes in a
// module of its own, and runs a program that reads its FS.
func TestGeneratedPackage(t *testing.T) {
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	module := t.TempDir()
	files, _ := generateIn(t, filepath.Join(module, "pystdlib"), "-exclude", "doctest", "-pyc=false")
	for name, data := range map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"main.go": `package main

import (
	"fmt"
	"io/fs"

	"example.com/app/pystdlib"
)

func main() {
	n := 0
	fs.WalkDir(pystdlib.FS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			panic(err)
		}
		if !d.IsDir() {
			n++
		}
		return nil
	})
	license, err := fs.ReadFile(pystdlib.FS, "LICENSE")
	fmt.Println(n, len(license), err)
}
`,
	} {
		if err := os.WriteFile(filepath.Join(module, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(gocmd, "run", ".")
	cmd.Dir = module
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go run: %v\n%s", err, out)
	}
	r := openZip(t, files["stdlib.zip"])
	n := 0
	for _, f := range r.File {
		if !strings.HasSuffix(f.Name, "/") {
			n++
		}
	}
	license, _ := fs.ReadFile(stdlib.FS, "LICENSE")
	if got, want := strings.TrimSpace(string(out)), fmt.Sprint(n, len(license), " <nil>"); got != want {
		t.Errorf("the program printed %q, want %q", got, want)
	}
	if !bytes.HasPrefix(files["stdlib.go"], []byte("// Code generated by orochi-stdlib; DO NOT EDIT.\n")) {
		t.Errorf("stdlib.go begins with %q", files["stdlib.go"][:60])
	}
	for _, want := range []string{"package pystdlib", "github.com/i2y/orochi v0.0.0-test,", fmt.Sprintf("magic number\n// %d (cache tag %s)", vm.PYC_MAGIC_NUMBER, stdlibzip.CacheTag), "//go:embed stdlib.zip"} {
		if !bytes.Contains(files["stdlib.go"], []byte(want)) {
			t.Errorf("stdlib.go lacks %q", want)
		}
	}
}

// TestErrors checks the command lines that the command refuses.
func TestErrors(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pystdlib")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"x.py"}, "no output directory: give -o"},
		{[]string{"-o", filepath.Join(t.TempDir(), "py-stdlib")}, `the directory's name "py-stdlib" is not a package name: give one with -pkg`},
		{[]string{"-o", out, "-pkg", "1x"}, "-pkg 1x: not a package name"},
		{[]string{"-o", out, "-m", "nosuch"}, "-m nosuch: no such module in the standard library"},
		{[]string{"-o", out, "-include", "json,nosuch.*"}, "-include nosuch: no such module in the standard library"},
		{[]string{"-o", out, "-include", "csv.*"}, "-include csv.*: csv is not a package"},
		{[]string{"-o", out, "-exclude", "nosuch"}, "-exclude nosuch: no such module in the standard library"},
		{[]string{"-o", out, "-exclude", "json", "-m", "json.tool"}, "-m json.tool: excluded by -exclude json"},
		{[]string{"-o", out, "-exclude", "encodings.utf_8"}, "-exclude encodings.utf_8: the interpreter imports encodings.utf_8 at start-up"},
		{[]string{"-o", out, "-exclude", "encodings"}, "-exclude encodings: the interpreter imports encodings at start-up"},
		{[]string{"-o", out, "-run", ""}, `invalid value "" for flag -run: no program`},
		{[]string{"-o", out, "-run", "'app.py"}, `invalid value "'app.py" for flag -run: a single quote is not closed`},
		{[]string{"-o", out, filepath.Join(t.TempDir(), "missing.py")}, "no such file or directory"},
	} {
		cfg, err := parseArgs(tc.args, io.Discard)
		if err == nil {
			cfg.stdin, cfg.stdout, cfg.stderr = strings.NewReader(""), io.Discard, io.Discard
			_, err = generate(cfg)
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.args, err, tc.want)
		}
	}
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused command line made %s: %v", out, err)
	}
}

// TestMainBlocks checks that the bodies of the if __name__ == "__main__"
// blocks of the library's modules are followed only for -m: heapq's
// imports doctest.
func TestMainBlocks(t *testing.T) {
	files, _ := generateIn(t, filepath.Join(t.TempDir(), "pystdlib"))
	why := reasons(t, files["modules.txt"])
	if why["heapq"] == "" || why["doctest"] != "" {
		t.Errorf("without -m: heapq chosen for %q, doctest for %q; want heapq only", why["heapq"], why["doctest"])
	}
	files, _ = generateIn(t, filepath.Join(t.TempDir(), "pystdlib"), "-m", "heapq")
	why = reasons(t, files["modules.txt"])
	if why["heapq"] != "-m heapq" || why["doctest"] != "imported by heapq" {
		t.Errorf("-m heapq: heapq chosen for %q, doctest for %q", why["heapq"], why["doctest"])
	}
}

// TestRunExit checks that -run records a program that raises SystemExit,
// with a warning when its code is not 0 or None, and that it splits its
// value as a shell does.
func TestRunExit(t *testing.T) {
	dyn := filepath.Join(t.TempDir(), "my tools", "dyn.py")
	if err := os.MkdirAll(filepath.Dir(dyn), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dyn, []byte(dynSource), 0o644); err != nil {
		t.Fatal(err)
	}
	runs := []string{
		shellQuote(dyn) + " graphlib 3",
		shellQuote(dyn) + ` colorsys "it's done"`,
		shellQuote(dyn) + " wave 0",
	}
	var args []string
	for _, r := range runs {
		args = append(args, "-run", r)
	}
	files, output := generateIn(t, filepath.Join(t.TempDir(), "pystdlib"), args...)
	want := "imported graphlib\n" +
		"orochi-stdlib: warning: -run " + runs[0] + ": SystemExit with code 3: the program may have stopped before it imported all the modules it needs\n" +
		"imported colorsys\n" +
		"orochi-stdlib: warning: -run " + runs[1] + `: SystemExit with code "it's done": the program may have stopped before it imported all the modules it needs` + "\n" +
		"imported wave\n"
	if output != want {
		t.Errorf("the runs printed\n%s\nwant\n%s", output, want)
	}
	why := reasons(t, files["modules.txt"])
	for _, name := range []string{"graphlib", "colorsys", "wave"} {
		if got := why[name]; got != "-run "+dyn {
			t.Errorf("%s: chosen for %q, want %q", name, got, "-run "+dyn)
		}
	}
}

// TestShellWords checks that -run splits its value as a POSIX shell does,
// against /bin/sh where there is one, and that it reads back the words
// that shellQuote quotes.
func TestShellWords(t *testing.T) {
	sh, _ := exec.LookPath("/bin/sh")
	for _, tc := range []struct {
		s    string
		want []string
	}{
		{"", nil},
		{" \t\n", nil},
		{"a b  c", []string{"a", "b", "c"}},
		{"  a\tb\n", []string{"a", "b"}},
		{`'a b' "c d"`, []string{"a b", "c d"}},
		{`'it'\''s'`, []string{"it's"}},
		{`''`, []string{""}},
		{`"" a`, []string{"", "a"}},
		{`a''b`, []string{"ab"}},
		{`x"y"'z'`, []string{"xyz"}},
		{`a\ b`, []string{"a b"}},
		{`a\\b`, []string{`a\b`}},
		{`\'`, []string{"'"}},
		{"a\\\nb", []string{"ab"}},
		{" \\\n b", []string{"b"}},
		{`'a\b'`, []string{`a\b`}},
		{`"'"`, []string{"'"}},
		{`'"'`, []string{`"`}},
		{`"a\"b"`, []string{`a"b`}},
		{`"a\\b"`, []string{`a\b`}},
		{`"a\b"`, []string{`a\b`}},
		{`"a\'b"`, []string{`a\'b`}},
		{`"\$x"`, []string{"$x"}},
		{"\"a\\`b\"", []string{"a`b"}},
		{"\"a\\\nb\"", []string{"ab"}},
		{`"$x" *`, []string{"$x", "*"}},
	} {
		got, err := shellWords(tc.s)
		if err != nil || !slices.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("shellWords(%q) = %q, %v; want %q", tc.s, got, err, tc.want)
		}
		if sh == "" || strings.ContainsAny(tc.s, "$*") {
			continue // the shell would expand them
		}
		out, err := exec.Command(sh, "-c", "set -- "+tc.s+"\nfor a do printf '%s\\0' \"$a\"; done").Output()
		var words []string
		for w := range strings.SplitSeq(string(out), "\x00") {
			words = append(words, w)
		}
		if err != nil || !slices.Equal(words[:len(words)-1], tc.want) {
			t.Errorf("%s splits %q into %q, %v; want %q", sh, tc.s, words[:len(words)-1], err, tc.want)
		}
	}
	for _, s := range []string{`'a`, `"a`, `a\`, `"a\"`, `'it'\''s`} {
		if got, err := shellWords(s); err == nil {
			t.Errorf("shellWords(%q) = %q, want an error", s, got)
		}
	}
	words := []string{"app.py", "-v", "", "it's", "a b", `back\slash`, `"quoted"`, "tab\there", "new\nline", "$HOME", "*.py", "ünï", "''"}
	var quoted []string
	for _, w := range words {
		quoted = append(quoted, shellQuote(w))
	}
	if got, err := shellWords(strings.Join(quoted, " ")); err != nil || !slices.Equal(got, words) {
		t.Errorf("shellWords(%s) = %q, %v; want %q", strings.Join(quoted, " "), got, err, words)
	}
}

func TestCommandLine(t *testing.T) {
	got := commandLine([]string{"-o", "py/lib", "-run", "app.py -v", "-include", "encodings.*", "it's.py", ""})
	want := `orochi-stdlib -o py/lib -run 'app.py -v' -include 'encodings.*' 'it'\''s.py' ''`
	if got != want {
		t.Errorf("commandLine = %s, want %s", got, want)
	}
}

// TestEnsurepipCarriesPipWheel checks that stdlib.zip holds ensurepip's
// bundled pip wheel, which ensurepip reads as a resource, when ensurepip is
// chosen, and holds no wheel when it is not.
func TestEnsurepipCarriesPipWheel(t *testing.T) {
	wheels, err := fs.Glob(stdlib.FS, "ensurepip/_bundled/pip-*.whl")
	if err != nil || len(wheels) != 1 {
		t.Fatalf("stdlib.FS has the wheels %q (%v), want one", wheels, err)
	}
	want, err := fs.ReadFile(stdlib.FS, wheels[0])
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files, _ := generateIn(t, filepath.Join(dir, "with"), "-include", "ensurepip", dir)
	got, err := fs.ReadFile(openZip(t, files["stdlib.zip"]), wheels[0])
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("stdlib.zip's %s differs from stdlib.FS's or is missing: %v", wheels[0], err)
	}
	files, _ = generateIn(t, filepath.Join(dir, "without"), "-include", "json", dir)
	for _, f := range openZip(t, files["stdlib.zip"]).File {
		if strings.HasSuffix(f.Name, ".whl") {
			t.Errorf("stdlib.zip holds %s without ensurepip", f.Name)
		}
	}
}
