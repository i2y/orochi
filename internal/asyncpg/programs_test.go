package asyncpg

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// bytecodeCache is a directory that the interpreters of the tests share, so
// that only the first one compiles asyncpg and the standard library.
var bytecodeCache string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "orochi-asyncpg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bytecodeCache = dir
	status := m.Run()
	os.RemoveAll(dir)
	os.Exit(status)
}

// runPython runs src as __main__ in a new interpreter and returns what it
// writes, with an error when it raises.
func runPython(src string) (output string, err error) { return runPythonEnv(src, nil) }

// runPythonEnv is runPython with the environment environ; nil is that of the
// process.
func runPythonEnv(src string, environ []string) (output string, err error) {
	var out bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
		output = out.String()
	}()
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.UseHashSeed = 1 // PYTHONHASHSEED=0
	config.Environ = environ
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = &out
	config.WriteBytecode = 0
	config.EmbeddedStdlib = stdlib.FS
	config.EmbeddedStdlibCacheDir = bytecodeCache
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		return "", fmt.Errorf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	rc := vm.PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if vm.Py_FinalizeEx(ts) < 0 {
		return "", fmt.Errorf("finalization failed")
	}
	if rc != 0 {
		return "", fmt.Errorf("the program raised")
	}
	return "", nil
}

// knownDifferences reads testdata/name.differs, if there is one: pairs of
// lines, "-" and a line of name.out, "+" and what orochi writes in its place.
// Other lines say why. The .out files stay what the original wrote.
func knownDifferences(t *testing.T, name string) map[string]string {
	data, err := os.ReadFile(filepath.Join("testdata", name+".differs"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	pairs, old := map[string]string{}, ""
	for line := range strings.SplitSeq(string(data), "\n") {
		if s, ok := strings.CutPrefix(line, "-"); ok {
			old = s
		} else if s, ok := strings.CutPrefix(line, "+"); ok {
			pairs[old] = s
		}
	}
	return pairs
}

// runProgram runs testdata/name.py and compares its output with name.out,
// which asyncpg 0.32.0 with its compiled modules wrote on CPython 3.12.
func runProgram(t *testing.T, name string) {
	t.Helper()
	folder, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(folder, name+".out"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(want), "\n")
	left := knownDifferences(t, name)
	for i, line := range lines {
		if changed, ok := left[line]; ok {
			lines[i] = changed
			delete(left, line)
		}
	}
	for line := range left {
		t.Errorf("%s.out does not have the line %q", name, line)
	}
	// Nothing of the user's settings of PostgreSQL is looked at. A datetime
	// without a time zone is one of the local time: the .out files are of a
	// machine nine hours ahead of UTC.
	got, err := runPythonEnv(fmt.Sprintf(`import runpy, sys
sys.path.insert(0, %s)
sys.argv = [%s]
runpy.run_path(sys.argv[0], run_name='__main__')
`, strconv.Quote(folder), strconv.Quote(filepath.Join(folder, name+".py"))), []string{"HOME=" + t.TempDir(), "TZ=JST-9"})
	if err != nil {
		t.Errorf("%v", err)
	}
	compareLines(t, strings.Join(lines, "\n"), got)
}

// compareLines reports the first lines in which got is not want.
func compareLines(t *testing.T, want, got string) {
	t.Helper()
	if got == want {
		return
	}
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	line := func(lines []string, i int) string {
		if i < len(lines) {
			return strconv.Quote(lines[i])
		}
		return "(no line)"
	}
	const most = 20
	bad := 0
	for i := 0; i < len(w) || i < len(g); i++ {
		if line(w, i) != line(g, i) {
			if bad++; bad <= most {
				t.Errorf("line %d:\n got %s\nwant %s", i+1, line(g, i), line(w, i))
			}
		}
	}
	if bad > most {
		t.Errorf("%d lines differ", bad)
	}
}

func TestCodecs(t *testing.T)     { t.Parallel(); runProgram(t, "codecs") }
func TestContainers(t *testing.T) { t.Parallel(); runProgram(t, "containers") }
func TestRecord(t *testing.T)     { t.Parallel(); runProgram(t, "record") }
func TestFlows(t *testing.T)      { t.Parallel(); runProgram(t, "flows") }
func TestConnect(t *testing.T)    { t.Parallel(); runProgram(t, "connect") }

// TestUUIDBase: UUID has uuid.UUID in its MRO, which does not have it among its subclasses,
// and yet it has at once what changes in that class.
func TestUUIDBase(t *testing.T) {
	got, err := runPython(`import gc, uuid
from asyncpg.pgproto import pgproto
u = pgproto.UUID('12345678123456781234567812345678')
def make(n):
    def attr(self): return n
    return attr
for use in (lambda o: o.attr(), lambda o: getattr(o, 'attr')(), lambda o: type(o).attr(o), lambda o: super(type(o), o).attr()):
    for n in range(3):
        uuid.UUID.attr = make(n)
        gc.collect()
        print(*{use(u) for _ in range(300)}, end=' ')
del uuid.UUID.attr
print(hasattr(u, 'attr'), isinstance(u, uuid.UUID))
`)
	if want := "0 1 2 0 1 2 0 1 2 0 1 2 False True\n"; err != nil || got != want {
		t.Errorf("%q, %v, want %q", got, err, want)
	}
}
