package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

type testConn struct {
	t        *testing.T
	input    *io.PipeWriter
	output   *io.PipeReader
	outputW  *io.PipeWriter
	lines    chan []byte
	serveErr chan error
	closed   bool
}

func startServer(t *testing.T, opts Options) *testConn {
	t.Helper()
	inputR, inputW := io.Pipe()
	outputR, outputW := io.Pipe()
	c := &testConn{
		t:        t,
		input:    inputW,
		output:   outputR,
		outputW:  outputW,
		lines:    make(chan []byte, 32),
		serveErr: make(chan error, 1),
	}
	go func() {
		c.serveErr <- Serve(context.Background(), inputR, outputW, opts)
	}()
	go func() {
		r := bufio.NewReader(outputR)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) != 0 {
				c.lines <- append([]byte(nil), line...)
			}
			if err != nil {
				close(c.lines)
				return
			}
		}
	}()
	t.Cleanup(c.close)
	return c
}

func (c *testConn) close() {
	if c.closed {
		return
	}
	c.closed = true
	c.input.Close()
	if err := <-c.serveErr; err != nil {
		c.t.Errorf("Serve: %v", err)
	}
	c.outputW.Close()
	c.output.Close()
}

func (c *testConn) send(t *testing.T, message string) {
	t.Helper()
	if _, err := io.WriteString(c.input, message+"\n"); err != nil {
		t.Fatalf("write to server: %v", err)
	}
}

func (c *testConn) receive(t *testing.T) []byte {
	t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			t.Fatal("the protocol output closed before a response")
		}
		return line
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for a response")
		return nil
	}
}

func requestText(id any, method string, params any) string {
	message := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		message["params"] = params
	}
	encoded, _ := json.Marshal(message)
	return string(encoded)
}

func notificationText(method string, params any) string {
	message := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		message["params"] = params
	}
	encoded, _ := json.Marshal(message)
	return string(encoded)
}

type testRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type testResponse struct {
	ID     any            `json:"id"`
	Result map[string]any `json:"result"`
	Error  *testRPCError  `json:"error"`
}

func decodeResponse(t *testing.T, line []byte) testResponse {
	t.Helper()
	var response testResponse
	if err := json.Unmarshal(line, &response); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, line)
	}
	return response
}

func call(t *testing.T, c *testConn, id any, method string, params any) testResponse {
	t.Helper()
	c.send(t, requestText(id, method, params))
	return decodeResponse(t, c.receive(t))
}

func initializeParams(version string) map[string]any {
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "mcpserver-test", "version": "0"},
	}
}

func initialize(t *testing.T, c *testConn, version string) testResponse {
	t.Helper()
	response := call(t, c, 1, "initialize", initializeParams(version))
	if response.Error != nil {
		t.Fatalf("initialize: error %d: %s", response.Error.Code, response.Error.Message)
	}
	c.send(t, notificationText("notifications/initialized", nil))
	return response
}

func initializedConn(t *testing.T, opts Options, version string) *testConn {
	t.Helper()
	c := startServer(t, opts)
	initialize(t, c, version)
	return c
}

func nestedMap(t *testing.T, value any, what string) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s is %T, want an object", what, value)
	}
	return object
}

func toolResultText(t *testing.T, response testResponse) string {
	t.Helper()
	if response.Error != nil {
		t.Fatalf("tools/call: error %d: %s", response.Error.Code, response.Error.Message)
	}
	content, ok := response.Result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("tool result has no content: %#v", response.Result)
	}
	block := nestedMap(t, content[0], "the first content block")
	if block["type"] != "text" {
		t.Fatalf("content type = %v, want text", block["type"])
	}
	text, ok := block["text"].(string)
	if !ok {
		t.Fatalf("content text is %T", block["text"])
	}
	return text
}

func toolIsError(t *testing.T, response testResponse) bool {
	t.Helper()
	isError, ok := response.Result["isError"].(bool)
	if !ok {
		t.Fatalf("tool result isError is %#v", response.Result["isError"])
	}
	return isError
}

