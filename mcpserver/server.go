// Package mcpserver serves Model Context Protocol access to an orochi
// Executor over a newline-delimited JSON-RPC stdio transport.
package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime/debug"
	"sort"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/version"
	"github.com/i2y/orochi/stdlib"
)

const (
	latestVersion = "2025-11-25"
	batchVersion  = "2025-03-26"
)

// The protocol revisions that the server supports, latest first.
var supportedVersions = []string{latestVersion, "2025-06-18", batchVersion, "2024-11-05"}

const instructions = "Use run_python to execute Python 3.15 code in the persistent session; variables, imports and files remain available across calls until reset. Inspect stdout, stderr, the final expression value and any traceback in each result, and call reset only when a fresh session is needed."

// Options configures a server. Exec configures the Executor of the
// session; its Stdlib defaults to the embedded standard library. Version
// is the serverInfo version and defaults to the version of the orochi
// module (orochi.Version). Logf, when not nil, receives diagnostic
// messages; the command sends them to stderr, never to the protocol
// stream.
type Options struct {
	Exec    orochi.ExecOptions
	Version string
	Logf    func(format string, args ...any)
}

// Serve runs one MCP server on input and output until input reaches EOF,
// ctx is done, or output fails. Input and output carry one JSON-RPC message
// a line. At EOF the calls already received finish in order; when ctx is
// done they are cancelled. Serve closes the executor session before it
// returns. A cancelled ctx is a normal shutdown and not returned as an
// error. A panic of a tool, of input, of output or of Logf cancels the calls
// too, and goes on out of Serve when the session is closed.
func Serve(ctx context.Context, input io.Reader, output io.Writer, opts Options) error {
	if input == nil || output == nil {
		return errors.New("mcpserver: input and output must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Exec.Stdlib == nil {
		opts.Exec.Stdlib = stdlib.FS
	}
	if opts.Version == "" {
		opts.Version = version.String()
	}
	s, err := newServer(ctx, output, opts)
	if err != nil {
		return err
	}

	go func() {
		defer close(s.workerDone)
		defer s.keepPanic()
		s.toolWorker()
	}()
	readErr := make(chan error, 1)
	go func() {
		defer s.keepPanic()
		readErr <- s.readLoop(input)
	}()

	var ret error
	cancel := false
	select {
	case <-ctx.Done():
		cancel = true
	case err := <-readErr:
		if err != nil {
			// Input corruption is not EOF: already queued work cannot be
			// part of a well-formed shutdown conversation, so stop it.
			cancel = true
			if ctx.Err() == nil {
				ret = err
			}
		}
	case err := <-s.fatal:
		if ctx.Err() == nil && err != nil {
			ret = err
		}
		cancel = true
	}
	if cancel {
		s.cancelWork()
		<-s.workerDone
	} else {
		s.drainWork()
		// EOF does not end the server's duty to answer a signal: the MCP
		// shutdown sequence closes stdin first and sends SIGTERM if the
		// server does not exit. Keep listening while the queued work drains.
		select {
		case <-s.workerDone:
			// A write error on the last response can be concurrent with the
			// end of the last job. Do not let the race hide it.
			select {
			case err := <-s.fatal:
				if ret == nil && err != nil {
					ret = err
				}
			default:
			}
		case <-ctx.Done():
			s.cancelWork()
			<-s.workerDone
		case err := <-s.fatal:
			if ret == nil && err != nil {
				ret = err
			}
			s.cancelWork()
			<-s.workerDone
		}
	}
	if err := s.exec.Close(); ret == nil && err != nil {
		ret = err
	}
	if p := s.panicked.Load(); p != nil {
		<-s.panicLogged
		panic(*p)
	}
	return ret
}

// keepPanic is deferred by what Serve runs until the session is closed: a panic there, as of the input, the
// output or a tool of the host, goes on in Serve, when the session is closed and the log has it.
func (s *server) keepPanic() {
	r := recover()
	if r == nil || !s.panicked.CompareAndSwap(nil, &r) {
		return
	}
	defer close(s.panicLogged)
	stack := debug.Stack()
	s.fatalOnce.Do(func() { s.fatal <- errors.New("mcpserver: a goroutine of the server panicked") })
	defer func() { recover() }() // of logf, whose panic can be r
	s.logf("panic: %v\n%s", r, stack)
}

type server struct {
	ctx  context.Context
	opts Options
	out  io.Writer

	exec *orochi.Executor

	writeMu sync.Mutex

	mu       sync.Mutex
	cond     *sync.Cond
	protocol string
	ready    bool

	queue   []*job
	jobs    map[string]*job
	current *job

	// draining says that input has ended: no more work is accepted, but
	// the work already queued finishes. stopping says that the server is
	// ending: running and queued work is cancelled and its responses are
	// suppressed.
	draining bool
	stopping bool

	workerDone chan struct{}
	fatal      chan error
	fatalOnce  sync.Once
	panicked   atomic.Pointer[any] // see keepPanic

	panicLogged chan struct{} // closed when the log has the panic
}

func newServer(ctx context.Context, out io.Writer, opts Options) (*server, error) {
	exec, err := orochi.NewExecutor(opts.Exec)
	if err != nil {
		return nil, err
	}
	s := &server{
		ctx:        ctx,
		opts:       opts,
		out:        out,
		exec:       exec,
		jobs:       make(map[string]*job),
		workerDone: make(chan struct{}),
		fatal:      make(chan error, 1),

		panicLogged: make(chan struct{}),
	}
	s.cond = sync.NewCond(&s.mu)
	return s, nil
}

func (s *server) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

// readLoop reads the newline-delimited messages of the transport. EOF is
// the normal end of input; a final message without its newline is still a
// message, as EOF is unambiguous after it.
func (s *server) readLoop(input io.Reader) error {
	r := bufio.NewReaderSize(input, 64*1024)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(line) != 0 {
					s.handleLine(line)
				}
				return nil
			}
			// Without EOF the unterminated line is incomplete input, not a
			// message to execute before the error shuts the server down.
			return err
		}
		if len(line) != 0 {
			s.handleLine(line)
		}
	}
}

