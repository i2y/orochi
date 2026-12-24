package orochi

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests of the gate itself, without an interpreter: the rules of when a
// call starts, under many goroutines.

// TestToolGateStress runs calls of random tools, some ended by their
// contexts while they wait, and checks at every start that the rules hold:
// the limits, and no call beside a call that it conflicts with. All the
// calls must end: no call waits for ever, as after a change that the gate
// does not scan for.
func TestToolGateStress(t *testing.T) {
	for _, limit := range []int{0, 1, 3, 8} {
		t.Run(fmt.Sprint("limit ", limit), func(t *testing.T) {
			g := newToolGate(limit)
			var mu sync.Mutex
			var running []*gateCall
			var bad []string
			var done, cancelled int64
			var wg sync.WaitGroup
			const workers, calls = 16, 300
			for w := range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					rng := rand.New(rand.NewSource(int64(w) + 1))
					for range calls {
						var tool *Tool
						var keys []string
						var c *gateCall
						body := func(ctx context.Context, args string) (string, error) {
							mu.Lock()
							if limit > 0 && len(running) >= limit {
								bad = append(bad, fmt.Sprintf("%d calls run with the limit %d", len(running)+1, limit))
							}
							n := 1
							for _, r := range running {
								if c.conflicts(r) {
									bad = append(bad, fmt.Sprintf("%s%v runs beside %s%v", tool.Name, keys, r.tool, r.keys))
								}
								if r.tool == tool.Name {
									n++
								}
							}
							if tool.MaxConcurrent > 0 && n > tool.MaxConcurrent {
								bad = append(bad, fmt.Sprintf("%d calls of %s run, its limit %d", n, tool.Name, tool.MaxConcurrent))
							}
							running = append(running, c)
							mu.Unlock()
							for range rng.Intn(4) {
								runtime.Gosched()
							}
							mu.Lock()
							i := slices.Index(running, c)
							running = slices.Delete(running, i, i+1)
							mu.Unlock()
							return "", nil
						}
						keysOf := func(string) ([]string, error) { return keys, nil }
						switch rng.Intn(5) {
						case 0: // a read of every key
							tool = &Tool{Name: "read", Call: body}
						case 1: // a write of its keys, two at a time
							tool = &Tool{Name: "write", Mutating: true, MaxConcurrent: 2, Keys: keysOf, Call: body}
						case 2: // a read of its keys, three at a time
							tool = &Tool{Name: "keyed", MaxConcurrent: 3, Keys: keysOf, Call: body}
						case 3:
							tool = &Tool{Name: "keyedw", Mutating: true, Keys: keysOf, Call: body}
						default: // a read or a write of every key
							tool = &Tool{Name: "all", Mutating: rng.Intn(2) == 0, Call: body}
						}
						if tool.Keys != nil {
							for range rng.Intn(3) {
								keys = append(keys, fmt.Sprint("k", rng.Intn(4)))
							}
						}
						ctx, cancel := context.WithCancel(context.Background())
						if rng.Intn(4) == 0 {
							go func() { runtime.Gosched(); cancel() }()
						}
						ks, _ := toolKeys(tool, "")
						c = g.enter(tool, ks, ctx)
						_, err := g.run(ctx, tool, c, "")
						cancel()
						mu.Lock()
						if err != nil {
							cancelled++
						} else {
							done++
						}
						mu.Unlock()
					}
				}()
			}
			ended := make(chan struct{})
			go func() { wg.Wait(); close(ended) }()
			select {
			case <-ended:
			case <-time.After(time.Minute):
				buf := make([]byte, 1<<20)
				t.Fatalf("calls wait for ever: %d waiting\n%s", g.waits(), buf[:runtime.Stack(buf, true)])
			}
			if len(bad) != 0 {
				t.Fatalf("%d violations, the first: %s", len(bad), bad[0])
			}
			if done+cancelled != workers*calls || g.waits() != 0 || len(g.running) != 0 || len(g.byTool) != 0 {
				t.Errorf("done %d, not run %d, waiting %d, running %d, counts %v", done, cancelled, g.waits(), len(g.running), g.byTool)
			}
			if done == 0 || cancelled == 0 {
				t.Errorf("done %d, not run %d: the test does not cover both", done, cancelled)
			}
		})
	}
}

