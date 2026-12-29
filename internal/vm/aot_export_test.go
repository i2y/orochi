package vm

import (
	"bytes"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// The helpers of the tests of compiled code (aot_test.go), which are in
// package vm_test so that they reach the runtime through package aotrt, as
// generated code does.

// RegcheckBuild is regcheckBuild for package vm_test.
const RegcheckBuild = regcheckBuild

// RunOrochi is runOrochi for package vm_test.
func RunOrochi(src string) (stdout, stderr string, status int) { return runOrochi(src) }

// WithoutImportCallbacks is withoutImportCallbacks for package vm_test.
func WithoutImportCallbacks(src string) string { return withoutImportCallbacks(src) }

// RunOrochiWith is RunOrochi with built-in modules that only this run has.
func RunOrochiWith(src string, modules ...BuiltinModule) (stdout, stderr string, status int) {
	var out, errs bytes.Buffer
	src += "\n"
	var config PyConfig
	PyConfig_InitPythonConfig(&config)
	config.Stdin, config.Stdout, config.Stderr = strings.NewReader(""), &out, &errs
	config.SafePath, config.UserSiteDirectory, config.WriteBytecode = 1, 0, 0
	config.RunCommand = &src
	config.BuiltinModules = modules
	ts, st := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(st) {
		return "", "start-up: " + st.ErrMsg, 1
	}
	status = Py_RunMain(ts)
	return out.String(), errs.String(), processExitStatus(status)
}

// AOTLibDir is testEmbeddedLibDir for package vm_test.
func AOTLibDir() string { return testEmbeddedLibDir() }

// AOTTestCode is the key of a code object that AOTTestFunctions compiled, and
// its instructions.
type AOTTestCode struct {
	Firstlineno int
	Argcount    int
	Hash        [32]byte
	Code        []bytecode.Instr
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
			funcs[fc.coQualname.goString()] = AOTTestCode{Firstlineno: int(fc.coFirstlineno), Argcount: fc.coArgcount, Hash: hash, Code: fc.instructions()}
		}
	}
	return funcs
}

// AOTTestBreaker returns what is pending for ts, as bits.
func AOTTestBreaker(ts *ThreadState) uint64 { return ts.evalBreakerBits.Load() }

// AOTTestPend returns a function that makes a call of callable pending work
// of the interpreter of ts, whose exception is that of the work.
func AOTTestPend(ts *ThreadState, callable Value) func() {
	interp := ts.interp
	return func() {
		Py_AddPendingCall(interp, func(ts *ThreadState, arg any) int {
			if PyObject_CallNoArgs(ts, callable).IsNULL() {
				return -1
			}
			return 0
		}, nil)
	}
}
