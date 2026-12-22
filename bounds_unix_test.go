//go:build darwin || linux

package orochi

import (
	"context"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// startSandboxed starts an interpreter whose sandbox lets the code read lib
// and read, and write write.
func startSandboxed(t *testing.T, read, write []string) *testInterpreter {
	t.Helper()
	lib, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib"))
	if err != nil {
		t.Fatal(err)
	}
	return startTestInterpreter(t, func(o *Options) {
		o.CancelGrace = boundsGrace
		o.Sandbox = &Sandbox{Read: append([]string{lib}, read...), Write: write, Net: []string{"127.0.0.1"}}
	})
}

// TestSandboxClosesDescriptors: the descriptors that the code of a sandboxed
// interpreter left open end with the interpreter.
func TestSandboxClosesDescriptors(t *testing.T) {
	dir := t.TempDir()
	it := startSandboxed(t, nil, []string{dir})
	var fd int64
	if err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec("import os\nfd = os.open(" + pyRepr(filepath.Join(dir, "f")) + ", os.O_WRONLY | os.O_CREAT)"); err != nil {
			return err
		}
		v, err := th.Eval("fd")
		if err == nil {
			fd, err = th.Int(v)
		}
		return err
	}); err != nil {
		t.Fatal(tracebackOf(err))
	}
	var file, st unix.Stat_t
	if err := unix.Stat(filepath.Join(dir, "f"), &file); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fstat(int(fd), &st); err != nil || st.Ino != file.Ino {
		t.Fatalf("descriptor %d: %v", fd, err)
	}
	closeTestInterpreter(t, it)
	if err := unix.Fstat(int(fd), &st); err == nil && st.Ino == file.Ino && st.Dev == file.Dev {
		t.Errorf("descriptor %d is open after the end of the interpreter", fd)
	}
}
