package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// callRunPython calls the tool as the agents' executor does, with the code as
// its input, and decodes the Result that goes back to the model.
func callRunPython(t *testing.T, code string) orochi.Result {
	t.Helper()
	e, err := orochi.NewExecutor(orochi.ExecOptions{Stdlib: stdlib.FS, Tools: []orochi.Tool{lookupOrder}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	out, err := runPython{e}.Call(t.Context(), code)
	if err != nil {
		t.Fatalf("the tool returned an error, which would end the agent's run: %v", err)
	}
	var res orochi.Result
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("the result is not JSON: %v\n%s", err, out)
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
	// as a result, so that it can correct its code, and the agent goes on.
	res := callRunPython(t, `from tools import lookup_order
lookup_order(42)`)
	if res.Stop != orochi.StopException || res.Exception == nil ||
		res.Exception.Type != "tools.ToolError" || !strings.Contains(res.Exception.Message, "no order 42") {
		t.Fatalf("got %+v, want an exception of tools.ToolError", res)
	}
}
