package orochi_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// firstUses are uses of what a process makes once, or at its first use, and of
// what its interpreters share: the functions of the frozen abc and the names
// that their checks look up, the local time zone (also one of the interpreter's
// own), the files of the embedded library, the tables of CRC-64 and the code of
// the frozen modules. Each begins in all interpreters at once: the locks of
// what they did before would order them for the race detector.
var firstUses = []string{`
import abc
class Base(abc.ABC):
    @abc.abstractmethod
    def f(self): ...
class Derived(Base):
    def f(self): return 1
derived = Derived()
`, `
isinstance(derived, Base)
`, `
isinstance(derived, Base)
`, `
issubclass(Derived, Base)
`, `
@Base.register
class Other: pass
for _ in range(3):
    assert isinstance(derived, Base) and isinstance(Other(), Base) and not isinstance(1, Base)
    assert issubclass(Derived, Base) and not issubclass(int, Base)
`, `
import time
`, `
local = time.localtime(1700000000)
assert time.mktime(local) == 1700000000
`, `
import os
os.environ["TZ"] = ("UTC0", "EST5EDT")[number % 2]
time.tzset()
assert time.localtime(1700000000).tm_hour == (22, 17)[number % 2]
del os.environ["TZ"]
time.tzset()
assert time.localtime(1700000000) == local
`, `
import colorsys
`, `
import json, collections.abc, importlib.util, importlib.resources, encodings.latin_1
assert json.loads("[1]") == [1] and isinstance([], collections.abc.Sequence)
assert importlib.util.find_spec("no_such_module") is None
`, `
import lzma
data = b"text" * 1000
`, `
packed = lzma.compress(data, check=lzma.CHECK_CRC64)
`, `
assert lzma.decompress(packed) == data
`, `
import _imp
assert _imp.get_frozen_object("zipimport").co_filename == "<frozen zipimport>"
`}

// TestFirstUsesAtOnce starts many interpreters at once, which all do the same
// first uses, in a process that has had no interpreter before. The race
// detector sees what they share.
func TestFirstUsesAtOnce(t *testing.T) {
	const env = "OROCHI_FIRST_USES_CHILD"
	if os.Getenv(env) == "" {
		if testing.Short() {
			t.Skip("runs a process")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestFirstUsesAtOnce$", "-test.timeout=240s")
		cmd.Env = append(os.Environ(), env+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the process ended with %v:\n%s", err, out)
		}
		return
	}
	its := make([]*orochi.Interpreter, 12)
	atOnce := func(f func(i int) error) {
		t.Helper()
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range its {
			wg.Go(func() {
				<-start
				if err := f(i); err != nil {
					t.Errorf("interpreter %d: %v", i, err)
				}
			})
		}
		close(start)
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
	}
	atOnce(func(i int) (err error) {
		its[i], err = orochi.New(orochi.Options{Stdlib: stdlib.FS})
		if err == nil {
			err = its[i].Exec(context.Background(), fmt.Sprintf("number = %d", i))
		}
		return err
	})
	for _, src := range firstUses {
		atOnce(func(i int) error { return its[i].Exec(context.Background(), src) })
	}
	atOnce(func(i int) error { return its[i].Close() })
}
