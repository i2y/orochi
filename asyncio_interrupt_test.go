package orochi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// asyncioParts is what the programs of these tests share. A part runs one thing. It counts
// when it begins and when it has ended, after an await in its finally block. So it has only
// ended when the event loop went on with it after an interrupt.
const asyncioParts = `
import asyncio, json, random, types
turns, began, ended, cut = 0, [], [], []

async def part(run, *args):
    began.append(1)
    try: await run(*args)
    finally:
        try: await asyncio.sleep(0)
        finally: ended.append(1)

async def waits():
    await asyncio.sleep(3600)

async def ends_soon():
    began.append(1)
    try: await waits()
    finally: ended.append(1)

async def ends_late():
    began.append(1)
    try: await waits()
    finally:
        try:
            for i in range(3): await asyncio.sleep(0)
        except KeyboardInterrupt:
            cut.append(1)
            raise
        finally: ended.append(1)

async def counts():
    for i in range(10 ** 6): pass

async def fails():
    await asyncio.sleep(0)
    raise ValueError

async def numbers(n):
    began.append(1)
    try:
        for i in range(n):
            await asyncio.sleep(0)
            yield i
    finally:
        try: await asyncio.sleep(0)
        finally: ended.append(1)

async def puts(q):
    while True: await q.put(1)

async def sets(event):
    while True:
        event.set()
        await asyncio.sleep(0)

async def holds(lock):
    async with lock: await asyncio.sleep(0)

def answer(future):
    if not future.done(): future.set_result(1)

@types.coroutine
def spins(): # for so many turns of the loop, without a step of its own
    yield from [None] * 10 ** 5

def left():
    # The interrupt is raised once in the handlers, unless one of them swallows it.
    global turns
    n = len(began) - len(ended) + max(len(cut) - 1, 0), turns
    began.clear(); ended.clear(); cut.clear()
    turns = 0
    return n
`

// asyncioPrograms are what a program does in one turn of its loop, after a first line that
// it does before the loop.
var asyncioPrograms = map[string][2]string{
	"sleep":         {"", "await asyncio.sleep(0)"},
	"call":          {"loop = asyncio.get_running_loop()", "future = loop.create_future(); loop.call_soon(answer, future); await future"},
	"gather":        {"", "await asyncio.gather(part(asyncio.sleep, 0), part(asyncio.sleep, 0))"},
	"group":         {"", "async with asyncio.TaskGroup() as g: g.create_task(part(asyncio.sleep, 0)); g.create_task(part(asyncio.sleep, 0))"},
	"failing_group": {"", "try:\n    async with asyncio.TaskGroup() as g: g.create_task(part(fails)); g.create_task(part(waits))\nexcept* ValueError: pass"},
	"queue":         {"q = asyncio.Queue(1); task = asyncio.create_task(part(puts, q))", "await q.get()"},
	"event":         {"event = asyncio.Event(); task = asyncio.create_task(part(sets, event))", "await event.wait(); event.clear()"},
	"lock":          {"lock = asyncio.Lock()", "await asyncio.gather(part(holds, lock), part(holds, lock))"},
	"wait_for":      {"", "await asyncio.wait_for(part(asyncio.sleep, 0), 3600)"},
	"timeout":       {"", "try:\n    async with asyncio.timeout(0): await part(waits)\nexcept TimeoutError: pass"},
	"cancel":        {"", "task = asyncio.create_task(part(waits)); await asyncio.sleep(0); task.cancel(); await asyncio.wait([task])"},
	"shield":        {"", "await asyncio.shield(part(asyncio.sleep, 0))"},
	"as_completed":  {"", "for future in asyncio.as_completed([part(asyncio.sleep, 0), part(asyncio.sleep, 0)]): await future"},
	"generator":     {"", "async for i in numbers(2): pass"},
	"thread":        {"", "await asyncio.to_thread(int)"},
	"tool":          {"import tools", "await tools.later(1)"},
	"tools":         {"import tools", "await asyncio.gather(tools.later(1), tools.later(2), tools.later(3))"},
}

// asyncioProgram returns the code of body, which runs in the event loop of a top-level
// await, or in that of asyncio.run() when run is set.
func asyncioProgram(body string, run bool) string {
	indent := func(s string) string { return "    " + strings.ReplaceAll(s, "\n", "\n    ") }
	code := "began.append(1)\ntry:\n" + indent(body) + "\nfinally:\n    try: await asyncio.sleep(0)\n    finally: ended.append(1)"
	if run {
		return "async def main():\n    global turns\n" + indent(code) + "\nasyncio.run(main())"
	}
	return code
}

