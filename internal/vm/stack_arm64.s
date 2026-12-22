#include "textflag.h"

// func goroutine_stack_used() uintptr
//
// The first fields of runtime.g are stack.lo and stack.hi ("offset known to
// runtime/cgo", runtime2.go).
TEXT ·goroutine_stack_used(SB), NOSPLIT, $0-8
	MOVD	8(g), R0
	MOVD	RSP, R1
	SUB	R1, R0, R0
	MOVD	R0, ret+0(FP)
	RET
