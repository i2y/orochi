// orochi: the trampolines of the password and group database functions
// of libSystem that pwdmodule_darwin.go and grpmodule_darwin.go call, as
// golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT pwd_getpwuid_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pwd_libc_getpwuid_r(SB)
GLOBL	·pwd_getpwuid_r_trampoline_addr(SB), RODATA, $8
DATA	·pwd_getpwuid_r_trampoline_addr(SB)/8, $pwd_getpwuid_r_trampoline<>(SB)

TEXT pwd_getpwnam_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pwd_libc_getpwnam_r(SB)
GLOBL	·pwd_getpwnam_r_trampoline_addr(SB), RODATA, $8
DATA	·pwd_getpwnam_r_trampoline_addr(SB)/8, $pwd_getpwnam_r_trampoline<>(SB)

TEXT pwd_getpwent_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pwd_libc_getpwent(SB)
GLOBL	·pwd_getpwent_trampoline_addr(SB), RODATA, $8
DATA	·pwd_getpwent_trampoline_addr(SB)/8, $pwd_getpwent_trampoline<>(SB)

TEXT pwd_setpwent_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pwd_libc_setpwent(SB)
GLOBL	·pwd_setpwent_trampoline_addr(SB), RODATA, $8
DATA	·pwd_setpwent_trampoline_addr(SB)/8, $pwd_setpwent_trampoline<>(SB)

TEXT pwd_endpwent_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pwd_libc_endpwent(SB)
GLOBL	·pwd_endpwent_trampoline_addr(SB), RODATA, $8
DATA	·pwd_endpwent_trampoline_addr(SB)/8, $pwd_endpwent_trampoline<>(SB)

TEXT grp_getgrgid_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	grp_libc_getgrgid_r(SB)
GLOBL	·grp_getgrgid_r_trampoline_addr(SB), RODATA, $8
DATA	·grp_getgrgid_r_trampoline_addr(SB)/8, $grp_getgrgid_r_trampoline<>(SB)

TEXT grp_getgrnam_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	grp_libc_getgrnam_r(SB)
GLOBL	·grp_getgrnam_r_trampoline_addr(SB), RODATA, $8
DATA	·grp_getgrnam_r_trampoline_addr(SB)/8, $grp_getgrnam_r_trampoline<>(SB)

TEXT grp_getgrent_trampoline<>(SB),NOSPLIT,$0-0
	JMP	grp_libc_getgrent(SB)
GLOBL	·grp_getgrent_trampoline_addr(SB), RODATA, $8
DATA	·grp_getgrent_trampoline_addr(SB)/8, $grp_getgrent_trampoline<>(SB)

TEXT grp_setgrent_trampoline<>(SB),NOSPLIT,$0-0
	JMP	grp_libc_setgrent(SB)
GLOBL	·grp_setgrent_trampoline_addr(SB), RODATA, $8
DATA	·grp_setgrent_trampoline_addr(SB)/8, $grp_setgrent_trampoline<>(SB)

TEXT grp_endgrent_trampoline<>(SB),NOSPLIT,$0-0
	JMP	grp_libc_endgrent(SB)
GLOBL	·grp_endgrent_trampoline_addr(SB), RODATA, $8
DATA	·grp_endgrent_trampoline_addr(SB)/8, $grp_endgrent_trampoline<>(SB)

TEXT pwd_memcpy_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pwd_libc_memcpy(SB)
GLOBL	·pwd_memcpy_trampoline_addr(SB), RODATA, $8
DATA	·pwd_memcpy_trampoline_addr(SB)/8, $pwd_memcpy_trampoline<>(SB)

TEXT pwd_strlen_trampoline<>(SB),NOSPLIT,$0-0
	JMP	pwd_libc_strlen(SB)
GLOBL	·pwd_strlen_trampoline_addr(SB), RODATA, $8
DATA	·pwd_strlen_trampoline_addr(SB)/8, $pwd_strlen_trampoline<>(SB)
