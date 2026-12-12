// orochi: the trampolines of the POSIX shared-memory functions of
// libSystem.

#include "textflag.h"

TEXT posixshmem_shm_open_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixshmem_libc_shm_open(SB)
GLOBL	·posixshmem_shm_open_trampoline_addr(SB), RODATA, $8
DATA	·posixshmem_shm_open_trampoline_addr(SB)/8, $posixshmem_shm_open_trampoline<>(SB)

TEXT posixshmem_shm_unlink_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixshmem_libc_shm_unlink(SB)
GLOBL	·posixshmem_shm_unlink_trampoline_addr(SB), RODATA, $8
DATA	·posixshmem_shm_unlink_trampoline_addr(SB)/8, $posixshmem_shm_unlink_trampoline<>(SB)
