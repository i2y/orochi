// Command aotscan gives real packages to orochi-compile and says for which of
// them it crashes, does not end, or writes Go that does not compile:
//
//	go run ./scripts/aotscan [-vet] [-build] [-only name,name] folder...
//
// It runs in the directory of orochi's module. A folder is one of installed
// packages, such as a site-packages; nothing is downloaded, and no code of a
// package runs, since orochi-compile only reads it. Each package is a program
// of its own, whose main module imports all of its modules; what it imports
// from other packages is left to the interpreter, unless -together makes one
// program of all packages of a folder.
//
// It prints a line for each package: its modules, how many functions are
// compiled, the size of the generated Go, and hashes of the report and of the
// Go. The lines are the same for each run of one compiler, so diff compares
// two of them (-compiler). The time and memory of each step, and the whole
// text of a failure, go to the standard error stream. A step that takes too
// much time or memory gets SIGQUIT: the stacks in its text say what it was
// doing. The exit status is 1 if a step failed for a package.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	compiler = flag.String("compiler", "", "the orochi-compile to test (default: it is built from this module)")
	vet      = flag.Bool("vet", false, "check the types of the generated Go with go vet, which is much cheaper than -build")
	memory   = flag.Int("memory", 4000, "the memory in MB that orochi-compile may take")
	build    = flag.Bool("build", false, "build the generated Go too, which takes the most time and memory")
	only     = flag.String("only", "", "only the packages with these names, separated by commas")
	together = flag.Bool("together", false, "make one program of all packages of a folder")
	timeout  = flag.Duration("timeout", 5*time.Minute, "the time that a step may take")
)

func main() {
	flag.Parse()
	if flag.NArg() == 0 {
		fatal(errors.New("no folder of packages is given"))
	}
	work, err := os.MkdirTemp("", "aotscan-")
	if err != nil {
		fatal(err)
	}
	failed, err := scan(work, flag.Args())
	os.RemoveAll(work)
	if err != nil {
		fatal(err)
	}
	if failed != 0 {
		fmt.Printf("%d packages failed\n", failed)
		os.Exit(1)
	}
}

func scan(work string, folders []string) (failed int, err error) {
	binary := *compiler
	if binary == "" {
		binary = filepath.Join(work, "orochi-compile")
		if out, err := exec.Command("go", "build", "-o", binary, "./cmd/orochi-compile").CombinedOutput(); err != nil {
			return 0, fmt.Errorf("go build ./cmd/orochi-compile: %v\n%s", err, out)
		}
	}
	for _, folder := range folders {
		packages, err := packagesOf(folder)
		if err != nil {
			return failed, err
		}
		if *only != "" {
			names := strings.Split(*only, ",")
			packages = slices.DeleteFunc(packages, func(name string) bool { return !slices.Contains(names, strings.TrimSuffix(name, ".py")) })
		}
		programs := map[string][]string{}
		var order []string
		for _, name := range packages {
			program := strings.TrimSuffix(name, ".py")
			if *together {
				program = filepath.Base(folder)
			}
			if programs[program] == nil {
				order = append(order, program)
			}
			programs[program] = append(programs[program], name)
		}
		for _, program := range order {
			dir := filepath.Join(work, "program")
			line, err := check(binary, dir, folder, programs[program])
			if err != nil {
				failed++
				message, _, _ := strings.Cut(err.Error(), "\n")
				line = "FAILED: " + message
				fmt.Fprintf(os.Stderr, "%s: %v\n", program, err)
			}
			fmt.Printf("%s: %s\n", program, line)
			if err := os.RemoveAll(dir); err != nil {
				return failed, err
			}
		}
	}
	return failed, nil
}

// packagesOf returns the packages and the modules at the top of a folder.
func packagesOf(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() && identifier.MatchString(name) && name != "__pycache__" && hasPython(filepath.Join(folder, name)) ||
			!e.IsDir() && strings.HasSuffix(name, ".py") && identifier.MatchString(strings.TrimSuffix(name, ".py")) {
			names = append(names, name)
		}
	}
	return names, nil
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func hasPython(dir string) bool {
	found := false
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".py") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

var (
	compiled = regexp.MustCompile(`compiled (\d+) of the (\d+) functions of the (\d+) modules`)
	crash    = regexp.MustCompile(`(?m)^(panic|fatal error|runtime error|SIGQUIT)`)
)

