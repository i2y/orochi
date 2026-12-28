// Command compilebench measures orochi-compile on the programs of
// bench/compiled and on their forms without annotations in
// bench/compiled/plain: the time of each program in the interpreter, compiled
// in both forms, and in CPython, and what the generated Go costs (lines, size
// in the binary, time of the go command). It works in two steps:
//
//	go run ./scripts/compilebench -build
//	go run ./scripts/compilebench -python python3.15
//
// The first generates the Go of all programs and builds two binaries in the
// directory of -dir: orochi, the interpreter, and programs, which has the
// compiled code of every program and runs the one that OROCHI_PROGRAM names,
// as the binary of orochi-compile -o would. With -sizes it also links a binary
// of each program, for its size, and removes it. The second runs them, the
// runs of one program one after another, takes the median of each and prints a
// table. A program prints the milliseconds that its work took, and "wrong"
// before them when its result is not the expected one: any other output fails.
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	doBuild = flag.Bool("build", false, "generate and build, and run nothing")
	sizes   = flag.Bool("sizes", false, "with -build: link a binary of each program for its size")
	dir     = flag.String("dir", filepath.Join(".cache", "compilebench"), "the directory of the generated packages and the binaries, in the module")
	bench   = flag.String("bench", "bench/compiled", "the directory of the programs")
	python  = flag.String("python", "python3", "the CPython executable")
	repeats = flag.Int("n", 5, "runs of each program")
	reasons = flag.Bool("reasons", false, "also print why functions are not compiled")
	short   = flag.Bool("short", false, "print a table for readers: what each program does and its times, compiled without annotations")
	only    = flag.String("run", "", "only the programs whose names match this regular expression")
)

// about says what the programs do, for -short.
var about = map[string]string{
	"01_fib":                 "recursive Fibonacci numbers",
	"02_loop_arithmetic":     "sums of ints in a loop",
	"03_leibniz":             "a series for pi",
	"04_mandelbrot":          "the Mandelbrot set, floats in nested loops",
	"05_integrate":           "numerical integration by Simpson's rule",
	"06_collatz":             "the longest Collatz sequence",
	"07_recursion":           "tak, Ackermann, Hanoi and other recursive functions",
	"08_helpers":             "small functions called in loops",
	"09_nbody_objects":       "planets as objects of a class",
	"10_nbody_lists":         "planets as lists",
	"11_vectors":             "a vector class with operators",
	"12_raytracer":           "a ray tracer: classes, inheritance, floats",
	"13_messages":            "a simulated scheduler: objects that pass messages",
	"14_matmul":              "matrix multiplication with lists of lists",
	"15_dynamic_programming": "tables of dynamic programming",
	"16_sieve":               "prime sieves",
	"17_wordcount":           "word and letter counts of a text",
	"18_tokenizer":           "a tokenizer, character by character",
	"19_stack_machine":       "an interpreter of a stack machine",
	"20_graph_search":        "breadth-first searches in a grid",
	"21_dataclasses":         "records as data classes",
	"22_generators":          "chains of generators",
	"23_module_loops":        "loops outside of functions",
	"24_closures":            "closures, nonlocal, lambdas, eight queens",
	"25_exceptions":          "exceptions raised and caught in loops",
	"26_heap":                "a binary heap, heapsort, shortest paths",
	"27_parser":              "a recursive descent parser of JSON",
	"28_binary_trees":        "binary trees as objects, most of them short-lived",
	"29_red_black_tree":      "insertions and searches in a red-black tree",
	"30_splay_tree":          "a map as a splay tree",
	"31_linked_lists":        "merge sort and reversal of linked lists",
	"32_queues":              "queues with collections.deque",
	"33_life":                "the Game of Life, with lists and with sets of tuples",
	"34_big_ints":            "digits of pi, Fibonacci numbers, square roots of big ints",
	"35_hashes":              "FNV-1a, CRC-32, Adler-32, a random number generator",
	"36_huffman":             "Huffman codes, with heapq",
	"37_sudoku":              "a sudoku solver with bit masks",
	"38_permutations":        "reversals of all permutations of a list",
	"39_power_iteration":     "power iteration with generator expressions",
	"40_shapes":              "method calls on objects of four classes",
	"41_templates":           "an HTML template engine",
	"42_csv_records":         "parsing and adding up of CSV records",
	"43_sets":                "triangles and groups of a graph, with set operators",
	"44_grouping":            "defaultdict, Counter and sorting with keys",
}

