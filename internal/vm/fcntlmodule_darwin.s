// orochi: the trampolines of the C library functions that
// fcntlmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT fcntl_fcntl_trampoline<>(SB),NOSPLIT,$0-0
	JMP	fcntl_libc_fcntl(SB)
GLOBL	·fcntl_fcntl_trampoline_addr(SB), RODATA, $8
DATA	·fcntl_fcntl_trampoline_addr(SB)/8, $fcntl_fcntl_trampoline<>(SB)

TEXT fcntl_ioctl_trampoline<>(SB),NOSPLIT,$0-0
	JMP	fcntl_libc_ioctl(SB)
GLOBL	·fcntl_ioctl_trampoline_addr(SB), RODATA, $8
DATA	·fcntl_ioctl_trampoline_addr(SB)/8, $fcntl_ioctl_trampoline<>(SB)