func structured(t *testing.T, response testResponse) map[string]any {
	t.Helper()
	return nestedMap(t, response.Result["structuredContent"], "structuredContent")
}

func callPython(t *testing.T, c *testConn, id any, code string) testResponse {
	t.Helper()
	return call(t, c, id, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": code},
	})
}

func TestHandshakeVersionNegotiation(t *testing.T) {
	for _, test := range []struct {
		requested, want string
	}{
		{"2025-11-25", "2025-11-25"},
		{"2025-06-18", "2025-06-18"},
		{"2025-03-26", "2025-03-26"},
		{"2024-11-05", "2024-11-05"},
		{"1999-01-01", "2025-11-25"},
	} {
		t.Run(test.requested, func(t *testing.T) {
			c := startServer(t, Options{})
			response := initialize(t, c, test.requested)
			if got := response.Result["protocolVersion"]; got != test.want {
				t.Errorf("protocolVersion = %v, want %s", got, test.want)
			}
			capabilities := nestedMap(t, response.Result["capabilities"], "capabilities")
			tools := nestedMap(t, capabilities["tools"], "capabilities.tools")
			if tools["listChanged"] != false {
				t.Errorf("tools.listChanged = %v", tools["listChanged"])
			}
			serverInfo := nestedMap(t, response.Result["serverInfo"], "serverInfo")
			if serverInfo["name"] != "orochi" {
				t.Errorf("serverInfo.name = %v", serverInfo["name"])
			}
			if version, _ := serverInfo["version"].(string); version == "" {
				t.Errorf("serverInfo.version is empty: %#v", serverInfo)
			}
			if instructions, _ := response.Result["instructions"].(string); instructions == "" {
				t.Error("instructions is empty")
			}
		})
	}
}

func TestToolsListOutputSchemaByVersion(t *testing.T) {
	for _, test := range []struct {
		version    string
		wantSchema bool
	}{
		{"2024-11-05", false},
		{"2025-06-18", true},
	} {
		t.Run(test.version, func(t *testing.T) {
			c := initializedConn(t, Options{}, test.version)
			response := call(t, c, 2, "tools/list", nil)
			if response.Error != nil {
				t.Fatalf("tools/list: error %d: %s", response.Error.Code, response.Error.Message)
			}
			tools, ok := response.Result["tools"].([]any)
			if !ok || len(tools) != 2 {
				t.Fatalf("tools = %#v", response.Result["tools"])
			}
			seen := map[string]bool{}
			for _, item := range tools {
				tool := nestedMap(t, item, "a tool")
				name, _ := tool["name"].(string)
				seen[name] = true
				if tool["title"] == "" || tool["description"] == "" {
					t.Errorf("%s has no title or description", name)
				}
				if nestedMap(t, tool["inputSchema"], name+".inputSchema")["type"] != "object" {
					t.Errorf("%s inputSchema is not an object schema", name)
				}
				_, hasSchema := tool["outputSchema"]
				if name == "run_python" && hasSchema != test.wantSchema {
					t.Errorf("run_python outputSchema present = %v, want %v", hasSchema, test.wantSchema)
				}
			}
			if !seen["run_python"] || !seen["reset"] {
				t.Errorf("tool names: %v", seen)
			}
		})
	}
}

func TestRunPythonValueAndStdout(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")

	response := callPython(t, c, 2, "21 * 2")
	if toolIsError(t, response) {
		t.Fatalf("run_python isError:\n%s", toolResultText(t, response))
	}
	if got := structured(t, response)["value"]; got != "42" {
		t.Errorf("value = %v, want 42", got)
	}
	text := toolResultText(t, response)
	if !strings.Contains(text, "stop: finished\n") || !strings.Contains(text, "value:\n42\n") {
		t.Errorf("text result:\n%s", text)
	}

	response = callPython(t, c, 3, "print('hello')")
	if got := structured(t, response)["stdout"]; got != "hello\n" {
		t.Errorf("stdout = %q, want hello", got)
	}
	if !strings.Contains(toolResultText(t, response), "stdout:\nhello\n") {
		t.Errorf("text result:\n%s", toolResultText(t, response))
	}
}

