package main

// The tests of the three forms of the command on the program corpus of
// internal/aot (../../internal/aot/testdata/prog): the golden report of
// -report; a Go program that embeds orochi and imports the package of
// -out, whose run is compared with an interpreted one; and the binary of
// -o, whose runs are compared with those of the orochi command, which the
// test binary stands in for (TestMain).

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/command"
	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/gobuild"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

var update = flag.Bool("update", false, "rewrite testdata/report.golden")

// progDir is the program corpus, whose entry is main.py. main.py runs the
// driver whose path is its first argument, in its own globals.
const progDir = "../../internal/aot/testdata/prog"

// asOrochi makes the test binary the orochi command.
const asOrochi = "OROCHI_COMPILE_TEST_AS_OROCHI"

// asCompile makes the test binary the orochi-compile command.
const asCompile = "OROCHI_COMPILE_TEST_AS_COMPILE"

func TestMain(m *testing.M) {
	if os.Getenv(asCompile) == "1" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, nil))
	}
	if os.Getenv(asOrochi) == "1" {
		os.Exit(orochiMain())
	}
	if p, err := embedprog.Own(); os.Getenv(asCommand) == "1" || p != nil || err != nil {
		command.Main()
	}
	runtimefds.Free()
	os.Exit(m.Run())
}

// orochiMain runs the test binary as cmd/orochi's main runs the orochi
// command, for the runs of orochi main.py that the binary's runs are
// compared with.
func orochiMain() int {
	vm.UseCFileDescriptors(runtimefds.Free)
	vm.UseCSignalDefaults()
	vm.UseCFileLimit()
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(500)
	}
	cacheDir := ""
	if userCacheDir, err := os.UserCacheDir(); err == nil {
		cacheDir = userCacheDir + string(os.PathSeparator) + "orochi"
	}
	status := vm.Py_BytesMainWithEmbeddedStdlib(os.Args, os.Stdin, os.Stdout, os.Stderr, stdlib.FS, cacheDir)
	if vm.UnhandledKeyboardInterrupt() {
		status = vm.ExitSigint()
	}
	return status
}

// TestReport checks the output of -report on the corpus.
func TestReport(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-report", filepath.Join(progDir, "main.py")}, &stdout, &stderr, nil); status != 0 {
		t.Fatalf("exit status %d\n%s", status, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("-report wrote to stderr:\n%s", stderr.String())
	}
	golden := filepath.Join("testdata", "report.golden")
	if *update {
		if err := os.WriteFile(golden, stdout.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got := stdout.String(); got != string(want) {
		t.Errorf("-report differs from %s (go test -run TestReport -update rewrites it):\n%s", golden, lineDiff(got, string(want)))
	}

	// The flags may follow the entry: orochi-compile app.py -report.
	stdout.Reset()
	if status := run([]string{filepath.Join(progDir, "main.py"), "-report"}, &stdout, &stderr, nil); status != 0 {
		t.Fatalf("with -report after the entry: exit status %d\n%s", status, stderr.String())
	}
	if got := stdout.String(); got != string(want) {
		t.Errorf("with -report after the entry, -report differs from %s:\n%s", golden, lineDiff(got, string(want)))
	}
}

// TestReportRunsNoCode checks that -report runs none of the program's
// code: the entry's top level would print and write a file.
func TestReportRunsNoCode(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	src := fmt.Sprintf("import helper\nprint('the program ran')\nopen(%q, 'w').close()\n\n\ndef f(x: int) -> int:\n    return helper.g(x) + 1\n", marker)
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	helper := fmt.Sprintf("open(%q, 'w').close()\n\n\ndef g(x: int) -> int:\n    return x * 2\n", marker)
	if err := os.WriteFile(filepath.Join(dir, "helper.py"), []byte(helper), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-report", filepath.Join(dir, "app.py")}, &stdout, &stderr, nil); status != 0 {
		t.Fatalf("exit status %d\n%s", status, stderr.String())
	}
	want := "app.py: 1 functions, 1 accepted\n" +
		"app.py:6: f: accepted, frameless (x: int) -> int; reads helper.g; stops: int64 overflow 1, recursion limit or pending work at a call 1, callee stopped 1\n" +
		"helper.py: 1 functions, 1 accepted\n" +
		"helper.py:4: g: accepted, frameless (x: int) -> int; stops: int64 overflow 1; small: only compiled code calls it\n"
	if got := stdout.String(); got != want {
		t.Errorf("-report printed\n%s\nwant\n%s", got, want)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Errorf("-report ran the program's code: %s exists", marker)
	}
}

// TestReportEncodings checks sources in encodings that Python code decodes,
// and that a module whose encoding does not exist is named.
func TestReportEncodings(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"app.py":  "# coding: cp1252\nimport sjis, none\ns = '\x80'\n\n\ndef f(x: int) -> int:\n    return sjis.g(x)\n",
		"sjis.py": "# coding: shift_jis\ns = '\x93\xfa\x96\x7b'\n\n\ndef g(x: int) -> int:\n    return x + 1\n",
		"none.py": "# coding: none\n",
	} {
		writeFile(t, dir, name, src)
	}
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-report", filepath.Join(dir, "app.py")}, &stdout, &stderr, nil); status != 0 {
		t.Fatalf("exit status %d\n%s", status, stderr.String())
	}
	for _, want := range []string{"app.py:6: f: accepted, frameless ", "sjis.py:5: g: accepted, frameless ",
		"\nmodules that raise when the program imports them:\nnone.py: SyntaxError: unknown encoding: none (none.py)\n"} {
		if strings.Count(stdout.String(), want) != 1 {
			t.Errorf("-report does not say %q:\n%s", want, stdout.String())
		}
	}
}

