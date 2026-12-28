package orochi

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// endKit has Go functions that end the ctx of their Run and then return an error,
// as functions do that wait for something and look at the ctx: they are back
// before the goroutine that starts the interrupt runs.
type endKit struct {
	cancel context.CancelFunc // of the ctx of the Run
}

func (k *endKit) wait(ctx context.Context) error {
	k.cancel()
	<-ctx.Done()
	return ctx.Err()
}

// evalObject returns the object that expr gives in the __main__ module of t.
func evalObject(t *Thread, expr string) Object {
	obj, err := t.Eval(expr)
	if err != nil {
		panic(err)
	}
	return obj
}

func (k *endKit) module() *Module {
	class := NewClass(ClassDef[*endKit]{
		Name: "End",
		Attrs: map[string]Attr[*endKit]{"attr": {
			Get: func(t *Thread, k *endKit) (Object, error) { return Object{}, k.wait(t.Context()) },
			Set: func(t *Thread, k *endKit, _ Object) error { return k.wait(t.Context()) },
		}},
		Methods: map[string]Method[*endKit]{
			"wait": func(t *Thread, k *endKit, _ Args) (Object, error) { return Object{}, k.wait(t.Context()) },
		},
		AsyncMethods: map[string]AsyncMethod[*endKit]{
			"later": func(t *Thread, k *endKit, _ Args) (AsyncWork, error) {
				return func(ctx context.Context) (any, error) { return nil, k.wait(ctx) }, nil
			},
		},
	})
	return NewModule("host", Members{
		"wait":   FuncOf("wait", k.wait),
		"later":  AsyncFuncOf("later", k.wait),
		"cancel": FuncOf("cancel", func() { k.cancel() }),
		// The error of cut does not say why it failed.
		"cut": FuncOf("cut", func(ctx context.Context) error { k.wait(ctx); return errors.New("the request was cut") }),
		"detached": Func("detached", func(t *Thread, _ Args) (Object, error) {
			ctx := t.Context()
			var err error
			t.Detach(func() { err = k.wait(ctx) })
			return Object{}, err
		}),
		// own returns a Python exception, which it makes before the end: the
		// interrupt can be raised in the Python code that a function runs later.
		"own": Func("own", func(t *Thread, _ Args) (Object, error) {
			err := t.Raise(evalObject(t, "ValueError"), "mine")
			k.wait(t.Context())
			return Object{}, err
		}),
		"end": Func("end", func(t *Thread, _ Args) (Object, error) { return class.Bind(t, k) }),
	})
}

// TestRunHostErrorAtTheEnd checks that a Run whose Go functions return an error
// because its ctx is done returns the error of the ctx, and that Python code does
// not go on after it.
func TestRunHostErrorAtTheEnd(t *testing.T) {
	k := &endKit{}
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{k.module()} })
	defer closeTestInterpreter(t, it)
	run := func(fn func(*Thread) error) error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		k.cancel = cancel
		return it.Run(ctx, fn)
	}
	if err := it.Exec(context.Background(), `
import asyncio, host
seen = []
async def both(): await asyncio.gather(host.later(), host.end().later())
`); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		"host.wait()",
		"host.cut()",
		"host.detached()",
		"try: host.wait()\nexcept Exception: pass",
		"try: host.cut()\nexcept: seen.append('swallowed')\nseen.append('went on')",
		"list(map(lambda x: host.wait(), [1]))",
		"host.end().wait()",
		"host.end().attr",
		"getattr(host.end(), 'attr', None)",
		"host.end().attr = 1",
		"asyncio.run(host.later())",
		"asyncio.run(host.end().later())",
		"asyncio.run(both())",
	} {
		for range 10 {
			err := run(func(t *Thread) error { return t.Exec(src) })
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s: %v", src, err)
				break
			}
			checkInterrupted(t, err, context.Canceled)
		}
	}
	checkInterrupted(t, run(func(t *Thread) error {
		_, err := t.Call(evalObject(t, "host.wait"))
		return err
	}), context.Canceled)

	// In the handlers of the interrupt, which go on after it, the error is the one
	// of the function.
	checkInterrupted(t, run(func(t *Thread) error {
		return t.Exec(`
try: host.wait()
finally:
    try: host.wait()
    except RuntimeError as e: seen.append(str(e))
    try: host.cut()
    except RuntimeError as e: seen.append(str(e))
    try: host.own()
    except ValueError as e: seen.append(str(e))
`)
	}), context.Canceled)
	if got := evalString(t, it, "repr([s for s in seen if s != 'swallowed'])"); got != "['context canceled', 'the request was cut', 'mine']" {
		t.Errorf("seen: %s", got)
	}

	// An exception that the function made is raised as it is.
	err := run(func(t *Thread) error {
		_, err := t.Call(evalObject(t, "host.own"))
		return err
	})
	var exc *Exception
	if !errors.As(err, &exc) || exc.Type != "ValueError" {
		t.Errorf("an exception of the function: %v", err)
	}
}

