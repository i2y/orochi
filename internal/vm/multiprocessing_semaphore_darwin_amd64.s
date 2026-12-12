// orochi: the trampolines of libSystem's POSIX named-semaphore functions.

#include "textflag.h"

TEXT multiprocessing_sem_open_trampoline<>(SB),NOSPLIT,$0-0
	JMP	multiprocessing_libc_sem_open(SB)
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
