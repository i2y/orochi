#include "textflag.h"

// func rawGet() uint64
TEXT ·rawGet(SB), NOSPLIT, $0-8
	MOVD	FPSR, R0
	MOVD	R0, ret+0(FP)
	RET

// func rawClear(mask uint64)
TEXT ·rawClear(SB), NOSPLIT, $0-8
	MOVD	mask+0(FP), R1
	MOVD	FPSR, R0
	BIC	R1, R0, R0
	MOVD	R0, FPSR
	RET

// func rawRaise(bits uint64)
TEXT ·rawRaise(SB), NOSPLIT, $0-8
	MOVD	bits+0(FP), R1
	MOVD	FPSR, R0
	ORR	R1, R0, R0
	MOVD	R0, FPSR
	RET
