package orochi

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// NewInt returns the Python int v.
func (t *Thread) NewInt(v int64) Object {
	t.check()
	return t.wrap(vm.PyLong_FromLong(v))
}

// NewStr returns the Python str s.
func (t *Thread) NewStr(s string) Object {
	t.check()
	return t.wrap(vm.PyUnicode_FromString(s))
}

// NewFloat returns the Python float v.
func (t *Thread) NewFloat(v float64) Object {
	t.check()
	return t.wrap(vm.PyFloat_FromDouble(v))
}

// NewBool returns True or False.
func (t *Thread) NewBool(v bool) Object {
	t.check()
	return t.wrap(vm.PyBool_FromLong(v))
}

// NewBytes returns the Python bytes of a copy of b.
func (t *Thread) NewBytes(b []byte) Object {
	t.check()
	return t.wrap(vm.PyBytes_FromString(string(b)))
}

// NewBigInt returns the Python int x.
func (t *Thread) NewBigInt(x *big.Int) Object {
	t.check()
	if x == nil {
		return t.wrap(vm.Py_None)
	}
	return t.wrap(vm.PyLong_FromBig(new(big.Int).Set(x)))
}

// NewList returns a Python list of items.
func (t *Thread) NewList(items ...Object) (Object, error) {
	t.check()
	if err := t.checkObjects(items); err != nil {
		return Object{}, err
	}
	return t.wrap(vm.PyList_Pack(unwrapObjects(items)...)), nil
}

// NewDict returns a new empty Python dict.
func (t *Thread) NewDict() Object {
	t.check()
	return t.wrap(vm.PyDict_New())
}

// NewTuple returns a Python tuple of items.
func (t *Thread) NewTuple(items ...Object) (Object, error) {
	t.check()
	if err := t.checkObjects(items); err != nil {
		return Object{}, err
	}
	return t.wrap(vm.PyTuple_Pack(unwrapObjects(items)...)), nil
}

// Int converts obj to an int64 as CPython's PyLong_AsLongLong does: int
// subclasses and __index__ are accepted, and overflow raises OverflowError.
func (t *Thread) Int(obj Object) (int64, error) {
	t.check()
	if err := t.checkObject(obj); err != nil {
		return 0, err
	}
	if !vm.PyObject_IsPlain(obj.value) {
		defer t.passes(t.begins())
	}
	v := vm.PyLong_AsLongLong(t.ts, obj.value)
	if v == -1 && vm.PyErr_Occurred(t.ts) != nil {
		return 0, t.pyError()
	}
	return v, nil
}

func (t *Thread) uint(obj Object) (uint64, error) {
	v := vm.PyLong_AsUnsignedLongLong(t.ts, obj.value)
	if v == math.MaxUint64 && vm.PyErr_Occurred(t.ts) != nil {
		return 0, t.pyError()
	}
	return v, nil
}

// BigInt converts obj to a big.Int as PyNumber_Index does: int subclasses
// and __index__ are accepted. The result is a copy the caller may change.
func (t *Thread) BigInt(obj Object) (*big.Int, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return nil, err
	}
	v := vm.PyNumber_Index(t.ts, obj.value)
	if v.IsNULL() {
		return nil, t.pyError()
	}
	x, ok := vm.PyLong_AsBigCopy(v)
	if !ok {
		return nil, t.pyError()
	}
	return x, nil
}

// Float converts obj to a float64 as CPython's PyFloat_AsDouble does:
// floats, ints, __float__ and __index__ are accepted.
func (t *Thread) Float(obj Object) (float64, error) {
	t.check()
	if err := t.checkObject(obj); err != nil {
		return 0, err
	}
	if !vm.PyObject_IsPlain(obj.value) {
		defer t.passes(t.begins())
	}
	v := vm.PyFloat_AsDouble(t.ts, obj.value)
	if v == -1 && vm.PyErr_Occurred(t.ts) != nil {
		return 0, t.pyError()
	}
	return v, nil
}

// String converts obj to a Go string. obj must be a str or subclass; use
// Str for Python's general str(obj) conversion.
func (t *Thread) String(obj Object) (string, error) {
	t.check()
	if err := t.checkObject(obj); err != nil {
		return "", err
	}
	if s, ok := vm.PyUnicode_AsGoString(obj.value); ok {
		return s, nil
	}
	t.setException(t.interp.typeError, fmt.Sprintf("expected str, %.200s found", vm.Py_TYPE(obj.value).TpName))
	return "", t.pyError()
}

