//go:build !darwin

package vm

import "syscall"

// libc_getwd returns the current working directory, as the system gives it
// (os.Getwd prefers $PWD). posixmodule_darwin.go has the one of darwin.
func libc_getwd() (string, error) { return syscall.Getwd() }
