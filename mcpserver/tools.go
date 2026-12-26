package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/i2y/orochi"
)

// runJob performs the tool call of one queued job and makes its JSON-RPC
// response. The worker is the only goroutine that uses s.exec, so the
// session never runs two Executes at once and reset cannot race one.
func (s *server) runJob(j *job) []byte {
	var result map[string]any
	switch j.tool {
	case "run_python":
		result = s.runPython(j.arguments, j.ctx, s.structuredResults())
	case "reset":
		result = s.reset()
	default:
		result = toolErrorResult("unknown tool " + j.tool)
	}
	return successResponse(j.id, result)
}

func (s *server) runPython(arguments json.RawMessage, ctx context.Context, structured bool) map[string]any {
	code, message := pythonCodeArgument(arguments)
	if message != "" {
		return toolErrorResult(message)
	}
	res, err := s.exec.Execute(ctx, code)
	if err != nil {
		return toolErrorResult("run_python could not execute the code: " + err.Error())
	}

	if res.Crash != nil {
		stack := ""
		if internal := (*orochi.InternalError)(nil); errors.As(res.Crash, &internal) {
			stack = "\n" + strings.TrimRight(string(internal.Stack), "\n")
		}
		s.logf("the session was lost: %v%s", res.Crash, stack)
	}

	result := toolTextResult(formatResult(res), resultIsError(res))
	if structured {
		encoded, err := json.Marshal(res)
		if err == nil {
			result["structuredContent"] = json.RawMessage(encoded)
		}
	}
	return result
}

func pythonCodeArgument(arguments json.RawMessage) (code, message string) {
	if len(arguments) == 0 {
		return "", "run_python requires an arguments object with a string field \"code\""
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(arguments, &object) != nil || object == nil {
		return "", "run_python arguments must be an object with a string field \"code\""
	}
	raw, present := object["code"]
	if !present {
		return "", "run_python requires a string field \"code\""
	}
	var validString bool
	code, validString = jsonString(raw)
	if !validString {
		return "", "run_python field \"code\" must be a string"
	}
	return code, ""
}

func (s *server) reset() map[string]any {
	replacement, err := orochi.NewExecutor(s.opts.Exec)
	if err != nil {
		return toolErrorResult("reset could not start a fresh session: " + err.Error())
	}
	old := s.exec
	s.exec = replacement
	if err := old.Close(); err != nil {
		return toolErrorResult("reset started a fresh session, but closing the old one failed: " + err.Error())
	}
	return toolTextResult("reset: ok\n", false)
}

func resultIsError(res *orochi.Result) bool {
	switch res.Stop {
	case orochi.StopFinished:
		return false
	case orochi.StopExit:
		return res.ExitCode != 0
	default:
		return true
	}
}

func toolErrorResult(message string) map[string]any {
	return toolTextResult("error: "+message+"\n", true)
}

func toolTextResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []any{
			map[string]any{"type": "text", "text": text},
		},
		"isError": isError,
	}
}

// formatResult is the model-readable text of a Result. The structured
// form carries the exact fields on newer protocol versions; this text is
// labelled plainly rather than being another copy of the JSON.
func formatResult(res *orochi.Result) string {
	var out strings.Builder
	fmt.Fprintf(&out, "stop: %s\n", res.Stop)
	writeOutputBlock(&out, "stdout", res.Stdout)
	writeOutputBlock(&out, "stderr", res.Stderr)
	writeOutputBlock(&out, "value", res.Value)
	if res.Stop == orochi.StopExit {
		fmt.Fprintf(&out, "exit code: %d\n", res.ExitCode)
	}
	if res.Exception != nil {
		detail := res.Exception.Type
		if detail != "" && res.Exception.Message != "" {
			detail += ": " + res.Exception.Message
		} else if detail == "" {
			detail = res.Exception.Message
		}
		if detail != "" {
			fmt.Fprintf(&out, "exception: %s\n", detail)
		}
		if res.Exception.Traceback != "" {
			writeOutputBlock(&out, "traceback", res.Exception.Traceback)
		}
	}
	if res.Hint != "" {
		writeOutputBlock(&out, "hint", res.Hint)
	}
	if res.OutputDropped != 0 {
		fmt.Fprintf(&out, "output truncated: %d bytes dropped after the output limit\n", res.OutputDropped)
	}
	if res.ValueTruncated {
		out.WriteString("value truncated: the value was cut at the output limit\n")
	}
	return out.String()
}