// Bytes converts obj to bytes. obj must be a bytes object or subclass; the
// result is a copy.
func (t *Thread) Bytes(obj Object) ([]byte, error) {
	t.check()
	if err := t.checkObject(obj); err != nil {
		return nil, err
	}
	s, ok := vm.PyBytes_AsString(t.ts, obj.value)
	if !ok {
		return nil, t.pyError()
	}
	return []byte(s), nil
}

// Bool converts obj with Python truth testing, bool(obj).
func (t *Thread) Bool(obj Object) (bool, error) { return t.Truth(obj) }

// FromGo converts a Go value to a Python object.
//
// bool, integers, floats, string and []byte convert to the corresponding
// Python scalar. *big.Int and big.Int convert to int. Slices and arrays
// convert to lists, maps to dicts, and structs to dicts of their exported
// fields (a `python:"name"` tag renames a field). Pointers are followed;
// nil pointers, interfaces, slices and maps become None. An Object of
// this interpreter is returned unchanged. Conversion is recursive; deeply
// recursive or cyclic values are rejected rather than recursing forever.
func (t *Thread) FromGo(x any) (Object, error) {
	t.check()
	switch x.(type) {
	case nil, bool, int, int64, float64, string, []byte, Object:
	default:
		defer t.passes(t.begins())
	}
	return t.fromGoValue(reflect.ValueOf(x), 0)
}

func (t *Thread) fromGoValue(v reflect.Value, depth int) (Object, error) {
	if depth > 100 {
		return Object{}, fmt.Errorf("orochi: recursive Go value")
	}
	if !v.IsValid() {
		return t.wrap(vm.Py_None), nil
	}
	if v.CanInterface() {
		switch x := v.Interface().(type) {
		case Object:
			if err := t.checkObject(x); err != nil {
				return Object{}, err
			}
			return x, nil
		case *Object:
			if x == nil {
				return t.wrap(vm.Py_None), nil
			}
			if err := t.checkObject(*x); err != nil {
				return Object{}, err
			}
			return *x, nil
		case big.Int:
			return t.NewBigInt(&x), nil
		case *big.Int:
			return t.NewBigInt(x), nil
		}
	}
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return t.wrap(vm.Py_None), nil
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Bool:
		return t.wrap(vm.PyBool_FromLong(v.Bool())), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return t.wrap(vm.PyLong_FromLong(v.Int())), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return t.wrap(vm.PyLong_FromUnsignedLong(v.Uint())), nil
	case reflect.Float32, reflect.Float64:
		return t.wrap(vm.PyFloat_FromDouble(v.Float())), nil
	case reflect.String:
		return t.wrap(vm.PyUnicode_FromString(v.String())), nil
	case reflect.Slice:
		if v.IsNil() {
			return t.wrap(vm.Py_None), nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return t.wrap(vm.PyBytes_FromString(string(v.Bytes()))), nil
		}
		fallthrough
	case reflect.Array:
		if v.Kind() == reflect.Array || v.Type().Elem().Kind() != reflect.Uint8 {
			items := make([]vm.Value, v.Len())
			for i := range items {
				obj, err := t.fromGoValue(v.Index(i), depth+1)
				if err != nil {
					return Object{}, err
				}
				items[i] = obj.value
			}
			return t.wrap(vm.PyList_Pack(items...)), nil
		}
	case reflect.Map:
		if v.IsNil() {
			return t.wrap(vm.Py_None), nil
		}
		dict := vm.PyDict_New()
		keys := v.MapKeys()
		if v.Type().Key().Kind() == reflect.String {
			sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		}
		for _, key := range keys {
			keyObj, err := t.fromGoValue(key, depth+1)
			if err != nil {
				return Object{}, err
			}
			valueObj, err := t.fromGoValue(v.MapIndex(key), depth+1)
			if err != nil {
				return Object{}, err
			}
			if vm.PyDict_SetItem(t.ts, dict, keyObj.value, valueObj.value) < 0 {
				return Object{}, t.pyError()
			}
		}
		return t.wrap(dict), nil
	case reflect.Struct:
		dict := vm.PyDict_New()
		for _, field := range reflect.VisibleFields(v.Type()) {
			if field.PkgPath != "" {
				continue
			}
			name, skip := pythonFieldName(field)
			if skip {
				continue
			}
			value, err := t.fromGoValue(v.FieldByIndex(field.Index), depth+1)
			if err != nil {
				return Object{}, err
			}
			if vm.PyDict_SetItemString(t.ts, dict, name, value.value) < 0 {
				return Object{}, t.pyError()
			}
		}
		return t.wrap(dict), nil
	}
	return Object{}, fmt.Errorf("orochi: cannot convert Go value of type %s to Python", v.Type())
}