// TestArgs checks the command lines that the command refuses.
func TestArgs(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"a.py", "b.py", "-report"},
		{"-report", "-o", "app", "a.py"},
		{"-pkg", "x", "a.py"},
		{"-report", "-orochi", ".", "a.py"},
		{"-out", "x", "-work", "a.py"},
		{"-report", "-counters", "a.py"},
		{"-record", "t", "-counters", "a.py"},
		{"-record", "t", "-types", "u", "a.py"},
		{"-record", "t", "-report", "a.py"},
		{"-record", "t"},
		{"a.py", "-record", "t", "b.py"},
		{"-version", "a.py"},
		{"-version", "-report"},
		{"-version", "-o", "app"},
		{"-version", "-path", "x"},
		{"-path", "x", "-report", "a.py"},
		{"-path", "", "-o", "app", "a.py"},
		{"-version", "-data", "x"},
		{"-data", "x", "-report", "a.py"},
		{"-version", "-with", "example.com/x"},
		{"-with", "example.com/x", "-report", "a.py"},
		{"-with", "x", "-o", "app", "a.py"},
		{"-data", "", "-o", "app", "a.py"},
		{"-version", "-sandbox"},
		{"-sandbox", "-report", "a.py"},
		{"-allow-read", "in", "-out", "x", "a.py"},
		{"-allow-read", "", "-o", "app", "a.py"},
		{"-allow-net", "http://example.com", "-o", "app", "a.py"},
		{"-allow-env", "A=1", "-o", "app", "a.py"},
		{"-allow-exec=false", "-o", "app", "a.py"},
		{"-confine", "system", "-o", "app", "a.py"},
	} {
		var stdout, stderr bytes.Buffer
		if status := run(args, &stdout, &stderr, nil); status != 2 {
			t.Errorf("%q: exit status %d, want 2\n%s", args, status, stderr.String())
		}
	}
}

// TestVersion checks -version, which prints the version of the module
// github.com/i2y/orochi that the command was built from: the version of
// the test binary, whose main module is orochi's.
func TestVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-version"}, &stdout, &stderr, nil); status != 0 || stderr.Len() != 0 {
		t.Fatalf("exit status %d, stderr %q", status, stderr.String())
	}
	v, _ := gobuild.Version()
	if got, want := stdout.String(), "orochi-compile "+v+"\n"; got != want || v == "" || v == "(unknown)" {
		t.Errorf("stdout %q, want %q", got, want)
	}
}

