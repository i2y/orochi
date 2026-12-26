package command

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// mcpResult is what the tests read of the answer to a run_python call.
type mcpResult struct {
	Stop      string `json:"stop"`
	Value     string `json:"value"`
	Stderr    string `json:"stderr"`
	Exception *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"exception"`
}

// mcpSession runs the test binary as orochi --mcp with args, sends it a
// run_python call for each of codes, and returns the description of
// run_python and the results.
func mcpSession(t *testing.T, args []string, codes ...string) (description string, results []mcpResult) {
	t.Helper()
	var in, out, errOut bytes.Buffer
	send := func(m map[string]any) {
		m["jsonrpc"] = "2.0"
		line, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		in.Write(append(line, '\n'))
	}
	send(map[string]any{"id": 0, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "0"}}})
	send(map[string]any{"method": "notifications/initialized"})
	send(map[string]any{"id": 1, "method": "tools/list"})
	for i, code := range codes {
		send(map[string]any{"id": i + 2, "method": "tools/call", "params": map[string]any{
			"name": "run_python", "arguments": map[string]any{"code": code}}})
	}
	cmd := cpytest.Child(t, os.Args[0], append([]string{"--mcp"}, args...)...)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = &in, &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("orochi --mcp %s: %v\n%s", args, err, errOut.String())
	}
	results = make([]mcpResult, len(codes))
	answers := 0
	for line := range bytes.Lines(out.Bytes()) {
		var m struct {
			ID     int
			Result struct {
				Tools             []struct{ Name, Description string }
				StructuredContent json.RawMessage
			}
		}
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("not a message: %v\n%s", err, line)
		}
		for _, tool := range m.Result.Tools {
			if tool.Name == "run_python" {
				description = tool.Description
			}
		}
		if m.ID >= 2 {
			if err := json.Unmarshal(m.Result.StructuredContent, &results[m.ID-2]); err != nil {
				t.Fatalf("%v\n%s", err, line)
			}
			answers++
		}
	}
	if answers != len(codes) {
		t.Fatalf("%d answers to %d calls\n%s\n%s", answers, len(codes), out.String(), errOut.String())
	}
	return description, results
}

// TestMCPModules checks --allow-module: the code of the session can import the
// modules that it names and no other extension module, and a panic in one ends
// the session, not the server.
func TestMCPModules(t *testing.T) {
	codes := []string{
		"import fastgeo\nfastgeo.area(6, 7)",
		"import geo._native",
		"fastgeo.crash()",
		"'fastgeo' in globals()",
		"import fastgeo\nfastgeo.area(2, 3)",
	}
	description, got := mcpSession(t, []string{"--allow-module", "fastgeo"}, codes...)
	if want := "The code can also import these extension modules: fastgeo. "; !strings.Contains(description, want) {
		t.Errorf("the description of run_python does not say %q:\n%s", want, description)
	}
	if got[0].Value != "42" {
		t.Errorf("%q: %+v", codes[0], got[0])
	}
	if got[1].Exception == nil || got[1].Exception.Type != "ModuleNotFoundError" {
		t.Errorf("%q: %+v", codes[1], got[1])
	}
	if got[2].Stop != "crash" || !strings.Contains(got[2].Stderr, "fastgeo crashed") {
		t.Errorf("%q: %+v", codes[2], got[2])
	}
	if got[3].Value != "False" || got[4].Value != "6" {
		t.Errorf("the session after the crash: %+v, %+v", got[3], got[4])
	}

	// A module with Python files goes by the name of their package too.
	for _, name := range []string{"maps", "maps._native"} {
		description, got = mcpSession(t, []string{"--allow-module", name}, "import maps\nmaps.tiles(4)")
		if got[0].Value != "256" {
			t.Errorf("--allow-module %s: %+v", name, got[0])
		}
		if want := "The code can also import these extension modules: maps. "; !strings.Contains(description, want) {
			t.Errorf("--allow-module %s: the description of run_python does not say %q:\n%s", name, want, description)
		}
	}

	description, got = mcpSession(t, nil, codes[0])
	if strings.Contains(description, "extension modules") {
		t.Errorf("the description without --allow-module:\n%s", description)
	}
	if got[0].Exception == nil || got[0].Exception.Type != "ModuleNotFoundError" {
		t.Errorf("without --allow-module, %q: %+v", codes[0], got[0])
	}
	if s := fmt.Sprint(got); strings.Contains(s, "42") {
		t.Errorf("fastgeo ran without --allow-module: %s", s)
	}
}

// TestMCPModulesConfined checks that the operating system holds the Go code of
// a module to the sandbox of the session, as the documentation of
// --allow-module says.
func TestMCPModulesConfined(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the sandbox is not implemented on Windows")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "secret")
	if err := os.WriteFile(name, []byte("42"), 0o644); err != nil {
		t.Fatal(err)
	}
	code := fmt.Sprintf("import fastgeo\nfastgeo.slurp(%q)", name)
	_, got := mcpSession(t, []string{"--allow-module", "fastgeo"}, code)
	if got[0].Exception == nil || !strings.Contains(got[0].Exception.Message, "not permitted") && !strings.Contains(got[0].Exception.Message, "permission denied") {
		t.Errorf("without --allow-read: %+v", got[0])
	}
	_, got = mcpSession(t, []string{"--allow-module", "fastgeo", "--allow-read", dir}, code)
	if got[0].Value != "'42'" {
		t.Errorf("with --allow-read: %+v", got[0])
	}
}