func TestRunPythonStatePersists(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	callPython(t, c, 2, "x = 40")
	response := callPython(t, c, 3, "x + 2")
	if got := structured(t, response)["value"]; got != "42" {
		t.Errorf("value = %v, want 42", got)
	}
}

func TestRunPythonException(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	response := callPython(t, c, 2, "def f():\n    raise ValueError('bad')\nf()")
	if !toolIsError(t, response) {
		t.Fatal("an exception did not set isError")
	}
	text := toolResultText(t, response)
	if !strings.Contains(text, "traceback:\n") || !strings.Contains(text, "ValueError: bad") {
		t.Errorf("text result:\n%s", text)
	}
	result := structured(t, response)
	if result["stop"] != "exception" {
		t.Errorf("stop = %v, want exception", result["stop"])
	}
	exception := nestedMap(t, result["exception"], "exception")
	if exception["type"] != "ValueError" || !strings.Contains(exception["traceback"].(string), "ValueError: bad") {
		t.Errorf("exception = %#v", exception)
	}
}

func TestRunPythonTimeout(t *testing.T) {
	opts := Options{}
	opts.Exec.Limits.Timeout = 100 * time.Millisecond
	c := initializedConn(t, opts, "2025-11-25")
	response := callPython(t, c, 2, "while True: pass")
	if !toolIsError(t, response) {
		t.Fatal("a timeout did not set isError")
	}
	if got := structured(t, response)["stop"]; got != "time" {
		t.Errorf("stop = %v, want time", got)
	}
	if !strings.Contains(toolResultText(t, response), "stop: time\n") {
		t.Errorf("text result:\n%s", toolResultText(t, response))
	}
}

func TestRunPythonCancellation(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	c.send(t, requestText(10, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": "while True: pass"},
	}))
	// Give the worker time to start the call, so that this tests the
	// cancellation of a running Execute rather than only a queued one.
	time.Sleep(50 * time.Millisecond)
	c.send(t, notificationText("notifications/cancelled", map[string]any{"requestId": 10, "reason": "test cancellation"}))
	c.send(t, requestText(11, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": "print('after')"},
	}))

	response := decodeResponse(t, c.receive(t))
	if response.ID != float64(11) {
		t.Fatalf("first response id = %#v, want 11; the cancelled request got a response", response.ID)
	}
	if got := structured(t, response)["stdout"]; got != "after\n" {
		t.Errorf("stdout of the next call = %q", got)
	}
	select {
	case extra := <-c.lines:
		t.Fatalf("unexpected response after the cancelled call: %s", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestQueuedCallCancellation(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	c.send(t, requestText(20, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": "while True: pass"},
	}))
	c.send(t, requestText(21, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": "print('queued')"},
	}))
	time.Sleep(50 * time.Millisecond)
	c.send(t, notificationText("notifications/cancelled", map[string]any{"requestId": 21}))
	c.send(t, notificationText("notifications/cancelled", map[string]any{"requestId": 20}))
	c.send(t, requestText(22, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": "print('after')"},
	}))

	response := decodeResponse(t, c.receive(t))
	if response.ID != float64(22) {
		t.Fatalf("first response id = %#v, want 22; a cancelled request got a response", response.ID)
	}
	if got := structured(t, response)["stdout"]; got != "after\n" {
		t.Errorf("stdout after the queued cancellation = %q", got)
	}
}

func TestReset(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	callPython(t, c, 2, "x = 7")
	response := call(t, c, 3, "tools/call", map[string]any{"name": "reset", "arguments": map[string]any{}})
	if toolIsError(t, response) {
		t.Fatalf("reset isError:\n%s", toolResultText(t, response))
	}
	response = callPython(t, c, 4, "x")
	if !toolIsError(t, response) {
		t.Fatal("x survived reset")
	}
	exception := nestedMap(t, structured(t, response)["exception"], "exception")
	if exception["type"] != "NameError" {
		t.Errorf("exception type = %v, want NameError", exception["type"])
	}
}

