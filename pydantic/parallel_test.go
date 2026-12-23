package pydantic_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/i2y/orochi"
	_ "github.com/i2y/orochi/pydantic"
	"github.com/i2y/orochi/stdlib"
)

// cacheDir keeps the compiled standard library for the interpreters of the
// tests.
var cacheDir string

func TestMain(m *testing.M) {
	cacheDir, _ = os.MkdirTemp("", "orochi-pydantic-")
	status := m.Run()
	os.RemoveAll(cacheDir)
	os.Exit(status)
}

// open returns an interpreter that finds testdata/workload.py and the host
// modules, and what it writes.
func open(t testing.TB, modules ...*orochi.Module) (*orochi.Interpreter, *bytes.Buffer) {
	t.Helper()
	var path []string
	for _, dir := range []string{"testdata", "../internal/pydantic/testdata/site"} {
		dir, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		path = append(path, dir)
	}
	var out bytes.Buffer
	it, err := orochi.New(orochi.Options{Path: path, Stdlib: stdlib.FS, StdlibCacheDir: cacheDir, Modules: modules, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatal(err)
	}
	return it, &out
}

func exec(t testing.TB, it *orochi.Interpreter, out *bytes.Buffer, src string) {
	t.Helper()
	if err := it.Exec(context.Background(), src); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

// TestThreads lets threads use the same objects, with functions in the schema
// that release the GIL.
func TestThreads(t *testing.T) {
	it, out := open(t)
	defer it.Close()
	exec(t, it, out, `
import sys, threading, itertools
from workload import *
w = Workload()
sys.setswitchinterval(1e-6)
failures = []

def run(f, *args):
    def target():
        try:
            f(*args)
        except BaseException as e:
            failures.append(e)
    return threading.Thread(target=target)

def all_of(*threads):
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    if failures:
        raise failures[0]

def work(i):
    for n in range(40):
        w.check((i * 5 + n) % 24)

all_of(*[run(work, i) for i in range(8)])

# One iterator for all threads: each item comes once, or the call raises.
slow = cs.no_info_after_validator_function(pause, cs.int_schema())
it = SchemaValidator(cs.generator_schema(slow)).validate_python(iter(map(str, range(4000))))
got = []

def take():
    while True:
        try:
            got.append(next(it))
        except StopIteration:
            return
        except RuntimeError as e:
            assert str(e) == 'Already borrowed'
        try:
            it.index, repr(it)
        except RuntimeError as e:
            assert str(e) == 'Already mutably borrowed'

all_of(*[run(take) for _ in range(6)])
assert sorted(got) == list(range(4000)), len(got)
`)
}

// TestParallelInterpreters opens and closes interpreters in eight goroutines.
// Each has a model, an enum and functions of its own, and uses the patterns,
// time zones and URLs that the others use.
func TestParallelInterpreters(t *testing.T) {
	rounds := 4
	if testing.Short() {
		rounds = 1
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for round := range rounds {
				it, out := open(t)
				exec(t, it, out, fmt.Sprintf(`
from workload import *
w = Workload()
for k in range(24):
    w.check((k + %d) %% 24)
# Patterns that push each other out of the cache.
for k in range(70):
    v = SchemaValidator(cs.str_schema(pattern=f'^(a|é)*{k + %d}$'))
    assert v.validate_python(f'aé{k + %[2]d}') and not v.isinstance_python('aéx')
`, i, round))
				if err := it.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}
		})
	}
	wg.Wait()
}
