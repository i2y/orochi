// orochi: errno must be zero before sysconf. The write is in assembly
// because __error returns the thread-local errno address as a uintptr to
// Go, whose unsafe.Pointer conversion go vet rightly rejects.

#include "textflag.h"

TEXT posix_zeroerrno_trampoline<>(SB),NOSPLIT,$0-0
	SUBQ	$8, SP
	CALL	posix_libc___error(SB)
	MOVL	$0, (AX)
	ADDQ	$8, SP
	RET

GLOBL	·posix_zeroerrno_trampoline_addr(SB), RODATA, $8
DATA	·posix_zeroerrno_trampoline_addr(SB)/8, $posix_zeroerrno_trampoline<>(SB)
