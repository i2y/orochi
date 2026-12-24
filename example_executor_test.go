//go:build darwin || linux

package orochi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// An Executor runs the code that an AI agent writes, in a session whose
// names stay from one Execute to the next, under a sandbox (none of the
// files, hosts and processes of the host, without ExecOptions.Sandbox) and
// the limits of each Execute. The code calls the Go functions of Tools.
func ExampleExecutor() {
	tools := []orochi.Tool{{
		Name:        "weather",
		Description: "weather(city) returns the forecast of a city as a dict.",
		Params:      []string{"city"},
		Call: func(ctx context.Context, args string) (string, error) {
			var in struct{ City string }
			if err := json.Unmarshal([]byte(args), &in); err != nil {
				return "", err
			}
			return fmt.Sprintf(`{"city": %q, "summary": "sunny", "high": 21}`, in.City), nil
		},
	}}
	e, err := orochi.NewExecutor(orochi.ExecOptions{
		Stdlib: stdlib.FS,
		Tools:  tools,
		Limits: orochi.Limits{Timeout: time.Minute, MaxSteps: 1_000_000, MaxOutput: 64 << 10},
	})
	if err != nil {
		panic(err)
	}
	defer e.Close()

	for _, code := range []string{
		"import tools\nw = tools.weather('Kyoto')\nprint(w['summary'])\nw['high']",
		"w['high'] * 9 / 5 + 32",
		"open('/etc/hosts').read()",
		"while True: pass",
	} {
		res, err := e.Execute(context.Background(), code)
		if err != nil {
			panic(err)
		}
		fmt.Printf("%s %q %s", res.Stop, res.Stdout, res.Value)
		if res.Exception != nil {
			fmt.Printf("%s: %s", res.Exception.Type, res.Exception.Message)
		}
		fmt.Println()
		if res.Stop == orochi.StopException {
			// The Result goes back to the model as JSON.
			reply, _ := json.Marshal(res.Exception)
			fmt.Println(len(reply) > 0)
		}
	}
	// Output:
	// finished "sunny\n" 21
	// finished "" 69.8
	// exception "" PermissionError: [Errno 13] Permission denied by the sandbox: '/etc/hosts'
	// true
	// steps "" KeyboardInterrupt:
}
