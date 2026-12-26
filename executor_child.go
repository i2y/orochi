package orochi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
)

// This file is the host's side of the ChildProcess backend; executor_childmain.go
// is the child's, and executor_child_proto.go the protocol.

const (
	// childEnvVar is the variable that tells a process that it is the child
	// of an Executor (see ChildMain).
	childEnvVar = "OROCHI_EXECUTOR_CHILD"
	// childStartTimeout is the time that a child has to say that it is
	// ready.
	childStartTimeout = time.Minute
	// childStderrTail is the bytes of the child's standard error that the
	// host keeps.
	childStderrTail = 64 << 10
	// childWaitDelay bounds the wait for the standard error of a child that
	// has ended, which a subprocess of its code may hold open.
	childWaitDelay = time.Second
	// childCancelReply is the time that the child waits for the host's
	// answer to a tool call that its code stopped waiting for, and for its own
	// Execute to be over when the host's was (see childServer.awaitTool).
	childCancelReply = time.Second
)

// childConfig is what a session of the ChildProcess backend is made from,
// which a new child after a loss is made from again.
type childConfig struct {
	command   []string
	env       []string
	initLine  []byte // the init message, with its newline
	tools     map[string]*Tool
	limits    Limits // normalized
	gate      *toolGate
	grace     time.Duration
	killGrace time.Duration
	lineCap   int
	version   int // of the protocol

	// wrap is the program, and its arguments, that starts the command under
	// the system's confinement (macOS: sandbox-exec), or nil.
	wrap []string
	// modules are the names of ExecOptions.Modules, which the child confirms.
	modules []bstr
	// selfConfined says that the child confines itself, and must say so in
	// its ready message (Linux), whose record unconfined keeps.
	selfConfined bool
	unconfined   atomic.Pointer[[]string]
	// confinedSystem is the record's System, for the tests.
	confinedSystem atomic.Pointer[string]
}

func newChildConfig(opts ExecOptions, limits Limits, sandbox *Sandbox, moduleName string) (*childConfig, error) {
	c := &childConfig{
		command:   opts.Command,
		limits:    limits,
		grace:     cancelGrace(opts.CancelGrace),
		killGrace: childKillGrace(cancelGrace(opts.CancelGrace)),
		lineCap:   childLineCap(limits.MaxOutput),
		tools:     map[string]*Tool{},
		version:   childProtocolVersion,
	}
	switch {
	case opts.Command == nil:
		path, err := exec.LookPath("orochi")
		if err != nil {
			return nil, fmt.Errorf("orochi: the ChildProcess backend needs the orochi command in PATH, or ExecOptions.Command: %w", err)
		}
		c.command = []string{path}
	case len(opts.Command) == 0 || opts.Command[0] == "":
		return nil, fmt.Errorf("orochi: ExecOptions.Command names no program")
	default:
		c.command = append([]string(nil), opts.Command...)
	}
	// The host's environment may hold secrets: the child has what Go's
	// runtime reads, and the marker.
	c.env = []string{childEnvVar + "=1"}
	names := []string{"GOGC", "GOMAXPROCS", "GODEBUG", "GOTRACEBACK"}
	if runtime.GOOS == "windows" {
		names = append(names, "SYSTEMROOT")
	}
	for _, name := range names {
		if v, ok := os.LookupEnv(name); ok {
			c.env = append(c.env, name+"="+v)
		}
	}
	// The host's gate limits the calls, which run in the host: the child's
	// Executor has none of its own.
	childLimits := limits
	childLimits.MaxConcurrentToolCalls = -1
	init := &childInit{
		Path:        toBstrs(opts.Path),
		Env:         toBstrs(opts.Env),
		Args:        toBstrs(opts.Args),
		Stdin:       bstr(opts.Stdin),
		ToolModule:  bstr(moduleName),
		Limits:      childLimits,
		CancelGrace: opts.CancelGrace,
		MemoryLimit: opts.MemoryLimit,
	}
	if !opts.NoSandbox {
		init.Sandbox = &childSandbox{Read: toBstrs(sandbox.Read), Write: toBstrs(sandbox.Write),
			Net: toBstrs(sandbox.Net), Exec: sandbox.Exec}
	}
	if confines(opts) {
		if err := confineHost(c, sandbox, init); err != nil {
			return nil, err
		}
	}
	for k := range opts.Tools {
		tool := &opts.Tools[k]
		c.tools[tool.Name] = tool
		init.Tools = append(init.Tools, childTool{bstr(tool.Name), bstr(tool.Description), toBstrs(tool.Params), tool.Async})
		if tool.Async {
			c.version = childProtocolAsyncVersion
		}
	}
	for _, m := range opts.Modules {
		init.Modules = append(init.Modules, bstr(m.Name()))
	}
	c.modules = init.Modules
	line, err := json.Marshal(&childMsg{Type: "init", Version: c.version, Init: init})
	if err != nil {
		return nil, err
	}
	c.initLine = append(line, '\n')
	return c, nil
}