// program is a program and what is known about its two forms.
type program struct {
	Name  string
	Forms [2]form // annotated and plain
}

type form struct {
	File      string   // the copy of the program in the directory of -dir
	Accepted  string   // compiled n of m functions
	Frameless int      // compiled functions without a frame
	Rejected  []string // the reason for each other function
	Lines     int
	CompileMS int64 // go build of the generated package
	Size      int64 // of the binary, less the size of one with an empty program
}

func main() {
	flag.Parse()
	var err error
	if *doBuild {
		err = build()
	} else {
		err = measure()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "compilebench:", err)
		os.Exit(1)
	}
}

// goBuild runs go build and returns how long it took.
func goBuild(args ...string) (time.Duration, error) {
	cmd := exec.Command("go", append([]string{"build"}, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	start := time.Now()
	err := cmd.Run()
	if err != nil {
		err = fmt.Errorf("go build %s: %v", strings.Join(args, " "), err)
	}
	return time.Since(start), err
}

const mainSource = `// Code generated by scripts/compilebench; DO NOT EDIT.
package main

import (
	"os"

	"github.com/i2y/orochi/aotrt"
	"github.com/i2y/orochi/stdlib"
%s)

func main() {
	os.Exit(aotrt.Main(stdlib.FS, os.DirFS(os.Getenv("OROCHI_PROGRAMS")), os.Getenv("OROCHI_PROGRAM")))
}
`

// writeMain writes the main package name, which registers the packages.
func writeMain(name string, packages ...string) error {
	var imports strings.Builder
	for _, p := range packages {
		fmt.Fprintf(&imports, "\t_ %q\n", "github.com/i2y/orochi/"+filepath.ToSlash(filepath.Join(*dir, p)))
	}
	out := filepath.Join(*dir, name)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "main.go"), fmt.Appendf(nil, mainSource, imports.String()), 0o644)
}

func build() error {
	files, err := filepath.Glob(filepath.Join(*bench, "*.py"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no programs in %s", *bench)
	}
	// Both binaries are built with the profile of the orochi command, as
	// orochi-compile builds.
	pgo, err := filepath.Abs("cmd/orochi/default.pgo")
	if err != nil {
		return err
	}
	pgo = "-pgo=" + pgo
	compiler := filepath.Join(*dir, "orochi-compile")
	if _, err := goBuild("-o", compiler, "./cmd/orochi-compile"); err != nil {
		return err
	}
	if _, err := goBuild(pgo, "-o", filepath.Join(*dir, "orochi"), "./cmd/orochi"); err != nil {
		return err
	}
	if err := writeMain("empty"); err != nil {
		return err
	}
	probe := filepath.Join(*dir, "probe")
	if _, err := goBuild(pgo, "-o", probe, "./"+filepath.Join(*dir, "empty")); err != nil {
		return err
	}
	defer os.Remove(probe)
	info, err := os.Stat(probe)
	if err != nil {
		return err
	}
	base := info.Size()

	sources := filepath.Join(*dir, "src")
	if err := os.MkdirAll(sources, 0o755); err != nil {
		return err
	}
	var programs []program
	var packages []string
	for _, file := range files {
		p := program{Name: strings.TrimSuffix(filepath.Base(file), ".py")}
		for i, sub := range []string{"", "plain"} {
			f := &p.Forms[i]
			pkg := "typed_" + p.Name
			if sub != "" {
				pkg = sub + "_" + p.Name
			}
			// The two forms have equal code objects, as annotations are
			// code of their own: they need files of different names in
			// one binary.
			src, err := os.ReadFile(filepath.Join(*bench, sub, filepath.Base(file)))
			if err != nil {
				return err
			}
			f.File = pkg + ".py"
			if err := os.WriteFile(filepath.Join(sources, f.File), src, 0o644); err != nil {
				return err
			}
			if err := generate(compiler, pkg, f); err != nil {
				return err
			}
			packages = append(packages, pkg)
			d, err := goBuild(pgo, "./"+filepath.Join(*dir, pkg))
			if err != nil {
				return err
			}
			f.CompileMS = d.Milliseconds()
			if *sizes {
				if err := writeMain("one", pkg); err != nil {
					return err
				}
				if _, err := goBuild(pgo, "-o", probe, "./"+filepath.Join(*dir, "one")); err != nil {
					return err
				}
				info, err := os.Stat(probe)
				if err != nil {
					return err
				}
				f.Size = info.Size() - base
			}
		}
		fmt.Fprintf(os.Stderr, "%s: %s functions, %d lines; plain: %s functions, %d lines\n", p.Name,
			p.Forms[0].Accepted, p.Forms[0].Lines, p.Forms[1].Accepted, p.Forms[1].Lines)
		programs = append(programs, p)
	}
	if err := writeMain("all", packages...); err != nil {
		return err
	}
	if _, err := goBuild(pgo, "-o", filepath.Join(*dir, "programs"), "./"+filepath.Join(*dir, "all")); err != nil {
		return err
	}
	data, err := json.MarshalIndent(programs, "", "\t")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(*dir, "programs.json"), data, 0o644)
}

