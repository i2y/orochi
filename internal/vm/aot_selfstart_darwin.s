// orochi: the trampoline of proc_pidpath of libSystem.

#include "textflag.h"

TEXT libproc_pidpath_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libproc_proc_pidpath(SB)
GLOBL	·libproc_pidpath_trampoline_addr(SB), RODATA, $8
DATA	·libproc_pidpath_trampoline_addr(SB)/8, $libproc_pidpath_trampoline<>(SB)
