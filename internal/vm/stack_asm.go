//go:build amd64 || arm64

package vm

// goroutine_stack_used returns the size in bytes of the part in use of the
// stack of the calling goroutine.
//
//go:noescape
func goroutine_stack_used() uintptr