// TestPackage builds a Go program that embeds orochi and imports the
// package that -out writes for the corpus, runs main.py with a driver in
// it and in this process, which has none of the program's functions
// registered, and compares the two runs; and checks that the program's
// compiled code ran.
func TestPackage(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go program")
	}
	repo := repoRoot(t)
	root := tempDir(t)
	compiledDir := copyProgram(t, root, "progc")
	interpretedDir := copyProgram(t, root, "progi")
	mod := filepath.Join(root, "mod")
	var stderr bytes.Buffer
	if status := run([]string{"-out", filepath.Join(mod, "kernels"), "-counters", filepath.Join(compiledDir, "main.py")}, io.Discard, &stderr, nil); status != 0 {
		t.Fatalf("orochi-compile -out: exit status %d\n%s", status, stderr.String())
	}
	t.Logf("orochi-compile -out:\n%s", stderr.String())
	repoMod, err := os.ReadFile(filepath.Join(repo, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	goMod := fmt.Sprintf("module pkgtest\n\ngo %s\n\nrequire %s v0.0.0-00010101000000-000000000000\n\nreplace %s => %s\n",
		gobuild.GoDirective(repoMod), orochiModule, orochiModule, strconv.Quote(repo))
	goSum, err := os.ReadFile(filepath.Join(repo, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"go.mod": goMod, "go.sum": string(goSum), "main.go": pkgMain} {
		if err := os.WriteFile(filepath.Join(mod, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(root, "pkgprog")
	goCommand(t, mod, "build", "-mod=mod", "-trimpath", "-o", exe)

	driver := writeFile(t, root, "driver.py", pkgDriver)
	counts := filepath.Join(root, "counts.txt")
	compiled := func() string {
		cmd := cpytest.Child(t, exe, compiledDir, driver, counts)
		cmd.Env = childEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", exe, err, out)
		}
		return strings.ReplaceAll(string(out), compiledDir, "<dir>")
	}
	got := compiled()

	var buf bytes.Buffer
	if err := runEmbedded(interpretedDir, driver, &buf); err != nil {
		fmt.Fprintln(&buf, "error:", err)
	}
	want := strings.ReplaceAll(buf.String(), interpretedDir, "<dir>")
	if got != want {
		t.Errorf("the run with the package differs from the interpreted run:\n%s", lineDiff(got, want))
	}
	if !strings.Contains(want, "raises_across int 1 int 0 raises ZeroDivisionError division by zero\n") {
		t.Errorf("the interpreted run did not print the traceback of raises_across:\n%s", want)
	}
	checkCounts(t, counts, pkgCompiled, func() { compiled() })
}

// pkgMain is the main.go of TestPackage's program: it runs main.py of the
// directory os.Args[1] with the driver os.Args[2] as runEmbedded does, and
// writes the counts of the compiled code to os.Args[3].
const pkgMain = `package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"

	"pkgtest/kernels"
)

func main() {
	dir, driver, counts := os.Args[1], os.Args[2], os.Args[3]
	interp, err := orochi.New(orochi.Options{Args: []string{"main.py", driver}, Stdlib: stdlib.FS})
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	if err := interp.RunFile(context.Background(), filepath.Join(dir, "main.py")); err != nil {
		fmt.Println("error:", err)
	}
	interp.Close()
	f, err := os.Create(counts)
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	if err := kernels.WriteCounts(f); err != nil {
		fmt.Println("error:", err)
	}
	f.Close()
}
`

// runEmbedded runs main.py of dir with driver in this process, as pkgMain
// runs it, writing what it prints to stdout.
func runEmbedded(dir, driver string, stdout io.Writer) error {
	interp, err := orochi.New(orochi.Options{Args: []string{"main.py", driver}, Stdlib: stdlib.FS, Stdout: stdout, Stderr: stdout})
	if err != nil {
		return err
	}
	defer interp.Close()
	return interp.RunFile(context.Background(), filepath.Join(dir, "main.py"))
}

// pkgDriver is the driver of TestPackage: calls of the program's compiled
// functions, one of which raises in a callee of another module, and its
// traceback.
const pkgDriver = `
import sys, traceback

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, repr(r))

show('twice', lambda: twice(21))
show('by_from', lambda: by_from(3, 4))
show('by_attr', lambda: by_attr(3.0, 4.0))
show('by_dotted', lambda: by_dotted(2))
show('by_reexport', lambda: by_reexport(2.0))
show('by_cycle', lambda: by_cycle(3))
show('same_names', lambda: same_names(2))
show('loop_attr', lambda: loop_attr(10))
show('kern_calls', lambda: kern_calls(2, 1.5, True))
show('twice big', lambda: twice(2**62))
show('raises_across int 1 int 0', lambda: raises_across(1, 0))
print('path0', sys.path[0])
print('file', __file__)
`

// pkgCompiled are functions whose compiled code the drivers run: other compiled
// code calls the small ones.
var pkgCompiled = []string{"__main__.by_from", "__main__.raises_across", "arith.idiv", "arith.mul",
	"geom.norm2", "pkg.sub.deep.depth", "pkg.impl.scale", "cyc_a.ping", "cyc_b.pong"}

// checkCounts fails the test unless the compiled code of each of names ran,
// by the counts of the file name (WriteCounts). again runs the program once more:
// work that is pending when a function is called, such as that after a garbage
// collection, sends the call to the interpreter, and some of names are called
// once only.
func checkCounts(t *testing.T, name string, names []string, again func()) {
	t.Helper()
	for try := 1; try < 3 && len(notEntered(t, name, names)) > 0; try++ {
		again()
	}
	for fn, problem := range notEntered(t, name, names) {
		t.Errorf("%s %s", fn, problem)
	}
}

// notEntered returns the functions of names whose compiled code did not run, by
// the counts of the file name, with what the counts say of them.
func notEntered(t *testing.T, name string, names []string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("the counts of the compiled code: %v", err)
	}
	entries := make(map[string]int64)
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		// The name of a function, or of one of its loops ("m.f loop 8"), or of
		// the code of the loop for ints that leave the int64s ("m.f loop 8
		// wide"), and three numbers.
		f := strings.Fields(sc.Text())
		if len(f) != 4 && (len(f) != 6 || f[1] != "loop") && (len(f) != 7 || f[1] != "loop" || f[3] != "wide") {
			t.Fatalf("a line of %s is %q", name, sc.Text())
		}
		n, err := strconv.ParseInt(f[len(f)-3], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		entries[strings.Join(f[:len(f)-3], " ")] = n
	}
	problems := make(map[string]string)
	for _, fn := range names {
		n, ok := entries[fn]
		switch {
		case !ok:
			problems[fn] = fmt.Sprintf("has no compiled code in the counts:\n%s", data)
		case n == 0:
			problems[fn] = fmt.Sprintf("has compiled code that did not run: the program's code did not bind\n%s", data)
		}
	}
	return problems
}

// TestBinary builds the binary of the corpus with -o and the checkout of
// this test, and compares its runs with those of orochi main.py: what they
// print, with the program's root written <root>, their exit statuses and
// the signals that end them, and their tracebacks. It checks the paths
// that the binary shows (the zipapp's: sys.path[0] is the binary), that its
// compiled code ran, and that no path of the build is in it.
func TestBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	repo := repoRoot(t)
	root := tempDir(t)
	src := copyProgram(t, root, "src")
	writeFile(t, src, "brk.py", "x = 1\nreturn x\n")
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(bin, "app")
	var stderr bytes.Buffer
	status := run([]string{"-o", app, "-orochi", repo, "-counters", filepath.Join(src, "main.py")}, io.Discard, &stderr, buildEnv())
	if status != 0 {
		t.Fatalf("orochi-compile -o: exit status %d\n%s", status, stderr.String())
	}
	t.Logf("orochi-compile -o:\n%s", stderr.String())
	files, size := 0, int64(0)
	err := filepath.WalkDir(src, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		info, err := e.Info()
		if err == nil {
			files, size = files+1, size+info.Size()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), fmt.Sprintf("orochi-compile: embedded %d .py files under %s, %d bytes", files, src, size)) {
		t.Errorf("orochi-compile did not embed the %d files of the program, %d bytes:\n%s", files, size, stderr.String())
	}
	checkNoBuildPaths(t, app, repo, root)
	checkProfile(t, app)
	testBinaryRuns(t, root, src, bin, true)
}

// TestBundle is TestBinary for orochi.bundle.
func TestBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("orochi.bundle does not work on Windows")
	}
	root := tempDir(t)
	src := copyProgram(t, root, "src")
	writeFile(t, src, "brk.py", "x = 1\nreturn x\n")
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Logf("orochi.bundle:\n%s", bundleBinary(t, filepath.Join(bin, "app"), filepath.Join(src, "main.py")))
	testBinaryRuns(t, root, src, bin, false)
}

