//go:build !darwin

// Objects/exceptions.c of CPython 3.15.3 maps ENOTCAPABLE to PermissionError
// where the platform defines it; the other platforms of orochi do not.

package vm

const (
	haveENOTCAPABLE = false
	ENOTCAPABLE     = 0
)
