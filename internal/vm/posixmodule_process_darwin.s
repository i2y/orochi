// orochi: the trampolines of the C library functions that
// posixmodule_process_darwin.go calls, as golang.org/x/sys/unix makes
// them.

#include "textflag.h"

TEXT posix_proc_killpg_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_killpg(SB)
GLOBL	·posix_proc_killpg_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_killpg_trampoline_addr(SB)/8, $posix_proc_killpg_trampoline<>(SB)

TEXT posix_proc_nice_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_nice(SB)
GLOBL	·posix_proc_nice_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_nice_trampoline_addr(SB)/8, $posix_proc_nice_trampoline<>(SB)

TEXT posix_proc_getpriority_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_getpriority(SB)
GLOBL	·posix_proc_getpriority_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_getpriority_trampoline_addr(SB)/8, $posix_proc_getpriority_trampoline<>(SB)

TEXT posix_proc_sched_get_priority_max_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_sched_get_priority_max(SB)
GLOBL	·posix_proc_sched_get_priority_max_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_sched_get_priority_max_trampoline_addr(SB)/8, $posix_proc_sched_get_priority_max_trampoline<>(SB)

TEXT posix_proc_sched_get_priority_min_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_sched_get_priority_min(SB)
GLOBL	·posix_proc_sched_get_priority_min_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_sched_get_priority_min_trampoline_addr(SB)/8, $posix_proc_sched_get_priority_min_trampoline<>(SB)

TEXT posix_proc_getgrouplist_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_getgrouplist(SB)
GLOBL	·posix_proc_getgrouplist_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_getgrouplist_trampoline_addr(SB)/8, $posix_proc_getgrouplist_trampoline<>(SB)

TEXT posix_proc_initgroups_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_initgroups(SB)
GLOBL	·posix_proc_initgroups_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_initgroups_trampoline_addr(SB)/8, $posix_proc_initgroups_trampoline<>(SB)

TEXT posix_proc_ttyname_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_ttyname_r(SB)
GLOBL	·posix_proc_ttyname_r_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_ttyname_r_trampoline_addr(SB)/8, $posix_proc_ttyname_r_trampoline<>(SB)

TEXT posix_proc_posix_openpt_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_posix_openpt(SB)
GLOBL	·posix_proc_posix_openpt_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_posix_openpt_trampoline_addr(SB)/8, $posix_proc_posix_openpt_trampoline<>(SB)

TEXT posix_proc_grantpt_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_grantpt(SB)
GLOBL	·posix_proc_grantpt_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_grantpt_trampoline_addr(SB)/8, $posix_proc_grantpt_trampoline<>(SB)

TEXT posix_proc_unlockpt_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_unlockpt(SB)
GLOBL	·posix_proc_unlockpt_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_unlockpt_trampoline_addr(SB)/8, $posix_proc_unlockpt_trampoline<>(SB)

TEXT posix_proc_ptsname_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_ptsname_r(SB)
GLOBL	·posix_proc_ptsname_r_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_ptsname_r_trampoline_addr(SB)/8, $posix_proc_ptsname_r_trampoline<>(SB)

TEXT posix_proc_login_tty_trampoline<>(SB),NOSPLIT,$0-0
	JMP	posix_proc_libc_login_tty(SB)
GLOBL	·posix_proc_login_tty_trampoline_addr(SB), RODATA, $8
DATA	·posix_proc_login_tty_trampoline_addr(SB)/8, $posix_proc_login_tty_trampoline<>(SB)
