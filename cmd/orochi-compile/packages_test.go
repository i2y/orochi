package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// writeTree writes files, by their slash-separated paths, under dir.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func metadata(name, version string) string {
	return "Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\nRequires-Dist: other>=1\n\nText.\n"
}

// sitePackages are the files of a folder of packages, as an installer makes
// it. HERE is a path of the machine.
var sitePackages = map[string]string{
	"greet/__init__.py":                        "from .words import WORD\nfrom . import _slow as impl\ntry:\n    from . import _speed as impl\nexcept ImportError as e:\n    WHY = type(e).__name__\n\ndef fail():\n    raise ValueError(WORD)  # in the package\n",
	"greet/words.py":                           "import shadow\nWORD = 'hello ' + shadow.WHO\n",
	"greet/_slow.py":                           "",
	"greet/_speed.cpython-315.so":              "machine code",
	"greet/.libs/libspeed.so.1":                "machine code",
	"greet/py.typed":                           "",
	"greet/words.pyi":                          "WORD: str\n",
	"greet/data/hello.txt":                     "hello from a file\n",
	"greet/templates/index.html":               "<p>\u00e9</p>\n",
	"greet/tests/__init__.py":                  "",
	"greet/__pycache__/words.x.pyc":            "of another interpreter",
	"greet_kit-1.2.dist-info/METADATA":         metadata("Greet.Kit", "1.2"),
	"greet_kit-1.2.dist-info/RECORD":           "greet/__init__.py,,\n../../../bin/greet,,\n",
	"greet_kit-1.2.dist-info/entry_points.txt": "[console_scripts]\ngreet = greet:fail\n[greet.plugins]\nwords = greet.words\n",
	"greet_kit-1.2.dist-info/direct_url.json":  `{"url": "file://HERE"}`,
	"greet_kit-1.2.dist-info/INSTALLER":        "pip\n",
	"greet_kit-1.2.dist-info/licenses/LICENSE": "a license\n",
	"space/inner.py":                           "X = 'of a namespace package'\n",
	"shadow.py":                                "WHO = 'first folder'\n",
	"helper.py":                                "raise RuntimeError('the program has a helper of its own')\n",
	"json.py":                                  "raise RuntimeError('the standard library comes first')\n",
	"broken.py":                                "x = 1\ndef f(:\n",
	"latin.py":                                 "# -*- coding: latin-1 -*-\nS = '\xe9'\n",
	"editable.pth":                             "HERE/src\n",
	"bin/greet":                                "#!HERE/python\n",
	"pip/__init__.py":                          "",
	"pip-26.dist-info/METADATA":                metadata("pip", "26"),
	"pydantic_core/__init__.py":                "from ._pydantic_core import *\n",
	"pydantic_core/_pydantic_core.so":          "machine code",
	"pydantic_core-2.50.5.dist-info/METADATA":  metadata("pydantic_core", "2.50.5"),
}

// otherPackages are those of a second folder.
var otherPackages = map[string]string{
	"shadow.py":                      "WHO = 'second folder'\n",
	"space/other.py":                 "X = 'in two folders'\n",
	"other.py":                       "Y = 3\n",
	"other-3.dist-info/METADATA":     metadata("other", "3"),
	"greet_kit-9.dist-info/METADATA": metadata("greet-kit", "9"),
}

// packagesProgram imports packagesShow. PACKAGES has the folders of the
// packages in the run of orochi main.py. The children of multiprocessing
// import the script, but not the module.
const packagesProgram = `
import importlib.metadata as metadata
import importlib.util
import os
import sys
if 'PACKAGES' in os.environ:
    sys.path += os.environ['PACKAGES'].split(os.pathsep)
elif importlib.util.find_spec('pip') or any(d.name == 'pip' for d in metadata.distributions()):
    sys.exit('pip is in the binary')
if __name__ == '__main__':
    import show
`

