package orochi

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/stdlib"
)

const pathFilesChildVar = "OROCHI_TEST_PATHFILES_CHILD"

// TestPathFilesNextToTheProgram checks that New reads neither the ._pth file
// nor the pyvenv.cfg that lie next to the Go program: they would add paths of
// the host to sys.path, import site and move sys.prefix. The test binary runs
// again from a directory that has them.
func TestPathFilesNextToTheProgram(t *testing.T) {
	if os.Getenv(pathFilesChildVar) == "1" {
		it, err := New(Options{Stdlib: stdlib.FS})
		if err != nil {
			t.Fatal(err)
		}
		defer it.Close()
		if err := it.Exec(context.Background(), `import sys
print('got', len(sys.path), 'site' in sys.modules, sys.flags.no_site, sys.prefix == sys.base_prefix)
`); err != nil {
			t.Fatal(err)
		}
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := "prog"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(dir, name)
	if err := os.Link(self, exe); err != nil {
		copyTestProgram(t, self, exe)
	}
	extra := filepath.Join(dir, "extra")
	if err := os.Mkdir(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{
		filepath.Join(extra, "sitecustomize.py"): "print('sitecustomize of the host')\n",
		filepath.Join(dir, "prog._pth"):          extra + "\nimport site\n",
		filepath.Join(dir, "pyvenv.cfg"):         "home = " + extra + "\n",
	} {
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := cpytest.Child(t, exe, "-test.run=^TestPathFilesNextToTheProgram$")
	cmd.Env = append(os.Environ(), pathFilesChildVar+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if s := string(out); !strings.Contains(s, "got 1 False 1 True\n") || strings.Contains(s, "sitecustomize") {
		t.Errorf("the program prints\n%s\nwant \"got 1 False 1 True\"", s)
	}
}

// copyTestProgram copies the program from to the file to.
func copyTestProgram(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