// testBinaryRuns compares the runs of the binary app in bin, of the program in
// src, with those of orochi main.py. counts says that the binary writes the
// counts of its compiled functions.
func testBinaryRuns(t *testing.T, root, src, bin string, counts bool) {
	app := filepath.Join(bin, "app")
	t.Run("multiprocessing", func(t *testing.T) { testMultiprocessing(t, root, src, bin) })
	t.Run("selfstart", func(t *testing.T) { testSelfStart(t, root, src, bin) })

	sep := string(os.PathSeparator)
	// The binary run as ./app from its directory has the root
	// <bin>/./app, as CPython makes the path of a zipapp absolute: without
	// normalizing it.
	dotApp := bin + sep + "." + sep + "app"
	for _, c := range []struct {
		name, end string
		argv0     string // how the binary is run: ./app, or app found on PATH
		root      string // the root that the binary shows
		status    string // the end of the process: exec.ProcessState.String()
		counts    bool   // whether the binary wrote the counts
	}{
		{"traceback", "raises_across(1, 0)\n", "./app", dotApp, "exit status 1", true},
		{"exit", "sys.exit(3)\n", "./app", dotApp, "exit status 3", true},
		{"sigint", "raise KeyboardInterrupt\n", "./app", dotApp, "signal: interrupt", false},
		// Run by a search of PATH, as a shell runs app: sys.argv[0] is the
		// file found, as a zipapp's is the path that the kernel gives the
		// interpreter of its #! line.
		{"path", "raises_across(1, 0)\n", "app", app, "exit status 1", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			driver := writeFile(t, root, "driver-"+c.name+".py", binaryDriver+c.end)
			countsFile := filepath.Join(root, "counts-"+c.name+".txt")
			args := []string{driver, "-I", "-X", "dev"}
			binary := func() childRun {
				return runChild(t, bin, app, c.argv0, args, "OROCHI_COMPILE_COUNTS="+countsFile, "PATH="+bin+":/usr/bin:/bin")
			}
			got := binary()
			want := runChild(t, src, os.Args[0], os.Args[0], append([]string{"main.py"}, args...), asOrochi+"=1")
			t.Logf("the binary: %s; facts %q\nstdout:\n%sstderr:\n%s", got.status, got.facts, got.stdout, got.stderr)

			argv0 := c.argv0
			if !strings.Contains(argv0, sep) {
				argv0 = app
			}
			checkFacts(t, "the binary", got.facts, map[string]string{
				"argv0":        argv0,
				"path0":        c.root,
				"file":         c.root + sep + "main.py",
				"arith":        c.root + sep + "arith.py",
				"deep":         c.root + sep + filepath.Join("pkg", "sub", "deep.py"),
				"loader":       "_EmbeddedFileLoader",
				"arith_loader": "_EmbeddedImporter",
			})
			if st1, err := os.Stat(got.facts["path0"]); err != nil {
				t.Errorf("sys.path[0] of the binary: %v", err)
			} else if st2, err := os.Stat(app); err != nil || !os.SameFile(st1, st2) {
				t.Errorf("sys.path[0] of the binary is not the binary: %s", got.facts["path0"])
			}
			checkFacts(t, "orochi main.py", want.facts, map[string]string{
				"argv0":        "main.py",
				"path0":        src,
				"file":         src + sep + "main.py",
				"arith":        src + sep + "arith.py",
				"deep":         src + sep + filepath.Join("pkg", "sub", "deep.py"),
				"loader":       "SourceFileLoader",
				"arith_loader": "SourceFileLoader",
			})

			gotOut, wantOut := strings.ReplaceAll(got.stdout, c.root, "<root>"), strings.ReplaceAll(want.stdout, src, "<root>")
			if gotOut != wantOut {
				t.Errorf("the binary's stdout differs from orochi main.py's:\n%s", lineDiff(gotOut, wantOut))
			}
			gotErr, wantErr := strings.ReplaceAll(got.stderr, c.root, "<root>"), strings.ReplaceAll(want.stderr, src, "<root>")
			if gotErr != wantErr {
				t.Errorf("the binary's stderr differs from orochi main.py's:\n%s", lineDiff(gotErr, wantErr))
			}
			if got.status != want.status || got.status != c.status {
				t.Errorf("the binary ended with %s, orochi main.py with %s; want %s", got.status, want.status, c.status)
			}
			if c.end == "raises_across(1, 0)\n" && !strings.Contains(gotErr, tracebackTail) {
				t.Errorf("the binary's traceback does not end with\n%s\nit is\n%s", tracebackTail, gotErr)
			}
			if counts && c.counts {
				checkCounts(t, countsFile, pkgCompiled, func() { binary() })
			}
		})
	}
}

