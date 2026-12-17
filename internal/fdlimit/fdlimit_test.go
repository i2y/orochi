//go:build darwin || (linux && (amd64 || arm64 || loong64 || riscv64))

package fdlimit_test

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/fdlimit"
)

// TestOriginalIsInherited checks the order of initialization: in a child
// of the test binary started with a soft limit of 256, Original is the
// inherited limit, while the process's limit is the one Go's syscall
// package raised it to.
func TestOriginalIsInherited(t *testing.T) {
	if want := os.Getenv("FDLIMIT_TEST_SOFT"); want != "" {
		cur, max, ok := fdlimit.Original()
		if !ok {
			t.Fatal("Original: no limit recorded")
		}
		if strconv.FormatUint(cur, 10) != want {
			t.Errorf("Original soft limit = %d, want the inherited %s", cur, want)
		}
		var lim syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
			t.Fatal(err)
		}
		if max != lim.Max {
			t.Errorf("Original hard limit = %d, want %d", max, lim.Max)
		}
		if lim.Cur == cur {
			t.Errorf("the process's soft limit is %d, the inherited one: Go did not raise it", lim.Cur)
		}
		return
	}

	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		t.Fatal(err)
	}
	if lim.Max <= 300 {
		t.Skipf("the hard limit %d leaves Go nothing to raise", lim.Max)
	}
	cmd := exec.Command("/bin/sh", "-c", `ulimit -S -n 256 && exec "$0" -test.run='^TestOriginalIsInherited$' -test.v`, os.Args[0])
	cmd.Env = append(os.Environ(), "FDLIMIT_TEST_SOFT=256")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	t.Logf("child:\n%s", out)
}
