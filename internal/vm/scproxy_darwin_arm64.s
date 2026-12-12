//go:build darwin

// orochi: the trampolines of the CoreFoundation and
// SystemConfiguration functions that scproxy_darwin.go calls, as
// golang.org/x/sys/unix makes them, and the readers of the exported
// CFStringRef variables that are the kSCPropNetProxies* constants.

#include "textflag.h"

TEXT scproxy_CFRelease_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFRelease(SB)
GLOBL	·scproxy_CFRelease_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFRelease_trampoline_addr(SB)/8, $scproxy_CFRelease_trampoline<>(SB)

TEXT scproxy_CFNumberGetValue_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFNumberGetValue(SB)
GLOBL	·scproxy_CFNumberGetValue_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFNumberGetValue_trampoline_addr(SB)/8, $scproxy_CFNumberGetValue_trampoline<>(SB)

TEXT scproxy_CFStringGetCStringPtr_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFStringGetCStringPtr(SB)
GLOBL	·scproxy_CFStringGetCStringPtr_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFStringGetCStringPtr_trampoline_addr(SB)/8, $scproxy_CFStringGetCStringPtr_trampoline<>(SB)

TEXT scproxy_CFStringGetLength_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFStringGetLength(SB)
GLOBL	·scproxy_CFStringGetLength_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFStringGetLength_trampoline_addr(SB)/8, $scproxy_CFStringGetLength_trampoline<>(SB)

TEXT scproxy_CFStringGetCString_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFStringGetCString(SB)
GLOBL	·scproxy_CFStringGetCString_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFStringGetCString_trampoline_addr(SB)/8, $scproxy_CFStringGetCString_trampoline<>(SB)

TEXT scproxy_CFArrayGetCount_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFArrayGetCount(SB)
GLOBL	·scproxy_CFArrayGetCount_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFArrayGetCount_trampoline_addr(SB)/8, $scproxy_CFArrayGetCount_trampoline<>(SB)

TEXT scproxy_CFArrayGetValueAtIndex_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFArrayGetValueAtIndex(SB)
GLOBL	·scproxy_CFArrayGetValueAtIndex_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFArrayGetValueAtIndex_trampoline_addr(SB)/8, $scproxy_CFArrayGetValueAtIndex_trampoline<>(SB)

TEXT scproxy_CFDictionaryGetValue_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_cf_CFDictionaryGetValue(SB)
GLOBL	·scproxy_CFDictionaryGetValue_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_CFDictionaryGetValue_trampoline_addr(SB)/8, $scproxy_CFDictionaryGetValue_trampoline<>(SB)

TEXT scproxy_SCDynamicStoreCopyProxies_trampoline<>(SB),NOSPLIT,$0-0
	JMP	scproxy_sc_SCDynamicStoreCopyProxies(SB)
GLOBL	·scproxy_SCDynamicStoreCopyProxies_trampoline_addr(SB), RODATA, $8
DATA	·scproxy_SCDynamicStoreCopyProxies_trampoline_addr(SB)/8, $scproxy_SCDynamicStoreCopyProxies_trampoline<>(SB)

TEXT ·scproxy_kSCPropNetProxiesExcludeSimpleHostnames(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesExcludeSimpleHostnames(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesExceptionsList(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesExceptionsList(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesHTTPEnable(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesHTTPEnable(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesHTTPProxy(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesHTTPProxy(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesHTTPPort(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesHTTPPort(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesHTTPSEnable(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesHTTPSEnable(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesHTTPSProxy(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesHTTPSProxy(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesHTTPSPort(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesHTTPSPort(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesFTPEnable(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesFTPEnable(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesFTPProxy(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesFTPProxy(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesFTPPort(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesFTPPort(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesGopherEnable(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesGopherEnable(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesGopherProxy(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesGopherProxy(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesGopherPort(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesGopherPort(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesSOCKSEnable(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesSOCKSEnable(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesSOCKSProxy(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesSOCKSProxy(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·scproxy_kSCPropNetProxiesSOCKSPort(SB),NOSPLIT,$0-8
	MOVD	$scproxy_sc_kSCPropNetProxiesSOCKSPort(SB), R0
	MOVD	(R0), R0
	MOVD	R0, ret+0(FP)
	RET
