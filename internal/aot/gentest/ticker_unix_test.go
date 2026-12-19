//go:build unix

package gentest_test

import "syscall"

// tickSignal is the signal of _aotprobe.ticker, SIGWINCH, and sendTick
// sends it to the process.
const tickSignal = syscall.SIGWINCH

func sendTick() { syscall.Kill(syscall.Getpid(), tickSignal) }
