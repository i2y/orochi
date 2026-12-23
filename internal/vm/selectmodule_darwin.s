// orochi: the trampolines of the C library functions that
// selectmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT select_select_trampoline<>(SB),NOSPLIT,$0-0
	JMP	select_libc_select(SB)
GLOBL	·select_select_trampoline_addr(SB), RODATA, $8
DATA	·select_select_trampoline_addr(SB)/8, $select_select_trampoline<>(SB)

TEXT select_kevent64_trampoline<>(SB),NOSPLIT,$0-0
	JMP	select_libc_kevent64(SB)
GLOBL	·select_kevent64_trampoline_addr(SB), RODATA, $8
DATA	·select_kevent64_trampoline_addr(SB)/8, $select_kevent64_trampoline<>(SB)

TEXT select_kevent_trampoline<>(SB),NOSPLIT,$0-0
	JMP	select_libc_kevent(SB)
GLOBL	·select_kevent_trampoline_addr(SB), RODATA, $8
DATA	·select_kevent_trampoline_addr(SB)/8, $select_kevent_trampoline<>(SB)
