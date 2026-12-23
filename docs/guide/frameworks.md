# Agent frameworks

An agent framework gives a model tools. Give it one more, `run_python`, and the model can write a program instead of calling the other tools one at a time. orochi runs the program in your process, and the program calls your Go functions as Python functions. In every framework, it takes three steps:

1. Create an `orochi.Executor`, with your Go functions as its `Tools`.
2. Make a tool of the framework, `run_python`, that passes the model's code to `Execute` and returns the `Result`.
3. Give the tool to the agent.

The repository has a complete example for each framework on this page, in [examples/agents](https://github.com/i2y/orochi/tree/main/examples/agents). Each example is a Go module of its own. Its tests call the tool the way the framework does, and need no API key.

!!! tip "Ready-made: orochi-codemode"
    The modules of [orochi-codemode](https://i2y.github.io/orochi-codemode/) have this code for every framework on this page, and for Charm's Fantasy: `NewTool` makes the tool of step 2. Except for the OpenAI SDK, each also has `CodeMode`, which takes the tools that your agent already has and turns them into the Python functions. Write the tool yourself, as this page shows, when you want to change what the model sees.

## What the examples share

The examples answer one question, "What is the total of the open orders 1001 to 1003?". The orders are in Go, and a Go function looks them up:

```go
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
```

`main` starts an executor. It runs all the code that the model sends in the conversation, and keeps names from one call to the next:

```go
e, err := orochi.NewExecutor(orochi.ExecOptions{
	Stdlib: stdlib.FS,
	Tools:  []orochi.Tool{lookupOrder},
})
if err != nil {
	log.Fatal(err)
}
defer e.Close()
```

The description of `run_python` tells the model what its code can use:

```go
// runPythonDescription tells the model what run_python does.
const runPythonDescription = "Runs Python 3.15 code with the standard library. `from tools import lookup_order` " +
	"gives lookup_order(order_id), which returns a dict with id, customer, total and status. " +
	"Names stay between calls. The value of the last expression is returned, " +
	"with the output and the exception, if any."
```

When the model sends this code:

```python
from tools import lookup_order
orders = [lookup_order(i) for i in (1001, 1002, 1003)]
sum(o["total"] for o in orders if o["status"] == "open")
```

`run_python` returns the `Result` as JSON:

```json
{"stop":"finished","stdout":"","stderr":"","value":"2000","duration_ns":542708,
 "steps":0,"tool_calls":3,"result_size":174,"process_memory":26934272}
```

One call of `run_python` made three calls of the Go function. When the code fails, the model reads why, and can send code that works. Here the Go function returned an error, which the code got as `tools.ToolError`. The `stop` and the `exception` of the `Result`:

```json
{
  "stop": "exception",
  "exception": {
    "type": "tools.ToolError",
    "message": "no order 1004",
    "traceback": "Traceback (most recent call last):\n  File \"<cell-2>\", line 1, in <module>\n    lookup_order(1004)\n    ~~~~~~~~~~~~^^^^^^\ntools.ToolError: no order 1004\n"
  }
}
```

## The tool in each framework

Error checks are left out here. The examples have them.

=== "Eino"

    [Eino](https://github.com/cloudwego/eino) infers the parameters of the tool from a Go struct:

    ```go
    type runPythonInput struct {
    	Code string `json:"code" jsonschema:"description=Python 3.15 code to run"`
    }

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
    ```

    A `ChatModelAgent` with a Claude model gets the tool:

    ```go
    runPython, err := newRunPython(e)
    model, err := claude.NewChatModel(ctx, &claude.Config{
    	APIKey:    os.Getenv("ANTHROPIC_API_KEY"),
    	Model:     "claude-sonnet-5-5",
    	MaxTokens: 2000,
    })
    agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
    	Name:        "orders",
    	Description: "Answers questions about orders by writing Python.",
    	Instruction: "Answer by calling run_python with Python code, not by guessing.",
    	Model:       model,
    	ToolsConfig: adk.ToolsConfig{
    		ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{runPython}},
    	},
    })
    events := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent}).
    	Query(ctx, "What is the total of the open orders 1001 to 1003?")
    ```

    The whole example: [examples/agents/eino](https://github.com/i2y/orochi/tree/main/examples/agents/eino).

=== "ADK Go"

    In [ADK Go](https://github.com/google/adk-go), a function tool takes a Go struct and returns one. It returns the `Result` itself, and ADK sends its JSON fields to the model:

    ```go
    type runPythonInput struct {
    	Code string `json:"code" jsonschema:"Python 3.15 code to run"`
    }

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
    ```

    An LLM agent with a Gemini model gets the tool, and a runner runs it:

    ```go
    runPython, err := newRunPython(e)
    model, err := gemini.NewModel(ctx, "gemini-flash-latest", &genai.ClientConfig{
    	APIKey: os.Getenv("GOOGLE_API_KEY"),
    })
    ordersAgent, err := llmagent.New(llmagent.Config{
    	Name:        "orders",
    	Description: "Answers questions about orders by writing Python.",
    	Instruction: "Answer by calling run_python with Python code, not by guessing.",
    	Model:       model,
    	Tools:       []tool.Tool{runPython},
    })
    r, err := runner.New(runner.Config{
    	AppName:           "orders",
    	Agent:             ordersAgent,
    	SessionService:    session.InMemoryService(),
    	AutoCreateSession: true,
    })
    question := genai.NewContentFromText("What is the total of the open orders 1001 to 1003?", genai.RoleUser)
    for event, err := range r.Run(ctx, "user", "session", question, agent.RunConfig{}) {
    	if event.IsFinalResponse() && event.Content != nil {
    		for _, part := range event.Content.Parts {
    			fmt.Print(part.Text)
    		}
    		fmt.Println()
    	}
    }
    ```

    The whole example: [examples/agents/adk](https://github.com/i2y/orochi/tree/main/examples/agents/adk). It uses `google.golang.org/adk/v2`.

=== "Genkit Go"

    [Genkit](https://github.com/firebase/genkit) defines a tool with typed input and output, as ADK Go does:

    ```go
    type runPythonInput struct {
    	Code string `json:"code" jsonschema_description:"Python 3.15 code to run"`
    }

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
    ```

    A generate call with a Gemini model gets the tool:

    ```go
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
    ```

    The whole example: [examples/agents/genkit](https://github.com/i2y/orochi/tree/main/examples/agents/genkit).

=== "Microsoft Agent Framework"

    The [Microsoft Agent Framework for Go](https://github.com/microsoft/agent-framework-go) makes a function tool from a Go function, too:

    ```go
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
    ```

    An agent of its Anthropic provider gets the tool:

    ```go
    // anthropic.NewClient reads ANTHROPIC_API_KEY.
    a := anthropicprovider.NewAgent(anthropic.NewClient(), anthropicprovider.AgentConfig{
    	Model:        "claude-sonnet-5-5",
    	Instructions: "Answer by writing Python code and running it with run_python.",
    	Config:       agent.Config{Tools: []tool.Tool{newRunPython(e)}},
    })
    resp, err := a.RunText(context.Background(), "What is the total of the open orders 1001 to 1003?").Collect()
    ```

    The whole example: [examples/agents/msagent](https://github.com/i2y/orochi/tree/main/examples/agents/msagent). The framework is in public preview.

=== "LangChainGo"

    A tool of [LangChainGo](https://github.com/tmc/langchaingo) takes one string, so the model sends the code itself:

    ```go
    type runPython struct{ e *orochi.Executor }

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
    ```

    An OpenAI functions agent gets the tool:

    ```go
    llm, err := openai.New(openai.WithModel("gpt-5")) // reads OPENAI_API_KEY
    agent := agents.NewOpenAIFunctionsAgent(llm, []tools.Tool{runPython{e}},
    	agents.NewOpenAIOption().WithSystemMessage("Answer by writing Python code and running it with run_python."))
    answer, err := chains.Run(context.Background(), agents.NewExecutor(agent),
    	"What is the total of the open orders 1001 to 1003?")
    ```

    The whole example: [examples/agents/langchaingo](https://github.com/i2y/orochi/tree/main/examples/agents/langchaingo).

=== "Anthropic SDK"

    Without a framework, the [Anthropic Go SDK](https://github.com/anthropics/anthropic-sdk-go) needs a loop: send the messages, run the `tool_use` blocks of the answer, and send their `tool_result` blocks back, until the model stops asking for tools. The tool:

    ```go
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
    ```

    The loop:

    ```go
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
    	messages = append(messages, msg.ToParam())
    	var text strings.Builder
    	var results []anthropic.ContentBlockParamUnion
    	for _, block := range msg.Content {
    		switch b := block.AsAny().(type) {
    		case anthropic.TextBlock:
    			text.WriteString(b.Text)
    		case anthropic.ToolUseBlock:
    			result, err := runTool(ctx, e, b)
    			results = append(results, result)
    		}
    	}
    	if msg.StopReason != anthropic.StopReasonToolUse {
    		fmt.Println(text.String()) // end_turn
    		return
    	}
    	messages = append(messages, anthropic.NewUserMessage(results...))
    }
    ```

    The whole example: [examples/agents/anthropicsdk](https://github.com/i2y/orochi/tree/main/examples/agents/anthropicsdk).

=== "OpenAI SDK"

    With the Responses API of the [OpenAI Go SDK](https://github.com/openai/openai-go), the loop sends the outputs of the function calls back, until the answer has no function call. The tool:

    ```go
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
    ```

    The loop:

    ```go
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
    	var outputs []responses.ResponseInputItemUnionParam
    	for _, item := range resp.Output {
    		if item.Type != "function_call" {
    			continue
    		}
    		out, err := runTool(ctx, e, item.AsFunctionCall())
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
    ```

    The whole example: [examples/agents/openaisdk](https://github.com/i2y/orochi/tree/main/examples/agents/openaisdk). `PreviousResponseID` needs responses stored on the server, which is the API's default.

## Run an example

```console
$ git clone https://github.com/i2y/orochi
$ cd orochi/examples/agents/eino
$ go test ./...
$ export ANTHROPIC_API_KEY=...
$ go run .
```

`go test` needs no key. `go run` asks the model, with the key of its provider:

| Example | Model | Key |
|---|---|---|
| `eino` | `claude-sonnet-5-5` | `ANTHROPIC_API_KEY` |
| `adk` | `gemini-flash-latest` | `GOOGLE_API_KEY` |
| `genkit` | `googleai/gemini-flash-latest` | `GEMINI_API_KEY` or `GOOGLE_API_KEY` |
| `msagent` | `claude-sonnet-5-5` | `ANTHROPIC_API_KEY` |
| `langchaingo` | `gpt-5` | `OPENAI_API_KEY` |
| `anthropicsdk` | `claude-sonnet-5-5` | `ANTHROPIC_API_KEY` |
| `openaisdk` | `gpt-6.2-sol` | `OPENAI_API_KEY` |

Change the model to one that you can use. The examples need Go 1.27, as orochi does.

To start your own module from an example, copy its directory, and remove the line of its `go.mod` that points `github.com/i2y/orochi` at the repository:

```console
$ go mod edit -dropreplace github.com/i2y/orochi
$ go mod tidy
```

## Good to know

- **An exception is a result.** When the model's code raises an exception, `Execute` still returns a `Result`, with the exception and its traceback. Return it as the output of the tool, so that the model reads what went wrong. `Execute` returns an error only when the host fails, for example when the executor is closed. Only then should the tool fail.
- **One executor for each conversation.** The code that the model sends later can use the names that earlier code made. Two conversations need two executors: the calls of one executor run one at a time.
- **Limits.** Each call stops after 30 seconds by default, and `stop` says why it stopped. [Limits](agents.md#limits) has the others.
- **MCP.** If your framework is an MCP client, it can start `orochi --mcp` instead, as in [Use from MCP clients](mcp.md). The code then runs in a process of its own, and cannot call your Go functions unless you serve them with `mcpserver.Serve`.
