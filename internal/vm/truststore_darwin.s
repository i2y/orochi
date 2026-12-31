//go:build !orochi_nossl

// orochi: the trampolines of the CoreFoundation and Security functions that
// truststore_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT truststore_CFRelease_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFRelease(SB)
GLOBL	·truststore_CFRelease_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFRelease_trampoline_addr(SB)/8, $truststore_CFRelease_trampoline<>(SB)

TEXT truststore_CFStringGetCStringPtr_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFStringGetCStringPtr(SB)
GLOBL	·truststore_CFStringGetCStringPtr_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFStringGetCStringPtr_trampoline_addr(SB)/8, $truststore_CFStringGetCStringPtr_trampoline<>(SB)

TEXT truststore_CFStringGetLength_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFStringGetLength(SB)
GLOBL	·truststore_CFStringGetLength_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFStringGetLength_trampoline_addr(SB)/8, $truststore_CFStringGetLength_trampoline<>(SB)

TEXT truststore_CFStringGetCString_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFStringGetCString(SB)
GLOBL	·truststore_CFStringGetCString_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFStringGetCString_trampoline_addr(SB)/8, $truststore_CFStringGetCString_trampoline<>(SB)

TEXT truststore_CFStringCreateWithCString_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFStringCreateWithCString(SB)
GLOBL	·truststore_CFStringCreateWithCString_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFStringCreateWithCString_trampoline_addr(SB)/8, $truststore_CFStringCreateWithCString_trampoline<>(SB)

TEXT truststore_CFDataCreate_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFDataCreate(SB)
GLOBL	·truststore_CFDataCreate_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFDataCreate_trampoline_addr(SB)/8, $truststore_CFDataCreate_trampoline<>(SB)

TEXT truststore_CFArrayCreateMutable_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFArrayCreateMutable(SB)
GLOBL	·truststore_CFArrayCreateMutable_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFArrayCreateMutable_trampoline_addr(SB)/8, $truststore_CFArrayCreateMutable_trampoline<>(SB)

TEXT truststore_CFArrayAppendValue_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFArrayAppendValue(SB)
GLOBL	·truststore_CFArrayAppendValue_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFArrayAppendValue_trampoline_addr(SB)/8, $truststore_CFArrayAppendValue_trampoline<>(SB)

TEXT truststore_CFErrorGetCode_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFErrorGetCode(SB)
GLOBL	·truststore_CFErrorGetCode_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFErrorGetCode_trampoline_addr(SB)/8, $truststore_CFErrorGetCode_trampoline<>(SB)

TEXT truststore_CFErrorCopyDescription_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_cf_CFErrorCopyDescription(SB)
GLOBL	·truststore_CFErrorCopyDescription_trampoline_addr(SB), RODATA, $8
DATA	·truststore_CFErrorCopyDescription_trampoline_addr(SB)/8, $truststore_CFErrorCopyDescription_trampoline<>(SB)

TEXT truststore_SecCertificateCreateWithData_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecCertificateCreateWithData(SB)
GLOBL	·truststore_SecCertificateCreateWithData_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecCertificateCreateWithData_trampoline_addr(SB)/8, $truststore_SecCertificateCreateWithData_trampoline<>(SB)

TEXT truststore_SecCopyErrorMessageString_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecCopyErrorMessageString(SB)
GLOBL	·truststore_SecCopyErrorMessageString_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecCopyErrorMessageString_trampoline_addr(SB)/8, $truststore_SecCopyErrorMessageString_trampoline<>(SB)

TEXT truststore_SecPolicyCreateSSL_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecPolicyCreateSSL(SB)
GLOBL	·truststore_SecPolicyCreateSSL_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecPolicyCreateSSL_trampoline_addr(SB)/8, $truststore_SecPolicyCreateSSL_trampoline<>(SB)

TEXT truststore_SecPolicyCreateRevocation_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecPolicyCreateRevocation(SB)
GLOBL	·truststore_SecPolicyCreateRevocation_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecPolicyCreateRevocation_trampoline_addr(SB)/8, $truststore_SecPolicyCreateRevocation_trampoline<>(SB)

TEXT truststore_SecTrustCreateWithCertificates_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecTrustCreateWithCertificates(SB)
GLOBL	·truststore_SecTrustCreateWithCertificates_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecTrustCreateWithCertificates_trampoline_addr(SB)/8, $truststore_SecTrustCreateWithCertificates_trampoline<>(SB)

TEXT truststore_SecTrustSetAnchorCertificates_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecTrustSetAnchorCertificates(SB)
GLOBL	·truststore_SecTrustSetAnchorCertificates_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecTrustSetAnchorCertificates_trampoline_addr(SB)/8, $truststore_SecTrustSetAnchorCertificates_trampoline<>(SB)

TEXT truststore_SecTrustSetAnchorCertificatesOnly_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecTrustSetAnchorCertificatesOnly(SB)
GLOBL	·truststore_SecTrustSetAnchorCertificatesOnly_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecTrustSetAnchorCertificatesOnly_trampoline_addr(SB)/8, $truststore_SecTrustSetAnchorCertificatesOnly_trampoline<>(SB)

TEXT truststore_SecTrustSetNetworkFetchAllowed_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecTrustSetNetworkFetchAllowed(SB)
GLOBL	·truststore_SecTrustSetNetworkFetchAllowed_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecTrustSetNetworkFetchAllowed_trampoline_addr(SB)/8, $truststore_SecTrustSetNetworkFetchAllowed_trampoline<>(SB)

TEXT truststore_SecTrustEvaluateWithError_trampoline<>(SB),NOSPLIT,$0-0
	JMP	truststore_sec_SecTrustEvaluateWithError(SB)
GLOBL	·truststore_SecTrustEvaluateWithError_trampoline_addr(SB), RODATA, $8
DATA	·truststore_SecTrustEvaluateWithError_trampoline_addr(SB)/8, $truststore_SecTrustEvaluateWithError_trampoline<>(SB)