var summary = regexp.MustCompile(`compiled (\d+) of the (\d+) functions`)

var (
	rejection = regexp.MustCompile(`(?m): rejected \[([^]]*)\] (?:line \d+: )?(.*)$`)
	// names are the parts of a message that name something of the program.
	names = regexp.MustCompile(`\b(global|class|method|function|local|attribute|parameter|name) \S+|\S*:\S+`)
)

// reason makes the messages of rejections equal that differ only in names.
func reason(code, message string) string {
	message = names.ReplaceAllStringFunc(message, func(m string) string {
		if word, _, ok := strings.Cut(m, " "); ok {
			return word + " …"
		}
		return "…"
	})
	return code + ": " + message
}

// writeRejected prints why functions of the annotated programs are not
// compiled, the most frequent reasons first.
func writeRejected(programs []program) {
	count, where := map[string]int{}, map[string][]string{}
	functions, accepted, frameless := 0, 0, 0
	for _, p := range programs {
		f := p.Forms[0]
		var n, m int
		fmt.Sscanf(f.Accepted, "%d/%d", &n, &m)
		accepted, functions, frameless = accepted+n, functions+m, frameless+f.Frameless
		for _, r := range f.Rejected {
			count[r]++
			if name, _, _ := strings.Cut(p.Name, "_"); !slices.Contains(where[r], name) {
				where[r] = append(where[r], name)
			}
		}
	}
	sorted := slices.SortedFunc(maps.Keys(count), func(a, b string) int {
		return cmp.Or(count[b]-count[a], strings.Compare(a, b))
	})
	fmt.Printf("\n%d of %d functions compiled, %d of them without a frame. The others:\n\n| functions | first reason | programs |\n|---:|---|---|\n", accepted, functions, frameless)
	for _, r := range sorted {
		fmt.Printf("| %d | %s | %s |\n", count[r], strings.ReplaceAll(r, "|", "\\|"), strings.Join(where[r], " "))
	}
}

// generate writes the package pkg of the program of f.
func generate(compiler, pkg string, f *form) error {
	out := filepath.Join(*dir, pkg)
	cmd := exec.Command(compiler, "-out", out, "-pkg", "p"+pkg, filepath.Join(*dir, "src", f.File))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("compiling %s: %v\n%s", f.File, err, stderr.String())
	}
	if m := summary.FindStringSubmatch(stderr.String()); m != nil {
		f.Accepted = m[1] + "/" + m[2]
	}
	report, err := exec.Command(compiler, "-report", filepath.Join(*dir, "src", f.File)).Output()
	if err != nil {
		return fmt.Errorf("the report of %s: %v", f.File, err)
	}
	f.Frameless = bytes.Count(report, []byte(": accepted, frameless "))
	for _, m := range rejection.FindAllSubmatch(report, -1) {
		f.Rejected = append(f.Rejected, reason(string(m[1]), string(m[2])))
	}
	name := filepath.Join(out, "zz_generated.go")
	src, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	f.Lines = bytes.Count(src, []byte("\n"))
	// The go command compiles the package again although its cache may have
	// it, so that the time is that of a build.
	src = fmt.Appendf(src, "\n// Built at %s.\n", time.Now().Format(time.RFC3339Nano))
	return os.WriteFile(name, src, 0o644)
}

