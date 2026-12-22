//go:build !unix

package gentest_test

import "os"

var endSignals = []os.Signal{os.Interrupt}
