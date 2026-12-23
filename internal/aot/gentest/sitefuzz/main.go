// Command sitefuzz runs random programs for the caches of instructions
// (randgen.Sites) in several interpreters and prints those whose output
// differs from that of the first, reduced to small ones:
//
//	go run ./internal/aot/gentest/sitefuzz -seed 1 -n 1000 python3.15 ./orochi
//
// It runs in the directory of orochi's module.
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
	files     = flag.String("files", "", "run these programs, separated by commas, in place of random ones")
	embed     = flag.String("embed", "", "run the programs in this process in this way, in place of the interpreters: parallel, cancel or memory")
	keep      = flag.String("keep", "", "write the programs that fail to this directory, before and after their reduction")
	dump      = flag.Bool("dump", false, "print the programs and run nothing")
	reduce    = flag.Int("reduce", 3, "how many failing programs to reduce")
	rounds    = flag.Int("rounds", 25, "the most rounds of a reduction")
	awaits    = flag.Bool("awaits", false, "programs of coroutines that await each other (randgen.Awaits), in place of those of randgen.Sites")
	jumps     = flag.Bool("jumps", false, "programs of randgen.Jumps, which can crash CPython: give orochi twice, or -embed")
	loops     = flag.Bool("loops", false, "programs of for loops (randgen.Iterators)")
	timeout   = flag.Duration("timeout", 20*time.Second, "the time that a program may take")
	processes = flag.Int("p", 3, "processes that run programs at the same time")
)

func main() {
	flag.Parse()
	runtimefds.Free()
	var programs []progrun.Program
	if *files != "" {
		for _, file := range strings.Split(*files, ",") {
			src, err := os.ReadFile(file)
			if err != nil {
				fatal(err)
			}
			programs = append(programs, progrun.Program{Name: strings.TrimSuffix(filepath.Base(file), ".py"), Src: string(src)})
		}
	} else {
		source := randgen.Sites
		if *awaits {
			source = randgen.Awaits
		} else if *jumps {
			source = randgen.Jumps
		} else if *loops {
			source = randgen.Iterators
		}
		for i := range uint64(*n) {
			programs = append(programs, progrun.Program{Name: fmt.Sprintf("t%d", *seed+i), Src: source(*seed + i)})
		}
	}
	if *dump {
		for _, p := range programs {
			fmt.Print(p.Src)
		}
		return
	}
	if flag.NArg() < 2 && *embed == "" {
		fatal(fmt.Errorf("two interpreters are needed"))
	}
	lib, err := filepath.Abs(filepath.Join("stdlib", "lib"))
	if err != nil {
		fatal(err)
	}
	os.Setenv("PYTHONPATH", lib) // of the reducer, which runs in this process
	work, err := os.MkdirTemp("", "sitefuzz-")
	if err != nil {
		fatal(err)
	}
	failures, err := run(programs, progrun.Options{Work: work, Modules: randgen.Runtime, Interpreters: flag.Args(), Timeout: *timeout, Processes: *processes, Log: os.Stderr})
	os.RemoveAll(work)
	if err != nil {
		fatal(err)
	}
	if failures != 0 {
		os.Exit(1)
	}
}

func run(programs []progrun.Program, opts progrun.Options) (failures int, err error) {
	var results []progrun.Result
	if *embed != "" {
		opts.Cache = filepath.Join(opts.Work, "cache")
		results, err = progrun.Embedded(*embed, programs, opts)
		*reduce = 0
	} else {
		results, err = progrun.Run(programs, opts)
	}
	if err != nil {
		return 0, err
	}
	lines, ended, reduced := 0, 0, 0
	interrupted, runs := 0, 0
	for _, r := range results {
		var a, b int
		if n, _ := fmt.Sscanf(r.Disturbed, "interrupted=%d of %d", &a, &b); n == 2 {
			interrupted += a
			runs += b
		}
		lines += strings.Count(r.Want, "\n")
		if strings.Contains(r.Want, "Traceback (most recent call last)") || strings.Contains(r.Want, "SyntaxError: ") {
			ended++ // before its last block: a fault of the generator
			fmt.Printf("%s ends with an exception\n", r.Name)
		}
		if r.Failure == progrun.Same {
			continue
		}
		failures++
		fmt.Printf("=== %s, in %s, %s\n", r.Name, r.Differ, r.Explain())
		write(r.Name, r.Src)
		if r.Failure == progrun.Invalid || reduced == *reduce {
			continue
		}
		reduced++
		small, err := progrun.Reduce(r, opts, *rounds)
		if err != nil {
			return failures, err
		}
		write(r.Name+"_reduced", small.Src)
		fmt.Printf("--- %s reduced to %d lines:\n%s--- %s\n", r.Name, strings.Count(small.Src, "\n"), small.Src, small.Differ+", "+small.Explain())
	}
	fmt.Printf("%d programs, %d of them end with an exception, %d lines of output, %d failures\n", len(results), ended, lines, failures)
	if runs != 0 {
		fmt.Printf("%s: %d of %d runs were interrupted\n", *embed, interrupted, runs)
	}
	return failures, nil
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
	fmt.Fprintln(os.Stderr, "sitefuzz:", err)
	os.Exit(2)
}
