package vm_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/vm"
)

// TestAOTFastTools turns a tool on at every look of the compiled functions:
// from there on it sees the events that it would have seen had it been on from
// the start, those of the calls that were running without frames included.
func TestAOTFastTools(t *testing.T) {
	fastCompare(t, fastStates+`
import faulthandler, tempfile

def g(k):
    for i in range(k):
        yield guarded(3 * i, 2, i) + fib(i)
def gen_sum():
    return sum(total(i) for i in range(4))
def gen_raise(k):
    return list(g(k))
add(gen_sum, lambda: ())
add(gen_raise, lambda: (3,))

def ours(frame):
    return frame.f_code.co_filename.endswith('aotfast.py')
def chain_of(frame):
    while frame is not None and frame.f_code.co_name != 'show':
        yield frame
        frame = frame.f_back
def one(frame, event, arg):
    if event == 'exception':
        arg = arg[1]
    elif event[:2] == 'c_':
        arg = arg.__name__
    return (event, entry(frame, frame.f_lineno, frame.f_lasti), repr(arg))

# Each of the tools: on(got, frame) turns it on for the calls that run in frame,
# off() turns it off.
def trace(got, frame):
    def tracer(frame, event, arg):
        frame.f_trace_opcodes = True
        if ours(frame):
            got.append(one(frame, event, arg))
        return tracer
    for f in chain_of(frame):
        f.f_trace = tracer
        f.f_trace_opcodes = True
    sys.settrace(tracer)
def profile(got, frame):
    def profiler(frame, event, arg):
        if ours(frame):
            got.append(one(frame, event, arg))
    sys.setprofile(profiler)
mon = sys.monitoring
mon.use_tool_id(3, 'aotfast')
names = [n for n in dir(mon.events) if n[0] != '_' and n not in ('NO_EVENTS', 'BRANCH', 'RERAISE')]
def monitor(got, frame):
    events = 0
    for name in names:
        def callback(code, *args, name=name):
            if code.co_filename.endswith('aotfast.py'):
                got.append((name, code.co_name, [a if isinstance(a, int) else repr(getattr(a, '__name__', a)) for a in args]))
        event = getattr(mon.events, name)
        events |= event
        mon.register_callback(3, event, callback)
    mon.set_events(3, events)
tools = (
    ('trace', trace, lambda: sys.settrace(None)),
    ('profile', profile, lambda: sys.setprofile(None)),
    ('monitoring', monitor, lambda: mon.set_events(3, 0)),
)

for name, run in runs:
    want = run()
    for tool, on, off in tools:
        full = []
        on(full, None)
        r = run()
        off()
        if r != want: print(name, tool, 'result', r)
        print(name, tool, len(full), 'events')
        bad = 0
        for n in range(1, 60):
            got, at = [], []
            def work():
                frame = sys._getframe(1)
                if snap(frame):
                    at.append(snap(frame))
                    on(got, frame)
            r = attempt(run, n, work)
            off()
            if r != want: print(name, tool, n, 'result', r)
            if not at: continue
            _aotfast.count(1)
            if got != full[len(full) - len(got):] or not got and tool != 'profile':
                bad += 1
                if bad < 3:
                    print(name, tool, n, 'events after', at[0])
                    for e in got[:5]: print('   ', e)
                    print('    in all', len(got))
        print(name, tool, bad)

# faulthandler reads the frames without their objects.
with tempfile.TemporaryFile('w+') as file:
    for name, run in runs:
        for n in range(1, 60):
            both = []
            def work():
                frame = sys._getframe(1)
                if not snap(frame): return
                lines = ['  File "%s", line %d in %s' % (f.f_code.co_filename, f.f_lineno, f.f_code.co_name) for f in chain_of(frame)]
                file.seek(0)
                file.truncate()
                faulthandler.dump_traceback(file, all_threads=False)
                file.seek(0)
                both[:] = lines, file.read().split('\n')[2:2 + len(lines)]
            attempt(run, n, work)
            if both:
                _aotfast.count(1)
                if both[0] != both[1]: print(name, n, both)
`)
	if n := fastCount.Load(); n < 400 {
		t.Errorf("%d tools came on in the middle of compiled calls", n)
	}
}