// run runs a program once and returns the milliseconds that it printed.
func run(env []string, args ...string) (float64, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	ms, err := strconv.ParseFloat(strings.TrimSpace(stdout.String()), 64)
	if err != nil || stderr.Len() != 0 {
		return 0, fmt.Errorf("unexpected output %q %q", stdout.String(), stderr.String())
	}
	return ms, nil
}

func measure() error {
	pattern, err := regexp.Compile(*only)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(*dir, "programs.json"))
	if err != nil {
		return fmt.Errorf("%v: run with -build first", err)
	}
	var programs []program
	if err := json.Unmarshal(data, &programs); err != nil {
		return err
	}
	root, err := filepath.Abs(filepath.Join(*dir, "src"))
	if err != nil {
		return err
	}
	home, err := os.MkdirTemp("", "compilebench-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "OROCHI_PROGRAMS=" + root}
	if *short {
		fmt.Println("| program | what it does | orochi, interpreted | orochi, compiled | CPython | interpreted / compiled | CPython / compiled |\n|---|---|---:|---:|---:|---:|---:|")
	} else {
		fmt.Println("| program | orochi ms | compiled ms | plain ms | CPython ms | orochi/compiled | orochi/plain | CPython/compiled | functions | plain | frameless | plain | lines | plain | compile s | plain | KB | plain |")
		fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	}
	var differ []string // the programs whose two forms are not equally fast
	failed := false
	for _, p := range programs {
		if !pattern.MatchString(p.Name) {
			continue
		}
		file := filepath.Join(root, p.Forms[0].File)
		commands := []struct {
			env  []string
			args []string
		}{
			{env, []string{filepath.Join(*dir, "orochi"), file}},
			{append(slices.Clip(env), "OROCHI_PROGRAM="+p.Forms[0].File), []string{filepath.Join(*dir, "programs")}},
			{append(slices.Clip(env), "OROCHI_PROGRAM="+p.Forms[1].File), []string{filepath.Join(*dir, "programs")}},
			{env, []string{*python, "-I", file}},
		}
		times := make([][]float64, len(commands))
		medians := make([]float64, len(commands))
		// One run of each after the other, so that a slow moment of the
		// machine meets all of them.
		for range *repeats {
			for i, c := range commands {
				ms, err := run(c.env, c.args...)
				if err != nil {
					fmt.Fprintf(os.Stderr, "%s: %s: %v\n", p.Name, strings.Join(c.args, " "), err)
					failed = true
					continue
				}
				times[i] = append(times[i], ms)
			}
		}
		for i, t := range times {
			if len(t) != 0 {
				slices.Sort(t)
				medians[i] = (t[(len(t)-1)/2] + t[len(t)/2]) / 2
			}
		}
		a, b := p.Forms[0], p.Forms[1]
		if *short {
			_, name, _ := strings.Cut(p.Name, "_")
			name = strings.ReplaceAll(name, "_", " ")
			fmt.Printf("| %s | %s | %.1f ms | %.1f ms | %.1f ms | %.1f | %.1f |\n", name, about[p.Name],
				medians[0], medians[2], medians[3], medians[0]/medians[2], medians[3]/medians[2])
			if max(medians[1], medians[2]) > 1.05*min(medians[1], medians[2]) {
				differ = append(differ, fmt.Sprintf("%s (%.1f ms with, %.1f ms without)", name, medians[1], medians[2]))
			}
			continue
		}
		fmt.Printf("| %s | %.1f | %.1f | %.1f | %.1f | %.2f | %.2f | %.2f | %s | %s | %d | %d | %d | %d | %.1f | %.1f | %d | %d |\n",
			p.Name, medians[0], medians[1], medians[2], medians[3],
			medians[0]/medians[1], medians[0]/medians[2], medians[3]/medians[1],
			a.Accepted, b.Accepted, a.Frameless, b.Frameless, a.Lines, b.Lines, float64(a.CompileMS)/1000, float64(b.CompileMS)/1000, a.Size/1024, b.Size/1024)
	}
	if len(differ) != 0 {
		fmt.Printf("\nThe compiled programs have no annotations. With annotations these differ by more than 5%%: %s.\n", strings.Join(differ, ", "))
	}
	if *reasons {
		writeRejected(programs)
	}
	if failed {
		return fmt.Errorf("programs failed")
	}
	return nil
}
