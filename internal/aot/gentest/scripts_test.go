package gentest_test

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
	"github.com/i2y/orochi/internal/aot/gentest/randgen"
)

var (
	scriptSeed = flag.Uint64("scripts.seed", 1, "the first seed of the programs of TestRandomScripts")
	scriptN    = flag.Int("scripts.n", 25, "how many programs of each kind TestRandomScripts runs")
)

// moduleRoot is the directory of orochi's module.
const moduleRoot = "../../.."

// runScripts runs programs interpreted and compiled.
func runScripts(t *testing.T, programs []progrun.Program, env ...string) []progrun.Result {
	t.Helper()
	results, err := progrun.Run(programs, scriptOptions(t, env))
	if err != nil {
		t.Fatal(err)
	}
	return results
}

func scriptOptions(t *testing.T, env []string) progrun.Options {
	t.Helper()
	return progrun.Options{Root: moduleRoot, Work: t.TempDir(), Modules: map[string]string{"rt": randgen.Runtime}, Env: env, Processes: 4}
}

// TestRandomScripts runs random programs, numeric ones and ones of all
// features, and reduces the first that fails. The command aotfuzz runs more.
func TestRandomScripts(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	for _, kind := range []struct {
		name     string
		features randgen.Feature
		ran      bool // compiled code has to run
	}{
		{"numeric", randgen.NumericFeatures, true},
		{"all", randgen.AllFeatures, false},
	} {
		t.Run(kind.name, func(t *testing.T) {
			var programs []progrun.Program
			for i := range uint64(*scriptN) {
				seed := *scriptSeed + i
				programs = append(programs, progrun.Program{Name: fmt.Sprintf("s%d", seed), Src: randgen.Script(seed, kind.features)})
			}
			reduced := false
			var functions, accepted int
			var entries, stops int64
			for _, r := range runScripts(t, programs) {
				functions += r.Functions
				accepted += r.Accepted
				entries += r.Entries
				stops += r.Stops
				if r.Failure == progrun.Same {
					continue
				}
				t.Errorf("%s: %s", r.Name, r.Explain())
				if reduced || r.Failure == progrun.Invalid {
					continue
				}
				reduced = true
				small, err := progrun.Reduce(r, scriptOptions(t, nil), 15)
				if err != nil {
					t.Fatal(err)
				}
				t.Errorf("%s, reduced:\n%s\n%s", r.Name, small.Src, small.Explain())
			}
			if kind.ran && *scriptN >= 20 && entries < 100 {
				t.Errorf("compiled code ran only %d times", entries)
			}
			t.Logf("%d programs, %d of %d functions compiled, %d entries, %d stops", len(programs), accepted, functions, entries, stops)
		})
	}
}

// TestReduce checks the reducer on a program whose two runs differ, as it
// prints a part of the path of its directory, and that Run tells the failures
// apart: a run that differs, a program that ends the process, one that does
// not end, and one that is none.
func TestReduce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	noise := randgen.Script(8, randgen.Calls|randgen.Lists)
	head, tail, ok := strings.Cut(noise, "\ndef ")
	if !ok {
		t.Fatal("the random program has no function")
	}
	src := head + `
def where(p: str, n: int, m: int) -> int:
    total = 0
    for i in range(n):
        if i == 2 and "aotc" in p.split("/"):
            total += m * 100
        total += i
    return total

def ` + tail + "\nemit(where(__file__, 5, 3))\n"
	opts := scriptOptions(t, nil)
	opts.Timeout = 3 * time.Second
	results, err := progrun.Run([]progrun.Program{
		{Name: "plain", Src: "print('hello')\n"},
		{Name: "differs", Src: src},
		{Name: "crashed", Src: "import os\nif 'aotc' in __file__:\n    os._exit(4)\n"},
		{Name: "invalid", Src: "import os\nos._exit(4)\n"},
		{Name: "syntax", Src: "def f(:\n"},
		{Name: "hung", Src: "while 'aotc' in __file__:\n    pass\n"},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{progrun.Same, progrun.Differs, progrun.Crashed, progrun.Invalid, progrun.Generator, progrun.Hung} {
		if results[i].Failure != want {
			t.Errorf("%s: %q, want %q: %s", results[i].Name, results[i].Failure, want, results[i].Explain())
		}
	}
	if t.Failed() {
		return
	}
	small, err := progrun.Reduce(results[1], scriptOptions(t, nil), 6)
	if err != nil {
		t.Fatal(err)
	}
	if small.Failure != progrun.Differs || strings.Count(small.Src, "\n") > 15 || strings.Contains(small.Src, "for ") {
		t.Errorf("reduced to %s\n%s", small.Src, small.Explain())
	}
	t.Logf("reduced from %d to %d bytes:\n%s", len(src), len(small.Src), small.Src)
	if _, err := os.Stat(moduleRoot + "/internal/aot/gentest/progrun/zz"); err == nil {
		t.Error("the generated packages are in the source tree")
	}
}
