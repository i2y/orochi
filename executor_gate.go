package orochi

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// The gate of an Executor's tool calls, which both backends use: it limits
// the calls that run at once (Limits.MaxConcurrentToolCalls and
// Tool.MaxConcurrent) and keeps the conflicting ones apart (Tool.Mutating and
// Tool.Keys).
//
// A call enters the gate when the code makes it, and waits in a queue, in the
// order of the calls, until it starts. After every change the queue is
// scanned in order, and a call starts when
//   - it fits the limits of the Executor and of its tool,
//   - it conflicts with no running call, and
//   - it conflicts with no call that waits ahead of it,
//
// so that a call that waits for the calls that run is not overtaken by the
// calls that conflict with it, and a mutating call is not starved by a
// stream of reads. A call that does not conflict with the calls ahead of it
// may start before them, when they wait for a limit of their tool.
//
// Code that awaits its calls can cancel many of them at once. A call that waits
// leaves the queue when its await is cancelled (cancel). A call that runs leaves
// its place when its tool returns, and until the event loop has come to all the
// tasks that the code cancelled with it, which can cancel others in turn, the
// calls of that loop that wait are held: none starts (passed ends that). The calls
// of other loops and of threads go on starting, also those that conflict with a
// call that is held.

// gateCall is a call at the gate.
type gateCall struct {
	tool     string
	max      int // Tool.MaxConcurrent, zero for none
	mutating bool
	all      bool     // Tool.Keys is nil: the call touches every key
	keys     []string // the keys that the call touches
	// ready is closed when the call starts. running says whether it has;
	// both are under toolGate.mu, or ready alone after it is closed.
	ready   chan struct{}
	running bool
	done    bool // the call has left the gate
	// stop is the context of the Execute that made the call. A call that
	// has waited does not start once stop is done: it is not run, and it
	// leaves the gate when its wait notices.
	stop   context.Context
	queued bool // the call has waited through a scan
	// over is closed when the wait of the call ends without a start
	// (endAsyncWaits), and async says that the tool is asynchronous.
	over  chan struct{}
	async bool
	loop  gateLoop
}

// gateLoop is the event loop that awaits a call of an asynchronous tool: its
// number (vm.HostFunctionDef) in the process child, or in this one.
type gateLoop struct {
	child *childSession
	n     int64
}

// touches says whether the call touches any key.
func (c *gateCall) touches() bool { return c.all || len(c.keys) != 0 }

// conflicts says whether two calls conflict: one of them is of a mutating
// tool, and they share a key.
func (c *gateCall) conflicts(o *gateCall) bool {
	if !c.mutating && !o.mutating {
		return false
	}
	switch {
	case c.all:
		return o.touches()
	case o.all:
		return c.touches()
	}
	for _, k := range c.keys {
		if slices.Contains(o.keys, k) {
			return true
		}
	}
	return false
}

// toolGate is the gate of an Executor.
type toolGate struct {
	mu      sync.Mutex
	limit   int // the calls that run at once; zero is no limit
	running []*gateCall
	waiting []*gateCall
	byTool  map[string]int // the running calls of each tool, for the tools that have a limit
	held    map[gateLoop]bool
}

func newToolGate(limit int) *toolGate {
	return &toolGate{limit: max(limit, 0), byTool: map[string]int{}}
}

// enter puts a call of tool, with the keys that Tool.Keys gave (nil, when
// the tool has no Keys, is every key), at the end of the queue. stop is the
// context of the Execute that made the call.
func (g *toolGate) enter(tool *Tool, keys []string, stop context.Context) *gateCall {
	return g.enterFrom(tool, keys, stop, gateLoop{})
}

// enterFrom is enter for a call that loop awaits.
func (g *toolGate) enterFrom(tool *Tool, keys []string, stop context.Context, loop gateLoop) *gateCall {
	c := &gateCall{
		tool: tool.Name, max: tool.MaxConcurrent, mutating: tool.Mutating,
		all: tool.Keys == nil, keys: keys,
		ready: make(chan struct{}), stop: stop,
		over: make(chan struct{}), async: tool.Async, loop: loop,
	}
	g.mu.Lock()
	g.waiting = append(g.waiting, c)
	g.scan()
	g.mu.Unlock()
	return c
}

// scan starts the calls that can start, in the order of the queue. g.mu is
// held.
func (g *toolGate) scan() {
	kept := g.waiting[:0]
	for _, c := range g.waiting {
		if c.done { // cancel
			continue
		}
		// A call that has waited, and whose Execute has ended, is not
		// started by the end of another call: its wait ends in its error.
		// A call that arrives is not held back: its tool gets the context.
		if c.queued && c.stop.Err() != nil {
			kept = append(kept, c)
			continue
		}
		if !g.isHeld(c) && g.canStart(c, kept) {
			c.running = true
			g.running = append(g.running, c)
			if c.max > 0 {
				g.byTool[c.tool]++
			}
			close(c.ready)
			continue
		}
		c.queued = true
		kept = append(kept, c)
	}
	clear(g.waiting[len(kept):])
	g.waiting = kept
}

