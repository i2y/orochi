package orochi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// The tests of the limits on the concurrent and the conflicting tool calls
// observe the calls with channels and with the state of the gate, never
// with the time that a call takes: the tools block until the test lets them
// go, and the test waits for the state that the rules lead to (so many calls
// running, so many waiting) before it checks it.

// mkExec makes the Executor of a test, in one of the backends.
type mkExec func(t *testing.T, opts ExecOptions) *Executor

// toolLimitChild makes the Executor of the ChildProcess backend, where the
// platform has it (executor_toollim_child_unix_test.go).
var toolLimitChild mkExec

// toolLimitChildOpts makes opts those of the ChildProcess backend.
var toolLimitChildOpts func(ExecOptions) ExecOptions

// forBackends runs fn with each backend.
func forBackends(t *testing.T, fn func(t *testing.T, mk mkExec)) {
	t.Run("inprocess", func(t *testing.T) { fn(t, newTestExecutor) })
	if toolLimitChild != nil {
		t.Run("child", func(t *testing.T) { fn(t, toolLimitChild) })
	}
}

// probe is the state that the tools of a test share: they count the calls
// that run, by tool and together, and block until they are let go.
type probe struct {
	mu       sync.Mutex
	cur      map[string]int
	maxCur   map[string]int
	total    int
	maxTotal int
	log      []string // "tool:id" of the calls, in the order they started
	// release lets all the calls go when it is closed; a token, one.
	release chan struct{}
	tokens  chan struct{}
	// ignoreCtx makes the tools wait for release and tokens only.
	ignoreCtx bool
	e         *Executor // for ctl
}

func newProbe() *probe {
	return &probe{
		cur: map[string]int{}, maxCur: map[string]int{},
		release: make(chan struct{}), tokens: make(chan struct{}, 4096),
	}
}

// tool makes a tool that blocks. Its parameters are id and k. When
// keysFromK is set, its Keys is the key "k:"+k (none for an empty k), else
// it has no Keys.
func (p *probe) tool(name string, mutating, keysFromK bool, maxConcurrent int) Tool {
	tl := Tool{Name: name, Params: []string{"id", "k"}, Mutating: mutating, MaxConcurrent: maxConcurrent}
	if keysFromK {
		tl.Keys = func(args string) ([]string, error) {
			var in struct{ K string }
			if err := json.Unmarshal([]byte(args), &in); err != nil {
				return nil, err
			}
			if in.K == "" {
				return []string{}, nil
			}
			return []string{"k:" + in.K}, nil
		}
	}
	tl.Call = func(ctx context.Context, args string) (string, error) {
		var in struct{ ID string }
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", err
		}
		p.mu.Lock()
		p.cur[name]++
		p.maxCur[name] = max(p.maxCur[name], p.cur[name])
		p.total++
		p.maxTotal = max(p.maxTotal, p.total)
		p.log = append(p.log, name+":"+in.ID)
		p.mu.Unlock()
		defer func() {
			p.mu.Lock()
			p.cur[name]--
			p.total--
			p.mu.Unlock()
		}()
		var done <-chan struct{}
		if !p.ignoreCtx {
			done = ctx.Done()
		}
		select {
		case <-p.release:
			return `"ok"`, nil
		case <-p.tokens:
			return `"ok"`, nil
		case <-done:
			return "", ctx.Err()
		}
	}
	return tl
}

// ctl is a tool of the code to wait for the state of the gate: ctl(n)
// returns when n calls of the other tools have started or wait. It has no
// key and does not block, so that it takes no part in the conflicts.
func (p *probe) ctl() Tool {
	return Tool{Name: "ctl", Params: []string{"n"},
		Keys: func(string) ([]string, error) { return []string{}, nil },
		Call: func(ctx context.Context, args string) (string, error) {
			var in struct{ N int }
			if err := json.Unmarshal([]byte(args), &in); err != nil {
				return "", err
			}
			deadline := time.Now().Add(30 * time.Second)
			for {
				p.mu.Lock()
				n := len(p.log)
				p.mu.Unlock()
				if n+p.e.gate.waits() >= in.N {
					return `"ok"`, nil
				}
				if time.Now().After(deadline) || ctx.Err() != nil {
					return "", errors.New("ctl: the calls did not arrive")
				}
				time.Sleep(100 * time.Microsecond)
			}
		}}
}

