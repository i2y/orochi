// Command aotfuzz runs random programs (package randgen) in the interpreter
// and compiled, and prints those that differ, reduced to small ones:
//
//	go run ./internal/aot/gentest/aotfuzz -seed 1 -n 200 -features all,-frames
//
// It runs in the directory of orochi's module. With files as arguments it runs
// these programs in place of random ones.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
	"github.com/i2y/orochi/internal/aot/gentest/randgen"
	"github.com/i2y/orochi/internal/runtimefds"
)

var (
	seed      = flag.Uint64("seed", 1, "the first seed")
	n         = flag.Int("n", 100, "how many programs")
	batch     = flag.Int("batch", 100, "programs in one binary")
	features  = flag.String("features", "all", "the features that the programs may use, separated by commas; -name takes one out")
	python    = flag.String("python", "", "CPython of the same version: compare the interpreter with it too")
	disturb   = flag.String("disturb", "", "what disturbs the compiled runs: a list of the names in the module disturb, or all")
	control   = flag.Bool("control", false, "disturb a second interpreted run, not the compiled one")
	embed     = flag.String("embed", "", "run the programs as a Go program that embeds orochi: "+strings.Join(progrun.EmbedModes, ", "))
	campaign  = flag.Bool("campaign", false, "run the programs undisturbed, disturbed (all) and in each way of -embed")
	keep      = flag.String("keep", "", "write the programs that fail to this directory, before and after their reduction")
	dump      = flag.Bool("dump", false, "print the programs and run nothing")
	reduce    = flag.Int("reduce", 3, "how many failing programs to reduce")
	rounds    = flag.Int("rounds", 25, "the most rounds of a reduction")
	timeout   = flag.Duration("timeout", 20*time.Second, "the time that a program may take")
	processes = flag.Int("p", 3, "processes that run programs at the same time")
	verbose   = flag.Bool("v", false, "print a line for each program")
)

func main() {
	flag.Parse()
	runtimefds.Free()
	lib, err := filepath.Abs(filepath.Join("stdlib", "lib"))
	if err != nil {
		fatal(err)
	}
	os.Setenv("PYTHONPATH", lib)
	cache, err := os.MkdirTemp("", "aotfuzz-cache-")
	if err != nil {
		fatal(err)
	}
	ways := []way{{*disturb, *embed}}
	if *campaign {
		ways = []way{{}, {disturb: "all"}}
		for _, mode := range progrun.EmbedModes {
			ways = append(ways, way{embed: mode})
		}
	}
	failed := runWays(cache, *features, ways)
	os.RemoveAll(cache)
	if failed {
		os.Exit(1)
	}
}

// way is a way to run the programs.
type way struct{ disturb, embed string }

func (w way) String() string {
	switch {
	case w.disturb != "":
		return "disturbed (" + w.disturb + ")"
	case w.embed != "":
		return "embedded (" + w.embed + ")"
	}
	return "plain"
}

// runWays builds the programs once and runs them in each way. It reports
// whether one failed.
func runWays(cache, features string, ways []way) bool {
	allowed, err := randgen.ParseFeatures(features)
	if err != nil {
		fatal(err)
	}
	if *python != "" {
		// Their results are not CPython's by design, or not at every depth.
		allowed &^= randgen.FloatDetails | randgen.Limits
	}
	if len(ways) > 1 || ways[0] != (way{}) {
		allowed &^= randgen.Limits // what disturbs needs frames as well
	}
	var programs []progrun.Program
	for _, file := range flag.Args() {
		src, err := os.ReadFile(file)
		if err != nil {
			fatal(err)
		}
		programs = append(programs, progrun.Program{Name: strings.TrimSuffix(filepath.Base(file), ".py"), Src: string(src)})
	}
	if len(programs) == 0 {
		for i := range uint64(*n) {
			programs = append(programs, progrun.Program{Name: fmt.Sprintf("s%d", *seed+i), Src: randgen.Script(*seed+i, allowed)})
		}
	}
	if *dump {
		for _, p := range programs {
			fmt.Print(p.Src)
		}
		return false
	}
	opts := progrun.Options{Root: ".", Cache: cache, Modules: randgen.Runtime, Python: *python, Timeout: *timeout, Processes: *processes, Log: os.Stderr}
	type tally struct {
		ran, entries, stops int64
		failures            map[string]int
	}
	tallies := make([]tally, len(ways))
	for i := range tallies {
		tallies[i].failures = map[string]int{}
	}
	var functions, accepted int
	reduced, failed := 0, false
	batchOf := func(programs []progrun.Program) {
		work, err := os.MkdirTemp("", "aotfuzz-")
		if err != nil {
			fatal(err)
		}
		defer os.RemoveAll(work)
		opts := opts
		opts.Work = work
		built, err := progrun.Build(programs, opts)
		if err != nil {
			fatal(err)
		}
		for i, w := range ways {
			opts.Embed, opts.Env, opts.Control = w.embed, nil, false
			if w.disturb != "" {
				opts.Env, opts.Control = []string{"RT_DISTURB=" + w.disturb}, *control
			}
			results, err := built.Run(opts)
			if err != nil {
				fatal(err)
			}
			t := &tallies[i]
			for _, r := range results {
				if i == 0 {
					functions += r.Functions
					accepted += r.Accepted
				}
				t.entries += r.Entries
				t.stops += r.Stops
				if r.Entries != 0 {
					t.ran++
				}
				if *verbose {
					fmt.Printf("%s, %s: %d/%d functions, %d entries, %d stops, %d bytes of output; %s %s\n", r.Name, w, r.Accepted, r.Functions, r.Entries, r.Stops, len(r.Want), r.Disturbed, r.Failure)
				}
				if r.Failure == progrun.Same {
					continue
				}
				t.failures[r.Failure]++
				failed = true
				fmt.Printf("=== %s, %s, %s\n", r.Name, w, r.Explain())
				write(r.Name, r.Src)
				if r.Failure == progrun.Invalid || reduced == *reduce {
					continue
				}
				reduced++
				small, err := progrun.Reduce(r, opts, *rounds)
				if err != nil {
					fatal(err)
				}
				write(r.Name+"_reduced", small.Src)
				fmt.Printf("--- %s reduced to %d lines:\n%s--- %s\n", r.Name, strings.Count(small.Src, "\n"), small.Src, small.Explain())
			}
		}
	}
	for start := 0; start < len(programs); start += *batch {
		batchOf(programs[start:min(len(programs), start+*batch)])
	}
	fmt.Printf("%d programs, %d of %d functions compiled\n", len(programs), accepted, functions)
	for i, t := range tallies {
		fmt.Printf("%s: compiled code ran in %d programs: %d entries, %d stops; failures: %v\n", ways[i], t.ran, t.entries, t.stops, t.failures)
	}
	return failed
}

func write(name, src string) {
	if *keep == "" {
		return
	}
	if err := os.MkdirAll(*keep, 0o755); err != nil {
		fatal(err)
	}
	if err := os.WriteFile(filepath.Join(*keep, name+".py"), []byte(src), 0o644); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "aotfuzz:", err)
	os.Exit(2)
}
