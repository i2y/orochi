// The arguments of a call in the input. Translates validate_args,
// validate_args_v3, validate_dataclass_args and as_kwargs of
// src/input/input_python.rs, input_json.rs and input_string.rs, with the types
// PyArgs, JsonArgs and StringMappingDict (as arguments), and ArgsKwargs of
// src/argument_markers.rs as an input.

package pydantic

import (
	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

// arguments is the trait Arguments with its three implementations: the
// positional and the keyword arguments of a call, of which either can be
// missing.
type arguments struct {
	hasArgs bool
	args    []Value       // the items of a tuple
	jsArgs  []jiter.Value // the items of a JSON array

	hasKwargs bool
	kwargs    validatedDict // a dictExact, dictStrings or dictJSON
}

// validateArgs is validate_args.
func (in input) validateArgs(ts *TS) (arguments, *valError) {
	switch in.kind {
	case inputPython:
		switch {
		case vm.PyDict_Check(in.py):
			return dictArguments(in), nil
		case isInstanceOf(ts, in.py, classArgsKwargs):
			return argsKwargsArguments(in), nil
		case vm.PyTuple_Check(in.py):
			return arguments{hasArgs: true, args: vm.ObjectOf[vm.TupleObject](in.py).ObItem}, nil
		case vm.PyList_Check(in.py):
			items := vm.PyList_AsTuple(ts, in.py)
			if items.IsNULL() {
				return arguments{}, errInternal
			}
			return arguments{hasArgs: true, args: vm.ObjectOf[vm.TupleObject](items).ObItem}, nil
		}
	case inputJSON:
		switch in.js.Kind() {
		case jiter.Object:
			return dictArguments(in), nil
		case jiter.Array:
			return arguments{hasArgs: true, jsArgs: in.js.Array()}, nil
		}
	}
	return arguments{}, newValError(errArgumentsType(), in)
}

// validateArgsV3 is validate_args_v3, which takes an ArgsKwargs only.
func (in input) validateArgsV3(ts *TS) (arguments, *valError) {
	if in.kind == inputPython && isInstanceOf(ts, in.py, classArgsKwargs) {
		return argsKwargsArguments(in), nil
	}
	return arguments{}, newValError(errArgumentsType(), in)
}

// validateDataclassArgs is validate_dataclass_args.
func (in input) validateDataclassArgs(ts *TS, className string) (arguments, *valError) {
	switch in.kind {
	case inputPython:
		if vm.PyDict_Check(in.py) {
			return dictArguments(in), nil
		}
		if isInstanceOf(ts, in.py, classArgsKwargs) {
			return argsKwargsArguments(in), nil
		}
	case inputJSON:
		if in.js.Kind() == jiter.Object {
			return dictArguments(in), nil
		}
	case inputStrings:
		if vm.PyDict_Check(in.py) {
			return dictArguments(in), nil
		}
		return arguments{}, newValError(errArgumentsType(), in)
	}
	return arguments{}, newValError(errDataclassType(className), in)
}

// dictArguments returns the dict or the JSON object in as keyword arguments.
func dictArguments(in input) arguments {
	d, ok := in.jsonOrStringsDict()
	if !ok {
		d = validatedDict{kind: dictExact, py: in.py}
	}
	return arguments{hasKwargs: true, kwargs: d}
}

func argsKwargsArguments(in input) arguments {
	a := vm.ObjectOf[argsKwargsObject](in.py)
	r := arguments{hasArgs: true, args: vm.ObjectOf[vm.TupleObject](a.args).ObItem}
	if !a.kwargs.IsNULL() {
		r.hasKwargs = true
		r.kwargs = validatedDict{kind: dictExact, py: a.kwargs}
	}
	return r
}

// argsLen is PositionalArgs::len, or 0 without positional arguments.
func (a *arguments) argsLen() int { return len(a.args) + len(a.jsArgs) }

// arg returns the positional argument i, which must be there.
func (a *arguments) arg(i int) input {
	if a.jsArgs != nil {
		return jsonInput(&a.jsArgs[i])
	}
	return pythonInput(a.args[i])
}

// kwargsLen is KeywordArgs::len, or 0 without keyword arguments. A JSON object
// counts each of several members with one key.
func (a *arguments) kwargsLen(ts *TS) int {
	if a.kwargs.py.IsNULL() {
		return len(a.kwargs.js)
	}
	return vm.PyDict_Size(ts, a.kwargs.py)
}

// lookupKwarg is try_lookup with KeywordArgs::get_item: the first path of c
// that finds a keyword argument, and that argument, or nil.
func (a *arguments) lookupKwarg(ts *TS, c *lookupPathCollection, t lookupType) (*lookupPath, input, *valError) {
	paths := c.lookupPaths(t)
	for i := range paths {
		in, found, err := a.kwargs.getItem(ts, &paths[i])
		if err != nil {
			return nil, input{}, err
		}
		if found {
			return &paths[i], in, nil
		}
	}
	return nil, input{}, nil
}

// iterKwargs is KeywordArgs::iter.
func (a *arguments) iterKwargs(ts *TS) dictIter {
	it, _ := a.kwargs.iterate(ts) // which fails for other kinds only
	return it
}

// asKwargs is as_kwargs: the input as a dict of keyword arguments, or NULL
// when it is none; false with an exception set on failure. A JSON object
// becomes a new dict.
func (in input) asKwargs(ts *TS) (Value, bool) {
	switch in.kind {
	case inputPython, inputStrings:
		if vm.PyDict_Check(in.py) {
			return in.py, true
		}
	case inputJSON:
		if in.js.Kind() == jiter.Object {
			// The dict of the bridge has one item for each key, with the last
			// value, but in the place of the key's first member; as_kwargs
			// keeps the order of the last members.
			members := in.js.Object()
			seen := make(map[string]struct{}, len(members))
			last := make([]int, 0, len(members))
			for i := len(members) - 1; i >= 0; i-- {
				if _, found := seen[members[i].Key]; !found {
					seen[members[i].Key] = struct{}{}
					last = append(last, i)
				}
			}
			d := vm.PyDict_New()
			for i := len(last) - 1; i >= 0; i-- {
				if vm.X_Py_CheckVisit(ts) {
					return vm.NULL, false
				}
				m := &members[last[i]]
				v := jsonToPython(ts, &m.Value)
				if v.IsNULL() || vm.PyDict_SetItem(ts, d, vm.PyUnicode_FromString(m.Key), v) < 0 {
					return vm.NULL, false
				}
			}
			return d, true
		}
	}
	return vm.NULL, true
}
