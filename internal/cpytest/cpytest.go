// Package cpytest finds the CPython 3.14 interpreter that differential tests
// compare orochi with: $OROCHI_CPYTHON, else /opt/homebrew/bin/python3, else
// python3 on PATH.
package cpytest

import (
	_ "embed"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

var (
	once    sync.Once
	path    string
	whyNone string
)

func find() {
	var cands []string
	if p := os.Getenv("OROCHI_CPYTHON"); p != "" {
		cands = append(cands, p)
	}
	cands = append(cands, "/opt/homebrew/bin/python3")
	if p, err := exec.LookPath("python3"); err == nil {
		cands = append(cands, p)
	}
	for _, c := range cands {
		out, err := exec.Command(c, "-I", "-B", "-c", "import sys; print('%d.%d' % sys.version_info[:2])").Output()
		if err != nil {
			continue
		}
		if v := strings.TrimSpace(string(out)); v != "3.14" {
			whyNone = c + " is Python " + v + ", not 3.14"
			continue
		}
		path = c
		return
	}
	if whyNone == "" {
		whyNone = "no python3 found"
	}
}

// Path returns the CPython 3.14 interpreter, or skips t when there is none.
func Path(t testing.TB) string {
	t.Helper()
	once.Do(find)
	if path == "" {
		t.Skip("CPython 3.14 is needed for this test: " + whyNone)
	}
	return path
}

// Command returns a command that runs CPython in isolated mode (-I -B) with
// the given arguments, with PYTHONHASHSEED=0 so hashes are reproducible.
func Command(t testing.TB, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(Path(t), append([]string{"-I", "-B"}, args...)...)
	cmd.Env = append(os.Environ(), "PYTHONHASHSEED=0", "PYTHONDONTWRITEBYTECODE=1")
	return cmd
}

// ASTJSON is a script that writes CPython's syntax trees as JSON for
// ast.FromJSON; read its docstring for the protocol. Run it with
// Command(t, "-c", ASTJSON).
//
//go:embed astjson.py
var ASTJSON string
