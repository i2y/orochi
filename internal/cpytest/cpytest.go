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

// Lookup returns the CPython 3.14 interpreter and true, or "" and false
// when there is none.
func Lookup() (string, bool) {
	once.Do(find)
	return path, path != ""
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

// Command returns a command that runs CPython isolated from the user's
// environment, with the given arguments and PYTHONHASHSEED=0 so that hashes
// and the order of sets are reproducible. It does not use -I: isolated mode
// implies -E, which ignores PYTHONHASHSEED too. Instead it passes -P -s -B
// (what -I does apart from -E) and removes every other PYTHON* variable from
// the environment.
func Command(t testing.TB, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(Path(t), append([]string{"-P", "-s", "-B"}, args...)...)
	cmd.Env = Env()
	return cmd
}

// Env returns the environment for running CPython: os.Environ() without the
// PYTHON* variables, with PYTHONHASHSEED=0 and PYTHONDONTWRITEBYTECODE=1.
func Env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PYTHON") {
			env = append(env, kv)
		}
	}
	return append(env, "PYTHONHASHSEED=0", "PYTHONDONTWRITEBYTECODE=1")
}

// ASTJSON is a script that writes CPython's syntax trees as JSON for
// ast.FromJSON; read its docstring for the protocol. Run it with
// Command(t, "-c", ASTJSON).
//
//go:embed astjson.py
var ASTJSON string

// On the branch that moves orochi to CPython 3.15, Path is still CPython
// 3.14 until the standard library is switched. Lookup315, Path315 and
// Command315 find the CPython 3.15 interpreter that tests of 3.15's behavior
// compare orochi with until then: $OROCHI_CPYTHON315 only. When Path becomes
// CPython 3.15, they go away and their callers use Path.
var (
	once315    sync.Once
	path315    string
	whyNone315 string
)

func find315() {
	p := os.Getenv("OROCHI_CPYTHON315")
	if p == "" {
		whyNone315 = "OROCHI_CPYTHON315 is not set"
		return
	}
	out, err := exec.Command(p, "-I", "-B", "-c", "import sys; print('%d.%d' % sys.version_info[:2])").Output()
	if err != nil {
		whyNone315 = p + ": " + err.Error()
		return
	}
	if v := strings.TrimSpace(string(out)); v != "3.15" {
		whyNone315 = p + " is Python " + v + ", not 3.15"
		return
	}
	path315 = p
}

// Lookup315 returns the CPython 3.15 interpreter and true, or "" and false
// when there is none.
func Lookup315() (string, bool) {
	once315.Do(find315)
	return path315, path315 != ""
}

// Path315 returns the CPython 3.15 interpreter, or skips t when there is
// none.
func Path315(t testing.TB) string {
	t.Helper()
	once315.Do(find315)
	if path315 == "" {
		t.Skip("CPython 3.15 is needed for this test: " + whyNone315)
	}
	return path315
}

// Command315 is Command with the CPython 3.15 interpreter.
func Command315(t testing.TB, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(Path315(t), append([]string{"-P", "-s", "-B"}, args...)...)
	cmd.Env = Env()
	return cmd
}
