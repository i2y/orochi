package gentest_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
	"github.com/i2y/orochi/internal/aot/gentest/randgen"
)

// stressPrograms returns the programs of testdata/stress, whose functions
// have conditions on their locals, and n random ones.
func stressPrograms(t *testing.T, n int) []progrun.Program {
	t.Helper()
	files, err := filepath.Glob("../testdata/stress/*.py")
	if err != nil || len(files) == 0 {
		t.Fatalf("no programs in testdata/stress: %v", err)
	}
	var programs []progrun.Program
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		programs = append(programs, progrun.Program{Name: strings.TrimSuffix(filepath.Base(file), ".py"), Src: string(src)})
	}
	for i := range uint64(n) {
		// What disturbs a program needs frames as well, so none runs near the
		// recursion limit.
		features := randgen.AllFeatures &^ randgen.Limits
		if i%2 == 0 {
			features = randgen.NumericFeatures &^ randgen.Limits
		}
		seed := *scriptSeed + i
		programs = append(programs, progrun.Program{Name: fmt.Sprintf("s%d", seed), Src: randgen.Script(seed, features)})
	}
	return programs
}

// buildStress builds the programs once for all the ways in which they run.
func buildStress(t *testing.T, programs []progrun.Program) *progrun.Built {
	t.Helper()
	built, err := progrun.Build(programs, scriptOptions(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// checkStress runs the programs in the way that opts says. Those that something
// disturbs run again until half of them have been disturbed, 30 times at most: when
// other programs keep the processors busy, a short one can be over before a thread
// that disturbs it has had its first turn.
func checkStress(t *testing.T, built *progrun.Built, opts progrun.Options) {
	t.Helper()
	disturbed := map[string]bool{}
	for run := 1; ; run++ {
		results, err := built.Run(opts)
		if err != nil {
			t.Fatal(err)
		}
		var entries int64
		for _, r := range results {
			entries += r.Entries
			if r.Disturbed != "" {
				disturbed[r.Name] = true
			}
			if r.Failure != progrun.Same {
				t.Errorf("%s (%s): %s", r.Name, r.Disturbed, r.Explain())
			}
			t.Logf("%s: %d entries, %d stops; %s", r.Name, r.Entries, r.Stops, r.Disturbed)
		}
		if entries < 100 {
			t.Errorf("compiled code ran only %d times", entries)
		}
		if opts.Embed != "" || len(disturbed) >= len(results)/2 || t.Failed() {
			return
		}
		if run == 30 {
			t.Fatalf("only %d of %d programs were disturbed in %d runs", len(disturbed), len(results), run)
		}
		t.Logf("%d of %d programs were disturbed: they run again", len(disturbed), len(results))
	}
}

// TestStressDisturbed runs programs whose compiled run is disturbed by
// threads, handlers, trace functions, finalizers and the replacement of what
// it uses (see the module disturb of package randgen): they print what they
// print undisturbed in the interpreter.
func TestStressDisturbed(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	built := buildStress(t, stressPrograms(t, 6))
	for _, what := range []string{"gil,frames", "signals", "trace,profile,monitor", "gc,replace", "all"} {
		t.Run(what, func(t *testing.T) {
			checkStress(t, built, progrun.Options{Env: []string{"RT_DISTURB=" + what}})
		})
	}
}

// TestDisturbedLooks gives the thread that reads the frames of the others a
// condition that never holds: it finds that where a loop hands over the GIL,
// in compiled code and in the interpreter. That TestStressDisturbed finds
// nothing says something only with that.
func TestDisturbedLooks(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	const src = `import time
from rt import disturb, emit, invariants


def count(n: int) -> int:
    k = 0
    while k < n:
        k += 1
    return k


def never(v):
    looks.append(v["k"])
    return False


looks = []
invariants(count=never)
end = time.perf_counter() + 15
while disturb is not None and len(looks) < 20 and time.perf_counter() < end:
    count(1000)
for _ in range(100):
    count(1000)
emit(count(1000))
`
	built := buildStress(t, []progrun.Program{{Name: "looks", Src: src}})
	for _, control := range []bool{false, true} {
		results, err := built.Run(progrun.Options{Env: []string{"RT_DISTURB=gil,frames"}, Control: control})
		if err != nil {
			t.Fatal(err)
		}
		r := results[0]
		t.Logf("interpreted %t: %d entries; %s", control, r.Entries, r.Disturbed)
		if !strings.Contains(r.Got, "broken: count line") {
			t.Errorf("interpreted %t: no look found that the condition does not hold: %s", control, r.Explain())
		}
		if !control && r.Entries < 100 {
			t.Errorf("compiled code ran only %d times", r.Entries)
		}
	}
}

// TestStressEmbedded runs programs as a Go program that embeds orochi can:
// in several interpreters at once, with a step budget, a cancellation or a
// memory limit that comes in the middle.
func TestStressEmbedded(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	built := buildStress(t, stressPrograms(t, 4))
	for _, mode := range progrun.EmbedModes {
		t.Run(mode, func(t *testing.T) {
			checkStress(t, built, progrun.Options{Embed: mode})
		})
	}
}
