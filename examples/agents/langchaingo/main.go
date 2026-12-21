// Command langchaingo is a LangChainGo agent that answers by writing Python:
// orochi runs the code in this process, and the code calls the Go function
// lookup_order as a tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/tools"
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
const runPythonDescription = "Runs Python 3.15 code with the standard library. `from tools import lookup_order` " +
	"gives lookup_order(order_id), which returns a dict with id, customer, total and status. " +
	"Names stay between calls. The value of the last expression is returned, " +
	"with the output and the exception, if any."

// runPython is a tools.Tool of LangChainGo. Its input is the code that the
// model writes; its output, the Result as JSON, goes back to the model.
type runPython struct{ e *orochi.Executor }

var _ tools.Tool = runPython{}

func (runPython) Name() string { return "run_python" }

func (runPython) Description() string {
	return runPythonDescription + " The input is the code."
}

// Call returns an error only when the host fails: the executor's agent stops
// at a tool's error, but the model must see an exception of its code.
func (t runPython) Call(ctx context.Context, code string) (string, error) {
	res, err := t.e.Execute(ctx, code)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	return string(b), err
}

func main() {
	e, err := orochi.NewExecutor(orochi.ExecOptions{
		Stdlib: stdlib.FS,
		Tools:  []orochi.Tool{lookupOrder},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer e.Close()

	llm, err := openai.New(openai.WithModel("gpt-5")) // reads OPENAI_API_KEY
	if err != nil {
		log.Fatal(err)
	}
	agent := agents.NewOpenAIFunctionsAgent(llm, []tools.Tool{runPython{e}},
		agents.NewOpenAIOption().WithSystemMessage("Answer by writing Python code and running it with run_python."))
	answer, err := chains.Run(context.Background(), agents.NewExecutor(agent),
		"What is the total of the open orders 1001 to 1003?")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer)
}
