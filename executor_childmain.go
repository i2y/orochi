package orochi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/i2y/orochi/internal/stdfds"
)

// ChildMain makes the process the child of an Executor, when the host
// started it as one (ExecOptions.Backend ChildProcess): it serves the host
// over the protocol, with the standard library stdlib for the sessions' code,
// and then exits the process. In any other process it returns at once, and
// does nothing. The orochi command calls it first in its main, and so must a
// program that ExecOptions.Command names, before it reads its flags or opens
// anything:
//
//	func main() {
//		orochi.ChildMain(stdlib.FS)
//		...
//	}
//
// modules are the modules that ExecOptions.Modules of the host can name: a
// Module has Go functions, which cannot travel to the child, so the child has
// its own. A session has those alone that its host names.
//
// ChildMain unsets the environment variable that marks the child, so that the
// subprocesses of the code do not take it for one. It then protects the
// standard descriptors as orochi --mcp does: the protocol moves to
// descriptors that the code cannot use under a sandbox and that subprocesses
// do not inherit, descriptor 1 becomes a copy of descriptor 2, whose output
// the host keeps the end of, and descriptor 0 the null device. The child
// exits when the host closes its input, after it closes its Executor.
func ChildMain(stdlib fs.FS, modules ...*Module) {
	if os.Getenv(childEnvVar) != "1" {
		return
	}
	os.Unsetenv(childEnvVar)
	// The second stage of the confinement (Linux):
	// the protocol's descriptors and the init message come from the first.
	carry, err := confineResumeCarry()
	if err != nil {
		fmt.Fprintf(os.Stderr, "orochi: child process: %v\n", err)
		os.Exit(2)
	}
	if carry != nil {
		var r childResume
		if err := json.Unmarshal(carry.Payload, &r); err != nil {
			fmt.Fprintf(os.Stderr, "orochi: child process: the state of the first stage: %v\n", err)
			os.Exit(2)
		}
		in := os.NewFile(uintptr(r.In), "protocol-stdin")
		out := os.NewFile(uintptr(r.Out), "protocol-stdout")
		os.Exit(serveChild(in, out, stdlib, modules, &r))
	}
	in, out, err := stdfds.Protect()
	if err != nil {
		fmt.Fprintf(os.Stderr, "orochi: child process: cannot protect the protocol descriptors: %v\n", err)
		os.Exit(2)
	}
	os.Exit(serveChild(in, out, stdlib, modules, nil))
}

// childResume is what the child carries through the re-execution of its
// confinement: the protocol's descriptors, the init message, and what its
// reader had read past it.
type childResume struct {
	In, Out  int
	Init     []byte
	Buffered []byte
}

// confineCarry returns the childResume of the child, for confineSelf.
func (c *childServer) confineCarry(in io.Reader, out io.Writer, initLine []byte) (*confineCarry, error) {
	fdOf := func(v any) (int, error) {
		sc, ok := v.(syscall.Conn)
		if !ok {
			return -1, errors.New("the protocol is not on descriptors")
		}
		raw, err := sc.SyscallConn()
		if err != nil {
			return -1, err
		}
		fd := -1
		if err := raw.Control(func(f uintptr) { fd = int(f) }); err != nil {
			return -1, err
		}
		return fd, nil
	}
	inFD, err := fdOf(in)
	if err != nil {
		return nil, err
	}
	outFD, err := fdOf(out)
	if err != nil {
		return nil, err
	}
	buffered, _ := c.lr.r.Peek(c.lr.r.Buffered())
	payload, err := json.Marshal(childResume{In: inFD, Out: outFD, Init: initLine, Buffered: buffered})
	if err != nil {
		return nil, err
	}
	return &confineCarry{Payload: payload, FDs: []int{inFD, outFD}, Env: []string{childEnvVar + "=1"}}, nil
}

// childServer is the child's side of the protocol.
type childServer struct {
	stdlib    fs.FS
	extra     []*Module // the modules of ChildMain
	lr        *lineReader
	e         *Executor
	killGrace time.Duration
	lineCap   int
	maxOutput int

	wmu sync.Mutex
	out io.Writer

	pmu    sync.Mutex     // taken while wmu is held, never the other way round
	posts  []*childMsg    // what post has queued
	passes map[int64]bool // the event loops that have a loop_passed to come

	mu       sync.Mutex
	calls    map[int64]chan *childMsg
	nextCall int64
	running  context.CancelFunc // of the request that runs, or nil
}

// write sends m to the host, as a line of JSON. What post has queued goes first: the
// host learns what the code did in the order in which it did it, such as the cancel of
// a call before the next call of another thread.
func (c *childServer) write(m *childMsg) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.writeLocked(m)
}

