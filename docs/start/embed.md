# Embed in Go

This tutorial takes you from an empty directory to a Go program that runs Python, gets values back, lets Python call Go, and stops runaway code. Each step adds a few lines.

## 1. Create a Go module

```console
$ mkdir hello-orochi && cd hello-orochi
$ go mod init example.com/hello
$ go get github.com/i2y/orochi@latest
```

## 2. Run some Python

```go title="main.go"
package main

import (
	"context"
	"log"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

func main() {
	interp, err := orochi.New(orochi.Options{
		Stdlib: stdlib.FS, // (1)!
	})
	if err != nil {
		log.Fatal(err)
	}
	defer interp.Close() // (2)!

	ctx := context.Background()
	if err := interp.Exec(ctx, `print("Hello from Python!")`); err != nil {
		log.Fatal(err)
	}
}
```

1. `stdlib.FS` is Python's standard library, embedded in your binary. Without it, only built-in modules can be imported. It adds about 18 MB to a program built from a release; [How much it adds to your binary](../guide/stdlib.md#how-much-it-adds-to-your-binary) has the sizes and how to make them smaller.
2. An interpreter holds goroutines and memory until you close it.

```console
$ go run .
Hello from Python!
```

The first build takes a while, because orochi is a large package. Later builds are fast.

!!! info "An interpreter starts empty"
    `orochi.New` gives you an isolated interpreter, as `python -I` does. It has no environment variables, no `sys.argv` and no access to your `PYTHONPATH`. You decide what it gets, through `Options`.

## 3. Get a value back

To work with Python objects, open a `Run`. Inside it you hold a `Thread`, which has the operations on objects:

```go
err = interp.Run(ctx, func(t *orochi.Thread) error {
	obj, err := t.Eval("sum(x * x for x in range(10))")
	if err != nil {
		return err
	}
	n, err := t.Int(obj)
	if err != nil {
		return err
	}
	fmt.Println(n) // 285
	return nil
})
```

`ToGo` converts whole structures, such as dicts into structs, maps or slices:

```go
var cfg struct {
	Name  string
	Ports []int
}
obj, err := t.Eval(`{"name": "web", "ports": [80, 443]}`)
if err != nil {
	return err
}
if err := t.ToGo(obj, &cfg); err != nil {
	return err
}
fmt.Printf("%+v\n", cfg) // {Name:web Ports:[80 443]}
```

`FromGo` goes the other way, from Go values to Python objects.

## 4. Let Python call Go

Wrap a Go function with `orochi.FuncOf` and put it in a module. Python imports the module like any other:

```go hl_lines="1-2 6"
greet := orochi.FuncOf("greet", func(name string) string { return "Hello, " + name + "!" })
host := orochi.NewModule("host", orochi.Members{"greet": greet})

interp, err := orochi.New(orochi.Options{
	Stdlib:  stdlib.FS,
	Modules: []*orochi.Module{host},
})
// ...
interp.Exec(ctx, `import host; print(host.greet("Gopher"))`) // Hello, Gopher!
```

`FuncOf` converts the arguments and the result for you. A function that returns an `error` raises a Python exception. For Python code that uses `asyncio`, `AsyncFuncOf` makes a function that it can [`await`](../guide/go-python.md#go-functions-that-async-code-awaits).

## 5. Handle Python exceptions

A Python exception comes back to Go as an `*orochi.Exception`:

```go
err := interp.Exec(ctx, "1 / 0")

var exc *orochi.Exception
if errors.As(err, &exc) {
	fmt.Println(exc.Type)      // ZeroDivisionError
	fmt.Println(exc.Message)   // division by zero
	fmt.Print(exc.Traceback)   // the traceback, as python3 prints it
}
```

## 6. Stop code that runs too long

Every call takes a `context.Context`. When it is cancelled or its deadline passes, the Python code is interrupted at its next step. Python code cannot catch and ignore this:

```go
ctx, cancel := context.WithTimeout(context.Background(), time.Second)
defer cancel()

err := interp.Exec(ctx, "while True: pass")
fmt.Println(errors.Is(err, context.DeadlineExceeded)) // true, after one second
```

The interpreter stays usable afterwards. To limit memory, steps, files or network access as well, see [Running untrusted code](../guide/safety.md).

## Where next

<div class="grid cards" markdown>

-   [:lucide-arrow-right-left: **Go and Python together**](../guide/go-python.md)

    Values, calls in both directions, threads and output.

-   [:lucide-shield-check: **Running untrusted code**](../guide/safety.md)

    The sandbox, budgets and audit hooks.

-   [:lucide-cpu: **Interpreters in parallel**](../guide/parallel.md)

    Many interpreters on many goroutines.

-   [:lucide-package: **The standard library**](../guide/stdlib.md)

    What it adds to your binary, and how to embed only the modules your code needs.

-   [:lucide-book-open: **Go API reference**](../go-api.md)

    Every type and option, in detail.

</div>
