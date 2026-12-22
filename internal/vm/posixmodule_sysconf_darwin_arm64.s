// The calls of the C library functions whose result alone does not say
// whether they failed (sysconf, pathconf, fpathconf, confstr): errno must
// be 0 before them. The trampolines set it on the thread that makes the
// call, then go on to the function with its arguments; posix_zeroerrno only
// sets it, for a caller that keeps the thread (posix_syscall_errno).

#include "textflag.h"

#define ZERO_ERRNO \
	SUB	$48, RSP; \
	MOVD	LR, 8(RSP); \
	MOVD	R0, 16(RSP); \
	MOVD	R1, 24(RSP); \
	MOVD	R2, 32(RSP); \
	BL	posix_libc___error(SB); \
	MOVW	ZR, (R0); \
	MOVD	32(RSP), R2; \
	MOVD	24(RSP), R1; \
	MOVD	16(RSP), R0; \
	MOVD	8(RSP), LR; \
	ADD	$48, RSP

TEXT posix_sysconf_trampoline<>(SB),NOSPLIT|NOFRAME,$0-0
	ZERO_ERRNO
	JMP	posix_libc_sysconf(SB)
GLOBL	·posix_sysconf_trampoline_addr(SB), RODATA, $8
DATA	·posix_sysconf_trampoline_addr(SB)/8, $posix_sysconf_trampoline<>(SB)

TEXT posix_pathconf_trampoline<>(SB),NOSPLIT|NOFRAME,$0-0
	ZERO_ERRNO
	JMP	posix_libc_pathconf(SB)
GLOBL	·posix_pathconf_trampoline_addr(SB), RODATA, $8
DATA	·posix_pathconf_trampoline_addr(SB)/8, $posix_pathconf_trampoline<>(SB)

TEXT posix_fpathconf_trampoline<>(SB),NOSPLIT|NOFRAME,$0-0
	ZERO_ERRNO
	JMP	posix_libc_fpathconf(SB)
GLOBL	·posix_fpathconf_trampoline_addr(SB), RODATA, $8
DATA	·posix_fpathconf_trampoline_addr(SB)/8, $posix_fpathconf_trampoline<>(SB)

TEXT posix_confstr_trampoline<>(SB),NOSPLIT|NOFRAME,$0-0
	ZERO_ERRNO
	JMP	posix_libc_confstr(SB)
GLOBL	·posix_confstr_trampoline_addr(SB), RODATA, $8
DATA	·posix_confstr_trampoline_addr(SB)/8, $posix_confstr_trampoline<>(SB)

TEXT posix_zeroerrno_trampoline<>(SB),NOSPLIT|NOFRAME,$0-0
	ZERO_ERRNO
	RET
GLOBL	·posix_zeroerrno_trampoline_addr(SB), RODATA, $8
DATA	·posix_zeroerrno_trampoline_addr(SB)/8, $posix_zeroerrno_trampoline<>(SB)
