// orochi: the trampolines of the C library functions that pytime_darwin.go
// calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT pytime_mach_absolute_time_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pytime_libc_mach_absolute_time(SB)
GLOBL	·pytime_mach_absolute_time_trampoline_addr(SB), RODATA, $8
DATA	·pytime_mach_absolute_time_trampoline_addr(SB)/8, $pytime_mach_absolute_time_trampoline<>(SB)

TEXT pytime_mach_timebase_info_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pytime_libc_mach_timebase_info(SB)
GLOBL	·pytime_mach_timebase_info_trampoline_addr(SB), RODATA, $8
DATA	·pytime_mach_timebase_info_trampoline_addr(SB)/8, $pytime_mach_timebase_info_trampoline<>(SB)

TEXT pytime_clock_getres_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pytime_libc_clock_getres(SB)
GLOBL	·pytime_clock_getres_trampoline_addr(SB), RODATA, $8
DATA	·pytime_clock_getres_trampoline_addr(SB)/8, $pytime_clock_getres_trampoline<>(SB)
