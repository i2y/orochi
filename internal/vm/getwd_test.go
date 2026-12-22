//go:build darwin || linux

package vm

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestWorkingDirectory runs programs in a directory that was removed, where
// getcwd() fails, and in one whose name in $PWD is a symbolic link, which
// getcwd() does not give.
func TestWorkingDirectory(t *testing.T) {
	python, progname := pymainCPython(t)
	cpythonExecutable(t, python)
	for _, c := range []struct {
		name string
		args []string
	}{
		{"removed", []string{"../s.py", "a"}},
		{"removed", []string{"-c", "import sys; print(sys.path[0:1])"}},
		{"removed", []string{"-m", "nothing"}},
		{"link", []string{"-c", "import random; random.nothing"}},
		{"link", []string{"-c", "import sys; print(sys.path[0:1])"}},
	} {
		t.Run(c.name+" "+c.args[0], func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{
				"s.py":           "import sys; print(sys.argv, sys.path[0], __file__)\n",
				"real/random.py": "",
			} {
				name = filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cwd := filepath.Join(dir, c.name)
			if c.name == "link" {
				if err := os.Symlink("real", cwd); err != nil {
					t.Fatal(err)
				}
				t.Chdir(cwd)
			} else {
				if err := os.Mkdir(cwd, 0o755); err != nil {
					t.Fatal(err)
				}
				t.Chdir(cwd)
				if err := os.Remove(cwd); err != nil {
					t.Fatal(err)
				}
			}
			env := append(cpytest.Env(), "PWD="+cwd, "PYTHONDONTWRITEBYTECODE=1")
			want := runPymainCPython(t, python, progname, c.args, "", env)
			if got := runPymainOrochi(c.args, "", env); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}
