//go:build !amd64 && !arm64

package vm

// goroutine_stack_used is not known here: only the count of the recursing
// calls (_Py_EnterRecursiveCallTstate) guards the stack.
func goroutine_stack_used() uintptr { return 0 }
