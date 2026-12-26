package orochi

import (
	"bufio"
	"encoding/base64"
	"errors"
	"io"
	"time"
)

// The protocol between the host and the child process of the ChildProcess
// backend is JSON Lines: one JSON object a line, over the child's standard
// input (host to child) and the protocol output that ChildMain keeps (child to
// host). Every string that comes from the code or from the host travels as
// base64 (type bstr), so that the host's Result is, byte for byte, the one
// that the child's Executor made: Go strings, and Python's, are not always
// UTF-8, which JSON strings are.
//
// The messages, by the field Type:
//
//	init            host to child, first: the options (Init) and the protocol Version.
//	ready           child to host, answers init: Version, Confined when init
//	                had Confine, Names, the Modules of init that the session has,
//	                and Failed with Error when the child could not confine itself,
//	                does not have one of the Modules, or its NewExecutor failed.
//	execute         host to child: ID, Code, Deadline (nanoseconds left of the
//	                ctx's deadline, when it has one), Cancelled (the ctx was
//	                cancelled already) and Once (RunCode: run once and exit).
//	result          child to host, answers execute: ID and Result, or Failed
//	                with Error when the Executor could not run the code.
//	cancel          host to child: cancel the request that runs.
//	tool_call       child to host: Call (an identifier of the child's, greater
//	                than the earlier ones of the process), Tool and Args (the
//	                JSON object of the arguments), and Loop, the number of the
//	                event loop that awaits the call, for an asynchronous tool.
//	tool_result     host to child, answers tool_call: Call and Out, or Failed
//	                with Error, the text of the tool's error, and Ended when the
//	                Execute was over in the host by then.
//	tool_cancel     child to host: the code stopped waiting for the call Call,
//	                as the Execute ended, or with Alone as only its await was
//	                cancelled. The host still answers it with a tool_result (at
//	                once, for a call that waited for the gate of the Executor
//	                and did not run), which the child waits for, for a second at
//	                most.
//	tool_dequeue    child to host (version 2): the code cancelled the await of
//	                the call Call, which is not run if it waits at the gate. The
//	                other calls of its loop that wait there do not start before
//	                loop_passed. When the await has ended, tool_cancel follows.
//	loop_passed     child to host (version 2): the event loop Loop has come to
//	                all the tasks that the code cancelled with those calls.
//	tool_waits_end  child to host (version 2): the calls of asynchronous tools
//	                that wait at the gate are not run, as the event loop of the
//	                code ends. The host answers each.
//	modules         host to child: ID, Deadline and Cancelled, as execute.
//	modules_result  child to host: ID and Names, or Failed with Error.
//	close           host to child: close the Executor and exit.
//	closed          child to host, last: Failed with Error when Close failed.
//
// Version 2 has asynchronous tools: Async of a tool, Loop, Alone, tool_dequeue,
// loop_passed and tool_waits_end. The host speaks it only when it has such a tool,
// so that a program with other tools works with a child that knows version 1 alone.
// The child answers with the version of init.
const (
	childProtocolVersion      = 1
	childProtocolAsyncVersion = 2
)

// bstr is a string that travels as base64 in JSON.
type bstr string

func (b bstr) MarshalText() ([]byte, error) {
	out := make([]byte, base64.StdEncoding.EncodedLen(len(b)))
	base64.StdEncoding.Encode(out, []byte(b))
	return out, nil
}

func (b *bstr) UnmarshalText(text []byte) error {
	out := make([]byte, base64.StdEncoding.DecodedLen(len(text)))
	n, err := base64.StdEncoding.Decode(out, text)
	if err != nil {
		return err
	}
	*b = bstr(out[:n])
	return nil
}

func toBstrs(ss []string) []bstr {
	if ss == nil {
		return nil
	}
	out := make([]bstr, len(ss))
	for i, s := range ss {
		out[i] = bstr(s)
	}
	return out
}

func fromBstrs(bs []bstr) []string {
	if bs == nil {
		return nil
	}
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = string(b)
	}
	return out
}

