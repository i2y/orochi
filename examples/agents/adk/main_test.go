package main

import (
	"context"
	"iter"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"
)

// scriptedModel stands in for the LLM: it calls run_python with code, and
// when the tool's response comes back, it answers with text.
type scriptedModel struct{ code string }

func (scriptedModel) Name() string { return "scripted" }

func (scriptedModel) Capabilities() model.Capabilities { return model.Capabilities{} }

func (m scriptedModel) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		last := req.Contents[len(req.Contents)-1]
		part := genai.NewPartFromText("done")
		if last.Parts[0].FunctionResponse == nil {
			part = genai.NewPartFromFunctionCall("run_python", map[string]any{"code": m.code})
		}
		yield(&model.LLMResponse{Content: genai.NewContentFromParts([]*genai.Part{part}, genai.RoleModel)}, nil)
	}
}

// run lets an agent with the run_python tool handle one question, and returns
// the response that the tool gave to the model.
func run(t *testing.T, code string) map[string]any {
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
	a, err := llmagent.New(llmagent.Config{
		Name: "orders", Model: scriptedModel{code}, Tools: []tool.Tool{runPython},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{
		AppName: "test", Agent: a, SessionService: session.InMemoryService(), AutoCreateSession: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]any
	question := genai.NewContentFromText("question", genai.RoleUser)
	for event, err := range r.Run(context.Background(), "user", "session", question, agent.RunConfig{}) {
		if err != nil {
			t.Fatalf("the agent failed: %v", err)
		}
		if event.Content == nil {
			continue
		}
		for _, p := range event.Content.Parts {
			if p.FunctionResponse != nil {
				response = p.FunctionResponse.Response
			}
		}
	}
	if response == nil {
		t.Fatal("the tool gave no response")
	}
	return response
}

func TestRunPython(t *testing.T) {
	res := run(t, `from tools import lookup_order
sum(lookup_order(i)["total"] for i in (1001, 1002))`)
	if res["stop"] != "finished" || res["value"] != "2000" || res["tool_calls"] != float64(2) {
		t.Fatalf("got %v", res)
	}
}

func TestRunPythonException(t *testing.T) {
	// An exception of the code is a response for the model, not an error of
	// the tool, which would end the run.
	res := run(t, `from tools import lookup_order
lookup_order(42)`)
	exc, _ := res["exception"].(map[string]any)
	if res["stop"] != "exception" || exc["type"] != "tools.ToolError" || exc["message"] != "no order 42" {
		t.Fatalf("got %v", res)
	}
}
