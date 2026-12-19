//go:build !unix

package gentest_test

// sendTick sends nothing: the tests of signals skip where there is no
// SIGWINCH.
func sendTick() {}
