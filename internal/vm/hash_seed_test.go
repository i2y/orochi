package vm

import (
	"strings"
	"testing"
)

// TestHashSeed checks how PYTHONHASHSEED is read (as strtoul reads it), and
// that -E, -I and -R ignore it.
func TestHashSeed(t *testing.T) {
	check := func(seed, src string, args ...string) {
		t.Helper()
		env := []string{"PYTHONHASHSEED=" + seed}
		args = append(args, "-S", "-c", src)
		got, want := runOrochiProcess(t, env, args...), runCPythonProcess(t, env, args...)
		if got != want {
			t.Errorf("PYTHONHASHSEED=%q %q: got %q, want %q", seed, args, got, want)
		}
	}
	const hashes = "import sys; print(sys.flags.hash_randomization, hash('abc'), hash(b'x'), {'a', 'b', 'c', 'd'})"
	for _, seed := range []string{"0", "7", " 7", "+7", "\t07", "4294967295", "7 ", "x", "-1", "4294967296", "99999999999999999999"} {
		check(seed, hashes)
	}
	hash := strings.TrimSpace(runCPythonProcess(t, []string{"PYTHONHASHSEED=7"}, "-S", "-c", "print(hash('abc'))"))
	isSeven := "import sys; print(sys.flags.hash_randomization, hash('abc') == " + hash + ")"
	check("7", isSeven)
	for _, opt := range []string{"-E", "-I", "-R", "-ER"} {
		check("7", isSeven, opt)
		check("x", isSeven, opt)
	}
}
