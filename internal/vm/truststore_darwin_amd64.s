//go:build !orochi_nossl

// orochi: the address of CoreFoundation's exported kCFTypeArrayCallBacks
// (truststore_darwin.go).

#include "textflag.h"

TEXT ·truststore_kCFTypeArrayCallBacks(SB),NOSPLIT,$0-8
	MOVQ	$truststore_cf_kCFTypeArrayCallBacks(SB), AX
	MOVQ	AX, ret+0(FP)
	RET
