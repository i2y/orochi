// Command eino runs a CodeAct agent in Eino: the model writes Python, orochi
// runs it in this process, and the Python calls a Go function as a tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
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
const runPythonDescription = "Runs Python 3.15 code with the standard library. `from tools import lookup_order` " +
	"gives lookup_order(order_id), which returns a dict with id, customer, total and status. " +
	"Names stay between calls. The value of the last expression is returned, " +
	"with the output and the exception, if any."

type runPythonInput struct {
	Code string `json:"code" jsonschema:"description=Python 3.15 code to run"`
}

// newRunPython is the tool of the agent: it runs the model's code in a
// session of the executor, and returns the Result as JSON.
func newRunPython(e *orochi.Executor) (tool.InvokableTool, error) {
	return utils.InferTool("run_python", runPythonDescription,
		func(ctx context.Context, in runPythonInput) (string, error) {
			res, err := e.Execute(ctx, in.Code)
			if err != nil {
				return "", err
			}
			out, err := json.Marshal(res)
			return string(out), err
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

	model, err := claude.NewChatModel(ctx, &claude.Config{
		APIKey:    os.Getenv("ANTHROPIC_API_KEY"),
		Model:     "claude-sonnet-5-5",
		MaxTokens: 2000,
	})
	if err != nil {
		log.Fatal(err)
	}
	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:        "orders",
		Description: "Answers questions about orders by writing Python.",
		Instruction: "Answer by calling run_python with Python code, not by guessing.",
		Model:       model,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{runPython}},
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	events := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent}).
		Query(ctx, "What is the total of the open orders 1001 to 1003?")
	for {
		event, ok := events.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			log.Fatal(event.Err)
		}
		if msg := event.Output; msg != nil && msg.MessageOutput != nil && msg.MessageOutput.Role == schema.Assistant {
			if m, err := msg.MessageOutput.GetMessage(); err == nil && m.Content != "" {
				fmt.Println(m.Content)
			}
		}
	}
}
