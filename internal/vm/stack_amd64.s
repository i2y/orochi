#include "textflag.h"

// func goroutine_stack_used() uintptr
//
// The first fields of runtime.g are stack.lo and stack.hi ("offset known to
// runtime/cgo", runtime2.go).
TEXT ·goroutine_stack_used(SB), NOSPLIT, $0-8
	MOVQ	(TLS), CX
	MOVQ	8(CX), AX
	SUBQ	SP, AX
	MOVQ	AX, ret+0(FP)
	RET
