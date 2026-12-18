#include "textflag.h"

// func rawGet() uint64
TEXT ·rawGet(SB), NOSPLIT, $8-8
	STMXCSR	csr-4(SP)
	MOVL	csr-4(SP), AX
	MOVQ	AX, ret+0(FP)
	RET

// func rawClear(mask uint64)
TEXT ·rawClear(SB), NOSPLIT, $8-8
	STMXCSR	csr-4(SP)
	MOVQ	mask+0(FP), CX
	NOTL	CX
	ANDL	CX, csr-4(SP)
	LDMXCSR	csr-4(SP)
	RET

// func rawRaise(bits uint64)
TEXT ·rawRaise(SB), NOSPLIT, $8-8
	STMXCSR	csr-4(SP)
	MOVQ	bits+0(FP), CX
	ORL	CX, csr-4(SP)
	LDMXCSR	csr-4(SP)
	RET
