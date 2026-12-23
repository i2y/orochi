package progrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// The ways in which a program that embeds orochi runs a program
// (Options.Embed). Each one compares the output of the compiled run with that
// of an interpreted one.
const (
	// Parallel runs the program in several interpreters at the same time,
	// while Go collects garbage all the time.
	Parallel = "parallel"
	// Steps gives the run a step budget in the middle, which stops both runs
	// after the same number of steps.
	Steps = "steps"
	// Cancel cancels the run in the middle. The output so far has to be the
	// interpreter's, Run has to return soon, and the same interpreter has to
	// run the whole program after that.
	Cancel = "cancel"
	// Memory sets a memory limit in the middle that the process is already
	// over, and then checks what Cancel checks.
	Memory = "memory"
)

// EmbedModes are the modes of Options.Embed.
var EmbedModes = []string{Parallel, Steps, Cancel, Memory}

// at are the places of a program, in lines of its output, where the modes
// act.
var at = []int{0, 1, 3, 10, 40, 200}

// An embedded is an interpreter that runs programs of a directory. The module
// rt calls emitted before each line that it writes.
type embedded struct {
	it             *orochi.Interpreter
	dir            string
	stdout, stderr bytes.Buffer
	lines          int
	emitted        func(t *orochi.Thread, line int)
}

func newEmbedded(dir, cache string) *embedded {
	e := &embedded{dir: dir}
	var path []string
	if p := os.Getenv("PYTHONPATH"); p != "" {
		path = filepath.SplitList(p)
	}
	hook := orochi.NewModule("_hook", orochi.Members{
		"emitted": orochi.Func("emitted", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			line := e.lines
			e.lines++
			if e.emitted != nil {
				e.emitted(t, line)
			}
			return orochi.None, nil
		}),
	})
	it, err := orochi.New(orochi.Options{
		Stdin: strings.NewReader(""), Stdout: &e.stdout, Stderr: &e.stderr,
		Env: []string{"PYTHONHASHSEED=0"}, Path: path, Stdlib: stdlib.FS, StdlibCacheDir: cache,
		Modules: []*orochi.Module{hook},
	})
	if err != nil {
		panic(err)
	}
	e.it = it
	return e
}

// run runs a program, as the module __main__ that it empties first, and
// returns its output and Run's error.
func (e *embedded) run(ctx context.Context, name string) (string, error) {
	if err := e.it.Exec(context.Background(), clear); err != nil {
		panic(fmt.Sprintf("the interpreter is not usable any more: %v", err))
	}
	e.stdout.Reset()
	e.stderr.Reset()
	e.lines = 0
	err := e.it.RunFile(ctx, filepath.Join(e.dir, name+".py"))
	return address.ReplaceAllString(e.stdout.String(), " at 0x"), err
}

// An interrupted program may leave what watches it.
const clear = `
import sys
sys.settrace(None)
sys.setprofile(None)
for tool in range(6):
    if sys.monitoring.get_tool(tool) is not None:
        sys.monitoring.free_tool_id(tool)
sys.setswitchinterval(0.005)
sys.unraisablehook = sys.__unraisablehook__
sys.modules.pop("rt", None)
for name in list(globals()):
    if not name.startswith("__"):
        del globals()[name]
del name
import gc
gc.collect()
del gc
`

func (e *embedded) text(out string, err error) string {
	return address.ReplaceAllString(strings.ReplaceAll(out+"-- error\n"+traceback(err), e.dir, "<dir>"), " at 0x")
}

func traceback(err error) string {
	var exc *orochi.Exception
	switch {
	case err == nil:
		return ""
	case errors.As(err, &exc) && exc.Traceback != "":
		return exc.Traceback
	}
	return err.Error() + "\n"
}

// embed runs a program in a mode. compiled says which of the two runs this
// is.
func embed(mode, dir, name, cache string, compiled bool) string {
	switch mode {
	case Parallel:
		return parallel(dir, name, cache, compiled)
	case Steps:
		return steps(dir, name, cache)
	case Cancel, Memory:
		return interrupted(mode, dir, name, cache, compiled)
	}
	panic("no such mode: " + mode)
}

func whole(dir, name, cache string) string {
	e := newEmbedded(dir, cache)
	defer e.it.Close()
	return e.text(e.run(context.Background(), name))
}

func parallel(dir, name, cache string, compiled bool) string {
	if !compiled {
		return whole(dir, name, cache)
	}
	var outputs [4]string
	var wg sync.WaitGroup
	for i := range outputs {
		wg.Go(func() { outputs[i] = whole(dir, name, cache) })
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
			}
		}
	}()
	wg.Wait()
	close(stop)
	<-stopped
	for i, out := range outputs[1:] {
		if out != outputs[0] {
			return fmt.Sprintf("interpreter %d differs from interpreter 0:\n%s", i+1, Diff(out, outputs[0]))
		}
	}
	return outputs[0]
}

