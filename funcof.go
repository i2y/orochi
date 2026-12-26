package orochi

import (
	"context"
	"fmt"
	"reflect"
)

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// FuncOf makes a Python builtin function named name by reflecting goFunc.
// Positional arguments convert with the same rules as Args.Unpack and
// Thread.ToGo. Results convert with Thread.FromGo. A final error result is
// not exposed to Python: a non-nil value becomes the function's exception, as Func says,
// and nil is omitted. Multiple non-error results become a tuple. A first
// parameter of type context.Context gets the context of the Run
// (Thread.Context) and is no argument of the Python function.
//
// Go reflection does not expose the names of parameters, so the function takes
// keyword arguments and default values only with a HostFunction.Signature.
func FuncOf(name string, goFunc any) *HostFunction {
	fn := reflectFunc("FuncOf", goFunc)
	hf := Func(name, func(t *Thread, args Args) (Object, error) {
		var few [4]reflect.Value // saves the allocation for most functions
		in, err := fn.arguments(t, name, args, few[:0])
		if err != nil {
			return Object{}, err
		}
		var ctx context.Context
		if fn.context {
			ctx = t.Context()
		}
		out, err := fn.call(ctx, in)
		if err != nil {
			return Object{}, err
		}
		return fn.results(t, out)
	})
	hf.reflected = fn
	return hf
}

// reflectedFunc is a Go function that FuncOf or AsyncFuncOf makes one of
// Python of.
type reflectedFunc struct {
	value reflect.Value
	// params are the types of the arguments of the Python function, and rest is the
	// type of the last parameter of a variadic function, a slice, or nil.
	params []reflect.Type
	rest   reflect.Type
	// context says that the first parameter is a context.Context, which is no
	// argument, and fails that the last result is an error, which is no result.
	context, fails bool
}

// reflectFunc returns goFunc for maker, FuncOf or AsyncFuncOf, or panics.
func reflectFunc(maker string, goFunc any) *reflectedFunc {
	rv := reflect.ValueOf(goFunc)
	if !rv.IsValid() || rv.Kind() != reflect.Func || rv.IsNil() {
		panic("orochi: " + maker + " requires a function")
	}
	typeErrorCount := 0
	typ := rv.Type()
	for i := 0; i < typ.NumOut(); i++ {
		if typ.Out(i).Implements(errorType) {
			typeErrorCount++
		}
	}
	if typeErrorCount > 1 || (typeErrorCount == 1 && !typ.Out(typ.NumOut()-1).Implements(errorType)) {
		panic("orochi: " + maker + " functions may return error only as their final result")
	}
	fn := &reflectedFunc{value: rv, fails: typeErrorCount == 1}
	for i := range typ.NumIn() {
		fn.params = append(fn.params, typ.In(i))
	}
	if len(fn.params) != 0 && fn.params[0] == contextType {
		fn.context, fn.params = true, fn.params[1:]
	}
	if typ.IsVariadic() {
		last := len(fn.params) - 1
		fn.rest, fn.params = fn.params[last], fn.params[:last]
	}
	return fn
}

// arguments converts args, those of a call of the Python function name, for
// call. It appends them to in, an empty slice.
func (fn *reflectedFunc) arguments(t *Thread, name string, args Args, in []reflect.Value) ([]reflect.Value, error) {
	if args.KeywordCount() != 0 {
		return nil, args.typeError(name, name+"() takes no keyword arguments")
	}
	n := args.Len()
	if n < len(fn.params) || n > len(fn.params) && fn.rest == nil {
		want := fmt.Sprintf("%d", len(fn.params))
		if fn.rest != nil {
			want = fmt.Sprintf("at least %d", len(fn.params))
		}
		return nil, args.typeError(name, fmt.Sprintf("%s() takes %s arguments (%d given)", name, want, n))
	}
	if fn.context {
		in = append(in, reflect.Value{}) // for call
	}
	for i, typ := range fn.params {
		v, err := reflectArgument(t, args.Arg(i), typ)
		if err != nil {
			return nil, err
		}
		in = append(in, v)
	}
	if fn.rest != nil {
		elem := fn.rest.Elem()
		rest := reflect.MakeSlice(fn.rest, n-len(fn.params), n-len(fn.params))
		for i := range rest.Len() {
			v, err := reflectArgument(t, args.Arg(len(fn.params)+i), elem)
			if err != nil {
				return nil, err
			}
			rest.Index(i).Set(v)
		}
		in = append(in, rest)
	}
	return in, nil
}

// call calls the function with in, what arguments returned, and with ctx if it
// takes one. It returns the results but the error.
func (fn *reflectedFunc) call(ctx context.Context, in []reflect.Value) ([]reflect.Value, error) {
	if fn.context {
		in[0] = reflect.ValueOf(ctx)
	}
	var out []reflect.Value
	if fn.rest != nil {
		out = fn.value.CallSlice(in)
	} else {
		out = fn.value.Call(in)
	}
	if fn.fails {
		last := out[len(out)-1]
		out = out[:len(out)-1]
		if !isNilReflect(last) {
			return nil, last.Interface().(error)
		}
	}
	return out, nil
}

// results converts what call returned.
func (fn *reflectedFunc) results(t *Thread, out []reflect.Value) (Object, error) {
	switch len(out) {
	case 0:
		return None, nil
	case 1:
		return t.FromGo(out[0].Interface())
	}
	objects := make([]Object, len(out))
	for i, value := range out {
		obj, err := t.FromGo(value.Interface())
		if err != nil {
			return Object{}, err
		}
		objects[i] = obj
	}
	return t.NewTuple(objects...)
}

func reflectArgument(t *Thread, obj Object, typ reflect.Type) (reflect.Value, error) {
	if typ == reflect.TypeOf(Object{}) {
		return reflect.ValueOf(obj), nil
	}
	v := reflect.New(typ).Elem()
	t.items = 0
	if err := t.assignPython(obj, v, 0); err != nil {
		return reflect.Value{}, err
	}
	return v, nil
}

func isNilReflect(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}