func TestConcurrentCallsRunInArrivalOrder(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	first := "import time\norder = []\norder.append('start1')\ntime.sleep(0.1)\norder.append('end1')"
	second := "order.append('second')"
	c.send(t, requestText(2, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": first}}))
	c.send(t, requestText(3, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": second}}))

	response := decodeResponse(t, c.receive(t))
	if response.ID != float64(2) {
		t.Fatalf("first response id = %#v, want 2", response.ID)
	}
	response = decodeResponse(t, c.receive(t))
	if response.ID != float64(3) {
		t.Fatalf("second response id = %#v, want 3", response.ID)
	}
	if toolIsError(t, response) {
		t.Fatalf("the second call ran before the first initialized order:\n%s", toolResultText(t, response))
	}
	response = callPython(t, c, 4, "order")
	if got, want := structured(t, response)["value"], "['start1', 'end1', 'second']"; got != want {
		t.Errorf("order value = %v, want %s", got, want)
	}
}

func TestEOFDrainsQueuedCalls(t *testing.T) {
	var input strings.Builder
	for _, message := range []string{
		requestText(1, "initialize", initializeParams("2025-11-25")),
		notificationText("notifications/initialized", nil),
		requestText(2, "tools/call", map[string]any{
			"name":      "run_python",
			"arguments": map[string]any{"code": "print('eof')"},
		}),
	} {
		input.WriteString(message)
		input.WriteByte('\n')
	}
	var output bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(input.String()), &output, Options{}); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("EOF session produced %d lines, want 2: %q", len(lines), output.String())
	}
	response := decodeResponse(t, []byte(lines[1]))
	if response.ID != float64(2) || structured(t, response)["stdout"] != "eof\n" {
		t.Fatalf("response after EOF: %#v", response)
	}
}

func TestCancellationAfterEOFStopsTheRunningCall(t *testing.T) {
	var input strings.Builder
	for _, message := range []string{
		requestText(1, "initialize", initializeParams("2025-11-25")),
		notificationText("notifications/initialized", nil),
		requestText(2, "tools/call", map[string]any{
			"name":      "run_python",
			"arguments": map[string]any{"code": "while True: pass"},
		}),
	} {
		input.WriteString(message)
		input.WriteByte('\n')
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, strings.NewReader(input.String()), io.Discard, Options{})
	}()
	// Let input reach EOF and the call start. Cancellation after EOF is the
	// stdio shutdown sequence of a client that closes stdin and then sends
	// SIGTERM because the server is still busy.
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop the running call after cancellation")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestOutputErrorIsReturned(t *testing.T) {
	input := strings.NewReader(requestText(1, "initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	}) + "\n")
	if err := Serve(context.Background(), input, failingWriter{}, Options{}); err == nil {
		t.Fatal("Serve returned nil after the protocol output failed")
	}
}

func TestProtocolErrorsAndPing(t *testing.T) {
	c := startServer(t, Options{})

	invalidInitialize := initializeParams("2025-11-25")
	invalidInitialize["protocolVersion"] = nil
	response := call(t, c, 0, "initialize", invalidInitialize)
	if response.Error == nil || response.Error.Code != -32602 {
		t.Fatalf("initialize with a null protocolVersion: %#v", response.Error)
	}

	response = call(t, c, 1, "tools/list", nil)
	if response.Error == nil || response.Error.Code != -32600 {
		t.Fatalf("tools/list before initialize: %#v", response.Error)
	}
	response = call(t, c, 2, "ping", nil)
	if response.Error != nil || len(response.Result) != 0 {
		t.Fatalf("ping before initialize: %#v", response)
	}
	initialize(t, c, "2025-11-25")

	response = call(t, c, "ping-string", "ping", nil)
	if response.Error != nil || response.ID != "ping-string" || len(response.Result) != 0 {
		t.Fatalf("ping with a string id: %#v", response)
	}

	response = call(t, c, 4, "no/such.method", nil)
	if response.Error == nil || response.Error.Code != -32601 {
		t.Fatalf("unknown method: %#v", response.Error)
	}
	c.send(t, `{"jsonrpc":"2.0","id":5,"method":null}`)
	response = decodeResponse(t, c.receive(t))
	if response.Error == nil || response.Error.Code != -32600 {
		t.Fatalf("null method response: %#v", response.Error)
	}
	c.send(t, `{not json`)
	line := c.receive(t)
	response = decodeResponse(t, line)
	if response.Error == nil || response.Error.Code != -32700 || response.ID != nil {
		t.Fatalf("parse error response: %#v", response)
	}
}

func TestDuplicateActiveRequestID(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	c.send(t, requestText(30, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": "while True: pass"},
	}))
	// Let the first call start, then use its id again while it is active.
	time.Sleep(50 * time.Millisecond)
	response := call(t, c, 30, "tools/call", map[string]any{
		"name":      "run_python",
		"arguments": map[string]any{"code": "print('duplicate')"},
	})
	if response.Error == nil || response.Error.Code != -32600 {
		t.Fatalf("duplicate active id: %#v", response.Error)
	}
	response = call(t, c, 30, "ping", nil)
	if response.Error == nil || response.Error.Code != -32600 {
		t.Fatalf("duplicate active id on ping: %#v", response.Error)
	}

	c.send(t, notificationText("notifications/cancelled", map[string]any{"requestId": 30}))
	response = callPython(t, c, 31, "print('after')")
	if got := structured(t, response)["stdout"]; got != "after\n" {
		t.Errorf("stdout after cancelling the original = %q", got)
	}
}

func TestInvalidRunPythonArgumentsAreToolErrors(t *testing.T) {
	c := initializedConn(t, Options{}, "2025-11-25")
	response := call(t, c, 99, "tools/call", map[string]any{"name": "no_such_tool", "arguments": map[string]any{}})
	if response.Error == nil || response.Error.Code != -32602 {
		t.Fatalf("unknown tool: %#v", response.Error)
	}
	for i, arguments := range []any{
		map[string]any{},
		map[string]any{"code": 3},
		map[string]any{"code": nil},
		"not an object",
		[]any{},
	} {
		response := call(t, c, i+2, "tools/call", map[string]any{"name": "run_python", "arguments": arguments})
		if response.Error != nil {
			t.Fatalf("invalid arguments were a JSON-RPC error: %#v", response.Error)
		}
		if !toolIsError(t, response) || !strings.Contains(toolResultText(t, response), "run_python") {
			t.Errorf("arguments %#v: %#v", arguments, response.Result)
		}
	}
	// A field beside code, such as one a model adds on its own, is ignored.
	response = call(t, c, 20, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": "6 * 7", "language": "python"}})
	if response.Error != nil || toolIsError(t, response) || !strings.Contains(toolResultText(t, response), "42") {
		t.Errorf("extra argument: %#v %#v", response.Error, response.Result)
	}
}

// TestToolsInDescription checks that the description of run_python lists
// the host tools, and that the code can call them.
func TestToolsInDescription(t *testing.T) {
	lookup := orochi.Tool{
		Name:        "lookup_order",
		Description: "lookup_order(order_id) returns the order\nas a dict.",
		Params:      []string{"order_id"},
		Call: func(ctx context.Context, args string) (string, error) {
			return `{"id": 1001, "total": 1200}`, nil
		},
	}
	cancel := orochi.Tool{Name: "cancel", Description: "Cancels an order.", Params: []string{"order_id"}, Call: lookup.Call}
	wait := orochi.Tool{Name: "wait_order", Description: "Waits for an order.", Params: []string{"order_id"}, Call: lookup.Call, Async: true}
	c := initializedConn(t, Options{Exec: orochi.ExecOptions{Tools: []orochi.Tool{lookup, cancel, wait}}}, "2025-11-25")
	response := call(t, c, 2, "tools/list", map[string]any{})
	tools, _ := response.Result["tools"].([]any)
	if len(tools) == 0 {
		t.Fatalf("tools/list: %#v", response.Result)
	}
	description, _ := tools[0].(map[string]any)["description"].(string)
	for _, want := range []string{"The module tools has functions of the host", "lookup_order(order_id): lookup_order(order_id) returns the order as a dict; cancel(order_id): Cancels an order; await wait_order(order_id): Waits for an order. A failure of one raises tools.ToolError. ", "tool calls"} {
		if !strings.Contains(description, want) {
			t.Errorf("description has no %q: %s", want, description)
		}
	}
	response = call(t, c, 3, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": "from tools import lookup_order\nlookup_order(1001)['total']"}})
	if toolIsError(t, response) || !strings.Contains(toolResultText(t, response), "1200") {
		t.Errorf("call of the tool: %#v", response.Result)
	}
	response = call(t, c, 4, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": "from tools import wait_order\n(await wait_order(1001))['total']"}})
	if toolIsError(t, response) || !strings.Contains(toolResultText(t, response), "1200") {
		t.Errorf("await of the tool: %#v", response.Result)
	}
}

// TestLenientRequests checks what the server accepts beyond the letter of
// the specification: blank lines, an initialize without clientInfo or
// capabilities, and a ping with params.
func TestLenientRequests(t *testing.T) {
	c := startServer(t, Options{})
	c.send(t, "")
	c.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	response := decodeResponse(t, c.receive(t))
	if response.Error != nil || response.Result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize without clientInfo: %#v %#v", response.Error, response.Result)
	}
	response = call(t, c, 2, "ping", map[string]any{"_meta": map[string]any{"progressToken": "p"}})
	if response.Error != nil {
		t.Fatalf("ping with _meta: %#v", response.Error)
	}
}

func TestBatch(t *testing.T) {
	t.Run("accepted for 2025-03-26", func(t *testing.T) {
		c := initializedConn(t, Options{}, "2025-03-26")
		c.send(t, `[{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"run_python","arguments":{"code":"1 + 1"}}},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":11,"method":"ping"}]`)
		line := c.receive(t)
		if line[0] != '[' {
			t.Fatalf("batch response is not an array: %s", line)
		}
		var responses []testResponse
		if err := json.Unmarshal(line, &responses); err != nil {
			t.Fatalf("batch response is not valid JSON: %v", err)
		}
		if len(responses) != 2 {
			t.Fatalf("batch produced %d responses, want 2: %s", len(responses), line)
		}
		if responses[0].ID != float64(10) || responses[1].ID != float64(11) {
			t.Errorf("batch response ids: %v, %v", responses[0].ID, responses[1].ID)
		}
		if !strings.Contains(toolResultText(t, responses[0]), "value:\n2\n") {
			t.Errorf("batch run_python result:\n%s", toolResultText(t, responses[0]))
		}
	})

	t.Run("rejected for newer versions", func(t *testing.T) {
		c := initializedConn(t, Options{}, "2025-11-25")
		c.send(t, `[{"jsonrpc":"2.0","id":10,"method":"ping"}]`)
		line := c.receive(t)
		if line[0] == '[' {
			t.Fatalf("a batch was answered as a batch under 2025-11-25: %s", line)
		}
		response := decodeResponse(t, line)
		if response.Error == nil || response.Error.Code != -32600 {
			t.Errorf("batch rejection: %#v", response.Error)
		}
	})
}

func TestOldProtocolHasNoStructuredContent(t *testing.T) {
	c := initializedConn(t, Options{}, "2024-11-05")
	response := callPython(t, c, 2, "1 + 1")
	if _, present := response.Result["structuredContent"]; present {
		t.Errorf("2024-11-05 result has structuredContent: %#v", response.Result)
	}
	if !strings.Contains(toolResultText(t, response), "value:\n2\n") {
		t.Errorf("text result:\n%s", toolResultText(t, response))
	}
}
