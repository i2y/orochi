//go:build darwin || linux

package orochi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestDroppedFilesOfInterpreters checks that interpreters that run at the same
// time find what they wrote through file objects that they dropped, and that
// their finalizers run in the interpreter whose objects they are for.
func TestDroppedFilesOfInterpreters(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for n := range 4 {
		it := startTestInterpreter(t, nil)
		wg.Go(func() {
			err := it.Exec(context.Background(), fmt.Sprintf(`
import gzip, os
number, path, seen = %d, %q, set()
class Writer:
    def __init__(self, text): self.f, self.text = open(path, "w"), text
    def __del__(self): seen.add(number); self.f.write(self.text)
for i in range(30):
    open(path, "w").write("x" * i); assert os.path.getsize(path) == i, "size"
    gzip.open(path, "wb").write(b"y" * i)
    with gzip.open(path) as f: assert f.read() == b"y" * i, "gzip"
    Writer("z" * i)
    with open(path) as f: assert f.read() == "z" * i, "finalizer"
assert seen == {number}, seen
`, n, filepath.Join(dir, fmt.Sprint(n))))
			if err != nil {
				t.Errorf("interpreter %d: %v\n%s", n, err, it.stderr.String())
			}
			closeTestInterpreter(t, it)
			if s := it.stderr.String(); s != "" {
				t.Errorf("interpreter %d: stderr %s", n, s)
			}
		})
	}
	wg.Wait()
}

// TestDroppedFilesAtClose checks that Close writes the files that are open,
// dropped or not, while another interpreter goes on.
func TestDroppedFilesAtClose(t *testing.T) {
	other := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, other)
	dir := t.TempDir()
	it := startTestInterpreter(t, nil)
	if err := it.Exec(context.Background(), fmt.Sprintf(`
import gzip, os
def path(name): return os.path.join(%q, name)
f = open(path("kept"), "w"); f.write("kept")
open(path("dropped"), "w").write("dropped")
g = gzip.open(path("gz"), "wt"); g.write("gz")
def generator():
    with open(path("generator"), "w") as f: f.write("generator"); yield
i = generator(); next(i)
`, dir)); err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, it)
	for _, name := range []string{"kept", "dropped", "generator"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); string(b) != name || err != nil {
			t.Errorf("%s has %q, %v", name, b, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "gz")); len(b) < 20 || err != nil {
		t.Errorf("gz has %q, %v", b, err)
	}
	if err := other.Exec(context.Background(), "x = 1"); err != nil {
		t.Error(err)
	}
}

// TestDroppedFinalizerCancel checks that the end of the ctx of a Run ends a
// call that waits for the finalizer of a dropped object, its own or that of
// another thread.
func TestDroppedFinalizerCancel(t *testing.T) {
	for name, src := range map[string]string{
		"own": `
open(path, "w").write("x"); drop(); open(path).read()
`,
		"other thread": `
import threading
def other(): drop(); open(path).read()
t = threading.Thread(target=other, daemon=True); t.start(); began.wait()
while True: open(path).read()
`,
	} {
		t.Run(name, func(t *testing.T) {
			it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 200 * time.Millisecond })
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			start := time.Now()
			err := it.Exec(ctx, fmt.Sprintf(`
import threading
path, began, never = %q, threading.Event(), threading.Event()
class Waits:
    def __init__(self): self.f = open(path, "a"); self.f.write("y")
    def __del__(self): began.set(); never.wait()
def drop(): Waits()
`, filepath.Join(t.TempDir(), "a"))+src)
			if d := time.Since(start); err == nil && name != "own" || d > 20*time.Second {
				t.Errorf("Exec returned %v after %v", err, d)
			}
			if err := it.Exec(context.Background(), "never.set()"); err != nil {
				t.Error(err)
			}
			closeTestInterpreter(t, it)
		})
	}
}
