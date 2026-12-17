// Command openaisdk is a function-calling loop on the OpenAI Go SDK, where
// the model answers by writing Python: orochi runs the code in this process,
// and the code calls the Go function lookup_order as a tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/responses"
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
var runPythonTool = responses.ToolUnionParam{OfFunction: &responses.FunctionToolParam{
	Name:        "run_python",
	Description: openai.String(runPythonDescription),
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"code": map[string]any{"type": "string", "description": "The Python code to run."},
		},
		"required": []string{"code"},
	},
}}

// runTool runs one function call and returns the function_call_output item for
// the next request. What the code does, an exception too, is in the result;
// only a failure of the host is an error.
func runTool(ctx context.Context, e *orochi.Executor, call responses.ResponseFunctionToolCall) (responses.ResponseInputItemUnionParam, error) {
	output := func(s string) responses.ResponseInputItemUnionParam {
		return responses.ResponseInputItemUnionParam{OfFunctionCallOutput: &responses.ResponseInputItemFunctionCallOutputParam{
			CallID: openai.String(call.CallID),
			Output: responses.ResponseInputItemFunctionCallOutputOutputUnionParam{OfString: openai.String(s)},
		}}
	}
	var in struct {
		Code string `json:"code"`
	}
	if call.Name != "run_python" || json.Unmarshal([]byte(call.Arguments), &in) != nil {
		return output("unknown function or invalid arguments"), nil
	}
	res, err := e.Execute(ctx, in.Code)
	if err != nil {
		return responses.ResponseInputItemUnionParam{}, err
	}
	b, err := json.Marshal(res)
	return output(string(b)), err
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
	client := openai.NewClient() // reads OPENAI_API_KEY
	params := responses.ResponseNewParams{
		Model:        openai.ChatModelGPT6_2Sol,
		Instructions: openai.String("Answer by writing Python code and running it with run_python."),
		Tools:        []responses.ToolUnionParam{runPythonTool},
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openai.String("What is the total of the open orders 1001 to 1003?"),
		},
	}
	for {
		resp, err := client.Responses.New(ctx, params)
		if err != nil {
			log.Fatal(err)
		}
		var outputs []responses.ResponseInputItemUnionParam
		for _, item := range resp.Output {
			if item.Type != "function_call" {
				continue
			}
			out, err := runTool(ctx, e, item.AsFunctionCall())
			if err != nil {
				log.Fatal(err)
			}
			outputs = append(outputs, out)
		}
		if len(outputs) == 0 { // no function call: the model has answered
			fmt.Println(resp.OutputText())
			return
		}
		// The next request continues the response and sends the outputs.
		params.PreviousResponseID = openai.String(resp.ID)
		params.Input = responses.ResponseNewParamsInputUnion{OfInputItemList: outputs}
	}
}
