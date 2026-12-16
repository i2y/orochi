//go:build !windows && !orochi_nossl

package vm

// sslPlatformMethods are the methods of the module that only exist on
// Windows (enum_certificates and enum_crls: sslwindows.go); the other
// platforms have none, as CPython's `#ifdef _MSC_VER` leaves them out.
func sslPlatformMethods() []PyMethodDef { return nil }