// maxes returns the most calls that ran at once, together and by tool.
func (p *probe) maxes() (total int, byTool map[string]int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.maxTotal, maps.Clone(p.maxCur)
}

func (p *probe) snapshot() (running int, log []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.total, slices.Clone(p.log)
}

// waitState waits until the gate has running calls running and waiting
// calls waiting.
func (p *probe) waitState(t *testing.T, running, waiting int) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		r, _ := p.snapshot()
		w := p.e.gate.waits()
		if r == running && w == waiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("running %d and waiting %d, want %d and %d", r, w, running, waiting)
		}
		time.Sleep(100 * time.Microsecond)
	}
}

// pyHead is the code that the tests start with: go(f, *args) runs
// f(*args) in a thread, and what the code sees of a ToolError is printed.
const pyHead = `import threading, tools
ts = []
seen = []
def run(f, a):
    try:
        f(*a)
    except tools.ToolError as e:
        seen.append(str(e))
def go(f, *a):
    t = threading.Thread(target=run, args=(f, a))
    t.start()
    ts.append(t)
def join():
    for t in ts:
        t.join()
`

type execOut struct {
	res *Result
	err error
}

// goExecute runs code in the background.
func goExecute(ctx context.Context, e *Executor, code string) <-chan execOut {
	ch := make(chan execOut, 1)
	go func() {
		res, err := e.Execute(ctx, code)
		ch <- execOut{res, err}
	}()
	return ch
}

// wait waits for the Execute, for a minute at most.
func waitExecute(t *testing.T, ch <-chan execOut) *Result {
	t.Helper()
	select {
	case o := <-ch:
		if o.err != nil {
			t.Fatal(o.err)
		}
		return o.res
	case <-time.After(time.Minute):
		t.Fatal("the Execute did not end")
		return nil
	}
}

func newProbeExecutor(t *testing.T, mk mkExec, p *probe, limits Limits, tools ...Tool) *Executor {
	t.Helper()
	if limits.Timeout == 0 {
		limits.Timeout = time.Minute
	}
	e := mk(t, ExecOptions{Tools: append(tools, p.ctl()), Limits: limits})
	p.e = e
	return e
}

// TestToolLimitConcurrent checks Limits.MaxConcurrentToolCalls: 64 threads
// call a tool that blocks, and as many as the limit run at once, the others
// wait.
func TestToolLimitConcurrent(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		for _, c := range []struct {
			name        string
			limit, want int
		}{{"1", 1, 1}, {"4", 4, 4}, {"default", 0, DefaultMaxConcurrentToolCalls}, {"none", -1, 64}} {
			t.Run(c.name, func(t *testing.T) {
				p := newProbe()
				e := newProbeExecutor(t, mk, p, Limits{MaxConcurrentToolCalls: c.limit}, p.tool("blk", false, false, 0))
				done := goExecute(context.Background(), e, pyHead+`for i in range(64):
    go(tools.blk, str(i), '')
join()
`)
				p.waitState(t, c.want, 64-c.want)
				close(p.release)
				res := waitExecute(t, done)
				checkStop(t, res, StopFinished, "")
				if res.Stdout != "" {
					t.Errorf("stdout %q", res.Stdout)
				}
				most, _ := p.maxes()
				if _, log := p.snapshot(); most != c.want || len(log) != 64 || res.ToolCalls != 64 {
					t.Errorf("most calls at once %d (want %d), calls run %d, ToolCalls %d", most, c.want, len(log), res.ToolCalls)
				}
			})
		}
	})
}