func pythonFieldName(field reflect.StructField) (string, bool) {
	tag := field.Tag.Get("python")
	if tag == "-" {
		return "", true
	}
	if comma := strings.IndexByte(tag, ','); comma >= 0 {
		tag = tag[:comma]
	}
	if tag != "" {
		return tag, false
	}
	return field.Name, false
}

// ToGo converts a Python object into dst, which must be a non-nil pointer.
// Dicts convert to maps and structs, lists and tuples to slices. Struct
// fields are matched by their `python` tag or exported field name, with a
// case-insensitive fallback; unknown keys are ignored and missing keys
// leave fields unchanged. *big.Int receives arbitrary-precision ints.
//
// An object that is in the containers more than once is converted each time.
// So that a small object that Python code made cannot take all memory or run
// without end, the end of the Run's context, its budget (1,024 steps for
// 1,024 items) and the memory limit stop the conversion of many items.
func (t *Thread) ToGo(obj Object, dst any) error {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return err
	}
	if dst == nil {
		return fmt.Errorf("orochi: ToGo destination is nil")
	}
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("orochi: ToGo destination must be a non-nil pointer")
	}
	t.items = 0
	return t.assignPython(obj, rv.Elem(), 0)
}

func (t *Thread) conversionError(typeObject vm.Value, format string, args ...any) error {
	exc := vm.PyObject_CallOneArg(t.ts, typeObject, vm.PyUnicode_FromString(fmt.Sprintf(format, args...)))
	if exc.IsNULL() {
		return t.pyError()
	}
	return describeException(t.ts, t.interp, exc)
}

func (t *Thread) assignPython(obj Object, rv reflect.Value, depth int) error {
	if depth > 100 {
		return fmt.Errorf("orochi: recursive Python value")
	}
	if !rv.CanSet() {
		return fmt.Errorf("orochi: cannot set Go value of type %s", rv.Type())
	}
	if rv.Type() == reflect.TypeOf(Object{}) {
		rv.Set(reflect.ValueOf(obj))
		return nil
	}
	if rv.Kind() == reflect.Pointer {
		if obj.IsNone() {
			rv.SetZero()
			return nil
		}
		p := reflect.New(rv.Type().Elem())
		if err := t.assignPython(obj, p.Elem(), depth+1); err != nil {
			return err
		}
		rv.Set(p)
		return nil
	}
	if rv.Kind() == reflect.Interface {
		if obj.IsNone() {
			rv.SetZero()
			return nil
		}
		if rv.NumMethod() == 0 {
			x, err := t.pythonAsAny(obj, depth+1)
			if err != nil {
				return err
			}
			if x == nil {
				rv.SetZero()
			} else {
				rv.Set(reflect.ValueOf(x))
			}
			return nil
		}
		return fmt.Errorf("orochi: cannot convert Python object to non-empty interface %s", rv.Type())
	}

	switch rv.Kind() {
	case reflect.Bool:
		x, err := t.Bool(obj)
		if err != nil {
			return err
		}
		rv.SetBool(x)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		x, err := t.Int(obj)
		if err != nil {
			return err
		}
		if rv.OverflowInt(x) {
			return t.conversionError(t.interp.overflowError, "Python int too large for Go %s", rv.Type())
		}
		rv.SetInt(x)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		x, err := t.uint(obj)
		if err != nil {
			return err
		}
		if rv.OverflowUint(x) {
			return t.conversionError(t.interp.overflowError, "Python int too large for Go %s", rv.Type())
		}
		rv.SetUint(x)
		return nil
	case reflect.Float32, reflect.Float64:
		x, err := t.Float(obj)
		if err != nil {
			return err
		}
		if rv.Kind() == reflect.Float32 && !math.IsInf(x, 0) && math.Abs(x) > math.MaxFloat32 {
			return t.conversionError(t.interp.overflowError, "Python float too large for Go float32")
		}
		rv.SetFloat(x)
		return nil
	case reflect.String:
		x, err := t.String(obj)
		if err != nil {
			return err
		}
		rv.SetString(x)
		return nil
	case reflect.Slice:
		if obj.IsNone() {
			rv.SetZero()
			return nil
		}
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			x, err := t.Bytes(obj)
			if err != nil {
				return err
			}
			rv.SetBytes(x)
			return nil
		}
		return t.assignPythonSlice(obj, rv, depth)
	case reflect.Array:
		return t.assignPythonArray(obj, rv, depth)
	case reflect.Map:
		return t.assignPythonMap(obj, rv, depth)
	case reflect.Struct:
		if rv.Type() == reflect.TypeOf(big.Int{}) {
			x, err := t.BigInt(obj)
			if err != nil {
				return err
			}
			rv.Set(reflect.ValueOf(*x))
			return nil
		}
		return t.assignPythonStruct(obj, rv, depth)
	}
	return fmt.Errorf("orochi: cannot convert Python object to Go %s", rv.Type())
}

