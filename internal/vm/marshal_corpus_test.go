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
	data := PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION)
	if data.IsNULL() {
		return []string{fmt.Sprintf("%s: dumps: %s", co.coQualname.goString(), marshalTestError(ts))}
	}
	back, msg := marshalTestLoad(ts, PyBytes_AS_STRING(data))
	if back.IsNULL() {
		where := ""
		if m := marshalInstructionRE.FindStringSubmatch(msg); m != nil {
			if pc, err := strconv.Atoi(m[1]); err == nil && pc < len(co.coPositions) {
				where = fmt.Sprintf(", the instruction is at line %d", co.coPositions[pc].Line)
			}
		}
		return []string{fmt.Sprintf("function %s (defined at line %d%s): %s", co.coQualname.goString(), co.coFirstlineno, where, msg)}
	}
	if d := marshalTestCodeDiff(ts, co, asCode(back)); d != "" {
		return []string{fmt.Sprintf("function %s (defined at line %d): what was read differs from what was written: %s", co.coQualname.goString(), co.coFirstlineno, d)}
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

// marshalCorpusNotCompilable are the files of CPython's Lib that orochi's
// tokenizer cannot compile although CPython can.
var marshalCorpusNotCompilable = map[string]string{
	"test/encoded_modules/module_koi8_r.py": "a source in an encoding other than UTF-8, latin-1 and ASCII (tokenizer.DecodeSource has no codec behind it)",
}

// TestMarshalCPythonLibCorpus is TestMarshalStdlibCorpus for all of CPython's
// Lib, its tests included (about 1800 modules, some seconds).
func TestMarshalCPythonLibCorpus(t *testing.T) {
	if testing.Short() {
		t.Skip("the corpus of CPython's Lib is long")
	}
	root := filepath.Join("..", "..", "third_party", "cpython-src", "Lib")
	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython source not present")
	}
	files := marshalCorpusFiles(t, root)
	marshalCorpus(t, files, func(path string) string {
		// Sources that CPython rejects, as the other tests of the corpus
		// leave them out: bad_coding.py, badsyntax_3131.py, ...
		if strings.HasPrefix(filepath.Base(path), "bad") {
			return "CPython rejects it"
		}
		rel, err := filepath.Rel(root, path)
		if err == nil {
			if reason, ok := marshalCorpusNotCompilable[filepath.ToSlash(rel)]; ok {
				return reason
			}
		}
		return ""
	})
}