// A childExec is the Execute that a session runs, for its tool calls.
type childExec struct {
	ctx context.Context
	// waits is the context of the calls that wait at the gate (their
	// stop): it ends with ctx, or earlier at the first tool_cancel of the
	// Execute, endWaits. The child cancels a call, but for one whose await
	// alone was cancelled (Alone), only when its Execute ends, whose context is
	// the calls' context, and it may do so before the host's own context ends,
	// whose timer may fire later than the child's: no call of the Execute that
	// waits then starts in the slot that the cancelled call leaves.
	waits    context.Context
	endWaits context.CancelFunc
	maxCalls int64
	calls    int64 // calls accepted; under childSession.mu
	// cancel cancels the Execute, as its caller can.
	cancel context.CancelFunc
	// panicked is what the first tool that panicked did it with. That ends the code as
	// a cancellation does, and then the panic goes on out of the Execute. Under
	// childSession.mu, as over, which says that the Execute has returned.
	panicked any
	over     bool
}

// hosts calls f, which calls a function of the host's for x on a goroutine of the session.
// Its panic, which async wraps with its stack, waits for goesOn. A mistake of orochi's
// ends the session.
func (x *childExec) hosts(s *childSession, async bool, f func()) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if async {
			r = &vm.HostPanic{Value: r, Stack: debug.Stack()}
		}
		s.mu.Lock()
		late := x.over && x.panicked == nil
		if x.panicked == nil {
			x.panicked = r
		}
		s.mu.Unlock()
		if late {
			panicAgain(r) // of a tool that did not end with its Execute: nobody can recover it
		}
		x.cancel()
	}()
	s.guard(f)
}

// goesOn raises the panic of a tool that x has called, in the goroutine of the Execute,
// where the host can recover it, as without a child process.
func (x *childExec) goesOn(s *childSession) {
	s.mu.Lock()
	r := x.panicked
	x.over = true
	s.mu.Unlock()
	if r != nil {
		panicAgain(r)
	}
}

// A childCall is a tool call of the child that runs or waits at the gate.
type childCall struct {
	x      *childExec
	cancel context.CancelFunc // ends the call's context
	gate   *gateCall          // for readLoop: nil until the call is at the gate
}

// childSession is a child process and the goroutines that serve it.
type childSession struct {
	cfg *childConfig
	cmd *exec.Cmd
	// stdin and stdout are the host's ends of the protocol: a kill closes
	// them, so that nothing waits for a subprocess that holds the other
	// ends.
	stdin, stdout interface{ Close() error }

	tail *tailBuffer
	mark int64 // the tail's total at the start of the last request

	nextID int64
	// replies has the message that answers the request that waits: at most
	// one, as the host sends one request at a time.
	replies chan *childMsg
	// done is closed when the child's protocol output ends; exited when the
	// process has been waited for.
	done, exited chan struct{}
	closeDone    sync.Once

	// The queue of the lines to write, which a goroutine writes, so that
	// nothing waits for a child that does not read.
	qmu     sync.Mutex
	qcond   *sync.Cond
	queue   [][]byte
	qclosed bool

	mu       sync.Mutex
	cur      *childExec
	calls    map[int64]*childCall // the calls that run or wait
	lastCall int64                // the identifier of the latest tool call
	failure  error                // the first violation of the protocol

	closing atomic.Bool // the child is asked to end: it is not killed when it does
	reapMu  sync.Mutex
	reaped  bool

	wg     sync.WaitGroup // the goroutines of the session itself
	toolWG sync.WaitGroup // the calls of tools
}

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	mu    sync.Mutex
	buf   []byte
	total int64
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.total += int64(len(p))
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*childStderrTail {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-childStderrTail:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) count() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}