// TestToolGateOrder checks the queue in order: a call does not overtake a
// waiting call that it conflicts with, and one that does not conflict with
// the calls ahead starts at once.
func TestToolGateOrder(t *testing.T) {
	g := newToolGate(0)
	bg := context.Background()
	read := &Tool{Name: "r", Keys: func(string) ([]string, error) { return []string{"x"}, nil }}
	write := &Tool{Name: "w", Mutating: true, Keys: func(string) ([]string, error) { return []string{"x"}, nil }}
	other := &Tool{Name: "o", Mutating: true, Keys: func(string) ([]string, error) { return []string{"y"}, nil }}
	started := func(c *gateCall) bool {
		select {
		case <-c.ready:
			return true
		default:
			return false
		}
	}
	r1 := g.enter(read, []string{"x"}, bg)
	w := g.enter(write, []string{"x"}, bg)
	r2 := g.enter(read, []string{"x"}, bg)
	o := g.enter(other, []string{"y"}, bg)
	if !started(r1) || started(w) || started(r2) || !started(o) {
		t.Fatalf("started: r1 %v w %v r2 %v o %v", started(r1), started(w), started(r2), started(o))
	}
	g.leave(r1)
	if !started(w) || started(r2) {
		t.Fatalf("after r1: w %v r2 %v", started(w), started(r2))
	}
	g.leave(w)
	if !started(r2) {
		t.Fatalf("after w: r2 did not start")
	}
	// A waiting call that leaves lets the calls behind it start.
	w2 := g.enter(write, []string{"x"}, bg)
	r3 := g.enter(read, []string{"x"}, bg)
	if started(w2) || started(r3) {
		t.Fatalf("w2 %v r3 %v", started(w2), started(r3))
	}
	g.leave(w2)
	if !started(r3) {
		t.Fatalf("r3 did not start after the call ahead of it left")
	}
	g.leave(w2) // again: no effect
	g.leave(r2)
	g.leave(r3)
	g.leave(o)
	if g.waits() != 0 || len(g.running) != 0 {
		t.Errorf("waiting %d, running %d", g.waits(), len(g.running))
	}
}

