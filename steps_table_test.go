package orochi

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stepsProbe is the Python code that calls the run of a program and says where a
// budget has stopped it: the frames of the traceback with the line, the
// instruction and the variables of each. It says so before its handler ends, which
// raises the interrupt again.
const stepsProbe = `
def probe(run, n):
    global out
    try:
        run(n)
        out = 'end'
    except KeyboardInterrupt as e:
        tb = e.__traceback__.tb_next
        frames = []
        while tb:
            f = tb.tb_frame
            values = [f'{k}={v!r}' if type(v) in (int, bool, str, type(None)) else f'{k}:{type(v).__name__}' for k, v in sorted(f.f_locals.items())]
            frames.append(f'{f.f_code.co_name} {tb.tb_lineno} {tb.tb_lasti} ' + ' '.join(values))
            tb = tb.tb_next
        out = f'{len(frames)} frames, ' + ' > '.join(frames[:2] + frames[2:][-2:])
`

// stepsRun compiles src anew, calls run(warm) of it without a budget when warm is
// not 0, and then probe(run, n) with a budget. It returns the steps that the probe
// took and what it said.
func stepsRun(t *testing.T, it *testInterpreter, src string, warm, n int, budget int64) (steps int64, where string) {
	t.Helper()
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec(src + "\nout = 'nowhere'\n"); err != nil {
			return err
		}
		if warm != 0 {
			if err := th.Exec(fmt.Sprintf("run(%d)", warm)); err != nil {
				return err
			}
		}
		before := th.Steps()
		th.SetMaxSteps(budget)
		err := th.Exec(fmt.Sprintf("probe(run, %d)", n))
		steps = th.Steps() - before
		return err
	})
	if err != nil && !errors.Is(err, ErrMaxSteps) {
		t.Fatal(err)
	}
	return steps, evalString(t, it, "out")
}

// TestMaxStepsTable checks the steps of the programs of testdata/steps against
// those of v0.13.0 (table.txt there), so that no quick way to run an instruction
// loses or adds one: of 3 turns and 3000 turns of new code, of 3000 turns of code
// that ran without a budget before, and the places where budgets of less than
// that stop the program. The places of match are those since the registers of a
// match statement are packed: the same lines and variables, but co_code has no
// POP_TOP and LOAD_FAST after the STORE_FAST_LOAD_FAST of a captured name any more,
// as in CPython, so the jump at the end of the case is at 140, not at 144.
func TestMaxStepsTable(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "steps", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	want := make(map[string]string)
	for _, line := range strings.Split(read("table.txt"), "\n") {
		if name, rest, ok := strings.Cut(line, ": "); ok {
			want[name] = rest
		}
	}
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = time.Minute })
	defer closeTestInterpreter(t, it)
	// The start leaves dead objects whose callbacks are Python code (the locks of
	// importlib's modules), and the first Run that a budget stops leaves more: its
	// traceback imports some seventy modules. They have a budget of the same size,
	// of which the smallest ones are not enough for them: they run now, not when Go
	// finds the objects.
	if err := it.Exec(context.Background(), stepsProbe); err != nil {
		t.Fatal(err)
	}
	stepsRun(t, it, "def run(n):\n    while True: pass\n", 0, 0, 1000)
	if err := it.Exec(context.Background(), "import gc\ngc.collect()\n"); err != nil {
		t.Fatal(err)
	}
	const all = 1 << 40
	for _, program := range strings.Split(read("programs.txt"), "\n## ")[1:] {
		name, src, _ := strings.Cut(program, "\n")
		name, _, countsOnly := strings.Cut(name, " (counts only)")
		t.Run(name, func(t *testing.T) {
			cold, _ := stepsRun(t, it, src, 0, 3, all)
			hot, end := stepsRun(t, it, src, 0, 3000, all)
			if end != "end" {
				t.Errorf("the program stopped: %s", end)
			}
			warm, _ := stepsRun(t, it, src, 3000, 3000, all)
			got := fmt.Sprintf("%d %d %d", cold, hot, warm)
			if !countsOnly {
				_, half := stepsRun(t, it, src, 0, 3000, hot/2)
				// The places of 30 budgets, for code that is new and code that is hot.
				total, _ := stepsRun(t, it, src, 0, 300, all)
				places := sha256.New()
				for i := range int64(30) {
					budget := 2 + i*(total-2)/30
					_, where := stepsRun(t, it, src, 0, 300, budget)
					fmt.Fprintln(places, budget, where)
					_, where = stepsRun(t, it, src, 300, 300, budget)
					fmt.Fprintln(places, budget, where)
				}
				got += fmt.Sprintf(" %x %s", places.Sum(nil)[:6], half)
			}
			if got = strings.TrimSpace(got); got != want[name] {
				t.Errorf("the steps of 3 turns, of 3000 and of 3000 more, and where budgets stop it:\ngot  %s: %s\nwant %s: %s", name, got, name, want[name])
			}
		})
	}
}

// stepsHost returns an interpreter with a module stepshost, whose budget(n)
// sets the budget of the Run and whose steps() are those that it has taken.
func stepsHost(t *testing.T) *testInterpreter {
	budget := Func("budget", func(th *Thread, args Args) (Object, error) {
		var n int64
		if err := args.Unpack("budget", &n); err != nil {
			return Object{}, err
		}
		th.SetMaxSteps(n)
		return th.NewInt(th.Steps()), nil
	})
	steps := Func("steps", func(th *Thread, args Args) (Object, error) { return th.NewInt(th.Steps()), nil })
	return startTestInterpreter(t, func(o *Options) {
		o.CancelGrace = time.Minute
		o.Modules = []*Module{NewModule("stepshost", Members{"budget": budget, "steps": steps})}
	})
}