func (s *server) handleLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		// A blank line carries no message.
		return
	}
	if !utf8.Valid(line) || !json.Valid(line) {
		s.writeRaw(errorResponse(nullID, -32700, "Parse error"))
		return
	}
	switch line[0] {
	case '{':
		s.handleMessage(json.RawMessage(line), nil, 0)
	case '[':
		s.handleBatch(line)
	default:
		s.writeRaw(errorResponse(nullID, -32600, "Invalid Request"))
	}
}

func (s *server) handleBatch(line []byte) {
	if s.negotiatedVersion() != batchVersion {
		s.writeRaw(errorResponse(nullID, -32600, "Invalid Request: JSON-RPC batches are not part of the negotiated protocol version"))
		return
	}
	var elements []json.RawMessage
	if err := json.Unmarshal(line, &elements); err != nil || len(elements) == 0 {
		s.writeRaw(errorResponse(nullID, -32600, "Invalid Request"))
		return
	}
	batch := &batchState{
		server:    s,
		pending:   len(elements),
		responses: make(map[int][]byte),
	}
	for i, element := range elements {
		s.handleMessage(element, batch, i)
	}
	batch.inputDone()
}

// handleMessage handles one request or notification. When it starts a
// tool call, the job answers through batch, or writes its own response
// when batch is nil; otherwise the response of handleMessage is complete
// when it returns.
func (s *server) handleMessage(raw json.RawMessage, batch *batchState, index int) {
	response, async := s.processMessage(raw, batch, index)
	if async {
		return
	}
	if batch != nil {
		batch.complete(index, response)
	} else if response != nil {
		s.writeRaw(response)
	}
}

func (s *server) processMessage(raw json.RawMessage, batch *batchState, index int) ([]byte, bool) {
	if s.isStopping() {
		return nil, false
	}
	msg, invalid := parseMessage(raw)
	if invalid != nil {
		return errorResponse(invalid.id, invalid.code, invalid.message), false
	}
	if msg.strayResponse {
		return nil, false
	}
	if !msg.hasID {
		s.handleNotification(msg)
		return nil, false
	}

	if !s.initialized() && msg.method != "initialize" && msg.method != "ping" {
		return errorResponse(msg.id, -32600, "Invalid Request: the server is not initialized"), false
	}
	if s.requestInUse(msg.id.key) {
		return errorResponse(msg.id, -32600, "Invalid Request: request id is already in use"), false
	}

	switch msg.method {
	case "initialize":
		return s.initialize(msg), false
	case "ping":
		// The params of a ping, such as _meta, change nothing.
		return successResponse(msg.id, map[string]any{}), false
	case "tools/list":
		return s.listTools(msg), false
	case "tools/call":
		return s.callTool(msg, batch, index)
	default:
		return errorResponse(msg.id, -32601, "Method not found"), false
	}
}

func (s *server) initialize(msg *wireMessage) []byte {
	if s.initialized() {
		return errorResponse(msg.id, -32600, "Invalid Request: initialize was already completed")
	}
	params, ok := paramsObject(msg)
	if !ok {
		return errorResponse(msg.id, -32602, "Invalid params")
	}
	rawVersion, present := params["protocolVersion"]
	version, validString := jsonString(rawVersion)
	if !present || !validString {
		return errorResponse(msg.id, -32602, "Invalid params: protocolVersion must be a string")
	}
	// The capabilities and the clientInfo of the client change nothing
	// that this server does, so a client that sends them in another shape,
	// or leaves them out, is served all the same.

	negotiated := latestVersion
	for _, supported := range supportedVersions {
		if version == supported {
			negotiated = version
			break
		}
	}
	s.mu.Lock()
	s.protocol = negotiated
	s.ready = true
	s.mu.Unlock()

	return successResponse(msg.id, map[string]any{
		"protocolVersion": negotiated,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    "orochi",
			"version": s.opts.Version,
		},
		"instructions": instructions,
	})
}

