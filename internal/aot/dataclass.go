package aot

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the calls of data classes, whose __init__ the module dataclasses
// makes. The compiler expects one that stores its parameters in the fields, and
// the runtime looks whether it is (vm/aot_dataclass.go).

// plainDataArgs are the arguments of dataclass that say nothing of __init__.
var plainDataArgs = map[string]bool{"repr": true, "eq": true, "order": true, "unsafe_hash": true, "match_args": true}

// dataFields returns the parameters of the __init__ that dataclass gives c, which
// are the names of the fields too, and false when it does more than to store
// them.
func (c *class) dataFields() ([]param, bool) {
	var fields []param
	at := map[string]int{}
	for i := len(c.mro) - 1; i >= 0; i-- {
		k := c.mro[i]
		if k.defs["__post_init__"] != nil || k.attrs["__post_init__"] != nil || k.defs["__setattr__"] != nil {
			return nil, false
		}
		if !k.dataclass {
			continue
		}
		for _, d := range k.node.DecoratorList {
			call, ok := d.(*ast.Call)
			if !ok {
				continue
			}
			for _, kw := range call.Keywords {
				if !plainDataArgs[kw.Arg] {
					return nil, false
				}
			}
		}
		for _, s := range k.node.Body {
			s, ok := s.(*ast.AnnAssign)
			if !ok {
				continue
			}
			n, ok := s.Target.(*ast.Name)
			if !ok {
				continue
			}
			kind := s.Annotation
			if x, ok := kind.(*ast.Subscript); ok {
				kind = x.Value
			}
			switch x, _ := k.scope.symbol(kind); x.name {
			case "typing.ClassVar":
				continue
			case "dataclasses.InitVar", "dataclasses.KW_ONLY":
				return nil, false
			}
			if _, ok := s.Value.(*ast.Call); ok {
				return nil, false // field()
			}
			p := param{name: k.mangle(n.Id), kind: paramPlain, value: s.Value}
			if i, ok := at[p.name]; ok {
				fields[i] = p
				continue
			}
			at[p.name] = len(fields)
			fields = append(fields, p)
		}
	}
	return fields, true
}

// callData is the call in of the class c, whose __init__ is the one that
// dataclass gives k: c or a base of it.
func (st *state) callData(in bytecode.Instr, c, k *class, args []Type, kwnames []string) (opInfo, bool) {
	fields, ok := k.dataFields()
	if !ok {
		return st.refuse(ReasonNew, "a call of the data class %s", c.key)
	}
	names := make([]string, len(fields))
	for i, p := range fields {
		names[i] = p.name
	}
	sources, why := bindArgs(fields, names, len(args)-len(kwnames), kwnames)
	if why != "" {
		return st.refuse(ReasonCallArgs, "calls %s with %s", c.key, why)
	}
	call := &Call{Kind: CallNew, Name: c.key, Args: args, Keywords: len(kwnames), Params: append([]ArgSource{{Kind: SourceNew}}, sources...), Result: c.instance()}
	info := callInfo(in, call, []StopKind{StopCallee, StopNew})
	info.Flushes, info.Data = false, &newObject{class: c, values: len(names), fields: names}
	return info, true
}

// stores are the registers whose values the call in of a data class stores in
// the fields, -1 for a default.
func (n *newObject) stores(in bytecode.Instr, call *Call) []int {
	regs := make([]int, len(n.fields))
	for i, s := range call.Params[1:] {
		regs[i] = -1
		if s.Kind == SourceArg {
			regs[i] = int(in.B) + 2 + s.Arg
		}
	}
	return regs
}

// newData writes the call of a data class, whose object goes into the variable
// obj.
func (fg *funcGen) newData(pc int, in bytecode.Instr, call *Call, n *newObject, class *globalVar, obj string) {
	quoted := make([]string, len(n.fields))
	for i, name := range n.fields {
		quoted[i] = strconv.Quote(name)
	}
	room := "aotrt.Room(ts)"
	if !fg.framed() {
		room = "room"
	}
	args := ""
	for _, r := range n.stores(in, call) {
		if r < 0 {
			args += ", aotrt.NoValue()"
		} else {
			args += ", " + fg.box(pc, r)
		}
	}
	site := fg.g.newObjects(fmt.Sprintf("Class: &%s, Fields: []string{%s}", class.name(), strings.Join(quoted, ", ")))
	fg.line("%s = aotrt.NewData(ts, &%s, %s%s)", obj, site, room, args)
}