func writeOutputBlock(out *strings.Builder, label, text string) {
	if text == "" {
		return
	}
	fmt.Fprintf(out, "%s:\n%s", label, text)
	if !strings.HasSuffix(text, "\n") {
		out.WriteByte('\n')
	}
}

func (s *server) toolDefinitions() []map[string]any {
	run := map[string]any{
		"name":        "run_python",
		"title":       "Run Python",
		"description": runPythonDescription(s.opts.Exec),
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"code": map[string]any{
					"type":        "string",
					"description": "Python source code to execute in the persistent session.",
				},
			},
			"required":             []string{"code"},
			"additionalProperties": false,
		},
	}
	if s.structuredResults() {
		run["outputSchema"] = resultOutputSchema()
	}
	reset := map[string]any{
		"name":        "reset",
		"title":       "Reset Python session",
		"description": "Reset the Python session. The next run_python call uses a fresh interpreter, so variables, imports and open files from the previous session are gone.",
		// The MCP tools specification recommends this form for a tool
		// with no parameters.
		"inputSchema": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
		},
	}
	return []map[string]any{run, reset}
}

func runPythonDescription(exec orochi.ExecOptions) string {
	return "Run Python 3.15 code with its standard library; no third-party packages are installed. " +
		"State persists between calls as in a notebook (variables, imports and files) until reset, and the value of the last expression is returned. Top-level await works. " +
		toolsDescription(exec) + modulesDescription(exec) + sandboxDescription(exec) + " " + limitsDescription(exec)
}