func (s *server) listTools(msg *wireMessage) []byte {
	params, ok := paramsObject(msg)
	if !ok {
		return errorResponse(msg.id, -32602, "Invalid params")
	}
	if raw, present := params["cursor"]; present {
		cursor, validString := jsonString(raw)
		if !validString || cursor != "" {
			return errorResponse(msg.id, -32602, "Invalid params: unknown cursor")
		}
	}
	return successResponse(msg.id, map[string]any{"tools": s.toolDefinitions()})
}

func (s *server) callTool(msg *wireMessage, batch *batchState, index int) ([]byte, bool) {
	params, ok := paramsObject(msg)
	if !ok {
		return errorResponse(msg.id, -32602, "Invalid params"), false
	}
	rawName, present := params["name"]
	name, validString := jsonString(rawName)
	if !present || !validString || name == "" {
		return errorResponse(msg.id, -32602, "Invalid params: name must be a non-empty string"), false
	}
	if name != "run_python" && name != "reset" {
		return errorResponse(msg.id, -32602, "Invalid params: unknown tool "+name), false
	}
	var arguments json.RawMessage
	if raw, present := params["arguments"]; present {
		arguments = append(json.RawMessage(nil), raw...)
	}

	ctx, cancel := context.WithCancel(s.ctx)
	j := &job{
		server:    s,
		id:        msg.id,
		key:       msg.id.key,
		tool:      name,
		arguments: arguments,
		ctx:       ctx,
		cancel:    cancel,
		batch:     batch,
		index:     index,
	}
	switch s.enqueue(j) {
	case enqueued:
		return nil, true
	case enqueueDuplicate:
		cancel()
		return errorResponse(msg.id, -32600, "Invalid Request: request id is already in use"), false
	default:
		cancel()
		return nil, false
	}
}

func (s *server) handleNotification(msg *wireMessage) {
	switch msg.method {
	case "notifications/initialized":
		// The notification only opens the operation phase. Requests after
		// initialize are valid here whether or not it has arrived.
	case "notifications/cancelled":
		params, ok := paramsObject(msg)
		if !ok {
			return
		}
		raw, present := params["requestId"]
		if !present {
			return
		}
		id, valid := parseID(raw)
		if !valid {
			return
		}
		reason := ""
		if rawReason, present := params["reason"]; present {
			var validString bool
			reason, validString = jsonString(rawReason)
			if !validString {
				return
			}
		}
		s.cancelRequest(id, reason)
	}
}

func (s *server) initialized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready
}

// forgetJob removes j from the cancellation index if it is still the job
// of its id. The comparison matters after a client violates the protocol
// by reusing the id of a cancelled request: the old request must not
// remove the new one when it finishes.
func (s *server) forgetJob(j *job) {
	if s.jobs[j.key] == j {
		delete(s.jobs, j.key)
	}
}

func (s *server) requestInUse(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, present := s.jobs[key]
	return present
}

func (s *server) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

func (s *server) negotiatedVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.protocol
}

func (s *server) structuredResults() bool {
	version := s.negotiatedVersion()
	return version == "2025-11-25" || version == "2025-06-18"
}

type enqueueResult int

const (
	enqueued enqueueResult = iota
	enqueueStopped
	enqueueDuplicate
)

func (s *server) enqueue(j *job) enqueueResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draining || s.stopping {
		return enqueueStopped
	}
	// MCP forbids reuse of a request id in a session. The map tracks only
	// the in-progress ones, so that rejection is enough to keep
	// notifications/cancelled unambiguous without an unbounded history of
	// every id the client has ever used.
	if _, present := s.jobs[j.key]; present {
		return enqueueDuplicate
	}
	s.jobs[j.key] = j
	s.queue = append(s.queue, j)
	s.cond.Signal()
	return enqueued
}