// TestBinaryExtension builds a binary with extension modules written in Go
// (-with), which its functions, compiled and not, call.
func TestBinaryExtension(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	root := tempDir(t)
	src := filepath.Join(root, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, src, "app.py", `import sys

import fastgeo
import shapes


def scaled(n: int) -> int:
    return n * shapes.corners


def main():
    p = fastgeo.Point(6, 7)
    print(scaled(fastgeo.area(p.x, p.y)), fastgeo.__spec__.origin, 'fastgeo' in sys.builtin_module_names)


main()
`)
	app := filepath.Join(root, "app")
	const extension = "../orochi-build/testdata/fastgeo"
	var stderr bytes.Buffer
	status := run([]string{"-o", app, "-orochi", repoRoot(t), "-with", extension, "-with", extension + "/shapes", filepath.Join(src, "app.py")}, io.Discard, &stderr, buildEnv())
	if status != 0 {
		t.Fatalf("orochi-compile -o -with: exit status %d\n%s", status, stderr.String())
	}
	cmd := cpytest.Child(t, app)
	cmd.Env = childEnv()
	out, err := cmd.CombinedOutput()
	if want := "168 embedded False\n"; err != nil || string(out) != want {
		t.Errorf("the binary printed %q, %v, want %q", out, err, want)
	}
}

