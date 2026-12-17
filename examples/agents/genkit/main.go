// Command genkit runs a CodeAct agent in Genkit Go: the model writes Python,
// orochi runs it in this process, and the Python calls a Go function as a
// tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

var orders = map[int]map[string]any{
	1001: {"id": 1001, "customer": "Aiko", "total": 1200, "status": "open"},
	1002: {"id": 1002, "customer": "Ben", "total": 800, "status": "open"},
	1003: {"id": 1003, "customer": "Chen", "total": 450, "status": "shipped"},
}

// lookupOrder is the Go function that the Python code calls as
// tools.lookup_order(order_id).
var lookupOrder = orochi.Tool{
	Name:        "lookup_order",
	Description: "lookup_order(order_id) returns a dict with id, customer, total and status.",
	Params:      []string{"order_id"},
	Call: func(ctx context.Context, args string) (string, error) {
		var in struct {
			OrderID int `json:"order_id"`
		}
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", err
		}
		order, ok := orders[in.OrderID]
		if !ok {
			return "", fmt.Errorf("no order %d", in.OrderID)
		}
		out, err := json.Marshal(order)
		return string(out), err
	},
}

// runPythonDescription tells the model what run_python does.
const runPythonDescription = "Runs Python 3.14 code with the standard library. `from tools import lookup_order` " +
	"gives lookup_order(order_id), which returns a dict with id, customer, total and status. " +
	"Names stay between calls. The value of the last expression is returned, " +
	"with the output and the exception, if any."

type runPythonInput struct {
	Code string `json:"code" jsonschema_description:"Python 3.14 code to run"`
}

// defineRunPython defines the tool of the agent: it runs the model's code in
// a session of the executor, and returns the Result, which Genkit sends to the
// model as JSON.
func defineRunPython(g *genkit.Genkit, e *orochi.Executor) *ai.ToolAction[runPythonInput, orochi.Result] {
	return genkit.DefineTool(g, "run_python", runPythonDescription,
		func(ctx *ai.ToolContext, in runPythonInput) (orochi.Result, error) {
			res, err := e.Execute(ctx, in.Code)
			if err != nil {
				return orochi.Result{}, err
			}
			return *res, nil
		})
}

func main() {
	ctx := context.Background()

	e, err := orochi.NewExecutor(orochi.ExecOptions{
		Stdlib: stdlib.FS,
		Tools:  []orochi.Tool{lookupOrder},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer e.Close()

	// The Gemini plugin reads GEMINI_API_KEY or GOOGLE_API_KEY.
	g := genkit.Init(ctx,
		genkit.WithPlugins(&googlegenai.GoogleAI{}),
		genkit.WithDefaultModel("googleai/gemini-flash-latest"),
	)
	runPython := defineRunPython(g, e)

	answer, err := genkit.GenerateText(ctx, g,
		ai.WithSystem("Answer by calling run_python with Python code, not by guessing."),
		ai.WithPrompt("What is the total of the open orders 1001 to 1003?"),
		ai.WithTools(runPython),
	)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer)
}