// writeLocked is write for a caller that holds wmu.
func (c *childServer) writeLocked(m *childMsg) error {
	c.writePosts()
	return c.writeLine(m)
}

// writeLine writes the line of m. The caller holds wmu.
func (c *childServer) writeLine(m *childMsg) error {
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = c.out.Write(append(line, '\n'))
	return err
}

// writePosts writes what post has queued. The caller holds wmu.
func (c *childServer) writePosts() {
	c.pmu.Lock()
	posts := c.posts
	c.posts = nil
	c.pmu.Unlock()
	for _, m := range posts {
		c.writeLine(m)
	}
}

// post is write for a caller that must not wait for the host, as it can hold the
// GIL: the next write sends m, or a goroutine.
func (c *childServer) post(m *childMsg) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	c.postLocked(m)
}

// postLocked is post for a caller that holds pmu.
func (c *childServer) postLocked(m *childMsg) {
	if c.posts = append(c.posts, m); len(c.posts) == 1 {
		go func() {
			c.wmu.Lock()
			defer c.wmu.Unlock()
			c.writePosts()
		}()
	}
}

// die ends the child for a violation of the protocol by the host.
func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "orochi: child process: "+format+"\n", args...)
	os.Exit(2)
}

func serveChild(in io.Reader, out io.Writer, stdlib fs.FS, modules []*Module, resumed *childResume) int {
	c := &childServer{
		stdlib: stdlib, extra: modules, out: out, calls: map[int64]chan *childMsg{},
	}
	var line []byte
	if resumed != nil {
		c.lr = newLineReader(io.MultiReader(bytes.NewReader(resumed.Buffered), in), 1<<30)
		line = resumed.Init
	} else {
		c.lr = newLineReader(in, 1<<30)
		var err error
		line, err = c.lr.read()
		if err != nil {
			die("no init message: %v", err)
		}
	}
	var init childMsg
	if err := json.Unmarshal(line, &init); err != nil || init.Type != "init" || init.Init == nil {
		die("the first message is not init")
	}
	if init.Version != childProtocolVersion && init.Version != childProtocolAsyncVersion {
		c.write(&childMsg{Type: "ready", Version: childProtocolAsyncVersion, Failed: true,
			Error: bstr(fmt.Sprintf("the host speaks version %d of the protocol, this program version %d", init.Version, childProtocolAsyncVersion))})
		return 2
	}
	version := init.Version
	opts := c.options(init.Init)
	var err error
	if opts.Modules, err = c.pickModules(init.Init.Modules); err != nil {
		c.write(&childMsg{Type: "ready", Version: version, Failed: true, Error: bstr(err.Error())})
		return 1
	}
	var confined *childConfined
	if init.Init.MemoryLimit > 0 {
		SetMemoryLimit(init.Init.MemoryLimit)
	}
	// The child confines itself before its Executor runs any code, which
	// includes the modules of opts.Path that its set-up imports.
	var carry *confineCarry
	if init.Init.Confine != nil {
		carry, err = c.confineCarry(in, out, line)
	}
	if err == nil {
		confined, err = childConfineSelf(init.Init, opts, carry)
	}
	if err != nil {
		c.write(&childMsg{Type: "ready", Version: version, Failed: true, Error: bstr(err.Error())})
		return 1
	}
	c.e, err = NewExecutor(opts)
	if err != nil {
		c.write(&childMsg{Type: "ready", Version: version, Failed: true, Error: bstr(err.Error())})
		return 1
	}
	c.killGrace = childKillGrace(cancelGrace(init.Init.CancelGrace))
	c.maxOutput = opts.Limits.MaxOutput
	if version == childProtocolAsyncVersion {
		c.e.endWaits = func() { c.write(&childMsg{Type: "tool_waits_end"}) }
	}
	c.lineCap = childLineCap(c.maxOutput)
	c.lr.limit = c.lineCap
	if err := c.write(&childMsg{Type: "ready", Version: version, Confined: confined, Names: init.Init.Modules}); err != nil {
		return 2
	}
	for {
		line, err := c.lr.read()
		if err != nil {
			// The host is gone, or broke the protocol.
			c.shutdown()
			return 0
		}
		var m childMsg
		if err := json.Unmarshal(line, &m); err != nil {
			die("a message that is not JSON of the protocol: %v", err)
		}
		switch m.Type {
		case "execute":
			c.execute(&m)
		case "modules":
			c.modules(&m)
		case "cancel":
			c.cancel()
		case "tool_result":
			c.mu.Lock()
			ch := c.calls[m.Call]
			c.mu.Unlock()
			if ch != nil {
				select {
				case ch <- &m:
				default:
				}
			}
		case "close":
			go func() {
				err := c.e.Close()
				reply := &childMsg{Type: "closed"}
				if err != nil {
					reply.Failed, reply.Error = true, bstr(err.Error())
				}
				c.write(reply)
				os.Exit(0)
			}()
		default:
			die("a message of the unknown type %q", m.Type)
		}
	}
}

