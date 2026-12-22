package vm

import "testing"

// Behavior that changed in Python/ and Parser/ between CPython 3.14 and 3.15.

// TestHashSecretFromEnv checks that PYTHONHASHSEED is read as strtoul reads
// it, and that a bad value, which the configuration reports, does not panic.
func TestHashSecretFromEnv(t *testing.T) {
	want := newHashSecret(true, 7)
	for _, seed := range []string{"7", " 7", "+7", "\t07"} {
		t.Setenv("PYTHONHASHSEED", seed)
		if got := hashSecretFromEnv(); got != want {
			t.Errorf("PYTHONHASHSEED=%q: got %v, want %v", seed, got, want)
		}
	}
	for _, seed := range []string{"7 ", "x", "-1", "4294967296", "99999999999999999999"} {
		t.Setenv("PYTHONHASHSEED", seed)
		if got := hashSecretFromEnv(); got == want {
			t.Errorf("PYTHONHASHSEED=%q: got the secret of 7", seed)
		}
	}
}
