// Package progrun runs many small Python programs twice each, in the
// interpreter and with the Go that internal/aot generates for them, and
// reports those whose output differs, that crash or that hang. It generates
// the Go of all programs, builds one binary that has it (Child is its main
// function) and runs the programs in that binary, one after another. Reduce
// makes a program that fails smaller.
//
// The random programs of package randgen, the stress tests of package gentest
// and the command aotfuzz use it.
package progrun

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
)

// A Program is a Python program of one file.
type Program struct {
	Name string // the file's name without .py
	Src  string
}

// Options are the options of Run.
type Options struct {
	Root      string            // the directory of orochi's module
	Work      string            // an empty directory for the programs and the binary
	Cache     string            // a directory for the bytecode of the standard library, "": in Work
	Modules   map[string]string // the sources of modules that the programs import, which stay interpreted
	Env       []string          // more environment of the runs with compiled code (Disturb...)
	Control   bool              // apply Env to a second interpreted run in place of the compiled one
	Embed     string            // one of EmbedModes, to run the programs as a Go program that embeds orochi, or ""
	Python    string            // CPython, to run the programs a third time, or ""
	Timeout   time.Duration     // of one program; 0: 20 seconds, or 200 in a build with tags or the race detector
	Processes int               // that run programs at the same time
	Every     bool              // compile every function that can be (aot.ProgramOptions.Every)
	OnlyLoops bool              // the interpreter runs all code but the loops (aot.GenOptions.OnlyLoops)
	Log       io.Writer         // progress, or nil

	// Interpreters are the programs of Pythons that run the programs in place
	// of all that is above but Work, Modules, Timeout and Processes: nothing is
	// compiled, and each has to print what the first one prints.
	Interpreters []string
}

// The kinds of failures of a program.
const (
	Same      = ""          // no failure
	Differs   = "differs"   // the compiled run printed something else
	Crashed   = "crashed"   // the process ended in the compiled run
	Hung      = "hung"      // the compiled run did not end
	Generator = "generator" // no Go was generated: an error or a panic
	GoBuild   = "gobuild"   // the generated Go does not compile
	Original  = "original"  // the interpreter's output is not CPython's
	Invalid   = "invalid"   // the interpreted run crashed or hung, or it is no program
)

// A Result says how a program did.
type Result struct {
	Program
	Failure   string // one of the kinds above
	Want, Got string // the outputs of the two runs, or what went wrong (Got)
	Functions int    // of the program
	Accepted  int    // functions with compiled code
	Entries   int64  // how often compiled code was entered
	Stops     int64  // how often it stopped
	Disturbed string // what disturbed the second run, and how often
	// Runs says how often the code of each function and loop that has one was
	// entered, by the names of its counters.
	Runs   map[string]int64
	Differ string // the Options.Interpreters that print something else than the first
}

// childResult is what the binary prints for a program: a line before each of
// the two runs, so that a crash or a hang can be told, and one after them.
type childResult struct {
	Index     int
	Phase     string // interpreted, compiled, done
	Want, Got string
	Entries   int64
	Stops     int64
	Runs      map[string]int64
}

type manifest struct {
	Root     string // has the directories aotc and aoti
	Second   string // the directory of the second run
	Cache    string
	Programs []string
	Env      []string
	Embed    string
}

const mainSource = `package main

import (
	"github.com/i2y/orochi/internal/aot/gentest/progrun"
%s)

func main() {
%s	progrun.Child()
}
`

// countsSource is the access to the counters of a generated package.
const countsSource = `package %s

func Counts() (entries, stops int64, runs map[string]int64) {
	runs = map[string]int64{}
	for i := range aotCounts {
		entries += aotCounts[i][0].Load()
		stops += aotCounts[i][1].Load()
		runs[aotCountNames[i]] += aotCounts[i][0].Load()
	}
	return entries, stops, runs
}
`

