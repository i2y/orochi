//go:build (darwin || linux) && !orochi_nosqlite

package vm

import "testing"

// TestCompiledMistake makes a mistake in the compiled code of a function: no handler of
// the program runs, and the run ends.
func TestCompiledMistake(t *testing.T) {
	keep, code := AOTKeep(true), aotTestCode
	aotRegistry.n.Add(1) // so that _PyCode_New looks for compiled code
	defer func() {
		AOTKeep(keep)
		aotTestCode = code
		aotRegistry.n.Add(-1)
	}()
	f := &AOTFunc{Args: []AOTArg{AOTArgAny}, Entry: func(*ThreadState, *PyFunctionObject, []Value) Value {
		mistake()
		return NULL
	}}
	aotTestCode = func(co *PyCodeObject) *AOTFunc {
		if co.coQualname.goString() == "compiled_mistake" {
			return f
		}
		return nil
	}
	ts := newInitializedThreadState(t)
	endsOnFault(ts.interp)
	PyEval_SaveThread(ts)
	within(t, "the thread", codeRun(ts, `
def compiled_mistake(x): return x
try:
    for _ in range(3): compiled_mistake(1)
except BaseException:
    here()
finally:
    here()
here()
`, NULL, func(*ThreadState) { t.Error("Python code ran after the mistake") }))
	checkMistake(t, ts)
}
