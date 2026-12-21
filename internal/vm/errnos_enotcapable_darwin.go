// ENOTCAPABLE of darwin's <errno.h>, which Objects/exceptions.c of CPython
// 3.14.6 maps to PermissionError where the platform defines it.

package vm

const (
	haveENOTCAPABLE = true
	ENOTCAPABLE     = 107
)
