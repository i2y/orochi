package orochi

import (
	"context"
	"fmt"
	"reflect"

	"github.com/i2y/orochi/internal/vm"
)

// AsyncWork is the work of a call of an asynchronous host function (AsyncFunc).
// It runs on a goroutine of its own and does not hold the GIL, so it must not
// use a Thread, an Args or the contents of an Object.
//
// ctx has the values and the deadline of the context of the Run whose Python
// code made the call (Thread.Context). It is done when nobody waits for the
// result any more: when the task that awaits it is cancelled or the coroutine
// is closed, when the Run's own ctx is done, when the interpreter is closed, and
// some time after the event loop was closed, as a loop tells nobody of that: at
// the latest when another event loop awaits such a function for the first time.
// A loop that is never closed keeps its works. The context is done too once the
// call has its result, except when that is an AsyncResult: the object that it
// made can depend on the context still, which then lasts until the Run's ctx is
// done, the interpreter is closed, or nothing refers to the context any more.
//
// The result converts with Thread.FromGo, in the thread of the event loop. An
// AsyncResult is called there instead. A non-nil error becomes the exception of
// the await, as the error of a function of Func does.
type AsyncWork func(ctx context.Context) (any, error)

// AsyncResult makes the Python object of the result of an AsyncWork: a work
// whose result Thread.FromGo cannot convert, or one that is to be an instance of
// a Class, returns an AsyncResult. It is called in the thread of the event
// loop, holds the GIL, and should not block.
//
// It is not called when nobody waits for the result any more. A work that
// returns something that must be closed watches its ctx, which is done then.
type AsyncResult func(t *Thread) (Object, error)

// AsyncFunc makes a Python coroutine function named name, one that Python code
// awaits, as if `async def` had made it. While the work of a call runs, on a
// goroutine, the event loop runs the other tasks of the program.
//
// start is called when the coroutine first runs, in the thread of the event
// loop, with the Thread of the call, whose rules are those of Func. It takes
// what the work needs out of args and returns the work; an error is the
// exception of the await. It should not block.
//
// Python code can cancel the await, with Task.cancel, asyncio.wait_for,
// asyncio.timeout and so on. The await ends at once. The work goes on until it
// looks at its ctx, and what it returns is dropped. Interpreter.Close does the
// same with the works that still run: it does not wait for them.
//
// A panic of the work goes on in the goroutine of the Run, with a value that
// wraps the one of the work and has the stack of its goroutine in its message.
// When nobody waits for the work any more, it goes on in the work's own
// goroutine.
//
// The function works with every event loop that has add_reader, as those of
// asyncio have on Unix, and with that of package asgi. The host function's
// module does not import asyncio.
func AsyncFunc(name string, start func(t *Thread, args Args) (AsyncWork, error)) *HostFunction {
	if name == "" {
		panic("orochi: AsyncFunc name is empty")
	}
	if start == nil {
		panic("orochi: AsyncFunc function is nil")
	}
	return &HostFunction{name: name, start: start}
}

var contextType = reflect.TypeFor[context.Context]()

// AsyncFuncOf makes a Python coroutine function named name (see AsyncFunc) by
// reflecting goFunc, which is the work. Arguments and results convert as those
// of FuncOf do: the arguments before the goroutine of the work starts, the
// results after it has returned. A first parameter of type context.Context gets
// the ctx of the work and is no argument of the Python function.
//
// AsyncFuncOf panics where FuncOf does, and when a parameter has or holds the
// type Object, whose contents the function could not use without the GIL. An
// argument for a parameter of type any that has no Go value raises TypeError.
func AsyncFuncOf(name string, goFunc any) *HostFunction {
	fn := reflectFunc("AsyncFuncOf", goFunc)
	typ := fn.value.Type()
	for i := range typ.NumIn() {
		if holdsObject(typ.In(i), map[reflect.Type]bool{}) {
			panic(fmt.Sprintf("orochi: AsyncFuncOf function has a parameter of type %s, whose contents the function could not use without the GIL", typ.In(i)))
		}
	}
	hf := AsyncFunc(name, func(t *Thread, args Args) (AsyncWork, error) {
		t.more().goValues = true
		in, err := fn.arguments(t, name, args, make([]reflect.Value, 0, typ.NumIn()))
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (any, error) {
			out, err := fn.call(ctx, in)
			if err != nil {
				return nil, err
			}
			switch len(out) {
			case 0:
				return nil, nil
			case 1:
				return out[0].Interface(), nil
			}
			results := make(asyncResults, len(out))
			for i, v := range out {
				results[i] = v.Interface()
			}
			return results, nil
		}, nil
	})
	hf.reflected = fn
	return hf
}

// asyncResults are the results of a function of AsyncFuncOf that has several.
type asyncResults []any

// holdsObject reports whether a value of the type typ can hold an Object, but
// for one in an interface. seen are the types that were looked at.
func holdsObject(typ reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[typ] {
		return false
	}
	seen[typ] = true
	if typ == reflect.TypeFor[Object]() {
		return true
	}
	switch typ.Kind() {
	case reflect.Array, reflect.Pointer, reflect.Slice:
		return holdsObject(typ.Elem(), seen)
	case reflect.Map:
		return holdsObject(typ.Key(), seen) || holdsObject(typ.Elem(), seen)
	case reflect.Struct:
		for i := range typ.NumField() {
			if f := typ.Field(i); f.IsExported() && holdsObject(f.Type, seen) {
				return true
			}
		}
	}
	return false
}

