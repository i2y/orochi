package orochi

import (
	"fmt"
	"reflect"
)

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// FuncOf makes a Python builtin function named name by reflecting goFunc.
// Positional arguments convert with the same rules as Args.Unpack and
// Thread.ToGo. Results convert with Thread.FromGo. A final error result is
// not exposed to Python: a non-nil value becomes the function's exception,
// and nil is omitted. Multiple non-error results become a tuple.
//
// Keyword arguments are rejected because Go reflection does not expose
// parameter names.
func FuncOf(name string, goFunc any) *HostFunction {
	rv := reflect.ValueOf(goFunc)
	if !rv.IsValid() || rv.Kind() != reflect.Func {
		panic("orochi: FuncOf requires a function")
	}
	typeErrorCount := 0
	typ := rv.Type()
	for i := 0; i < typ.NumOut(); i++ {
		if typ.Out(i).Implements(errorType) {
			typeErrorCount++
		}
	}
	if typeErrorCount > 1 || (typeErrorCount == 1 && !typ.Out(typ.NumOut()-1).Implements(errorType)) {
		panic("orochi: FuncOf functions may return error only as their final result")
	}
	return Func(name, func(t *Thread, args Args) (Object, error) {
		return callReflect(t, name, rv, args)
	})
}

func callReflect(t *Thread, name string, fn reflect.Value, args Args) (Object, error) {
	if args.KeywordCount() != 0 {
		return Object{}, args.typeError(name, name+"() takes no keyword arguments")
	}
	typ := fn.Type()
	nin := typ.NumIn()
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
		return Object{}, args.typeError(name, fmt.Sprintf("%s() takes %s arguments (%d given)", name, want, args.Len()))
	}
	in := make([]reflect.Value, 0, nin)
	for i := 0; i < fixed; i++ {
		v, err := reflectArgument(t, args.Arg(i), typ.In(i))
		if err != nil {
			return Object{}, err
		}
		in = append(in, v)
	}
	if variadic {
		elem := typ.In(nin - 1).Elem()
		rest := reflect.MakeSlice(typ.In(nin-1), args.Len()-fixed, args.Len()-fixed)
		for j := fixed; j < args.Len(); j++ {
			v, err := reflectArgument(t, args.Arg(j), elem)
			if err != nil {
				return Object{}, err
			}
			rest.Index(j - fixed).Set(v)
		}
		in = append(in, rest)
	}
	var out []reflect.Value
	if variadic {
		out = fn.CallSlice(in)
	} else {
		out = fn.Call(in)
	}
	if len(out) != 0 && out[len(out)-1].Type().Implements(errorType) {
		last := out[len(out)-1]
		out = out[:len(out)-1]
		if !isNilReflect(last) {
			return Object{}, last.Interface().(error)
		}
	}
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