// testMultiprocessing checks the helper processes that multiprocessing
// starts with sys.executable, which is the binary app in bin: they run as
// the orochi command runs them, and the tasks find the functions of the
// program.
func testMultiprocessing(t *testing.T, root, src, bin string) {
	app := filepath.Join(bin, "app")
	// A binary that runs its program for the command line of a helper
	// process starts processes without end: the resource tracker, which
	// ends at the end of its input, is the check that it does not.
	driver := writeFile(t, root, "driver-tracker.py", "print('the program ran')\n")
	command := "from multiprocessing.resource_tracker import main;main(0)"
	if r := runChild(t, bin, app, app, []string{"-B", "-c", command}); r.stdout != "" || r.stderr != "" || r.status != "exit status 0" {
		t.Fatalf("the resource tracker: %s\nstdout:\n%sstderr:\n%s", r.status, r.stdout, r.stderr)
	}
	// Any other -c is the program's own.
	if r := runChild(t, bin, app, app, []string{driver, "-c", command}); r.stdout != "the program ran\n" {
		t.Fatalf("a program with the argument -c: %s\nstdout:\n%sstderr:\n%s", r.status, r.stdout, r.stderr)
	}
	command = "import sys; from multiprocessing.forkserver import main; main(3, 4, [], sys_argv=sys.argv[1:], **{})"
	if r := runChild(t, bin, app, app, []string{"-c", command}); r.stdout != "" || !strings.Contains(r.stderr, "needs os.fork") || r.status != "exit status 1" {
		t.Fatalf("the fork server: %s\nstdout:\n%sstderr:\n%s", r.status, r.stdout, r.stderr)
	}

	driver = writeFile(t, root, "driver-spawn.py", spawnDriver)
	// ./app: the spawn method normalizes the path of the entry script.
	for _, argv0 := range []string{app, "./app"} {
		got := runChild(t, bin, app, argv0, []string{driver})
		want := runChild(t, src, os.Args[0], os.Args[0], []string{"main.py", driver}, asOrochi+"=1")
		replace := func(s, dir string) string {
			return strings.ReplaceAll(strings.ReplaceAll(s, bin+"/./app", "<root>"), dir, "<root>")
		}
		gotOut, wantOut := replace(got.stdout, app), replace(want.stdout, src)
		if gotOut != wantOut || !strings.Contains(gotOut, "[0, 2, 4, 6, 8]\n") || !strings.Contains(gotOut, tracebackTail) {
			t.Errorf("the binary's stdout differs from orochi main.py's:\n%s\n%s", lineDiff(gotOut, wantOut), gotOut)
		}
		if got.stderr != want.stderr || got.status != want.status || got.status != "exit status 0" {
			t.Errorf("the binary ended with %s, orochi main.py with %s\n%s", got.status, want.status, lineDiff(got.stderr, want.stderr))
		}
	}
}

// spawnDriver runs functions of the program in processes that the spawn
// method started: one of the entry script, one of a module, and one that
// raises, whose traceback the process formats.
const spawnDriver = `
import multiprocessing
from multiprocessing.pool import RemoteTraceback
with multiprocessing.get_context('spawn').Pool(1) as pool:
    print(pool.map(twice, range(5)))
    print(pool.starmap(idiv, [(7, 2), (-7, 2)]))
    try:
        pool.apply(raises_across, (1, 0))
    except ZeroDivisionError as e:
        print(type(e.__cause__) is RemoteTraceback, e.__cause__)
print(twice.__module__, __name__)
`

// testSelfStart checks that a program that starts sys.executable, which is
// the binary app in bin, does not run again and again.
func testSelfStart(t *testing.T, root, src, bin string) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("the binary does not see which process started it")
	}
	app := filepath.Join(bin, "app")
	driver := writeFile(t, root, "driver-selfstart.py", selfStartDriver)
	run := func(t *testing.T, mode string, interpreted bool) (childRun, int) {
		log := filepath.Join(root, "starts-"+mode+".txt")
		defer os.Remove(log)
		env := []string{"MODE=" + mode, "STARTS=" + log}
		var r childRun
		if interpreted {
			r = runChild(t, src, os.Args[0], os.Args[0], []string{"main.py", driver}, append(env, asOrochi+"=1")...)
		} else {
			r = runChild(t, bin, app, app, []string{driver}, env...)
		}
		starts, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return r, bytes.Count(starts, []byte("\n"))
	}
	const interpreter = "but sys.executable is the program's binary, not a Python interpreter"
	const endless = "the program starts itself without end"
	for _, tc := range []struct {
		mode    string
		starts  int    // how often the program runs
		message string // what the last process says
	}{
		{"command", 1, "the program started sys.executable with -c, " + interpreter},
		{"module", 1, "the program started sys.executable with -m, " + interpreter},
		{"shell", 1, "the program started sys.executable with -c, " + interpreter},
		{"again", 2, endless},
		{"file", 2, endless},
		{"two", 3, endless},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			r, starts := run(t, tc.mode, false)
			if starts != tc.starts || !strings.Contains(r.stdout, tc.message) {
				t.Errorf("the program ran %d times, want %d; %s\nstdout:\n%sstderr:\n%s", starts, tc.starts, r.status, r.stdout, r.stderr)
			}
		})
	}
	// Programs that end run as with orochi main.py.
	for _, mode := range []string{"worker", "argv", "environ", "frozen"} {
		t.Run(mode, func(t *testing.T) {
			got, starts := run(t, mode, false)
			if mode == "frozen" { // an interpreter has no --multiprocessing-fork
				if got.stdout != "0\n" || got.stderr != "" || starts != 1 {
					t.Errorf("%d starts, %s\nstdout:\n%sstderr:\n%s", starts, got.status, got.stdout, got.stderr)
				}
				return
			}
			want, wantStarts := run(t, mode, true)
			if got.stdout != want.stdout || got.stderr != want.stderr || got.status != want.status || starts != wantStarts || starts < 2 {
				t.Errorf("%d starts, %s, orochi main.py %d starts, %s\n%s\n%s", starts, got.status, wantStarts, want.status,
					lineDiff(got.stdout, want.stdout), lineDiff(got.stderr, want.stderr))
			}
		})
	}
}

