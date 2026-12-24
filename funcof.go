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
// not exposed to Python: a non-nil value becomes the function's exception,
// and nil is omitted. Multiple non-error results become a tuple. A first
// parameter of type context.Context gets the context of the Run
// (Thread.Context) and is no argument of the Python function.
//
// Keyword arguments are rejected because Go reflection does not expose
// parameter names.
func FuncOf(name string, goFunc any) *HostFunction {
	fn := reflectFunc("FuncOf", goFunc)
	return Func(name, func(t *Thread, args Args) (Object, error) {
		in, err := fn.arguments(t, name, args)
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
}

// reflectedFunc is a Go function that FuncOf or AsyncFuncOf makes one of
// Python of.
type reflectedFunc struct {
	value reflect.Value
	// context says that the first parameter is a context.Context.
	context bool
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
	return &reflectedFunc{value: rv, context: typ.NumIn() != 0 && typ.In(0) == contextType}
}

// arguments converts args, those of a call of the Python function name, for
// call.
func (fn *reflectedFunc) arguments(t *Thread, name string, args Args) ([]reflect.Value, error) {
	if args.KeywordCount() != 0 {
		return nil, args.typeError(name, name+"() takes no keyword arguments")
	}
	typ := fn.value.Type()
	first := 0 // the parameter of the first argument
	if fn.context {
		first = 1
	}
	nin := typ.NumIn() - first
	variadic := typ.IsVariadic()
	fixed := nin
	if variadic {
		fixed--
	}
	if (!variadic && args.Len() != nin) || (variadic && args.Len() < fixed) {
		want := fmt.Sprintf("%d", nin)
		if variadic {
			want = fmt.Sprintf("at least %d", fixed)
		}
		return nil, args.typeError(name, fmt.Sprintf("%s() takes %s arguments (%d given)", name, want, args.Len()))
	}
	in := make([]reflect.Value, 0, nin)
	for i := 0; i < fixed; i++ {
		v, err := reflectArgument(t, args.Arg(i), typ.In(first+i))
		if err != nil {
			return nil, err
		}
		in = append(in, v)
	}
	if variadic {
		last := typ.In(first + fixed)
		elem := last.Elem()
		rest := reflect.MakeSlice(last, args.Len()-fixed, args.Len()-fixed)
		for j := fixed; j < args.Len(); j++ {
			v, err := reflectArgument(t, args.Arg(j), elem)
			if err != nil {
				return nil, err
			}
			rest.Index(j - fixed).Set(v)
		}
		in = append(in, rest)
	}
	return in, nil
}

// call calls the function with in, and with ctx if it takes one. It returns
// the results but the error.
func (fn *reflectedFunc) call(ctx context.Context, in []reflect.Value) ([]reflect.Value, error) {
	if fn.context {
		in = append([]reflect.Value{reflect.ValueOf(ctx)}, in...)
	}
	var out []reflect.Value
	if fn.value.Type().IsVariadic() {
		out = fn.value.CallSlice(in)
	} else {
		out = fn.value.Call(in)
	}
	if len(out) != 0 && out[len(out)-1].Type().Implements(errorType) {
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
	if len(out) == 0 {
		return None, nil
	}
	objects := make([]Object, len(out))
	for i, value := range out {
		obj, err := t.FromGo(value.Interface())
		if err != nil {
			return Object{}, err
		}
		objects[i] = obj
	}
	if len(objects) == 1 {
		return objects[0], nil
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