// An asyncioInterrupter runs programs of asyncio in one session, and interrupts them with
// their step budget: that is at the same place whatever the machine does.
type asyncioInterrupter struct {
	*testing.T
	e *Executor
	// over is how many steps at most a program made after its budget, the handlers of
	// the interrupt included.
	over int64
}

// interruptGrace is the grace of the handlers in these tests. Nothing waits for its end,
// unless a task was lost.
const interruptGrace = time.Minute

func newAsyncioInterrupter(t *testing.T) *asyncioInterrupter {
	echo := func(ctx context.Context, args string) (string, error) { return args, nil }
	i := &asyncioInterrupter{T: t, e: newTestExecutor(t, ExecOptions{
		Limits: Limits{MaxToolCalls: 1 << 30, Timeout: time.Hour}, CancelGrace: interruptGrace,
		Tools: []Tool{{Name: "later", Params: []string{"x"}, Async: true, Call: echo}},
	})}
	checkStop(t, execute(t, i.e, asyncioParts+"await asyncio.sleep(0)"), StopFinished, "")
	// The callbacks of weak references that the imports left, which have a budget of the
	// same size, run here.
	checkStop(t, execute(t, i.e, "import gc; gc.collect()"), StopFinished, "")
	checkStop(t, execute(t, i.e, "for i in range(10): left()"), StopFinished, "")
	return i
}

// at runs code with a budget of steps, which ends it unless the code comes to its end
// before that: then the handlers of the interrupt run, and not much else. It returns the
// turns that the loop of the program has begun.
func (i *asyncioInterrupter) at(code string, steps int64) (turns int, finished bool) {
	i.Helper()
	i.e.limits.MaxSteps = steps
	res := execute(i.T, i.e, code)
	if res.Stop != StopSteps && res.Stop != StopFinished || res.Stderr != "" || res.Duration >= interruptGrace || res.Steps > steps+10_000 {
		i.Fatalf("a budget of %d steps:\n%s", steps, resultJSON(res))
	}
	i.over = max(i.over, res.Steps-steps)
	i.e.limits.MaxSteps = 1 << 40
	after := execute(i.T, i.e, "left()")
	var left int
	if n, _ := fmt.Sscanf(after.Value, "(%d, %d)", &left, &turns); n != 2 || left != 0 || after.Stderr != "" {
		i.Fatalf("a budget of %d steps ended the code with\n%s\nand left %d parts without their end:\n%s", steps, resultJSON(res), left, resultJSON(after))
	}
	return turns, res.Stop == StopFinished
}

// TestInterruptInAsyncio interrupts programs of asyncio at each step of one turn of their
// loops. Wherever that is, every coroutine runs its finally block, whose await returns, and
// nothing waits for the end of the grace.
func TestInterruptInAsyncio(t *testing.T) {
	for name, program := range asyncioPrograms {
		for _, run := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/run=%v", name, run), func(t *testing.T) {
				t.Parallel()
				i := newAsyncioInterrupter(t)
				code := asyncioProgram(program[0]+"\nwhile True:\n    turns += 1\n    "+strings.ReplaceAll(program[1], "\n", "\n    "), run)
				if turns, _ := i.at(code, 4000); turns < 4 {
					t.Fatalf("%d turns in 4000 steps", turns)
				}
				// first returns the step at which turn n begins. It can differ by some steps
				// where a tool or another thread decides when the event loop goes on.
				first := func(n int) int64 {
					low, high := int64(1), int64(4000)
					for low < high {
						if turns, _ := i.at(code, (low+high)/2); turns < n {
							low = (low+high)/2 + 1
						} else {
							high = (low + high) / 2
						}
					}
					return low
				}
				start := first(2)
				end := max(first(3), start+10)
				for steps := start; steps < end; steps++ {
					i.at(code, steps)
				}
				t.Logf("%d places from step %d on", end-start, start)
			})
		}
	}
}

