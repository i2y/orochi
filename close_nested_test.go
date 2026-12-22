package orochi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCloseNestedFiles checks that the end of an Executor whose grace is over
// does not take long for very many file objects one over the other, that the
// lowest of them is written, and that all are when they are few.
func TestCloseNestedFiles(t *testing.T) {
	for _, tc := range []struct {
		name, wrap string
		n          int
		want       string
	}{
		{"BufferedWriter", "Buffered(file, 100)", 200000, "lowest"},
		{"TextIOWrapper", "Text(file, encoding='latin-1')", 100000, "lowest"},
		{"BufferedRWPair", "Pair(Raw(), file, 100)", 100000, "lowest"},
		{"few", "Buffered(file, 100)", 20, "lowesttop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it := startTestInterpreter(t, nil)
			path := filepath.Join(t.TempDir(), "file")
			if err := it.Exec(context.Background(), fmt.Sprintf(`
import io
class Methods:
    def readable(self): return True
    def writable(self): return True
    def seekable(self): return False
    def tell(self): return 0
class Raw(Methods, io.RawIOBase): pass
class Buffered(Methods, io.BufferedWriter): pass
class Text(Methods, io.TextIOWrapper): pass
class Pair(Methods, io.BufferedRWPair): pass
file = io.BufferedWriter(io.FileIO(%[1]q, "w"))
file.write(b"lowest")
for i in range(%[2]d): file = %[3]s
if %[2]d < 100: file.write(b"top")
`, path, tc.n, tc.wrap)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			done := make(chan error, 1)
			go func() { done <- it.closeContext(ctx, 0) }()
			select {
			case err := <-done: // after about a second on an idle machine
				if err != nil {
					t.Error(err)
				}
			case <-time.After(40 * time.Second):
				t.Fatal("the interpreter has not ended after 40 s")
			}
			if data, err := os.ReadFile(path); string(data) != tc.want {
				t.Errorf("the file has %q, %v, want %q", data, err, tc.want)
			}
		})
	}
}