// since returns the last bytes written after the count mark, at most the
// tail that is kept.
func (t *tailBuffer) since(mark int64) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := int(min(t.total-mark, int64(len(t.buf)), childStderrTail))
	return append([]byte(nil), t.buf[len(t.buf)-n:]...)
}

// start runs a child process and waits for it to be ready. When ctx is done
// first, it kills the child, and the error wraps ctx.Err().
func (c *childConfig) start(ctx context.Context) (*childSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, startInterrupted(err, nil)
	}
	argv := append(append([]string(nil), c.wrap...), c.command...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = c.env
	cmd.WaitDelay = childWaitDelay
	setChildAttrs(cmd)
	s := &childSession{
		cfg: c, cmd: cmd, tail: &tailBuffer{},
		replies: make(chan *childMsg, 1),
		done:    make(chan struct{}), exited: make(chan struct{}),
		calls: map[int64]*childCall{},
	}
	s.qcond = sync.NewCond(&s.qmu)
	cmd.Stderr = s.tail
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("orochi: cannot start the child process: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("orochi: cannot start the child process: %w", err)
	}
	s.stdin, s.stdout = stdin, stdout
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("orochi: cannot start the child process %q: %w", c.command[0], err)
	}
	s.wg.Add(2)
	go s.writeLoop(stdin)
	go s.readLoop(newLineReader(stdout, c.lineCap))
	s.sendLine(c.initLine)

	timer := time.NewTimer(childStartTimeout)
	defer timer.Stop()
	var failure error
	select {
	case m := <-s.replies:
		switch {
		case m.Type != "ready":
			failure = fmt.Errorf("the child process answered %q to init", m.Type)
		case m.Version < c.version && c.version == childProtocolAsyncVersion:
			failure = fmt.Errorf("the child process speaks version %d of the protocol, and asynchronous tools (Tool.Async) need version %d: the program is an older build of orochi", m.Version, c.version)
		case m.Version != c.version:
			failure = fmt.Errorf("the child process speaks version %d of the protocol, this program version %d (is the program a build of orochi of another version?)", m.Version, c.version)
		case m.Failed:
			s.shutdown()
			return nil, errors.New(string(m.Error))
		case !slices.Equal(m.Names, c.modules):
			failure = errors.New("the child process does not know ExecOptions.Modules: the program is an older build of orochi")
		default:
			if err := c.checkConfined(m); err != nil {
				s.shutdown()
				return nil, err
			}
			return s, nil
		}
	case <-s.done:
		<-s.exited
		tail := strings.TrimSpace(string(s.tail.since(0)))
		if err := c.wrapFailure(tail); err != nil {
			return nil, err
		}
		failure = errors.New(s.endText())
		if tail != "" {
			failure = fmt.Errorf("%w; it wrote to its standard error:\n%s", failure, tail)
		}
	case <-ctx.Done():
		s.shutdown()
		return nil, startInterrupted(ctx.Err(), errors.New("the child process was not ready"))
	case <-timer.C:
		failure = fmt.Errorf("the child process was not ready within %v", childStartTimeout)
	}
	s.shutdown()
	return nil, fmt.Errorf("orochi: the child process %q does not serve as the child of an Executor (is it the orochi command, or a program whose main calls orochi.ChildMain first?): %w", c.command[0], failure)
}

// readLoop reads the child's messages until its output ends, then reaps it.
func (s *childSession) readLoop(lr *lineReader) {
	defer s.wg.Done()
	defer close(s.exited)
	s.guard(func() {
		for {
			line, err := lr.read()
			if err != nil {
				if errors.Is(err, errLineTooLong) {
					s.fail(fmt.Errorf("a line of more than %d bytes", lr.limit))
				}
				return
			}
			if !s.handle(line) {
				return
			}
		}
	})
	s.closeDone.Do(func() { close(s.done) })
	s.guard(s.reap)
}

// guard calls f on a goroutine of the session. A mistake of orochi's in it, as with what
// a child wrote, ends the session and not the program of the host.
func (s *childSession) guard(f func()) {
	if fault := vm.PyRuntime_Guard(nil, f); fault != nil {
		s.fail(internalError(fault))
	}
}