// toolsDescription tells the model about the host tools that its code can
// call, so that it does not have to guess their names and parameters.
func toolsDescription(exec orochi.ExecOptions) string {
	if len(exec.Tools) == 0 {
		return ""
	}
	module := exec.ToolModule
	if module == "" {
		module = "tools"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The module %s has functions of the host, which the code calls as Python functions:", module)
	for i, t := range exec.Tools {
		if i > 0 {
			b.WriteString(";")
		}
		if t.Async {
			b.WriteString(" await")
		}
		params := "**kwargs"
		if len(t.Params) > 0 {
			params = strings.Join(t.Params, ", ")
		}
		fmt.Fprintf(&b, " %s(%s)", t.Name, params)
		// The ";" and the "." below end the entry, without a period of its own.
		if d := strings.TrimSuffix(strings.Join(strings.Fields(t.Description), " "), "."); d != "" {
			b.WriteString(": " + d)
		}
	}
	fmt.Fprintf(&b, ". A failure of one raises %s.ToolError. ", module)
	return b.String()
}

// modulesDescription names the modules written in Go that the code can import.
func modulesDescription(exec orochi.ExecOptions) string {
	if len(exec.Modules) == 0 {
		return ""
	}
	var names []string
	for _, m := range exec.Modules {
		if packages := m.Packages(); packages != nil {
			names = append(names, packages...) // which import the module
		} else {
			names = append(names, m.Name())
		}
	}
	return "The code can also import these extension modules: " + strings.Join(names, ", ") + ". "
}

func sandboxDescription(exec orochi.ExecOptions) string {
	if exec.NoSandbox {
		return "Sandbox: disabled; the code has all the rights of the server process."
	}
	sandbox := exec.Sandbox
	if sandbox == nil {
		sandbox = &orochi.Sandbox{}
	}
	list := func(values []string) string {
		if len(values) == 0 {
			return "none"
		}
		return strings.Join(values, ", ")
	}
	subprocesses := "not allowed"
	if sandbox.Exec {
		subprocesses = "allowed"
	}
	writeNote := ""
	if len(sandbox.Write) != 0 {
		writeNote = " (write access includes read access)"
	}
	return fmt.Sprintf("Sandbox: read access %s; write access %s%s; network access %s; subprocesses %s.",
		list(sandbox.Read), list(sandbox.Write), writeNote, list(sandbox.Net), subprocesses)
}

func limitsDescription(exec orochi.ExecOptions) string {
	limits := exec.Limits
	var parts []string
	switch {
	case limits.Timeout < 0:
		parts = append(parts, "no time limit")
	case limits.Timeout == 0:
		parts = append(parts, "time limit "+orochi.DefaultTimeout.String())
	default:
		parts = append(parts, "time limit "+limits.Timeout.String())
	}
	if limits.MaxSteps > 0 {
		parts = append(parts, fmt.Sprintf("at most %d steps", limits.MaxSteps))
	}
	maxOutput := limits.MaxOutput
	if maxOutput == 0 {
		maxOutput = orochi.DefaultMaxOutput
	}
	parts = append(parts, fmt.Sprintf("stdout and stderr kept to %d bytes", maxOutput))
	// The limits of the host tools matter only to code that has some.
	if len(exec.Tools) > 0 {
		switch toolCalls := limits.MaxToolCalls; {
		case toolCalls == 0:
			parts = append(parts, fmt.Sprintf("at most %d tool calls", orochi.DefaultMaxToolCalls))
		case toolCalls > 0:
			parts = append(parts, fmt.Sprintf("at most %d tool calls", toolCalls))
		}
		switch resultSize := limits.MaxResultSize; {
		case resultSize == 0:
			parts = append(parts, fmt.Sprintf("tool results of at most %d bytes in all", orochi.DefaultMaxResultSize))
		case resultSize > 0:
			parts = append(parts, fmt.Sprintf("tool results of at most %d bytes in all", resultSize))
		}
	}
	return "Limits: " + strings.Join(parts, "; ") + "."
}

func resultOutputSchema() map[string]any {
	integer := func(description string) map[string]any {
		return map[string]any{"type": "integer", "description": description}
	}
	str := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"stop": map[string]any{
				"type":        "string",
				"description": "Why the code stopped.",
				"enum":        []string{"finished", "exception", "exit", "memory", "time", "cancelled", "steps", "tool_calls", "result_size"},
			},
			"stdout":          str("What the code wrote to stdout, up to the output limit."),
			"stderr":          str("What the code wrote to stderr, up to the output limit."),
			"output_dropped":  integer("Bytes of output dropped after the output limit."),
			"value":           str("repr() of the value of the last expression, when there is one."),
			"value_truncated": map[string]any{"type": "boolean", "description": "Whether value was cut at the output limit."},
			"exception": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type":           str("The exception type as the traceback names it."),
					"message":        str("str() of the exception."),
					"traceback":      str("The formatted traceback."),
					"missing_module": str("The module named by a ModuleNotFoundError."),
				},
				"required":             []string{"type", "message", "traceback"},
				"additionalProperties": false,
			},
			"hint":           str("Advice for rewriting the code, when orochi has one."),
			"exit_code":      integer("The exit code of SystemExit."),
			"duration_ns":    integer("The wall time of the execution in nanoseconds."),
			"steps":          integer("Steps taken, counted only under a step budget."),
			"tool_calls":     integer("The number of tool calls the code made."),
			"result_size":    integer("Bytes of output and tool results produced."),
			"process_memory": integer("Bytes of process memory in use when the execution ended."),
		},
		"required":             []string{"stop", "stdout", "stderr", "duration_ns", "steps", "tool_calls", "result_size", "process_memory"},
		"additionalProperties": false,
	}
}
