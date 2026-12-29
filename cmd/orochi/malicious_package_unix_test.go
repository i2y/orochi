//go:build (darwin || linux) && !orochi_noserve

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestMaliciousPackage runs the example examples/malicious-package, whose table
// is in the documentation.
func TestMaliciousPackage(t *testing.T) {
	t.Parallel()
	guide, err := os.ReadFile("../../docs/guide/malicious-package.md")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for line := range strings.Lines(strings.ReplaceAll(string(guide), "**", "")) {
		if strings.HasPrefix(line, "| ") {
			want = append(want, strings.TrimSpace(line))
		}
	}
	if len(want) != 11 {
		t.Fatalf("the table in the documentation has %d lines", len(want))
	}
	for _, flags := range []string{"--confine none", ""} {
		cmd := cpytest.Child(t, os.Args[0], "../../examples/malicious-package/compare.py")
		cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1", "COMPARE_FLAGS="+flags)
		out, err := cmd.CombinedOutput()
		if flags == "" && strings.Contains(string(out), "cannot confine the program") && os.Getenv("CI") == "" {
			t.Skip(string(out))
		}
		var got []string
		for line := range strings.Lines(string(out)) {
			if strings.HasPrefix(line, "| ") {
				got = append(got, strings.Join(strings.Fields(line), " "))
			}
		}
		if err != nil || strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: %v\n%s\nwant\n%s", flags, err, out, strings.Join(want, "\n"))
		}
	}
}