// reap waits for the child, whose output has ended.
func (s *childSession) reap() {
	s.qmu.Lock()
	s.qclosed = true
	s.qcond.Broadcast()
	s.qmu.Unlock()
	// A child that ended without being asked to has left its subprocesses.
	if !s.closing.Load() {
		s.killGroup()
	}
	s.cmd.Wait()
	s.reapMu.Lock()
	s.reaped = true
	s.reapMu.Unlock()
}

// handle deals with a line of the child's output. It returns false after a
// violation of the protocol, which has killed the child.
func (s *childSession) handle(line []byte) bool {
	var m childMsg
	if err := json.Unmarshal(line, &m); err != nil {
		s.fail(fmt.Errorf("a message that is not JSON of the protocol (%.60q): %v", line, err))
		return false
	}
	switch m.Type {
	case "ready", "result", "modules_result", "closed":
		select {
		case s.replies <- &m:
		default:
			s.fail(fmt.Errorf("a %s message that nothing waits for", m.Type))
			return false
		}
	case "tool_call":
		return s.toolCall(&m)
	case "tool_cancel":
		s.mu.Lock()
		c := s.calls[m.Call]
		s.mu.Unlock()
		if c != nil {
			// The Execute's waits end before the call's context does, so
			// that the slot that the call leaves goes to no call of the
			// Execute that waits.
			if !m.Alone {
				c.x.endWaits()
			}
			c.cancel()
		}
	case "tool_dequeue":
		s.mu.Lock()
		c := s.calls[m.Call]
		s.mu.Unlock()
		if c != nil && c.gate != nil {
			s.cfg.gate.cancel(c.gate)
		}
	case "loop_passed":
		s.cfg.gate.passed(gateLoop{s, m.Loop})
	case "tool_waits_end":
		s.cfg.gate.endAsyncWaits()
	default:
		s.fail(fmt.Errorf("a message of the unknown type %q", m.Type))
		return false
	}
	return true
}

// toolCall starts the call that the child asks for, or refuses it. It
// returns false when the call is a violation of the protocol.
func (s *childSession) toolCall(m *childMsg) bool {
	tool := s.cfg.tools[string(m.Tool)]
	if tool == nil {
		s.fail(fmt.Errorf("a call of the unknown tool %q", m.Tool))
		return false
	}
	s.mu.Lock()
	x := s.cur
	// The child numbers its calls upward, so an identifier that is not
	// greater than the last one is a repeated call, whether or not that call
	// still runs.
	if m.Call <= s.lastCall {
		s.mu.Unlock()
		s.fail(fmt.Errorf("a tool call with the identifier %d", m.Call))
		return false
	}
	s.lastCall = m.Call
	var refusal string
	var ctx, wait context.Context
	var cancel context.CancelFunc
	var call *childCall
	switch {
	case x == nil:
		refusal = fmt.Sprintf("tool %s called while no Execute runs", tool.Name)
	case x.maxCalls > 0 && x.calls >= x.maxCalls:
		refusal = fmt.Sprintf("tool %s refused: the code made %d tool calls, the limit", tool.Name, x.maxCalls)
	default:
		x.calls++
		var endCall, endWait context.CancelFunc
		ctx, endCall = context.WithCancel(x.ctx)
		wait, endWait = context.WithCancel(x.waits)
		cancel = func() { endWait(); endCall() }
		call = &childCall{x: x, cancel: cancel}
		s.calls[m.Call] = call
	}
	s.mu.Unlock()
	// The keys are made here, and the call enters the gate, in the order in
	// which the child made its calls.
	var gc *gateCall
	if refusal == "" {
		var keys []string
		err := errToolPanicked
		x.hosts(s, false, func() { keys, err = toolKeys(tool, string(m.Args)) })
		if err != nil {
			refusal = err.Error()
			s.mu.Lock()
			delete(s.calls, m.Call)
			s.mu.Unlock()
			cancel()
		} else {
			gc = s.cfg.gate.enterFrom(tool, keys, wait, gateLoop{s, m.Loop})
			call.gate = gc
		}
	}
	if refusal != "" {
		s.send(&childMsg{Type: "tool_result", Call: m.Call, Failed: true, Error: bstr(refusal), Ended: x != nil && x.ctx.Err() != nil})
		return true
	}
	s.toolWG.Add(1)
	go func() {
		defer s.toolWG.Done()
		// The code gets an answer also when the tool ends the goroutine.
		reply := &childMsg{Type: "tool_result", Call: m.Call, Failed: true,
			Error: bstr(fmt.Sprintf("tool %s ended its goroutine (runtime.Goexit)", tool.Name))}
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.calls, m.Call)
			s.mu.Unlock()
			s.send(reply)
		}()
		var out string
		err := errToolPanicked
		x.hosts(s, tool.Async, func() { out, err = s.cfg.gate.run(ctx, tool, gc, string(m.Args)) })
		switch {
		case err != nil:
			reply.Error, reply.Ended = bstr(err.Error()), x.ctx.Err() != nil
		case len(out)/3*4+1024 > s.cfg.lineCap:
			reply.Error = bstr(fmt.Sprintf("the result of tool %s is %d bytes, more than the child process takes in a message", tool.Name, len(out)))
		default:
			reply.Failed, reply.Error, reply.Out = false, bstr(""), bstr(out)
		}
	}()
	return true
}

