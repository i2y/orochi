// orochi: the trampolines of libSystem's POSIX named-semaphore functions.
// sem_open is variadic. Darwin/arm64 passes variadic arguments on the
// stack, so its trampoline cannot be only a jump: the generic syscallN
// trampoline supplies the arguments in registers and this one lays out the
// two variadic arguments as the C ABI requires.

#include "textflag.h"

TEXT multiprocessing_sem_open_trampoline<>(SB),NOSPLIT,$0-0
	SUB	$16, RSP
	MOVD	R2, 0(RSP)	// mode, the first variadic argument
	MOVD	R3, 8(RSP)	// value, the second variadic argument
	BL	multiprocessing_libc_sem_open(SB)
	ADD	$16, RSP
	RET

GLOBL	·multiprocessing_sem_open_trampoline_addr(SB), RODATA, $8
DATA	·multiprocessing_sem_open_trampoline_addr(SB)/8, $multiprocessing_sem_open_trampoline<>(SB)

TEXT multiprocessing_sem_close_trampoline<>(SB),NOSPLIT,$0-0
	JMP	multiprocessing_libc_sem_close(SB)
GLOBL	·multiprocessing_sem_close_trampoline_addr(SB), RODATA, $8
DATA	·multiprocessing_sem_close_trampoline_addr(SB)/8, $multiprocessing_sem_close_trampoline<>(SB)

TEXT multiprocessing_sem_post_trampoline<>(SB),NOSPLIT,$0-0
	JMP	multiprocessing_libc_sem_post(SB)
GLOBL	·multiprocessing_sem_post_trampoline_addr(SB), RODATA, $8
DATA	·multiprocessing_sem_post_trampoline_addr(SB)/8, $multiprocessing_sem_post_trampoline<>(SB)

TEXT multiprocessing_sem_trywait_trampoline<>(SB),NOSPLIT,$0-0
	JMP	multiprocessing_libc_sem_trywait(SB)
GLOBL	·multiprocessing_sem_trywait_trampoline_addr(SB), RODATA, $8
DATA	·multiprocessing_sem_trywait_trampoline_addr(SB)/8, $multiprocessing_sem_trywait_trampoline<>(SB)

TEXT multiprocessing_sem_unlink_trampoline<>(SB),NOSPLIT,$0-0
	JMP	multiprocessing_libc_sem_unlink(SB)
GLOBL	·multiprocessing_sem_unlink_trampoline_addr(SB), RODATA, $8
DATA	·multiprocessing_sem_unlink_trampoline_addr(SB)/8, $multiprocessing_sem_unlink_trampoline<>(SB)
