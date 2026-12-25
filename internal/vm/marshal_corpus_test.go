package vm

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// marshalCorpusFiles returns the .py files under root, in path order.
func marshalCorpusFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".py") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

var marshalInstructionRE = regexp.MustCompile(`instruction (\d+) `)

// marshalCorpusFailures round-trips the code object co and the code objects
// that it holds through marshal, and returns what the verifier rejects, one
// entry for each innermost function that it rejects: the function, its line,
// and the error, which names the instruction, with the line of that
// instruction. The load of an enclosing code object reads the nested ones, so
// it fails whenever one of them does; only the objects whose nested ones all
// pass are reported.
func marshalCorpusFailures(t *testing.T, ts *ThreadState, co *PyCodeObject) []string {
	t.Helper()
	var failures []string
	for _, c := range co.coConsts.ObItem {
		if PyCode_Check(c) {
			failures = append(failures, marshalCorpusFailures(t, ts, asCode(c))...)
		}
	}
	if len(failures) != 0 {
		return failures
	}
	// The evaluator ends an async for without its exception when END_ASYNC_FOR
	// reads the register that the handler has for it, and only that one. The
	// compiler makes no other.
	for _, h := range co.coExceptiontable {
		if in := &co.code[h.Target]; in.Op == bytecode.OpEndAsyncFor && (in.A != h.Reg || h.Lasti) {
			return []string{fmt.Sprintf("function %s (defined at line %d): the END_ASYNC_FOR at %d reads r%d, the handler is %+v",
				co.coQualname.goString(), int(co.coFirstlineno), h.Target, in.A, h)}
		}
	}
	data := PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION)
	if data.IsNULL() {
		return []string{fmt.Sprintf("%s: dumps: %s", co.coQualname.goString(), marshalTestError(ts))}
	}
	back, msg := marshalTestLoad(ts, PyBytes_AS_STRING(data))
	if back.IsNULL() {
		where := ""
		if m := marshalInstructionRE.FindStringSubmatch(msg); m != nil {
			if pc, err := strconv.Atoi(m[1]); err == nil && pc < len(co.positions()) {
				where = fmt.Sprintf(", the instruction is at line %d", co.positions()[pc].Line)
			}
		}
		return []string{fmt.Sprintf("function %s (defined at line %d%s): %s", co.coQualname.goString(), int(co.coFirstlineno), where, msg)}
	}
	if d := marshalTestCodeDiff(ts, co, asCode(back)); d != "" {
		return []string{fmt.Sprintf("function %s (defined at line %d): what was read differs from what was written: %s", co.coQualname.goString(), int(co.coFirstlineno), d)}
	}
	return nil
}

// marshalCorpus compiles each file of files with the compiler and writes the
// module's code object and every function in it through marshal and back,
// which runs the verifier (marshalVerifier) on all of them. The code that the
// compiler makes must pass it, as it is what the embedded library and the
// pyc files hold, and the interpreter loop reads registers without checking
// them: an instruction that may read an unbound register makes the compiler
// wrong, as the check of a load that it removed in a function of timeit,
// where the loop of an inlined comprehension could bind nothing.
//
// A file that does not compile is a failure, unless mayNotCompile gives the
// reason why it is not meant to, or cannot yet.
func marshalCorpus(t *testing.T, files []string, mayNotCompile func(path string) string) {
	t.Helper()
	ts := newInitializedThreadState(t)
	compiled, skipped, failed := 0, 0, 0
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		cv := Py_CompileStringExFlags(ts, src, file, Py_file_input, nil, -1)
		if cv.IsNULL() {
			msg := marshalTestError(ts)
			if mayNotCompile(file) != "" {
				skipped++
				continue
			}
			failed++
			t.Errorf("%s: does not compile: %s", file, msg)
			continue
		}
		compiled++
		decodeTestCode(asCode(cv))
		for _, f := range marshalCorpusFailures(t, ts, asCode(cv)) {
			failed++
			t.Errorf("%s: %s", file, f)
		}
	}
	t.Logf("%d modules compiled and round-tripped through marshal, %d that may not compile did not, %d failures", compiled, skipped, failed)
	if compiled == 0 {
		t.Fatal("no module compiled")
	}
}

// TestMarshalStdlibCorpus round-trips the code of every module of the
// embedded standard library (stdlib/lib) through marshal, so that
// the verifier sees all the code that the compiler makes of it: the
// verifier's findings of an instruction that may read an unbound register are
// compiler bugs, which a program that does not take the path does not show.
func TestMarshalStdlibCorpus(t *testing.T) {
	root := filepath.Join("..", "..", "stdlib", "lib")
	files := marshalCorpusFiles(t, root)
	if len(files) < 500 {
		t.Fatalf("%d modules under %s, want 500 or more", len(files), root)
	}
	marshalCorpus(t, files, func(string) string { return "" })
}

// TestMarshalCPythonLibCorpus is TestMarshalStdlibCorpus for all of CPython's
// Lib, its tests included (about 1800 modules, some seconds).
func TestMarshalCPythonLibCorpus(t *testing.T) {
	if testing.Short() {
		t.Skip("the corpus of CPython's Lib is long")
	}
	root := testLibDir()
	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython source not present")
	}
	files := marshalCorpusFiles(t, root)
	marshalCorpus(t, files, func(path string) string {
		// Sources that CPython rejects, as the other tests of the corpus
		// leave them out: bad_coding.py, badsyntax_3131.py, ...
		if strings.HasPrefix(filepath.Base(path), "bad") ||
			strings.HasSuffix(filepath.Dir(path), "badsyntax") {
			return "CPython rejects it"
		}
		return ""
	})
}