var errToolPanicked = errors.New("the tool panicked")

// fail records a violation of the protocol, and kills the child.
func (s *childSession) fail(err error) {
	s.mu.Lock()
	if s.failure == nil {
		s.failure = err
	}
	s.mu.Unlock()
	s.kill()
}

// internal returns the mistake of orochi's that ended the session, or nil.
func (s *childSession) internal() (internal *InternalError) {
	errors.As(s.failed(), &internal)
	return internal
}

func (s *childSession) failed() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failure
}

// kill ends the child, and its subprocesses on a platform that has process
// groups, and stops the calls of tools that run for it.
func (s *childSession) kill() {
	s.killGroup()
	s.stdin.Close()
	s.stdout.Close()
	s.cancelCalls()
}

func (s *childSession) killGroup() {
	s.reapMu.Lock()
	defer s.reapMu.Unlock()
	if !s.reaped {
		killChild(s.cmd)
	}
}

func (s *childSession) cancelCalls() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.calls {
		c.x.endWaits()
		c.cancel()
	}
}

// shutdown kills the child and waits for it and for the goroutines that
// serve it, but not for the calls of tools, which a tool that does not end
// with its context could hold forever. Close waits for those, for a while.
func (s *childSession) shutdown() {
	s.kill()
	<-s.exited
	s.wg.Wait()
}

// send queues a message to the child.
func (s *childSession) send(m *childMsg) {
	line, err := json.Marshal(m)
	if err != nil {
		s.fail(err)
		return
	}
	s.sendLine(append(line, '\n'))
}

func (s *childSession) sendLine(line []byte) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if !s.qclosed {
		s.queue = append(s.queue, line)
		s.qcond.Signal()
	}
}

func (s *childSession) writeLoop(w interface{ Write([]byte) (int, error) }) {
	defer s.wg.Done()
	s.guard(func() {
		for line := s.nextLine(); line != nil; line = s.nextLine() {
			if _, err := w.Write(line); err != nil {
				s.qmu.Lock()
				s.qclosed, s.queue = true, nil
				s.qmu.Unlock()
				return
			}
		}
	})
}

// nextLine waits for a line to write, and returns nil when there will be none.
func (s *childSession) nextLine() []byte {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	for len(s.queue) == 0 && !s.qclosed {
		s.qcond.Wait()
	}
	if len(s.queue) == 0 {
		return nil
	}
	line := s.queue[0]
	s.queue[0] = nil
	s.queue = s.queue[1:]
	return line
}

// isDone reports whether the child's output has ended.
func (s *childSession) isDone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// endText says how the child ended, once it has.
func (s *childSession) endText() string {
	<-s.exited
	if err := s.failed(); err != nil {
		if s.internal() != nil {
			return "the child process was killed after an internal error of orochi in the program that started it"
		}
		return "the child process was killed after a violation of the protocol: " + err.Error()
	}
	if ps := s.cmd.ProcessState; ps != nil {
		return "the child process ended: " + ps.String()
	}
	return "the child process ended"
}