// check makes a program of the packages in dir and runs the steps. It returns
// what to print of them.
func check(binary, dir, folder string, packages []string) (string, error) {
	root := filepath.Join(dir, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	modules, err := copyModules(root, folder, packages)
	if err != nil {
		return "", err
	}
	entry := filepath.Join(root, "aotscan_main.py")
	if err := os.WriteFile(entry, []byte("import "+strings.Join(modules, "\nimport ")+"\n"), 0o644); err != nil {
		return "", err
	}
	compile := func(args ...string) (string, error) {
		out, err := step(*memory, binary, args...)
		if err != nil {
			return "", fmt.Errorf("orochi-compile %s: %w", args[0], err)
		}
		return out, nil
	}
	report, err := compile("-report", entry)
	if err != nil {
		return "", err
	}
	// The report names the files by their paths.
	report = strings.ReplaceAll(report, root, "")
	line := fmt.Sprintf("%d modules, report %s", len(modules), hash([]byte(report)))
	generated := filepath.Join(dir, "generated")
	out, err := compile("-out", generated, "-pkg", "generated", entry)
	if err != nil {
		return "", err
	}
	if m := compiled.FindStringSubmatch(out); m != nil {
		line += fmt.Sprintf(", %s of %s functions compiled", m[1], m[2])
	}
	files, err := filepath.Glob(filepath.Join(generated, "*.go"))
	if err != nil {
		return "", err
	}
	// The package is a part of this module for go vet and go build only.
	const place = "scripts/aotscan/testdata/generated"
	overlay := map[string]string{}
	var all []byte
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		// A comment has the command line, and so the path of dir.
		all = append(all, bytes.ReplaceAll(src, []byte(dir), nil)...)
		target, err := filepath.Abs(filepath.Join(filepath.FromSlash(place), filepath.Base(file)))
		if err != nil {
			return "", err
		}
		overlay[target] = file
	}
	line += fmt.Sprintf(", %d KB of Go %s", len(all)>>10, hash(all))
	data, err := json.Marshal(map[string]any{"Replace": overlay})
	if err != nil {
		return "", err
	}
	name := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(name, data, 0o644); err != nil {
		return "", err
	}
	if *vet {
		if _, err := step(0, "go", "vet", "-unreachable=false", "-overlay", name, "./"+place); err != nil {
			return "", fmt.Errorf("go vet of the generated package: %w", err)
		}
		line += ", vet ok"
	}
	if *build {
		if _, err := step(0, "go", "build", "-overlay", name, "./"+place); err != nil {
			return "", fmt.Errorf("go build of the generated package: %w", err)
		}
		line += ", built"
	}
	return line, nil
}

func hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data))[:12] }

// copyModules copies the Python files of the packages to root and returns the
// names of their modules.
func copyModules(root, folder string, packages []string) ([]string, error) {
	var modules []string
	for _, p := range packages {
		err := filepath.WalkDir(filepath.Join(folder, p), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if !identifier.MatchString(d.Name()) || d.Name() == "__pycache__" {
					return fs.SkipDir // no package has such a name
				}
				return nil
			}
			name, ok := strings.CutSuffix(d.Name(), ".py")
			if !ok || name == "__main__" || !identifier.MatchString(name) || !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(folder, path)
			if err != nil {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			target := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(target, src, 0o644); err != nil {
				return err
			}
			parts := strings.Split(filepath.ToSlash(strings.TrimSuffix(rel, ".py")), "/")
			if name == "__init__" {
				parts = parts[:len(parts)-1]
			}
			if !slices.ContainsFunc(parts, func(part string) bool { return keywords[part] }) {
				modules = append(modules, strings.Join(parts, "."))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return modules, nil
}

// keywords are the names that an import statement cannot have.
var keywords = map[string]bool{"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true, "async": true, "await": true,
	"break": true, "class": true, "continue": true, "def": true, "del": true, "elif": true, "else": true, "except": true, "finally": true, "for": true,
	"from": true, "global": true, "if": true, "import": true, "in": true, "is": true, "lambda": true, "nonlocal": true, "not": true, "or": true,
	"pass": true, "raise": true, "return": true, "try": true, "while": true, "with": true, "yield": true}

// step runs a command, which may take so many MB if that is not 0. One that
// takes more, or too long, gets SIGQUIT, so that a Go program says where it is.
func step(most int, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeoutCause(context.Background(), *timeout, fmt.Errorf("it did not end in %v", *timeout))
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGQUIT) }
	cmd.WaitDelay = 10 * time.Second
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return "", err
	}
	ended, watched := make(chan struct{}), make(chan int)
	go func() {
		peak := 0
		defer func() { watched <- peak }()
		for {
			select {
			case <-ended:
				return
			case <-time.After(200 * time.Millisecond):
				// In KB; nothing where there is no ps.
				out, _ := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(cmd.Process.Pid)).Output()
				n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
				peak = max(peak, n>>10)
				if most != 0 && n>>10 > most {
					stop(fmt.Errorf("it took more than %d MB", most))
				}
			}
		}
	}()
	err := cmd.Wait()
	close(ended)
	peak := <-watched
	fmt.Fprintf(os.Stderr, "  %s %s: %.1f s", filepath.Base(name), args[0], time.Since(start).Seconds())
	if peak != 0 && most != 0 {
		fmt.Fprintf(os.Stderr, ", %d MB", peak)
	}
	fmt.Fprintln(os.Stderr)
	text := stdout.String() + stderr.String()
	switch cause := context.Cause(ctx); {
	case cause != nil:
		return "", fmt.Errorf("%v\n%s", cause, first(stderr.String(), 200))
	case err != nil || crash.MatchString(stderr.String()):
		return "", fmt.Errorf("%s (%v)\n%s", reason(text), err, first(text, 200))
	}
	return text, nil
}

// reason returns the line that says why a command failed: the first one of a
// crash, or the last one.
func reason(text string) string {
	lines := strings.Split(strings.TrimSpace(first(text, 1000)), "\n")
	if crash.MatchString(text) {
		return lines[0]
	}
	return lines[len(lines)-1]
}

// first returns the first lines of s, from the message of a crash on if there
// is one.
func first(s string, n int) string {
	if at := crash.FindStringIndex(s); at != nil {
		s = s[at[0]:]
	}
	lines := strings.SplitAfterN(s, "\n", n+1)
	return strings.TrimRight(strings.Join(lines[:min(n, len(lines))], ""), "\n")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "aotscan:", err)
	os.Exit(2)
}