// asyncFunction describes a coroutine function whose work is the host's: that
// of a HostFunction, or an asynchronous method of a class.
type asyncFunction struct {
	name, qualname, module string
	doc                    string // "" for the default
	// params are the declared parameters, or nil.
	params *vm.HostParams
	// what names the function in the errors that orochi raises for it.
	what  string
	start func(t *Thread, args Args) (AsyncWork, error)
	// method is set, instead of start, for the function of a class. It returns
	// the start of a call for self, the first argument, which is not one of
	// the Args, and the binding of the instance, to which the Threads of start
	// and of an AsyncResult bind what they Bind (callbackThread). It returns
	// false with an exception set when self is no live instance.
	method func(ts *vm.ThreadState, self vm.Value) (start func(t *Thread, args Args) (AsyncWork, error), parent *binding, ok bool)
	// raise raises an error of start, of the work or of an AsyncResult; nil for
	// raiseHostError.
	raise func(t *Thread, err error)
}

// makeAsyncFunction returns the coroutine function that f describes, or NULL
// with an exception set.
func (i *Interpreter) makeAsyncFunction(ts *vm.ThreadState, f *asyncFunction) vm.Value {
	standard, self := hostFunctionDoc, ""
	if f.method != nil {
		standard, self = hostMethodDoc, "self"
	}
	doc := f.doc
	switch {
	case doc != "":
	case f.params != nil:
		doc = standard
	default:
		doc = functionDoc(nil, f.name, "", "", standard)
	}
	return vm.PyHostFunction_New(ts, &vm.HostFunctionDef{
		Name:     f.name,
		Qualname: f.qualname,
		Module:   f.module,
		Doc:      doc,
		Params:   f.params,
		Self:     self,
		Begin: func(ts *vm.ThreadState, loop int64, args *vm.TupleObject, kwargs *vm.DictObject) (vm.HostWork, bool) {
			return i.beginAsync(ts, f, loop, args, kwargs)
		},
	})
}

// asyncOutcome is what an AsyncWork returned.
type asyncOutcome struct {
	result any
	err    error
}

// beginAsync calls the start of f, for a call in the event loop with the number
// loop. It returns false with an exception set when there is no work.
func (i *Interpreter) beginAsync(ts *vm.ThreadState, f *asyncFunction, loop int64, args *vm.TupleObject, kwargs *vm.DictObject) (vm.HostWork, bool) {
	start := f.start
	var parent *binding
	if f.method != nil {
		if vm.PyTuple_GET_SIZE(args) == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, f.what+"() needs an instance as its first argument")
			return vm.HostWork{}, false
		}
		var ok bool
		if start, parent, ok = f.method(ts, vm.PyTuple_GET_ITEM(args, 0)); !ok {
			return vm.HostWork{}, false
		}
	}
	t := i.callbackThread(ts, parent)
	defer t.leave()
	a := tupleDictArgs(t, args, kwargs)
	if f.method != nil {
		a.values = a.values[1:]
	}
	if f.params != nil && (a.kwnames != nil || len(a.values) != len(f.params.Names())) {
		// Only code that takes the function apart gets here.
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, f.what+"() did not get its declared parameters")
		return vm.HostWork{}, false
	}
	t.more().loop = loop
	work, err := start(t, a)
	vm.PyThreadState_HostReturn(ts)
	if err != nil {
		f.raiseError(t, err)
		return vm.HostWork{}, false
	}
	if work == nil {
		t.setException(i.runtimeError, f.what+" returned no work and no error")
		return vm.HostWork{}, false
	}
	// The goroutine of the work has Run only, and with it nothing of the
	// interpreter.
	out := new(asyncOutcome)
	return vm.HostWork{
		Run:    func(ctx context.Context) { out.result, out.err = work(ctx) },
		Finish: func(ts *vm.ThreadState) (vm.Value, bool) { return i.finishAsync(ts, f, parent, out) },
		Cancel: t.more().onCancel,
	}, true
}

// finishAsync returns the result of a call of f whose work left out, or NULL
// with an exception set, and whether it can still need the context of the work.
func (i *Interpreter) finishAsync(ts *vm.ThreadState, f *asyncFunction, parent *binding, out *asyncOutcome) (_ vm.Value, lingers bool) {
	t := i.callbackThread(ts, parent)
	defer t.leave()
	if out.err != nil {
		f.raiseError(t, out.err)
		return vm.NULL, false
	}
	if results, ok := out.result.(asyncResults); ok {
		objects := make([]Object, len(results))
		for j, x := range results {
			v, made := f.convert(t, x)
			if v.IsNULL() {
				return vm.NULL, false
			}
			objects[j] = t.wrap(v)
			lingers = lingers || made
		}
		return vm.PyTuple_Pack(unwrapObjects(objects)...), lingers
	}
	return f.convert(t, out.result)
}

// convert returns the Python object of x, a result of a work, or NULL with an
// exception set, and whether an AsyncResult made it.
func (f *asyncFunction) convert(t *Thread, x any) (_ vm.Value, made bool) {
	var obj Object
	var err error
	switch x := x.(type) {
	case AsyncResult:
		obj, err = callAsyncResult(t, x)
		made = true
	case func(*Thread) (Object, error):
		obj, err = callAsyncResult(t, x)
		made = true
	default:
		obj, err = t.FromGo(x)
	}
	if err != nil {
		f.raiseError(t, err)
		return vm.NULL, false
	}
	return t.callbackResult(obj, f.what), made
}

func callAsyncResult(t *Thread, result AsyncResult) (Object, error) {
	if result == nil {
		return Object{}, fmt.Errorf("the AsyncResult is nil")
	}
	obj, err := result(t)
	vm.PyThreadState_HostReturn(t.ts)
	return obj, err
}

func (f *asyncFunction) raiseError(t *Thread, err error) {
	if f.raise != nil {
		f.raise(t, err)
		return
	}
	t.raiseHostError(err, f.what)
}