// await waits for the reply to the request that was sent. limit, when it
// is not zero, is the time limit of the request: the child is killed killGrace
// after it. When ctx is cancelled, a cancel is sent, and the child is killed
// killGrace after it. The reply is nil when the child was lost, and lost
// says why: StopTime, StopCancelled or StopCrash.
func (s *childSession) await(ctx context.Context, limit time.Time, killGrace time.Duration) (reply *childMsg, lost StopReason) {
	var timeKill, cancelKill <-chan time.Time
	if !limit.IsZero() {
		t := time.NewTimer(time.Until(limit) + killGrace)
		defer t.Stop()
		timeKill = t.C
	}
	done := ctx.Done()
	for {
		select {
		case m := <-s.replies:
			return m, ""
		case <-s.done:
			select {
			case m := <-s.replies:
				return m, ""
			default:
			}
			return nil, StopCrash
		case <-done:
			done = nil
			if ctx.Err() == context.Canceled {
				s.send(&childMsg{Type: "cancel"})
				t := time.NewTimer(killGrace)
				defer t.Stop()
				cancelKill = t.C
			}
		case <-timeKill:
			s.kill()
			return nil, StopTime
		case <-cancelKill:
			s.kill()
			return nil, StopCancelled
		}
	}
}

// requestTimes returns what a request needs of ctx: the time left of its
// deadline, and whether it is cancelled already.
func requestTimes(ctx context.Context) (deadline *int64, cancelled bool) {
	if d, ok := ctx.Deadline(); ok {
		left := int64(time.Until(d))
		deadline = &left
	}
	return deadline, ctx.Err() == context.Canceled
}

// ensureChild returns the session's child, starting a new one after a loss,
// unless ctx is done before that is ready.
func (e *Executor) ensureChild(ctx context.Context) (*childSession, error) {
	if e.child == nil {
		s, err := e.cfg.start(ctx)
		if err != nil {
			return nil, err
		}
		e.child = s
	}
	return e.child, nil
}

// lose ends the session's child, which was lost, and returns the Result of
// the Execute that lost it.
func (e *Executor) lose(s *childSession, stop StopReason, x *childExec, before bool) *Result {
	s.shutdown()
	e.child = nil
	res := &Result{Stop: stop, SessionLost: true}
	if x != nil {
		res.ToolCalls = int(x.calls)
	}
	hint := "The process that ran the code "
	switch {
	case stop == StopTime && x != nil:
		hint += "did not stop within the time limit and its grace, and it was killed."
	case stop == StopCancelled && x != nil:
		hint += "did not stop within the grace after the cancellation, and it was killed."
	case before:
		hint += "had ended before this code was run, and the code was not run."
	default:
		hint += "ended during this run (a fatal error, a signal, or code that ended the process)."
	}
	hint += " The names that earlier code defined are gone, and so is the output of this run; the next run is in a new session."
	if internal := s.internal(); internal != nil {
		res.Crash = internal
	}
	if stop == StopCrash {
		text := string(s.tail.since(s.mark))
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text = cutTail(text, e.limits.MaxOutput-len(s.endText())-len("orochi: \n"))
		res.Stderr = text + "orochi: " + s.endText() + "\n"
		hint += " Stderr has the end of what the process wrote, and how it ended."
	}
	res.Hint = hint
	return res
}

// cutTail keeps the last n bytes of text, from the start of a character.
func cutTail(text string, n int) string {
	if n < 0 {
		n = 0
	}
	if len(text) <= n {
		return text
	}
	text = text[len(text)-n:]
	for skipped := 0; len(text) > 0 && !utf8.RuneStart(text[0]) && skipped < utf8.UTFMax; skipped++ {
		text = text[1:]
	}
	return text
}

