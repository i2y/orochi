package vm

import (
	"os"
	"testing"
)

// TestPythonCodeCalledFromBuiltins runs testdata/entry_table.py: each builtin
// that calls Python code, with each way in which that code ends, plain and with
// a trace function, a profile function and a tool of sys.monitoring, and how
// deep a function comes that calls itself through each of them.
func TestPythonCodeCalledFromBuiltins(t *testing.T) {
	src, err := os.ReadFile("testdata/entry_table.py")
	if err != nil {
		t.Fatal(err)
	}
	checkSameAsCPython(t, string(src))
}
