package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestScan scans a folder of two packages and a module.
func TestScan(t *testing.T) {
	if testing.Short() {
		t.Skip("builds orochi-compile")
	}
	folder := t.TempDir()
	for name, src := range map[string]string{
		"one/__init__.py":        "from .fib import fib\n",
		"one/fib.py":             "def fib(n: int) -> int:\n    return n if n < 2 else fib(n - 1) + fib(n - 2)\n",
		"one/class/no_module.py": "",
		"one/data.txt":           "no module\n",
		"two/__init__.py":        "import one, missing\ndef double(x: float) -> float:\n    return x * 2\n",
		"three.py":               "raise SystemExit('this code never runs')\n",
		"three-1.0.dist-info/x":  "",
	} {
		file := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	names, err := packagesOf(folder)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names, " "); got != "one three.py two" {
		t.Errorf("the packages are %s", got)
	}
	t.Chdir("../..")
	*vet = true
	defer func() { *vet = false }()
	work := t.TempDir()
	failed, err := scan(work, []string{folder})
	if err != nil || failed != 0 {
		t.Errorf("%d packages failed: %v", failed, err)
	}
	var lines []string
	for range 2 {
		line, err := check(filepath.Join(work, "orochi-compile"), t.TempDir(), folder, []string{"one"})
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if lines[0] != lines[1] {
		t.Errorf("two scans of a package differ:\n%s\n%s", lines[0], lines[1])
	}
}

// TestStepLimits runs commands that take too long or fail.
func TestStepLimits(t *testing.T) {
	old := *timeout
	defer func() { *timeout = old }()
	*timeout = 300 * time.Millisecond
	if _, err := step(0, "sleep", "20"); err == nil || !strings.Contains(err.Error(), "it did not end in 300ms") {
		t.Errorf("a step that takes too long: %v", err)
	}
	*timeout = time.Minute
	if _, err := step(1, "sleep", "0.5"); err != nil && !strings.Contains(err.Error(), "more than 1 MB") {
		t.Errorf("a step with too much memory: %v", err)
	}
	if _, err := step(0, "sh", "-c", "echo before; echo 'panic: here' >&2; exit 2"); err == nil || !strings.HasPrefix(err.Error(), "panic: here") {
		t.Errorf("a crash: %v", err)
	}
}
