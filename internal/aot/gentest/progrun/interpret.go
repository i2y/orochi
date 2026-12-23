package progrun

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// address is what the repr of a function or of an object without one of its
// own ends with.
var address = regexp.MustCompile(` at 0x[0-9a-f]+`)

// interpret runs each program with each of opts.Interpreters, a process for
// each, and compares what they print with what the first one prints. It
// compiles nothing. Want is the output of the first, Got that of the first one
// that differs from it, and Differ names all that do.
func interpret(programs []Program, opts Options) ([]Result, error) {
	pythons := opts.Interpreters
	lib := filepath.Join(opts.Work, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		return nil, err
	}
	for name, src := range opts.Modules {
		if err := os.WriteFile(filepath.Join(lib, name+".py"), []byte(src), 0o644); err != nil {
			return nil, err
		}
	}
	if opts.Timeout == 0 {
		opts.Timeout = 20 * time.Second
	}
	run := func(python, file string) (out string, hung bool) {
		ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, python, "-s", "-S", "-B", file)
		cmd.Env = []string{"HOME=" + opts.Work, "PATH=/usr/bin:/bin", "PYTHONHASHSEED=0", "PYTHONPATH=" + lib, "TMPDIR=" + os.TempDir()}
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGKILL) }
		var b bytes.Buffer
		cmd.Stdout = &limitedWriter{w: &b, n: 8 << 20}
		var stderr bytes.Buffer
		cmd.Stderr = &limitedWriter{w: &stderr, n: 1 << 16}
		err := cmd.Run()
		if stderr.Len() != 0 {
			fmt.Fprintf(&b, "-- stderr\n%s", stderr.Bytes())
		}
		if err != nil {
			fmt.Fprintf(&b, "-- %v\n", err)
		}
		return address.ReplaceAllString(b.String(), " at 0x"), ctx.Err() != nil
	}
	results := make([]Result, len(programs))
	errs := make([]error, max(1, opts.Processes))
	var wg sync.WaitGroup
	for k := range errs {
		wg.Go(func() {
			for i := k; i < len(programs); i += len(errs) {
				r := &results[i]
				r.Program = programs[i]
				file := filepath.Join(opts.Work, r.Name+".py")
				if errs[k] = os.WriteFile(file, []byte(r.Src), 0o644); errs[k] != nil {
					return
				}
				var hung bool
				if r.Want, hung = run(pythons[0], file); hung {
					r.Failure, r.Got = Invalid, "it hung in "+pythons[0]
					continue
				}
				var differ []string
				for _, python := range pythons[1:] {
					got, hung := run(python, file)
					if got == r.Want && !hung {
						continue
					}
					differ = append(differ, python)
					if len(differ) > 1 {
						continue
					}
					if r.Failure = Original; hung {
						r.Failure = Hung
					}
					r.Got = got
				}
				r.Differ = strings.Join(differ, ", ")
				os.Remove(file)
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return results, nil
}

// Embedded runs programs one after the other in this process, whose programs
// are not compiled, in a mode of Options.Embed other than Steps: Want is the
// output of an interpreter that nothing disturbs. A program that does not end
// in opts.Timeout ends the test, since nothing can stop it: its result is the
// last one.
func Embedded(mode string, programs []Program, opts Options) ([]Result, error) {
	lib := filepath.Join(opts.Work, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		return nil, err
	}
	for name, src := range opts.Modules {
		if err := os.WriteFile(filepath.Join(lib, name+".py"), []byte(src), 0o644); err != nil {
			return nil, err
		}
	}
	defer os.Setenv("PYTHONPATH", os.Getenv("PYTHONPATH"))
	os.Setenv("PYTHONPATH", lib)
	var results []Result
	for _, p := range programs {
		r := Result{Program: p}
		if err := os.WriteFile(filepath.Join(opts.Work, p.Name+".py"), []byte(p.Src), 0o644); err != nil {
			return nil, err
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			r.Want = embed(mode, opts.Work, p.Name, opts.Cache, false)
			r.Got = embed(mode, opts.Work, p.Name, opts.Cache, true)
		}()
		select {
		case <-done:
		case <-time.After(opts.Timeout):
			stacks := make([]byte, 1<<20)
			stacks = stacks[:runtime.Stack(stacks, true)]
			return append(results, Result{Program: p, Failure: Hung, Differ: mode, Got: string(stacks)}), nil
		}
		if got, last, ok := strings.Cut(r.Got, "#disturbed "); ok {
			r.Got, r.Disturbed = got, strings.TrimSpace(last)
		}
		r.Want, r.Got = address.ReplaceAllString(r.Want, " at 0x"), address.ReplaceAllString(r.Got, " at 0x")
		if r.Got != r.Want {
			r.Failure, r.Differ = Differs, mode
		}
		results = append(results, r)
	}
	return results, nil
}
