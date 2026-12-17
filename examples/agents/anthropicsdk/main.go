// Command anthropicsdk is a tool-use loop on the Anthropic Go SDK, where the
// model answers by writing Python: orochi runs the code in this process, and
// the code calls the Go function lookup_order as a tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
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

// runPythonTool is the definition that goes to the API.
var runPythonTool = anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
	Name:        "run_python",
	Description: anthropic.String(runPythonDescription),
	InputSchema: anthropic.ToolInputSchemaParam{
		Properties: map[string]any{
			"code": map[string]any{"type": "string", "description": "The Python code to run."},
		},
		Required: []string{"code"},
	},
}}

// runTool runs one tool_use block and returns the tool_result block for the
// next request. What the code does, an exception too, is in the result; only
// a failure of the host is an error.
func runTool(ctx context.Context, e *orochi.Executor, use anthropic.ToolUseBlock) (anthropic.ContentBlockParamUnion, error) {
	var in struct {
		Code string `json:"code"`
	}
	if use.Name != "run_python" || json.Unmarshal(use.Input, &in) != nil {
		return anthropic.NewToolResultBlock(use.ID, "unknown tool or invalid input", true), nil
	}
	res, err := e.Execute(ctx, in.Code)
	if err != nil {
		return anthropic.ContentBlockParamUnion{}, err
	}
	b, err := json.Marshal(res)
	return anthropic.NewToolResultBlock(use.ID, string(b), res.Exception != nil), err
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

	ctx := context.Background()
	client := anthropic.NewClient() // reads ANTHROPIC_API_KEY
	messages := []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(
		"What is the total of the open orders 1001 to 1003?"))}
	for {
		msg, err := client.Messages.New(ctx, anthropic.MessageNewParams{
			Model:     anthropic.ModelClaudeSonnet5_5,
			MaxTokens: 4096,
			System:    []anthropic.TextBlockParam{{Text: "Answer by writing Python code and running it with run_python."}},
			Tools:     []anthropic.ToolUnionParam{runPythonTool},
			Messages:  messages,
		})
		if err != nil {
			log.Fatal(err)
		}
		messages = append(messages, msg.ToParam())

		var text strings.Builder
		var results []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.TextBlock:
				text.WriteString(b.Text)
			case anthropic.ToolUseBlock:
				result, err := runTool(ctx, e, b)
				if err != nil {
					log.Fatal(err)
				}
				results = append(results, result)
			}
		}
		if msg.StopReason != anthropic.StopReasonToolUse {
			fmt.Println(text.String()) // end_turn
			return
		}
		messages = append(messages, anthropic.NewUserMessage(results...))
	}
}
