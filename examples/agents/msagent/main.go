// Command msagent is a Microsoft Agent Framework agent that answers by
// writing Python: orochi runs the code in this process, and the code calls
// the Go function lookup_order as a tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
	"github.com/microsoft/agent-framework-go/agent"
	"github.com/microsoft/agent-framework-go/provider/anthropicprovider"
	"github.com/microsoft/agent-framework-go/tool"
	"github.com/microsoft/agent-framework-go/tool/functool"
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

// newRunPython is the agent's tool: it runs the model's code in e and returns
// the Result, as JSON, to the model.
func newRunPython(e *orochi.Executor) tool.FuncTool {
	type input struct {
		Code string `json:"code" jsonschema:"the Python code to run"`
	}
	return functool.MustNew(functool.Config{
		Name:        "run_python",
		Description: runPythonDescription,
	}, func(ctx context.Context, in input) (string, error) {
		res, err := e.Execute(ctx, in.Code)
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(res)
		return string(b), err
	})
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

	// anthropic.NewClient reads ANTHROPIC_API_KEY.
	a := anthropicprovider.NewAgent(anthropic.NewClient(), anthropicprovider.AgentConfig{
		Model:        "claude-sonnet-5-5",
		Instructions: "Answer by writing Python code and running it with run_python.",
		Config:       agent.Config{Tools: []tool.Tool{newRunPython(e)}},
	})
	resp, err := a.RunText(context.Background(), "What is the total of the open orders 1001 to 1003?").Collect()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(resp)
}
