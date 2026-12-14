package orochi_test

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

func exampleInterpreter(configure func(*orochi.Options)) *orochi.Interpreter {
	opts := orochi.Options{Stdlib: stdlib.FS}
	if configure != nil {
		configure(&opts)
	}
	interp, err := orochi.New(opts)
	if err != nil {
		panic(err)
	}
	return interp
}

func closeExample(interp *orochi.Interpreter) {
	if err := interp.Close(); err != nil {
		panic(err)
	}
}

func ExampleInterpreter_Run() {
	interp := exampleInterpreter(nil)
	defer closeExample(interp)

	err := interp.Run(context.Background(), func(t *orochi.Thread) error {
		obj, err := t.Eval("{'a': [1, 2]}")
		if err != nil {
			return err
		}
		text, err := t.Repr(obj)
		if err != nil {
			return err
		}
		fmt.Println(text)
		return nil
	})
	if err != nil {
		panic(err)
	}

	// Output: {'a': [1, 2]}
}

func ExampleInterpreter_Eval() {
	interp := exampleInterpreter(nil)
	defer closeExample(interp)

	obj, err := interp.Eval(context.Background(), "21 * 2")
	if err != nil {
		panic(err)
	}
	var answer int64
	err = interp.Run(context.Background(), func(t *orochi.Thread) error {
		var err error
		answer, err = t.Int(obj)
		return err
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(answer)

	// Output: 42
}

func ExampleThread_FromGo() {
	interp := exampleInterpreter(nil)
	defer closeExample(interp)

	err := interp.Run(context.Background(), func(t *orochi.Thread) error {
		obj, err := t.FromGo(map[string]any{"name": "orochi", "numbers": []int{1, 2}})
		if err != nil {
			return err
		}
		repr, err := t.Repr(obj)
		if err != nil {
			return err
		}
		fmt.Println(repr)
		return nil
	})
	if err != nil {
		panic(err)
	}

	// Output: {'name': 'orochi', 'numbers': [1, 2]}
}

func ExampleFunc() {
	add := orochi.Func("add", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
		var a, b int64
		if err := args.Unpack("add", &a, &b); err != nil {
			return orochi.Object{}, err
		}
		return t.NewInt(a + b), nil
	})
	module := orochi.NewModule("host", orochi.Members{"add": add})
	interp := exampleInterpreter(func(opts *orochi.Options) {
		opts.Modules = []*orochi.Module{module}
	})
	defer closeExample(interp)

	obj, err := interp.Eval(context.Background(), "__import__('host').add(40, 2)")
	if err != nil {
		panic(err)
	}
	var answer int64
	err = interp.Run(context.Background(), func(t *orochi.Thread) error {
		var err error
		answer, err = t.Int(obj)
		return err
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(answer)

	// Output: 42
}

func ExampleFuncOf() {
	double := orochi.FuncOf("double", func(x int64) int64 { return 2 * x })
	module := orochi.NewModule("mathhost", orochi.Members{"double": double})
	interp := exampleInterpreter(func(opts *orochi.Options) {
		opts.Modules = []*orochi.Module{module}
	})
	defer closeExample(interp)

	obj, err := interp.Eval(context.Background(), "__import__('mathhost').double(21)")
	if err != nil {
		panic(err)
	}
	var answer int64
	err = interp.Run(context.Background(), func(t *orochi.Thread) error {
		var err error
		answer, err = t.Int(obj)
		return err
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(answer)

	// Output: 42
}

// A host function that blocks in Go detaches its thread, so that the
// interpreter's other Python threads run meanwhile. Here receive waits for a
// value that a Python thread submits: without Detach, receive would keep the
// GIL and the thread could never run.
func ExampleThread_Detach() {
	results := make(chan int64, 1)
	submit := orochi.Func("submit", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
		var n int64
		if err := args.Unpack("submit", &n); err != nil {
			return orochi.Object{}, err
		}
		results <- n
		return orochi.None, nil
	})
	receive := orochi.Func("receive", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
		var n int64
		// No Python object or Thread operation inside: only Go values.
		t.Detach(func() { n = <-results })
		return t.NewInt(n), nil
	})
	module := orochi.NewModule("queue", orochi.Members{"submit": submit, "receive": receive})
	interp := exampleInterpreter(func(opts *orochi.Options) {
		opts.Modules = []*orochi.Module{module}
	})
	defer closeExample(interp)

	err := interp.Exec(context.Background(), `import threading, queue
worker = threading.Thread(target=lambda: queue.submit(6 * 7))
worker.start()
print(queue.receive())
worker.join()
`)
	if err != nil {
		panic(err)
	}

	// Output: 42
}

func ExampleException() {
	interp := exampleInterpreter(nil)
	defer closeExample(interp)

	_, err := interp.Eval(context.Background(), "1 / 0")
	var pyerr *orochi.Exception
	fmt.Println(errors.As(err, &pyerr))
	fmt.Println(pyerr.Error())
	fmt.Println(strings.Contains(pyerr.Traceback, "ZeroDivisionError: division by zero"))

	// Output:
	// true
	// ZeroDivisionError: division by zero
	// true
}