// TestInterruptBesideAsyncio interrupts what does not belong to the work of asyncio. The
// interrupt comes there at once.
func TestInterruptBesideAsyncio(t *testing.T) {
	for name, body := range map[string]string{
		// The code waits, and the loop always has something to do: between two turns.
		"turns": "await spins()",
		// A function of the standard library that the loop calls: in the function.
		"callback": "asyncio.get_running_loop().call_soon(json.decoder.py_scanstring, r'\\n' * 10 ** 5 + '\"', 0)\nawait spins()",
		// The program itself, called by the loop, and by asyncio where it makes a task.
		"program": "await asyncio.sleep(0); await counts()",
		"eager":   "asyncio.get_running_loop().set_task_factory(asyncio.eager_task_factory)\nawait asyncio.create_task(counts())",
	} {
		for _, run := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/run=%v", name, run), func(t *testing.T) {
				t.Parallel()
				i := newAsyncioInterrupter(t)
				code := asyncioProgram(body, run)
				for steps := int64(1000); steps < 1100; steps++ {
					i.at(code, steps)
				}
				if t.Logf("at most %d steps after the budget", i.over); i.over > 1000 {
					t.Error("the interrupt waited")
				}
			})
		}
	}
}

// TestInterruptAsyncioEnds interrupts programs from the first step of an event loop to its
// last: while it is made, and while it ends.
func TestInterruptAsyncioEnds(t *testing.T) {
	for _, c := range []struct {
		name, body string
		run        bool
	}{
		{"await", "await asyncio.sleep(0)", false},
		{"run", "await asyncio.sleep(0)", true},
		// Tasks and a generator that the end of the loop ends. asyncio.run() gives up what
		// is left when it is interrupted there, after one turn of the loop.
		{"left", "for i in range(3): asyncio.create_task(ends_late())\ngenerator = numbers(2)\nawait anext(generator)\nawait asyncio.to_thread(int)", false},
		{"left_run", "for i in range(3): asyncio.create_task(ends_soon())\nawait asyncio.sleep(0)", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			i := newAsyncioInterrupter(t)
			code, steps := asyncioProgram(c.body, c.run), int64(1)
			for finished := false; !finished; steps++ {
				_, finished = i.at(code, steps)
			}
			t.Logf("%d places", steps-2)
		})
	}
}

// TestInterruptAsyncioStarts interrupts a session while it makes its first event loop. The
// code does not begin then, and later code is told nothing of that.
func TestInterruptAsyncioStarts(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{CancelGrace: interruptGrace})
	checkStop(t, execute(t, e, "import asyncio, gc; gc.collect()"), StopFinished, "")
	for began := false; !began; {
		e.limits.MaxSteps++
		checkStop(t, execute(t, e, "began = True\nawait asyncio.sleep(0)"), StopSteps, "KeyboardInterrupt")
		steps := e.limits.MaxSteps
		e.limits.MaxSteps = 0
		res := execute(t, e, "gc.collect(); gc.collect(); 'began' in globals()")
		if res.Stop != StopFinished || res.Stderr != "" {
			t.Errorf("after a budget of %d steps:\n%s", steps, resultJSON(res))
		}
		e.limits.MaxSteps, began = steps, res.Value == "True"
	}
	t.Logf("%d steps", e.limits.MaxSteps)
}

// TestInterruptAsyncioImport interrupts the import of asyncio, which takes longer than most
// programs: it comes there at once.
func TestInterruptAsyncioImport(t *testing.T) {
	steps := func(limit int64) *Result {
		return execute(t, newTestExecutor(t, ExecOptions{Limits: Limits{MaxSteps: limit}, CancelGrace: interruptGrace}), "import asyncio")
	}
	whole := steps(1 << 40)
	checkStop(t, whole, StopFinished, "")
	for part := int64(1); part < 8; part++ {
		limit := whole.Steps * part / 8
		if res := steps(limit); res.Stop != StopSteps || res.Steps > limit+whole.Steps/16 {
			t.Errorf("a budget of %d steps, where the import takes %d:\n%s", limit, whole.Steps, resultJSON(res))
		}
	}
	t.Logf("%d steps", whole.Steps)
}

