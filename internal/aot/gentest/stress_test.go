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

func checkStress(t *testing.T, opts progrun.Options, programs []progrun.Program) {
	t.Helper()
	results, err := progrun.Run(programs, opts)
	if err != nil {
		t.Fatal(err)
	}
	var entries int64
	disturbed := 0
	for _, r := range results {
		entries += r.Entries
		if r.Disturbed != "" {
			disturbed++
		}
		if r.Failure != progrun.Same {
			t.Errorf("%s (%s): %s", r.Name, r.Disturbed, r.Explain())
		}
		t.Logf("%s: %d entries, %d stops; %s", r.Name, r.Entries, r.Stops, r.Disturbed)
	}
	if entries < 100 {
		t.Errorf("compiled code ran only %d times", entries)
	}
	if opts.Embed == "" && disturbed < len(results)/2 {
		t.Errorf("only %d of %d programs were disturbed", disturbed, len(results))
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
	programs := stressPrograms(t, 20)
	for _, what := range []string{"gil,frames", "signals", "trace,profile,monitor", "gc,replace", "all"} {
		t.Run(what, func(t *testing.T) {
			opts := scriptOptions(t, []string{"RT_DISTURB=" + what})
			checkStress(t, opts, programs)
		})
	}
}

// TestStressEmbedded runs programs as a Go program that embeds orochi can:
// in several interpreters at once, with a step budget, a cancellation or a
// memory limit that comes in the middle.
func TestStressEmbedded(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	programs := stressPrograms(t, 10)
	for _, mode := range progrun.EmbedModes {
		t.Run(mode, func(t *testing.T) {
			opts := scriptOptions(t, nil)
			opts.Embed = mode
			checkStress(t, opts, programs)
		})
	}
}