// packagesShow prints what a program sees of its packages.
const packagesShow = `
import importlib.metadata as metadata
import importlib.resources as resources
import inspect
import json
import os
import pkgutil
import sys
import traceback

import greet
import helper
import latin
import other
import space.inner
import space.other

print(greet.WORD, greet.WHY, greet.impl.__name__, helper.X, latin.S, other.Y, space.inner.X, space.other.X, json.loads('[1]'))
print(greet.__file__, greet.__path__, sys.modules['shadow'].__file__, space.inner.__file__)
print(sys.path[-2:])
for name in 'broken', 'greet._speed', 'missing':
    try:
        __import__(name)
    except ImportError as e:
        print(name, type(e).__name__)
    except SyntaxError as e:
        print(name, e, e.lineno, repr(e.text))
try:
    greet.fail()
except ValueError:
    print(traceback.format_exc())
print(inspect.getsource(greet.fail))

files = resources.files('greet')
print(sorted(p.name for p in files.iterdir() if p.name not in LEFT_OUT))
print(files.joinpath('data', 'hello.txt').read_text(), (files / 'templates/index.html').read_text(encoding='utf-8'))
print(pkgutil.get_data('greet', 'data/hello.txt'), files.joinpath('missing').is_file())
with resources.as_file(files / 'data/hello.txt') as path:
    print(path.name, path.read_text())
with open(files / 'data/hello.txt') as f:
    print(f.read(), os.access(files / 'data', os.R_OK | os.X_OK), os.access(files / 'missing', os.R_OK), sorted(os.listdir(files / 'data')))

names = {d.name: d.version for d in metadata.distributions() if d.name in ('Greet.Kit', 'other')}
print(names)
for name in 'greet-kit', 'GREET_kit', 'greet.kit', 'other', 'greet', 'missing':
    try:
        d = metadata.distribution(name)
        print(name, d.version, d.requires, d.metadata['Name'], d.locate_file('greet/words.py').read_text() if name != 'other' else '')
    except metadata.PackageNotFoundError as e:
        print(name, repr(e))
print([(e.group, e.name, e.load()) for e in metadata.distribution('greet-kit').entry_points][0][:2])
print([f.name for f in metadata.files('greet-kit')], metadata.distribution('greet-kit').read_text('licenses/LICENSE'))
print([e.load().WORD for e in metadata.entry_points(group='greet.plugins')])
print([m.name for m in pkgutil.iter_modules(greet.__path__) if m.name != '_speed'])

# Other interpreters and processes import the packages from the same files.
from concurrent import interpreters
import multiprocessing
seen = 'import sys, greet, importlib.metadata as m; print(greet.WORD, greet.__file__, m.version("greet-kit"), flush=True)'
sys.stdout.flush()
for _ in range(2):
    interp = interpreters.create()
    interp.exec(f'import sys; sys.path[:] = {sys.path}; import helper; print(helper.X)')
    interp.exec(seen)
    interp.close()
p = multiprocessing.get_context('spawn').Process(target=exec, args=(seen, {}))
p.start()
p.join()
print(p.exitcode)
`

