package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// callRunPython runs a tool_use block as the API returns it, and decodes the
// Result in the tool_result block that goes back to the model.
func callRunPython(t *testing.T, code string) (orochi.Result, bool) {
	t.Helper()
	input, _ := json.Marshal(map[string]string{"code": code})
	wire := `{"type":"tool_use","id":"toolu_01","name":"run_python","input":` + string(input) + `}`
	var use anthropic.ToolUseBlock
	if err := json.Unmarshal([]byte(wire), &use); err != nil {
		t.Fatal(err)
	}
	e, err := orochi.NewExecutor(orochi.ExecOptions{Stdlib: stdlib.FS, Tools: []orochi.Tool{lookupOrder}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	block, err := runTool(t.Context(), e, use)
	if err != nil {
		t.Fatalf("a Go error, not a result: %v", err)
	}
	r := block.OfToolResult
	if r == nil || r.ToolUseID != "toolu_01" || len(r.Content) != 1 || r.Content[0].OfText == nil {
		t.Fatalf("not a tool_result with one text block for toolu_01: %+v", block)
	}
	var res orochi.Result
	if err := json.Unmarshal([]byte(r.Content[0].OfText.Text), &res); err != nil {
		t.Fatalf("the result is not JSON: %v", err)
	}
	return res, r.IsError.Value
}

func TestRunPython(t *testing.T) {
	res, isError := callRunPython(t, `from tools import lookup_order
sum(lookup_order(i)["total"] for i in (1001, 1002))`)
	if res.Stop != orochi.StopFinished || res.Value != "2000" || res.ToolCalls != 2 || isError {
		t.Fatalf("got %+v (is_error %v), want finished, 2000 and 2 tool calls", res, isError)
	}
}

func TestRunPythonException(t *testing.T) {
	// An unknown order raises tools.ToolError in the code: the model gets it
	// in a tool_result, marked is_error, so that it can correct its code.
	res, isError := callRunPython(t, `from tools import lookup_order
lookup_order(42)`)
	if res.Stop != orochi.StopException || res.Exception == nil || !isError ||
		res.Exception.Type != "tools.ToolError" || !strings.Contains(res.Exception.Message, "no order 42") {
		t.Fatalf("got %+v (is_error %v), want an exception of tools.ToolError", res, isError)
	}
}

func TestToolDefinition(t *testing.T) {
	b, err := json.Marshal(runPythonTool)
	if err != nil {
		t.Fatal(err)
	}
	var def struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		InputSchema struct {
			Type     string   `json:"type"`
			Required []string `json:"required"`
		} `json:"input_schema"`
	}
	if err := json.Unmarshal(b, &def); err != nil {
		t.Fatal(err)
	}
	if def.Name != "run_python" || def.InputSchema.Type != "object" || len(def.InputSchema.Required) != 1 ||
		!strings.Contains(def.Description, "from tools import lookup_order") {
		t.Fatalf("unexpected definition: %s", b)
	}
}
