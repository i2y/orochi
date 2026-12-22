// orochi: the trampolines of the functions of libSystem that
// dbmmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT dbm_open_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_open(SB)
GLOBL	·dbm_open_trampoline_addr(SB), RODATA, $8
DATA	·dbm_open_trampoline_addr(SB)/8, $dbm_open_trampoline<>(SB)

TEXT dbm_close_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_close(SB)
GLOBL	·dbm_close_trampoline_addr(SB), RODATA, $8
DATA	·dbm_close_trampoline_addr(SB)/8, $dbm_close_trampoline<>(SB)

TEXT dbm_fetch_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_fetch(SB)
GLOBL	·dbm_fetch_trampoline_addr(SB), RODATA, $8
DATA	·dbm_fetch_trampoline_addr(SB)/8, $dbm_fetch_trampoline<>(SB)

TEXT dbm_store_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_store(SB)
GLOBL	·dbm_store_trampoline_addr(SB), RODATA, $8
DATA	·dbm_store_trampoline_addr(SB)/8, $dbm_store_trampoline<>(SB)

TEXT dbm_delete_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_delete(SB)
GLOBL	·dbm_delete_trampoline_addr(SB), RODATA, $8
DATA	·dbm_delete_trampoline_addr(SB)/8, $dbm_delete_trampoline<>(SB)

TEXT dbm_firstkey_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_firstkey(SB)
GLOBL	·dbm_firstkey_trampoline_addr(SB), RODATA, $8
DATA	·dbm_firstkey_trampoline_addr(SB)/8, $dbm_firstkey_trampoline<>(SB)

TEXT dbm_nextkey_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_nextkey(SB)
GLOBL	·dbm_nextkey_trampoline_addr(SB), RODATA, $8
DATA	·dbm_nextkey_trampoline_addr(SB)/8, $dbm_nextkey_trampoline<>(SB)

TEXT dbm_error_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_error(SB)
GLOBL	·dbm_error_trampoline_addr(SB), RODATA, $8
DATA	·dbm_error_trampoline_addr(SB)/8, $dbm_error_trampoline<>(SB)

TEXT dbm_clearerr_trampoline<>(SB),NOSPLIT,$0-0
	JMP	dbm_libc_dbm_clearerr(SB)
GLOBL	·dbm_clearerr_trampoline_addr(SB), RODATA, $8
DATA	·dbm_clearerr_trampoline_addr(SB)/8, $dbm_clearerr_trampoline<>(SB)