// TestPackages builds a binary with two folders of packages, one of them in a
// virtual environment in the program's own directory, and compares what it
// prints with what orochi main.py prints with the folders at the end of sys.path.
func TestPackages(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	root := tempDir(t)
	src := filepath.Join(root, "src")
	site := filepath.Join(src, "env", "lib", "python3.15", "site-packages")
	second := filepath.Join(src, "vendor")
	here := make(map[string]string)
	for name, data := range sitePackages {
		here[name] = strings.ReplaceAll(data, "HERE", root)
	}
	writeTree(t, site, here)
	writeTree(t, second, otherPackages)
	writeTree(t, src, map[string]string{
		// What orochi main.py sees of the folder, and the binary does not.
		"show.py":          "LEFT_OUT = '__pycache__', 'py.typed', 'words.pyi', '_speed.cpython-315.so', '.libs'\n" + packagesShow,
		"main.py":          packagesProgram,
		"helper.py":        "X = 'helper of the program'\n",
		"env/pyvenv.cfg":   "home = " + root + "\n",
		"env/activate.py":  "",
		".venv/pyvenv.cfg": "home = " + root + "\n",
		".venv/lib/x.py":   "",
	})
	app := filepath.Join(root, "app")
	var stderr bytes.Buffer
	status := run([]string{"-o", app, "-path", site, "-path", second, "-orochi", repoRoot(t), filepath.Join(src, "main.py")}, io.Discard, &stderr, buildEnv())
	if status != 0 {
		t.Fatalf("orochi-compile -o: exit status %d\n%s", status, stderr.String())
	}
	for _, want := range []string{
		"embedded 3 .py files under " + src + ",",
		"left out the virtual environment " + filepath.Join(src, "env") + "\n",
		"embedded 16 files of packages under " + site + ",",
		"embedded 5 files of packages under " + second + ",",
		"left out 2 extension modules, which orochi cannot load; an import of one raises ModuleNotFoundError: greet/.libs/libspeed.so.1, greet/_speed.cpython-315.so\n",
		"did not follow editable.pth:",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("orochi-compile did not write %q:\n%s", want, stderr.String())
		}
	}
	checkNoBuildPaths(t, app, repoRoot(t), root)

	output := func(dir, exe string, args []string, env ...string) string {
		t.Helper()
		cmd := cpytest.Child(t, exe, args...)
		cmd.Dir = dir
		cmd.Env = append(childEnv(), env...)
		var errs bytes.Buffer
		cmd.Stderr = &errs
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v\n%s\n%s", exe, err, out, errs.String())
		}
		return string(out)
	}
	got := output(root, app, nil)
	want := output(root, os.Args[0], []string{filepath.Join(src, "main.py")}, asOrochi+"=1", "PYTHONDONTWRITEBYTECODE=1",
		"PACKAGES="+site+string(os.PathListSeparator)+second)
	// The paths, by the name of the folder.
	sep := string(os.PathSeparator)
	got = strings.NewReplacer(app+sep+".site-packages-2", "<second>", app+sep+".site-packages", "<first>", app, "<root>").Replace(got)
	want = strings.NewReplacer(second, "<second>", site, "<first>", src, "<root>").Replace(want)
	if child := "hello first folder <first>/greet/__init__.py 1.2\n"; !strings.HasSuffix(filepath.ToSlash(got), strings.Repeat("helper of the program\n"+child, 2)+child+"0\n") {
		t.Errorf("the other interpreters and the process printed another text:\n%s", got)
	}
	if got != want {
		t.Errorf("the binary prints another text than orochi main.py: %s", lineDiff(got, want))
	}
}

