package pydantic

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestOracle runs the programs testdata/oracle_*.py and compares what they
// print with what they print with the original (scripts/pydantic/oracle.py
// writes the .out files). testdata/oracle_pending.txt names the programs that
// do not print the same yet: they are skipped, unless OROCHI_PYDANTIC_PENDING is set.
func TestOracle(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("testdata", "oracle_pending.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pending := strings.Fields(string(text))
	programs, err := filepath.Glob(filepath.Join("testdata", "oracle_*.py"))
	if err != nil {
		t.Fatal(err)
	}
	for _, program := range programs {
		name := strings.TrimSuffix(filepath.Base(program), ".py")
		i := slices.Index(pending, name)
		if i >= 0 {
			pending = slices.Delete(pending, i, i+1)
		}
		if i >= 0 && os.Getenv("OROCHI_PYDANTIC_PENDING") == "" {
			t.Run(name, func(t *testing.T) {
				t.Skip("it is in testdata/oracle_pending.txt")
			})
			continue
		}
		runPrograms(t, name)
	}
	for _, name := range pending {
		t.Errorf("testdata/oracle_pending.txt names %s, which does not exist", name)
	}
}
