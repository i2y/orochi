//go:build darwin || linux

package orochi_test

import (
	"context"
	"time"

	"github.com/i2y/orochi"
)

// Python code awaits a Go function, whose calls run at the same time, each on a
// goroutine of its own.
func ExampleAsyncFuncOf() {
	module := orochi.NewModule("host", orochi.Members{
		"fetch": orochi.AsyncFuncOf("fetch", func(ctx context.Context, url string) (string, error) {
			select { // a request
			case <-time.After(10 * time.Millisecond):
				return "the page " + url, nil
			case <-ctx.Done(): // Python code has cancelled the await
				return "", ctx.Err()
			}
		}),
	})
	interp := exampleInterpreter(func(opts *orochi.Options) {
		opts.Modules = []*orochi.Module{module}
	})
	defer closeExample(interp)

	err := interp.Exec(context.Background(), `
import asyncio, host

async def main():
    pages = await asyncio.gather(*[host.fetch(f'/{i}') for i in range(3)])
    print(pages)

asyncio.run(main())
`)
	if err != nil {
		panic(err)
	}

	// Output: ['the page /0', 'the page /1', 'the page /2']
}

// The start of an asynchronous function takes the arguments out of Python
// objects, the work does without them, and an AsyncResult makes a Python object
// of what the work has found.
func ExampleAsyncFunc() {
	lookup := orochi.AsyncFunc("lookup", func(t *orochi.Thread, args orochi.Args) (orochi.AsyncWork, error) {
		var name string
		if err := args.Unpack("lookup", &name); err != nil {
			return nil, err
		}
		return func(ctx context.Context) (any, error) {
			addresses := []string{"192.0.2.1", "192.0.2.2"} // what a resolver found for name
			return orochi.AsyncResult(func(t *orochi.Thread) (orochi.Object, error) {
				items := make([]orochi.Object, len(addresses))
				for i, address := range addresses {
					items[i] = t.NewStr(name + "=" + address)
				}
				return t.NewTuple(items...)
			}), nil
		}, nil
	})
	module := orochi.NewModule("host", orochi.Members{"lookup": lookup})
	interp := exampleInterpreter(func(opts *orochi.Options) {
		opts.Modules = []*orochi.Module{module}
	})
	defer closeExample(interp)

	err := interp.Exec(context.Background(), `
import asyncio, host
print(asyncio.run(host.lookup('example.org')))
`)
	if err != nil {
		panic(err)
	}

	// Output: ('example.org=192.0.2.1', 'example.org=192.0.2.2')
}
