// orochi: the trampolines of the C library functions that
// posixmodule_exec_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT posix_exec_pthread_sigmask_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_exec_libc_pthread_sigmask(SB)
GLOBL	·posix_exec_pthread_sigmask_trampoline_addr(SB), RODATA, $8
DATA	·posix_exec_pthread_sigmask_trampoline_addr(SB)/8, $posix_exec_pthread_sigmask_trampoline<>(SB)

TEXT posix_exec_pthread_self_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_exec_libc_pthread_self(SB)
GLOBL	·posix_exec_pthread_self_trampoline_addr(SB), RODATA, $8
DATA	·posix_exec_pthread_self_trampoline_addr(SB)/8, $posix_exec_pthread_self_trampoline<>(SB)

TEXT posix_exec_pthread_kill_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_exec_libc_pthread_kill(SB)
GLOBL	·posix_exec_pthread_kill_trampoline_addr(SB), RODATA, $8
DATA	·posix_exec_pthread_kill_trampoline_addr(SB)/8, $posix_exec_pthread_kill_trampoline<>(SB)

TEXT posix_exec_sigprocmask_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_exec_libc_sigprocmask(SB)
GLOBL	·posix_exec_sigprocmask_trampoline_addr(SB), RODATA, $8
DATA	·posix_exec_sigprocmask_trampoline_addr(SB)/8, $posix_exec_sigprocmask_trampoline<>(SB)
