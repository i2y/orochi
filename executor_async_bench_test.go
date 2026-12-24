package orochi

import (
	"context"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// BenchmarkExecute measures an Execute of code without a top-level await, of
// code with one, and of ten calls of an asynchronous tool at once, which return
// at once or after 50 ms.
func BenchmarkExecute(b *testing.B) {
	e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, NoSandbox: true, Tools: []Tool{
		{Name: "quick", Params: []string{"n"}, Async: true,
			Call: func(ctx context.Context, args string) (string, error) { return args, nil }},
		{Name: "slow", Params: []string{"n"}, Async: true,
			Call: func(ctx context.Context, args string) (string, error) {
				time.Sleep(50 * time.Millisecond)
				return args, nil
			}},
	}, Limits: Limits{Timeout: time.Minute}})
	if err != nil {
		b.Fatal(err)
	}
	defer e.Close()
	run := func(b *testing.B, code string) {
		res, err := e.Execute(context.Background(), code)
		if err != nil || res.Stop != StopFinished {
			b.Fatalf("%v\n%s", err, resultJSON(res))
		}
	}
	for _, c := range []struct{ name, code string }{
		{"plain", "1+1"},
		{"sleep0", "await asyncio.sleep(0)"},
		{"gather10", "await asyncio.gather(*[tools.quick(i) for i in range(10)])"},
		{"gather10sleep50ms", "await asyncio.gather(*[tools.slow(i) for i in range(10)])"},
	} {
		b.Run(c.name, func(b *testing.B) {
			if c.name != "plain" {
				run(b, "import asyncio, tools")
			}
			for b.Loop() {
				run(b, c.code)
			}
		})
	}
}
