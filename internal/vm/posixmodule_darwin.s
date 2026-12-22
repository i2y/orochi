// orochi: the trampolines of the C library functions that
// posixmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT posix_getcwd_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_getcwd(SB)
GLOBL	·posix_getcwd_trampoline_addr(SB), RODATA, $8
DATA	·posix_getcwd_trampoline_addr(SB)/8, $posix_getcwd_trampoline<>(SB)

TEXT posix_lchmod_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_lchmod(SB)
GLOBL	·posix_lchmod_trampoline_addr(SB), RODATA, $8
DATA	·posix_lchmod_trampoline_addr(SB)/8, $posix_lchmod_trampoline<>(SB)

TEXT posix_mkfifoat_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_mkfifoat(SB)
GLOBL	·posix_mkfifoat_trampoline_addr(SB), RODATA, $8
DATA	·posix_mkfifoat_trampoline_addr(SB)/8, $posix_mkfifoat_trampoline<>(SB)

TEXT posix_mknodat_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_mknodat(SB)
GLOBL	·posix_mknodat_trampoline_addr(SB), RODATA, $8
DATA	·posix_mknodat_trampoline_addr(SB)/8, $posix_mknodat_trampoline<>(SB)

TEXT posix_futimens_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_futimens(SB)
GLOBL	·posix_futimens_trampoline_addr(SB), RODATA, $8
DATA	·posix_futimens_trampoline_addr(SB)/8, $posix_futimens_trampoline<>(SB)

TEXT posix_getdirentries64_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc___getdirentries64(SB)
GLOBL	·posix_getdirentries64_trampoline_addr(SB), RODATA, $8
DATA	·posix_getdirentries64_trampoline_addr(SB)/8, $posix_getdirentries64_trampoline<>(SB)

TEXT posix_uname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_uname(SB)
GLOBL	·posix_uname_trampoline_addr(SB), RODATA, $8
DATA	·posix_uname_trampoline_addr(SB)/8, $posix_uname_trampoline<>(SB)

TEXT posix_getgroups_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_getgroups(SB)
GLOBL	·posix_getgroups_trampoline_addr(SB), RODATA, $8
DATA	·posix_getgroups_trampoline_addr(SB)/8, $posix_getgroups_trampoline<>(SB)

TEXT posix_getlogin_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_getlogin_r(SB)
GLOBL	·posix_getlogin_r_trampoline_addr(SB), RODATA, $8
DATA	·posix_getlogin_r_trampoline_addr(SB)/8, $posix_getlogin_r_trampoline<>(SB)

TEXT posix_getloadavg_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_getloadavg(SB)
GLOBL	·posix_getloadavg_trampoline_addr(SB), RODATA, $8
DATA	·posix_getloadavg_trampoline_addr(SB)/8, $posix_getloadavg_trampoline<>(SB)

TEXT posix_getentropy_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_getentropy(SB)
GLOBL	·posix_getentropy_trampoline_addr(SB), RODATA, $8
DATA	·posix_getentropy_trampoline_addr(SB)/8, $posix_getentropy_trampoline<>(SB)

TEXT posix_openpty_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_openpty(SB)
GLOBL	·posix_openpty_trampoline_addr(SB), RODATA, $8
DATA	·posix_openpty_trampoline_addr(SB)/8, $posix_openpty_trampoline<>(SB)

TEXT posix_errorptr_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc___error(SB)
GLOBL	·posix_errorptr_trampoline_addr(SB), RODATA, $8
DATA	·posix_errorptr_trampoline_addr(SB)/8, $posix_errorptr_trampoline<>(SB)

TEXT posix_waitid_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_waitid(SB)
GLOBL	·posix_waitid_trampoline_addr(SB), RODATA, $8
DATA	·posix_waitid_trampoline_addr(SB)/8, $posix_waitid_trampoline<>(SB)

TEXT posix_fcopyfile_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_fcopyfile(SB)
GLOBL	·posix_fcopyfile_trampoline_addr(SB), RODATA, $8
DATA	·posix_fcopyfile_trampoline_addr(SB)/8, $posix_fcopyfile_trampoline<>(SB)

TEXT posix_lockf_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_lockf(SB)
GLOBL	·posix_lockf_trampoline_addr(SB), RODATA, $8
DATA	·posix_lockf_trampoline_addr(SB)/8, $posix_lockf_trampoline<>(SB)

TEXT posix_lchflags_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_lchflags(SB)
GLOBL	·posix_lchflags_trampoline_addr(SB), RODATA, $8
DATA	·posix_lchflags_trampoline_addr(SB)/8, $posix_lchflags_trampoline<>(SB)

TEXT posix_setattrlistat_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_setattrlistat(SB)
GLOBL	·posix_setattrlistat_trampoline_addr(SB), RODATA, $8
DATA	·posix_setattrlistat_trampoline_addr(SB)/8, $posix_setattrlistat_trampoline<>(SB)

TEXT posix_sendfile_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_libc_sendfile(SB)
GLOBL	·posix_sendfile_trampoline_addr(SB), RODATA, $8
DATA	·posix_sendfile_trampoline_addr(SB)/8, $posix_sendfile_trampoline<>(SB)