// Built is a binary with the compiled code of programs.
type Built struct {
	opts     Options
	programs []Program
	results  []Result // what is known before the runs
	binary   string
}

// Run runs the programs and returns a result for each, in their order.
func Run(programs []Program, opts Options) ([]Result, error) {
	if len(opts.Interpreters) != 0 {
		return interpret(programs, opts)
	}
	b, err := Build(programs, opts)
	if err != nil {
		return nil, err
	}
	return b.Run(opts)
}

// Build generates the Go of the programs and builds it. The options that say
// how the programs run (Env, Control, Embed) do not matter.
func Build(programs []Program, opts Options) (*Built, error) {
	if opts.Timeout == 0 {
		opts.Timeout = 20 * time.Second
		if len(buildFlags()) != 0 {
			opts.Timeout *= 10
		}
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	work, err := filepath.Abs(opts.Work)
	if err != nil {
		return nil, err
	}
	opts.Work = work
	if opts.Root, err = filepath.Abs(opts.Root); err != nil {
		return nil, err
	}
	for _, d := range []string{"aotc", "aoti", "lib", "go"} {
		if err := os.MkdirAll(filepath.Join(work, d), 0o755); err != nil {
			return nil, err
		}
	}
	for name, src := range opts.Modules {
		if err := os.WriteFile(filepath.Join(work, "lib", name+".py"), []byte(src), 0o644); err != nil {
			return nil, err
		}
	}
	results := make([]Result, len(programs))
	overlay := map[string]string{}
	const pkgDir = "internal/aot/gentest/progrun/zz"
	put := func(name, src string) error {
		file := filepath.Join(work, "go", strings.ReplaceAll(name, "/", "_"))
		overlay[filepath.Join(opts.Root, pkgDir, name)] = file
		return os.WriteFile(file, []byte(src), 0o644)
	}
	start := time.Now()
	built := map[int]bool{} // the programs with a package
	for i, p := range programs {
		results[i].Program = p
		for _, d := range []string{"aotc", "aoti"} {
			if err := os.WriteFile(filepath.Join(work, d, p.Name+".py"), []byte(p.Src), 0o644); err != nil {
				return nil, err
			}
		}
	}
	// Each generation starts an interpreter of its own.
	sources := make([][]byte, len(programs))
	failures := make([]error, len(programs))
	var generating sync.WaitGroup
	for k := range max(1, opts.Processes) {
		generating.Go(func() {
			for i := k; i < len(programs); i += max(1, opts.Processes) {
				sources[i], failures[i] = generate(opts, work, i, &results[i])
			}
		})
	}
	generating.Wait()
	for i := range programs {
		src, err := sources[i], failures[i]
		if err != nil {
			results[i].Failure, results[i].Got = Generator, err.Error()
			continue
		}
		pkg := fmt.Sprintf("p%d", i)
		if results[i].Accepted == 0 && !bytes.Contains(src, []byte("aotCounts")) {
			continue // nothing compiled: the runs are both interpreted
		}
		if err := errors.Join(put(pkg+"/zz_generated.go", string(src)), put(pkg+"/counts.go", fmt.Sprintf(countsSource, pkg))); err != nil {
			return nil, err
		}
		built[i] = true
	}
	fmt.Fprintf(opts.Log, "generate: %.1f s for %d programs\n", time.Since(start).Seconds(), len(programs))
	binary := filepath.Join(work, "child")
	for {
		var imports, registers strings.Builder
		for i := range programs {
			if built[i] {
				fmt.Fprintf(&imports, "\t\"github.com/i2y/orochi/%s/p%d\"\n", pkgDir, i)
				fmt.Fprintf(&registers, "\tprogrun.Register(%d, p%d.Counts)\n", i, i)
			}
		}
		if err := put("main/main.go", fmt.Sprintf(mainSource, imports.String(), registers.String())); err != nil {
			return nil, err
		}
		failed, err := goBuild(opts, work, binary, pkgDir, overlay)
		if err != nil {
			return nil, err
		}
		if len(failed) == 0 {
			break
		}
		for i, text := range failed {
			delete(built, i)
			results[i].Failure, results[i].Got = GoBuild, text
		}
	}
	return &Built{opts, programs, results, binary}, nil
}

// Run runs the programs in the way of Env, Control and Embed of the options
// how, and returns a result for each, in their order.
func (b *Built) Run(how Options) ([]Result, error) {
	opts, work, programs, binary := b.opts, b.opts.Work, b.programs, b.binary
	opts.Env, opts.Control, opts.Embed = how.Env, how.Control, how.Embed
	results := slices.Clone(b.results)
	var names []string
	for _, p := range programs {
		names = append(names, p.Name)
	}
	cache := opts.Cache
	if cache == "" {
		cache = filepath.Join(work, "cache")
	}
	second := "aotc"
	if opts.Control {
		second = "aoti"
	}
	data, err := json.Marshal(manifest{Root: work, Second: second, Cache: cache, Programs: names, Env: opts.Env, Embed: opts.Embed})
	if err != nil {
		return nil, err
	}
	list := filepath.Join(work, "manifest.json")
	if err := os.WriteFile(list, data, 0o644); err != nil {
		return nil, err
	}
	start := time.Now()
	errs := make([]error, max(1, opts.Processes))
	var wg sync.WaitGroup
	for k := range errs {
		wg.Go(func() {
			for next := k; next < len(programs) && errs[k] == nil; {
				next, errs[k] = runChild(opts, work, binary, list, next, len(errs), results)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	fmt.Fprintf(opts.Log, "run: %.1f s\n", time.Since(start).Seconds())
	if opts.Python != "" {
		if err := original(opts, work, results); err != nil {
			return nil, err
		}
	}
	return results, nil
}

// generate returns the Go of program i of the directory aotc of work.
func generate(opts Options, work string, i int, r *Result) (src []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	prog, gen, err := gentest.ProgramOf(filepath.Join(work, "aotc"), r.Name+".py", filepath.Join(opts.Root, "stdlib", "lib"), opts.Every)
	if err != nil {
		return nil, err
	}
	for _, m := range prog.Modules {
		r.Functions += len(m.Report.Verdicts)
		r.Accepted += len(m.Report.Accepted())
	}
	for i := range gen {
		gen[i].Path = "aotc/" + gen[i].Path
	}
	return aot.Generate(gen, aot.GenOptions{Package: fmt.Sprintf("p%d", i), Counters: true, AllLoops: true, OnlyLoops: opts.OnlyLoops})
}

var buildFailure = regexp.MustCompile(`(?m)^# github\.com/i2y/orochi/internal/aot/gentest/progrun/zz/p(\d+)$`)

// goBuild builds the binary. When packages of programs do not compile, it
// returns what the go command says of each.
func goBuild(opts Options, work, binary, pkgDir string, overlay map[string]string) (map[int]string, error) {
	data, err := json.Marshal(map[string]any{"Replace": overlay})
	if err != nil {
		return nil, err
	}
	name := filepath.Join(work, "overlay.json")
	if err := os.WriteFile(name, data, 0o644); err != nil {
		return nil, err
	}
	start := time.Now()
	// Debug information would take time and memory, and nothing reads it.
	args := append([]string{"build", "-overlay", name, "-o", binary, "-gcflags=github.com/i2y/orochi/" + pkgDir + "/...=-dwarf=false", "-ldflags=-w"}, buildFlags()...)
	cmd := exec.Command("go", append(args, "./"+pkgDir+"/main")...)
	cmd.Dir = opts.Root
	out, err := cmd.CombinedOutput()
	fmt.Fprintf(opts.Log, "go build: %.1f s\n", time.Since(start).Seconds())
	if err == nil {
		return nil, nil
	}
	failed := map[int]string{}
	places := buildFailure.FindAllSubmatchIndex(out, -1)
	for i, m := range places {
		end := len(out)
		if i+1 < len(places) {
			end = places[i+1][0]
		}
		var index int
		fmt.Sscan(string(out[m[2]:m[3]]), &index)
		failed[index] = string(out[m[1]:end])
	}
	if len(failed) == 0 {
		return nil, fmt.Errorf("go build: %v\n%s", err, out)
	}
	return failed, nil
}

// buildFlags returns the tags and the race detector that this program was built
// with: the binary is built with them too.
func buildFlags() (flags []string) {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "-tags" || s.Key == "-race" {
				flags = append(flags, s.Key+"="+s.Value)
			}
		}
	}
	return flags
}

// runChild runs every step-th program from index first and returns the index
// of the next one to run: the binary is started again after a crash or a hang.
func runChild(opts Options, work, binary, list string, first, step int, results []Result) (int, error) {
	cmd := exec.Command(binary, list, fmt.Sprint(first), fmt.Sprint(step))
	cmd.Dir = work
	home := filepath.Join(work, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return 0, err
	}
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "PYTHONHASHSEED=0", "GOTRACEBACK=all", "TMPDIR=" + os.TempDir(),
		"PYTHONPATH=" + filepath.Join(work, "lib")}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, n: 1 << 20}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	var last childResult
	last.Index = first
	last.Phase = "start"
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		r := bufio.NewReaderSize(stdout, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) != 0 && err == nil {
				lines <- line
			}
			if err != nil {
				return
			}
		}
	}()
	timer := time.NewTimer(opts.Timeout)
	defer timer.Stop()
	hung := false