// steps runs the program with budgets of some sizes that start at some
// lines. Without a budget compiled code counts no steps, and it runs only
// before the budget starts.
func steps(dir, name, cache string) string {
	e := newEmbedded(dir, cache)
	defer e.it.Close()
	// The first traceback imports this module. A run whose steps are used up has
	// one second for its traceback, too little for that under the race detector.
	if err := e.it.Exec(context.Background(), "import traceback"); err != nil {
		panic(err)
	}
	var b strings.Builder
	b.WriteString(e.text(e.run(context.Background(), name)))
	total := e.lines
	for i, line := range at {
		if line >= total {
			break
		}
		budget := int64(1) << (3 * i)
		var thread *orochi.Thread
		var before, taken int64
		e.emitted = func(t *orochi.Thread, n int) {
			switch {
			case n == line:
				t.SetMaxSteps(budget)
				before, thread = t.Steps(), t
			case thread == t:
				taken = t.Steps() - before
			}
		}
		out, err := e.run(context.Background(), name)
		fmt.Fprintf(&b, "-- %d steps from line %d: %d at the last line, exhausted %v\n%s", budget, line, taken, errors.Is(err, orochi.ErrMaxSteps), e.text(out, err))
		e.emitted = nil
	}
	return b.String()
}

// interrupted returns the output of the whole program and, in the compiled
// run, what went wrong when it was interrupted.
func interrupted(mode, dir, name, cache string, compiled bool) string {
	e := newEmbedded(dir, cache)
	defer func() { e.it.Close() }()
	want := e.text(e.run(context.Background(), name))
	if !compiled {
		return want
	}
	total := e.lines
	var wrong strings.Builder
	runs, stopped, locked := 0, 0, 0
	for i, line := range at {
		if line >= total {
			break
		}
		ctx, cancel := context.WithCancel(context.Background())
		var since time.Time
		e.emitted = func(t *orochi.Thread, n int) {
			if n != line {
				return
			}
			since = time.Now()
			if mode == Memory {
				orochi.SetMemoryLimit(1 << 20)
				go runtime.GC()
				return
			}
			// From within the call to a while after it.
			time.AfterFunc(time.Duration(i*i*20)*time.Microsecond, cancel)
		}
		out, err := e.run(ctx, name)
		took := time.Since(since)
		orochi.SetMemoryLimit(math.MaxInt64)
		cancel()
		e.emitted = nil
		runs++
		var exc *orochi.Exception
		switch {
		case mode == Cancel && errors.Is(err, context.Canceled),
			mode == Memory && errors.As(err, &exc) && exc.Type == "MemoryError":
			stopped++
			if took > 8*time.Second {
				fmt.Fprintf(&wrong, "interrupted at line %d, it returned after %v\n", line, took)
			}
		case mode == Cancel && e.text(out, err) != want:
			fmt.Fprintf(&wrong, "interrupted at line %d, it ended with another error: %v\n", line, err)
		}
		if got, all := firstLines(out, line), firstLines(want, line); got != all {
			fmt.Fprintf(&wrong, "interrupted at line %d, the output before it differs:\n%s", line, Diff(got, all))
		}
		if mode == Memory && e.lockHeld() {
			// The MemoryError came while importlib had the import lock, and
			// nothing releases it any more: every import would wait for good.
			locked++
			e = newEmbedded(dir, cache)
			continue
		}
		if again := e.text(e.run(context.Background(), name)); again != want {
			fmt.Fprintf(&wrong, "after the interrupt at line %d, the program prints something else:\n%s", line, Diff(again, want))
		}
	}
	return want + wrong.String() + fmt.Sprintf("#disturbed interrupted=%d of %d, import lock lost %d\n", stopped, runs, locked)
}

// lockHeld says whether a thread has the import lock.
func (e *embedded) lockHeld() bool {
	e.stdout.Reset()
	if err := e.it.Exec(context.Background(), "import _imp\nprint(_imp.lock_held(), flush=True)\n"); err != nil {
		panic(err)
	}
	return e.stdout.String() == "True\n"
}

// firstLines returns the first n lines of s.
func firstLines(s string, n int) string {
	end := 0
	for range n {
		i := strings.IndexByte(s[end:], '\n')
		if i < 0 {
			return s
		}
		end += i + 1
	}
	return s[:end]
}
