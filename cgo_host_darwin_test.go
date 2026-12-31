package orochi

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestCgoHost builds a program that uses cgo and embeds orochi, and runs it. Its
// link is the C compiler's, which has to know every library that the assembly of
// orochi names (TestDynamicImports), and its calls of the system's frameworks
// have to give what they give in this process.
func TestCgoHost(t *testing.T) {
	if testing.Short() {
		t.Skip("links a program")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command: ", err)
	}
	cc, err := exec.Command(goTool, "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	if fields := strings.Fields(string(cc)); len(fields) == 0 {
		t.Skip("go env names no C compiler")
	} else if _, err := exec.LookPath(fields[0]); err != nil {
		t.Skip("no C compiler: ", err)
	}
	// Without the tools, the compiler of macOS is a program that offers to
	// install them, in a dialog.
	if out, err := exec.Command("/usr/bin/xcode-select", "-p").CombinedOutput(); err != nil {
		t.Skipf("no developer tools for the C compiler: %v: %s", err, out)
	}
	host := filepath.Join(t.TempDir(), "cgohost")
	build := exec.Command(goTool, "build", "-o", host, "./testdata/cgohost")
	build.Env = append(os.Environ(), "CGO_ENABLED=1", "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	const code = cpytest.TruststoreModule + `
import _scproxy
print(_scproxy._get_proxies(), _scproxy._get_proxy_settings())
print(_orochi_truststore.evaluate([b'x'], [], None, False))
`
	it := startTestInterpreter(t, nil)
	if err := errors.Join(it.Exec(t.Context(), code), it.Close()); err != nil {
		t.Fatal(err)
	}
	out, err := cpytest.Child(t, host, code).CombinedOutput()
	if want := "C says 3\n" + it.stdout.String(); err != nil || string(out) != want {
		t.Errorf("%v\n%s\nwant\n%s", err, out, want)
	}
}