read:
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				break read
			}
			timer.Reset(opts.Timeout)
			var c childResult
			if err := json.Unmarshal(line, &c); err != nil {
				continue // the output of a program that writes to the descriptor
			}
			last = c
			if c.Phase != "done" {
				continue
			}
			r := &results[c.Index]
			r.Want, r.Entries, r.Stops, r.Runs = c.Want, c.Entries, c.Stops, c.Runs
			if m := disturbedLine.FindStringSubmatch(c.Got); m != nil {
				r.Disturbed = m[1]
				c.Got = strings.Replace(c.Got, m[0], "", 1)
			}
			if r.Failure == Same {
				r.Got = c.Got
				if (len(opts.Env) != 0 || opts.Embed != "") && strings.Contains(c.Want, "RecursionError") {
					continue // what disturbs it needs room as well
				}
				if len(opts.Env) != 0 {
					// The interpreter's traced instructions are other machine
					// code, which can take the other of two NaN operands.
					c.Got, c.Want = nanBits.ReplaceAllString(c.Got, "nan"), nanBits.ReplaceAllString(c.Want, "nan")
				}
				if c.Got != c.Want {
					r.Failure = Differs
				}
			}
		case <-timer.C:
			hung = true
			// SIGQUIT makes Go print the stacks of all goroutines.
			if cmd.Process.Signal(syscall.SIGQUIT) != nil {
				cmd.Process.Kill()
			}
			time.AfterFunc(5*time.Second, func() { cmd.Process.Kill() })
			break read
		}
	}
	if hung {
		for range lines {
		}
	}
	err = cmd.Wait()
	if last.Phase == "done" && err == nil {
		return len(results), nil
	}
	index := last.Index
	if last.Phase == "done" {
		// The process ended between two programs: what a program left
		// behind did that.
		fmt.Fprintf(opts.Log, "%s: the process ended after it\n", results[index].Name)
	}
	r := &results[index]
	r.Got = fmt.Sprintf("%v in the phase %q\n%s", err, last.Phase, stderr.String())
	switch {
	case last.Phase == "interpreted":
		r.Failure = Invalid
	case hung:
		r.Failure = Hung
	default:
		r.Failure = Crashed
	}
	return index + step, nil
}

