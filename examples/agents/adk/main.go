// Command adk runs a CodeAct agent in ADK Go: the model writes Python, orochi
// runs it in this process, and the Python calls a Go function as a tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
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
	Code string `json:"code" jsonschema:"Python 3.14 code to run"`
}

// newRunPython is the tool of the agent: it runs the model's code in a
// session of the executor, and returns the Result, which ADK turns into the
// JSON object that the model reads.
func newRunPython(e *orochi.Executor) (tool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        "run_python",
		Description: runPythonDescription,
	}, func(ctx agent.Context, in runPythonInput) (orochi.Result, error) {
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
	runPython, err := newRunPython(e)
	if err != nil {
		log.Fatal(err)
	}

	model, err := gemini.NewModel(ctx, "gemini-flash-latest", &genai.ClientConfig{
		APIKey: os.Getenv("GOOGLE_API_KEY"),
	})
	if err != nil {
		log.Fatal(err)
	}
	ordersAgent, err := llmagent.New(llmagent.Config{
		Name:        "orders",
		Description: "Answers questions about orders by writing Python.",
		Instruction: "Answer by calling run_python with Python code, not by guessing.",
		Model:       model,
		Tools:       []tool.Tool{runPython},
	})
	if err != nil {
		log.Fatal(err)
	}

	r, err := runner.New(runner.Config{
		AppName:           "orders",
		Agent:             ordersAgent,
		SessionService:    session.InMemoryService(),
		AutoCreateSession: true,
	})
	if err != nil {
		log.Fatal(err)
	}
	question := genai.NewContentFromText("What is the total of the open orders 1001 to 1003?", genai.RoleUser)
	for event, err := range r.Run(ctx, "user", "session", question, agent.RunConfig{}) {
		if err != nil {
			log.Fatal(err)
		}
		if event.IsFinalResponse() && event.Content != nil {
			for _, part := range event.Content.Parts {
				fmt.Print(part.Text)
			}
			fmt.Println()
		}
	}
}
