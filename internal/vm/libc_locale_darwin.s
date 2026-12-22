// orochi: the trampolines of the functions of libSystem that
// libc_locale_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT libc_newlocale_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_newlocale(SB)
GLOBL	·libc_newlocale_trampoline_addr(SB), RODATA, $8
DATA	·libc_newlocale_trampoline_addr(SB)/8, $libc_newlocale_trampoline<>(SB)

TEXT libc_wcscoll_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_wcscoll_l(SB)
GLOBL	·libc_wcscoll_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_wcscoll_l_trampoline_addr(SB)/8, $libc_wcscoll_l_trampoline<>(SB)

TEXT libc_wcsxfrm_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_wcsxfrm_l(SB)
GLOBL	·libc_wcsxfrm_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_wcsxfrm_l_trampoline_addr(SB)/8, $libc_wcsxfrm_l_trampoline<>(SB)

TEXT libc_mbrtowc_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_mbrtowc_l(SB)
GLOBL	·libc_mbrtowc_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_mbrtowc_l_trampoline_addr(SB)/8, $libc_mbrtowc_l_trampoline<>(SB)

TEXT libc_wcrtomb_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_wcrtomb_l(SB)
GLOBL	·libc_wcrtomb_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_wcrtomb_l_trampoline_addr(SB)/8, $libc_wcrtomb_l_trampoline<>(SB)

TEXT libc_btowc_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_btowc_l(SB)
GLOBL	·libc_btowc_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_btowc_l_trampoline_addr(SB)/8, $libc_btowc_l_trampoline<>(SB)

TEXT libc_iswalnum_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_iswalnum_l(SB)
GLOBL	·libc_iswalnum_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_iswalnum_l_trampoline_addr(SB)/8, $libc_iswalnum_l_trampoline<>(SB)

TEXT libc_towlower_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_towlower_l(SB)
GLOBL	·libc_towlower_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_towlower_l_trampoline_addr(SB)/8, $libc_towlower_l_trampoline<>(SB)

TEXT libc_towupper_l_trampoline<>(SB),NOSPLIT,$0-0
	JMP	locale_libc_towupper_l(SB)
GLOBL	·libc_towupper_l_trampoline_addr(SB), RODATA, $8
DATA	·libc_towupper_l_trampoline_addr(SB)/8, $libc_towupper_l_trampoline<>(SB)
