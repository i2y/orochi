//go:build !orochi_nossl

// orochi: the address of CoreFoundation's exported kCFTypeArrayCallBacks
// (truststore_darwin.go).

#include "textflag.h"

TEXT ·truststore_kCFTypeArrayCallBacks(SB),NOSPLIT,$0-8
	MOVD	$truststore_cf_kCFTypeArrayCallBacks(SB), R0
	MOVD	R0, ret+0(FP)
	RET
