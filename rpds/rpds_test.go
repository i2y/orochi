package rpds_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"

	"github.com/i2y/orochi"
	_ "github.com/i2y/orochi/rpds"
	"github.com/i2y/orochi/stdlib"
)

// cacheDir keeps the compiled standard library for the interpreters of the
// tests.
var cacheDir string

func TestMain(m *testing.M) {
	cacheDir, _ = os.MkdirTemp("", "orochi-rpds-")
	status := m.Run()
	os.RemoveAll(cacheDir)
	os.Exit(status)
}

func open(t *testing.T) (*orochi.Interpreter, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, StdlibCacheDir: cacheDir, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatal(err)
	}
	return it, &out
}

// setup makes collections in which each level holds the one below it twice, so
// that a walk over one has 2**60 steps, and others that are 200,000 levels deep.
const setup = `
import itertools
from rpds import HashTrieMap as M, HashTrieSet as S, List, Queue, Stack

def wide(f, n=60):
    a = f(1, 2)
    for _ in range(n):
        a = f(a, a)
    return a

def deep(f):
    a = 1
    for _ in range(200_000):
        a = f((a,))
    return a

maps = lambda *v: M({i: x for i, x in enumerate(v)})
class Endless(tuple):  # an iterable for all, reversed() included
    def __reversed__(self): return itertools.repeat(1)
    def __iter__(self): return itertools.repeat(1)
`

// TestStop ends the context in the middle of what has no end: the Run ends
// soon, and the interpreter works afterwards.
func TestStop(t *testing.T) {
	it, out := open(t)
	defer it.Close()
	if err := it.Exec(context.Background(), setup); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	endless := []string{"S(itertools.repeat(1))", "S([1]).update(itertools.repeat(2))", "M(itertools.repeat((1, 2)))", "M().update(itertools.repeat((1, 2)))",
		"M.fromkeys(itertools.repeat(1))", "M({1: 2}).keys() & itertools.repeat(1)", "M({1: 2}).keys() | itertools.repeat(1)", "M({1: 2}).items() | itertools.repeat(1)"}
	for _, f := range []string{"List", "Queue", "Stack", "maps"} {
		endless = append(endless, "hash(wide("+f+"))", "wide("+f+") == wide("+f+")")
	}
	for _, src := range endless {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		start := time.Now()
		err := it.Exec(ctx, src)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", src, err)
		}
		if d := time.Since(start); d > time.Minute {
			t.Errorf("%s: ended after %v", src, d)
		}
		if err := it.Exec(context.Background(), "assert wide(List, 3) == wide(List, 3) and hash(wide(maps, 3)) == hash(wide(maps, 3))"); err != nil {
			t.Errorf("after %s: %v\n%s", src, err, out)
		}
	}
}

// TestMemoryLimit makes collections that grow without end: each raises
// MemoryError.
func TestMemoryLimit(t *testing.T) {
	it, out := open(t)
	defer it.Close()
	if err := it.Exec(context.Background(), setup); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	goLimit := debug.SetMemoryLimit(-1)
	debug.FreeOSMemory()
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	prev := orochi.SetMemoryLimit(int64(s[0].Value.Uint64()-s[1].Value.Uint64()) + 64<<20)
	defer func() {
		orochi.SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	}()
	for _, src := range []string{"Queue(itertools.repeat(1))", "Stack(itertools.count())", "List(Endless())", "S(itertools.count())", "M(zip(itertools.count(), itertools.count()))",
		"M().update(zip(itertools.count(), itertools.count()))", "M.fromkeys(itertools.count())", "M().keys() | itertools.count()", "repr(wide(List))", "repr(wide(maps))"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		start := time.Now()
		err := it.Exec(ctx, src)
		cancel()
		t.Logf("%s: %v", src, time.Since(start).Round(time.Millisecond))
		var exc *orochi.Exception
		if !errors.As(err, &exc) || exc.Type != "MemoryError" {
			t.Errorf("%s: %.300v", src, err)
		}
	}
	if err := it.Exec(context.Background(), "assert list(Queue([1, 2])) == [1, 2]"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

// TestDepth walks over collections that are deeper than the stack may be.
func TestDepth(t *testing.T) {
	it, out := open(t)
	defer it.Close()
	src := setup + `
for f in List, Queue, Stack, lambda v: M({1: v}), lambda v: M({1: v}).values(), lambda v: M({1: v}).items():
    a, b = deep(f), deep(f)
    for walk in repr, hash, lambda v: a == b:
        try:
            walk(a)
        except RecursionError:
            pass
        except TypeError as e:
            assert 'unhashable' in str(e) or 'Unhashable' in str(e), e
        else:
            assert type(a).__name__ in ('ValuesView', 'ItemsView'), (type(a), walk)
try:
    a = 1
    for _ in range(200_000):
        a = S([a])  # which hashes a
except RecursionError:
    pass
else:
    raise AssertionError
a = b = None
`
	if err := it.Exec(context.Background(), src); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