// stepsMixed is hot code with the entries of frames that have quick ways: turn(i)
// calls functions of several kinds, makes objects and goes through generators and
// coroutines.
const stepsMixed = `
from stepshost import budget, steps
def plain(a): return a
def default(a, b=1): return a
def make(a):
    def f(b): return a
    return f
closure = make(1)
class C:
    def __init__(self, a): self.a = a
    def m(self): return self.a
    def __iter__(self):
        yield 1
        yield from (2, 3)
class D(C):
    def __init__(self, a): super().__init__(a)
async def inner(a): return a
async def outer(a): return await inner(a)
def turn(i):
    x = plain(i) + default(i) + default(i, b=2) + closure(i) + make(i)(1) + C(i).m() + D(i).m()
    for y in C(i): x += y
    try: outer(i).send(None)
    except StopIteration as e: x += e.value
    return x + sum([plain(j) for j in (1, 2)])
`

// TestMaxStepsHotChanges has a budget that comes and goes in hot code, between two
// turns and inside a frame.
func TestMaxStepsHotChanges(t *testing.T) {
	it := stepsHost(t)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), stepsMixed+`
def change(i):
    if i % 7 == 3: budget(1 << 40)
    if i % 7 == 6: budget(0)
    return plain(i)
def items(n):
    for i in range(n):
        change(i)
        yield i
out = []
for n in 5, 2000:
    before = steps()
    for i in range(n):
        turn(i)
        change(i)
        turn(i)
    budget(0)
    out.append(steps() - before)
    before = steps()
    for i in items(n): turn(i)
    budget(0)
    out.append(steps() - before)
`); err != nil {
		t.Fatal(err)
	}
	if got, want := evalString(t, it, "str(out)"), "[77, 57, 43682, 24852]"; got != want {
		t.Errorf("the steps with a budget that comes and goes: %s, want %s", got, want)
	}
}

// TestMaxStepsHotThreads runs the same hot code in the thread of a Run with a
// budget and in one that has none, which take turns: the Run takes the steps that
// it takes alone.
func TestMaxStepsHotThreads(t *testing.T) {
	it := stepsHost(t)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), stepsMixed+`
import sys, threading
sys.setswitchinterval(0.0005)
def count(n):
    before = steps()
    for i in range(n): turn(i)
    return steps() - before
budget(1 << 40)
alone = count(3000)
turns, stop = 0, False
def other():
    global turns
    while not stop:
        turn(turns)
        turns += 1
t = threading.Thread(target=other)
t.start()
while turns < 100: pass
together = [count(3000) for i in range(3)]
seen, stop = turns, True
t.join()
`); err != nil {
		t.Fatal(err)
	}
	if got, want := evalString(t, it, "f'{alone} {together} {seen > 100}'"), "75000 [75000, 75000, 75000] True"; got != want {
		t.Errorf("the steps alone and next to another thread: %s, want %s", got, want)
	}
}

// TestMaxStepsTwoInterpreters runs hot code in two interpreters at the same time,
// one with a budget for each Run and one without: the first stops where it stops
// alone, and the other counts nothing and never stops. A Run without a budget
// after one that has run out counts nothing either.
func TestMaxStepsTwoInterpreters(t *testing.T) {
	limited, free := stepsHost(t), stepsHost(t)
	defer closeTestInterpreter(t, limited)
	defer closeTestInterpreter(t, free)
	src := stepsMixed + stepsProbe + "def run(n):\n    for i in range(n): turn(i)\n"
	for _, it := range []*testInterpreter{limited, free} {
		if err := it.Exec(context.Background(), src+"run(200)"); err != nil {
			t.Fatal(err)
		}
	}
	// places runs the program with 60 budgets, with a Run without one in between.
	places := func() (places []string) {
		for budget := int64(5000); budget < 5060; budget++ {
			err := limited.Run(context.Background(), func(th *Thread) error {
				th.SetMaxSteps(budget)
				return th.Exec("probe(run, 3000)")
			})
			if !errors.Is(err, ErrMaxSteps) {
				t.Fatalf("a budget of %d: the error is %v", budget, err)
			}
			places = append(places, evalString(t, limited, "out"))
			if err := limited.Run(context.Background(), func(th *Thread) error {
				err := th.Exec("run(20)")
				if n := th.Steps(); n != 0 {
					t.Errorf("a Run without a budget after one with a budget took %d steps", n)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		return places
	}
	alone := places()
	var stop atomic.Bool
	running := make(chan struct{}) // closed when free begins its second Run
	done := make(chan error, 1)
	go func() {
		var err error
		for turn := 1; err == nil && !stop.Load(); turn++ {
			if turn == 2 {
				close(running)
			}
			err = free.Run(context.Background(), func(th *Thread) error {
				err := th.Exec("run(500)")
				if n := th.Steps(); n != 0 {
					t.Errorf("the interpreter without a budget took %d steps", n)
				}
				return err
			})
		}
		done <- err
	}()
	select {
	case <-running:
	case err := <-done:
		t.Fatalf("the interpreter without a budget: %v", err)
	}
	together := places()
	stop.Store(true)
	if err := <-done; err != nil {
		t.Errorf("the interpreter without a budget: %v", err)
	}
	if !slices.Equal(together, alone) {
		t.Errorf("the places next to another interpreter:\n%s\nwant\n%s", strings.Join(together, "\n"), strings.Join(alone, "\n"))
	}
	if got, want := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(alone, "\n"))))[:16], "a0eb07abeca9e55b"; got != want {
		t.Errorf("the places have the digest %s, want %s:\n%s", got, want, strings.Join(alone, "\n"))
	}
}