// checkItem checks the bounds of the Run at each item of a container that is
// converted: a list that holds the same list twice, and so on for a few tens
// of levels, has more items than fit in memory.
func (t *Thread) checkItem() error {
	t.items++
	if vm.PyThreadState_CheckItem(t.ts, int(t.items)) != 0 {
		return t.pyError()
	}
	return nil
}

func (t *Thread) sequenceItems(obj Object) ([]vm.Value, error) {
	if !vm.PyList_Check(obj.value) && !vm.PyTuple_Check(obj.value) {
		return nil, t.conversionError(t.interp.typeError, "expected list or tuple, not %.200s", vm.Py_TYPE(obj.value).TpName)
	}
	n := vm.PyObject_Length(t.ts, obj.value)
	if n < 0 {
		return nil, t.pyError()
	}
	// The __len__ of a subclass can return any number: the room is for the
	// items that the list or tuple has.
	items := make([]vm.Value, 0, min(n, len(vm.PySequence_Fast_ITEMS(obj.value))))
	for i := range n {
		if err := t.checkItem(); err != nil {
			return nil, err
		}
		item := vm.PyObject_GetItem(t.ts, obj.value, vm.PyLong_FromLong(int64(i)))
		if item.IsNULL() {
			return nil, t.pyError()
		}
		items = append(items, item)
	}
	return items, nil
}

func (t *Thread) assignPythonSlice(obj Object, rv reflect.Value, depth int) error {
	if obj.IsNone() {
		rv.SetZero()
		return nil
	}
	items, err := t.sequenceItems(obj)
	if err != nil {
		return err
	}
	out := reflect.MakeSlice(rv.Type(), len(items), len(items))
	for i, item := range items {
		if err := t.assignPython(t.wrap(item), out.Index(i), depth+1); err != nil {
			return err
		}
	}
	rv.Set(out)
	return nil
}