// pickModules returns the modules of ChildMain that names has.
func (c *childServer) pickModules(names []bstr) ([]*Module, error) {
	var picked []*Module
	for _, name := range names {
		k := slices.IndexFunc(c.extra, func(m *Module) bool { return m.Name() == string(name) })
		if k < 0 {
			return nil, fmt.Errorf("orochi: the program of the child process has no module %q: its main must give it to orochi.ChildMain (command.Main does so with its own)", string(name))
		}
		picked = append(picked, c.extra[k])
	}
	return picked, nil
}

// options makes the ExecOptions of the child's Executor from init, but for its
// Modules (pickModules).
func (c *childServer) options(in *childInit) ExecOptions {
	opts := ExecOptions{
		Stdlib:      c.stdlib,
		Path:        fromBstrs(in.Path),
		Env:         fromBstrs(in.Env),
		Args:        fromBstrs(in.Args),
		Stdin:       []byte(in.Stdin),
		ToolModule:  string(in.ToolModule),
		Limits:      in.Limits,
		CancelGrace: in.CancelGrace,
	}
	if s := in.Sandbox; s != nil {
		opts.Sandbox = &Sandbox{Read: fromBstrs(s.Read), Write: fromBstrs(s.Write), Net: fromBstrs(s.Net), Exec: s.Exec}
	} else {
		opts.NoSandbox = true
	}
	for _, t := range in.Tools {
		name := string(t.Name)
		opts.Tools = append(opts.Tools, Tool{
			Name: name, Description: string(t.Description), Params: fromBstrs(t.Params), Async: t.Async,
			Call: func(ctx context.Context, args string) (string, error) { return c.callTool(ctx, name, args) },
			begin: func(execute, ctx context.Context, loop int64, args string) (func() (string, error), func() func(), error) {
				id, wait, err := c.beginTool(name, args, loop)
				if err != nil {
					return nil, nil, err
				}
				return func() (string, error) { return wait(execute, ctx) }, func() func() { return c.dequeueTool(id, loop) }, nil
			},
		})
	}
	return opts
}

// requestContext makes the context of a request of the host.
func (c *childServer) requestContext(m *childMsg) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if m.Deadline != nil {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, time.Duration(*m.Deadline))
		inner := cancel
		cancel = func() { stop(); inner() }
	}
	c.mu.Lock()
	if c.running != nil {
		c.mu.Unlock()
		die("a request while another runs")
	}
	c.running = cancel
	c.mu.Unlock()
	if m.Cancelled {
		cancel()
	}
	return ctx, cancel
}

// endRequest says that the request that ran has ended.
func (c *childServer) endRequest(cancel context.CancelFunc) {
	cancel()
	c.mu.Lock()
	c.running = nil
	c.mu.Unlock()
}

func (c *childServer) cancel() {
	c.mu.Lock()
	cancel := c.running
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *childServer) execute(m *childMsg) {
	ctx, cancel := c.requestContext(m)
	go func() {
		var res *Result
		var err error
		if m.Once {
			res, err = c.e.runOnce(ctx, string(m.Code))
		} else {
			res, err = c.e.Execute(ctx, string(m.Code))
		}
		if err == nil && res.SessionLost {
			// The session is this process: the host reports its loss.
			hint, _, _ := strings.Cut(res.Hint, ".")
			fmt.Fprintf(os.Stderr, "orochi: %s.\n", hint)
			if err, ok := res.Crash.(*InternalError); ok {
				fmt.Fprintf(os.Stderr, "%v\n\n%s", err.Value, err.Stack)
			}
			os.Exit(2)
		}
		c.endRequest(cancel)
		reply := &childMsg{Type: "result", ID: m.ID}
		if err != nil {
			reply.Failed, reply.Error = true, bstr(err.Error())
		} else {
			reply.Result = resultToWire(res)
			c.fitResult(reply)
		}
		c.write(reply)
		if m.Once {
			os.Exit(0)
		}
	}()
}

// fitResult cuts the exception of a result that is over the size of a line,
// which only a message of an exception of megabytes makes.
func (c *childServer) fitResult(m *childMsg) {
	line, err := json.Marshal(m)
	if err != nil || len(line) < c.lineCap || m.Result.Exception == nil {
		return
	}
	x := m.Result.Exception
	x.Type = bstr(cutPrefix(string(x.Type), 4096))
	x.Message = bstr(cutPrefix(string(x.Message), c.maxOutput))
	x.Traceback = bstr(cutPrefix(string(x.Traceback), c.maxOutput))
}

