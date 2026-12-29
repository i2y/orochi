// Package pyo3 has the functions, methods and classes that PyO3, the binding
// between Rust and Python, makes: how they take their arguments, and the errors
// of a wrong call. The Go code for extension modules that are written in Rust
// uses it.
package pyo3

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// Signature describes the parameters of a function.
type Signature struct {
	// function is the name in the errors, such as "Hash.__new__", whose last
	// part is that of the function.
	function string
	// params are the parameters, of which the first required have no default.
	// Those from KeywordOnly on cannot be positional.
	params      []string
	required    int
	KeywordOnly int
	// text is the text of the parameters for __text_signature__.
	text string
}

// Sig returns the signature of a function whose parameters all are required
// but those in optional, which text shows with their defaults.
func Sig(function, text string, optional int, params ...string) *Signature {
	return &Signature{function: function, text: text, params: params, required: len(params) - optional, KeywordOnly: len(params)}
}

func (s *Signature) fail(ts *vm.ThreadState, format string, args ...any) []vm.Value {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, s.function+"() "+fmt.Sprintf(format, args...))
	return nil
}

// take returns the arguments in the order of the parameters, NULL for one that
// is not given, or nil with TypeError set.
func (s *Signature) take(ts *vm.ThreadState, args []vm.Value, names, values []vm.Value) []vm.Value {
	out := make([]vm.Value, len(s.params)+1) // never nil
	if len(args) > s.KeywordOnly {
		takes := fmt.Sprint(s.KeywordOnly)
		if s.required < s.KeywordOnly {
			takes = fmt.Sprintf("from %d to %d", s.required, s.KeywordOnly)
		}
		was := "were"
		if len(args) == 1 {
			was = "was"
		}
		return s.fail(ts, "takes %s positional arguments but %d %s given", takes, len(args), was)
	}
	copy(out, args)
next:
	for i, key := range names {
		name, _ := vm.PyUnicode_AsGoString(key)
		for p, param := range s.params {
			if param == name {
				if !out[p].IsNULL() {
					return s.fail(ts, "got multiple values for argument '%s'", name)
				}
				out[p] = values[i]
				continue next
			}
		}
		return s.fail(ts, "got an unexpected keyword argument '%s'", name)
	}
	var missing []string
	for i := range s.required {
		if out[i].IsNULL() {
			missing = append(missing, "'"+s.params[i]+"'")
		}
	}
	switch n := len(missing); n {
	case 0:
		return out
	case 1:
		return s.fail(ts, "missing 1 required positional argument: %s", missing[0])
	case 2:
		return s.fail(ts, "missing 2 required positional arguments: %s and %s", missing[0], missing[1])
	default:
		return s.fail(ts, "missing %d required positional arguments: %s, and %s", n, strings.Join(missing[:n-1], ", "), missing[n-1])
	}
}

// Method returns the definition of the method or function of s.
func Method(s *Signature, f func(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value) *vm.PyMethodDef {
	name := s.function[strings.LastIndexByte(s.function, '.')+1:]
	return &vm.PyMethodDef{
		MlName:  name,
		MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlMeth: vm.MethFastcallKw(func(ts *vm.ThreadState, self vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
			var names []vm.Value
			if kwnames != nil {
				names = kwnames.ObItem
			}
			n := len(args) - len(names)
			taken := s.take(ts, args[:n], names, args[n:])
			if taken == nil {
				return vm.NULL
			}
			return f(ts, self, taken)
		}),
		MlDoc: name + s.text + "\n--\n\n",
	}
}

// NewFunc returns the TpNew of a class with the signature s.
func NewFunc(s *Signature, f func(ts *vm.ThreadState, args []vm.Value) vm.Value) vm.NewFunc {
	return func(ts *vm.ThreadState, _ *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
		var names, values []vm.Value
		if kwds != nil {
			for _, item := range vm.PyDict_AppendItems(vm.ValueOf(kwds), nil) {
				names, values = append(names, item.Key), append(values, item.Value)
			}
		}
		taken := s.take(ts, args.ObItem, names, values)
		if taken == nil {
			return vm.NULL
		}
		return f(ts, taken)
	}
}

// TypeName returns the name of the type of v without its module.
func TypeName(v vm.Value) string {
	name := vm.Py_TYPE(v).TpName
	return name[strings.LastIndexByte(name, '.')+1:]
}

// NoArgs returns the definition of a method without parameters.
func NoArgs(name string, f func(ts *vm.ThreadState, self vm.Value) vm.Value) vm.PyMethodDef {
	return vm.PyMethodDef{MlName: name, MlMeth: vm.MethNoargs(f), MlFlags: vm.METH_NOARGS, MlDoc: name + "($self)\n--\n\n"}
}
