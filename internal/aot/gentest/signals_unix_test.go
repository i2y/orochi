//go:build unix

package gentest_test

import (
	"os"
	"syscall"
)

// endSignals are the signals that end a process, which runGenerated sends on.
var endSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP}