// TestInterruptAsyncioCut checks that the end of the grace cuts an event loop off, and
// code that gives itself out as that of asyncio, and that event loops run in the next
// Execute: also when a panic of a tool ended the last one, which the host recovered.
func TestInterruptAsyncioCut(t *testing.T) {
	var cancel context.CancelFunc
	e := newTestExecutor(t, ExecOptions{CancelGrace: time.Millisecond, Tools: []Tool{
		// With the error, the interrupt is raised at the call.
		{Name: "stop", Call: func(context.Context, string) (string, error) { cancel(); return "", errors.New("stopped") }},
		{Name: "panics", Call: func(context.Context, string) (string, error) { panic("wrong") }},
	}})
	checkStop(t, execute(t, e, `
import asyncio, time, tools

async def cut():
    try: tools.stop()
    finally: time.sleep(3600)    # until the grace has ended

async def panics():
    tools.panics()

def forged():
    exec('try: tools.stop()\nexcept BaseException: pass\nwhile True: pass', {'__name__': 'asyncio.events', 'tools': tools})
`), StopFinished, "")
	for _, code := range []string{"asyncio.run(cut())", "await cut()", "forged()", "asyncio.run(panics())", "await panics()"} {
		func() {
			defer func() {
				if v := recover(); (v != nil) != strings.Contains(code, "panics") {
					t.Errorf("%s: the panic %v", code, v)
				}
			}()
			var ctx context.Context
			ctx, cancel = context.WithCancel(context.Background())
			res, err := e.Execute(ctx, code)
			if err != nil {
				t.Fatal(err)
			}
			checkStop(t, res, StopCancelled, "KeyboardInterrupt")
		}()
		for _, next := range []string{"asyncio.run(asyncio.sleep(0, 42))", "await asyncio.sleep(0, 42)"} {
			if res := execute(t, e, next); res.Value != "42" || res.Stderr != "" {
				t.Errorf("%s after %s:\n%s", next, code, resultJSON(res))
			}
		}
	}
}

