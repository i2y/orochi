package aot

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/aotprofile"
)

// This file reads the profile of a run (orochi-compile -types,
// internal/aotprofile). What a profile says is a guess, as an annotation is:
// the compiled code tests it.

// StaleTypes is an entry of the profile that is not used, since the function
// has changed since the recording or is gone.
type StaleTypes struct {
	Path, Name string
	Line       int
}

// types is a profile with the program that it is matched with.
type types struct {
	prog   *programPick
	byPath map[string]*programFile
	// funcs are the entries whose functions have not changed.
	funcs map[*programFile]map[FuncKey]*aotprofile.Function
	stale []StaleTypes
}

// newTypes matches the profile p with the files of the program. hashes gives
// the hashes of the code objects of a file (vm.AOTProfileHashes).
func newTypes(p *aotprofile.Profile, prog *programPick, hashes func(path string, src []byte) (map[FuncKey][]string, error)) (*types, error) {
	t := &types{prog: prog, byPath: make(map[string]*programFile), funcs: make(map[*programFile]map[FuncKey]*aotprofile.Function)}
	type identity struct{ path, name, hash string }
	keys := make(map[identity][]FuncKey)
	for _, f := range prog.files {
		t.byPath[f.path] = f
		t.funcs[f] = make(map[FuncKey]*aotprofile.Function)
		of, err := hashes(f.path, f.src)
		if err != nil {
			return nil, err
		}
		for key, list := range of {
			for _, hash := range list {
				id := identity{f.path, key.QualName, hash}
				keys[id] = append(keys[id], key)
			}
		}
	}
	for _, f := range p.Functions {
		file := t.byPath[f.Path]
		if file == nil {
			continue // a file that the program loads by other means than an import
		}
		// Of several functions that are equal but for their lines, that of the
		// recorded line.
		found := keys[identity{f.Path, f.Name, f.Hash}]
		i := slices.IndexFunc(found, func(k FuncKey) bool { return k.FirstLineNo == f.Line })
		switch {
		case i >= 0:
		case len(found) == 1:
			i = 0
		default:
			t.stale = append(t.stale, StaleTypes{f.Path, f.Name, f.Line})
			continue
		}
		t.funcs[file][found[i]] = f
	}
	return t, nil
}

// function returns what the profile says of the code object key of file, or
// nil.
func (t *types) function(file *programFile, key FuncKey) *aotprofile.Function {
	if t == nil {
		return nil
	}
	return t.funcs[file][key]
}

// builtinTypes are the types of a profile that a Type can name, but for the
// containers.
var builtinTypes = map[string]Type{"int": TypeInt, "float": TypeFloat, "bool": TypeBool, "None": TypeNone, "str": TypeStr, "bytes": TypeBytes, "bytearray": TypeByteArray}

// typeOf returns the type that s, a type of the profile, says: any object for
// one that no Type is.
func (t *types) typeOf(s string) (Type, error) {
	if s == "" {
		return Type{}, nil // no value was seen
	}
	x, err := aotprofile.ParseType(s)
	if err != nil {
		return Type{}, err
	}
	return t.convert(x), nil
}

func (t *types) convert(x aotprofile.Type) Type {
	if len(x.Alts) > 0 {
		var u Type
		for _, a := range x.Alts {
			u = Join(u, t.convert(a))
		}
		return u
	}
	if x.Path != "" {
		if file := t.byPath[x.Path]; file != nil {
			if c := t.prog.scopeOf(file).classes[x.Name]; c != nil {
				return c.instance()
			}
		}
		return TypeObject
	}
	if b, ok := builtinTypes[x.Name]; ok && len(x.Args) == 0 {
		return b
	}
	args := make([]Type, len(x.Args), max(len(x.Args), 2))
	for i, a := range x.Args {
		args[i] = t.convert(a)
	}
	for len(args) < 2 {
		// An empty container: what it will hold is not known.
		args = append(args, TypeObject)
	}
	switch x.Name {
	case "list":
		return ListOf(args[0])
	case "set":
		return SetOf(args[0])
	case "dict":
		return DictOf(args[0], args[1])
	case "tuple":
		if len(x.Args) == 0 {
			return TupleOfItems()
		}
		if x.Any {
			return TupleOf(args[0])
		}
		return TupleOfItems(args[:len(x.Args)]...)
	}
	return TypeObject
}

// signatures returns the types that the parameters of c had in the calls of
// the profile, the most frequent combination first, with the number of the
// calls of each. The parameters that take the arguments left over have their
// types of c.params.
func (t *types) signatures(c *candidate, f *aotprofile.Function) ([]sigGuess, error) {
	var sigs []sigGuess
	for _, call := range f.Calls {
		params := slices.Clone(c.params)
		for i := range c.def.sig {
			p := &c.def.sig[i]
			if p.kind == paramArgs || p.kind == paramKwargs {
				continue
			}
			x, err := t.typeOf(call.Args[c.code.LocalsPlusNames[i]])
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %s: %v", f.Path, f.Line, f.Name, err)
			}
			if x.Kind != KindNever {
				params[i] = x
			}
		}
		if i := slices.IndexFunc(sigs, func(s sigGuess) bool { return slices.EqualFunc(s.params, params, Type.Equal) }); i >= 0 {
			sigs[i].count += call.Count
		} else {
			sigs = append(sigs, sigGuess{params, call.Count})
		}
	}
	slices.SortStableFunc(sigs, func(a, b sigGuess) int {
		switch {
		case a.count > b.count:
			return -1
		case a.count < b.count:
			return 1
		}
		return 0
	})
	return sigs, nil
}

// sigGuess is the types that the parameters of a function had in count calls.
type sigGuess struct {
	params []Type
	count  int64
}
