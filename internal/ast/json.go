package ast

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
)

// FromJSON builds a tree from the JSON that internal/cpytest/astjson.py
// writes for a tree of CPython's ast module, so that the stages after the
// parser can be tested on CPython's own trees.
//
// A node is an object with "_type" (the class name), its fields by their
// Python names, and its attributes. A constant is an object with "_const"
// naming its type and "v" holding it: an int in decimal, a float as
// float.hex() gives it, a complex as "re" and "im" floats, a str as the hex
// of its UTF-8 with surrogatepass (generalized UTF-8), bytes as hex.
func FromJSON(data []byte) (Node, error) {
	var raw any
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	v, err := loadNode(raw)
	if err != nil {
		return nil, err
	}
	return v, nil
}

var kindByName = func() map[string]Kind {
	m := make(map[string]Kind)
	for k, name := range kindNames {
		if name != "" {
			m[name] = Kind(k)
		}
	}
	return m
}()

func loadNode(raw any) (Node, error) {
	if raw == nil {
		return nil, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("ast: node is %T, not an object", raw)
	}
	name, _ := obj["_type"].(string)
	k, ok := kindByName[name]
	if !ok {
		return nil, fmt.Errorf("ast: unknown node type %q", name)
	}
	n := NewNode(k)
	v := reflect.ValueOf(n).Elem()
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Type == locType {
			loc := v.Field(i).Addr().Interface().(*Loc)
			for key, p := range map[string]*int{
				"lineno": &loc.Lineno, "col_offset": &loc.ColOffset,
				"end_lineno": &loc.EndLineno, "end_col_offset": &loc.EndColOffset,
			} {
				x, err := loadInt(obj[key])
				if err != nil {
					return nil, fmt.Errorf("ast: %s.%s: %w", name, key, err)
				}
				*p = x
			}
			continue
		}
		pyName, _, _ := strings.Cut(f.Tag.Get("py"), ",")
		if err := loadField(v.Field(i), obj[pyName]); err != nil {
			return nil, fmt.Errorf("ast: %s.%s: %w", name, pyName, err)
		}
	}
	return n, nil
}

func loadInt(raw any) (int, error) {
	switch x := raw.(type) {
	case nil:
		return 0, nil
	case json.Number:
		n, err := strconv.Atoi(string(x))
		return n, err
	}
	return 0, fmt.Errorf("not an int: %v", raw)
}

func loadField(dst reflect.Value, raw any) error {
	t := dst.Type()
	switch {
	case t.Kind() == reflect.Slice:
		if raw == nil {
			return nil
		}
		items, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("not a list: %T", raw)
		}
		s := reflect.MakeSlice(t, len(items), len(items))
		for i, item := range items {
			if err := loadField(s.Index(i), item); err != nil {
				return err
			}
		}
		dst.Set(s)
		return nil
	case t == reflect.TypeFor[ConstantValue]():
		c, err := loadConstant(raw)
		if err != nil {
			return err
		}
		if c != nil {
			dst.Set(reflect.ValueOf(c))
		}
		return nil
	case t.Kind() == reflect.Interface || t.Kind() == reflect.Pointer && t.Implements(nodeType):
		n, err := loadNode(raw)
		if err != nil {
			return err
		}
		if n != nil {
			dst.Set(reflect.ValueOf(n))
		}
		return nil
	case t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.String:
		if raw == nil {
			return nil
		}
		s, ok := raw.(string)
		if !ok {
			return fmt.Errorf("not a str: %T", raw)
		}
		dst.Set(reflect.ValueOf(&s))
		return nil
	case t.Kind() == reflect.String:
		if raw == nil {
			return nil
		}
		s, ok := raw.(string)
		if !ok {
			return fmt.Errorf("not a str: %T", raw)
		}
		dst.SetString(s)
		return nil
	case t.Kind() == reflect.Int:
		n, err := loadInt(raw)
		dst.SetInt(int64(n))
		return err
	case t.Kind() == reflect.Uint8:
		// A simple sum: {"_type": "Add"}.
		obj, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("not an operator: %T", raw)
		}
		name, _ := obj["_type"].(string)
		for i := 1; i < 256; i++ {
			x := reflect.New(t).Elem()
			x.SetUint(uint64(i))
			s, ok := x.Interface().(fmt.Stringer)
			if !ok {
				break
			}
			if str, ok := safeString(s); !ok {
				break
			} else if str == name {
				dst.Set(x)
				return nil
			}
		}
		return fmt.Errorf("unknown %s %q", t.Name(), name)
	}
	return fmt.Errorf("unsupported field type %s", t)
}

// safeString calls s.String, which panics past the last value of an enum.
func safeString(s fmt.Stringer) (str string, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	str = s.String()
	return str, str != ""
}

func loadConstant(raw any) (ConstantValue, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("constant is %T, not an object", raw)
	}
	kind, _ := obj["_const"].(string)
	str := func(key string) string { s, _ := obj[key].(string); return s }
	switch kind {
	case "None":
		return None, nil
	case "Ellipsis":
		return Ellipsis, nil
	case "bool":
		b, _ := obj["v"].(bool)
		return b, nil
	case "int":
		i, ok := new(big.Int).SetString(str("v"), 10)
		if !ok {
			return nil, fmt.Errorf("bad int %q", str("v"))
		}
		return i, nil
	case "float":
		return parseHexFloat(str("v"))
	case "complex":
		re, err := parseHexFloat(str("re"))
		if err != nil {
			return nil, err
		}
		im, err := parseHexFloat(str("im"))
		if err != nil {
			return nil, err
		}
		return complex(re, im), nil
	case "str":
		b, err := hex.DecodeString(str("v"))
		return Str(b), err
	case "bytes":
		b, err := hex.DecodeString(str("v"))
		return Bytes(b), err
	case "tuple", "frozenset":
		items, _ := obj["v"].([]any)
		var cs []ConstantValue
		for _, item := range items {
			c, err := loadConstant(item)
			if err != nil {
				return nil, err
			}
			cs = append(cs, c)
		}
		if kind == "tuple" {
			return ConstTuple(cs), nil
		}
		return ConstFrozenSet(cs), nil
	}
	return nil, fmt.Errorf("unknown constant type %q", kind)
}

// parseHexFloat parses what float.hex() returns.
func parseHexFloat(s string) (float64, error) {
	switch s {
	case "inf":
		return math.Inf(1), nil
	case "-inf":
		return math.Inf(-1), nil
	case "nan":
		return math.NaN(), nil
	}
	return strconv.ParseFloat(s, 64)
}
