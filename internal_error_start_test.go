//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestInternalErrorNew makes a mistake in the Python code of the start of an
// interpreter: New returns its error and leaves nothing of the interpreter behind,
// and the others go on. TestRunStartMistake in internal/vm makes them earlier.
func TestInternalErrorNew(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sitecustomize.py"), []byte("import _mistake; _mistake.pointer()"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, other)
	fds, goroutines := openFDs(), runtime.NumGoroutine()
	it, err := tryStartTestInterpreter(func(o *Options) {
		o.Path = append([]string{dir}, o.Path...)
		o.Sandbox = &Sandbox{Read: o.Path}
		o.Site = true
	})
	if err == nil {
		closeSoon(t, it)
		t.Fatal("New made no mistake")
	}
	var mistake *InternalError
	if !errors.As(err, &mistake) || !errors.Is(err, ErrInterpreterEnded) || !strings.Contains(err.Error(), "nil pointer") {
		t.Errorf("error %v, want an InternalError", err)
	}
	if !comesTrue(func() bool { return openFDs() <= fds && runtime.NumGoroutine() <= goroutines }) {
		t.Errorf("%d descriptors and %d goroutines, %d and %d before", openFDs(), runtime.NumGoroutine(), fds, goroutines)
	}
	if err := other.Exec(context.Background(), "assert sum(range(1000)) == 499500"); err != nil {
		t.Errorf("another interpreter: %v", err)
	}
}

// panicsFS is a standard library of the host whose code panics.
type panicsFS struct{}

func (panicsFS) Open(string) (fs.File, error) { panic("mine") }

// TestInternalErrorNewHostPanic checks that a panic of the host's own code in the start
// goes on to the host, and that nothing of the interpreter is left.
func TestInternalErrorNewHostPanic(t *testing.T) {
	fds, goroutines := openFDs(), runtime.NumGoroutine()
	r := func() (r any) {
		defer func() { r = recover() }()
		it, err := tryStartTestInterpreter(func(o *Options) {
			o.Sandbox = &Sandbox{Read: o.Path}
			o.Site = true
			o.Stdlib = panicsFS{}
		})
		t.Errorf("New returned %v, %v", it, err)
		return nil
	}()
	if r != "mine" {
		t.Errorf("the panic became %v", r)
	}
	if !comesTrue(func() bool { return openFDs() <= fds && runtime.NumGoroutine() <= goroutines }) {
		t.Errorf("%d descriptors and %d goroutines, %d and %d before", openFDs(), runtime.NumGoroutine(), fds, goroutines)
	}
}
