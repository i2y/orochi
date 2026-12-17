package orochi

import "testing"

// TestSandboxNewWindows checks that New refuses a sandbox on Windows,
// where it is not implemented (sandbox_test.go has the tests of the
// sandbox on darwin and linux).
func TestSandboxNewWindows(t *testing.T) {
	it, err := tryStartTestInterpreter(func(o *Options) { o.Sandbox = &Sandbox{} })
	if err == nil {
		it.Close()
		t.Error("New with a sandbox succeeded on windows")
	}
}
