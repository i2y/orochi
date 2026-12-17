package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseMCPFlags(t *testing.T) {
	opts, err := parseMCPFlags([]string{
		"--allow-read", "read-a",
		"--allow-read=read-b",
		"--allow-write", "write",
		"--allow-net", "example.com:443",
		"--allow-exec",
		"--timeout", "2s",
		"--max-steps", "1000",
		"--max-output", "4096",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parseMCPFlags: %v", err)
	}
	if opts.NoSandbox || opts.Sandbox == nil {
		t.Fatalf("sandbox options: %#v", opts)
	}
	if got := strings.Join(opts.Sandbox.Read, ","); got != "read-a,read-b" {
		t.Errorf("Read = %q", got)
	}
	if got := strings.Join(opts.Sandbox.Write, ","); got != "write" {
		t.Errorf("Write = %q", got)
	}
	if got := strings.Join(opts.Sandbox.Net, ","); got != "example.com:443" {
		t.Errorf("Net = %q", got)
	}
	if !opts.Sandbox.Exec {
		t.Error("Exec is false")
	}
	if opts.Limits.Timeout != 2*time.Second || opts.Limits.MaxSteps != 1000 || opts.Limits.MaxOutput != 4096 {
		t.Errorf("Limits = %#v", opts.Limits)
	}

	opts, err = parseMCPFlags([]string{"--no-sandbox"}, io.Discard)
	if err != nil || !opts.NoSandbox || opts.Sandbox != nil {
		t.Errorf("--no-sandbox: opts %#v, err %v", opts, err)
	}
	if _, err := parseMCPFlags([]string{"--no-sandbox", "--allow-exec"}, io.Discard); err == nil {
		t.Error("contradictory sandbox flags were accepted")
	}
	if _, err := parseMCPFlags([]string{"positional"}, io.Discard); err == nil {
		t.Error("a positional argument was accepted")
	}

	var help bytes.Buffer
	if _, err := parseMCPFlags([]string{"--help"}, &help); err != flag.ErrHelp {
		t.Errorf("--help error = %v, want flag.ErrHelp", err)
	}
	for _, text := range []string{"--allow-read PATH", "--allow-write PATH", "--allow-net HOST[:PORT]", "--timeout DURATION", "--max-steps N", "--max-output BYTES"} {
		if !strings.Contains(help.String(), text) {
			t.Errorf("help does not contain %q:\n%s", text, help.String())
		}
	}
}

// TestMCPStdoutIsProtocol starts the command as an MCP server and checks
// that Python cannot corrupt its stdout by writing fd 1 directly: the
// protection points that descriptor at stderr and keeps the protocol on
// the client's original stdout.
func TestMCPStdoutIsProtocol(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fd-1 protection test uses unix descriptors")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "--mcp")
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	type output struct {
		lines [][]byte
		err   error
	}
	outputDone := make(chan output, 1)
	go func() {
		reader := bufio.NewReader(stdout)
		var out output
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) != 0 {
				out.lines = append(out.lines, append([]byte(nil), bytes.TrimSpace(line)...))
			}
			if err != nil {
				if err != io.EOF {
					out.err = err
				}
				outputDone <- out
				return
			}
		}
	}()

	initialize := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "orochi-test", "version": "0"},
		},
	}
	initialized := map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}
	call := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "run_python",
			"arguments": map[string]any{"code": "import os; os.write(1, b'junk\\n'); print('ok')"},
		},
	}
	var input strings.Builder
	for _, message := range []map[string]any{initialize, initialized, call} {
		encoded, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		input.Write(encoded)
		input.WriteByte('\n')
	}
	if _, err := io.WriteString(stdin, input.String()); err != nil {
		t.Fatalf("write protocol input: %v", err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatalf("close protocol input: %v", err)
	}

	out := <-outputDone
	if err := cmd.Wait(); err != nil {
		t.Fatalf("orochi --mcp: %v\nstderr:\n%s", err, stderr.String())
	}
	if ctx.Err() != nil {
		t.Fatalf("orochi --mcp timed out\nstderr:\n%s", stderr.String())
	}
	if out.err != nil {
		t.Fatalf("read protocol output: %v", out.err)
	}
	if len(out.lines) == 0 {
		t.Fatalf("no protocol output\nstderr:\n%s", stderr.String())
	}

	type envelope struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   any             `json:"error"`
	}
	var runResult json.RawMessage
	for i, line := range out.lines {
		var message envelope
		if err := json.Unmarshal(line, &message); err != nil {
			t.Fatalf("stdout line %d is not a JSON-RPC message: %v\n%s", i+1, err, line)
		}
		if message.JSONRPC != "2.0" {
			t.Fatalf("stdout line %d has jsonrpc %q", i+1, message.JSONRPC)
		}
		if message.ID == float64(2) {
			runResult = message.Result
		}
	}
	if runResult == nil {
		t.Fatalf("no response to the run_python call; lines: %q", out.lines)
	}
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Structured struct {
			Stdout string `json:"stdout"`
		} `json:"structuredContent"`
	}
	if err := json.Unmarshal(runResult, &result); err != nil {
		t.Fatalf("run_python result is not valid: %v", err)
	}
	if result.Structured.Stdout != "ok\n" {
		t.Fatalf("run_python stdout = %q, want ok", result.Structured.Stdout)
	}
	if len(result.Content) == 0 || !strings.Contains(result.Content[0].Text, "ok") {
		t.Fatalf("run_python content does not contain ok: %#v", result.Content)
	}
	if !strings.Contains(stderr.String(), "junk\n") {
		t.Errorf("the direct fd-1 write did not go to stderr; stderr:\n%s", stderr.String())
	}
}

// TestMCPSignalCancelsRunningCall checks the command's signal wiring: a
// SIGTERM during a call cancels it, closes the session, and exits 0
// without answering the cancelled request.
func TestMCPSignalCancelsRunningCall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the signal test uses unix process signals")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "--mcp")
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	type output struct {
		data []byte
		err  error
	}
	outputDone := make(chan output, 1)
	go func() {
		data, err := io.ReadAll(stdout)
		outputDone <- output{data: data, err: err}
	}()

	initialize := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "orochi-test", "version": "0"},
		},
	}
	initialized := map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}
	call := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "run_python",
			"arguments": map[string]any{"code": "while True: pass"},
		},
	}
	for _, message := range []map[string]any{initialize, initialized, call} {
		encoded, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stdin.Write(append(encoded, '\n')); err != nil {
			t.Fatalf("write protocol input: %v", err)
		}
	}
	// Give the worker time to start the infinite loop. When it has not,
	// the signal still drops the queued call, which is also correct.
	time.Sleep(100 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	waitErr := cmd.Wait()
	stdin.Close()
	protocolOut := <-outputDone
	out, readErr := protocolOut.data, protocolOut.err
	if waitErr != nil {
		t.Fatalf("orochi --mcp after SIGTERM: %v\nstderr:\n%s", waitErr, stderr.String())
	}
	if readErr != nil {
		t.Fatalf("read protocol output: %v", readErr)
	}
	if ctx.Err() != nil {
		t.Fatalf("orochi --mcp did not exit after SIGTERM\nstderr:\n%s", stderr.String())
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte{'\n'})
	if len(lines) != 1 {
		t.Fatalf("SIGTERM session produced %d stdout lines, want only initialize: %q", len(lines), out)
	}
	var response struct {
		ID any `json:"id"`
	}
	if err := json.Unmarshal(lines[0], &response); err != nil || response.ID != float64(1) {
		t.Fatalf("the one response is not the initialize response: %q, error %v", lines[0], err)
	}
}
