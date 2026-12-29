package gentest_test

// The runs of the tests: each test runs a program with the corpus in a
// directory gen, where the code objects of its modules bind to the generated
// Go (package compiled, whose functions have the paths gen/<module>.py), in a
// directory mix, where they bind to that of package mixed, which has frameless
// code, and in a directory geni, where they do not bind, and compares what
// these print.

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/compiled"
	"github.com/i2y/orochi/internal/aot/gentest/counters"
	"github.com/i2y/orochi/internal/aot/gentest/looped"
	"github.com/i2y/orochi/internal/aot/gentest/mixed"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
)

// TestMain fixes the hash secret, as the tests of internal/vm do, and
// gives the programs the standard library.
func TestMain(m *testing.M) {
	flag.Parse()
	if flag.Lookup("test.list").Value.String() != "" {
		os.Exit(m.Run())
	}
	if isStub() {
		os.Exit(runGenerated())
	}
	runtimefds.Free() // which package aotrt links
	os.Setenv("PYTHONHASHSEED", "0")
	lib, err := filepath.Abs(gentest.LibDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Setenv("PYTHONPATH", lib)
	// The tests count the runs of compiled code and make it stop as often as
	// they can: it stays in use however little it pays.
	vm.AOTKeep(true)
	code := m.Run()
	// Every stop kind is generated and fires: when every test ran and
	// passed (no -run filter; on Windows TestStopsSignals, the only test
	// of StopCallLocals, is skipped).
	if code == 0 && flag.Lookup("test.run").Value.String() == "" && runtime.GOOS != "windows" {
		for k := aot.StopUnbound; int(k) < aot.NumStopKinds; k++ {
			if !fired[k] {
				fmt.Fprintf(os.Stderr, "FAIL: no compiled run of the tests stopped with %s\n", k)
				code = 1
			}
		}
	}
	os.Exit(code)
}

// funcIndex returns the index of the compiled function module.qualname in
// the counts.
func funcIndex(name string) int {
	for i, n := range compiled.Names() {
		if n == name {
			return i
		}
	}
	if isStub() {
		return -1
	}
	panic("gentest: no compiled function " + name)
}

// The functions of aotmod, the module of the hand-written kernels of
// internal/vm/aot_test.go.
var (
	aotFibIdx   = funcIndex("aotmod.fib")
	aotFloopIdx = funcIndex("aotmod.floop")
	aotIdivIdx  = funcIndex("aotmod.idiv")
	aotHypIdx   = funcIndex("aotmod.hyp")
	aotIaddIdx  = funcIndex("aotmod.iadd")
	aotIdiv1Idx = funcIndex("aotmod.idiv1")
	aotIdiv2Idx = funcIndex("aotmod.idiv2")
	aotRecIdx   = funcIndex("aotmod.rec")
)

// counts are the counts of a run, by function, and the stops by function
// and instruction.
type counts struct {
	entries, stops, unwinds []int64
	stopsAt, aftersAt       [][]int64
	kinds                   [][]int64 // by function and aot.StopKind
	pendingAt               [][]int64 // the pending work done in place
	names                   []string
}

func snapshot() counts {
	s := compiled.Snapshot()
	n := len(s)
	c := newCounts(n, compiled.Names())
	for i, x := range s {
		c.entries[i], c.stops[i], c.unwinds[i] = x.Entries, x.Stops, x.Unwinds
		c.stopsAt[i], c.aftersAt[i], c.kinds[i], c.pendingAt[i] = x.StopsAt, x.AftersAt, x.Kinds, x.PendingAt
	}
	return c
}

func newCounts(n int, names []string) counts {
	return counts{make([]int64, n), make([]int64, n), make([]int64, n), make([][]int64, n), make([][]int64, n), make([][]int64, n), make([][]int64, n), names}
}

// mixedCounts returns the counts of c, those of a generated package that has
// the default forms.
func mixedCounts(c *counters.Counters) counts {
	s := c.Snapshot()
	out := newCounts(len(s), c.Names)
	for i, x := range s {
		out.entries[i], out.stops[i], out.unwinds[i] = x.Entries, x.Stops, x.Unwinds
		out.stopsAt[i], out.aftersAt[i], out.kinds[i], out.pendingAt[i] = x.StopsAt, x.AftersAt, x.Kinds, x.PendingAt
	}
	return out
}

// index returns the index of the function name in c.
func (c counts) index(name string) int {
	for i, n := range c.names {
		if n == name {
			return i
		}
	}
	panic("gentest: no compiled function " + name)
}

// fired are the stop kinds that the compiled runs of the tests counted, in
// the code of either corpus; TestMain checks that every kind fired.
var fired = map[aot.StopKind]bool{}

// noteFired records the kinds of the stops of c.
func noteFired(c counts) {
	for _, ks := range c.kinds {
		for k, n := range ks {
			if n != 0 {
				fired[aot.StopKind(k)] = true
			}
		}
	}
}

// zero reports whether no compiled code ran.
func (c counts) zero() bool {
	for i := range c.entries {
		if c.entries[i] != 0 || c.stops[i] != 0 || c.unwinds[i] != 0 {
			return false
		}
	}
	return true
}

// String shows the counts of the functions whose compiled code ran.
func (c counts) String() string {
	var b strings.Builder
	names := c.names
	for i := range c.entries {
		if c.entries[i] != 0 || c.stops[i] != 0 || c.unwinds[i] != 0 {
			fmt.Fprintf(&b, "%s: %d entries, %d stops, %d unwinds; ", names[i], c.entries[i], c.stops[i], c.unwinds[i])
		}
	}
	if b.Len() == 0 {
		return "no compiled code ran"
	}
	return b.String()
}

// testDirs writes the modules of the corpus to the directories gen, whose
// code objects bind, and geni, whose code objects do not.
func testDirs(t testing.TB) (compiledDir, interpretedDir string) {
	t.Helper()
	root := corpusDirs(t, gentest.CorpusDir, "geni")
	return filepath.Join(root, gentest.CorpusDir), filepath.Join(root, "geni")
}

// corpusDirs writes the modules of the corpus to the directories dirs of a
// new directory, which it returns.
func corpusDirs(t testing.TB, dirs ...string) string {
	t.Helper()
	mods, err := gentest.Corpus(gentest.RootDir)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, d := range dirs {
		dir := filepath.Join(root, d)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, m := range mods {
			if err := os.WriteFile(filepath.Join(dir, m.Name+".py"), m.Src, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

// withoutImportCallbacks, on the first line of a program, takes the callbacks away that
// importlib gives to the weak references to the locks of its imports, and collects the
// locks of the imports before. A callback runs after a collection of Go's, at any depth:
// at the recursion limit it cannot, and the program prints that its exception is
// ignored. (CPython runs it as the import ends.)
const withoutImportCallbacks = `exec("import gc, sys, _weakref as w, _frozen_importlib as i; i._blocking_on._KeyedRef.remove = None; ` +
	`m = i._weakref = type(sys)('m'); m._remove_dead_weakref = w._remove_dead_weakref; m.ref = lambda lock, cb: w.ref(lock); ` +
	`i._module_locks.clear(); gc.collect()", {}); `

// runIn runs prog in-process, as `orochi -P -s -B -c` runs a program,
// with dir first on sys.path and aotmod imported, and returns its standard
// output, its standard error and its exit status, with dir written <dir>.
func runIn(dir, prog string) string {
	src := "import sys\nsys.path.insert(0, " + strconv.Quote(dir) + ")\nimport aotmod\n" + prog
	if strings.Contains(prog, "setrecursionlimit") {
		src = withoutImportCallbacks + src
	}
	var stdout, stderr bytes.Buffer
	status := vm.Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src}, strings.NewReader(""), &stdout, &stderr)
	if runtime.GOOS != "windows" {
		status &= 0xff
	}
	out := stdout.String() + "-- stderr\n" + stderr.String() + "-- exit status " + strconv.Itoa(status) + "\n"
	return strings.ReplaceAll(out, dir, "<dir>")
}

// compiledRun is true while kernelCompare runs its program with the
// compiled corpus.
var compiledRun atomic.Bool

// kernelCompare is framedCompare, and also runs prog with the corpus of
// package mixed, once as it is and once with code that stops at one of four
// tests of a stop, which both must print the same. (Not for a prog that prints
// the inline caches, which frameless code does not fill, or that waits for
// pending work at the entry of a function that has no frame.)
func kernelCompare(t *testing.T, prog string) (string, counts) {
	t.Helper()
	out, c := framedCompare(t, prog)
	noteFired(compareMixed(t, prog, out, 0))
	compareMixed(t, prog, out, 4)
	return out, c
}

// framedCompare runs prog with the interpreted corpus and with the compiled
// one, in which each function has a frame, fails the test when the two print
// anything different, when compiled code ran for the interpreted corpus or
// when the program failed, and returns the output and the counts of the
// compiled run.
func framedCompare(t *testing.T, prog string) (string, counts) {
	t.Helper()
	compiledDir, interpretedDir := testDirs(t)
	compiled.Reset()
	want := runIn(interpretedDir, prog)
	if c := snapshot(); !c.zero() {
		t.Errorf("compiled code ran for the interpreted corpus: %v", c)
	}
	compiled.Reset()
	compiledRun.Store(true)
	got := runIn(compiledDir, prog)
	compiledRun.Store(false)
	c := snapshot()
	noteFired(c)
	if got != want {
		t.Errorf("the compiled corpus's run differs from the interpreted one's:\n%s", outputDiff(got, want))
	}
	if !strings.Contains(want, "-- exit status 0\n") {
		t.Errorf("the program failed:\n%s", want)
	}
	return want, c
}

// compareMixed runs prog with the corpus of package mixed, whose code stops at
// every n-th test of a stop when n is not 0, fails the test when prog does not
// print want, the output of the interpreted run, and returns the counts of the
// run.
func compareMixed(t *testing.T, prog, want string, n int64) counts {
	t.Helper()
	dir := filepath.Join(corpusDirs(t, gentest.MixedDir), gentest.MixedDir)
	mixed.Counters.Reset()
	mixed.Counters.StopEvery.Store(n)
	got := runIn(dir, prog)
	mixed.Counters.StopEvery.Store(0)
	c := mixedCounts(mixed.Counters)
	if got != want {
		t.Errorf("the run with frameless code (forced stops: %d) differs from the interpreted one's:\n%s", n, outputDiff(got, want))
	}
	noteFired(compareLooped(t, prog, want, n))
	return c
}

// compareLooped is compareMixed for package looped, of whose code the
// interpreter enters only the loops.
func compareLooped(t *testing.T, prog, want string, n int64) counts {
	t.Helper()
	dir := filepath.Join(corpusDirs(t, gentest.LoopedDir), gentest.LoopedDir)
	looped.Counters.Reset()
	looped.Counters.StopEvery.Store(n)
	got := runIn(dir, prog)
	looped.Counters.StopEvery.Store(0)
	if got != want {
		t.Errorf("the run with compiled loops (forced stops: %d) differs from the interpreted one's:\n%s", n, outputDiff(got, want))
	}
	return mixedCounts(looped.Counters)
}

// outputDiff shows the first lines where got and want differ.
func outputDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl == wl {
			continue
		}
		fmt.Fprintf(&b, "line %d:\n  compiled:    %s\n  interpreted: %s\n", i+1, gl, wl)
		if shown++; shown == 10 {
			b.WriteString("...\n")
			break
		}
	}
	return b.String()
}

// aotCheckRan fails the test unless the compiled code of each of funcs ran.
func aotCheckRan(t *testing.T, c counts, funcs ...int) {
	t.Helper()
	for _, i := range funcs {
		if c.entries[i] == 0 {
			t.Errorf("the compiled code of %s did not run: %v", c.names[i], c)
		}
	}
}

// aotCheckOutput fails the test unless out has each of lines.
func aotCheckOutput(t *testing.T, out string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(out, line) {
			t.Errorf("the output has no %q:\n%s", line, out)
		}
	}
}
