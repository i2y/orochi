package orochi

import (
	"os"
	"testing"

	"github.com/i2y/orochi/stdlib"
)

// TestMain makes the test binary a child process of the Executors that the
// tests start with the ChildProcess backend (Command: os.Args[0]).
func TestMain(m *testing.M) {
	ChildMain(stdlib.FS)
	os.Exit(m.Run())
}
