// orochi: the handler of SIGPROF of signalmodule_linux.go. The kernel calls
// it with the C calling convention, on any thread, and restores all
// registers when it returns.

#include "textflag.h"

// The handler adds one to signal_prof_count and wakes who waits for it:
// futex(&signal_prof_count, FUTEX_WAKE | FUTEX_PRIVATE_FLAG, 1).
TEXT signal_prof_handler<>(SB),NOSPLIT|NOFRAME,$0-0
	MOVD	$·signal_prof_count(SB), R0
again:
	LDAXRW	(R0), R1
	ADDW	$1, R1
	STLXRW	R1, (R0), R2
	CBNZW	R2, again
	MOVD	$129, R1
	MOVD	$1, R2
	MOVD	$98, R8 // __NR_futex
	SVC
	RET
GLOBL	·signal_prof_handler_addr(SB), RODATA, $8
DATA	·signal_prof_handler_addr(SB)/8, $signal_prof_handler<>(SB)
