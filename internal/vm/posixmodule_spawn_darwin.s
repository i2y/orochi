// orochi: the trampolines of the C library functions that
// posixmodule_spawn_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT posix_sp_posix_spawn_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_sp_libc_posix_spawn(SB)
GLOBL	·posix_sp_posix_spawn_trampoline_addr(SB), RODATA, $8
DATA	·posix_sp_posix_spawn_trampoline_addr(SB)/8, $posix_sp_posix_spawn_trampoline<>(SB)

TEXT posix_sp_posix_spawnattr_init_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_sp_libc_posix_spawnattr_init(SB)
GLOBL	·posix_sp_posix_spawnattr_init_trampoline_addr(SB), RODATA, $8
DATA	·posix_sp_posix_spawnattr_init_trampoline_addr(SB)/8, $posix_sp_posix_spawnattr_init_trampoline<>(SB)

TEXT posix_sp_posix_spawnattr_destroy_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_sp_libc_posix_spawnattr_destroy(SB)
GLOBL	·posix_sp_posix_spawnattr_destroy_trampoline_addr(SB), RODATA, $8
DATA	·posix_sp_posix_spawnattr_destroy_trampoline_addr(SB)/8, $posix_sp_posix_spawnattr_destroy_trampoline<>(SB)

TEXT posix_sp_posix_spawnattr_setflags_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_sp_libc_posix_spawnattr_setflags(SB)
GLOBL	·posix_sp_posix_spawnattr_setflags_trampoline_addr(SB), RODATA, $8
DATA	·posix_sp_posix_spawnattr_setflags_trampoline_addr(SB)/8, $posix_sp_posix_spawnattr_setflags_trampoline<>(SB)

TEXT posix_sp_posix_spawnattr_setsigmask_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_sp_libc_posix_spawnattr_setsigmask(SB)
GLOBL	·posix_sp_posix_spawnattr_setsigmask_trampoline_addr(SB), RODATA, $8
DATA	·posix_sp_posix_spawnattr_setsigmask_trampoline_addr(SB)/8, $posix_sp_posix_spawnattr_setsigmask_trampoline<>(SB)

TEXT posix_sp_posix_spawnattr_setsigdefault_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_sp_libc_posix_spawnattr_setsigdefault(SB)
GLOBL	·posix_sp_posix_spawnattr_setsigdefault_trampoline_addr(SB), RODATA, $8
DATA	·posix_sp_posix_spawnattr_setsigdefault_trampoline_addr(SB)/8, $posix_sp_posix_spawnattr_setsigdefault_trampoline<>(SB)