func (t *Thread) assignPythonArray(obj Object, rv reflect.Value, depth int) error {
	items, err := t.sequenceItems(obj)
	if err != nil {
		return err
	}
	if len(items) != rv.Len() {
		return t.conversionError(t.interp.valueError, "sequence has length %d, not %d", len(items), rv.Len())
	}
	for i, item := range items {
		if err := t.assignPython(t.wrap(item), rv.Index(i), depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (t *Thread) mappingItems(obj Object) ([][2]vm.Value, error) {
	if !vm.PyMapping_Check(obj.value) {
		return nil, t.conversionError(t.interp.typeError, "expected mapping, not %.200s", vm.Py_TYPE(obj.value).TpName)
	}
	keys := vm.PyMapping_Keys(t.ts, obj.value)
	if keys.IsNULL() {
		return nil, t.pyError()
	}
	n := vm.PyObject_Length(t.ts, keys)
	if n < 0 {
		return nil, t.pyError()
	}
	pairs := make([][2]vm.Value, 0, n)
	for i := 0; i < n; i++ {
		if err := t.checkItem(); err != nil {
			return nil, err
		}
		key := vm.PyObject_GetItem(t.ts, keys, vm.PyLong_FromLong(int64(i)))
		if key.IsNULL() {
			return nil, t.pyError()
		}
		value := vm.PyObject_GetItem(t.ts, obj.value, key)
		if value.IsNULL() {
			return nil, t.pyError()
		}
		pairs = append(pairs, [2]vm.Value{key, value})
	}
	return pairs, nil
}

func (t *Thread) assignPythonMap(obj Object, rv reflect.Value, depth int) error {
	if obj.IsNone() {
		rv.SetZero()
		return nil
	}
	pairs, err := t.mappingItems(obj)
	if err != nil {
		return err
	}
	out := reflect.MakeMapWithSize(rv.Type(), len(pairs))
	for _, pair := range pairs {
		key := reflect.New(rv.Type().Key()).Elem()
		if err := t.assignPython(t.wrap(pair[0]), key, depth+1); err != nil {
			return err
		}
		value := reflect.New(rv.Type().Elem()).Elem()
		if err := t.assignPython(t.wrap(pair[1]), value, depth+1); err != nil {
			return err
		}
		out.SetMapIndex(key, value)
	}
	rv.Set(out)
	return nil
}

func (t *Thread) assignPythonStruct(obj Object, rv reflect.Value, depth int) error {
	if !vm.PyMapping_Check(obj.value) {
		return t.conversionError(t.interp.typeError, "expected mapping, not %.200s", vm.Py_TYPE(obj.value).TpName)
	}
	pairs, err := t.mappingItems(obj)
	if err != nil {
		return err
	}
	lookup := func(name string) (vm.Value, bool) {
		var folded vm.Value
		foldedFound := false
		for _, pair := range pairs {
			key, ok := vm.PyUnicode_AsGoString(pair[0])
			if !ok {
				continue
			}
			if key == name {
				return pair[1], true
			}
			if !foldedFound && strings.EqualFold(key, name) {
				folded = pair[1]
				foldedFound = true
			}
		}
		return folded, foldedFound
	}
	for _, field := range reflect.VisibleFields(rv.Type()) {
		if field.PkgPath != "" {
			continue
		}
		name, skip := pythonFieldName(field)
		if skip {
			continue
		}
		value, found := lookup(name)
		if !found {
			continue
		}
		fv := rv.FieldByIndex(field.Index)
		if !fv.CanSet() {
			continue
		}
		if err := t.assignPython(t.wrap(value), fv, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (t *Thread) pythonAsAny(obj Object, depth int) (any, error) {
	if depth > 100 {
		return nil, fmt.Errorf("orochi: recursive Python value")
	}
	if obj.IsNone() {
		return nil, nil
	}
	if vm.PyBool_Check(obj.value) {
		return vm.Is(obj.value, vm.Py_True), nil
	}
	if vm.PyLong_Check(obj.value) {
		if x, err := t.Int(obj); err == nil {
			return x, nil
		}
		vm.PyErr_Clear(t.ts)
		return t.BigInt(obj)
	}
	if vm.PyFloat_Check(obj.value) {
		return t.Float(obj)
	}
	if vm.PyUnicode_Check(obj.value) {
		return t.String(obj)
	}
	if vm.PyBytes_Check(obj.value) {
		return t.Bytes(obj)
	}
	if vm.PyList_Check(obj.value) || vm.PyTuple_Check(obj.value) {
		items, err := t.sequenceItems(obj)
		if err != nil {
			return nil, err
		}
		out := make([]any, len(items))
		for i, item := range items {
			x, err := t.pythonAsAny(t.wrap(item), depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	}
	if vm.PyMapping_Check(obj.value) {
		pairs, err := t.mappingItems(obj)
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(pairs))
		for _, pair := range pairs {
			key, ok := vm.PyUnicode_AsGoString(pair[0])
			if !ok {
				return nil, t.conversionError(t.interp.typeError, "cannot convert a non-string dict key to interface{}")
			}
			x, err := t.pythonAsAny(t.wrap(pair[1]), depth+1)
			if err != nil {
				return nil, err
			}
			out[key] = x
		}
		return out, nil
	}
	if t.rest != nil && t.rest.goValues {
		return nil, t.conversionError(t.interp.typeError, "cannot convert '%.200s' object to a Go value", vm.Py_TYPE(obj.value).TpName)
	}
	return obj, nil
}
