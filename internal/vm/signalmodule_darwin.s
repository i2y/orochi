// orochi: the trampolines of the C library functions that
// signalmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT signal_sigaction_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_sigaction(SB)
GLOBL	·signal_sigaction_trampoline_addr(SB), RODATA, $8
DATA	·signal_sigaction_trampoline_addr(SB)/8, $signal_sigaction_trampoline<>(SB)

TEXT signal_sigpending_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_sigpending(SB)
GLOBL	·signal_sigpending_trampoline_addr(SB), RODATA, $8
DATA	·signal_sigpending_trampoline_addr(SB)/8, $signal_sigpending_trampoline<>(SB)

TEXT signal_alarm_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_alarm(SB)
GLOBL	·signal_alarm_trampoline_addr(SB), RODATA, $8
DATA	·signal_alarm_trampoline_addr(SB)/8, $signal_alarm_trampoline<>(SB)

TEXT signal_setitimer_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_setitimer(SB)
GLOBL	·signal_setitimer_trampoline_addr(SB), RODATA, $8
DATA	·signal_setitimer_trampoline_addr(SB)/8, $signal_setitimer_trampoline<>(SB)

TEXT signal_getitimer_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_getitimer(SB)
GLOBL	·signal_getitimer_trampoline_addr(SB), RODATA, $8
DATA	·signal_getitimer_trampoline_addr(SB)/8, $signal_getitimer_trampoline<>(SB)

TEXT signal_strsignal_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_strsignal(SB)
GLOBL	·signal_strsignal_trampoline_addr(SB), RODATA, $8
DATA	·signal_strsignal_trampoline_addr(SB)/8, $signal_strsignal_trampoline<>(SB)

TEXT signal_strlen_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_strlen(SB)
GLOBL	·signal_strlen_trampoline_addr(SB), RODATA, $8
DATA	·signal_strlen_trampoline_addr(SB)/8, $signal_strlen_trampoline<>(SB)

TEXT signal_memcpy_trampoline<>(SB),NOSPLIT,$0-0
	JMP	signal_libc_memcpy(SB)
GLOBL	·signal_memcpy_trampoline_addr(SB), RODATA, $8
DATA	·signal_memcpy_trampoline_addr(SB)/8, $signal_memcpy_trampoline<>(SB)

// The handler of intr_signal (signalmodule_eintr.go), which does nothing:
// the signal ends the system call of its thread.
TEXT signal_intr_handler<>(SB),NOSPLIT|NOFRAME,$0-0
	RET
GLOBL	·signal_intr_handler_addr(SB), RODATA, $8
DATA	·signal_intr_handler_addr(SB)/8, $signal_intr_handler<>(SB)