// canStart says whether c may start, with ahead the calls that wait ahead
// of it.
func (g *toolGate) canStart(c *gateCall, ahead []*gateCall) bool {
	if g.limit > 0 && len(g.running) >= g.limit {
		return false
	}
	if c.max > 0 && g.byTool[c.tool] >= c.max {
		return false
	}
	for _, r := range g.running {
		if c.conflicts(r) {
			return false
		}
	}
	for _, w := range ahead {
		if c.conflicts(w) && !g.isHeld(w) {
			return false
		}
	}
	return true
}

// isHeld says whether c is held (cancel).
func (g *toolGate) isHeld(c *gateCall) bool {
	return len(g.held) != 0 && c.async && g.held[c.loop]
}

// cancel is called when the code has cancelled the await of c, a call of an
// asynchronous tool: if c waits, it is not run. The other calls of its event loop
// that wait are held from now on, and cancel returns true if it begins that: the
// caller calls passed once the loop has come to all that was cancelled with c.
func (g *toolGate) cancel(c *gateCall) (holds bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !c.running && !c.done {
		c.done = true // the next scan takes it out of the queue
		close(c.over)
	}
	if g.held[c.loop] {
		return false
	}
	for _, w := range g.waiting {
		if !w.done && w.async && w.loop == c.loop {
			if g.held == nil {
				g.held = map[gateLoop]bool{}
			}
			g.held[c.loop] = true
			return true
		}
	}
	g.scan()
	return false
}

// passed lets the calls of loop start again that cancel holds.
func (g *toolGate) passed(loop gateLoop) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.held[loop] {
		delete(g.held, loop)
		g.scan()
	}
}

// release lets all the calls start again that cancel holds: an Execute has ended,
// whose event loop may not have come to call passed.
func (g *toolGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.held) != 0 {
		clear(g.held)
		g.scan()
	}
}

// wait waits until c starts, or until ctx is done while c waits: then c
// leaves the gate, and wait returns the error of ctx. A call that starts
// without waiting, or at the moment that ctx is done, runs, as a call of a
// tool does when its context is done before it begins.
func (g *toolGate) wait(ctx context.Context, c *gateCall) error {
	select {
	case <-c.ready:
		return nil
	default:
	}
	select {
	case <-c.ready:
		return nil
	case <-c.over:
		return context.Canceled
	case <-ctx.Done():
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if c.running {
		return nil
	}
	if c.done { // cancel
		return ctx.Err()
	}
	c.done = true
	if i := slices.Index(g.waiting, c); i >= 0 {
		g.waiting = slices.Delete(g.waiting, i, i+1)
	}
	g.scan()
	return ctx.Err()
}

// run waits for c to start and runs the call of tool with the JSON arguments
// args; c leaves the gate when Call returns or panics. When ctx ends the
// wait, the tool is not called, and the error says so.
func (g *toolGate) run(ctx context.Context, tool *Tool, c *gateCall, args string) (string, error) {
	if g.wait(ctx, c) != nil {
		return "", errors.New(notRun(tool.Name))
	}
	defer g.leave(c)
	return tool.Call(ctx, args)
}

// endAsyncWaits ends the waits of the calls of asynchronous tools: they are not
// run. The event loop of the code calls it before it cancels the tasks that are
// left, one after the other, so that no call that waits starts in the slot of one
// that was cancelled before it.
func (g *toolGate) endAsyncWaits() {
	g.mu.Lock()
	defer g.mu.Unlock()
	kept := g.waiting[:0]
	for _, c := range g.waiting {
		if !c.async {
			kept = append(kept, c)
			continue
		}
		if !c.done { // cancel
			c.done = true
			close(c.over)
		}
	}
	clear(g.waiting[len(kept):])
	g.waiting = kept
	g.scan()
}

// toolKeys returns the keys that a call of tool with args touches.
func toolKeys(tool *Tool, args string) ([]string, error) {
	if tool.Keys == nil {
		return nil, nil
	}
	return tool.Keys(args)
}

// notRun is the text of the error of a call that did not run because the
// Execute ended while it waited at the gate.
func notRun(tool string) string {
	return "tool " + tool + " was not run: the Execute ended while the call waited for the other tool calls"
}

// leave takes c out of the gate: it ends, or it stops waiting. It may be
// called again.
func (g *toolGate) leave(c *gateCall) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c.done {
		return
	}
	c.done = true
	if c.running {
		if i := slices.Index(g.running, c); i >= 0 {
			g.running = slices.Delete(g.running, i, i+1)
		}
		if c.max > 0 {
			if g.byTool[c.tool]--; g.byTool[c.tool] == 0 {
				delete(g.byTool, c.tool)
			}
		}
	} else if i := slices.Index(g.waiting, c); i >= 0 {
		g.waiting = slices.Delete(g.waiting, i, i+1)
	}
	g.scan()
}

// waits is the number of calls that wait, for tests.
func (g *toolGate) waits() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, c := range g.waiting {
		if !c.done {
			n++
		}
	}
	return n
}