// nanBits are the bits of a NaN, as the module rt prints a float.
var nanBits = regexp.MustCompile(`\bf[7f]ff8[0-9a-f]{12}\b`)

// disturbedLine is the line that the module disturb prints at the end.
var disturbedLine = regexp.MustCompile(`(?m)^#disturbed (.*)\n`)

// limitedWriter keeps the first n bytes.
type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if k := min(l.n, len(p)); k != 0 {
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// nans are the NaNs of the output: which of them an operation returns is the
// processor's and the compiler's choice, not CPython's.
var nans = regexp.MustCompile(`f[7f]ff[0-9a-f]{13}`)

func sameNaN(s string) string {
	return nans.ReplaceAllStringFunc(s, func(m string) string {
		if m[4:] == "0000000000000" {
			return m // an infinity
		}
		return "fnan"
	})
}

// original runs the programs that did not fail with CPython and compares.
func original(opts Options, work string, results []Result) error {
	for i := range results {
		r := &results[i]
		if r.Failure != Same {
			continue
		}
		cmd := exec.Command(opts.Python, "-s", "-S", "-B", filepath.Join(work, "aoti", r.Name+".py"))
		cmd.Env = []string{"HOME=" + work, "PATH=/usr/bin:/bin", "PYTHONHASHSEED=0", "PYTHONPATH=" + filepath.Join(work, "lib")}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Start(); err != nil {
			return err
		}
		timer := time.AfterFunc(opts.Timeout, func() { cmd.Process.Kill() })
		cmd.Wait()
		timer.Stop()
		out := output(stdout.String(), stderr.String(), cmd.ProcessState.ExitCode(), filepath.Join(work, "aoti"))
		if strings.Contains(out, "RecursionError") || strings.Contains(r.Want, "RecursionError") {
			continue // not at the same depth in every case
		}
		if sameNaN(out) != sameNaN(r.Want) {
			r.Failure, r.Got, r.Want = Original, r.Want, out
		}
	}
	return nil
}

// output is the text that is compared.
func output(stdout, stderr string, status int, dir string) string {
	return strings.ReplaceAll(fmt.Sprintf("%s-- stderr\n%s-- exit status %d\n", stdout, stderr, status), dir, "<dir>")
}

// Diff shows the first lines where got and want differ, each with the line
// before it.
func Diff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl == wl {
			continue
		}
		if i > 0 && shown == 0 {
			fmt.Fprintf(&b, "line %d: %.300s\n", i, w[min(i, len(w))-1])
		}
		at := 0 // where a long line is shown from: shortly before the difference
		for at < min(len(gl), len(wl)) && gl[at] == wl[at] {
			at++
		}
		column := at + 1
		if at = max(0, at-150); at != 0 {
			fmt.Fprintf(&b, "line %d, from column %d, differs at %d:\n", i+1, at+1, column)
		} else {
			fmt.Fprintf(&b, "line %d:\n", i+1)
		}
		fmt.Fprintf(&b, "  got:  %.300s\n  want: %.300s\n", gl[at:], wl[at:])
		if shown++; shown == 12 {
			b.WriteString("...\n")
			break
		}
	}
	return b.String()
}

// Explain describes the failure of r.
func (r *Result) Explain() string {
	switch r.Failure {
	case Same:
		return "no failure"
	case Differs, Original:
		return r.Failure + ":\n" + Diff(r.Got, r.Want)
	}
	return fmt.Sprintf("%s:\n%s", r.Failure, activeStacks(r.Got))
}

// activeStacks shortens the output of a process that Go ended: it leaves out
// the stacks of goroutines of the Go runtime that wait.
func activeStacks(s string) string {
	parts := strings.Split(s, "\n\n")
	kept := parts[:0]
	for _, p := range parts {
		if !strings.HasPrefix(p, "goroutine ") || strings.Contains(p, "github.com/i2y/orochi") || !strings.Contains(p, "gopark") {
			kept = append(kept, p)
		}
	}
	return fmt.Sprintf("%.12000s", strings.Join(kept, "\n\n"))
}
