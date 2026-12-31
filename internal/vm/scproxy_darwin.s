// orochi: the trampolines of the functions of libSystem that scproxy_darwin.go
// loads the frameworks with, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT scproxy_dlopen_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_libc_dlopen(SB)
GLOBL	·scproxy_dlopen_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_dlopen_trampoline_addr(SB)/8, $scproxy_dlopen_trampoline<>(SB)

TEXT scproxy_dlsym_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_libc_dlsym(SB)
GLOBL	·scproxy_dlsym_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_dlsym_trampoline_addr(SB)/8, $scproxy_dlsym_trampoline<>(SB)
