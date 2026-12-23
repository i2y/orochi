package orochi

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/stdlib"
)

// TestProcessHashSeed checks that PYTHONHASHSEED of the process sets the hash
// secret of the interpreters of a Go program, and that a value that is not a
// seed gives a random one.
func TestProcessHashSeed(t *testing.T) {
	const child = "OROCHI_TEST_HASH_SEED"
	if os.Getenv(child) != "" {
		var out bytes.Buffer
		i, err := New(Options{Stdlib: stdlib.FS, Stdout: &out, Stderr: &out})
		if err != nil {
			t.Fatal(err)
		}
		if err := i.Run(context.Background(), func(th *Thread) error {
			return th.Exec("import sys; print(sys.flags.hash_randomization, hash('abc'))")
		}); err != nil {
			t.Fatal(err)
		}
		if err := i.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("RESULT %s.", strings.TrimSpace(out.String()))
		return
	}
	run := func(seed string) string {
		cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestProcessHashSeed$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1", "PYTHONHASHSEED="+seed)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("PYTHONHASHSEED=%q: %v\n%s", seed, err, out)
		}
		_, after, _ := strings.Cut(string(out), "RESULT ")
		result, _, _ := strings.Cut(after, ".")
		return result
	}
	// The hashes are CPython's with the same seeds.
	for seed, want := range map[string]string{"0": "0 -4594863902769663758", "7": "1 -7459679063432183616"} {
		if got := run(seed); got != want {
			t.Errorf("PYTHONHASHSEED=%s: got %q, want %q", seed, got, want)
		}
	}
	for _, seed := range []string{"", "random", "x", "-1"} {
		a, b := run(seed), run(seed)
		if !strings.HasPrefix(a, "1 ") || a == b {
			t.Errorf("PYTHONHASHSEED=%q: got %q and %q", seed, a, b)
		}
	}
}
