package gentest_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
	"github.com/i2y/orochi/internal/aot/gentest/randgen"
	"github.com/i2y/orochi/internal/cpytest"
)

func sitePrograms(n int, source func(uint64) string) []progrun.Program {
	var programs []progrun.Program
	for i := range uint64(n) {
		seed := *scriptSeed + i
		programs = append(programs, progrun.Program{Name: fmt.Sprintf("t%d", seed), Src: source(seed)})
	}
	return programs
}

func siteOptions(t *testing.T, cache string) progrun.Options {
	return progrun.Options{Work: t.TempDir(), Cache: cache, Modules: randgen.Runtime, Processes: 4, Timeout: 2 * time.Minute}
}

// TestSites runs random programs whose loops change what the caches of their
// instructions hold: several interpreters at the same time print what CPython
// prints. The command sitefuzz runs more, and makes small what differs.
func TestSites(t *testing.T) { comparePrograms(t, sitePrograms(5**scriptN, randgen.Sites)) }

// TestIterators runs random programs of nested for loops, some of which wait in
// generators, that take the iterators of loops out of frames: a finished loop
// leaves its iterator to the next one only if the program cannot have it.
func TestIterators(t *testing.T) { comparePrograms(t, sitePrograms(3**scriptN, randgen.Iterators)) }

func comparePrograms(t *testing.T, programs []progrun.Program) {
	t.Helper()
	python := cpytest.Path(t)
	opts := siteOptions(t, t.TempDir())
	opts.Interpreters = []string{python}
	want, err := progrun.Run(programs, opts)
	if err != nil {
		t.Fatal(err)
	}
	got, err := progrun.Embedded(progrun.Parallel, programs, siteOptions(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range got {
		if r.Failure != progrun.Same {
			t.Errorf("%s: %s", r.Name, r.Explain())
			continue
		}
		output, warnings, _ := strings.Cut(want[i].Want, "-- stderr\n")
		if want[i].Failure != progrun.Same || warnings != "" {
			t.Errorf("%s does not run to its end in CPython:\n%s%s", r.Name, want[i].Got, warnings)
			continue
		}
		if ours, _, _ := strings.Cut(r.Want, "-- error\n"); ours != output {
			t.Errorf("%s differs from CPython:\n%s", r.Name, progrun.Diff(ours, output))
		}
	}
}

// TestSitesInterrupted cancels such programs, and takes their memory away, in
// the middle: the same interpreter then runs the whole program again, and it
// prints what it printed before.
func TestSitesInterrupted(t *testing.T) {
	cache := t.TempDir()
	programs := append(named("s", randgen.Sites), named("i", randgen.Iterators)...)
	for _, mode := range []string{progrun.Cancel, progrun.Memory} {
		t.Run(mode, func(t *testing.T) { interruptPrograms(t, mode, cache, programs) })
	}
}

func named(letter string, source func(uint64) string) []progrun.Program {
	programs := sitePrograms(*scriptN, source)
	for i := range programs {
		programs[i].Name = letter + programs[i].Name[1:]
	}
	return programs
}

func interruptPrograms(t *testing.T, mode, cache string, programs []progrun.Program) {
	t.Helper()
	results, err := progrun.Embedded(mode, programs, siteOptions(t, cache))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Failure != progrun.Same {
			t.Errorf("%s (%s): %s", r.Name, r.Disturbed, r.Explain())
		}
		t.Logf("%s: %s", r.Name, r.Disturbed)
	}
}
