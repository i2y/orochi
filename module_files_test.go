package orochi

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/i2y/orochi/stdlib"
)

// filesFS are the Python files of the package geo, whose module written in Go is
// geo._native.
func filesFS() fstest.MapFS {
	files := fstest.MapFS{}
	for name, text := range map[string]string{
		"python/geo/__init__.py":                         "from ._native import area\nfrom . import shapes\nwhere = 'files'\n",
		"python/geo/shapes.py":                           "from geo import _native\ndef square(x):\n    return _native.area(x, x)\n",
		"python/geo/__main__.py":                         "import sys, geo\nprint('main', geo.area(2, 3), sys.argv[1:])\n",
		"python/geo/_native.py":                          "raise ImportError('the module in Python is for an interpreter without the one in Go')\n",
		"python/geo/data/places.txt":                     "Tokyo\n",
		"python/geotool.py":                              "import geo\nname = 'geotool ' + geo.where\n",
		"python/geo-1.2.0.dist-info/METADATA":            "Metadata-Version: 2.1\nName: geo\nVersion: 1.2.0\n",
		"python/geo-1.2.0.dist-info/entry_points.txt":    "[console_scripts]\ngeo = geo:main\n",
		"python/README.md":                               "not Python\n",
		"python/geo-stubs/__init__.pyi":                  "",
		"python/__pycache__/geotool.cpython-315.pyc":     "",
		"python/geo/__pycache__/__init__.cpython-315.py": "",
	} {
		files[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return files
}

func filesModule() *Module {
	return NewModule("geo._native", Members{"area": FuncOf("area", func(w, h int64) int64 { return w * h })}).WithFiles(filesFS(), "python")
}

// TestModuleFiles imports the Python files of a module, in an interpreter without
// sys.path and in a sandbox that reads nothing.
func TestModuleFiles(t *testing.T) {
	const program = `
import geo, geotool, importlib.metadata, importlib.resources, importlib.util, inspect, pkgutil, sys, traceback
assert geo.area(6, 7) == 42 and geo.shapes.square(3) == 9 and geotool.name == 'geotool files'
assert geo.__name__ == 'geo' and geo._native.__spec__.name == 'geo._native' and geo.__file__.endswith('__init__.py'), geo.__file__
assert importlib.metadata.version('geo') == '1.2.0'
assert [e.name for e in importlib.metadata.entry_points(group='console_scripts') if e.module == 'geo'] == ['geo']
assert importlib.resources.files('geo').joinpath('data', 'places.txt').read_text() == 'Tokyo\n'
assert sorted(m.name for m in pkgutil.iter_modules(geo.__path__)) == ['__main__', '_native', 'shapes']
assert inspect.getsource(geo.shapes.square).startswith('def square')
try:
    geo.shapes.square(None)
except TypeError as e:
    text = ''.join(traceback.format_exception(e))
    assert 'return _native.area(x, x)' in text and 'shapes.py' in text, text
assert importlib.util.find_spec('geo_other') is None and importlib.util.find_spec('README') is None
try:
    import geo.missing
except ModuleNotFoundError as e:
    assert e.name == 'geo.missing'
print('ok', flush=True)
`
	for _, sandbox := range []*Sandbox{nil, {}} {
		var out bytes.Buffer
		it, err := New(Options{Stdlib: stdlib.FS, Modules: []*Module{filesModule()}, Stdout: &out, Sandbox: sandbox})
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Exec(context.Background(), program); err != nil {
			t.Errorf("sandbox %v: %v\n%s", sandbox != nil, err, asyncTraceback(err))
		} else if out.String() != "ok\n" {
			t.Errorf("output %q", out.String())
		}
		if err := it.Close(); err != nil {
			t.Error(err)
		}
	}
	// Another interpreter has none of it.
	it, err := New(Options{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	if err := it.Exec(context.Background(), "import importlib.util\nassert importlib.util.find_spec('geo') is None and importlib.util.find_spec('geotool') is None"); err != nil {
		t.Error(err)
	}
}

// TestModuleFilesPath puts folders on sys.path that have the name of the package: one
// with an __init__.py is imported, and one without is not, as a namespace package is
// what an import finds last.
func TestModuleFilesPath(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"package/geo/__init__.py":              "where = 'path'\n",
		"package/geo-2.0.0.dist-info/METADATA": "Metadata-Version: 2.1\nName: geo\nVersion: 2.0.0\n",
		"module/geo.py":                        "where = 'path module'\n",
		"source/geo/geo.go":                    "package geo\n",
	} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for folder, want := range map[string]string{"package": "path 2.0.0", "module": "path module 1.2.0", "source": "files 1.2.0", "missing": "files 1.2.0"} {
		var out bytes.Buffer
		it, err := New(Options{Stdlib: stdlib.FS, Path: []string{filepath.Join(dir, folder)}, Modules: []*Module{filesModule()}, Stdout: &out})
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Exec(context.Background(), "import geo\nfrom importlib.metadata import distributions, version\nassert [d.name for d in distributions()].count('geo') == 1\nprint(geo.where, version('geo'), flush=True)"); err != nil || out.String() != want+"\n" {
			t.Errorf("%s: %q, %v, want %q", folder, out.String(), err, want)
		}
		if err := it.Close(); err != nil {
			t.Error(err)
		}
	}
}

// TestModuleFilesExecutor gives a module with files to the sessions of an Executor.
func TestModuleFilesExecutor(t *testing.T) {
	e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, Modules: []*Module{filesModule()}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	res, err := e.Execute(context.Background(), "import geo, geotool\ngeo.shapes.square(4)")
	if err != nil || res.Exception != nil || res.Value != "16" {
		t.Errorf("result %+v, %v", res, err)
	}
	names, err := e.Modules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if all := " " + strings.Join(names, " ") + " "; !strings.Contains(all, " geo ") || !strings.Contains(all, " geotool ") {
		t.Errorf("Modules: %v", names)
	}
}

func TestModuleFilesErrors(t *testing.T) {
	fsOf := func(names ...string) fstest.MapFS {
		files := fstest.MapFS{}
		for _, name := range names {
			files[name] = &fstest.MapFile{}
		}
		return files
	}
	for _, c := range []struct {
		module, dir string
		files       fstest.MapFS
		want        string
	}{
		{"geo._native", "nothing", filesFS(), "WithFiles of the module geo._native: "},
		{"geo._native", "../python", filesFS(), "WithFiles of the module geo._native: "},
		{"geo._native", "python", fsOf("python/README.md"), "python has no Python package: a pattern of go:embed leaves out"},
		{"geo._native", "python", fsOf("python/geo/shapes.py"), "the folder geo has no __init__.py: a pattern of go:embed"},
		{"geo", "python", fsOf("python/geo/__init__.py"), "the package geo has the name of the module: give the module another one, such as geo._native"},
		{"geo._native", "python", fsOf("python/geo/__init__.py", "python/geo.py"), "geo is both a package and a module"},
	} {
		func() {
			defer func() {
				if r, _ := recover().(string); !strings.Contains(r, c.want) {
					t.Errorf("%s: panic %q, want %q", c.dir, r, c.want)
				}
			}()
			NewModule(c.module, nil).WithFiles(c.files, c.dir)
		}()
	}
	func() {
		defer func() {
			if r, _ := recover().(string); !strings.Contains(r, "it has files already") {
				t.Errorf("twice: panic %q", r)
			}
		}()
		filesModule().WithFiles(filesFS(), "python")
	}()

	with := func(name, pkg string) *Module { return NewModule(name, nil).WithFiles(fsOf(pkg+"/__init__.py"), ".") }
	for _, c := range []struct {
		modules []*Module
		want    string
	}{
		{[]*Module{with("a._native", "geo"), with("b._native", "geo")}, `the package "geo" comes with two host modules, "a._native" and "b._native"`},
		{[]*Module{with("a._native", "json")}, `the package "json" of the host module "a._native" has the name of a module that is part of orochi`},
		{[]*Module{with("a._native", "geo"), NewModule("geo", nil)}, `the package "geo" of the host module "a._native" has the name of another host module`},
	} {
		if _, err := New(Options{Stdlib: stdlib.FS, Modules: c.modules}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("New: %v, want %q", err, c.want)
		}
	}
	if got := filesModule().Packages(); strings.Join(got, " ") != "geo geotool" {
		t.Errorf("Packages: %q", got)
	}
	if NewModule("geo", nil).Packages() != nil {
		t.Error("a module without files has Packages")
	}
}
