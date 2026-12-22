package orochi_test

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// TestVersion checks that the interpreter's sys.version, and the build of
// sys.version that the module platform reads from it, name the version that
// Version returns.
func TestVersion(t *testing.T) {
	v := orochi.Version()
	if v == "" || v == "(unknown)" {
		t.Fatalf("Version() = %q", v)
	}
	res, err := orochi.RunCode(context.Background(), `
import platform, sys
print(sys.version)
print(platform.python_build()[0])
print(platform.python_version())
`, orochi.ExecOptions{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	want := "3.15.3 (orochi " + v + ") [Go " + runtime.Version() + "]\norochi " + v + "\n3.15.3\n"
	if got := strings.ReplaceAll(res.Stdout, "\r\n", "\n"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
