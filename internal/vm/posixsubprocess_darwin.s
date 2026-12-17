// orochi: the trampolines of the C library functions that
// posixsubprocess_darwin.go calls after fork, as golang.org/x/sys/unix
// makes them.

#include "textflag.h"

TEXT posixsubprocess_fork_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_fork(SB)
GLOBL	·posixsubprocess_fork_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_fork_trampoline_addr(SB)/8, $posixsubprocess_fork_trampoline<>(SB)

TEXT posixsubprocess_execve_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_execve(SB)
GLOBL	·posixsubprocess_execve_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_execve_trampoline_addr(SB)/8, $posixsubprocess_execve_trampoline<>(SB)

TEXT posixsubprocess_exit_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_exit(SB)
GLOBL	·posixsubprocess_exit_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_exit_trampoline_addr(SB)/8, $posixsubprocess_exit_trampoline<>(SB)

TEXT posixsubprocess_write_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_write(SB)
GLOBL	·posixsubprocess_write_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_write_trampoline_addr(SB)/8, $posixsubprocess_write_trampoline<>(SB)

TEXT posixsubprocess_close_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_close(SB)
GLOBL	·posixsubprocess_close_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_close_trampoline_addr(SB)/8, $posixsubprocess_close_trampoline<>(SB)

TEXT posixsubprocess_dup_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_dup(SB)
GLOBL	·posixsubprocess_dup_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_dup_trampoline_addr(SB)/8, $posixsubprocess_dup_trampoline<>(SB)

TEXT posixsubprocess_dup2_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_dup2(SB)
GLOBL	·posixsubprocess_dup2_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_dup2_trampoline_addr(SB)/8, $posixsubprocess_dup2_trampoline<>(SB)

TEXT posixsubprocess_fcntl_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_fcntl(SB)
GLOBL	·posixsubprocess_fcntl_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_fcntl_trampoline_addr(SB)/8, $posixsubprocess_fcntl_trampoline<>(SB)

TEXT posixsubprocess_chdir_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_chdir(SB)
GLOBL	·posixsubprocess_chdir_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_chdir_trampoline_addr(SB)/8, $posixsubprocess_chdir_trampoline<>(SB)

TEXT posixsubprocess_umask_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_umask(SB)
GLOBL	·posixsubprocess_umask_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_umask_trampoline_addr(SB)/8, $posixsubprocess_umask_trampoline<>(SB)

TEXT posixsubprocess_setsid_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_setsid(SB)
GLOBL	·posixsubprocess_setsid_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_setsid_trampoline_addr(SB)/8, $posixsubprocess_setsid_trampoline<>(SB)

TEXT posixsubprocess_setpgid_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_setpgid(SB)
GLOBL	·posixsubprocess_setpgid_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_setpgid_trampoline_addr(SB)/8, $posixsubprocess_setpgid_trampoline<>(SB)

TEXT posixsubprocess_setgroups_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_setgroups(SB)
GLOBL	·posixsubprocess_setgroups_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_setgroups_trampoline_addr(SB)/8, $posixsubprocess_setgroups_trampoline<>(SB)

TEXT posixsubprocess_setregid_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_setregid(SB)
GLOBL	·posixsubprocess_setregid_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_setregid_trampoline_addr(SB)/8, $posixsubprocess_setregid_trampoline<>(SB)

TEXT posixsubprocess_setreuid_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_setreuid(SB)
GLOBL	·posixsubprocess_setreuid_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_setreuid_trampoline_addr(SB)/8, $posixsubprocess_setreuid_trampoline<>(SB)

TEXT posixsubprocess_open_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_open(SB)
GLOBL	·posixsubprocess_open_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_open_trampoline_addr(SB)/8, $posixsubprocess_open_trampoline<>(SB)

TEXT posixsubprocess_getdirentries64_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc___getdirentries64(SB)
GLOBL	·posixsubprocess_getdirentries64_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_getdirentries64_trampoline_addr(SB)/8, $posixsubprocess_getdirentries64_trampoline<>(SB)

TEXT posixsubprocess_sigaction_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_sigaction(SB)
GLOBL	·posixsubprocess_sigaction_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_sigaction_trampoline_addr(SB)/8, $posixsubprocess_sigaction_trampoline<>(SB)

TEXT posixsubprocess_setrlimit_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posixsubprocess_libc_setrlimit(SB)
GLOBL	·posixsubprocess_setrlimit_trampoline_addr(SB), RODATA, $8
DATA	·posixsubprocess_setrlimit_trampoline_addr(SB)/8, $posixsubprocess_setrlimit_trampoline<>(SB)
