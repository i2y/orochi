package main

import (
	"context"
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// run lets Genkit handle one question with a scripted model that calls
// run_python with code, and returns the output of the tool that the model got.
func run(t *testing.T, code string) map[string]any {
	t.Helper()
	ctx := context.Background()
	e, err := orochi.NewExecutor(orochi.ExecOptions{Stdlib: stdlib.FS, Tools: []orochi.Tool{lookupOrder}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	g := genkit.Init(ctx)
	runPython := defineRunPython(g, e)

	var output map[string]any
	scripted := genkit.DefineModelAction(g, "test/scripted",
		&ai.ModelOptions{Supports: &ai.ModelSupports{Multiturn: true, Tools: true}},
		func(ctx context.Context, req *ai.ModelRequest, _ struct{}, cb ai.ModelStreamCallback) (*ai.ModelResponse, error) {
			last := req.Messages[len(req.Messages)-1]
			for _, p := range last.Content {
				if p.IsToolResponse() {
					output, _ = p.ToolResponse.Output.(map[string]any)
					return &ai.ModelResponse{Message: ai.NewModelTextMessage("done")}, nil
				}
			}
			call := &ai.ToolRequest{Name: "run_python", Ref: "1", Input: map[string]any{"code": code}}
			return &ai.ModelResponse{Message: ai.NewModelMessage(ai.NewToolRequestPart(call))}, nil
		})

	_, err = genkit.Generate(ctx, g,
		ai.WithModel(scripted), ai.WithPrompt("question"), ai.WithTools(runPython))
	if err != nil {
		t.Fatalf("the generation failed: %v", err)
	}
	if output == nil {
		t.Fatal("the model got no tool output")
	}
	return output
}

func TestRunPython(t *testing.T) {
	res := run(t, `from tools import lookup_order
sum(lookup_order(i)["total"] for i in (1001, 1002))`)
	if res["stop"] != "finished" || res["value"] != "2000" || res["tool_calls"] != float64(2) {
		t.Fatalf("got %v", res)
	}
}

func TestRunPythonException(t *testing.T) {
	// An exception of the code is an output for the model, not an error of
	// the tool, which would end the generation.
	res := run(t, `from tools import lookup_order
lookup_order(42)`)
	exc, _ := res["exception"].(map[string]any)
	if res["stop"] != "exception" || exc["type"] != "tools.ToolError" || exc["message"] != "no order 42" {
		t.Fatalf("got %v", res)
	}
}