// TestExecutorAwaitInterruptedTasks interrupts one task among others, or the event loop
// while all tasks wait: the handlers of each task run to their end. The main task, which
// waits for the others, gets the interrupt too. A task that handles the interrupt is not
// cancelled as well, unless that is how what the main task waits for ends its tasks.
func TestExecutorAwaitInterruptedTasks(t *testing.T) {
	var cancel context.CancelFunc
	e := newTestExecutor(t, ExecOptions{CancelGrace: interruptGrace, Tools: []Tool{
		// With the error, the interrupt is raised at the call.
		{Name: "stop", Call: func(context.Context, string) (string, error) { cancel(); return "", errors.New("stopped") }},
	}})
	checkStop(t, execute(t, e, `
import asyncio, tools
async def cleans():
    try:
        for i in range(5): await asyncio.sleep(0)
        whole.append(1)
    finally: ended.append(1)
async def waits():
    try: await asyncio.sleep(3600)
    finally: await cleans()
async def stops():
    try:
        await asyncio.sleep(0)
        tools.stop()
    finally: await cleans()
async def loop_stops():
    asyncio.get_running_loop().call_soon(tools.stop)
    await waits()
async def busy():
    try:
        await asyncio.sleep(0)
        for i in range(100): pass
    finally: await cleans()
async def stop(): tools.stop()
async def again(t):
    try: await t
    except KeyboardInterrupt as exc: e = exc
    try: await waits()
    except asyncio.CancelledError: whole.append(2)
    raise e
await asyncio.sleep(0)`), StopFinished, "")
	run := func(works, code string) *Result {
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		res, err := e.Execute(ctx, "ended, whole, works = [], [], "+works+"\ntry:\n    "+strings.ReplaceAll(code, "\n", "\n    ")+
			"\nexcept BaseException as e: print(type(e).__name__, len(ended))")
		if err != nil {
			t.Fatal(err)
		}
		if res.Duration >= interruptGrace {
			t.Errorf("%s in %s: the handlers did not end:\n%s", works, code, resultJSON(res))
		}
		return res
	}
	// How many of the tasks have ended when the code gets the interrupt, and how many end
	// without being cancelled in their handlers.
	type count struct{ ended, whole int }
	for _, c := range []struct {
		name, code  string
		stops, loop count // when one of them stops, or the loop
	}{
		{"tasks", "for x in works: asyncio.create_task(x)\nawait asyncio.sleep(3600)", count{0, 5}, count{0, 5}},
		{"gather", "await asyncio.gather(*works)", count{1, 4}, count{5, 5}},
		{"the end of a group", "async with asyncio.TaskGroup() as g:\n    for x in works: g.create_task(x)", count{5, 5}, count{5, 5}},
		{"a group", "async with asyncio.TaskGroup() as g:\n    for x in works: g.create_task(x)\n    await asyncio.sleep(3600)", count{5, 4}, count{5, 5}},
		{"two groups", "async with asyncio.TaskGroup() as g, asyncio.TaskGroup() as h:\n    for x in works: g.create_task(x); g, h = h, g", count{5, 5}, count{5, 5}},
	} {
		for stops, want := range map[string]count{"stops": c.stops, "loop_stops": c.loop} {
			res := run("[f() for f in (waits, waits, "+stops+", waits, waits)]", c.code)
			if res.Stop != StopCancelled || res.Stdout != fmt.Sprintf("KeyboardInterrupt %d\n", want.ended) || res.Stderr != "" {
				t.Errorf("%s, %s: want %+v\n%s", c.name, stops, want, resultJSON(res))
			}
			// The traceback has the place in the task, or else the one where the code waits.
			tb := res.Exception.Traceback
			if inTask := strings.Contains(tb, "in stops") && strings.Count(tb, "  File ") == 1; inTask != (stops == "stops") || strings.Contains(tb, "run_forever") {
				t.Errorf("%s, %s: the traceback:\n%s", c.name, stops, tb)
			}
			if res := execute(t, e, "len(ended), len(whole)"); res.Value != fmt.Sprintf("(5, %d)", want.whole) || res.Stderr != "" {
				t.Errorf("%s, %s: all ended, and whole: want %+v\n%s", c.name, stops, want, resultJSON(res))
			}
		}
	}

	// Another task raises the same interrupt once the code has ended with it: the traceback
	// stays that of the code.
	res := run("[t := asyncio.create_task(stop()), asyncio.create_task(again(t))]", "await t")
	if tb := res.Exception.Traceback; res.Stop != StopCancelled || res.Stdout != "KeyboardInterrupt 0\n" || res.Stderr != "" || !strings.Contains(tb, "in stop\n") || strings.Contains(tb, "in again") {
		t.Errorf("a task that raises the interrupt again:\n%s", resultJSON(res))
	}
	if res := execute(t, e, "whole"); res.Value != "[1, 2]" || res.Stderr != "" {
		t.Errorf("a task that raises the interrupt again: its handlers:\n%s", resultJSON(res))
	}

	// The code itself, without other tasks.
	for _, stops := range []string{"stops", "loop_stops"} {
		if res := run("[]", "await "+stops+"()"); res.Stop != StopCancelled || res.Stdout != "KeyboardInterrupt 1\n" || res.Stderr != "" {
			t.Errorf("the code, %s:\n%s", stops, resultJSON(res))
		}
		if res := execute(t, e, "len(whole)"); res.Value != "1" || res.Stderr != "" {
			t.Errorf("the code, %s: its handlers:\n%s", stops, resultJSON(res))
		}
	}

	// A task that ends the loop with the interrupt or an exit while the end of the code waits
	// for the tasks that it has cancelled: the others end too, and their errors are reported.
	checkStop(t, execute(t, e, `
async def fails():
    try: await asyncio.sleep(3600)
    finally:
        await cleans(); await cleans()
        raise ValueError('mine')
async def exits():
    try: await asyncio.sleep(3600)
    finally: raise SystemExit(3)`), StopFinished, "")
	for _, c := range []struct {
		works, code string
		stop        StopReason
	}{
		{"[fails(), stops()]", "await asyncio.sleep(3600)", StopCancelled},
		{"[fails(), exits()]", "await asyncio.sleep(0)", StopExit},
	} {
		res := run(c.works, "for x in works: asyncio.create_task(x)\n"+c.code)
		if res.Stop != c.stop || strings.Count(res.Stderr, "ValueError: mine") != 1 || !strings.Contains(res.Stderr, "unhandled exception during asyncio.run() shutdown") {
			t.Errorf("%s: want the error of fails():\n%s", c.works, resultJSON(res))
		}
	}

	// Many tasks get the interrupt in one turn of the loop, and each ends with it in another.
	res = run("[stops(), *(busy() for i in range(3000))]", "async with asyncio.TaskGroup() as g:\n    for x in works: g.create_task(x)")
	if res.Stop != StopCancelled || res.Stdout != "KeyboardInterrupt 3001\n" || res.Stderr != "" {
		t.Errorf("many tasks:\n%s", resultJSON(res))
	}
	if res := execute(t, e, "len(whole)"); res.Value != "3001" || res.Stderr != "" {
		t.Errorf("many tasks: all ended:\n%s", resultJSON(res))
	}
}