// TestToolLimitPerTool checks Tool.MaxConcurrent under the global limit.
func TestToolLimitPerTool(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		p := newProbe()
		e := newProbeExecutor(t, mk, p, Limits{MaxConcurrentToolCalls: 8},
			p.tool("a", false, false, 2), p.tool("b", false, false, 3), p.tool("c", false, false, 0))
		done := goExecute(context.Background(), e, pyHead+`for i in range(10):
    go(tools.a, str(i), '')
    go(tools.b, str(i), '')
    if i < 3:
        go(tools.c, str(i), '')
join()
`)
		// a runs 2, b 3 and c 3: the 8 that the Executor allows; 15 wait.
		p.waitState(t, 8, 15)
		p.mu.Lock()
		cur := fmt.Sprint(p.cur["a"], p.cur["b"], p.cur["c"])
		p.mu.Unlock()
		if cur != "2 3 3" {
			t.Errorf("running a, b, c: %s", cur)
		}
		close(p.release)
		res := waitExecute(t, done)
		checkStop(t, res, StopFinished, "")
		if most, by := p.maxes(); by["a"] != 2 || by["b"] != 3 || by["c"] != 3 || most != 8 {
			t.Errorf("most at once: a %d b %d c %d, together %d", by["a"], by["b"], by["c"], most)
		}
	})
}

// TestToolLimitPerToolUnderGlobal checks that a tool's own limit does not
// hold the calls of other tools back, and that a global limit lower than
// the tool's own governs.
func TestToolLimitPerToolUnderGlobal(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		p := newProbe()
		e := newProbeExecutor(t, mk, p, Limits{MaxConcurrentToolCalls: 3},
			p.tool("a", false, false, 2), p.tool("b", false, false, 5))
		// The calls of a come first and fill their limit; those of b take the
		// third slot, though 4 calls of a wait ahead of them.
		done := goExecute(context.Background(), e, pyHead+`for i in range(6):
    go(tools.a, str(i), '')
    tools.ctl(i + 1)
for i in range(4):
    go(tools.b, str(i), '')
join()
`)
		p.waitState(t, 3, 7)
		p.mu.Lock()
		cur := fmt.Sprint(p.cur["a"], p.cur["b"])
		p.mu.Unlock()
		if cur != "2 1" {
			t.Errorf("running a, b: %s", cur)
		}
		close(p.release)
		checkStop(t, waitExecute(t, done), StopFinished, "")
		if most, by := p.maxes(); by["a"] != 2 || by["b"] < 1 || most != 3 {
			t.Errorf("most at once: a %d b %d, together %d", by["a"], by["b"], most)
		}
	})
}

// TestToolLimitInvalid checks the options of the limits.
func TestToolLimitInvalid(t *testing.T) {
	_, err := NewExecutor(ExecOptions{NoSandbox: true, Tools: []Tool{{Name: "t", MaxConcurrent: -1,
		Call: func(context.Context, string) (string, error) { return "", nil }}}})
	if err == nil || !strings.Contains(err.Error(), "negative MaxConcurrent") {
		t.Errorf("error %v", err)
	}
	l, err := normalizeLimits(Limits{})
	if err != nil || l.MaxConcurrentToolCalls != DefaultMaxConcurrentToolCalls || DefaultMaxConcurrentToolCalls != 16 {
		t.Errorf("default %d, %v", l.MaxConcurrentToolCalls, err)
	}
	if l, _ = normalizeLimits(Limits{MaxConcurrentToolCalls: -3}); l.MaxConcurrentToolCalls != -3 {
		t.Errorf("negative changed to %d", l.MaxConcurrentToolCalls)
	}
}