// selfStartDriver starts the program again in the way that MODE names. It
// notes each run in the file STARTS, and stops at the tenth.
const selfStartDriver = `
import os, subprocess
with open(os.environ['STARTS'], 'a+') as f:
    f.write('start\n')
    f.seek(0)
    if len(f.readlines()) >= 10:
        os._exit(9)
def start(*args, **kw):
    p = subprocess.run([sys.executable, *args], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, **kw)
    print(p.stdout, end='')
match os.environ['MODE']:
    case 'command':
        start('-I', '-X', 'utf8', '-c', 'print(1)')
    case 'module':
        start('-m', 'json')
    case 'shell':
        print(subprocess.run(f"'{sys.executable}' -c 'print(1)'; exit 0", shell=True, stderr=subprocess.PIPE, text=True).stderr)
    case 'again':
        start(sys.argv[1])
    case 'file':
        start(__file__, sys.argv[1])
    case 'two':
        ps = [subprocess.Popen([sys.executable, sys.argv[1]], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True) for _ in '12']
        for p in ps:
            print(p.communicate()[0], end='')
    case 'argv' if len(sys.argv) == 2:
        start(*sys.argv, 'again')
        start(__file__, sys.argv[1], sys.argv[0], 'other')
    case 'argv':
        print(len(sys.argv), sys.argv[-1])
    case 'worker' if len(sys.argv) == 2:
        start(__file__, sys.argv[1], '--worker', '-c')
    case 'worker':
        print(sys.argv[2:], len(sys.argv))
    case 'environ':
        n = int(os.environ.get('N', 0))
        print(n)
        if n < 4:
            start(__file__, sys.argv[1], env={**os.environ, 'N': str(n + 1)})
    case 'frozen':
        import multiprocessing
        sys.frozen = True
        p = multiprocessing.get_context('spawn').Process(target=twice, args=(1,))
        p.start()
        p.join()
        print(p.exitcode)
`

// binaryDriver starts the drivers of TestBinary. The lines that start
// with @ are facts that differ between the binary and orochi main.py,
// which checkFacts checks; the others must be the same.
const binaryDriver = `
import sys, inspect
import arith, pkg.sub.deep
print('@argv0', sys.argv[0])
print('@path0', sys.path[0])
print('@file', __file__)
print('@arith', arith.__file__)
print('@deep', pkg.sub.deep.__file__)
print('@loader', type(__loader__).__name__)
print('@arith_loader', type(arith.__loader__).__name__)
print('argv', sys.argv[1:])
print('main', __name__, __spec__, '__cached__' in globals(), __package__)
print('flags', sys.flags.isolated, sys.flags.dev_mode, sys.flags.safe_path)
print('origin', arith.__spec__.origin.replace(sys.path[0], '<path0>'))
import pkgutil, pkg.sub
for where, path in ('root', [sys.path[0]]), ('pkg', pkg.__path__), ('pkg.sub', pkg.sub.__path__):
    print('modules of', where, sorted((m.name, m.ispkg) for m in pkgutil.iter_modules(path)))
print('calls', twice(21), by_from(3, 4), by_alias(1, 2), by_attr(3.0, 4.0), by_dotted(2), by_reexport(2.0),
      by_cycle(3), same_names(2), via_back(4), loop_attr(10), kern_calls(2, 1.5, True), kern_here(1, 2.0, False),
      raises_across(7, 2))
print(inspect.getsource(raises_across), end='')
print(inspect.getsource(arith.idiv), end='')
try:
    import brk
except SyntaxError as e:
    print(e.text, e.lineno, e.offset, e.end_offset)
sys.stdout.flush()
`

// tracebackTail ends the traceback of the driver "traceback": the frames
// of the compiled code of raises_across and idiv, with their source lines.
const tracebackTail = `  File "<root>/main.py", line 58, in raises_across
    return idiv(a, b) + 1
           ~~~~^^^^^^
  File "<root>/arith.py", line 13, in idiv
    return a // b
           ~~^^~~
ZeroDivisionError: division by zero
`

