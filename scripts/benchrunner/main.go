// Command benchrunner runs every benchmark of bench/ with orochi and
// CPython and prints their best times. A benchmark prints the milliseconds
// it measured as a single number on stdout. With -compiled, it also runs
// the binary that orochi-compile built of each benchmark, which has the
// benchmark's name in that directory.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	repeats  = flag.Int("n", 3, "runs of each benchmark on each interpreter")
	orochi   = flag.String("orochi", ".cache/bin/orochi", "orochi executable")
	cpython  = flag.String("python", "/opt/homebrew/bin/python3", "CPython executable")
	benchDir = flag.String("dir", "bench", "benchmark directory")
	outFile  = flag.String("out", "", "write the markdown table to this file")
	timeout  = flag.Duration("timeout", 2*time.Minute, "maximum time of one run")
	stdlib   = flag.String("stdlib", "third_party/cpython-src/Lib", "standard library given to orochi as PYTHONPATH (empty: none)")
	compiled = flag.String("compiled", "", "directory of the binaries that orochi-compile built of the benchmarks, one per benchmark, by its name (empty: none)")
)

type result struct {
	name          string
	orochi        float64
	cpython       float64
	compiled      float64
	orochiError   string
	cpythonError  string
	compiledError string
}

// runOne runs the benchmark file with the interpreter exe, or, when file is
// "", the binary exe, which has the benchmark in it.
func runOne(ctx context.Context, exe, file string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	var args []string
	if file != "" {
		abs, err := filepath.Abs(file)
		if err != nil {
			return 0, err
		}
		args = []string{abs}
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	// Benchmarks must not depend on the caller's environment (GOGC, for
	// one). orochi gets only the location of its standard library, which
	// getpath.py cannot find next to a development build. A binary of
	// orochi-compile has the standard library in it.
	cmd.Env = []string{}
	if exe == *orochi && *stdlib != "" {
		cmd.Env = []string{"PYTHONPATH=" + *stdlib}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	fields := strings.Fields(stdout.String())
	if len(fields) == 0 {
		return 0, fmt.Errorf("no timing on stdout")
	}
	ms, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, fmt.Errorf("bad timing %q: %w", fields[0], err)
	}
	return ms, nil
}

func best(ctx context.Context, exe, file string) (float64, string) {
	best := -1.0
	var lastErr error
	for i := 0; i < *repeats; i++ {
		ms, err := runOne(ctx, exe, file)
		if err != nil {
			lastErr = err
			continue
		}
		if best < 0 || ms < best {
			best = ms
		}
	}
	if best < 0 {
		return 0, lastErr.Error()
	}
	return best, ""
}

func main() {
	flag.Parse()
	files, err := filepath.Glob(filepath.Join(*benchDir, "*.py"))
	if err != nil {
		fatal(err)
	}
	sort.Strings(files)
	if flag.NArg() != 0 {
		want := map[string]bool{}
		for _, arg := range flag.Args() {
			for _, name := range strings.Split(arg, ",") {
				want[name] = true
			}
		}
		var selected []string
		for _, file := range files {
			base := strings.TrimSuffix(filepath.Base(file), ".py")
			if want[base] || want[filepath.Base(file)] {
				selected = append(selected, file)
			}
		}
		files = selected
	}
	if len(files) == 0 {
		fatal(fmt.Errorf("no benchmarks selected"))
	}
	if abs, err := filepath.Abs(*orochi); err == nil {
		*orochi = abs
	}
	if abs, err := filepath.Abs(*cpython); err == nil {
		*cpython = abs
	}
	if *stdlib != "" {
		if abs, err := filepath.Abs(*stdlib); err == nil {
			*stdlib = abs
		}
	}
	if *compiled != "" {
		if abs, err := filepath.Abs(*compiled); err == nil {
			*compiled = abs
		}
	}

	ctx := context.Background()
	results := make([]result, 0, len(files))
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".py")
		fmt.Fprintf(os.Stderr, "benchmark %s\n", name)
		// Interleave the interpreters so machine-wide variation affects both.
		uw, uerr := best(ctx, *orochi, file)
		cp, cerr := best(ctx, *cpython, file)
		r := result{name: name, orochi: uw, cpython: cp, orochiError: uerr, cpythonError: cerr}
		if *compiled != "" {
			r.compiled, r.compiledError = best(ctx, compiledBinary(name), "")
		}
		results = append(results, r)
		if r.failed() {
			fmt.Fprintf(os.Stderr, "  orochi error: %s\n  cpython error: %s\n", uerr, cerr)
			if *compiled != "" {
				fmt.Fprintf(os.Stderr, "  compiled error: %s\n", r.compiledError)
			}
		} else if *compiled != "" {
			fmt.Fprintf(os.Stderr, "  orochi %.3f ms, cpython %.3f ms, compiled %.3f ms, ratios %.2fx and %.2fx\n", uw, cp, r.compiled, uw/cp, r.compiled/cp)
		} else {
			fmt.Fprintf(os.Stderr, "  orochi %.3f ms, cpython %.3f ms, ratio %.2fx\n", uw, cp, uw/cp)
		}
	}

	var b strings.Builder
	if *compiled != "" {
		b.WriteString("| benchmark | orochi ms | compiled ms | CPython ms | orochi/CPython | compiled/CPython |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|\n")
	} else {
		b.WriteString("| benchmark | orochi ms | CPython ms | orochi/CPython |\n")
		b.WriteString("|---|---:|---:|---:|\n")
	}
	for _, r := range results {
		switch {
		case *compiled != "" && r.failed():
			fmt.Fprintf(&b, "| %s | error: %s | error: %s | error: %s | - | - |\n", r.name, r.orochiError, r.compiledError, r.cpythonError)
		case *compiled != "":
			fmt.Fprintf(&b, "| %s | %.3f | %.3f | %.3f | %.2fx | %.2fx |\n", r.name, r.orochi, r.compiled, r.cpython, r.orochi/r.cpython, r.compiled/r.cpython)
		case r.failed():
			fmt.Fprintf(&b, "| %s | error: %s | error: %s | - |\n", r.name, r.orochiError, r.cpythonError)
		default:
			fmt.Fprintf(&b, "| %s | %.3f | %.3f | %.2fx |\n", r.name, r.orochi, r.cpython, r.orochi/r.cpython)
		}
	}
	fmt.Print(b.String())
	if *outFile != "" {
		if err := os.MkdirAll(filepath.Dir(*outFile), 0o755); err != nil {
			fatal(err)
		}
		if err := os.WriteFile(*outFile, []byte(b.String()), 0o644); err != nil {
			fatal(err)
		}
	}
	for _, r := range results {
		if r.failed() {
			os.Exit(1)
		}
	}
}

// failed reports whether a run of the benchmark failed.
func (r result) failed() bool {
	return r.orochiError != "" || r.cpythonError != "" || r.compiledError != ""
}

// compiledBinary returns the path of the binary of the benchmark name in
// the directory of -compiled.
func compiledBinary(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(*compiled, name)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