// TestToolConflicts checks Tool.Mutating and Tool.Keys: two calls are made
// at once, and overlap or not.
func TestToolConflicts(t *testing.T) {
	// r reads and w writes the key k; rn and wn have no Keys: every key.
	// An empty k is no key.
	cases := []struct {
		name         string
		a, ka, b, kb string
		overlap      bool
	}{
		{"writes of one key", "w", "x", "w", "x", false},
		{"writes of two keys", "w", "x", "w", "y", true},
		{"reads of one key", "r", "x", "r", "x", true},
		{"read and write of one key", "r", "x", "w", "x", false},
		{"write and read of one key", "w", "x", "r", "x", false},
		{"read and write of two keys", "r", "x", "w", "y", true},
		{"writes of no key", "w", "", "w", "", true},
		{"write of no key and write of a key", "w", "", "w", "x", true},
		{"write of no key and read of a key", "w", "", "r", "x", true},
		{"write of a key and read of no key", "w", "x", "r", "", true},
		{"reads of every key", "rn", "", "rn", "", true},
		{"read of every key and write of a key", "rn", "", "w", "x", false},
		{"write of a key and read of every key", "w", "x", "rn", "", false},
		{"read of every key and write of no key", "rn", "", "w", "", true},
		{"write of every key and read of a key", "wn", "", "r", "x", false},
		{"read of a key and write of every key", "r", "x", "wn", "", false},
		{"write of every key and read of no key", "wn", "", "r", "", true},
		{"read of no key and write of every key", "r", "", "wn", "", true},
		{"write of every key and read of every key", "wn", "", "rn", "", false},
		{"writes of every key", "wn", "", "wn", "", false},
		{"write of every key and write of no key", "wn", "", "w", "", true},
	}
	forBackends(t, func(t *testing.T, mk mkExec) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				p := newProbe()
				e := newProbeExecutor(t, mk, p, Limits{MaxConcurrentToolCalls: -1},
					p.tool("r", false, true, 0), p.tool("w", true, true, 0),
					p.tool("rn", false, false, 0), p.tool("wn", true, false, 0))
				done := goExecute(context.Background(), e, pyHead+fmt.Sprintf(`go(tools.%s, 'a', %q)
go(tools.%s, 'b', %q)
join()
`, c.a, c.ka, c.b, c.kb))
				if c.overlap {
					p.waitState(t, 2, 0)
				} else {
					p.waitState(t, 1, 1)
				}
				close(p.release)
				res := waitExecute(t, done)
				checkStop(t, res, StopFinished, "")
				want := 1
				if c.overlap {
					want = 2
				}
				most, _ := p.maxes()
				if _, log := p.snapshot(); most != want || len(log) != 2 {
					t.Errorf("most calls at once %d, want %d; log %v", most, want, log)
				}
			})
		}
	})
}

// TestToolConflictsManyKeys checks calls that touch several keys.
func TestToolConflictsManyKeys(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		p := newProbe()
		multi := Tool{Name: "multi", Params: []string{"id", "k"}, Mutating: true,
			Keys: func(args string) ([]string, error) {
				var in struct{ K string }
				json.Unmarshal([]byte(args), &in)
				return strings.Split(in.K, ","), nil
			}}
		inner := p.tool("multi", true, false, 0)
		multi.Call = inner.Call
		e := newProbeExecutor(t, mk, p, Limits{MaxConcurrentToolCalls: -1}, multi)
		// a and b share y; c shares nothing with them.
		done := goExecute(context.Background(), e, pyHead+`go(tools.multi, 'a', 'x,y')
go(tools.multi, 'b', 'y,z')
go(tools.multi, 'c', 'u,v')
join()
`)
		p.waitState(t, 2, 1)
		_, log := p.snapshot()
		if !slices.Contains(log, "multi:c") {
			t.Errorf("c did not run beside the one of a and b that did: %v", log)
		}
		close(p.release)
		checkStop(t, waitExecute(t, done), StopFinished, "")
		if most, _ := p.maxes(); most != 2 {
			t.Errorf("most calls at once %d", most)
		}
	})
}

// TestToolQueueOrder checks that a write queued behind running reads starts
// before the reads that were queued after it: the reads do not starve it.
func TestToolQueueOrder(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		p := newProbe()
		e := newProbeExecutor(t, mk, p, Limits{MaxConcurrentToolCalls: -1},
			p.tool("r", false, true, 0), p.tool("w", true, true, 0))
		// Two reads run, the write waits for them, a third and a fourth read
		// come after the write and wait behind it.
		done := goExecute(context.Background(), e, pyHead+`go(tools.r, 'r1', 'x')
go(tools.r, 'r2', 'x')
tools.ctl(2)
go(tools.w, 'w', 'x')
tools.ctl(3)
go(tools.r, 'r3', 'x')
tools.ctl(4)
go(tools.r, 'r4', 'x')
tools.ctl(5)
join()
`)
		p.waitState(t, 2, 3)
		if _, log := p.snapshot(); !(log[0] == "r:r1" && log[1] == "r:r2" || log[0] == "r:r2" && log[1] == "r:r1") || len(log) != 2 {
			t.Fatalf("log %v", log)
		}
		p.tokens <- struct{}{}
		p.waitState(t, 1, 3) // one read is left, the write still waits
		p.tokens <- struct{}{}
		p.waitState(t, 1, 2) // the write runs alone
		if _, log := p.snapshot(); log[2] != "w:w" || len(log) != 3 {
			t.Fatalf("log %v", log)
		}
		p.tokens <- struct{}{}
		p.waitState(t, 2, 0) // the two reads behind it run together
		close(p.release)
		checkStop(t, waitExecute(t, done), StopFinished, "")
		if _, log := p.snapshot(); len(log) != 5 || log[2] != "w:w" {
			t.Errorf("log %v", log)
		}
	})
}

