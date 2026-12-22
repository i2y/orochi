// orochi: the handler of SIGPROF of signalmodule_linux.go. The kernel calls
// it with the C calling convention, on any thread, and restores all
// registers when it returns.

#include "textflag.h"

// The handler adds one to signal_prof_count and wakes who waits for it:
// futex(&signal_prof_count, FUTEX_WAKE | FUTEX_PRIVATE_FLAG, 1).
TEXT signal_prof_handler<>(SB),NOSPLIT|NOFRAME,$0-0
	LEAQ	·signal_prof_count(SB), DI
	LOCK
	INCL	0(DI)
	MOVL	$129, SI
	MOVL	$1, DX
	MOVL	$202, AX // __NR_futex
	SYSCALL
	RET
GLOBL	·signal_prof_handler_addr(SB), RODATA, $8
DATA	·signal_prof_handler_addr(SB)/8, $signal_prof_handler<>(SB)
