package vm

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/i2y/orochi/internal/bytecode"
)

// embeddedTestConfig returns a command-like configuration whose executable
// is dir/bin/orochi, with the standard library in os.DirFS.
func embeddedTestConfig(t *testing.T, prefix string) *PyConfig {
	t.Helper()
	bin := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "orochi")
	if err := os.WriteFile(exe, []byte("not a real interpreter\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	config := new(PyConfig)
	PyConfig_InitPythonConfig(config)
	config.ProgramName = &exe
	config.Executable = &exe
	config.Environ = []string{}
	config.SiteImport = 0
	config.WriteBytecode = 0
	config.EmbeddedStdlib = os.DirFS(testStdlibDir)
	config.EmbeddedStdlibIsFallback = true
	return config
}

func TestEmbeddedStdlibFallbackPathConfig(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	virtualPrefix := filepath.Join(t.TempDir(), "missing")
	PREFIX = virtualPrefix
	EXEC_PREFIX = virtualPrefix
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	const src = `import sys, json, sysconfig
print("prefix", sys.prefix)
print("exec_prefix", sys.exec_prefix)
print("stdlib_dir", sys._stdlib_dir)
print("path", repr(sys.path))
print("json_file", json.__file__)
print("loader", type(json.__spec__.loader).__name__)
print("sysconfig", sysconfig.get_path("stdlib"))
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	if stderr != "" {
		t.Errorf("stderr %q, want empty", stderr)
	}
	root := filepath.Join(virtualPrefix, "lib", "python3.14")
	for _, want := range []string{
		"prefix " + virtualPrefix,
		"exec_prefix " + virtualPrefix,
		"stdlib_dir " + root,
		"json_file " + filepath.Join(root, "json", "__init__.py"),
		"loader _EmbeddedImporter",
		"sysconfig " + root,
	} {
		if !strings.Contains(stdout, want+"\n") {
			t.Errorf("stdout does not contain %q:\n%s", want, stdout)
		}
	}
}

func TestEmbeddedStdlibRealInstallationWins(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "install")
	if err := makeTestPythonhome(prefix, testStdlibDir, "lib"); err != nil {
		t.Fatal(err)
	}
	config := embeddedTestConfig(t, prefix)
	const src = `import json
print(type(json.__spec__.loader).__name__)
print(json.__file__)
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	wantFile := filepath.Join(prefix, "lib", "python3.14", "json", "__init__.py")
	want := "SourceFileLoader\n" + wantFile + "\n"
	if stdout != want {
		t.Errorf("stdout %q, want %q; stderr %q", stdout, want, stderr)
	}
}

func TestEmbeddedStdlibRealInstallationAboveExecutableWins(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	outer := filepath.Join(t.TempDir(), "outer")
	if err := makeTestPythonhome(outer, testStdlibDir, "lib"); err != nil {
		t.Fatal(err)
	}
	config := embeddedTestConfig(t, filepath.Join(outer, "tools"))
	const src = `import sys, json
print(sys.prefix)
print(type(json.__spec__.loader).__name__)
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	want := outer + "\nSourceFileLoader\n"
	if stdout != want {
		t.Errorf("stdout %q, want %q; stderr %q", stdout, want, stderr)
	}
}

func TestEmbeddedStdlibRealBuildPrefixWins(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	home := filepath.Join(t.TempDir(), "home")
	if err := makeTestPythonhome(home, testStdlibDir, "lib"); err != nil {
		t.Fatal(err)
	}
	PREFIX = home
	EXEC_PREFIX = home
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	const src = `import sys, json
print(sys.prefix)
print(type(json.__spec__.loader).__name__)
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	want := home + "\nSourceFileLoader\n"
	if stdout != want {
		t.Errorf("stdout %q, want %q; stderr %q", stdout, want, stderr)
	}
}

func TestEmbeddedStdlibExplicitWinsOverRealInstallation(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "install")
	if err := makeTestPythonhome(prefix, testStdlibDir, "lib"); err != nil {
		t.Fatal(err)
	}
	config := embeddedTestConfig(t, prefix)
	config.EmbeddedStdlibIsFallback = false
	const src = `import json
print(type(json.__spec__.loader).__name__)
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	if stdout != "_EmbeddedImporter\n" {
		t.Errorf("stdout %q, want the embedded importer; stderr %q", stdout, stderr)
	}
}

func TestEmbeddedStdlibPythonpathKeepsPrecedence(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	custom := t.TempDir()
	if err := os.WriteFile(filepath.Join(custom, "zzprobe.py"), []byte("value = 'custom'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	config.Environ = []string{"PYTHONPATH=" + custom}
	const src = `import zzprobe, json
print(zzprobe.value, type(zzprobe.__spec__.loader).__name__)
print(type(json.__spec__.loader).__name__)
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	want := "custom SourceFileLoader\n_EmbeddedImporter\n"
	if stdout != want {
		t.Errorf("stdout %q, want %q; stderr %q", stdout, want, stderr)
	}
}

