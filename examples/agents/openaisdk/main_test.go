package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
	"github.com/openai/openai-go/v4/responses"
)

// callRunPython runs a function_call item as the API returns it, and decodes
// the Result in the function_call_output item that goes back to the model.
func callRunPython(t *testing.T, code string) orochi.Result {
	t.Helper()
	args, _ := json.Marshal(map[string]string{"code": code})
	wire, _ := json.Marshal(map[string]string{
		"type": "function_call", "call_id": "call_01", "name": "run_python", "arguments": string(args),
	})
	var call responses.ResponseFunctionToolCall
	if err := json.Unmarshal(wire, &call); err != nil {
		t.Fatal(err)
	}
	e, err := orochi.NewExecutor(orochi.ExecOptions{Stdlib: stdlib.FS, Tools: []orochi.Tool{lookupOrder}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	item, err := runTool(t.Context(), e, call)
	if err != nil {
		t.Fatalf("a Go error, not a result: %v", err)
	}
	o := item.OfFunctionCallOutput
	if o == nil || o.CallID.Value != "call_01" || !o.Output.OfString.Valid() {
		t.Fatalf("not a function_call_output with a string for call_01: %+v", item)
	}
	var res orochi.Result
	if err := json.Unmarshal([]byte(o.Output.OfString.Value), &res); err != nil {
		t.Fatalf("the result is not JSON: %v", err)
	}
	return res
}

func TestRunPython(t *testing.T) {
	res := callRunPython(t, `from tools import lookup_order
sum(lookup_order(i)["total"] for i in (1001, 1002))`)
	if res.Stop != orochi.StopFinished || res.Value != "2000" || res.ToolCalls != 2 {
		t.Fatalf("got %+v, want finished, 2000 and 2 tool calls", res)
	}
}

func TestRunPythonException(t *testing.T) {
	// An unknown order raises tools.ToolError in the code: the model gets it
	// in the function's output, so that it can correct its code.
	res := callRunPython(t, `from tools import lookup_order
lookup_order(42)`)
	if res.Stop != orochi.StopException || res.Exception == nil ||
		res.Exception.Type != "tools.ToolError" || !strings.Contains(res.Exception.Message, "no order 42") {
		t.Fatalf("got %+v, want an exception of tools.ToolError", res)
	}
}

func TestToolDefinition(t *testing.T) {
	b, err := json.Marshal(runPythonTool)
	if err != nil {
		t.Fatal(err)
	}
	var def struct {
		Type        string `json:"type"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Parameters  struct {
			Type     string   `json:"type"`
			Required []string `json:"required"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(b, &def); err != nil {
		t.Fatal(err)
	}
	if def.Type != "function" || def.Name != "run_python" || def.Parameters.Type != "object" ||
		len(def.Parameters.Required) != 1 || !strings.Contains(def.Description, "from tools import lookup_order") {
		t.Fatalf("unexpected definition: %s", b)
	}
}