// childMsg is a message of the protocol: Type says which, and which of the
// other fields it uses.
type childMsg struct {
	Type    string `json:"type"`
	ID      int64  `json:"id,omitempty"`
	Version int    `json:"version,omitempty"`
	Failed  bool   `json:"failed,omitempty"`
	Error   bstr   `json:"error,omitempty"`

	Init *childInit `json:"init,omitempty"`
	// Confined is the record of the child's confinement, in ready.
	Confined *childConfined `json:"confined,omitempty"`

	Code      bstr   `json:"code,omitempty"`
	Deadline  *int64 `json:"deadline_ns,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
	Once      bool   `json:"once,omitempty"`

	Result *childResult `json:"result,omitempty"`
	Names  []bstr       `json:"names,omitempty"`

	Call int64 `json:"call,omitempty"`
	Tool bstr  `json:"tool,omitempty"`
	Args bstr  `json:"args,omitempty"`
	Out  bstr  `json:"out,omitempty"`
	// Alone says, in tool_cancel, that the Execute goes on, and Ended, in
	// tool_result, that it does not.
	Alone bool  `json:"alone,omitempty"`
	Ended bool  `json:"ended,omitempty"`
	Loop  int64 `json:"loop,omitempty"`
}

// childInit is the options of the child's Executor. It has neither the
// Stdlib, which is the child's own, nor the Command, nor Sandbox.FDs.
type childInit struct {
	Path       []bstr        `json:"path"`
	Env        []bstr        `json:"env"`
	Args       []bstr        `json:"args"`
	Stdin      bstr          `json:"stdin,omitempty"`
	Sandbox    *childSandbox `json:"sandbox,omitempty"` // nil with NoSandbox
	Tools      []childTool   `json:"tools,omitempty"`
	ToolModule bstr          `json:"tool_module"`
	Limits     Limits        `json:"limits"`
	// Modules are the names of ExecOptions.Modules. The child answers with
	// them in ready: one of a version that does not know the field does not.
	Modules []bstr `json:"modules,omitempty"`

	CancelGrace time.Duration `json:"cancel_grace_ns"`
	MemoryLimit int64         `json:"memory_limit,omitempty"`
	// Confine asks the child to confine itself to Sandbox (confine.go).
	Confine *childConfine `json:"confine,omitempty"`
}

type childSandbox struct {
	Read  []bstr `json:"read"`
	Write []bstr `json:"write"`
	Net   []bstr `json:"net"`
	Exec  bool   `json:"exec,omitempty"`
}

type childTool struct {
	Name        bstr   `json:"name"`
	Description bstr   `json:"description,omitempty"`
	Params      []bstr `json:"params"`
	Async       bool   `json:"async,omitempty"`
}

// childResult is a Result without its Duration, which the host measures.
type childResult struct {
	Stop           string          `json:"stop"`
	Stdout         bstr            `json:"stdout,omitempty"`
	Stderr         bstr            `json:"stderr,omitempty"`
	OutputDropped  int64           `json:"output_dropped,omitempty"`
	Value          bstr            `json:"value,omitempty"`
	ValueTruncated bool            `json:"value_truncated,omitempty"`
	Exception      *childException `json:"exception,omitempty"`
	Hint           bstr            `json:"hint,omitempty"`
	ExitCode       int             `json:"exit_code,omitempty"`
	Steps          int64           `json:"steps,omitempty"`
	ToolCalls      int             `json:"tool_calls,omitempty"`
	ResultSize     int64           `json:"result_size,omitempty"`
	ProcessMemory  int64           `json:"process_memory,omitempty"`
}

type childException struct {
	Type          bstr `json:"type,omitempty"`
	Message       bstr `json:"message,omitempty"`
	Traceback     bstr `json:"traceback,omitempty"`
	MissingModule bstr `json:"missing_module,omitempty"`
}

func resultToWire(r *Result) *childResult {
	w := &childResult{
		Stop: string(r.Stop), Stdout: bstr(r.Stdout), Stderr: bstr(r.Stderr),
		OutputDropped: r.OutputDropped, Value: bstr(r.Value), ValueTruncated: r.ValueTruncated,
		Hint: bstr(r.Hint), ExitCode: r.ExitCode, Steps: r.Steps, ToolCalls: r.ToolCalls,
		ResultSize: r.ResultSize, ProcessMemory: r.ProcessMemory,
	}
	if x := r.Exception; x != nil {
		w.Exception = &childException{bstr(x.Type), bstr(x.Message), bstr(x.Traceback), bstr(x.MissingModule)}
	}
	return w
}

func (w *childResult) result() *Result {
	r := &Result{
		Stop: StopReason(w.Stop), Stdout: string(w.Stdout), Stderr: string(w.Stderr),
		OutputDropped: w.OutputDropped, Value: string(w.Value), ValueTruncated: w.ValueTruncated,
		Hint: string(w.Hint), ExitCode: w.ExitCode, Steps: w.Steps, ToolCalls: w.ToolCalls,
		ResultSize: w.ResultSize, ProcessMemory: w.ProcessMemory,
	}
	if x := w.Exception; x != nil {
		r.Exception = &ExceptionInfo{string(x.Type), string(x.Message), string(x.Traceback), string(x.MissingModule)}
	}
	return r
}

// validStop reports whether a child may report the reason: every one but the
// losses, which only the host makes.
func validStop(s StopReason) bool {
	switch s {
	case StopFinished, StopException, StopExit, StopMemory, StopTime, StopCancelled,
		StopSteps, StopToolCalls, StopResultSize:
		return true
	}
	return false
}

// childLineCap is the size of the longest line of the protocol: a Result has
// at most the output and the value that MaxOutput allows, which base64 makes
// a third longer, and a tool's arguments or result may be as large as
// MaxResultSize lets the code make them.
func childLineCap(maxOutput int) int { return max(64<<20, 8*maxOutput) }

// childKillGrace is the time that the host gives the child after the limit of
// an Execute, or after its cancellation, before it kills it: the grace of the
// handlers, the grace of the description of the exception (at least a
// second), and one second more.
func childKillGrace(grace time.Duration) time.Duration {
	return grace + max(grace, time.Second) + time.Second
}

var errLineTooLong = errors.New("line over the size limit")

// lineReader reads the lines of the protocol, up to a size limit.
type lineReader struct {
	r     *bufio.Reader
	limit int
}

func newLineReader(r io.Reader, limit int) *lineReader {
	return &lineReader{r: bufio.NewReaderSize(r, 64<<10), limit: limit}
}

// read returns the next line without its newline. It fails with
// errLineTooLong for a line over the limit, and with io.ErrUnexpectedEOF for
// a last line without a newline.
func (l *lineReader) read() ([]byte, error) {
	var line []byte
	for {
		chunk, err := l.r.ReadSlice('\n')
		if len(line)+len(chunk) > l.limit+1 {
			return nil, errLineTooLong
		}
		line = append(line, chunk...)
		switch err {
		case nil:
			return line[:len(line)-1], nil
		case bufio.ErrBufferFull:
		case io.EOF:
			if len(line) == 0 {
				return nil, io.EOF
			}
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
}