// A childRun is what a run of a program printed, without its facts, the
// facts, and how it ended.
type childRun struct {
	stdout, stderr string
	facts          map[string]string
	status         string
}

// runChild runs the program exe, with argv0 as its first argument and
// args, in dir, with an environment of PATH, HOME and the variables env
// only (the last value of a variable counts), and returns its run.
func runChild(t *testing.T, dir, exe, argv0 string, args []string, env ...string) childRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	cmd.Args, cmd.Dir, cmd.Env = append([]string{argv0}, args...), dir, append(childEnv(), env...)
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if _, ok := err.(*exec.ExitError); err != nil && !ok || ctx.Err() != nil {
		t.Fatalf("%s: %v (%v)\nstdout:\n%s\nstderr:\n%s", exe, err, ctx.Err(), stdout.String(), stderr.String())
	}
	r := childRun{stderr: stderr.String(), facts: make(map[string]string), status: cmd.ProcessState.String()}
	var out strings.Builder
	for _, line := range strings.SplitAfter(stdout.String(), "\n") {
		if name, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), " "); ok && strings.HasPrefix(name, "@") {
			r.facts[name[1:]] = value
			continue
		}
		out.WriteString(line)
	}
	r.stdout = out.String()
	return r
}

// checkFacts fails the test unless the facts of the run of what are want.
func checkFacts(t *testing.T, what string, facts, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if facts[name] != value {
			t.Errorf("%s: %s is %q, want %q", what, name, facts[name], value)
		}
	}
}

// checkNoBuildPaths fails the test if the binary or its build information
// has the path of the checkout, of the test's directory or of the module
// of the build, a directory orochi-compile-* of the temporary directory.
// (The temporary directory itself is no test: /tmp, os.TempDir's default
// on Linux, is a string of every Go program.)
func checkNoBuildPaths(t *testing.T, app, repo, root string) {
	t.Helper()
	paths := []string{repo, root, filepath.Join(os.TempDir(), "orochi-compile-")}
	if tmp, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		paths = append(paths, filepath.Join(tmp, "orochi-compile-"))
	}
	checkNoPaths(t, app, paths...)
	out, err := exec.Command("go", "version", "-m", app).CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m: %v\n%s", err, out)
	}
	if !bytes.Contains(out, []byte("-trimpath=true")) {
		t.Errorf("the binary was not built with -trimpath:\n%s", out)
	}
}

// checkNoPaths fails the test if the binary has one of paths.
func checkNoPaths(t *testing.T, app string, paths ...string) {
	t.Helper()
	data, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if bytes.Contains(data, []byte(p)) {
			t.Errorf("the binary has the path %s", p)
		}
	}
}

// checkProfile checks that the binary was built with the profile of the
// orochi command, as default.pgo of the module of the build.
func checkProfile(t *testing.T, app string) {
	t.Helper()
	out, err := exec.Command("go", "version", "-m", app).CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m: %v\n%s", err, out)
	}
	if !bytes.Contains(out, []byte("\tbuild\t-pgo=default.pgo\n")) {
		t.Errorf("the binary was not built with the profile of the orochi command:\n%s", out)
	}
}

// repoRoot returns the directory of the checkout that the test runs in.
func repoRoot(t *testing.T) string {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

// tempDir returns a temporary directory by its real path, which the
// import system gives the program's files (/private/var on macOS).
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// copyProgram copies the .py files of the corpus to root/name and returns
// the directory.
func copyProgram(t *testing.T, root, name string) string {
	t.Helper()
	dst := filepath.Join(root, name)
	err := filepath.WalkDir(progDir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(progDir, path)
		if err != nil {
			return err
		}
		if e.IsDir() {
			if e.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !strings.HasSuffix(e.Name(), ".py") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// writeFile writes data to dir/name and returns the file's path.
func writeFile(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// childEnv returns the environment of the programs that the tests run:
// PATH and HOME only.
func childEnv() []string {
	return []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME")}
}

// buildEnv returns the environment of the go command of the tests: the
// test's, without the network (GOPROXY=off): the modules are those that
// built the test.
func buildEnv() []string {
	return append(os.Environ(), "GOPROXY=off")
}

// goCommand runs the go command with args in dir.
func goCommand(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(buildEnv(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// lineDiff returns the lines of got and want from the first that differs.
func lineDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	i := 0
	for i < len(g) && i < len(w) && g[i] == w[i] {
		i++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "from line %d:\n", i+1)
	for j := i; j < len(g) && j < i+12; j++ {
		fmt.Fprintf(&b, "got:  %s\n", g[j])
	}
	for j := i; j < len(w) && j < i+12; j++ {
		fmt.Fprintf(&b, "want: %s\n", w[j])
	}
	return b.String()
}
