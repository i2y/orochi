//go:build unix

package progfiles

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestOpen checks that only a regular file opens, and that a FIFO without a
// writer is no reason to wait, even one that takes the place of the file while
// Open runs.
func TestOpen(t *testing.T) {
	dir := t.TempDir()
	file, fifo, link := filepath.Join(dir, "file"), filepath.Join(dir, "fifo"), filepath.Join(dir, "link")
	if err := os.WriteFile(file, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, link} {
		if data, info, err := ReadFile(t.Context(), path); string(data) != "content" || err != nil || info.Size() != 7 {
			t.Errorf("%s: %q, %v", path, data, err)
		}
	}
	for path, want := range map[string]error{fifo: errNotRegular, dir: errNotRegular, "/dev/null": errNotRegular, filepath.Join(dir, "none"): fs.ErrNotExist} {
		if _, _, err := Open(path); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
	}

	// The two change places without end.
	path, stop, done := filepath.Join(dir, "path"), make(chan struct{}), make(chan error)
	if err := os.Link(file, path); err != nil {
		t.Fatal(err)
	}
	go func() {
		var err error
		for i := 0; err == nil; i++ {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			next := filepath.Join(dir, "next")
			if err = os.Link([]string{fifo, file}[i%2], next); err == nil {
				err = os.Rename(next, path)
			}
		}
		done <- err
	}()
	opened := 0
	for range 3000 {
		f, _, err := Open(path)
		if err == nil {
			opened++
			f.Close()
		} else if !errors.Is(err, errNotRegular) {
			t.Error(err)
			break
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Error(err)
	}
	if opened == 0 {
		t.Error("the file was never opened")
	}
}
