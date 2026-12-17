package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// run calls the run_python tool as Eino's tools node does: with the JSON
// arguments that the model wrote, and it decodes the result for the model.
func run(t *testing.T, code string) orochi.Result {
	t.Helper()
	e, err := orochi.NewExecutor(orochi.ExecOptions{Stdlib: stdlib.FS, Tools: []orochi.Tool{lookupOrder}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	runPython, err := newRunPython(e)
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(runPythonInput{Code: code})
	out, err := runPython.InvokableRun(context.Background(), string(args))
	if err != nil {
		t.Fatalf("the tool returned an error: %v", err)
	}
	var res orochi.Result
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRunPython(t *testing.T) {
	res := run(t, `from tools import lookup_order
sum(lookup_order(i)["total"] for i in (1001, 1002))`)
	if res.Stop != orochi.StopFinished || res.Value != "2000" || res.ToolCalls != 2 {
		t.Fatalf("got %+v", res)
	}
}

func TestRunPythonException(t *testing.T) {
	// An exception of the code is a result for the model, not an error of
	// the tool, which would end the agent.
	res := run(t, `from tools import lookup_order
lookup_order(42)`)
	if res.Stop != orochi.StopException || res.Exception == nil ||
		res.Exception.Type != "tools.ToolError" || !strings.Contains(res.Exception.Message, "no order 42") {
		t.Fatalf("got %+v", res)
	}
}