// TestToolKeysError checks that an error of Keys is a ToolError of the
// code, and that the tool is not called.
func TestToolKeysError(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		var called, keyed atomic.Int64
		bad := Tool{Name: "bad", Params: []string{"k"},
			Keys: func(args string) ([]string, error) {
				keyed.Add(1)
				return nil, errors.New("keys of " + args + " failed")
			},
			Call: func(ctx context.Context, args string) (string, error) {
				called.Add(1)
				return `"ran"`, nil
			}}
		e := mk(t, ExecOptions{Tools: []Tool{bad}, Limits: Limits{Timeout: time.Minute}})
		res := execute(t, e, `import tools
try:
    tools.bad('v')
except tools.ToolError as e:
    print('caught', e)
tools.bad('w')`)
		checkStop(t, res, StopException, "tools.ToolError")
		if want := `caught keys of {"k": "v"} failed` + "\n"; res.Stdout != want {
			t.Errorf("stdout %q, want %q", res.Stdout, want)
		}
		if res.Exception.Message != `keys of {"k": "w"} failed` {
			t.Errorf("exception %q", res.Exception.Message)
		}
		if called.Load() != 0 || keyed.Load() != 2 {
			t.Errorf("Call ran %d times, Keys %d", called.Load(), keyed.Load())
		}
		// The failed calls hold no slot of the gate.
		if e.gate.waits() != 0 {
			t.Errorf("waits %d", e.gate.waits())
		}
	})
}

// TestToolWaitEndedByExecute checks the calls that wait at the gate when the
// Execute ends, by its time limit or by the cancellation of its context:
// the tool is not called, the code gets a ToolError, and the Result says
// why it stopped.
func TestToolWaitEndedByExecute(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		for _, mode := range []string{"timeout", "cancel"} {
			t.Run(mode, func(t *testing.T) {
				p := newProbe()
				limits := Limits{MaxConcurrentToolCalls: 1}
				if mode == "timeout" {
					limits.Timeout = 2 * time.Second
				}
				e := newProbeExecutor(t, mk, p, limits, p.tool("blk", false, false, 0))
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				// One call holds the slot, and two wait.
				done := goExecute(ctx, e, pyHead+`go(tools.blk, 'a', '')
go(tools.blk, 'b', '')
go(tools.blk, 'c', '')
threading.Event().wait()  # until the limit or the cancellation interrupts it
`)
				p.waitState(t, 1, 2)
				if mode == "cancel" {
					cancel()
				}
				res := waitExecute(t, done)
				if mode == "cancel" {
					checkStop(t, res, StopCancelled, "")
				} else {
					checkStop(t, res, StopTime, "")
				}
				if _, log := p.snapshot(); len(log) != 1 {
					t.Errorf("%d calls ran, want 1: %v", len(log), log)
				}
				// The threads have ended when the next Execute joins them.
				res = execute(t, e, "join()\n'\\n'.join(seen)")
				checkStop(t, res, StopFinished, "")
				if n := strings.Count(res.Value, "tool blk was not run: the Execute ended"); n != 2 {
					t.Errorf("%d ToolErrors of calls not run, want 2\nseen: %s", n, res.Value)
				}
				if p.e.gate.waits() != 0 {
					t.Errorf("waits %d", p.e.gate.waits())
				}
				// The session goes on, with the slot free.
				p.tokens <- struct{}{}
				res = execute(t, e, "tools.blk('d', '')")
				checkStop(t, res, StopFinished, "")
			})
		}
	})
}

