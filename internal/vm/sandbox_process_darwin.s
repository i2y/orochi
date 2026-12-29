// orochi: the trampoline of sandbox_check of libSystem.

#include "textflag.h"

TEXT libsandbox_check_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libsandbox_sandbox_check(SB)
GLOBL	·libsandbox_check_trampoline_addr(SB), RODATA, $8
DATA	·libsandbox_check_trampoline_addr(SB)/8, $libsandbox_check_trampoline<>(SB)