// TestPackageFolders checks what of a folder of packages goes into the binary,
// and the folders that are refused.
func TestPackageFolders(t *testing.T) {
	root := tempDir(t)
	program := filepath.Join(root, "program")
	site := filepath.Join(root, "venv", "lib", "python3.15", "site-packages")
	writeTree(t, program, map[string]string{"main.py": ""})
	writeTree(t, site, sitePackages)
	writeTree(t, filepath.Join(root, "venv"), map[string]string{"pyvenv.cfg": ""})
	old := filepath.Join(root, "old")
	writeTree(t, old, map[string]string{"pydantic_core/__init__.py": "", "pydantic_core-2.41.0.dist-info/METADATA": metadata("pydantic_core", "2.41.0")})

	for _, tc := range []struct{ path, want string }{
		{filepath.Join(root, "missing"), "no such file or directory"},
		{filepath.Join(program, "main.py"), "not a directory"},
		{program, "this is the program's own directory, which is in the binary already"},
		{filepath.Join(root, "venv"), "this is a virtual environment: give its folder of packages, " + site},
		{old, "has pydantic_core 2.41.0, and orochi has 2.50.5"},
	} {
		if _, err := packageFolders([]string{tc.path}, program); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("-path %s: the error %v, want %q", tc.path, err, tc.want)
		}
	}

	// A driver that no file imports: SQLAlchemy imports it by its name.
	driver := filepath.Join(root, "driver")
	writeTree(t, driver, map[string]string{"asyncpg/__init__.py": "", "asyncpg-0.32.0.dist-info/METADATA": metadata("asyncpg", "0.32.0")})
	if folders, err := packageFolders([]string{driver}, program); err != nil {
		t.Error(err)
	} else if needed := neededGoPackages(nil, folders); len(folders[0].files) != 0 || len(needed) != 1 || needed[0].name != "asyncpg" {
		t.Errorf("a folder with asyncpg: %d files, needs %v", len(folders[0].files), needed)
	}

	folders, err := packageFolders([]string{site, site}, program)
	if err != nil {
		t.Fatal(err)
	}
	if folders[0].dir != ".site-packages" || folders[1].dir != ".site-packages-2" {
		t.Errorf("the directories are %q and %q", folders[0].dir, folders[1].dir)
	}
	var names []string
	for _, f := range folders[0].files {
		names = append(names, strings.TrimPrefix(f.Name, ".site-packages/"))
	}
	slices.Sort(names)
	want := []string{"broken.py", "greet/__init__.py", "greet/_slow.py", "greet/data/hello.txt", "greet/templates/index.html", "greet/tests/__init__.py", "greet/words.py",
		"greet_kit-1.2.dist-info/METADATA", "greet_kit-1.2.dist-info/RECORD", "greet_kit-1.2.dist-info/entry_points.txt", "greet_kit-1.2.dist-info/licenses/LICENSE",
		"helper.py", "json.py", "latin.py", "shadow.py", "space/inner.py"}
	if !slices.Equal(names, want) {
		t.Errorf("the files are\n%q, want\n%q", names, want)
	}
}

// TestGoPackages checks that the binary takes the Go of pydantic_core and of
// orochi.serve when a file imports them, and only then.
func TestGoPackages(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   bool
	}{
		{"import orochi.serve", true},
		{"def f():\n    from orochi import (json, serve as s)", true},
		{"from orochi.serve import run", true},
		{"import orochi\nserve = 1", false},
		{"from orochi import json\nx = 'orochi.serve'", false},
		{"from .orochi import serve", false},
		{"import pydantic_core", true},
		{"import os, pydantic_core.core_schema as cs", true},
		{"def f():\n    try:\n        from pydantic_core import SchemaValidator\n    except ImportError: pass", true},
		{"from pydantic_core.core_schema import int_schema", true},
		{"lazy from pydantic_core import to_json", true},
		{"# import pydantic_core\nx = 'pydantic_core'", false},
		{"import pydantic_core_extra", false},
		{"from . import pydantic_core\nfrom .pydantic_core import x", false},
		{"import pydantic", false},
		{"try:\n    from greenlet import getcurrent\nexcept ImportError: pass", true},
		{"import greenlets", false},
		{"from rpds import HashTrieMap", true},
		{"import rpds_py", false},
		{"import asyncpg.pool", true},
		{"import asyncpg_extra", false},
	} {
		found := importedGoPackages([]stdlibzip.File{{Name: "a.txt", Data: []byte("import pydantic_core")}, {Name: "a.py", Data: []byte(tc.source + "\n")}})
		if (len(found) == 1) != tc.want {
			t.Errorf("%q: %d packages, want %v", tc.source, len(found), tc.want)
		}
	}
}