func cutPrefix(s string, n int) string {
	t, _ := truncateUTF8(s, n)
	return t
}

func (c *childServer) modules(m *childMsg) {
	ctx, cancel := c.requestContext(m)
	go func() {
		names, err := c.e.Modules(ctx)
		c.endRequest(cancel)
		reply := &childMsg{Type: "modules_result", ID: m.ID, Names: toBstrs(names)}
		if err != nil {
			reply.Failed, reply.Error = true, bstr(err.Error())
		}
		c.write(reply)
	}()
}

// callTool is the Call of a tool of the child: it asks the host to run the
// tool, and waits for the answer or for ctx, the context of the Execute.
func (c *childServer) callTool(ctx context.Context, name, args string) (string, error) {
	_, wait, err := c.beginTool(name, args, 0)
	if err != nil {
		return "", err
	}
	return wait(ctx, ctx)
}

// beginTool asks the host to run a tool, for a call that the event loop with the
// number loop awaits, 0 for none. id is the identifier of the call. wait waits for
// the answer or for ctx, the context of a call in the Execute whose context is
// execute.
func (c *childServer) beginTool(name, args string, loop int64) (id int64, wait func(execute, ctx context.Context) (string, error), err error) {
	if len(args)/3*4+1024 > c.lineCap {
		return 0, nil, fmt.Errorf("the arguments of the call are %d bytes, more than the child process sends in a message", len(args))
	}
	ch := make(chan *childMsg, 1)
	// The identifier is taken and the call written under wmu, so that the
	// calls of the child's threads reach the host in the order of their
	// identifiers: the host takes an identifier that is not greater than the
	// last one for a repeated call.
	c.wmu.Lock()
	c.mu.Lock()
	c.nextCall++
	id = c.nextCall
	c.calls[id] = ch
	c.mu.Unlock()
	err = c.writeLocked(&childMsg{Type: "tool_call", Call: id, Tool: bstr(name), Args: bstr(args), Loop: loop})
	c.wmu.Unlock()
	if err != nil {
		c.forgetCall(id)
		return 0, nil, err
	}
	return id, func(execute, ctx context.Context) (string, error) {
		defer c.forgetCall(id)
		return c.awaitTool(execute, ctx, id, ch)
	}, nil
}

func (c *childServer) forgetCall(id int64) {
	c.mu.Lock()
	delete(c.calls, id)
	c.mu.Unlock()
}

// dequeueTool is the vm.HostWork.Cancel of the call id, which the event loop with
// the number loop awaits.
func (c *childServer) dequeueTool(id, loop int64) (passed func()) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	c.postLocked(&childMsg{Type: "tool_dequeue", Call: id})
	if c.passes[loop] {
		return nil
	}
	if c.passes == nil {
		c.passes = map[int64]bool{}
	}
	c.passes[loop] = true
	return func() {
		c.pmu.Lock()
		defer c.pmu.Unlock()
		delete(c.passes, loop)
		c.postLocked(&childMsg{Type: "loop_passed", Loop: loop})
	}
}

func (c *childServer) awaitTool(execute, ctx context.Context, id int64, ch <-chan *childMsg) (string, error) {
	select {
	case m := <-ch:
		if m.Ended {
			// The time limit is up, or the cancel comes, here too: the code gets the
			// interrupt instead of the error, as in process (callError).
			timer := time.NewTimer(childCancelReply)
			defer timer.Stop()
			select {
			case <-execute.Done():
			case <-timer.C:
			}
		}
		return callResult(m)
	case <-ctx.Done():
	}
	// The code stops waiting. The host answers a call that still waits at
	// its gate at once, with the error that says it was not run, and a call
	// that runs when its tool returns, which should be soon: the call's
	// context is done in the host too. The answer is the error that the code
	// gets, as in process; a tool that does not return is not waited for.
	// After the tool_dequeue of all the calls that the code cancelled with it.
	c.post(&childMsg{Type: "tool_cancel", Call: id, Alone: execute.Err() == nil})
	timer := time.NewTimer(childCancelReply)
	defer timer.Stop()
	select {
	case m := <-ch:
		return callResult(m)
	case <-timer.C:
		return "", ctx.Err()
	}
}

// callResult is the result of a call of a tool from the host's answer.
func callResult(m *childMsg) (string, error) {
	if m.Failed {
		return "", errors.New(string(m.Error))
	}
	return string(m.Out), nil
}

// shutdown ends the child when the host's input ends: the requests are
// cancelled, the Executor is closed, within the time that the host would
// have given it, and the process exits in any case.
func (c *childServer) shutdown() {
	c.cancel()
	done := make(chan struct{})
	go func() {
		c.e.Close()
		close(done)
	}()
	timer := time.NewTimer(c.killGrace)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
	os.Exit(0)
}
