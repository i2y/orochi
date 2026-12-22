package vm

import "testing"

// The helpers of the tests of compiled code (aot_test.go), which are in
// package vm_test so that they reach the runtime through package aotrt, as
// generated code does.

// RunOrochi is runOrochi for package vm_test.
func RunOrochi(src string) (stdout, stderr string, status int) { return runOrochi(src) }

// AOTLibDir is testEmbeddedLibDir for package vm_test.
func AOTLibDir() string { return testEmbeddedLibDir() }

// AOTTestCode is the key of a code object that AOTTestFunctions compiled.
type AOTTestCode struct {
	Firstlineno int
	Argcount    int
	Hash        [32]byte
}

// AOTTestFunctions compiles src as the module file filename with orochi's
// compiler, as orochi-compile does, and returns the keys of the code
// objects among the module's constants that AOTCodeHash covers, by
// co_qualname.
func AOTTestFunctions(t testing.TB, src, filename string) map[string]AOTTestCode {
	t.Helper()
	ts := newInitializedThreadState(t)
	co := Py_CompileStringExFlags(ts, []byte(src), filename, Py_file_input, nil, -1)
	if co.IsNULL() {
		t.Fatalf("compiling %s: %s", filename, formatExceptionForPanic(ts))
	}
	funcs := make(map[string]AOTTestCode)
	for _, c := range asCode(co).coConsts.ObItem {
		if !PyCode_Check(c) {
			continue
		}
		fc := asCode(c)
		if hash, ok := AOTCodeHash(fc); ok {
			funcs[fc.coQualname.goString()] = AOTTestCode{Firstlineno: fc.coFirstlineno, Argcount: fc.coArgcount, Hash: hash}
		}
	}
	return funcs
}