// TestBytecode checks that a binary runs the bytecode in its files, and
// compiles the file when there is none or when it is of another version.
func TestBytecode(t *testing.T) {
	c, err := stdlibzip.NewCompiler(stdlib.FS)
	if err != nil {
		t.Fatal(err)
	}
	pyc := func(source string) []byte {
		data, err := c.Pyc("mod.py", []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	good := pyc("import sys; FROM = 'bytecode', sys._getframe().f_code.co_filename[-8:]\n")
	old := slices.Clone(good)
	old[0]++
	c.Close()
	file := func(data []byte) *fstest.MapFile { return &fstest.MapFile{Data: data} }
	for _, tc := range []struct {
		name string
		pyc  []byte
		want string
	}{
		{"bytecode", good, "('bytecode', '1/mod.py')\n"},
		{"none", nil, "source\n"},
		{"another version", old, "source\n"},
		{"cut", good[:10], "source\n"},
	} {
		files := fstest.MapFS{"main.py": file([]byte("import mod; print(mod.FROM)\n")), "p1/mod.py": file([]byte("FROM = 'source'\n"))}
		if tc.pyc != nil {
			files["p1/"+stdlibzip.PycName("mod.py")] = file(tc.pyc)
		}
		var out bytes.Buffer
		if status := vm.AOTMain([]string{"app"}, strings.NewReader(""), &out, &out, stdlib.FS, "", files, "main.py", []string{"p1"}); status != 0 || out.String() != tc.want {
			t.Errorf("%s: exit status %d, %q, want %q", tc.name, status, out.String(), tc.want)
		}
	}
}

// TestOtherVersions checks a folder of packages with other versions than those
// that orochi has: those of greenlet and rpds-py are left out, with a line that
// says so, and that of pydantic_core is an error.
func TestOtherVersions(t *testing.T) {
	folder := func(names ...string) (*packageFolder, error) {
		dir := t.TempDir()
		for _, name := range names {
			if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		f := &packageFolder{source: dir}
		return f, f.read()
	}
	f, err := folder("app.py", "greenlet/__init__.py", "greenlet-3.2.4.dist-info/METADATA", "rpds/__init__.py", "rpds_py-0.27.1.dist-info/METADATA")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writeFolders(&out, []*packageFolder{f})
	for _, want := range []string{
		"left out greenlet 3.2.4: greenlet 3.5.6 is a part of orochi and takes its place\n",
		"left out rpds-py 0.27.1: rpds-py 2026.12.2 is a part of orochi and takes its place\n",
	} {
		if len(f.files) != 1 || !strings.Contains(out.String(), want) {
			t.Errorf("%d files, output %q, want %q", len(f.files), out.String(), want)
		}
	}
	if f, err = folder("greenlet-3.5.6.dist-info/METADATA", "rpds_py-2026.12.2.dist-info/METADATA"); err != nil || len(f.replaced) != 0 {
		t.Errorf("the version of orochi: %v, %q", err, f.replaced)
	}
	if _, err = folder("pydantic_core-1.0.dist-info/METADATA"); err == nil || !strings.Contains(err.Error(), "install the version that goes with it") {
		t.Errorf("pydantic_core 1.0: %v", err)
	}
}

// TestGoPackageVersions checks the version of goPackages.
func TestGoPackageVersions(t *testing.T) {
	for name, version := range map[string]string{"pydantic_core": "pydantic/pydanticCoreVersion", "cryptography": "cryptography/packageVersion"} {
		dir, constant, _ := strings.Cut(version, "/")
		data, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", dir, "module.go"))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, p := range goPackages {
			if p.name == name {
				found = regexp.MustCompile(constant + ` += "` + regexp.QuoteMeta(p.version) + `"`).Match(data)
			}
		}
		if !found {
			t.Errorf("goPackages has another version of %s than internal/%s", name, dir)
		}
	}
	for _, p := range goPackages {
		if p.name == "greenlet" || p.name == "asyncpg" || p.name == "rpds" {
			info := strings.ReplaceAll(p.distribution(), "-", "_") + "-" + p.version + ".dist-info"
			if _, err := os.Stat(filepath.Join(repoRoot(t), "internal", p.name, "python", info)); err != nil {
				t.Error(err)
			}
		}
	}
}