// TestAOTFastGoAPI checks that the cancellation of the Go API stops frameless
// code at any depth, that the interpreter counts the steps of a run with a
// budget, and that the calls after it are the interpreter's.
func TestAOTFastGoAPI(t *testing.T) {
	if vm.RegcheckBuild {
		t.Skip("the long traceback is not formatted in the time that Run allows, and is a plainer one")
	}
	registerFast(t)
	compiled, interpreted := fastDirs(t)
	lib := vm.AOTLibDir()
	type result struct {
		traceback, after string
		steps            int64
	}
	run := func(dir string, isCompiled bool) (results []result) {
		var out bytes.Buffer
		it, err := orochi.New(orochi.Options{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Path: []string{lib, dir}})
		if err != nil {
			t.Fatal(err)
		}
		// The callbacks of importlib for the locks of the imported modules run
		// when a collection finds these: here, and not in the calls below,
		// where an interrupt could come in one of them.
		collect := func(src string) {
			t.Helper()
			if err := it.Exec(context.Background(), src+"import gc\ngc.collect()\n"); err != nil {
				t.Fatalf("%s: %v\n%s", src, err, out.String())
			}
		}
		collect("import aotfast\nfrom aotfast import *\n")
		check := func(err, cause error, steps int64) {
			t.Helper()
			var exc *orochi.Exception
			if !errors.Is(err, cause) || !errors.As(err, &exc) || exc.Type != "KeyboardInterrupt" {
				t.Fatalf("Run returned %v, want a KeyboardInterrupt that wraps %v\n%s", err, cause, out.String())
			}
			out.Reset()
			if err := it.Exec(context.Background(), "print(fib(10), total(5), even(300), guarded(9, 3, 0))\n"); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			results = append(results, result{strings.ReplaceAll(exc.Traceback, dir, "<dir>"), out.String(), steps})
			collect("") // the text of the exception imported modules
		}
		for _, tt := range []struct {
			fn, src  string
			compiled int
		}{
			{"total", "total(10**12)", fastTotal},
			{"fib", "fib(80)", fastFib},
			{"fib", "[fib(i) for i in range(90)]", fastFib},
		} {
			fastReset()
			ctx, cancel := context.WithCancel(context.Background())
			err = it.Run(ctx, func(th *orochi.Thread) error {
				go func() {
					for deadline := time.Now().Add(30 * time.Second); isCompiled && fastEntries[tt.compiled].Load() == 0 && time.Now().Before(deadline); {
						time.Sleep(time.Millisecond)
					}
					time.Sleep(20 * time.Millisecond)
					cancel()
				}()
				return th.Exec(tt.src + "\n")
			})
			cancel()
			check(err, context.Canceled, 0)
			// The place of the interrupt differs: only the functions are compared.
			last := &results[len(results)-1]
			lines := strings.Split(last.traceback, "\n")
			for _, line := range lines[2 : len(lines)-1] {
				if strings.Contains(line, "File ") && !strings.HasSuffix(line, ", in "+tt.fn) && !strings.HasSuffix(line, ", in step") && !strings.HasSuffix(line, ", in <module>") {
					t.Errorf("%s: the traceback has %q", tt.src, line)
				}
			}
			last.traceback = lines[0]
			if isCompiled && (fastEntries[tt.compiled].Load() == 0 || fastDeopts.Load() == 0) {
				t.Errorf("%s: %d entries, %d chains stopped", tt.src, fastEntries[tt.compiled].Load(), fastDeopts.Load())
			}
		}
		for _, src := range []string{"total(10**9)", "fib(40)", "even(10**5)"} {
			var steps int64
			err = it.Run(context.Background(), func(th *orochi.Thread) error {
				th.SetMaxSteps(5_000)
				err := th.Exec("import sys\nsys.setrecursionlimit(20000)\n" + src + "\n")
				steps = th.Steps()
				return err
			})
			check(err, orochi.ErrMaxSteps, steps)
		}
		if err := it.Close(); err != nil {
			t.Fatal(err)
		}
		return results
	}
	want := run(interpreted, false)
	got := run(compiled, true)
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("run %d: %+v\nwant %+v", i, got[i], want[i])
		}
	}
}
