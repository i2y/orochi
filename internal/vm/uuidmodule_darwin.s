// orochi: the trampoline of libSystem's uuid_generate_time that
// uuidmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT uuid_generate_time_trampoline<>(SB),NOSPLIT,$0-0
	JMP	uuid_libc_uuid_generate_time(SB)
GLOBL	·uuid_generate_time_trampoline_addr(SB), RODATA, $8
DATA	·uuid_generate_time_trampoline_addr(SB)/8, $uuid_generate_time_trampoline<>(SB)
