// orochi: the signal handlers of signalmodule_linux.go. The kernel calls
// them with the C calling convention and restores the registers when they
// return.

#include "textflag.h"

// The handler of intr_signal (signalmodule_eintr.go), which does nothing:
// the signal ends the system call of its thread.
TEXT signal_intr_handler<>(SB),NOSPLIT|NOFRAME,$0-0
	RET
GLOBL	·signal_intr_handler_addr(SB), RODATA, $8
DATA	·signal_intr_handler_addr(SB)/8, $signal_intr_handler<>(SB)