// TestHostErrorContext checks that the exception of a Go function has the
// exception that the code handles as its __context__, as that of a function of the
// standard library has.
func TestHostErrorContext(t *testing.T) {
	mod := NewModule("host", Members{
		"error": FuncOf("error", func() error { return errors.New("plain") }),
		"raise": Func("raise", func(t *Thread, _ Args) (Object, error) {
			return Object{}, t.Raise(evalObject(t, "KeyError"), "made")
		}),
		"nested": Func("nested", func(t *Thread, _ Args) (Object, error) {
			return Object{}, t.Exec("try: 1 / 0\nexcept ZeroDivisionError: raise IndexError('inner')")
		}),
		"invalid": Func("invalid", func(t *Thread, _ Args) (Object, error) { return Object{}, nil }),
		"later":   AsyncFuncOf("later", func(ctx context.Context) error { return errors.New("late") }),
	})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import asyncio, host
def chain(e):
    out = []
    while e is not None:
        out.append(type(e).__name__)
        e = e.__context__
    return ' '.join(out)
def outcome(f):
    try: f()
    except Exception as e: out = [chain(e)]
    try: raise ValueError
    except ValueError:
        try: f()
        except Exception as e: out.append(chain(e))
    return out
async def late():
    try: raise ValueError
    except ValueError: await host.later()
lines = [f'{name}: {outcome(f)}' for name, f in vars(host).items() if name in ('error', 'raise', 'nested', 'invalid')]
lines.append(f'late: {outcome(lambda: asyncio.run(late()))}')
`); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"error: ['RuntimeError', 'RuntimeError ValueError']",
		"invalid: ['RuntimeError', 'RuntimeError ValueError']",
		"late: ['RuntimeError ValueError', 'RuntimeError ValueError']",
		"nested: ['IndexError ZeroDivisionError', 'IndexError ZeroDivisionError ValueError']",
		"raise: ['KeyError', 'KeyError ValueError']",
	}, "\n")
	if got := evalString(t, it, "'\\n'.join(sorted(lines))"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestRunInterruptedTask checks that a task that the interrupt of a Run ended
// writes nothing when it is collected: the error of the Run tells of the interrupt.
func TestRunInterruptedTask(t *testing.T) {
	k := &endKit{}
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{k.module()} })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import asyncio, gc, host
async def busy():
    host.cancel()
    while True: pass
async def main():
    task = asyncio.create_task(busy())
    await asyncio.sleep(3600)
`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	k.cancel = cancel
	checkInterrupted(t, it.Exec(ctx, "asyncio.run(main())"), context.Canceled)
	if err := it.Exec(context.Background(), "gc.collect(); gc.collect()"); err != nil {
		t.Fatal(err)
	}
	if s := it.stderr.String(); s != "" {
		t.Errorf("standard error:\n%s", s)
	}
}

// checkToolErrorAtTheEnd checks that an Execute whose tool returns an error
// because the Execute is over says why it is over.
func checkToolErrorAtTheEnd(t *testing.T, newExecutor func(*testing.T, ExecOptions) *Executor, child bool) {
	type execution struct {
		ctx context.Context
		end func() // ends ctx
	}
	type ofExecution struct{} // the key of the execution in its context
	var now atomic.Pointer[execution]
	call := func(ctx context.Context, args string) (string, error) {
		// Not now: this call can begin after its Execute has returned.
		ctx.Value(ofExecution{}).(*execution).end()
		<-ctx.Done()
		if strings.Contains(args, "cut") {
			return "", errors.New("the request was cut")
		}
		return "", ctx.Err()
	}
	keys := func(args string) ([]string, error) {
		_, err := call(now.Load().ctx, args)
		return nil, err
	}
	e := newExecutor(t, ExecOptions{Tools: []Tool{
		{Name: "wait", Params: []string{"how"}, Call: call},
		{Name: "later", Params: []string{"how"}, Async: true, Call: call},
		{Name: "keys", Params: []string{"how"}, Call: call, Keys: keys},
		{Name: "laterkeys", Params: []string{"how"}, Async: true, Call: call, Keys: keys},
	}})
	run := func(src string, why error) *Result {
		t.Helper()
		x := &execution{}
		of := context.WithValue(context.Background(), ofExecution{}, x)
		ctx := newEndableContext()
		ctx.Context = of
		x.ctx, x.end = ctx, func() { ctx.end(why) }
		if child && why == context.DeadlineExceeded {
			// The child process has a clock of its own, so that the time has to pass.
			real, cancel := context.WithTimeout(of, 20*time.Millisecond)
			defer cancel()
			x.ctx, x.end = real, func() {}
		}
		now.Store(x)
		res, err := e.Execute(x.ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	checkStop(t, execute(t, e, "import asyncio, tools"), StopFinished, "")
	for _, src := range []string{
		"tools.wait()",
		"tools.wait('cut')",
		"try: tools.wait()\nexcept tools.ToolError: 'swallowed'",
		"await tools.later()",
		"await asyncio.gather(tools.later('cut'), tools.later())",
		"asyncio.run(asyncio.wait_for(tools.later(), 3600))",
		"tools.keys()",
		"await tools.laterkeys()",
	} {
		for range 5 {
			res := run(src, context.Canceled)
			if res.Stop != StopCancelled || res.Exception == nil || res.Exception.Type != "KeyboardInterrupt" {
				t.Errorf("%s: %s", src, resultJSON(res))
				break
			}
		}
		if child && strings.Contains(src, "keys") {
			// The contexts made from one whose time has passed are done a moment later,
			// that of the Execute too.
			continue
		}
		if res := run(src, context.DeadlineExceeded); res.Stop != StopTime {
			t.Errorf("%s: %s", src, resultJSON(res))
		}
	}

	// The handlers of the interrupt go on after a tool that fails.
	res := run(`
try: tools.wait()
finally:
    try: tools.wait('cut')
    except tools.ToolError as e: print(e)
    print('and the rest')
`, context.Canceled)
	if res.Stop != StopCancelled || res.Stdout != "the request was cut\nand the rest\n" {
		t.Errorf("handlers: %s", resultJSON(res))
	}
}

func TestToolErrorAtTheEnd(t *testing.T) { checkToolErrorAtTheEnd(t, newTestExecutor, false) }
