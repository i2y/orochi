// The trampoline of the C library's getrlimit, which fdlimit_darwin.go
// calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT getrlimit_trampoline<>(SB),NOSPLIT,$0-0
	JMP	fdlimit_libc_getrlimit(SB)
GLOBL	·getrlimit_trampoline_addr(SB), RODATA, $8
DATA	·getrlimit_trampoline_addr(SB)/8, $getrlimit_trampoline<>(SB)
