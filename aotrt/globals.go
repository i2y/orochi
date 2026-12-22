package aotrt

import "github.com/i2y/orochi/internal/vm"

// SetGlobal does the STORE_GLOBAL at pc of f, whose name is
// co_names[nameIndex], with the value v, and reports whether it did. Where the
// store can run Python code (a dict with keys that are no strs) or fails, it
// does nothing, and the interpreter runs the instruction.
func SetGlobal(ts *Thread, f *Frame, pc, nameIndex int, v Value) bool {
	return vm.AOTSetGlobal(ts, f, pc, nameIndex, v)
}
