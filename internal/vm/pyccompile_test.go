package vm

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestPycCompilerParallel compiles sources of the standard library in
// several goroutines without the GIL (PycCompiler.CompileNoGIL) and checks
// that the marshaled code is what compile() makes (CompileGIL), which
// marshal.dumps(compile(source, path, "exec", dont_inherit=True)) gives.
// Run it with -race to check that the parser and the compiler share no
// state between goroutines.
func TestPycCompilerParallel(t *testing.T) {
	lib := testLibDir()
	var paths []string
	for _, dir := range []string{"", "json", "email", "asyncio", "importlib", "test/test_grammar.py"} {
		matches, _ := filepath.Glob(filepath.Join(lib, dir, "*.py"))
		if filepath.Ext(dir) == ".py" {
			matches = []string{filepath.Join(lib, dir)}
		}
		paths = append(paths, matches...)
	}
	if len(paths) < 50 {
		t.Skip("third_party/cpython-src is not fetched")
	}
	sort.Strings(paths)
	if testing.Short() {
		paths = paths[:50]
	}
	ts := newInitializedThreadState(t)
	pc := NewPycCompiler(ts)
	sources := make([][]byte, len(paths))
	for i, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		sources[i] = data
	}
	codes := make([]*bytecode.Code, len(paths))
	errs := make([]error, len(paths))
	var wg sync.WaitGroup
	next := make(chan int)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				codes[i], errs[i] = pc.CompileNoGIL(sources[i], paths[i])
			}
		}()
	}
	for i := range paths {
		next <- i
	}
	close(next)
	wg.Wait()
	fallbacks := 0
	for i, p := range paths {
		// The first compile() of a source in an interpreter can differ
		// from the later ones by the FLAG_REF of a constant (the first
		// compile() of Lib/ftplib.py does not merge its two equal
		// frozensets {'426', '225', '226'}; the next ones do, as CPython
		// does), which this test does not check: it compiles once before.
		if _, err := pc.CompileGIL(ts, sources[i], p); err != nil {
			t.Fatalf("%s: compile(): %v", p, err)
		}
		want, err := pc.CompileGIL(ts, sources[i], p)
		if err != nil {
			t.Fatalf("%s: compile(): %v", p, err)
		}
		if errs[i] != nil {
			// A source with a coding cookie that needs codecs.
			fallbacks++
			continue
		}
		got, err := pc.Marshal(ts, codes[i], p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: the code compiled without the GIL differs from compile()'s", p)
		}
	}
	if fallbacks > len(paths)/10 {
		t.Errorf("%d of %d sources did not compile without the GIL", fallbacks, len(paths))
	}
	// A source that does not compile is an error of compile().
	if _, err := pc.CompileNoGIL([]byte("def (:\n"), "bad.py"); err == nil {
		t.Error("CompileNoGIL compiled a syntax error")
	}
	if _, err := pc.CompileGIL(ts, []byte("def (:\n"), "bad.py"); err == nil {
		t.Error("CompileGIL compiled a syntax error")
	}
}

// TestPycCompilerNullByte checks that no code comes from the part of a
// source before its first null byte: compile() refuses such a source, and a
// pyc file of that part would hide the SyntaxError from the import.
func TestPycCompilerNullByte(t *testing.T) {
	ts := newInitializedThreadState(t)
	pc := NewPycCompiler(ts)
	const want = "SyntaxError: source code string cannot contain null bytes"
	for _, source := range []string{"x = 1\x00\n", "x = 1\n\x00", "\x00", "# \x00\nx = 1\n", "x = '\x00'\n"} {
		if _, err := pc.CompileNoGIL([]byte(source), "null.py"); err == nil {
			t.Errorf("CompileNoGIL compiled %q", source)
		}
		if _, err := pc.CompileGIL(ts, []byte(source), "null.py"); err == nil || err.Error() != want {
			t.Errorf("CompileGIL of %q: %v, want %s", source, err, want)
		}
	}
}