func TestEmbeddedStdlibLoaderOperations(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	const src = `import inspect
import importlib.resources as resources
import json
import json.decoder
loader = json.__spec__.loader
assert loader.is_package('json') is True
assert json.decoder.__spec__.loader.is_package('json.decoder') is False
assert loader.get_filename('json') == json.__file__
assert loader.get_source('json').startswith('r"""JSON')
assert loader.get_data(json.__file__).startswith(b'r"""JSON')
assert loader.get_code('json').co_name == '<module>'
assert resources.files('json').joinpath('decoder.py').is_file()
assert resources.files('json').joinpath('decoder.py').read_text().startswith('"""Implementation')
assert resources.read_binary('json', 'decoder.py').startswith(b'"""Implementation')
assert resources.is_resource('json', 'decoder.py')
assert 'decoder.py' in resources.contents('json')
assert inspect.getsource(json.loads).startswith('def loads')
import traceback
try:
    json.loads('bad')
except json.JSONDecodeError:
    tb = traceback.format_exc()
assert 'json' in tb and 'decoder.py' in tb
assert 'raise JSONDecodeError' in tb
print('ok')
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 || stdout != "ok\n" {
		t.Fatalf("got result %d stdout %q stderr %q", result, stdout, stderr)
	}
}

type embeddedTestOverlayFS struct {
	base    fs.FS
	overlay fs.FS
	prefix  string
}

func (f embeddedTestOverlayFS) Open(name string) (fs.File, error) {
	if name == f.prefix || len(name) > len(f.prefix) && name[:len(f.prefix)+1] == f.prefix+"/" {
		return f.overlay.Open(name)
	}
	return f.base.Open(name)
}

func TestEmbeddedStdlibNamespacePackage(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	overlay := fstest.MapFS{
		"nsprobe":           &fstest.MapFile{Mode: fs.ModeDir},
		"nsprobe/mod.py":    &fstest.MapFile{Data: []byte("value = 42\n")},
		"nsprobe/deep":      &fstest.MapFile{Mode: fs.ModeDir},
		"nsprobe/deep/x.py": &fstest.MapFile{Data: []byte("value = 43\n")},
	}
	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	config.EmbeddedStdlib = embeddedTestOverlayFS{base: os.DirFS(testStdlibDir), overlay: overlay, prefix: "nsprobe"}
	const src = `import nsprobe.mod, nsprobe.deep.x
print(nsprobe.mod.value, nsprobe.deep.x.value)
print(type(nsprobe.__spec__.loader).__name__, type(nsprobe.mod.__spec__.loader).__name__)
`
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	want := "42 43\nNamespaceLoader _EmbeddedImporter\n"
	if stdout != want {
		t.Errorf("stdout %q, want %q; stderr %q", stdout, want, stderr)
	}
}

// runEmbeddedCacheProgram is runConfigProgram without its WriteBytecode=0
// override, so the test can exercise both writing and -B.
func runEmbeddedCacheProgram(t *testing.T, config *PyConfig, src string) (string, string, int) {
	t.Helper()
	var stdout, stderr strings.Builder
	config.Stdin = strings.NewReader("")
	config.Stdout = &stdout
	config.Stderr = &stderr
	ts, status := Py_InitializeFromConfig(config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
	}
	result := PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if result != 0 {
		PyErr_DisplayException(ts, PyErr_GetRaisedException(ts))
	}
	finalStatus := Py_FinalizeEx(ts)
	if result == 0 && finalStatus != 0 {
		result = finalStatus
	}
	return stdout.String(), stderr.String(), result
}

// TestEmbeddedStdlibTracebacks checks that the traceback of an exception of
// an import from embedded files has no frame of their importer, as that of
// an import from files on disk has none of importlib.
func TestEmbeddedStdlibTracebacks(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	config.EmbeddedStdlib = embeddedTestOverlayFS{base: os.DirFS(testStdlibDir), overlay: fstest.MapFS{
		"brkprobe":             &fstest.MapFile{Mode: fs.ModeDir},
		"brkprobe/__init__.py": &fstest.MapFile{Data: []byte("")},
		"brkprobe/syntax.py":   &fstest.MapFile{Data: []byte("x = 1 +\n")},
		"brkprobe/zero.py":     &fstest.MapFile{Data: []byte("def f():\n    1/0\nf()\n")},
	}, prefix: "brkprobe"}
	const src = `import traceback
for name in 'syntax', 'zero', 'missing':
    try:
        __import__('brkprobe.' + name)
    except Exception as e:
        print(type(e).__name__, [f.name for f in traceback.extract_tb(e.__traceback__)])
`
	const want = "SyntaxError ['<module>']\nZeroDivisionError ['<module>', '<module>', 'f']\nModuleNotFoundError ['<module>']\n"
	stdout, stderr, result := runConfigProgram(t, config, src)
	if result != 0 || stdout != want {
		t.Fatalf("got result %d stdout %q stderr %q, want stdout %q", result, stdout, stderr, want)
	}
}

func TestEmbeddedStdlibCacheDir(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	cacheDir := t.TempDir()
	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	config.OptimizationLevel = 1
	config.WriteBytecode = 1
	config.EmbeddedStdlibCacheDir = cacheDir
	stdout, stderr, result := runEmbeddedCacheProgram(t, config, "import json\nprint('ok')\n")
	if result != 0 || stdout != "ok\n" {
		t.Fatalf("first run: result %d stdout %q stderr %q", result, stdout, stderr)
	}
	magic := fmt.Sprintf("%08x", uint32(PYC_MAGIC_NUMBER_TOKEN))
	// The cache file name is hex of the little-endian bytes, not of the integer.
	magic = magic[6:8] + magic[4:6] + magic[2:4] + magic[0:2]
	cacheFile := filepath.Join(cacheDir, magic, "opt-1", "json", "__init__.pyc")
	st, err := os.Stat(cacheFile)
	if err != nil || st.Size() <= 16 {
		var existing []string
		filepath.WalkDir(cacheDir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				existing = append(existing, path)
			}
			return nil
		})
		t.Fatalf("cache file %s: stat %v, err %v; stdout %q stderr %q existing %v", cacheFile, st, err, stdout, stderr, existing)
	}

	config = embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	config.OptimizationLevel = 1
	config.WriteBytecode = 1
	config.EmbeddedStdlibCacheDir = cacheDir
	stdout, stderr, result = runEmbeddedCacheProgram(t, config, "import json\nprint('ok')\n")
	if result != 0 || stdout != "ok\n" {
		t.Fatalf("cached run: result %d stdout %q stderr %q", result, stdout, stderr)
	}

	cacheDir = t.TempDir()
	config = embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	config.OptimizationLevel = 1
	config.WriteBytecode = 0
	config.EmbeddedStdlibCacheDir = cacheDir
	stdout, stderr, result = runEmbeddedCacheProgram(t, config, "import json\nprint('ok')\n")
	if result != 0 || stdout != "ok\n" {
		t.Fatalf("-B run: result %d stdout %q stderr %q", result, stdout, stderr)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("WriteBytecode=0 wrote cache entries: %v", entries)
	}
}

// TestEmbeddedStdlibTrustedBytecode checks that the bytecode of a library
// that is part of the executable (EmbeddedStdlibTrusted, as the command's
// is) is read without the marshal verifier, as the frozen modules are, and
// that the bytecode of another library is read with it. The pyc holds a
// function that the verifier rejects, as it writes to the register of its free
// variable, and that nothing calls; the source differs, so the output shows
// which was imported.
func TestEmbeddedStdlibTrustedBytecode(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	modSource := "class C:\n    def m(self):\n        return [0, 1, 2]\ndef unused(x):\n    return lambda: x\n"
	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "gen"))
	stdout, stderr, result := runConfigProgram(t, config, fmt.Sprintf(
		"import marshal, sys\nprint(sys.implementation.cache_tag)\nprint(marshal.dumps(compile(%q, 'mod.py', 'exec')).hex())\n", modSource))
	lines := strings.Fields(stdout)
	if result != 0 || len(lines) != 2 {
		t.Fatalf("compiling the pyc: result %d stdout %q stderr %q", result, stdout, stderr)
	}
	code, err := hex.DecodeString(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	encoded := func(op bytecode.Op, a int64) []byte {
		return append(binary.AppendVarint([]byte{byte(op), 0}, a), 0, 0)
	}
	lambda := append(encoded(bytecode.OpLoadDeref, 1), encoded(bytecode.OpReturn, 1)...)
	if n := bytes.Count(code, lambda); n != 1 {
		t.Fatalf("the code of the lambda is %d times in the marshal data", n)
	}
	code = bytes.Replace(code, lambda, append(encoded(bytecode.OpLoadDeref, 0), encoded(bytecode.OpReturn, 0)...), 1)
	pyc := make([]byte, 16, 16+len(code))
	binary.LittleEndian.PutUint32(pyc[0:4], uint32(PYC_MAGIC_NUMBER_TOKEN))
	binary.LittleEndian.PutUint32(pyc[4:8], 0b1) // unchecked hash-based
	pyc = append(pyc, code...)
	pycName := "tprobe/__pycache__/mod." + lines[0] + ".pyc"
	overlay := fstest.MapFS{
		"tprobe":             &fstest.MapFile{Mode: fs.ModeDir},
		"tprobe/__init__.py": &fstest.MapFile{Data: []byte("")},
		"tprobe/mod.py":      &fstest.MapFile{Data: []byte("class C:\n    pass\n")},
		"tprobe/__pycache__": &fstest.MapFile{Mode: fs.ModeDir},
		pycName:              &fstest.MapFile{Data: pyc},
	}

	for _, trusted := range []bool{true, false} {
		config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
		config.EmbeddedStdlib = embeddedTestOverlayFS{base: os.DirFS(testStdlibDir), overlay: overlay, prefix: "tprobe"}
		config.EmbeddedStdlibTrusted = trusted
		// _embedded_code unmarshals only the bytes object that
		// _embedded_read returned for the pyc file: not a copy of it, and
		// not the bytes of a source file.
		src := fmt.Sprintf(`import tprobe
g = type(tprobe.__spec__.loader).get_code.__globals__
read, code = g['_embedded_read'], g['_embedded_code']
data = read(%[1]q)
copied = type(code(%[1]q, bytes(bytearray(data)))).__name__
source = code('tprobe/mod.py', read('tprobe/mod.py'))
data = read(%[1]q)
print(source, copied, type(code(%[1]q, data)).__name__)
try:
    import tprobe.mod
except ValueError as e:
    print('ValueError', str(e).startswith('bad marshal data ('))
else:
    print(tprobe.mod.C().m())
`, pycName)
		want := "None NoneType code\n[0, 1, 2]\n"
		if !trusted {
			want = "None NoneType NoneType\nValueError True\n"
		}
		stdout, stderr, result := runConfigProgram(t, config, src)
		if result != 0 || stdout != want {
			t.Errorf("trusted %v: result %d stdout %q, want %q; stderr %q", trusted, result, stdout, want, stderr)
		}
	}

	// The importer reads the pyc file once, as CPython's
	// SourceLoader.get_code does.
	config = embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	library := countingFS{FS: embeddedTestOverlayFS{base: os.DirFS(testStdlibDir), overlay: overlay, prefix: "tprobe"}, opens: map[string]int{}}
	config.EmbeddedStdlib = library
	config.EmbeddedStdlibTrusted = true
	stdout, stderr, result = runConfigProgram(t, config, "import tprobe.mod\nprint(tprobe.mod.C().m())\n")
	if result != 0 || stdout != "[0, 1, 2]\n" || library.opens[pycName] != 1 {
		t.Errorf("importing tprobe.mod: result %d stdout %q, %d opens of %s; stderr %q", result, stdout, library.opens[pycName], pycName, stderr)
	}
}

// countingFS counts the opens of each name of its FS.
type countingFS struct {
	fs.FS
	opens map[string]int
}

func (f countingFS) Open(name string) (fs.File, error) {
	f.opens[name]++
	return f.FS.Open(name)
}
