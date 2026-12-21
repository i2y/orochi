// orochi: the trampolines of the functions of libSystem that
// syslogmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT syslog_openlog_trampoline<>(SB),NOSPLIT,$0-0
	JMP	syslog_libc_openlog(SB)
GLOBL	·syslog_openlog_trampoline_addr(SB), RODATA, $8
DATA	·syslog_openlog_trampoline_addr(SB)/8, $syslog_openlog_trampoline<>(SB)

TEXT syslog_closelog_trampoline<>(SB),NOSPLIT,$0-0
	JMP	syslog_libc_closelog(SB)
GLOBL	·syslog_closelog_trampoline_addr(SB), RODATA, $8
DATA	·syslog_closelog_trampoline_addr(SB)/8, $syslog_closelog_trampoline<>(SB)

TEXT syslog_setlogmask_trampoline<>(SB),NOSPLIT,$0-0
	JMP	syslog_libc_setlogmask(SB)
GLOBL	·syslog_setlogmask_trampoline_addr(SB), RODATA, $8
DATA	·syslog_setlogmask_trampoline_addr(SB)/8, $syslog_setlogmask_trampoline<>(SB)

TEXT syslog_vsyslog_trampoline<>(SB),NOSPLIT,$0-0
	JMP	syslog_libc_vsyslog(SB)
GLOBL	·syslog_vsyslog_trampoline_addr(SB), RODATA, $8
DATA	·syslog_vsyslog_trampoline_addr(SB)/8, $syslog_vsyslog_trampoline<>(SB)
