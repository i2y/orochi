// Command interpscale measures how the throughput of CPU-bound Python code
// grows with the number of interpreters that run it at once through the Go
// API: each interpreter, made with orochi.New, evaluates the same loop on its
// own goroutine.
//
//	go run ./scripts/interpscale [-n 1,2,4,8] [-reps 4] [-rounds 5] [-loops 6000000]
//
// Each repetition runs one process for each interpreter count, the counts in
// alternating order. A process makes its interpreters, then runs -rounds
// rounds, in each of which every interpreter evaluates f(loops) once on its
// own goroutine, and reports the wall time of every round but the first (a
// warm-up). The throughput of N interpreters is the number of calls per
// second at N over that at the first count, from the median round times.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

const prog = `
def f(n):
    acc = 0
    for i in range(n):
        acc = (acc + i * i) % 1000003
    return acc
`

var (
	counts = flag.String("n", "1,2,4,8", "interpreter counts, comma-separated; throughput is relative to the first")
	reps   = flag.Int("reps", 4, "processes for each count")
	rounds = flag.Int("rounds", 5, "rounds in each process, the first a warm-up")
	loops  = flag.Int("loops", 6000000, "iterations of the loop in each call")
	child  = flag.Int("child", 0, "run as one process with this many interpreters (used by the command itself)")
)

func main() {
	flag.Parse()
	if *child > 0 {
		runChild(*child)
		return
	}
	var ns []int
	for _, s := range strings.Split(*counts, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 1 {
			fatal(fmt.Errorf("bad interpreter count %q", s))
		}
		ns = append(ns, n)
	}
	self, err := os.Executable()
	if err != nil {
		fatal(err)
	}
	times := make(map[int][]float64)
	for r := 0; r < *reps; r++ {
		order := slices.Clone(ns)
		if r%2 == 1 {
			slices.Reverse(order)
		}
		for _, n := range order {
			cmd := exec.Command(self, "-child", strconv.Itoa(n),
				"-rounds", strconv.Itoa(*rounds), "-loops", strconv.Itoa(*loops))
			cmd.Stderr = os.Stderr
			out, err := cmd.Output()
			if err != nil {
				fatal(fmt.Errorf("%d interpreters: %v", n, err))
			}
			for _, f := range strings.Fields(string(out)) {
				ms, err := strconv.ParseFloat(f, 64)
				if err != nil {
					fatal(err)
				}
				times[n] = append(times[n], ms)
			}
		}
	}
	fmt.Printf("%d CPUs, GOMAXPROCS %d, f(%d) per call\n\n", runtime.NumCPU(), runtime.GOMAXPROCS(0), *loops)
	fmt.Println("| Interpreters | Median round (ms) | Throughput | Rounds |")
	fmt.Println("|---:|---:|---:|---:|")
	base := float64(ns[0]) / median(times[ns[0]])
	for _, n := range ns {
		m := median(times[n])
		fmt.Printf("| %d | %.1f | %.2fx | %d |\n", n, m, float64(n)/m/base, len(times[n]))
	}
}

// runChild makes n interpreters and prints the wall time in milliseconds of
// each round after the first, one per line.
func runChild(n int) {
	ctx := context.Background()
	its := make([]*orochi.Interpreter, n)
	for i := range its {
		it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
		if err != nil {
			fatal(err)
		}
		if err := it.Exec(ctx, prog); err != nil {
			fatal(err)
		}
		its[i] = it
	}
	expr := fmt.Sprintf("f(%d)", *loops)
	for r := 0; r < *rounds; r++ {
		var wg sync.WaitGroup
		start := time.Now()
		for _, it := range its {
			wg.Go(func() {
				if _, err := it.Eval(ctx, expr); err != nil {
					fatal(err)
				}
			})
		}
		wg.Wait()
		if r > 0 {
			fmt.Printf("%.3f\n", float64(time.Since(start).Nanoseconds())/1e6)
		}
	}
	for _, it := range its {
		it.Close()
	}
}

func median(xs []float64) float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "interpscale:", err)
	os.Exit(1)
}