// cancelRequest implements notifications/cancelled. A queued job is
// dropped at once; a running one is cancelled and its worker suppresses
// the response when Execute returns. Unknown and finished ids are absent
// from s.jobs and ignored.
func (s *server) cancelRequest(id rpcID, reason string) {
	var queued *job
	s.mu.Lock()
	j := s.jobs[id.key]
	if j != nil {
		j.cancelRequested = true
		j.cancel()
		delete(s.jobs, id.key)
		if !j.running {
			for i, candidate := range s.queue {
				if candidate == j {
					s.queue = append(s.queue[:i], s.queue[i+1:]...)
					break
				}
			}
			queued = j
		}
	}
	s.mu.Unlock()
	if j == nil {
		return
	}
	if reason != "" {
		s.logf("request %s cancelled: %q", id.raw, reason)
	} else {
		s.logf("request %s cancelled", id.raw)
	}
	if queued != nil {
		queued.finish(nil)
	}
}

// drainWork stops accepting work at EOF and lets the queued calls finish.
func (s *server) drainWork() {
	s.mu.Lock()
	s.draining = true
	s.cond.Broadcast()
	s.mu.Unlock()
}

// cancelWork cancels every running and queued call for a shutdown that is
// not EOF: the server's context, a signal in the command, or the loss of
// the protocol output.
func (s *server) cancelWork() {
	defer s.keepPanic() // the end of a batch writes its answers
	var queued []*job
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return
	}
	s.draining = true
	s.stopping = true
	queued = append(queued, s.queue...)
	s.queue = nil
	for _, j := range queued {
		j.cancelRequested = true
		j.cancel()
		s.forgetJob(j)
	}
	if s.current != nil {
		s.current.cancelRequested = true
		s.current.cancel()
		s.forgetJob(s.current)
	}
	s.cond.Broadcast()
	s.mu.Unlock()
	for _, j := range queued {
		j.finish(nil)
	}
}

func (s *server) toolWorker() {
	for {
		s.mu.Lock()
		for len(s.queue) == 0 && !s.draining && !s.stopping {
			s.cond.Wait()
		}
		if s.stopping || len(s.queue) == 0 && s.draining {
			s.mu.Unlock()
			return
		}
		j := s.queue[0]
		s.queue = s.queue[1:]
		j.running = true
		s.current = j
		s.mu.Unlock()

		response := s.runJob(j)

		s.mu.Lock()
		if s.current == j {
			s.current = nil
		}
		cancelled := j.cancelRequested || s.stopping
		s.forgetJob(j)
		s.mu.Unlock()
		if cancelled {
			j.finish(nil)
		} else {
			j.finish(response)
		}
	}
}

func (s *server) writeRaw(message []byte) {
	if message == nil || s.panicked.Load() != nil { // the output can be what has panicked
		return
	}
	if err := s.write(append(message, '\n')); err != nil {
		s.fatalOnce.Do(func() { s.fatal <- err })
	}
}

func (s *server) write(line []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.out.Write(line)
	return err
}

type batchState struct {
	server *server

	mu            sync.Mutex
	pending       int
	inputFinished bool
	flushed       bool
	responses     map[int][]byte
}

func (b *batchState) complete(index int, response []byte) {
	b.mu.Lock()
	if b.pending > 0 {
		b.pending--
	}
	if response != nil {
		b.responses[index] = append([]byte(nil), response...)
	}
	flush := b.inputFinished && b.pending == 0 && !b.flushed
	if flush {
		b.flushed = true
	}
	b.mu.Unlock()
	if flush {
		b.flush()
	}
}

func (b *batchState) inputDone() {
	b.mu.Lock()
	b.inputFinished = true
	flush := b.pending == 0 && !b.flushed
	if flush {
		b.flushed = true
	}
	b.mu.Unlock()
	if flush {
		b.flush()
	}
}

// flush writes one JSON array with the responses that the batch produced.
// A batch of only notifications, or one whose requests were all cancelled,
// produces no output, as JSON-RPC requires.
func (b *batchState) flush() {
	b.mu.Lock()
	indexes := make([]int, 0, len(b.responses))
	for index := range b.responses {
		indexes = append(indexes, index)
	}
	b.mu.Unlock()
	if len(indexes) == 0 {
		return
	}
	sort.Ints(indexes)
	var out bytes.Buffer
	out.WriteByte('[')
	for i, index := range indexes {
		if i != 0 {
			out.WriteByte(',')
		}
		b.mu.Lock()
		out.Write(b.responses[index])
		b.mu.Unlock()
	}
	out.WriteByte(']')
	b.server.writeRaw(out.Bytes())
}

type job struct {
	server    *server
	id        rpcID
	key       string
	tool      string
	arguments json.RawMessage

	ctx    context.Context
	cancel context.CancelFunc

	batch *batchState
	index int

	// running and cancelRequested are under server.mu.
	running         bool
	cancelRequested bool
	finishOnce      sync.Once
}

func (j *job) finish(response []byte) {
	j.finishOnce.Do(func() {
		j.cancel()
		if j.batch != nil {
			j.batch.complete(j.index, response)
		} else if response != nil {
			j.server.writeRaw(response)
		}
	})
}