// TestToolGateCancel checks cancel, passed and release: a call that waits is out of
// the queue, and the others of its event loop wait until the loop has passed, those
// of other loops and of threads not.
func TestToolGateCancel(t *testing.T) {
	bg := context.Background()
	async, plain := &Tool{Name: "a", Async: true}, &Tool{Name: "p"}
	write := &Tool{Name: "w", Async: true, Mutating: true}
	one, two := gateLoop{n: 1}, gateLoop{n: 2}
	started := func(calls ...*gateCall) string {
		s := ""
		for _, c := range calls {
			select {
			case <-c.ready:
				s += "1"
			default:
				s += "0"
			}
		}
		return s
	}
	check := func(what, want string, calls ...*gateCall) {
		t.Helper()
		if got := started(calls...); got != want {
			t.Fatalf("%s: started %s, want %s", what, got, want)
		}
	}
	g := newToolGate(1)
	a := g.enterFrom(async, nil, bg, one)
	b := g.enterFrom(async, nil, bg, one)
	c := g.enterFrom(write, nil, bg, one)
	if !g.cancel(b) || g.cancel(a) || g.waits() != 1 {
		t.Fatalf("%d calls wait", g.waits())
	}
	if err := g.wait(bg, b); err == nil {
		t.Error("the wait of a call that is cancelled does not end in an error")
	}
	g.leave(a)
	d := g.enterFrom(async, nil, bg, one)
	check("the loop has not passed", "1000", a, b, c, d)
	// A thread and another loop, though c, which is mutating, waits longer.
	p := g.enter(plain, nil, bg)
	check("a thread", "001", c, d, p)
	g.leave(p)
	o := g.enterFrom(async, nil, bg, two)
	check("another loop", "001", c, d, o)
	g.leave(o)
	g.passed(two)
	check("another loop has passed", "00", c, d)
	g.passed(one)
	check("the loop has passed", "010", b, c, d)
	g.leave(c)
	check("the next", "01", b, d)

	// The last of a loop holds nobody, and starts who waits behind it.
	w := g.enterFrom(write, nil, bg, one)
	o = g.enterFrom(async, nil, bg, two)
	g.leave(d)
	x := g.enterFrom(async, nil, bg, one)
	if g.cancel(x) {
		t.Error("the last call of a loop holds its calls")
	}
	g.leave(w)
	check("another loop", "101", w, x, o)

	// The end of the Execute.
	x, y := g.enterFrom(async, nil, bg, one), g.enterFrom(async, nil, bg, one)
	if !g.cancel(x) {
		t.Error("cancel does not hold")
	}
	g.leave(o)
	check("held", "00", x, y)
	g.release()
	check("released", "01", x, y)
	g.leave(y)
	g.passed(one)
	if g.waits() != 0 || len(g.waiting) != 0 || len(g.running) != 0 || len(g.held) != 0 {
		t.Errorf("%d waiting, %d running, %d held", len(g.waiting), len(g.running), len(g.held))
	}
}

// TestToolGateReleases checks that a call leaves the gate when its Call
// returns an error or panics, and that a wait ended by its context never
// runs the tool.
func TestToolGateReleases(t *testing.T) {
	g := newToolGate(1)
	ran := 0
	tool := &Tool{Name: "t", Call: func(ctx context.Context, args string) (string, error) {
		ran++
		switch args {
		case "fail":
			return "", errors.New("failed")
		case "panic":
			panic("boom")
		}
		return "ok", nil
	}}
	call := func(ctx context.Context, args string) (out string, err error, panicked any) {
		defer func() { panicked = recover() }()
		out, err = g.run(ctx, tool, g.enter(tool, nil, ctx), args)
		return
	}
	bg := context.Background()
	if _, err, _ := call(bg, "fail"); err == nil || err.Error() != "failed" {
		t.Errorf("error %v", err)
	}
	if _, _, p := call(bg, "panic"); p != "boom" {
		t.Errorf("panic %v", p)
	}
	if out, err, _ := call(bg, "ok"); out != "ok" || err != nil {
		t.Errorf("after an error and a panic: %q, %v (the slot was not freed)", out, err)
	}
	// A context that is done: a call that waits does not run, and one that
	// does not wait runs, as before the gate.
	ctx, cancel := context.WithCancel(bg)
	cancel()
	before := ran
	if out, err, _ := call(ctx, "ok"); out != "ok" || err != nil || ran != before+1 {
		t.Errorf("a call that does not wait: %q, %v, ran %d times", out, err, ran-before)
	}
	hold := g.enter(tool, nil, bg)
	ctx2, cancel2 := context.WithCancel(bg)
	waiter := g.enter(tool, nil, ctx2)
	cancel2()
	g.leave(hold) // the end of the call that it waits for does not start it
	before = ran
	if _, err := g.run(ctx2, tool, waiter, "ok"); err == nil || !strings.Contains(err.Error(), "was not run") || ran != before {
		t.Errorf("a call that waits: %v, ran %d times", err, ran-before)
	}
	if g.waits() != 0 {
		t.Errorf("waiting %d", g.waits())
	}
	g.leave(hold)
	if out, err, _ := call(bg, "ok"); out != "ok" || err != nil {
		t.Errorf("after a call that did not run: %q, %v", out, err)
	}
}
