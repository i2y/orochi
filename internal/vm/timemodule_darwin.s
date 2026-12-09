// orochi: the trampolines of the C library functions that
// timemodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT time_nanosleep_trampoline<>(SB),NOSPLIT,$0-0
	JMP	time_libc_nanosleep(SB)
GLOBL	·time_nanosleep_trampoline_addr(SB), RODATA, $8
DATA	·time_nanosleep_trampoline_addr(SB)/8, $time_nanosleep_trampoline<>(SB)

TEXT time_clock_settime_trampoline<>(SB),NOSPLIT,$0-0
	JMP	time_libc_clock_settime(SB)
GLOBL	·time_clock_settime_trampoline_addr(SB), RODATA, $8
DATA	·time_clock_settime_trampoline_addr(SB)/8, $time_clock_settime_trampoline<>(SB)

TEXT time_times_trampoline<>(SB),NOSPLIT,$0-0
	JMP	time_libc_times(SB)
GLOBL	·time_times_trampoline_addr(SB), RODATA, $8
DATA	·time_times_trampoline_addr(SB)/8, $time_times_trampoline<>(SB)

TEXT time_clock_trampoline<>(SB),NOSPLIT,$0-0
	JMP	time_libc_clock(SB)
GLOBL	·time_clock_trampoline_addr(SB), RODATA, $8
DATA	·time_clock_trampoline_addr(SB)/8, $time_clock_trampoline<>(SB)