// TestToolOutlivesExecute checks that the calls that outlive their Execute
// hold their slots until they return: the calls of the next Execute wait for
// them, under the limit of the Executor and under the limit of a tool.
func TestToolOutlivesExecute(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		for _, mode := range []string{"global", "tool"} {
			t.Run(mode, func(t *testing.T) {
				p := newProbe()
				p.ignoreCtx = true
				limits, own := Limits{MaxConcurrentToolCalls: 3, Timeout: time.Minute}, 0
				if mode == "tool" {
					limits.MaxConcurrentToolCalls, own = -1, 2
				}
				e := newProbeExecutor(t, mk, p, limits, p.tool("blk", false, false, own))
				// The first Execute starts two threads whose calls run, and ends.
				res := execute(t, e, pyHead+`go(tools.blk, 'slow1', '')
go(tools.blk, 'slow2', '')
tools.ctl(2)
`)
				checkStop(t, res, StopFinished, "")
				p.waitState(t, 2, 0)
				// The second Execute has room for one call under the limit of the
				// Executor, and none under the limit of the tool.
				done := goExecute(context.Background(), e, `go(tools.blk, 'next1', '')
go(tools.blk, 'next2', '')
join()
`)
				if mode == "global" {
					p.waitState(t, 3, 1)
				} else {
					p.waitState(t, 2, 2)
				}
				want := 2
				if mode == "global" {
					want = 3
				}
				if _, log := p.snapshot(); len(log) != want {
					t.Fatalf("log %v: a call ran with the slots taken", log)
				}
				p.tokens <- struct{}{} // one call of the first Execute returns
				if mode == "global" {
					p.waitState(t, 3, 0)
				} else {
					p.waitState(t, 2, 1)
					p.tokens <- struct{}{}
					p.waitState(t, 2, 0)
				}
				close(p.release)
				checkStop(t, waitExecute(t, done), StopFinished, "")
				if most, _ := p.maxes(); most != 3 && mode == "global" || most != 2 && mode == "tool" {
					t.Errorf("most calls at once %d", most)
				}
			})
		}
	})
}

// TestToolLimitRunCode checks that RunCode has the limits through its
// Executor. The tool counts its calls: the arrival of the others at the gate
// is seen by their Keys.
func TestToolLimitRunCode(t *testing.T) {
	run := func(t *testing.T, child bool) {
		p := newProbe()
		var arrived atomic.Int64
		tool := p.tool("blk", false, false, 0)
		tool.Keys = func(string) ([]string, error) { arrived.Add(1); return nil, nil }
		opts := ExecOptions{Stdlib: stdlib.FS, Tools: []Tool{tool}, Limits: Limits{MaxConcurrentToolCalls: 2, Timeout: time.Minute}}
		if child {
			opts = toolLimitChildOpts(opts)
		} else if runtime.GOOS == "windows" {
			opts.NoSandbox = true
		}
		done := make(chan execOut, 1)
		go func() {
			res, err := RunCode(context.Background(), pyHead+`for i in range(8):
    go(tools.blk, str(i), '')
join()
`, opts)
			done <- execOut{res, err}
		}()
		// All 8 have reached the gate, and 2 run.
		deadline := time.Now().Add(time.Minute)
		for r, _ := p.snapshot(); arrived.Load() < 8 || r != 2; r, _ = p.snapshot() {
			if time.Now().After(deadline) {
				t.Fatalf("%d calls arrived, %d run", arrived.Load(), r)
			}
			time.Sleep(100 * time.Microsecond)
		}
		close(p.release)
		res := waitExecute(t, done)
		checkStop(t, res, StopFinished, "")
		if most, _ := p.maxes(); most != 2 {
			t.Errorf("most calls at once %d", most)
		}
		if _, log := p.snapshot(); len(log) != 8 {
			t.Errorf("calls run %d", len(log))
		}
	}
	t.Run("inprocess", func(t *testing.T) { run(t, false) })
	if toolLimitChildOpts != nil {
		t.Run("child", func(t *testing.T) { run(t, true) })
	}
}