// executeChild runs code in the child, which RunCode (once) ends after it.
func (e *Executor) executeChild(ctx context.Context, code string, once bool) (*Result, error) {
	s, err := e.ensureChild(ctx)
	if err != nil {
		return notStarted(ctx, err)
	}
	if len(code)/3*4+1024 > e.cfg.lineCap {
		return nil, fmt.Errorf("orochi: the code is %d bytes, more than the child process takes in a message", len(code))
	}
	if s.isDone() {
		return e.lose(s, StopCrash, nil, true), nil
	}
	start := time.Now()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	execCtx, cancel := e.limitContext(ctx, start)
	defer cancel()
	x := &childExec{ctx: execCtx, maxCalls: int64(e.limits.MaxToolCalls), cancel: stop}
	x.waits, x.endWaits = context.WithCancel(execCtx)
	defer e.cfg.gate.release() // after endWaits: no call of this Execute that waits starts
	defer x.endWaits()
	s.mu.Lock()
	s.cur = x
	s.mu.Unlock()
	s.mark = s.tail.count()
	s.nextID++
	id := s.nextID
	grace := e.cfg.killGrace
	if once {
		s.closing.Store(true)
		grace += e.grace
	}
	msg := &childMsg{Type: "execute", ID: id, Code: bstr(code), Once: once}
	msg.Deadline, msg.Cancelled = requestTimes(ctx)
	s.send(msg)
	limit, _ := execCtx.Deadline()
	reply, lost := s.await(ctx, limit, grace)
	s.mu.Lock()
	s.cur = nil
	s.mu.Unlock()
	defer x.goesOn(s) // the state is that of a cancelled Execute
	if reply != nil {
		switch {
		case reply.Type != "result" || reply.ID != id:
			s.fail(fmt.Errorf("a %s message with the identifier %d, for the Execute %d", reply.Type, reply.ID, id))
		case reply.Failed:
			if once {
				e.endChild(s)
			}
			return nil, errors.New(string(reply.Error))
		case reply.Result == nil || !validStop(StopReason(reply.Result.Stop)):
			s.fail(fmt.Errorf("a result without a valid stop reason"))
		}
		if err := s.failed(); err != nil {
			reply, lost = nil, StopCrash
		}
	}
	if reply == nil {
		res := e.lose(s, lost, x, false)
		res.Duration = time.Since(start)
		return res, nil
	}
	res := reply.Result.result()
	res.Duration = time.Since(start)
	if once {
		e.endChild(s)
	}
	return res, nil
}

// endChild waits for the child that was asked to end, kills it after
// killGrace, and waits for its goroutines.
func (e *Executor) endChild(s *childSession) {
	e.child = nil
	timer := time.NewTimer(e.cfg.killGrace)
	defer timer.Stop()
	select {
	case <-s.exited:
	case <-timer.C:
		s.kill()
	}
	s.shutdown()
	s.waitTools(e.cfg.killGrace)
}

// waitTools waits for the calls of tools to return, for d at most: a tool
// that ignores its context is not waited for longer.
func (s *childSession) waitTools(d time.Duration) {
	s.cancelCalls()
	done := make(chan struct{})
	go func() { s.toolWG.Wait(); close(done) }()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// closeChild is Close of the ChildProcess backend.
func (e *Executor) closeChild() error {
	s := e.child
	e.child = nil
	if s == nil {
		return nil
	}
	var err error
	s.closing.Store(true)
	if !s.isDone() {
		s.send(&childMsg{Type: "close"})
		timer := time.NewTimer(e.cfg.killGrace)
		defer timer.Stop()
		timedOut := false
		select {
		case m := <-s.replies:
			switch {
			case m.Type != "closed":
				s.fail(fmt.Errorf("a %s message in answer to close", m.Type))
			case m.Failed:
				err = errors.New(string(m.Error))
			}
		case <-s.done:
		case <-timer.C:
			timedOut = true
			s.kill()
		}
		if !timedOut {
			select {
			case <-s.exited:
			case <-timer.C:
				s.kill()
			}
		}
	}
	s.shutdown()
	s.waitTools(e.cfg.killGrace)
	return err
}

// modulesChild is Modules of the ChildProcess backend.
func (e *Executor) modulesChild(ctx context.Context) ([]string, error) {
	s, err := e.ensureChild(ctx)
	if err != nil {
		return nil, err
	}
	lost := func(why string) ([]string, error) {
		text := s.endText()
		s.shutdown()
		e.child = nil
		return nil, fmt.Errorf("orochi: %s; the next call starts a new session: %s", why, text)
	}
	if s.isDone() {
		return lost("the session's child process had ended")
	}
	s.mark = s.tail.count()
	s.nextID++
	id := s.nextID
	msg := &childMsg{Type: "modules", ID: id}
	msg.Deadline, msg.Cancelled = requestTimes(ctx)
	s.send(msg)
	var limit time.Time
	if d, ok := ctx.Deadline(); ok {
		limit = d
	}
	reply, why := s.await(ctx, limit, e.cfg.killGrace)
	if reply == nil {
		s.kill()
		return lost("the session's child process was lost during Modules (" + string(why) + ")")
	}
	switch {
	case reply.Type != "modules_result" || reply.ID != id:
		s.fail(fmt.Errorf("a %s message with the identifier %d, for the request %d", reply.Type, reply.ID, id))
		return lost("the session's child process broke the protocol")
	case reply.Failed:
		return nil, errors.New(string(reply.Error))
	}
	return fromBstrs(reply.Names), nil
}
